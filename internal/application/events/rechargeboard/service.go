// Package rechargeboard applies the event 1058 (pet-day), 1072 (new-server
// daily) and 1073 (new-server cumulative) paid-recharge boards
// (I11A_EVENTS_X33_FAMILIES_V1 section 3): one EA-17 module per activity, a
// pinned MID 229 details builder and the MID 231 transactional claim arm whose
// grants come from the generated board catalogue. Charge counters derive from
// the commerceprivilege ledger and claim flags from player_event_claims; the
// boards keep no state table of their own.
package rechargeboard

import (
	"context"
	"errors"
	"fmt"
	"time"

	appevents "gxb.local/backend/v2/internal/application/events"
	"gxb.local/backend/v2/internal/domain/events"
	"gxb.local/backend/v2/internal/domain/events/rechargeboard"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/eventrechargeboard"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// Content reads the immutable recharge-board catalogue of one pinned revision.
type Content interface {
	EventRechargeboardCatalogTx(context.Context, tx.Queryer, string) (eventrechargeboard.Catalog, error)
}

// Child is one board: its activity id and the shared ports it reads through.
type Child struct {
	ActivityID   int64
	Entitlements appevents.Entitlements
	Content      Content
	Charges      appevents.ChargeReads
	Levels       appevents.LevelReader
}

// Module is one activity's EA-17 entry: the same child serves exact MID 229
// details, the pinned catalogue gate and the MID 231 transactional claim arm.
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
	return c.ActivityID > 0 && c.Entitlements.Claims != nil && c.Content != nil && c.Charges != nil && c.Levels != nil
}

// DetailsTx is never the served path: the directory selects ExactDetailsTx for
// a pinned catalogue board. It refuses instead of falling back to active content.
func (c Child) DetailsTx(context.Context, tx.Queryer, identity.PlayerID, events.Occurrence, time.Time) (map[string]any, error) {
	return nil, rechargeboard.ErrUnavailable
}

// ExactDetailsTx builds the stock MID 229 details object of one board.
func (c Child) ExactDetailsTx(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, definition appevents.DefinitionRecord, at time.Time) (map[string]any, error) {
	if !c.ready() || q == nil || !playerID.Valid() || occurrence.ID <= 0 || at.IsZero() || occurrence.ActivityID != c.ActivityID {
		return nil, rechargeboard.ErrUnavailable
	}
	activity, err := c.board(ctx, q, definition.ContentRevision)
	if err != nil {
		return nil, err
	}
	facts, err := c.facts(ctx, q, activity, playerID, occurrence, at)
	if err != nil {
		return nil, err
	}
	return rechargeboard.Details(activity, facts), nil
}

// CheckCatalogueTx is the pinned catalogue gate of the module: the exact
// revision must carry this board.
func (c Child) CheckCatalogueTx(ctx context.Context, q tx.Queryer, activityID int64, revision string) error {
	if activityID != c.ActivityID || c.Content == nil {
		return appevents.ErrCatalogueMissing
	}
	if _, err := c.board(ctx, q, revision); err != nil {
		if errors.Is(err, eventrechargeboard.ErrUnavailable) {
			return appevents.ErrCatalogueMissing
		}
		return err
	}
	return nil
}

func (c Child) board(ctx context.Context, q tx.Queryer, revision string) (eventrechargeboard.Activity, error) {
	if q == nil || revision == "" {
		return eventrechargeboard.Activity{}, eventrechargeboard.ErrUnavailable
	}
	catalog, err := c.Content.EventRechargeboardCatalogTx(ctx, q, revision)
	if err != nil {
		return eventrechargeboard.Activity{}, err
	}
	activity, found := catalog.Board(c.ActivityID)
	if !found {
		return eventrechargeboard.Activity{}, eventrechargeboard.ErrUnavailable
	}
	return activity, nil
}

// facts reads the board counters and the exact per-row claim flags. It queries
// one period per catalogue row, so the read is bounded by the board's row count
// and never walks the player's claim history (MaxClaimsLimit=1000).
func (c Child) facts(ctx context.Context, q tx.Queryer, activity eventrechargeboard.Activity, playerID identity.PlayerID, occurrence events.Occurrence, at time.Time) (rechargeboard.Facts, error) {
	facts := rechargeboard.Facts{
		Claimed:   map[int64]bool{},
		DayIndex:  rechargeboard.DayIndex(occurrence.StartsAt, at),
		ClaimOpen: rechargeboard.ClaimOpen(occurrence, at),
	}
	level, found, err := c.Levels.PlayerLevelTx(ctx, q, playerID)
	if err != nil {
		return rechargeboard.Facts{}, err
	}
	facts.Level, facts.LevelKnown = level, found
	from, to := rechargeboard.ChargeWindow(activity.ActivityID, occurrence, at)
	if to.After(from) {
		charge, err := c.Charges.PlayerChargeTx(ctx, q, playerID, from, to)
		if err != nil {
			return rechargeboard.Facts{}, err
		}
		facts.ChargeCount = charge
	}
	period := rechargeboard.Period(activity.ActivityID, at)
	for _, row := range activity.Rows {
		stored, err := c.Entitlements.Claims.ClaimTx(ctx, q, int64(playerID), occurrence.ID, row.ID, period)
		if err != nil {
			return rechargeboard.Facts{}, err
		}
		if stored != nil {
			facts.Claimed[row.ID] = true
		}
	}
	return facts, nil
}

// ClaimRewardTx answers the transactional MID 231 arm. The shared runner has
// already replayed an exact operation, bound the decision time, locked the
// occurrence and loaded the pinned catalogue revision.
func (c Child) ClaimRewardTx(ctx context.Context, scope appevents.MutationScope, request appevents.RewardRequest) (appevents.ClaimResult, error) {
	if !c.ready() || scope.Tx == nil || request.ActivityID != c.ActivityID || !request.HasAward || request.AwardID <= 0 {
		return appevents.ClaimResult{}, appevents.ErrClaimMalformed
	}
	at := scope.TimedOperation.DecisionAt()
	activity, err := c.board(ctx, scope.Tx, scope.ContentRevision)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	row, found := activity.RowOf(request.AwardID)
	if !found {
		return appevents.ClaimResult{}, refused("the award does not exist")
	}
	position := request.Choice
	if position == 0 && len(row.Choices) == 1 {
		position = 1
	}
	choice, err := rechargeboard.Choice(row, position)
	if err != nil {
		return appevents.ClaimResult{}, appevents.ErrClaimMalformed
	}
	entitlement := appevents.Entitlement{RowID: row.ID, Period: rechargeboard.Period(c.ActivityID, at), Choice: position}
	result, err := c.Entitlements.ClaimTx(ctx, scope, entitlement, func(ctx context.Context, read appevents.RewardReadScope) ([]events.RewardLine, error) {
		facts, err := c.eligibilityFacts(ctx, read)
		if err != nil {
			return nil, err
		}
		if err := rechargeboard.Eligible(c.ActivityID, row, facts); err != nil {
			return nil, refused(err.Error())
		}
		return rechargeboard.RewardLines(choice), nil
	})
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	out := appevents.ClaimResult{Awards: result.Awards}
	details, err := c.detailsAfterClaim(ctx, scope, activity, at)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	out.BaseInfo = details
	return out, nil
}

// eligibilityFacts reads the fresh-claim gate values inside the winning
// reservation's read-only scope.
func (c Child) eligibilityFacts(ctx context.Context, read appevents.RewardReadScope) (rechargeboard.Facts, error) {
	facts := rechargeboard.Facts{
		Claimed:   map[int64]bool{},
		DayIndex:  rechargeboard.DayIndex(read.Occurrence.StartsAt, read.DecisionAt),
		ClaimOpen: rechargeboard.ClaimOpen(read.Occurrence, read.DecisionAt),
	}
	level, found, err := c.Levels.PlayerLevelTx(ctx, read.Query, read.Actor.PlayerID)
	if err != nil {
		return rechargeboard.Facts{}, err
	}
	facts.Level, facts.LevelKnown = level, found
	from, to := rechargeboard.ChargeWindow(c.ActivityID, read.Occurrence, read.DecisionAt)
	if !to.After(from) {
		return facts, nil
	}
	charge, err := c.Charges.PlayerChargeTx(ctx, read.Query, read.Actor.PlayerID, from, to)
	if err != nil {
		return rechargeboard.Facts{}, err
	}
	facts.ChargeCount = charge
	return facts, nil
}

// detailsAfterClaim is the complete current projection a fresh duplicate
// operation freezes in its own receipt (I11A_EVENTS_EXTENSION_RUNTIME_V1 X5).
func (c Child) detailsAfterClaim(ctx context.Context, scope appevents.MutationScope, activity eventrechargeboard.Activity, at time.Time) (map[string]any, error) {
	facts, err := c.facts(ctx, scope.Tx, activity, scope.Actor.PlayerID, scope.Occurrence, at)
	if err != nil {
		return nil, err
	}
	return rechargeboard.Details(activity, facts), nil
}

// SettleMinigameTx settles nothing: every award is a per-player claim and D5
// keeps no unclaimed-tier mail, so the occurrence only records settlement.
func (c Child) SettleMinigameTx(ctx context.Context, t tx.Tx, occurrence events.Occurrence, at time.Time) error {
	if !c.ready() || t == nil || occurrence.ID <= 0 || at.IsZero() {
		return rechargeboard.ErrUnavailable
	}
	return nil
}

// PurgeMinigameTx deletes nothing: the boards keep no state of their own.
func (c Child) PurgeMinigameTx(context.Context, tx.Tx, time.Time, int) (int64, error) {
	return 0, nil
}

func refused(reason string) error {
	return fmt.Errorf("%w: %s", appevents.ErrClaimRejected, reason)
}

var (
	_ appevents.ActivityDetailBuilder      = Child{}
	_ appevents.ExactActivityDetailBuilder = Child{}
	_ appevents.MinigameChild              = Child{}
	_ appevents.TransactionalClaims        = Child{}
	_ appevents.CatalogueReadiness         = Child{}
)
