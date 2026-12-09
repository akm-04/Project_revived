// Package skinshop owns the operator-controlled skin shop: MID 2980 info, MID
// 2981 purchase, and the tuning.skinshop operator writers/reads. Every purchase
// is one receipt-bound transaction on the canonical I5 money path.
package skinshop

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"time"

	gen "gxb.local/backend/v2/internal/application/generation"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/application/playerroot"
	"gxb.local/backend/v2/internal/domain/character"
	"gxb.local/backend/v2/internal/domain/economy"
	"gxb.local/backend/v2/internal/domain/grant"
	"gxb.local/backend/v2/internal/domain/identity"
	d "gxb.local/backend/v2/internal/domain/skinshop"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/policy"
	"gxb.local/backend/v2/internal/foundation/receipt"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// ResultSchema is the stored reply schema of a skin-shop purchase.
const ResultSchema = "gxb.skinshop.buy.v1"

// Store is the operator overlay port. The writer transaction locks the current
// revision through TuningCurrentTx before it appends the next one.
type Store interface {
	TuningCurrentTx(context.Context, tx.Queryer, bool) (TuningRevision, bool, error)
	TuningRevisionTx(context.Context, tx.Queryer, int64) (TuningRevision, bool, error)
	TuningHistoryTx(context.Context, tx.Queryer, int) ([]TuningRevision, error)
	InsertTuningRevisionTx(context.Context, tx.Tx, TuningRevision) error
}

// Content resolves the active revision the I5 exchange pins.
type Content interface {
	ActiveRevision(context.Context, tx.Queryer) (string, error)
}

type Fence interface {
	FenceActorTx(context.Context, tx.Tx, identity.ActorContext, time.Time) error
}

type Players interface {
	LockPlayerRootsTx(context.Context, tx.Tx, identity.LogicalServerID, []identity.PlayerID) ([]playerroot.Root, error)
}

// Exchange closes the debit and the skin grant in one canonical lock union.
type Exchange interface {
	PrepareMaterialExchangeGrantTx(context.Context, tx.Tx, identity.ActorContext, appi5.MaterialExchangeRequest, operation.Context) (*appi5.PreparedMaterialExchange, error)
	ApplyMaterialExchangeTx(context.Context, tx.Tx, *appi5.PreparedMaterialExchange) (appi5.MaterialExchangeResult, error)
}

// Grant is the I5 grant-only seam a stock scalar debit uses for its skin item.
type Grant interface {
	SettleGrantTx(context.Context, tx.Tx, identity.ActorContext, grant.Plan, operation.Context, appi5.GrantTxOptions) (appi5.GrantResult, error)
}

// ScalarDebiter is the canonical I5 scalar debit. The stock skin_coin and
// skin_fragment scalars are carried in the economy payload but are not yet
// settlement-enabled in the content catalogue, so the narrower scalar seam is
// used for them (the I5 owner's own lock and ledger writes).
type ScalarDebiter interface {
	LockEconomyOwnerTx(context.Context, tx.Tx, identity.PlayerID) error
	LockScalarTx(context.Context, tx.Tx, identity.PlayerID, string, time.Time) (economy.ScalarBalance, bool, error)
	SaveScalarTx(context.Context, tx.Tx, economy.ScalarBalance, bool) error
}

// Balances reads the ownership evidence before a purchase.
type Balances interface {
	ReadStackTx(context.Context, tx.Queryer, identity.PlayerID, int64) (economy.StackState, bool, error)
}

// Heroes is the Character owner's appearance seam.
type Heroes interface {
	FindHeroByOriginTx(context.Context, tx.Queryer, identity.PlayerID, int64) (character.Hero, bool, error)
	LockHeroByPartnerIDTx(context.Context, tx.Tx, identity.PlayerID, int64) (character.Hero, error)
	ListHeroSkinEntitlementsForPlayerTx(context.Context, tx.Queryer, identity.PlayerID) (map[int64][]character.HeroSkinEntitlement, error)
	SaveHeroSkinEntitlementTx(context.Context, tx.Tx, character.Hero, character.HeroSkinEntitlement, int64) error
}

type Receipts interface {
	FindTx(context.Context, tx.Queryer, receipt.Identity) (receipt.Receipt, bool, error)
	PutTx(context.Context, tx.Tx, receipt.Receipt) (receipt.PutResult, error)
}

// TuningRevision is one append-only row of operator_tuning_history for the
// skinshop overlay.
type TuningRevision struct {
	Revision     int64
	Document     d.Overlay
	Digest       string
	CommandKey   string
	Command      string
	RestoredFrom int64
	AppliedAt    time.Time
}

// Service is the skin-shop command owner.
type Service struct {
	Timed       gen.TimedRunner
	Fresh       tx.Queryer
	Content     Content
	Store       Store
	Fence       Fence
	Players     Players
	Exchange    Exchange
	Grant       Grant
	Scalars     ScalarDebiter
	Balances    Balances
	Heroes      Heroes
	Receipts    Receipts
	ReceiptRead receipt.Reader
	Catalog     d.Catalog
}

func (s Service) catalog() d.Catalog {
	if s.Catalog.Len() == 0 {
		return d.DefaultCatalog()
	}
	return s.Catalog
}

func (s Service) ready() bool {
	return s.Timed.Runner.DB != nil && s.Timed.Binder.Time != nil && s.Fresh != nil && s.Content != nil &&
		s.Store != nil && s.Fence != nil && s.Players != nil && s.Exchange != nil && s.Grant != nil &&
		s.Scalars != nil && s.Balances != nil && s.Heroes != nil && s.Receipts != nil && s.ReceiptRead != nil
}

func Profile() tx.Profile {
	return tx.Profile{Name: "skinshop", AcquireTimeout: 2 * time.Second, LockTimeout: 5 * time.Second, StatementTimeout: 10 * time.Second, TransactionTimeout: 30 * time.Second, CleanupTimeout: 2 * time.Second, ReconcileTimeout: 10 * time.Second, OperationTimeout: 60 * time.Second}
}

func retry() tx.RetryPolicy {
	return tx.RetryPolicy{MaxAttempts: 6, RetryDefiniteAbort: true, DefiniteAbortBackoffBase: 20 * time.Millisecond, DefiniteAbortBackoffMax: 160 * time.Millisecond}
}

func readProfile() tx.Profile {
	return tx.Profile{Name: "skinshop-read", AcquireTimeout: time.Second, LockTimeout: time.Second, StatementTimeout: 3 * time.Second, TransactionTimeout: 5 * time.Second, CleanupTimeout: time.Second, ReconcileTimeout: time.Second, OperationTimeout: 10 * time.Second}
}

// pin binds the active content revision when the caller did not already.
func (s Service) pin(c context.Context, op operation.Context) (operation.Context, error) {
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

// activeOverlay reads the newest overlay revision. A missing or invalid
// document falls back to the factory rules (F4 keep last good is enforced by
// the writer; a corrupt row still fails closed).
func (s Service) activeOverlay(c context.Context, q tx.Queryer) (d.Overlay, string, error) {
	catalog := s.catalog()
	revision, found, err := s.Store.TuningCurrentTx(c, q, false)
	if err != nil {
		return d.Overlay{}, "", err
	}
	if !found {
		return d.FactoryOverlay(), "", nil
	}
	if err := revision.Document.Validate(catalog); err != nil {
		return d.FactoryOverlay(), "", nil
	}
	return revision.Document, revision.Digest, nil
}

// InfoReply is the MID 2980 body the OTA client reads.
type InfoReply struct {
	Mode           string          `json:"mode"`
	VisibleIDs     []int64         `json:"visible_ids"`
	GlobalDiscount int64           `json:"global_discount"`
	Discount       map[int64]int64 `json:"discount"`
	Price          map[int64]int64 `json:"price"`
	Currency       map[int64]int64 `json:"currency"`
	WindowStart    int64           `json:"window_start"`
	WindowEnd      int64           `json:"window_end"`
}

// Body renders the exact MID 2980 body.
func (reply InfoReply) Body() map[string]any {
	return map[string]any{
		"mode": reply.Mode, "visible_ids": reply.VisibleIDs, "global_discount": reply.GlobalDiscount,
		"discount": reply.Discount, "price": reply.Price, "currency": reply.Currency,
		"window_start": reply.WindowStart, "window_end": reply.WindowEnd,
	}
}

// Info answers MID 2980 with the resolved overlay at the operation instant.
func (s Service) Info(ctx context.Context, _ identity.ActorContext, op operation.Context) (InfoReply, error) {
	if !s.ready() {
		return InfoReply{}, d.ErrUnavailable
	}
	var reply InfoReply
	_, _, err := s.Timed.Run(ctx, op, readProfile(), tx.Options{Isolation: tx.RepeatableRead, ReadOnly: true}, tx.RetryPolicy{MaxAttempts: 1}, nil, func(txctx context.Context, scope gen.TimedScope) error {
		overlay, _, err := s.activeOverlay(txctx, scope.Tx)
		if err != nil {
			return err
		}
		view := d.Resolve(scope.Operation.DecisionAt(), overlay, s.catalog())
		reply = InfoReply{
			Mode: view.Mode, VisibleIDs: view.VisibleIDs,
			GlobalDiscount: view.GlobalDiscount, Discount: view.Discount, Price: view.Price, Currency: view.Currency,
		}
		if !view.WindowStart.IsZero() {
			reply.WindowStart = view.WindowStart.Unix()
			reply.WindowEnd = view.WindowEnd.Unix()
		}
		return nil
	})
	if err != nil {
		return InfoReply{}, err
	}
	return reply, nil
}

// BuyReply is the MID 2981 body.
type BuyReply struct {
	Awards  []map[string]any `json:"awards"`
	SkinIDs map[string]any   `json:"skin_ids"`
}

type buyRequest struct {
	ID      int64 `json:"id"`
	SubType int64 `json:"sub_type"`
}

// Buy answers MID 2981 in one receipt-bound transaction: visibility, ownership,
// currency debit, skin item grant, Hero entitlement and the reply.
func (s Service) Buy(ctx context.Context, actor identity.ActorContext, id, subType int64, op operation.Context) (map[string]any, error) {
	if !s.ready() || !actor.PlayerID.Valid() || id <= 0 || op.ID.IsZero() || op.StartedAt.IsZero() {
		return nil, d.ErrInvalid
	}
	op, err := s.pin(ctx, op)
	if err != nil {
		return nil, err
	}
	request := buyRequest{ID: id, SubType: subType}
	fingerprint, err := receipt.FingerprintRequest(request)
	if err != nil {
		return nil, err
	}
	receiptID := receipt.Identity{OwnerKind: "player", OwnerKey: strconv.FormatInt(int64(actor.PlayerID), 10), Domain: "skinshop", Operation: "buy", SemanticKey: op.ID.String()}
	var out map[string]any
	_, _, err = s.Timed.Run(ctx, op, Profile(), tx.Options{Isolation: tx.Serializable}, retry(), nil, func(txctx context.Context, scope gen.TimedScope) error {
		at := scope.Operation.DecisionAt()
		if err := s.Fence.FenceActorTx(txctx, scope.Tx, actor, at); err != nil {
			return err
		}
		roots, err := s.Players.LockPlayerRootsTx(txctx, scope.Tx, actor.LogicalServerID, []identity.PlayerID{actor.PlayerID})
		if err != nil {
			return err
		}
		if len(roots) != 1 {
			return fmt.Errorf("%w: the canonical player root is unavailable", d.ErrUnavailable)
		}
		stored, found, err := s.Receipts.FindTx(txctx, scope.Tx, receiptID)
		if err != nil {
			return err
		}
		if found {
			if stored.RequestFingerprint != fingerprint {
				return &receipt.ConflictError{Identity: receiptID}
			}
			return json.Unmarshal(stored.ResultPayload, &out)
		}
		overlay, _, err := s.activeOverlay(txctx, scope.Tx)
		if err != nil {
			return err
		}
		view := d.Resolve(at, overlay, s.catalog())
		if !visible(view.VisibleIDs, id) {
			return d.ErrRefused
		}
		row, ok := s.catalog().Row(id)
		if !ok {
			return d.ErrRefused
		}
		price, err := d.EffectivePrice(row, overlay, subType)
		if err != nil {
			return err
		}
		heroPartnerID, owned, err := s.ownedSkin(txctx, scope.Tx, actor.PlayerID, row, at)
		if err != nil {
			return err
		}
		if owned {
			return d.ErrAlreadyOwned
		}
		// The Character lock is earlier in the global rank than the I5 debit, so
		// it must be taken before PrepareMaterialExchangeGrantTx.
		var locked *character.Hero
		if heroPartnerID > 0 {
			hero, lockErr := s.Heroes.LockHeroByPartnerIDTx(txctx, scope.Tx, actor.PlayerID, heroPartnerID)
			if lockErr != nil {
				return lockErr
			}
			locked = &hero
		}
		if err = s.debit(txctx, scope.Tx, actor, row, overlay, subType, price, at, scope.Operation.Operation()); err != nil {
			return err
		}
		if locked != nil {
			if err = s.grantEntitlement(txctx, scope.Tx, actor.PlayerID, *locked, row, at); err != nil {
				return err
			}
		}
		reply := BuyReply{
			Awards:  []map[string]any{{"table_id": row.ItemID, "item_num": int64(1), "is_partner": false, "to_stone": false}},
			SkinIDs: map[string]any{strconv.FormatInt(row.ModelID, 10): int64(-1)},
		}
		out = map[string]any{"awards": reply.Awards, "skin_ids": reply.SkinIDs}
		raw, err := json.Marshal(reply)
		if err != nil {
			return err
		}
		entry, err := receipt.New(scope.Operation.Operation(), receiptID, d.ReceiptClass, ResultSchema, raw, fingerprint)
		if err != nil {
			return err
		}
		entry.PolicyVersion, entry.ActorAccountUID, entry.ContextID = d.PolicyID, string(actor.AccountUID), actor.ContextID.UUID()
		_, err = s.Receipts.PutTx(txctx, scope.Tx, entry)
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

func visible(ids []int64, id int64) bool {
	for _, candidate := range ids {
		if candidate == id {
			return true
		}
	}
	return false
}

// ownedSkin reports the player's Hero partner id for the row's origin (0 when
// the Hero is not owned) and whether the skin is already owned through a durable
// entitlement or a backpack skin item.
func (s Service) ownedSkin(c context.Context, q tx.Queryer, player identity.PlayerID, row d.Row, at time.Time) (int64, bool, error) {
	entitlements, err := s.Heroes.ListHeroSkinEntitlementsForPlayerTx(c, q, player)
	if err != nil {
		return 0, false, err
	}
	for _, list := range entitlements {
		for _, entitlement := range list {
			if entitlement.ModelID == row.ModelID && entitlement.EffectiveAt(at) {
				return 0, true, nil
			}
		}
	}
	stack, found, err := s.Balances.ReadStackTx(c, q, player, row.ItemID)
	if err != nil {
		return 0, false, err
	}
	if found && stack.Quantity > 0 {
		return 0, true, nil
	}
	hero, found, err := s.Heroes.FindHeroByOriginTx(c, q, player, row.HeroID)
	if err != nil {
		return 0, false, err
	}
	if !found {
		return 0, false, nil
	}
	return hero.PartnerID, false, nil
}

func (s Service) grantEntitlement(c context.Context, t tx.Tx, player identity.PlayerID, hero character.Hero, row d.Row, at time.Time) error {
	old := hero.StateVersion
	hero.StateVersion++
	hero.UpdatedAt = at.UTC()
	entitlement := character.HeroSkinEntitlement{PlayerID: player, PartnerID: hero.PartnerID, ModelID: row.ModelID}
	return s.Heroes.SaveHeroSkinEntitlementTx(c, t, hero, entitlement, old)
}

// debit charges the effective currency. Crystal and the old-skin ticket close
// the debit and the skin grant in one I5 exchange; the two stock scalars whose
// content activation is still OWNER_REQUIRED use the I5 scalar row and a
// grant-only settlement.
func (s Service) debit(c context.Context, t tx.Tx, actor identity.ActorContext, row d.Row, overlay d.Overlay, subType, price int64, at time.Time, op operation.Context) error {
	plan := grant.Plan{
		PlayerID: actor.PlayerID,
		Source: grant.SourceIdentity{
			Domain: "skinshop", Operation: "buy", BusinessKey: op.ID.String(),
			Occurrence: op.ID.String(), PolicyVersion: d.PolicyID,
		},
		Lines: []grant.Line{{Kind: grant.StackItem, ItemID: row.ItemID, Amount: 1}},
	}
	if subType == d.CurrencyOldCoin {
		prepared, err := s.Exchange.PrepareMaterialExchangeGrantTx(c, t, actor, appi5.MaterialExchangeRequest{
			Cost:        appi5.MaterialCost{Stacks: []appi5.StackMaterialCost{{ItemID: d.SkinTicketItemID, Amount: price}}},
			Restoration: plan,
		}, op)
		if err != nil {
			return err
		}
		_, err = s.Exchange.ApplyMaterialExchangeTx(c, t, prepared)
		return err
	}
	resourceKey, ok := scalarKey(subType)
	if !ok {
		return d.ErrRefused
	}
	if subType == d.CurrencySkinFragment {
		if err := s.Scalars.LockEconomyOwnerTx(c, t, actor.PlayerID); err != nil {
			return err
		}
		if err := s.debitFragments(c, t, actor.PlayerID, row, overlay, price, at); err != nil {
			return err
		}
		_, err := s.Grant.SettleGrantTx(c, t, actor, plan, op, appi5.GrantTxOptions{})
		return err
	}
	if subType == d.CurrencyCrystal {
		prepared, err := s.Exchange.PrepareMaterialExchangeGrantTx(c, t, actor, appi5.MaterialExchangeRequest{
			Cost:        appi5.MaterialCost{Scalars: []appi5.ScalarMaterialCost{{ResourceKey: resourceKey, Amount: price}}},
			Restoration: plan,
		}, op)
		if err != nil {
			return err
		}
		_, err = s.Exchange.ApplyMaterialExchangeTx(c, t, prepared)
		return err
	}
	if err := s.Scalars.LockEconomyOwnerTx(c, t, actor.PlayerID); err != nil {
		return err
	}
	balance, found, err := s.Scalars.LockScalarTx(c, t, actor.PlayerID, resourceKey, at)
	if err != nil {
		return err
	}
	if !found || balance.Amount < price {
		return economy.InsufficientBalance(resourceKey)
	}
	balance.Amount -= price
	balance.StateVersion++
	balance.UpdatedAt = at.UTC()
	if err = s.Scalars.SaveScalarTx(c, t, balance, found); err != nil {
		return err
	}
	_, err = s.Grant.SettleGrantTx(c, t, actor, plan, op, appi5.GrantTxOptions{})
	return err
}

// debitFragments charges a fragment price. The stock client offers to complete a
// short fragment balance with skin coins at the row's coin rate
// (SkinShopDetailAlertWindow.lua:232-259), so the server takes what the player
// has and charges the rest in coins at the same ratio.
func (s Service) debitFragments(c context.Context, t tx.Tx, player identity.PlayerID, row d.Row, overlay d.Overlay, price int64, at time.Time) error {
	balance, found, err := s.Scalars.LockScalarTx(c, t, player, "skin_fragment", at)
	if err != nil {
		return err
	}
	taken := int64(0)
	if found {
		taken = min(balance.Amount, price)
	}
	if taken > 0 {
		balance.Amount -= taken
		balance.StateVersion++
		balance.UpdatedAt = at.UTC()
		if err = s.Scalars.SaveScalarTx(c, t, balance, true); err != nil {
			return err
		}
	}
	missing := price - taken
	if missing == 0 {
		return nil
	}
	coinPrice, err := d.EffectivePrice(row, overlay, d.CurrencySkinCoin)
	if err != nil {
		return economy.InsufficientBalance("skin_fragment")
	}
	owed := coinPrice * missing / price
	if owed <= 0 {
		return economy.InsufficientBalance("skin_fragment")
	}
	coin, found, err := s.Scalars.LockScalarTx(c, t, player, "skin_coin", at)
	if err != nil {
		return err
	}
	if !found || coin.Amount < owed {
		return economy.InsufficientBalance("skin_coin")
	}
	coin.Amount -= owed
	coin.StateVersion++
	coin.UpdatedAt = at.UTC()
	return s.Scalars.SaveScalarTx(c, t, coin, true)
}

func scalarKey(subType int64) (string, bool) {
	switch subType {
	case d.CurrencyCrystal:
		return "crystal", true
	case d.CurrencySkinCoin:
		return "skin_coin", true
	case d.CurrencySkinFragment:
		return "skin_fragment", true
	}
	return "", false
}
