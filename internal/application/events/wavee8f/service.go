// Package wavee8f applies Wave E8F's two commerce-independent skin warm-up
// events: 1189 (pre-order) and 1190 (official sale). Both are EA-17
// transactional MINIGAME modules over the shared event foundation: MID 229
// exact details, the MID 231 claim and the catalogue gate. Their counters come
// from the commerceprivilege charge ledger and player_event_claims; the pair
// keeps no state table of its own.
package wavee8f

import (
	"context"
	"fmt"
	"time"

	appevents "gxb.local/backend/v2/internal/application/events"
	"gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/wavee8f"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// Occurrences reads the newest occurrence of one activity that has started,
// ENDED and ARCHIVED included, excluding cancelled rows. The sale window uses
// it to price the discount the finished pre-order run earned.
type Occurrences interface {
	ClaimOccurrenceTx(context.Context, tx.Queryer, int64, int64, time.Time) (*events.Occurrence, error)
}

// Gifts expands a pinned content revision's gift row into reward lines.
type Gifts interface {
	GiftTxAtRevision(context.Context, tx.Queryer, string, int64) ([]events.RewardLine, bool, error)
}

// Child is one window's module: the same child serves exact MID 229 details,
// the pinned catalogue gate and the MID 231 transactional claim arm.
type Child struct {
	ActivityID   int64
	Occurrences  Occurrences
	Charges      appevents.ChargeReads
	Gifts        Gifts
	Entitlements appevents.Entitlements
}

// ActivityIDs are the two client activity ids this package serves.
func ActivityIDs() []int64 {
	return []int64{d.PreorderActivityID, d.SaleActivityID}
}

// Module is one activity's entry in the composition root's module list.
func Module(child Child) appevents.Module {
	return appevents.Module{
		ActivityID:          child.ActivityID,
		Archetype:           events.ArchetypeMinigame,
		Details:             child,
		Minigame:            child,
		TransactionalClaims: child,
		Catalogue:           child,
	}
}

func (c Child) ready() bool {
	return c.ActivityID > 0 && c.Occurrences != nil && c.Charges != nil && c.Gifts != nil &&
		c.Entitlements.Claims != nil
}

// claimReady adds the grant seam: a details read never needs it.
func (c Child) claimReady() bool {
	return c.ready() && c.Entitlements.Grant.Grants != nil
}

// DetailsTx delegates to the exact builder: the child needs no definition
// revision, and the directory serves the exact arm when the child has one.
func (c Child) DetailsTx(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, at time.Time) (map[string]any, error) {
	return c.ExactDetailsTx(ctx, q, playerID, occurrence, appevents.DefinitionRecord{}, at)
}

// ExactDetailsTx builds the MID 229 object from indexed reads only. It never
// advances shared state: the charge ledger and the claim ledger are read.
func (c Child) ExactDetailsTx(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, _ appevents.DefinitionRecord, at time.Time) (map[string]any, error) {
	if !c.ready() || q == nil || !playerID.Valid() || occurrence.ID <= 0 || at.IsZero() || occurrence.ActivityID != c.ActivityID {
		return nil, d.ErrInvalid
	}
	facts, err := c.readFacts(ctx, q, playerID, occurrence, at)
	if err != nil {
		return nil, err
	}
	return d.Details(c.ActivityID, facts)
}

// readFacts is the one projection of the two windows. 1189's heat and its
// player's charge come from its own run; 1190's heat and the booking discount
// come from the pre-order run that started before it.
func (c Child) readFacts(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, at time.Time) (d.Facts, error) {
	facts := d.Facts{}
	if c.ActivityID == d.PreorderActivityID {
		heat, err := c.serverHeat(ctx, q, occurrence, at)
		if err != nil {
			return d.Facts{}, err
		}
		charge, err := c.playerCharge(ctx, q, playerID, occurrence, at)
		if err != nil {
			return d.Facts{}, err
		}
		facts.TotalHeat, facts.PlayerCharge, facts.PreorderCharge = heat, charge, charge
	} else {
		preorder, err := c.Occurrences.ClaimOccurrenceTx(ctx, q, occurrence.LogicalServerID, d.PreorderActivityID, occurrence.StartsAt)
		if err != nil {
			return d.Facts{}, err
		}
		if preorder != nil {
			heat, err := c.serverHeat(ctx, q, *preorder, at)
			if err != nil {
				return d.Facts{}, err
			}
			charge, err := c.playerCharge(ctx, q, playerID, *preorder, at)
			if err != nil {
				return d.Facts{}, err
			}
			facts.TotalHeat, facts.PreorderCharge = heat, charge
		}
		charge, err := c.playerCharge(ctx, q, playerID, occurrence, at)
		if err != nil {
			return d.Facts{}, err
		}
		facts.PlayerCharge = charge
	}
	stored, err := c.Entitlements.Claims.ClaimTx(ctx, q, int64(playerID), occurrence.ID, d.ClaimRowID, appevents.PermanentPeriod())
	if err != nil {
		return d.Facts{}, err
	}
	facts.Claimed = stored != nil
	return facts, nil
}

func (c Child) serverHeat(ctx context.Context, q tx.Queryer, occurrence events.Occurrence, at time.Time) (int64, error) {
	from, to := chargeWindow(occurrence, at)
	if !to.After(from) {
		return 0, nil
	}
	charge, err := c.Charges.ServerChargeTx(ctx, q, identity.LogicalServerID(occurrence.LogicalServerID), from, to)
	if err != nil {
		return 0, err
	}
	return d.TotalHeat(charge), nil
}

func (c Child) playerCharge(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, at time.Time) (int64, error) {
	from, to := chargeWindow(occurrence, at)
	if !to.After(from) {
		return 0, nil
	}
	return c.Charges.PlayerChargeTx(ctx, q, playerID, from, to)
}

// chargeWindow is the occurrence's own run clipped to the decision instant: a
// charge after the window closed never counts.
func chargeWindow(occurrence events.Occurrence, at time.Time) (time.Time, time.Time) {
	to := at
	if occurrence.EndsAt != nil && occurrence.EndsAt.Before(to) {
		to = *occurrence.EndsAt
	}
	return occurrence.StartsAt, to
}

// AllowsNoAwardClaim keeps the stock request shape: both windows call
// getActivityReward without an award id (Activity1189.lua:132,
// Activity1190.lua:91).
func (c Child) AllowsNoAwardClaim() bool { return true }

// ClaimRewardTx grants the window's one gift inside the mutation runner's
// transaction. The client sends no award id, so the request must carry none.
func (c Child) ClaimRewardTx(ctx context.Context, scope appevents.MutationScope, request appevents.RewardRequest) (appevents.ClaimResult, error) {
	if !c.claimReady() || scope.Tx == nil || request.ActivityID != c.ActivityID {
		return appevents.ClaimResult{}, appevents.ErrClaimMalformed
	}
	if request.HasAward || request.AwardID != 0 || request.Choice != 0 || request.SubAwardID != 0 || len(request.ChoiceIDs) != 0 {
		return appevents.ClaimResult{}, appevents.ErrClaimMalformed
	}
	at := scope.TimedOperation.DecisionAt()
	if scope.Occurrence.State(at) != events.PhaseRunning {
		return appevents.ClaimResult{}, appevents.ErrClaimRejected
	}
	facts, err := c.readFacts(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence, at)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	if err := d.Eligible(c.ActivityID, facts); err != nil {
		return appevents.ClaimResult{}, refused(err)
	}
	giftID, found := d.GiftID(c.ActivityID)
	if !found {
		return appevents.ClaimResult{}, appevents.ErrClaimRejected
	}
	result, err := c.Entitlements.ClaimTx(ctx, scope, appevents.Entitlement{
		RowID: d.ClaimRowID, Period: appevents.PermanentPeriod(), Choice: 1,
	}, func(ctx context.Context, read appevents.RewardReadScope) ([]events.RewardLine, error) {
		lines, expanded, err := c.Gifts.GiftTxAtRevision(ctx, read.Query, read.ContentRevision, giftID)
		if err != nil {
			return nil, err
		}
		if !expanded || len(lines) == 0 {
			return nil, appevents.ErrClaimRejected
		}
		return lines, nil
	})
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	base, err := d.BaseInfo(c.ActivityID, d.Facts{
		TotalHeat: facts.TotalHeat, PlayerCharge: facts.PlayerCharge, PreorderCharge: facts.PreorderCharge, Claimed: true,
	})
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	return appevents.ClaimResult{Awards: result.Awards, BaseInfo: base}, nil
}

// CheckCatalogueTx is the module's pinned-readiness gate: the window's gift
// must exist with non-empty lines in the pinned revision.
func (c Child) CheckCatalogueTx(ctx context.Context, q tx.Queryer, activityID int64, revision string) error {
	if c.Gifts == nil || q == nil || activityID != c.ActivityID || revision == "" {
		return appevents.ErrCatalogueMissing
	}
	giftID, found := d.GiftID(activityID)
	if !found {
		return appevents.ErrCatalogueMissing
	}
	lines, expanded, err := c.Gifts.GiftTxAtRevision(ctx, q, revision, giftID)
	if err != nil {
		return err
	}
	if !expanded || len(lines) == 0 {
		return appevents.ErrCatalogueMissing
	}
	return nil
}

// SettleMinigameTx settles nothing: an unclaimed window gift expires with the
// occurrence.
func (c Child) SettleMinigameTx(ctx context.Context, t tx.Tx, occurrence events.Occurrence, at time.Time) error {
	if !c.ready() || t == nil || occurrence.ID <= 0 || at.IsZero() || occurrence.ActivityID != c.ActivityID {
		return d.ErrInvalid
	}
	return nil
}

// PurgeMinigameTx deletes nothing: the pair keeps no state of its own.
func (c Child) PurgeMinigameTx(context.Context, tx.Tx, time.Time, int) (int64, error) {
	return 0, nil
}

func refused(err error) error {
	return fmt.Errorf("%w: %s", appevents.ErrClaimRejected, err.Error())
}

var (
	_ appevents.ActivityDetailBuilder      = Child{}
	_ appevents.ExactActivityDetailBuilder = Child{}
	_ appevents.MinigameChild              = Child{}
	_ appevents.TransactionalClaims        = Child{}
	_ appevents.TransactionalDailyClaims   = Child{}
	_ appevents.CatalogueReadiness         = Child{}
)
