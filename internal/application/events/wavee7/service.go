// Package wavee7 applies the Wave E7 asset events 1136 (level charge gift),
// 1156 (five-star cultivation plan) and 1166 (growth fund) on the shared event
// foundation. Each child owns its MID 229 details, its MID 231 claim gates, and
// the commerceprivilege tap resolver for the event charge ids the base store
// catalogue does not list.
package wavee7

import (
	"context"
	"time"

	appevents "gxb.local/backend/v2/internal/application/events"
	"gxb.local/backend/v2/internal/domain/character"
	"gxb.local/backend/v2/internal/domain/events"
	"gxb.local/backend/v2/internal/domain/grant"
	"gxb.local/backend/v2/internal/domain/identity"
	dp "gxb.local/backend/v2/internal/domain/privilege"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// Occurrences is the events owner's active-occurrence read.
type Occurrences interface {
	ActiveOccurrenceTx(context.Context, tx.Queryer, int64, int64, time.Time) (*events.Occurrence, error)
}

// Gifts expands a pinned content revision's gift row into reward lines.
type Gifts interface {
	GiftTxAtRevision(context.Context, tx.Queryer, string, int64) ([]events.RewardLine, bool, error)
}

// Purchases is the shared commerceprivilege per-product read port.
type Purchases interface {
	PlayerProductCountsTx(context.Context, tx.Queryer, identity.PlayerID, time.Time, time.Time, []int64) (map[int64]int64, error)
}

// Claims reads the claimed rows of the shared ledger.
type Claims interface {
	ClaimsForPlayerTx(context.Context, tx.Queryer, int64, int64, int) ([]appevents.Claim, error)
}

// Levels reads the actor's level through the caller's transaction.
type Levels interface {
	PlayerLevelTx(context.Context, tx.Queryer, identity.PlayerID) (int64, bool, error)
}

// Spends is the typed-economy spend ledger read port.
type Spends interface {
	SpendWindowTx(context.Context, tx.Queryer, identity.PlayerID, string, time.Time, time.Time) (int64, error)
}

// Heroes lists the player's owned heroes.
type Heroes interface {
	ListHeroesTx(context.Context, tx.Queryer, identity.PlayerID) ([]character.Hero, error)
}

// LifetimeCharges is the canonical lifetime charge read port.
type LifetimeCharges interface {
	LifetimeChargeTx(context.Context, tx.Queryer, identity.PlayerID) (int64, bool, error)
}

// HeroStones resolves a hero table id to its client stone item
// (xyd.tables.hero:stoneID) on the caller-pinned content revision.
type HeroStones interface {
	HeroStoneTx(context.Context, tx.Queryer, string, int64) (int64, bool, error)
}

// EventPackResolver is the commerceprivilege tap seam.
type EventPackResolver interface {
	ResolveEventPackTx(context.Context, tx.Tx, identity.ActorContext, int64, string, time.Time, operation.Context) (dp.ChargeProduct, []grant.Line, error)
}

// PackResolver is one child's tap arm: it owns a disjoint charge-id set.
type PackResolver interface {
	OwnsCharge(int64) bool
	ResolveEventPackTx(context.Context, tx.Tx, identity.ActorContext, int64, string, time.Time, operation.Context) (dp.ChargeProduct, []grant.Line, error)
}

// Router dispatches an event charge id to the family that owns it and leaves
// every other id to the composition's existing resolver.
type Router struct {
	Resolvers []PackResolver
	Fallback  EventPackResolver
}

func (r Router) ResolveEventPackTx(ctx context.Context, t tx.Tx, a identity.ActorContext, chargeID int64, revision string, at time.Time, op operation.Context) (dp.ChargeProduct, []grant.Line, error) {
	for _, resolver := range r.Resolvers {
		if resolver != nil && resolver.OwnsCharge(chargeID) {
			return resolver.ResolveEventPackTx(ctx, t, a, chargeID, revision, at, op)
		}
	}
	if r.Fallback != nil {
		return r.Fallback.ResolveEventPackTx(ctx, t, a, chargeID, revision, at, op)
	}
	return dp.ChargeProduct{}, nil, dp.ErrChargeRefused
}

func running(occurrence *events.Occurrence, at time.Time) bool {
	return occurrence != nil && occurrence.State(at) == events.PhaseRunning
}

// paidCountsTx counts the player's paid rows per charge id inside the
// occurrence window. An empty or inverted window is zero.
func paidCountsTx(ctx context.Context, q tx.Queryer, purchases Purchases, playerID identity.PlayerID, occurrence events.Occurrence, at time.Time, chargeIDs []int64) (map[int64]int64, error) {
	counts := make(map[int64]int64, len(chargeIDs))
	to := at
	if occurrence.EndsAt != nil && occurrence.EndsAt.Before(to) {
		to = *occurrence.EndsAt
	}
	if !to.After(occurrence.StartsAt) {
		return counts, nil
	}
	return purchases.PlayerProductCountsTx(ctx, q, playerID, occurrence.StartsAt, to, chargeIDs)
}

// splitPackLines separates crystal (paid by the product's own diamond value)
// from the remaining gift lines so crystal is never granted twice.
func splitPackLines(rewards []events.RewardLine) ([]events.RewardLine, int64, bool, error) {
	out := make([]events.RewardLine, 0, len(rewards))
	crystal := int64(0)
	hasHero := false
	for _, line := range rewards {
		switch line.Kind {
		case events.RewardKindCurrency:
			if line.ResourceKey == "crystal" {
				crystal += line.Amount
				continue
			}
			out = append(out, line)
		case events.RewardKindItem:
			out = append(out, line)
		case events.RewardKindHero:
			hasHero = true
			out = append(out, line)
		default:
			return nil, 0, false, appevents.ErrUnavailable
		}
	}
	return out, crystal, hasHero, nil
}

func fungiblePackLines(rewards []events.RewardLine) ([]grant.Line, error) {
	lines := make([]grant.Line, 0, len(rewards))
	for _, line := range rewards {
		switch line.Kind {
		case events.RewardKindCurrency:
			lines = append(lines, grant.Line{Kind: grant.ScalarCurrency, ResourceKey: line.ResourceKey, Amount: line.Amount})
		case events.RewardKindItem:
			lines = append(lines, grant.Line{Kind: grant.StackItem, ItemID: line.ItemID, Amount: line.Amount})
		default:
			return nil, appevents.ErrUnavailable
		}
	}
	return lines, nil
}

// packGrant expands a gift and turns it into the tap's product diamond plus the
// non-crystal fungible lines, routing hero lines through ChoiceGrant exactly
// like the shared Wave E4 resolver.
func packGrantTx(ctx context.Context, gifts Gifts, choice appevents.ChoiceGrant, t tx.Tx, actor identity.ActorContext, op operation.Context, revision string, giftID int64) (int64, []grant.Line, error) {
	lines, expanded, err := gifts.GiftTxAtRevision(ctx, t, revision, giftID)
	if err != nil {
		return 0, nil, err
	}
	if !expanded || len(lines) == 0 {
		return 0, nil, appevents.ErrCatalogueMissing
	}
	nonCrystal, crystal, hasHero, err := splitPackLines(lines)
	if err != nil || crystal <= 0 || len(nonCrystal) == 0 {
		return 0, nil, appevents.ErrUnavailable
	}
	if hasHero {
		_, fungible, err := choice.ResolveLinesTx(ctx, t, actor, op, nonCrystal, revision)
		if err != nil {
			return 0, nil, err
		}
		return crystal, fungible, nil
	}
	fungible, err := fungiblePackLines(nonCrystal)
	if err != nil {
		return 0, nil, err
	}
	return crystal, fungible, nil
}
