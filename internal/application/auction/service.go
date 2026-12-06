// Package auction owns the I10B auction commands: the global lot read (MID
// 2336), the bid history read (MID 2337), the escrowed bid (MID 2338) and the
// operator lot lifecycle. Bids are one transaction on the LEAD_SEAMS_I9-11 V2
// money path: fence, lot row 480, the I5 debit suffix, the refund mail
// entitlement (610), the bid row and the semantic receipt.
package auction

import (
	"context"
	"encoding/json"
	"strconv"
	"time"

	gen "gxb.local/backend/v2/internal/application/generation"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/application/playerdirectory"
	d "gxb.local/backend/v2/internal/domain/auction"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/domain/mail"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/policy"
	"gxb.local/backend/v2/internal/foundation/receipt"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// ResultSchema is the stored reply schema of an accepted bid receipt.
const ResultSchema = "gxb.auction.bid.v1"

// BidLogLimit bounds MID 2337's history; the client renders a scrolling list,
// and no source value fixes a size.
const BidLogLimit = 50

type Content interface {
	ActiveRevision(context.Context, tx.Queryer) (string, error)
}

type Store interface {
	InsertLotTx(context.Context, tx.Tx, d.Lot) (d.Lot, error)
	LockLotTx(context.Context, tx.Tx, d.AuctionType, int64) (d.Lot, bool, error)
	LockLotByIDTx(context.Context, tx.Tx, int64) (d.Lot, bool, error)
	SaveLotTx(context.Context, tx.Tx, d.Lot) error
	LatestLotsTx(context.Context, tx.Queryer, d.AuctionType, int) ([]d.Lot, error)
	LatestLotTx(context.Context, tx.Queryer, d.AuctionType, int64) (d.Lot, bool, error)
	ListLotsTx(context.Context, tx.Queryer, d.AuctionType, int) ([]d.Lot, error)
	InsertBidTx(context.Context, tx.Tx, d.Bid) error
	ListBidsTx(context.Context, tx.Queryer, int64, int) ([]d.Bid, error)
}

type Fence interface {
	FenceActorTx(context.Context, tx.Tx, identity.ActorContext, time.Time) error
}

type Directory interface {
	ProfileTx(context.Context, tx.Queryer, identity.PlayerID) (playerdirectory.Profile, bool, error)
}

type Servers interface {
	ServerNameTx(context.Context, tx.Queryer, identity.LogicalServerID) (string, error)
}

type Debiter interface {
	PrepareMaterialDebitTx(context.Context, tx.Tx, identity.PlayerID, appi5.MaterialCost, operation.Context) (*appi5.PreparedMaterialDebit, error)
	ApplyMaterialDebitTx(context.Context, tx.Tx, *appi5.PreparedMaterialDebit) (appi5.MaterialDebitResult, error)
}

// Mail is the I5 settlement-mail seam. A refund and a winner delivery are
// entitlements claimed from the mailbox, so the writing request never records
// another player's balance in its own change set. LockRecipientsTx takes the
// rank-610 namespace before any I5 economy lock (700+).
type Mail interface {
	LockRecipientsTx(context.Context, tx.Tx, []identity.PlayerID) error
	DeliverTx(context.Context, tx.Tx, appi5.SettlementMailRequest) (mail.Record, bool, error)
}

type Receipts interface {
	FindTx(context.Context, tx.Queryer, receipt.Identity) (receipt.Receipt, bool, error)
	PutTx(context.Context, tx.Tx, receipt.Receipt) (receipt.PutResult, error)
}

// Service is the I10B command owner.
type Service struct {
	Timed       gen.TimedRunner
	Fresh       tx.Queryer
	Content     Content
	Store       Store
	Fence       Fence
	Directory   Directory
	Servers     Servers
	Debiter     Debiter
	Mail        Mail
	Receipts    Receipts
	ReceiptRead receipt.Reader
}

func Profile() tx.Profile {
	return tx.Profile{Name: "auction", AcquireTimeout: 2 * time.Second, LockTimeout: 5 * time.Second, StatementTimeout: 10 * time.Second, TransactionTimeout: 30 * time.Second, CleanupTimeout: 2 * time.Second, ReconcileTimeout: 10 * time.Second, OperationTimeout: 60 * time.Second}
}

func retry() tx.RetryPolicy {
	return tx.RetryPolicy{MaxAttempts: 6, RetryDefiniteAbort: true, DefiniteAbortBackoffBase: 20 * time.Millisecond, DefiniteAbortBackoffMax: 160 * time.Millisecond}
}

func (s Service) ready() bool {
	return s.Timed.Runner.DB != nil && s.Timed.Binder.Time != nil && s.Fresh != nil && s.Content != nil &&
		s.Store != nil && s.Fence != nil && s.Directory != nil && s.Servers != nil && s.Debiter != nil &&
		s.Mail != nil && s.Receipts != nil && s.ReceiptRead != nil
}

func (s Service) readyRead() bool {
	return s.Timed.Runner.DB != nil && s.Timed.Binder.Time != nil && s.Store != nil
}

func (s Service) pin(c context.Context, op operation.Context) (operation.Context, error) {
	if !s.ready() {
		return op, d.ErrUnavailable
	}
	if _, bound := op.Policies.Get("content"); bound {
		return op, nil
	}
	revision, err := s.Content.ActiveRevision(c, s.Fresh)
	if err != nil {
		return op, err
	}
	op.Policies, err = policy.NewSet(append(op.Policies.Refs(), policy.Ref{Name: "content", Version: revision})...)
	return op, err
}

type timedReceipt struct{ receipt.Resolver }

func (r timedReceipt) ResolveTimed(c context.Context, q gen.TimedResolutionRequest) (tx.Resolution, error) {
	return r.Resolve(c, tx.ResolutionRequest{Operation: q.Operation.Operation(), CommitError: q.CommitError, Attempt: q.Attempt})
}

// execute is the receipted bid path. The receipt carries the stored reply so an
// R6 replay returns the committed answer instead of bidding twice.
func (s Service) execute(c context.Context, a identity.ActorContext, op operation.Context, request any, body func(context.Context, gen.TimedScope) (map[string]any, error)) (map[string]any, error) {
	op, err := s.pin(c, op)
	if err != nil {
		return nil, err
	}
	if !a.PlayerID.Valid() || s.ReceiptRead == nil {
		return nil, d.ErrInvalid
	}
	id := receipt.Identity{OwnerKind: "player", OwnerKey: strconv.FormatInt(int64(a.PlayerID), 10), Domain: "auction", Operation: "bid", SemanticKey: op.ID.String()}
	fingerprint, err := receipt.FingerprintRequest(request)
	if err != nil {
		return nil, err
	}
	var out map[string]any
	_, result, err := s.Timed.Run(c, op, Profile(), tx.Options{Isolation: tx.ReadCommitted}, retry(), timedReceipt{receipt.Resolver{Reader: s.ReceiptRead, Identity: id, Fingerprint: fingerprint}}, func(c context.Context, sc gen.TimedScope) error {
		if err := s.Fence.FenceActorTx(c, sc.Tx, a, sc.Operation.DecisionAt()); err != nil {
			return err
		}
		stored, found, err := s.Receipts.FindTx(c, sc.Tx, id)
		if err != nil {
			return err
		}
		if found {
			if stored.RequestFingerprint != fingerprint {
				return &receipt.ConflictError{Identity: id}
			}
			return json.Unmarshal(stored.ResultPayload, &out)
		}
		out, err = body(c, sc)
		if err != nil {
			return err
		}
		raw, err := json.Marshal(out)
		if err != nil {
			return err
		}
		entry, err := receipt.New(sc.Operation.Operation(), id, d.ReceiptClass, ResultSchema, raw, fingerprint)
		if err != nil {
			return err
		}
		entry.PolicyVersion, entry.ActorAccountUID, entry.ContextID = d.PolicyID, string(a.AccountUID), a.ContextID.UUID()
		_, err = s.Receipts.PutTx(c, sc.Tx, entry)
		return err
	})
	if err == nil && result.Reconciled {
		stored, ok := result.Evidence.(receipt.Receipt)
		if !ok {
			return nil, d.ErrUnavailable
		}
		err = json.Unmarshal(stored.ResultPayload, &out)
	}
	if err != nil {
		return nil, err
	}
	return out, nil
}

// read runs one bounded read-only snapshot.
func (s Service) read(c context.Context, op operation.Context, body func(context.Context, gen.TimedScope) (map[string]any, error)) (map[string]any, error) {
	if !s.readyRead() {
		return nil, d.ErrUnavailable
	}
	var out map[string]any
	_, _, err := s.Timed.Run(c, op, Profile(), tx.Options{Isolation: tx.RepeatableRead, ReadOnly: true}, tx.RetryPolicy{MaxAttempts: 1}, nil, func(c context.Context, sc gen.TimedScope) error {
		var err error
		out, err = body(c, sc)
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

func currencyKey(currency d.CurrencyType) (string, error) {
	key, ok := currency.ScalarKey()
	if !ok {
		return "", d.ErrInvalid
	}
	return key, nil
}

func buyerName(name string) map[string]any {
	return map[string]any{"player_name": name}
}

// auctionInfo is the stock auction row (AuctionRoomWindow.lua:224-245,284-290;
// AuctionBiddingWindow.lua:77-90).
func auctionInfo(lot d.Lot, now time.Time) map[string]any {
	done := int64(1)
	if lot.BiddingOpen(now) {
		done = 0
	}
	name := lot.CurrentBuyerName
	if !lot.CurrentBuyer.Valid() {
		name = ""
	}
	return map[string]any{
		"item_id":       lot.ItemID,
		"now_price":     lot.CurrentPrice,
		"now_buyer":     int64(lot.CurrentBuyer),
		"currency_type": int64(lot.Currency),
		"is_done":       done,
		"buyer_info":    buyerName(name),
	}
}

func emptyAuctionInfo() map[string]any {
	return map[string]any{
		"item_id":       int64(0),
		"now_price":     int64(0),
		"now_buyer":     int64(0),
		"currency_type": int64(d.CurrencyMana),
		"is_done":       int64(1),
		"buyer_info":    buyerName(""),
	}
}

// denseAuctionList keeps array index equal to lot position (the client sends
// the array index back as auction_pos: AuctionRoomWindow.lua:197,203;
// AuctionBiddingWindow.lua:233). A
// position with no lot is a disabled placeholder so later positions stay
// aligned.
func denseAuctionList(lots []d.Lot, now time.Time) []any {
	byPosition := make(map[int64]d.Lot, len(lots))
	var highest int64
	for _, lot := range lots {
		byPosition[lot.Position] = lot
		if lot.Position > highest {
			highest = lot.Position
		}
	}
	rows := make([]any, 0, highest)
	for position := int64(1); position <= highest; position++ {
		lot, found := byPosition[position]
		if !found {
			rows = append(rows, emptyAuctionInfo())
			continue
		}
		rows = append(rows, auctionInfo(lot, now))
	}
	return rows
}
