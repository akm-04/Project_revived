package auction

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"time"

	gen "gxb.local/backend/v2/internal/application/generation"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/application/operator"
	d "gxb.local/backend/v2/internal/domain/auction"
	"gxb.local/backend/v2/internal/domain/grant"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/policy"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// CreateTx is the operator create seam. Only the global auction is active in
// Profile 1 (owner ruling 2026-12-06 #5d), so a local lot is refused. The lot
// window must stay inside the packaged misc schedule (auction_start_time 18000,
// auction_end_time 77400 UTC+8 seconds-of-day; D08).
func (s Service) CreateTx(c context.Context, t tx.Tx, request d.CreateRequest, at time.Time) (d.Lot, error) {
	if s.Store == nil || t == nil {
		return d.Lot{}, d.ErrUnavailable
	}
	if request.AuctionType != d.AuctionTypeGlobal {
		return d.Lot{}, d.ErrRefused
	}
	if err := request.Validate(); err != nil {
		return d.Lot{}, err
	}
	if !d.WindowWithinSchedule(request.StartAt, request.EndAt) {
		return d.Lot{}, d.ErrInvalid
	}
	at = at.UTC()
	lot := d.Lot{
		AuctionType: request.AuctionType, Position: request.Position,
		ItemID: request.ItemID, ItemNum: request.ItemNum, Currency: request.Currency,
		StartPrice: request.StartPrice, CurrentPrice: request.StartPrice,
		StartAt: request.StartAt.UTC(), EndAt: request.EndAt.UTC(),
		Status: d.StatusOpen, CreatedAt: at, UpdatedAt: at,
	}
	return s.Store.InsertLotTx(c, t, lot)
}

// CancelTx closes an open lot and releases the leading escrow as a unique
// refund entitlement. A cancelled lot is idempotent; a settled one refuses.
func (s Service) CancelTx(c context.Context, t tx.Tx, lotID int64, at time.Time) (map[string]any, error) {
	if s.Store == nil || s.Mail == nil || t == nil || lotID <= 0 {
		return nil, d.ErrInvalid
	}
	lot, found, err := s.Store.LockLotByIDTx(c, t, lotID)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, d.ErrRefused
	}
	if lot.Status == d.StatusSettled {
		return nil, d.ErrRefused
	}
	refunded := int64(0)
	if lot.Status == d.StatusOpen || lot.Status == d.StatusClosed {
		refunded = lot.EscrowReleased()
	}
	if lot.Status != d.StatusCancelled {
		if refunded > 0 {
			if err = s.refund(c, t, lot, refunded, at.UTC()); err != nil {
				return nil, err
			}
		}
		lot.Status = d.StatusCancelled
		lot.UpdatedAt = at.UTC()
		if err = s.Store.SaveLotTx(c, t, lot); err != nil {
			return nil, err
		}
	}
	return map[string]any{"lot_id": lot.ID, "status": string(d.StatusCancelled), "refunded": refunded}, nil
}

// SettleTx finalises a due lot. Bidding stops at end_at; settlement delivers
// the item to the leading bidder as a unique winner mail entitlement, and an
// unsold lot closes. The lot row lock and the mail source key make it
// idempotent.
func (s Service) SettleTx(c context.Context, t tx.Tx, lotID int64, at time.Time) (map[string]any, error) {
	if s.Store == nil || s.Mail == nil || t == nil || lotID <= 0 {
		return nil, d.ErrInvalid
	}
	at = at.UTC()
	lot, found, err := s.Store.LockLotByIDTx(c, t, lotID)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, d.ErrRefused
	}
	if lot.Status == d.StatusCancelled {
		return nil, d.ErrRefused
	}
	if lot.Status == d.StatusOpen && at.Before(lot.EndAt) {
		return nil, d.ErrNotDue
	}
	if lot.Status == d.StatusSettled || lot.Status == d.StatusClosed {
		return settlementReply(lot, lot.Status == d.StatusSettled), nil
	}
	delivered := false
	if lot.CurrentBuyer.Valid() {
		if err = s.Mail.LockRecipientsTx(c, t, []identity.PlayerID{lot.CurrentBuyer}); err != nil {
			return nil, err
		}
		if _, _, err = s.Mail.DeliverTx(c, t, winnerMail(lot, at)); err != nil {
			return nil, err
		}
		lot.Status = d.StatusSettled
		delivered = true
	} else {
		lot.Status = d.StatusClosed
	}
	lot.UpdatedAt = at
	if err = s.Store.SaveLotTx(c, t, lot); err != nil {
		return nil, err
	}
	return settlementReply(lot, delivered), nil
}

// Settle is the timed settlement helper: the operator command and the native
// test call SettleTx; this wrapper owns the transaction.
func (s Service) Settle(c context.Context, lotID int64, op operation.Context) (map[string]any, error) {
	if !s.ready() {
		return nil, d.ErrUnavailable
	}
	var out map[string]any
	_, _, err := s.Timed.Run(c, op, Profile(), tx.Options{Isolation: tx.Serializable}, retry(), nil, func(c context.Context, sc gen.TimedScope) error {
		var err error
		out, err = s.SettleTx(c, sc.Tx, lotID, sc.Operation.DecisionAt())
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

func (s Service) refund(c context.Context, t tx.Tx, lot d.Lot, amount int64, at time.Time) error {
	key, err := currencyKey(lot.Currency)
	if err != nil {
		return err
	}
	if err = s.Mail.LockRecipientsTx(c, t, []identity.PlayerID{lot.CurrentBuyer}); err != nil {
		return err
	}
	_, _, err = s.Mail.DeliverTx(c, t, refundMail(lot, lot.CurrentBuyer, amount, key, at))
	return err
}

func winnerMail(lot d.Lot, at time.Time) appi5.SettlementMailRequest {
	return appi5.SettlementMailRequest{
		Recipient:     lot.CurrentBuyer,
		SourceKind:    "AUCTION_WIN",
		SourceKey:     fmt.Sprintf("lot:%d:%d", lot.ID, lot.Revision),
		Title:         "Auction won",
		Sender:        "Auction House",
		Body:          "You won the auction. The item is attached.",
		PolicyVersion: d.PolicyID,
		Lines:         []grant.Line{{Kind: grant.StackItem, ItemID: lot.ItemID, Amount: lot.ItemNum}},
		At:            at,
	}
}

func settlementReply(lot d.Lot, delivered bool) map[string]any {
	reply := map[string]any{"lot_id": lot.ID, "status": string(lot.Status), "delivered": delivered}
	if lot.CurrentBuyer.Valid() {
		reply["winner"] = int64(lot.CurrentBuyer)
		reply["price"] = lot.CurrentPrice
		reply["item_id"] = lot.ItemID
		reply["item_num"] = lot.ItemNum
	}
	return reply
}

// LotSummary is one auction.lot.list row.
type LotSummary struct {
	LotID            int64  `json:"lot_id"`
	AuctionType      int64  `json:"auction_type"`
	Position         int64  `json:"position"`
	ItemID           int64  `json:"item_id"`
	ItemNum          int64  `json:"item_num"`
	CurrencyType     int64  `json:"currency_type"`
	StartPrice       int64  `json:"start_price"`
	CurrentPrice     int64  `json:"current_price"`
	CurrentBuyer     int64  `json:"current_buyer,omitempty"`
	CurrentBuyerName string `json:"current_buyer_name,omitempty"`
	StartAt          string `json:"start_at"`
	EndAt            string `json:"end_at"`
	Status           string `json:"status"`
	Revision         int64  `json:"revision"`
}

func summarise(lot d.Lot) LotSummary {
	return LotSummary{LotID: lot.ID, AuctionType: int64(lot.AuctionType), Position: lot.Position,
		ItemID: lot.ItemID, ItemNum: lot.ItemNum, CurrencyType: int64(lot.Currency),
		StartPrice: lot.StartPrice, CurrentPrice: lot.CurrentPrice, CurrentBuyer: int64(lot.CurrentBuyer),
		CurrentBuyerName: lot.CurrentBuyerName, StartAt: lot.StartAt.UTC().Format(time.RFC3339),
		EndAt: lot.EndAt.UTC().Format(time.RFC3339), Status: string(lot.Status), Revision: lot.Revision}
}

const (
	CommandCreate = "auction.lot.create"
	CommandCancel = "auction.lot.cancel"
	CommandSettle = "auction.lot.settle"
	ReadLotList   = "auction.lot.list"

	CodePayloadInvalid   = "AUCTION_INVALID_PAYLOAD"
	CodePositionBusy     = "AUCTION_POSITION_BUSY"
	CodeLotRefused       = "AUCTION_LOT_REFUSED"
	CodeLotNotDue        = "AUCTION_LOT_NOT_DUE"
	ReadDefaultLimit     = 50
	ReadMaximumLimit     = 200
	maximumItemPerLot    = 1_000_000
	maxOperatorTimeValue = int64(1) << 40
)

// Module is the auction operator surface: create, cancel and settle a lot, and
// list lots for the GUI.
func Module() operator.Module {
	return operator.Module{
		ID: "auction", Title: "Auction", Role: operator.RoleRoot, LogChannel: "auction",
		Screen: operator.Screen{Tab: "Commerce", Columns: []string{"lot_id", "auction_type", "position", "item_id", "item_num",
			"currency_type", "start_price", "current_price", "current_buyer", "status", "start_at", "end_at"}},
		Commands: []operator.CommandSpec{
			{Name: CommandCreate, Class: operator.ClassLive, Help: "Open a global auction lot at a position (1-3); only one open lot per position.", Fields: []operator.Field{
				operator.NewField("auction_type", operator.FieldInt, true, "2 = global (the stock room hides the local type)").Bounded(2, 2),
				operator.NewField("position", operator.FieldInt, true, "auction slot 1-3 (misc auction_max_pos)").Bounded(1, d.MaxPositions),
				operator.NewField("item_id", operator.FieldInt, true, "awarded item id").Bounded(1, maxOperatorTimeValue),
				operator.NewField("item_num", operator.FieldInt, true, "awarded quantity").Bounded(1, maximumItemPerLot),
				operator.NewField("currency_type", operator.FieldInt, true, "1 = mana, 2 = crystal").Bounded(1, 2),
				operator.NewField("start_price", operator.FieldInt, true, "first acceptable bid; later bids need ceil(1.01 * price)").Bounded(1, d.MaxBidPrice),
				operator.NewField("start_at", operator.FieldInt, true, "open time, unix seconds").Bounded(1, maxOperatorTimeValue),
				operator.NewField("end_at", operator.FieldInt, true, "exclusive deadline, unix seconds").Bounded(1, maxOperatorTimeValue),
			}},
			{Name: CommandCancel, Class: operator.ClassLive, Help: "Cancel an open lot and mail the leading escrow back to its bidder.", Fields: []operator.Field{
				operator.NewField("lot_id", operator.FieldInt, true, "lot to cancel").Bounded(1, maxOperatorTimeValue),
			}},
			{Name: CommandSettle, Class: operator.ClassLive, Help: "Settle a lot at or after end_at; winner gets a mail entitlement, unsold lot closes.", Fields: []operator.Field{
				operator.NewField("lot_id", operator.FieldInt, true, "lot to settle").Bounded(1, maxOperatorTimeValue),
			}},
		},
		Reads: []operator.Read{
			{Name: ReadLotList, Help: "Auction lots newest first; the GUI list and create/settle result view.", Fields: []operator.Field{
				operator.NewField("auction_type", operator.FieldInt, false, "1 or 2; empty lists both").Bounded(1, 2),
				operator.NewField("limit", operator.FieldInt, false, "rows to read").Bounded(1, ReadMaximumLimit).WithDefault(ReadDefaultLimit),
			}},
		},
	}
}

// Commands binds the operator handlers and the list read.
type Commands struct {
	Service
	Runner     tx.Runner
	Operations operation.Factory
}

func (commands Commands) Handlers() map[string]operator.Handler {
	return map[string]operator.Handler{CommandCreate: commands.createHandler, CommandCancel: commands.cancelHandler, CommandSettle: commands.settleHandler}
}

func (commands Commands) Reads() map[string]operator.ReadHandler {
	return map[string]operator.ReadHandler{ReadLotList: commands.listHandler}
}

type createPayload struct {
	AuctionType  int64 `json:"auction_type"`
	Position     int64 `json:"position"`
	ItemID       int64 `json:"item_id"`
	ItemNum      int64 `json:"item_num"`
	CurrencyType int64 `json:"currency_type"`
	StartPrice   int64 `json:"start_price"`
	StartAt      int64 `json:"start_at"`
	EndAt        int64 `json:"end_at"`
}

type lotPayload struct {
	LotID int64 `json:"lot_id"`
}

func (commands Commands) createHandler(ctx context.Context, scope tx.Scope, command operator.Command) (any, error) {
	var payload createPayload
	if err := decodeStrict(command.Payload, &payload); err != nil {
		return nil, operator.Refuse(CodePayloadInvalid, err.Error(), nil)
	}
	lot, err := commands.CreateTx(ctx, scope.Tx, d.CreateRequest{
		AuctionType: d.AuctionType(payload.AuctionType), Position: payload.Position,
		ItemID: payload.ItemID, ItemNum: payload.ItemNum, Currency: d.CurrencyType(payload.CurrencyType),
		StartPrice: payload.StartPrice, StartAt: time.Unix(payload.StartAt, 0).UTC(), EndAt: time.Unix(payload.EndAt, 0).UTC(),
	}, scope.Operation.StartedAt.UTC())
	if err != nil {
		return nil, commandRefusal(err)
	}
	return summarise(lot), nil
}

func (commands Commands) cancelHandler(ctx context.Context, scope tx.Scope, command operator.Command) (any, error) {
	var payload lotPayload
	if err := decodeStrict(command.Payload, &payload); err != nil {
		return nil, operator.Refuse(CodePayloadInvalid, err.Error(), nil)
	}
	reply, err := commands.CancelTx(ctx, scope.Tx, payload.LotID, scope.Operation.StartedAt.UTC())
	if err != nil {
		return nil, commandRefusal(err)
	}
	return reply, nil
}

func (commands Commands) settleHandler(ctx context.Context, scope tx.Scope, command operator.Command) (any, error) {
	var payload lotPayload
	if err := decodeStrict(command.Payload, &payload); err != nil {
		return nil, operator.Refuse(CodePayloadInvalid, err.Error(), nil)
	}
	reply, err := commands.SettleTx(ctx, scope.Tx, payload.LotID, scope.Operation.StartedAt.UTC())
	if err != nil {
		return nil, commandRefusal(err)
	}
	return reply, nil
}

func (commands Commands) listHandler(ctx context.Context, values url.Values) (any, error) {
	limit := ReadDefaultLimit
	if raw := values.Get("limit"); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed < 1 || parsed > ReadMaximumLimit {
			return nil, operator.Refuse(operator.CodeReadInvalid, fmt.Sprintf("limit must be between 1 and %d", ReadMaximumLimit), nil)
		}
		limit = parsed
	}
	auctionType := d.AuctionType(0)
	if raw := values.Get("auction_type"); raw != "" {
		parsed, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || !d.AuctionType(parsed).Valid() {
			return nil, operator.Refuse(operator.CodeReadInvalid, "auction_type must be 1 or 2", nil)
		}
		auctionType = d.AuctionType(parsed)
	}
	if commands.Runner.DB == nil || commands.Store == nil {
		return nil, operator.ErrUnavailable
	}
	current, err := commands.Operations.New(policy.Set{})
	if err != nil {
		return nil, err
	}
	var lots []d.Lot
	_, err = commands.Runner.Run(ctx, current, auctionReadProfile(), tx.Options{Isolation: tx.RepeatableRead, ReadOnly: true}, tx.RetryPolicy{MaxAttempts: 1}, nil, func(ctx context.Context, scope tx.Scope) error {
		var readErr error
		lots, readErr = commands.Store.ListLotsTx(ctx, scope.Tx, auctionType, limit)
		return readErr
	})
	if err != nil {
		return nil, err
	}
	rows := make([]LotSummary, 0, len(lots))
	for _, lot := range lots {
		rows = append(rows, summarise(lot))
	}
	return map[string]any{"lots": rows}, nil
}

func commandRefusal(err error) error {
	switch {
	case errors.Is(err, d.ErrInvalid):
		return operator.Refuse(CodePayloadInvalid, err.Error(), nil)
	case errors.Is(err, d.ErrPositionBusy):
		return operator.Refuse(CodePositionBusy, "the position already has an open lot", nil)
	case errors.Is(err, d.ErrNotDue):
		return operator.Refuse(CodeLotNotDue, "the lot is still open; settle at or after end_at", nil)
	case errors.Is(err, d.ErrRefused):
		return operator.Refuse(CodeLotRefused, "the lot state does not allow this command", nil)
	case errors.Is(err, d.ErrUnavailable):
		return operator.ErrUnavailable
	}
	return err
}

func decodeStrict(raw json.RawMessage, target any) error {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	return decoder.Decode(target)
}

func auctionReadProfile() tx.Profile {
	return tx.Profile{Name: "commerce-auction-read", AcquireTimeout: 500 * time.Millisecond, LockTimeout: 500 * time.Millisecond, StatementTimeout: 1500 * time.Millisecond, TransactionTimeout: 2 * time.Second, CleanupTimeout: 500 * time.Millisecond, ReconcileTimeout: 500 * time.Millisecond, OperationTimeout: 3 * time.Second}
}
