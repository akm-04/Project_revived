// Package wavee8d1 applies the Wave E8D1 threshold events 1002 Daily Recharge,
// 1019 Contract Giveaway, 1047 Sakura Recharge Giveaway and 1093 Indonesian
// Junior Date Battle on the shared event foundation. Each child owns its MID
// 229 details and its MID 231 claim gates; every progress counter is an indexed
// read of the commerceprivilege charge ledger and every claim is one row of the
// shared player_event_claims ledger, so no activity keeps state of its own.
package wavee8d1

import (
	"context"
	"fmt"
	"time"

	appevents "gxb.local/backend/v2/internal/application/events"
	"gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/wavee8d1"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// Claims reads the shared claim ledger rows of one occurrence.
type Claims interface {
	ClaimsForPlayerTx(context.Context, tx.Queryer, int64, int64, int) ([]appevents.Claim, error)
}

// Gifts expands one gift row of the caller-pinned content revision.
type Gifts interface {
	GiftTxAtRevision(context.Context, tx.Queryer, string, int64) ([]events.RewardLine, bool, error)
}

// Child is one Wave E8D1 activity: MID 229/234 details, the pinned catalogue
// gate and the MID 231 claim all read the same rule table.
type Child struct {
	ActivityID   int64
	Entitlements appevents.Entitlements
	Claims       Claims
	Charges      appevents.ChargeReads
	Levels       appevents.LevelReader
	Gifts        Gifts
}

func (c Child) detailsReady() bool {
	if c.Claims == nil || c.Charges == nil {
		return false
	}
	switch c.ActivityID {
	case d.ContractGiveawayActivityID:
		return c.Levels != nil
	case d.DailyRechargeActivityID, d.SakuraRechargeActivityID, d.IndonesianDateActivityID:
		return true
	default:
		return false
	}
}

func (c Child) claimReady() bool {
	return c.detailsReady() && c.Gifts != nil && c.Entitlements.Claims != nil && c.Entitlements.Grant.Grants != nil
}

// DetailsTx builds the MID 229/234 details object from indexed reads. It never
// writes and never advances shared state.
func (c Child) DetailsTx(ctx context.Context, query tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, at time.Time) (map[string]any, error) {
	if !c.detailsReady() || query == nil || !playerID.Valid() || occurrence.ID <= 0 || at.IsZero() || occurrence.ActivityID != c.ActivityID {
		return nil, appevents.ErrUnavailable
	}
	claims, err := c.Claims.ClaimsForPlayerTx(ctx, query, int64(playerID), occurrence.ID, appevents.MaxClaimsLimit)
	if err != nil {
		return nil, err
	}
	switch c.ActivityID {
	case d.DailyRechargeActivityID:
		day := d.ClampedEventDay(occurrence.StartsAt, at, int64(len(d.DailyRechargeRows())))
		charge, err := c.dayCharge(ctx, query, playerID, occurrence, at)
		if err != nil {
			return nil, err
		}
		return d.DailyRechargeDetails(day, charge, hasDayClaim(claims, day, appevents.PermanentPeriod())), nil
	case d.ContractGiveawayActivityID:
		return d.ContractDetails(d.EventDay(occurrence.StartsAt, at), permanentTiers(claims)), nil
	case d.SakuraRechargeActivityID:
		charge, err := c.windowCharge(ctx, query, playerID, occurrence, at)
		if err != nil {
			return nil, err
		}
		return d.SakuraDetails(charge, permanentTiers(claims)), nil
	case d.IndonesianDateActivityID:
		charge, err := c.windowCharge(ctx, query, playerID, occurrence, at)
		if err != nil {
			return nil, err
		}
		return d.DateDetails(charge, permanentTiers(claims)), nil
	default:
		return nil, appevents.ErrUnavailable
	}
}

// ClaimRewardTx grants one claim inside the shared MutationRunner transaction.
// Reservation comes first; only the winning reservation reads the fresh
// progress and expands the selected gift.
func (c Child) ClaimRewardTx(ctx context.Context, scope appevents.MutationScope, request appevents.RewardRequest) (appevents.ClaimResult, error) {
	if !c.claimReady() || request.ActivityID != c.ActivityID || scope.Tx == nil || scope.Occurrence.ID <= 0 {
		return appevents.ClaimResult{}, appevents.ErrUnavailable
	}
	if request.Choice != 0 || len(request.ChoiceIDs) > 0 {
		return appevents.ClaimResult{}, appevents.ErrClaimMalformed
	}
	at := scope.TimedOperation.DecisionAt()
	if at.IsZero() || !scope.Occurrence.Active(at) {
		return appevents.ClaimResult{}, refused("the activity is not running")
	}
	switch c.ActivityID {
	case d.DailyRechargeActivityID:
		return c.claimDaily(ctx, scope, request, at)
	case d.ContractGiveawayActivityID:
		return c.claimContract(ctx, scope, request, at)
	case d.SakuraRechargeActivityID:
		return c.claimSakura(ctx, scope, request, at)
	case d.IndonesianDateActivityID:
		return c.claimDate(ctx, scope, request, at)
	default:
		return appevents.ClaimResult{}, appevents.ErrUnavailable
	}
}

// claimDaily serves event 1002's no-award request: the server picks the current
// clamped event day's row (1..3). Keying the claim period to PermanentPeriod
// (with RowID = clamped day) guarantees each daily row can be granted at most
// once per occurrence even when a 3-day occurrence spills across a 05:00 GMT+8
// boundary into a fourth game day.
func (c Child) claimDaily(ctx context.Context, scope appevents.MutationScope, request appevents.RewardRequest, at time.Time) (appevents.ClaimResult, error) {
	if request.HasAward {
		return appevents.ClaimResult{}, appevents.ErrClaimMalformed
	}
	day := d.ClampedEventDay(scope.Occurrence.StartsAt, at, int64(len(d.DailyRechargeRows())))
	row, found := d.DailyRechargeRowOf(day)
	if !found {
		return appevents.ClaimResult{}, refused("the event day does not exist")
	}
	result, err := c.Entitlements.ClaimTx(ctx, scope,
		appevents.Entitlement{RowID: row.ID, Period: appevents.PermanentPeriod(), Choice: 1},
		func(ctx context.Context, read appevents.RewardReadScope) ([]events.RewardLine, error) {
			charge, err := c.dayCharge(ctx, read.Query, read.Actor.PlayerID, read.Occurrence, read.DecisionAt)
			if err != nil {
				return nil, err
			}
			if charge < row.Threshold {
				return nil, refused("the daily recharge threshold is not met")
			}
			return c.giftLines(ctx, read, row.GiftID)
		})
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	return appevents.ClaimResult{Awards: result.Awards}, nil
}

// claimContract serves event 1019's per-row request.
func (c Child) claimContract(ctx context.Context, scope appevents.MutationScope, request appevents.RewardRequest, at time.Time) (appevents.ClaimResult, error) {
	if !request.HasAward {
		return appevents.ClaimResult{}, appevents.ErrClaimMalformed
	}
	row, found := d.ContractRowOf(request.AwardID)
	if !found {
		return appevents.ClaimResult{}, refused("the award does not exist")
	}
	result, err := c.Entitlements.ClaimTx(ctx, scope,
		appevents.Entitlement{RowID: row.ID, Period: appevents.PermanentPeriod(), Choice: 1},
		func(ctx context.Context, read appevents.RewardReadScope) ([]events.RewardLine, error) {
			level, known, err := c.Levels.PlayerLevelTx(ctx, read.Query, read.Actor.PlayerID)
			if err != nil {
				return nil, err
			}
			if !known {
				return nil, refused("the player level is unavailable")
			}
			lifetime, _, err := c.Charges.LifetimeChargeTx(ctx, read.Query, read.Actor.PlayerID)
			if err != nil {
				return nil, err
			}
			day := d.EventDay(read.Occurrence.StartsAt, read.DecisionAt)
			if err := d.ContractOpen(row, day, level, lifetime); err != nil {
				return nil, refused("the contract row is not open")
			}
			return c.giftLines(ctx, read, row.GiftID)
		})
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	return appevents.ClaimResult{Awards: result.Awards}, nil
}

// claimSakura serves event 1047's per-row request.
func (c Child) claimSakura(ctx context.Context, scope appevents.MutationScope, request appevents.RewardRequest, at time.Time) (appevents.ClaimResult, error) {
	if !request.HasAward {
		return appevents.ClaimResult{}, appevents.ErrClaimMalformed
	}
	row, found := d.SakuraRowOf(request.AwardID)
	if !found {
		return appevents.ClaimResult{}, refused("the award does not exist")
	}
	result, err := c.Entitlements.ClaimTx(ctx, scope,
		appevents.Entitlement{RowID: row.ID, Period: appevents.PermanentPeriod(), Choice: 1},
		func(ctx context.Context, read appevents.RewardReadScope) ([]events.RewardLine, error) {
			charge, err := c.windowCharge(ctx, read.Query, read.Actor.PlayerID, read.Occurrence, read.DecisionAt)
			if err != nil {
				return nil, err
			}
			if charge < row.Threshold {
				return nil, refused("the recharge threshold is not met")
			}
			return c.giftLines(ctx, read, row.GiftID)
		})
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	return appevents.ClaimResult{Awards: result.Awards}, nil
}

// claimDate serves event 1093's per-step request. A fresh claim must be the
// first unclaimed step; an already claimed step answers its stored awards
// inside Entitlements before this callback runs, so a retry stays idempotent.
func (c Child) claimDate(ctx context.Context, scope appevents.MutationScope, request appevents.RewardRequest, at time.Time) (appevents.ClaimResult, error) {
	if !request.HasAward {
		return appevents.ClaimResult{}, appevents.ErrClaimMalformed
	}
	row, found := d.DateRowOf(request.AwardID)
	if !found {
		return appevents.ClaimResult{}, refused("the award does not exist")
	}
	result, err := c.Entitlements.ClaimTx(ctx, scope,
		appevents.Entitlement{RowID: row.ID, Period: appevents.PermanentPeriod(), Choice: 1},
		func(ctx context.Context, read appevents.RewardReadScope) ([]events.RewardLine, error) {
			claims, err := c.Claims.ClaimsForPlayerTx(ctx, read.Query, int64(read.Actor.PlayerID), read.Occurrence.ID, appevents.MaxClaimsLimit)
			if err != nil {
				return nil, err
			}
			claimed := permanentTiersExcept(claims, row.ID)
			charge, err := c.windowCharge(ctx, read.Query, read.Actor.PlayerID, read.Occurrence, read.DecisionAt)
			if err != nil {
				return nil, err
			}
			if err := d.DateClaimAllowed(row, claimed, charge); err != nil {
				return nil, refused("the date step is not open")
			}
			return c.giftLines(ctx, read, row.GiftID)
		})
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	claims, err := c.Claims.ClaimsForPlayerTx(ctx, scope.Tx, int64(scope.Actor.PlayerID), scope.Occurrence.ID, appevents.MaxClaimsLimit)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	claimed := append(permanentTiers(claims), row.ID)
	dayCount := d.FirstUnclaimedDateStep(claimed)
	isAwarded := int64(0)
	if dayCount == 0 {
		isAwarded = 1
	}
	return appevents.ClaimResult{Awards: result.Awards, Counters: map[string]int64{"is_awarded": isAwarded, "day_count": dayCount}}, nil
}

func (c Child) giftLines(ctx context.Context, read appevents.RewardReadScope, giftID int64) ([]events.RewardLine, error) {
	lines, found, err := c.Gifts.GiftTxAtRevision(ctx, read.Query, read.ContentRevision, giftID)
	if err != nil {
		return nil, err
	}
	if !found || len(lines) == 0 {
		return nil, appevents.ErrUnavailable
	}
	return lines, nil
}

// dayCharge sums the current game day's qualifying charge inside the
// occurrence window.
func (c Child) dayCharge(ctx context.Context, query tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, at time.Time) (int64, error) {
	from, to := d.DayWindow(occurrence.StartsAt, at)
	if occurrence.EndsAt != nil && occurrence.EndsAt.Before(to) {
		to = *occurrence.EndsAt
	}
	if !to.After(from) {
		return 0, nil
	}
	return c.Charges.PlayerChargeTx(ctx, query, playerID, from, to)
}

// windowCharge sums the qualifying charge over the occurrence window.
func (c Child) windowCharge(ctx context.Context, query tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, at time.Time) (int64, error) {
	from, to, ok := d.OccurrenceWindow(occurrence.StartsAt, occurrence.EndsAt, at)
	if !ok {
		return 0, nil
	}
	return c.Charges.PlayerChargeTx(ctx, query, playerID, from, to)
}

// CheckCatalogueTx is the pinned-catalogue gate: every gift the activity can
// grant must expand from the caller's exact content revision.
func (c Child) CheckCatalogueTx(ctx context.Context, query tx.Queryer, activityID int64, revision string) error {
	if query == nil || activityID != c.ActivityID {
		return appevents.ErrCatalogueMissing
	}
	if c.Gifts == nil || revision == "" {
		return appevents.ErrUnavailable
	}
	for _, giftID := range d.GiftIDs(activityID) {
		lines, found, err := c.Gifts.GiftTxAtRevision(ctx, query, revision, giftID)
		if err != nil {
			return err
		}
		if !found || len(lines) == 0 {
			return appevents.ErrCatalogueMissing
		}
	}
	return nil
}

// SettleMinigameTx settles nothing: every award is a per-player claim.
func (Child) SettleMinigameTx(context.Context, tx.Tx, events.Occurrence, time.Time) error {
	return nil
}

// PurgeMinigameTx deletes nothing: the activities keep no state of their own.
func (Child) PurgeMinigameTx(context.Context, tx.Tx, time.Time, int) (int64, error) {
	return 0, nil
}

// AllowsNoAwardClaim reports the stock MID 231 shape: only 1002 calls
// getActivityReward with no award id (Activity1002.lua:114).
func (c Child) AllowsNoAwardClaim() bool { return c.ActivityID == d.DailyRechargeActivityID }

// Module is one activity's EA-17 registration. Event 1093's client reads the
// refreshed is_awarded and day_count from the claim reply (Activity1093.lua:206,
// :211-222), so its module declares those transport counters.
func Module(child Child) appevents.Module {
	module := appevents.Module{
		ActivityID:          child.ActivityID,
		Archetype:           events.ArchetypeMinigame,
		Details:             child,
		Minigame:            child,
		TransactionalClaims: child,
		Catalogue:           child,
	}
	if child.ActivityID == d.IndonesianDateActivityID {
		module.RewardCounters = []string{"is_awarded", "day_count"}
	}
	return module
}

func permanentTiers(claims []appevents.Claim) []int64 {
	return permanentTiersExcept(claims, 0)
}

func permanentTiersExcept(claims []appevents.Claim, excluded int64) []int64 {
	tiers := make([]int64, 0, len(claims))
	for _, claim := range claims {
		if claim.Period != appevents.PermanentPeriod() || claim.Tier == excluded {
			continue
		}
		tiers = append(tiers, claim.Tier)
	}
	return tiers
}

func hasDayClaim(claims []appevents.Claim, tier int64, period string) bool {
	for _, claim := range claims {
		if claim.Tier == tier && claim.Period == period {
			return true
		}
	}
	return false
}

func refused(reason string) error {
	return fmt.Errorf("%w: %s", appevents.ErrClaimRejected, reason)
}

var (
	_ appevents.ActivityDetailBuilder    = Child{}
	_ appevents.TransactionalClaims      = Child{}
	_ appevents.TransactionalDailyClaims = Child{}
	_ appevents.MinigameChild            = Child{}
	_ appevents.CatalogueReadiness       = Child{}
)
