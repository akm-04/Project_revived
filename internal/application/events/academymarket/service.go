// Package academymarket applies event 1185's Academy Supermarket
// (I11A_EVENTS_WAVE_E5_V1 section 1.2) as an EA-17 MINIGAME module: the exact
// MID 229 details, the read-only MID 2762 cart, the MID 2763/2764/2766 cart
// mutations, the MID 2765 bill and the settlement/purge arm. Every mutation
// runs through the shared MutationRunner and ChoiceGrant seams.
package academymarket

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"time"

	appevents "gxb.local/backend/v2/internal/application/events"
	gen "gxb.local/backend/v2/internal/application/generation"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/academymarket"
	"gxb.local/backend/v2/internal/domain/events/skinrun"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/eventwavee5"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

const (
	addAction    = "market_add"
	removeAction = "market_remove"
	clearAction  = "market_clear"
	payAction    = "market_pay"
	addSchema    = "gxb.events.academymarket.cart.v1"
	removeSchema = "gxb.events.academymarket.cart.v1"
	clearSchema  = "gxb.events.academymarket.cart.v1"
	paySchema    = "gxb.events.academymarket.pay.v1"
)

// Store is the event 1185 cart and buy-counter port.
type Store interface {
	ReadMarketCartTx(context.Context, tx.Queryer, int64, identity.PlayerID) (d.Cart, bool, error)
	LockMarketCartTx(context.Context, tx.Tx, int64, identity.PlayerID, d.Cart, time.Time) (d.Cart, error)
	SaveMarketCartTx(context.Context, tx.Tx, int64, identity.PlayerID, d.Cart, time.Time) error
	ReadMarketPlayerBuysTx(context.Context, tx.Queryer, int64, identity.PlayerID) (map[int64]int64, error)
	LockMarketPlayerBuysTx(context.Context, tx.Tx, int64, identity.PlayerID, []int64, time.Time) (map[int64]int64, error)
	SaveMarketPlayerBuysTx(context.Context, tx.Tx, int64, identity.PlayerID, map[int64]int64, time.Time) error
	ReadMarketServerBuysTx(context.Context, tx.Queryer, int64) (map[int64]int64, error)
	LockMarketServerBuysTx(context.Context, tx.Tx, int64, []int64, time.Time) (map[int64]int64, error)
	SaveMarketServerBuysTx(context.Context, tx.Tx, int64, map[int64]int64, time.Time) error
	PurgeMarketSettledTx(context.Context, tx.Tx, time.Time, int) (int64, error)
}

// Runs reads the catalogue of an occurrence's pinned run (rule 6c).
type Runs interface {
	SkinRunTx(context.Context, tx.Queryer, int64) (*skinrun.Stored, error)
}

// Child is the event 1185 module. Mutations is a pointer so composition can
// attach the shared runner after the module list exists.
type Child struct {
	Store     Store
	Grant     appevents.ChoiceGrant
	Mutations *appevents.MutationRunner
	Runs      Runs
}

// itemsForOccurrenceTx returns the goods a running occurrence serves: the
// catalogue its pinned run carries, or the shipped default rows when it has no
// pin (rule 5: existing occurrences keep today's behaviour).
func (c *Child) itemsForOccurrenceTx(ctx context.Context, q tx.Queryer, occurrence events.Occurrence) ([]eventwavee5.MarketItem, error) {
	if occurrence.RunID == nil {
		return d.Items(), nil
	}
	if c.Runs == nil {
		return nil, d.ErrUnavailable
	}
	stored, err := c.Runs.SkinRunTx(ctx, q, *occurrence.RunID)
	if err != nil {
		return nil, err
	}
	if stored == nil || stored.ActivityID != d.ActivityID {
		return nil, d.ErrUnavailable
	}
	if occurrence.RunSHA256 == nil || stored.SHA256 != *occurrence.RunSHA256 {
		return nil, d.ErrUnavailable
	}
	return skinrun.MarketCatalogueOf(stored.Definition)
}

func (c *Child) detailsReady() bool {
	return c != nil && c.Store != nil
}

func (c *Child) mutationReady() bool {
	return c.detailsReady() && c.Mutations != nil
}

func (c *Child) payReady() bool {
	return c.mutationReady() && c.Grant.Exchange != nil && c.Grant.Grants != nil
}

// DetailsTx builds the stock MID 229 item_states object from indexed reads.
func (c *Child) DetailsTx(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, at time.Time) (map[string]any, error) {
	if !c.detailsReady() || q == nil || !playerID.Valid() || occurrence.ID <= 0 || at.IsZero() || occurrence.ActivityID != d.ActivityID {
		return nil, d.ErrInvalid
	}
	selfBuys, err := c.Store.ReadMarketPlayerBuysTx(ctx, q, occurrence.ID, playerID)
	if err != nil {
		return nil, err
	}
	allBuys, err := c.Store.ReadMarketServerBuysTx(ctx, q, occurrence.ID)
	if err != nil {
		return nil, err
	}
	items, err := c.itemsForOccurrenceTx(ctx, q, occurrence)
	if err != nil {
		return nil, err
	}
	return map[string]any{"item_states": d.ItemStatesWith(items, selfBuys, allBuys)}, nil
}

// CheckCatalogueTx is the pinned-catalogue gate. The market grants its slot
// items and heroes through the same event grant resolver that fails closed when
// the pinned revision lacks one, so the gate only proves the pin is present.
func (c *Child) CheckCatalogueTx(_ context.Context, q tx.Queryer, activityID int64, revision string) error {
	if c == nil || q == nil || activityID != d.ActivityID || revision == "" {
		return appevents.ErrCatalogueMissing
	}
	return nil
}

// GetCart answers MID 2762 in a read-only transaction: the cart plus both buy
// counter vectors, which the cart and bill windows index.
func (c *Child) GetCart(ctx context.Context, actor identity.ActorContext, op operation.Context) (map[string]any, error) {
	if !c.mutationReady() || !actor.PlayerID.Valid() || !actor.LogicalServerID.Valid() {
		return nil, appevents.ErrUnavailable
	}
	var out map[string]any
	_, _, err := c.Mutations.Timed.Run(ctx, op, appevents.ClaimProfile(), tx.Options{Isolation: tx.RepeatableRead, ReadOnly: true},
		tx.RetryPolicy{MaxAttempts: 1}, nil, func(ctx context.Context, scope gen.TimedScope) error {
			at := scope.Operation.DecisionAt()
			occurrence, err := c.Mutations.Events.ClaimOccurrenceTx(ctx, scope.Tx, int64(actor.LogicalServerID), d.ActivityID, at)
			if err != nil {
				return err
			}
			if occurrence == nil || occurrence.State(at) != events.PhaseRunning {
				return appevents.ErrClaimRejected
			}
			cart, found, err := c.Store.ReadMarketCartTx(ctx, scope.Tx, occurrence.ID, actor.PlayerID)
			if err != nil {
				return err
			}
			if !found {
				cart = d.Cart{}
			}
			selfBuys, err := c.Store.ReadMarketPlayerBuysTx(ctx, scope.Tx, occurrence.ID, actor.PlayerID)
			if err != nil {
				return err
			}
			allBuys, err := c.Store.ReadMarketServerBuysTx(ctx, scope.Tx, occurrence.ID)
			if err != nil {
				return err
			}
			items, err := c.itemsForOccurrenceTx(ctx, scope.Tx, *occurrence)
			if err != nil {
				return err
			}
			out = d.ReplyWith(items, cart, selfBuys, allBuys)
			return nil
		})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// AddToCart settles MID 2763.
func (c *Child) AddToCart(ctx context.Context, actor identity.ActorContext, slotID, num int64, op operation.Context) (map[string]any, error) {
	if !c.mutationReady() || slotID <= 0 || num <= 0 {
		return nil, appevents.ErrClaimMalformed
	}
	return c.cartMutation(ctx, actor, op, addAction, addSchema, map[string]any{"slot_id": slotID, "num": num},
		func(ctx context.Context, scope appevents.MutationScope, at time.Time, cart d.Cart, items []eventwavee5.MarketItem) (d.Cart, error) {
			selfBuys, err := c.Store.ReadMarketPlayerBuysTx(ctx, scope.Tx, scope.Occurrence.ID, scope.Actor.PlayerID)
			if err != nil {
				return nil, err
			}
			allBuys, err := c.Store.ReadMarketServerBuysTx(ctx, scope.Tx, scope.Occurrence.ID)
			if err != nil {
				return nil, err
			}
			next, err := d.AddToCartWith(items, cart, slotID, num, selfBuys[slotID], allBuys[slotID])
			if err != nil {
				return nil, claimError(err)
			}
			return next, nil
		})
}

// RemoveFromCart settles MID 2766.
func (c *Child) RemoveFromCart(ctx context.Context, actor identity.ActorContext, slotID, num int64, op operation.Context) (map[string]any, error) {
	if !c.mutationReady() || slotID <= 0 || num <= 0 {
		return nil, appevents.ErrClaimMalformed
	}
	return c.cartMutation(ctx, actor, op, removeAction, removeSchema, map[string]any{"slot_id": slotID, "num": num},
		func(ctx context.Context, scope appevents.MutationScope, at time.Time, cart d.Cart, _ []eventwavee5.MarketItem) (d.Cart, error) {
			next, err := d.RemoveFromCart(cart, slotID, num)
			if err != nil {
				return nil, claimError(err)
			}
			return next, nil
		})
}

// ClearCart settles MID 2764.
func (c *Child) ClearCart(ctx context.Context, actor identity.ActorContext, op operation.Context) (map[string]any, error) {
	if !c.mutationReady() {
		return nil, appevents.ErrUnavailable
	}
	return c.cartMutation(ctx, actor, op, clearAction, clearSchema, nil,
		func(ctx context.Context, scope appevents.MutationScope, at time.Time, cart d.Cart, _ []eventwavee5.MarketItem) (d.Cart, error) {
			return d.ClearCart(), nil
		})
}

func (c *Child) cartMutation(ctx context.Context, actor identity.ActorContext, op operation.Context, action, schema string,
	parameters map[string]any, apply func(context.Context, appevents.MutationScope, time.Time, d.Cart, []eventwavee5.MarketItem) (d.Cart, error)) (map[string]any, error) {
	raw := json.RawMessage("{}")
	if parameters != nil {
		encoded, err := json.Marshal(parameters)
		if err != nil {
			return nil, err
		}
		raw = encoded
	}
	mutation := appevents.MutationRequest{ActivityID: d.ActivityID, Action: action, Parameters: raw,
		ResultSchema: schema, PolicyVersion: d.PolicyID}
	out, err := c.Mutations.Run(ctx, actor, op, mutation, func(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
		if err := c.running(scope); err != nil {
			return nil, err
		}
		at := scope.TimedOperation.DecisionAt()
		cart, err := c.Store.LockMarketCartTx(ctx, scope.Tx, scope.Occurrence.ID, scope.Actor.PlayerID, d.Cart{}, at)
		if err != nil {
			return nil, err
		}
		items, err := c.itemsForOccurrenceTx(ctx, scope.Tx, scope.Occurrence)
		if err != nil {
			return nil, err
		}
		next, err := apply(ctx, scope, at, cart, items)
		if err != nil {
			return nil, err
		}
		if err := c.Store.SaveMarketCartTx(ctx, scope.Tx, scope.Occurrence.ID, scope.Actor.PlayerID, next, at); err != nil {
			return nil, err
		}
		selfBuys, err := c.Store.ReadMarketPlayerBuysTx(ctx, scope.Tx, scope.Occurrence.ID, scope.Actor.PlayerID)
		if err != nil {
			return nil, err
		}
		allBuys, err := c.Store.ReadMarketServerBuysTx(ctx, scope.Tx, scope.Occurrence.ID)
		if err != nil {
			return nil, err
		}
		return json.Marshal(d.ReplyWith(items, next, selfBuys, allBuys))
	})
	if err != nil {
		return nil, err
	}
	return decodeReply(out)
}

// PayBill settles MID 2765: lock the cart, the personal and the server counters
// for its slots, validate every cap and coupon rule, debit and grant the bill,
// advance both counters and empty the cart.
func (c *Child) PayBill(ctx context.Context, actor identity.ActorContext, couponNum int64, op operation.Context) (map[string]any, error) {
	if !c.payReady() || couponNum < 0 || couponNum > d.CouponMax {
		return nil, appevents.ErrClaimMalformed
	}
	parameters, err := json.Marshal(map[string]any{"coupon_num": couponNum})
	if err != nil {
		return nil, err
	}
	mutation := appevents.MutationRequest{ActivityID: d.ActivityID, Action: payAction, Parameters: parameters,
		ResultSchema: paySchema, PolicyVersion: d.PolicyID}
	raw, err := c.Mutations.Run(ctx, actor, op, mutation, func(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
		if err := c.running(scope); err != nil {
			return nil, err
		}
		at := scope.TimedOperation.DecisionAt()
		items, err := c.itemsForOccurrenceTx(ctx, scope.Tx, scope.Occurrence)
		if err != nil {
			return nil, err
		}
		cart, err := c.Store.LockMarketCartTx(ctx, scope.Tx, scope.Occurrence.ID, scope.Actor.PlayerID, d.Cart{}, at)
		if err != nil {
			return nil, err
		}
		if len(cart) == 0 {
			return nil, appevents.ErrClaimRejected
		}
		slots := cartSlots(cart)
		selfBuys, err := c.Store.LockMarketPlayerBuysTx(ctx, scope.Tx, scope.Occurrence.ID, scope.Actor.PlayerID, slots, at)
		if err != nil {
			return nil, err
		}
		allBuys, err := c.Store.LockMarketServerBuysTx(ctx, scope.Tx, scope.Occurrence.ID, slots, at)
		if err != nil {
			return nil, err
		}
		quote, err := d.QuoteBillWith(items, cart, selfBuys, allBuys, couponNum)
		if err != nil {
			return nil, claimError(err)
		}
		cost := appi5.MaterialCost{Scalars: []appi5.ScalarMaterialCost{{ResourceKey: "crystal", Amount: quote.Net}}}
		if couponNum > 0 {
			cost.Stacks = []appi5.StackMaterialCost{{ItemID: d.CouponItemID, Amount: couponNum}}
		}
		lines := make([]events.RewardLine, 0, len(quote.Lines))
		for _, line := range quote.Lines {
			kind := events.RewardKindItem
			if line.Hero {
				kind = events.RewardKindHero
			}
			lines = append(lines, events.RewardLine{Kind: kind, ItemID: line.ItemID, Amount: line.Num})
		}
		businessKey := "wavee5:market:" + scope.GrantOperation.ID.String()
		awards, err := c.Grant.SettlePurchaseTx(ctx, scope.Tx, scope.Actor, scope.GrantOperation, &scope.Occurrence, lines, cost,
			scope.ContentRevision, businessKey, false)
		if err != nil {
			return nil, err
		}
		nextSelf := make(map[int64]int64, len(selfBuys))
		nextServer := make(map[int64]int64, len(allBuys))
		for slotID, quantity := range cart {
			nextSelf[slotID] = selfBuys[slotID] + quantity
			nextServer[slotID] = allBuys[slotID] + quantity
		}
		if err := c.Store.SaveMarketPlayerBuysTx(ctx, scope.Tx, scope.Occurrence.ID, scope.Actor.PlayerID, nextSelf, at); err != nil {
			return nil, err
		}
		if err := c.Store.SaveMarketServerBuysTx(ctx, scope.Tx, scope.Occurrence.ID, nextServer, at); err != nil {
			return nil, err
		}
		if err := c.Store.SaveMarketCartTx(ctx, scope.Tx, scope.Occurrence.ID, scope.Actor.PlayerID, d.ClearCart(), at); err != nil {
			return nil, err
		}
		mergedSelf := mergeCounts(selfBuys, nextSelf)
		mergedServer := mergeCounts(allBuys, nextServer)
		return json.Marshal(map[string]any{
			"awards": awards, "cart_info": d.CartInfo(d.ClearCart()), "item_states": d.ItemStatesWith(items, mergedSelf, mergedServer),
		})
	})
	if err != nil {
		return nil, err
	}
	return decodeReply(raw)
}

func (c *Child) running(scope appevents.MutationScope) error {
	at := scope.TimedOperation.DecisionAt()
	if scope.Occurrence.ID <= 0 || scope.Occurrence.ActivityID != d.ActivityID ||
		scope.Occurrence.State(at) != events.PhaseRunning || scope.Definition.Body.Archetype != events.ArchetypeMinigame {
		return appevents.ErrClaimRejected
	}
	return nil
}

func cartSlots(cart d.Cart) []int64 {
	slots := make([]int64, 0, len(cart))
	for slotID := range cart {
		slots = append(slots, slotID)
	}
	sort.Slice(slots, func(left, right int) bool { return slots[left] < slots[right] })
	return slots
}

func mergeCounts(before, after map[int64]int64) map[int64]int64 {
	out := make(map[int64]int64, len(before)+len(after))
	for slotID, count := range before {
		out[slotID] = count
	}
	for slotID, count := range after {
		out[slotID] = count
	}
	return out
}

func claimError(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, d.ErrRefused):
		return appevents.ErrClaimRejected
	case errors.Is(err, d.ErrInvalid):
		return appevents.ErrClaimMalformed
	default:
		return err
	}
}

func decodeReply(raw json.RawMessage) (map[string]any, error) {
	var body map[string]any
	if err := json.Unmarshal(raw, &body); err != nil {
		return nil, appevents.ErrUnavailable
	}
	return body, nil
}

// SettleMinigameTx settles nothing: the cart simply expires with the occurrence.
func (c *Child) SettleMinigameTx(ctx context.Context, t tx.Tx, occurrence events.Occurrence, at time.Time) error {
	if !c.detailsReady() || t == nil || occurrence.ID <= 0 || at.IsZero() || occurrence.ActivityID != d.ActivityID {
		return d.ErrInvalid
	}
	return nil
}

// PurgeMinigameTx deletes one bounded batch of cart and counter rows 15 days
// after their occurrence settled.
func (c *Child) PurgeMinigameTx(ctx context.Context, t tx.Tx, settledBefore time.Time, limit int) (int64, error) {
	if !c.detailsReady() || t == nil || settledBefore.IsZero() || limit <= 0 {
		return 0, d.ErrInvalid
	}
	return c.Store.PurgeMarketSettledTx(ctx, t, settledBefore, limit)
}

var (
	_ appevents.ActivityDetailBuilder = (*Child)(nil)
	_ appevents.MinigameChild         = (*Child)(nil)
	_ appevents.CatalogueReadiness    = (*Child)(nil)
)
