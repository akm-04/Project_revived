// Package monthcard applies event 1173's monthly-card gift rules
// (I11A_EVENTS_WAVE_E4_V1 section 1.1): the MID 229 details and the no-award
// MID 231 gift claim, which grants gift 90002000 once per three-day GMT+8
// window through the shared claim ledger. The card purchase and its day count
// stay owned by commerceprivilege.
package monthcard

import (
	"context"
	"fmt"
	"time"

	appevents "gxb.local/backend/v2/internal/application/events"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/monthcard"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// Claims reads the shared claim ledger rows of one occurrence and whether the
// same three-day window was already claimed in another occurrence.
type Claims interface {
	ClaimsForPlayerTx(context.Context, tx.Queryer, int64, int64, int) ([]appevents.Claim, error)
	PeriodClaimOutsideOccurrenceTx(context.Context, tx.Queryer, int64, int64, int64, string) (bool, error)
}

// Gifts expands one gift row of the caller-pinned content revision.
type Gifts interface {
	GiftTxAtRevision(context.Context, tx.Queryer, string, int64) ([]events.RewardLine, bool, error)
}

// Privileges reads the Commerce month-card status for a player.
type Privileges interface {
	SnapshotTx(context.Context, tx.Queryer, identity.PlayerID, time.Time) (appi5.PrivilegeSnapshot, error)
}

// Child is event 1173's module: MID 229 details and the no-award MID 231 gift
// claim.
type Child struct {
	Claims       Claims
	Gifts        Gifts
	Privileges   Privileges
	Entitlements appevents.Entitlements
}

func (c Child) detailsReady() bool {
	return c.Claims != nil && c.Gifts != nil
}

func (c Child) claimReady() bool {
	return c.detailsReady() && c.Privileges != nil && c.Entitlements.Claims != nil && c.Entitlements.Grant.Grants != nil
}

// DetailsTx builds created_time and is_awarded from indexed reads only.
func (c Child) DetailsTx(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, at time.Time) (map[string]any, error) {
	if !c.detailsReady() || q == nil || !playerID.Valid() || occurrence.ID <= 0 || at.IsZero() || occurrence.ActivityID != d.ActivityID {
		return nil, d.ErrInvalid
	}
	claims, err := c.Claims.ClaimsForPlayerTx(ctx, q, int64(playerID), occurrence.ID, appevents.MaxClaimsLimit)
	if err != nil {
		return nil, err
	}
	period := d.WindowPeriod(at)
	awarded := false
	for _, claim := range claims {
		if claim.Tier == 1 && claim.Period == period {
			awarded = true
			break
		}
	}
	if !awarded {
		awarded, err = c.Claims.PeriodClaimOutsideOccurrenceTx(ctx, q, int64(playerID), occurrence.ID, 1, period)
		if err != nil {
			return nil, err
		}
	}
	return d.Details(at, awarded), nil
}

// ClaimRewardTx answers the no-award MID 231 claim with gift 90002000 once per
// window. The reservation comes first, so a repeat inside the window answers
// its stored awards and never grants twice.
func (c Child) ClaimRewardTx(ctx context.Context, scope appevents.MutationScope, request appevents.RewardRequest) (appevents.ClaimResult, error) {
	if !c.claimReady() || request.ActivityID != d.ActivityID || scope.Tx == nil || !scope.Actor.PlayerID.Valid() {
		return appevents.ClaimResult{}, appevents.ErrUnavailable
	}
	if request.HasAward || request.AwardID != 0 || request.Choice != 0 || len(request.ChoiceIDs) > 0 {
		return appevents.ClaimResult{}, appevents.ErrClaimMalformed
	}
	at := scope.TimedOperation.DecisionAt()
	if at.IsZero() || scope.Occurrence.ID <= 0 || scope.Occurrence.ActivityID != d.ActivityID ||
		scope.Occurrence.State(at) != events.PhaseRunning || scope.Definition.Body.Archetype != events.ArchetypeMinigame {
		return appevents.ClaimResult{}, refused("the activity is not running")
	}
	snapshot, err := c.Privileges.SnapshotTx(ctx, scope.Tx, scope.Actor.PlayerID, at)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	if !snapshot.MonthCardActive {
		return appevents.ClaimResult{}, refused("month card is not active")
	}
	period := d.WindowPeriod(at)
	claimedElsewhere, err := c.Claims.PeriodClaimOutsideOccurrenceTx(ctx, scope.Tx, int64(scope.Actor.PlayerID), scope.Occurrence.ID, 1, period)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	if claimedElsewhere {
		return appevents.ClaimResult{}, refused("the monthly gift is already claimed in this window")
	}
	result, err := c.Entitlements.ClaimTx(ctx, scope,
		appevents.Entitlement{RowID: 1, Period: period, Choice: 1},
		func(ctx context.Context, read appevents.RewardReadScope) ([]events.RewardLine, error) {
			lines, found, err := c.Gifts.GiftTxAtRevision(ctx, read.Query, read.ContentRevision, d.GiftID)
			if err != nil {
				return nil, err
			}
			if !found || len(lines) == 0 {
				return nil, appevents.ErrCatalogueMissing
			}
			return lines, nil
		})
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	return appevents.ClaimResult{Awards: result.Awards}, nil
}

// CheckCatalogueTx is the pinned-catalogue gate: the window's gift must expand
// from the definition's exact content revision.
func (c Child) CheckCatalogueTx(ctx context.Context, q tx.Queryer, activityID int64, revision string) error {
	if !c.detailsReady() || q == nil || activityID != d.ActivityID || revision == "" {
		return appevents.ErrCatalogueMissing
	}
	lines, found, err := c.Gifts.GiftTxAtRevision(ctx, q, revision, d.GiftID)
	if err != nil {
		return err
	}
	if !found || len(lines) == 0 {
		return appevents.ErrCatalogueMissing
	}
	return nil
}

// AllowsNoAwardClaim keeps the stock MID 231 request shape: Activity1173.lua:95
// sends no award_id.
func (Child) AllowsNoAwardClaim() bool { return true }

// SettleMinigameTx settles nothing: the claim ledger keeps every window row.
func (c Child) SettleMinigameTx(ctx context.Context, t tx.Tx, occurrence events.Occurrence, at time.Time) error {
	if !c.detailsReady() || t == nil || occurrence.ID <= 0 || at.IsZero() || occurrence.ActivityID != d.ActivityID {
		return d.ErrInvalid
	}
	return nil
}

// PurgeMinigameTx deletes nothing: the activity owns no state table to purge.
func (c Child) PurgeMinigameTx(ctx context.Context, t tx.Tx, settledBefore time.Time, limit int) (int64, error) {
	if !c.detailsReady() || t == nil || settledBefore.IsZero() || limit <= 0 {
		return 0, d.ErrInvalid
	}
	return 0, nil
}

func refused(reason string) error {
	return fmt.Errorf("%w: %s", appevents.ErrClaimRejected, reason)
}

var (
	_ appevents.ActivityDetailBuilder    = Child{}
	_ appevents.TransactionalDailyClaims = Child{}
	_ appevents.MinigameChild            = Child{}
	_ appevents.CatalogueReadiness       = Child{}
)
