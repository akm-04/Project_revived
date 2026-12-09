// Package wavee8c1 applies Wave E8C1's four holiday and anniversary activities —
// 1017 Halloween login gift, 1041 Lantern Festival riddle, 1066 first-anniversary
// cake and 1095 anniversary share — as EA-17 transactional MINIGAME modules.
// Each child owns its MID 229 details and, except 1041, its MID 231 claim; every
// claim is one row of the shared player_event_claims ledger, so no activity keeps
// state of its own.
package wavee8c1

import (
	"context"
	"fmt"
	"time"

	appevents "gxb.local/backend/v2/internal/application/events"
	"gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/wavee8c1"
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

// Child is one Wave E8C1 activity: MID 229 details, the pinned catalogue gate and
// the MID 231 claim all read the same rule table.
type Child struct {
	ActivityID   int64
	Entitlements appevents.Entitlements
	Claims       Claims
	Gifts        Gifts
}

func (c Child) detailsReady() bool {
	switch c.ActivityID {
	case d.HalloweenActivityID, d.AnniversaryCakeActivityID, d.AnniversaryShareActivityID:
		return c.Claims != nil
	case d.LanternActivityID:
		return true
	default:
		return false
	}
}

func (c Child) claimReady() bool {
	return c.detailsReady() && c.Gifts != nil && c.Entitlements.Claims != nil && c.Entitlements.Grant.Grants != nil
}

// DetailsTx builds the MID 229 details object from indexed reads. It never
// writes and never advances shared state.
func (c Child) DetailsTx(ctx context.Context, query tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, at time.Time) (map[string]any, error) {
	if !c.detailsReady() || query == nil || !playerID.Valid() || occurrence.ID <= 0 || at.IsZero() || occurrence.ActivityID != c.ActivityID {
		return nil, appevents.ErrUnavailable
	}
	if c.ActivityID == d.LanternActivityID {
		return d.LanternDetails(d.ClampedEventDay(occurrence.StartsAt, at, d.LanternDays)), nil
	}
	claims, err := c.Claims.ClaimsForPlayerTx(ctx, query, int64(playerID), occurrence.ID, appevents.MaxClaimsLimit)
	if err != nil {
		return nil, err
	}
	claimed := permanentTiers(claims)
	switch c.ActivityID {
	case d.HalloweenActivityID:
		day := d.ClampedEventDay(occurrence.StartsAt, at, d.HalloweenDays)
		return d.HalloweenDetails(day, claimed), nil
	case d.AnniversaryCakeActivityID:
		day := d.ClampedEventDay(occurrence.StartsAt, at, d.AnniversaryCakeDays)
		return d.CakeDetails(day, claimed), nil
	case d.AnniversaryShareActivityID:
		return d.ShareDetails(claimed), nil
	default:
		return nil, appevents.ErrUnavailable
	}
}

// ClaimRewardTx grants one claim inside the shared MutationRunner transaction.
// Reservation comes first; only the winning reservation expands the selected
// gift.
func (c Child) ClaimRewardTx(ctx context.Context, scope appevents.MutationScope, request appevents.RewardRequest) (appevents.ClaimResult, error) {
	if !c.claimReady() || request.ActivityID != c.ActivityID || scope.Tx == nil || scope.Occurrence.ID <= 0 {
		return appevents.ClaimResult{}, appevents.ErrUnavailable
	}
	if request.Choice != 0 || len(request.ChoiceIDs) > 0 || request.SubAwardID != 0 {
		return appevents.ClaimResult{}, appevents.ErrClaimMalformed
	}
	at := scope.TimedOperation.DecisionAt()
	if at.IsZero() {
		return appevents.ClaimResult{}, refused("the activity is not running")
	}
	if c.ActivityID == d.AnniversaryShareActivityID {
		return c.claimShare(ctx, scope, request, at)
	}
	return c.claimDay(ctx, scope, request, at)
}

// claimDay serves 1017 and 1066: the no-award request grants the current clamped
// event day's row, keyed to PermanentPeriod with RowID = day so each day's row is
// granted at most once per occurrence (the 1002 shape). 1066's claim reply also
// carries the refreshed award_flag the window assigns (Activity1066.lua:186).
func (c Child) claimDay(ctx context.Context, scope appevents.MutationScope, request appevents.RewardRequest, at time.Time) (appevents.ClaimResult, error) {
	if request.HasAward {
		return appevents.ClaimResult{}, appevents.ErrClaimMalformed
	}
	maxDays := d.HalloweenDays
	if c.ActivityID == d.AnniversaryCakeActivityID {
		maxDays = d.AnniversaryCakeDays
	}
	day := d.ClampedEventDay(scope.Occurrence.StartsAt, at, maxDays)
	row, err := d.ClaimRow(c.ActivityID, day)
	if err != nil {
		return appevents.ClaimResult{}, refused("the event day does not exist")
	}
	result, err := c.Entitlements.ClaimTx(ctx, scope,
		appevents.Entitlement{RowID: row.ID, Period: appevents.PermanentPeriod(), Choice: 1},
		func(ctx context.Context, read appevents.RewardReadScope) ([]events.RewardLine, error) {
			if !scope.Occurrence.Active(at) {
				return nil, refused("the activity is not running")
			}
			return c.giftLines(ctx, read, row.GiftID)
		})
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	if c.ActivityID != d.AnniversaryCakeActivityID {
		return appevents.ClaimResult{Awards: result.Awards}, nil
	}
	claimed, err := c.permanentTiersTx(ctx, scope)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	return appevents.ClaimResult{
		Awards:     result.Awards,
		AwardFlags: d.CakeAwardFlags(claimed),
	}, nil
}

// claimShare serves 1095's award_id 1 request: one permanent claim of the single
// activity gift.
func (c Child) claimShare(ctx context.Context, scope appevents.MutationScope, request appevents.RewardRequest, at time.Time) (appevents.ClaimResult, error) {
	if !request.HasAward {
		return appevents.ClaimResult{}, appevents.ErrClaimMalformed
	}
	if request.AwardID != 1 {
		return appevents.ClaimResult{}, refused("the award does not exist")
	}
	row, err := d.ClaimRow(c.ActivityID, request.AwardID)
	if err != nil {
		return appevents.ClaimResult{}, refused("the award does not exist")
	}
	result, err := c.Entitlements.ClaimTx(ctx, scope,
		appevents.Entitlement{RowID: row.ID, Period: appevents.PermanentPeriod(), Choice: 1},
		func(ctx context.Context, read appevents.RewardReadScope) ([]events.RewardLine, error) {
			if !scope.Occurrence.Active(at) {
				return nil, refused("the activity is not running")
			}
			return c.giftLines(ctx, read, row.GiftID)
		})
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	return appevents.ClaimResult{Awards: result.Awards}, nil
}

func (c Child) permanentTiersTx(ctx context.Context, scope appevents.MutationScope) ([]int64, error) {
	claims, err := c.Claims.ClaimsForPlayerTx(ctx, scope.Tx, int64(scope.Actor.PlayerID), scope.Occurrence.ID, appevents.MaxClaimsLimit)
	if err != nil {
		return nil, err
	}
	return permanentTiers(claims), nil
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

// AllowsNoAwardClaim reports the stock MID 231 shape: 1017 (Activity1017.lua:92)
// and 1066 (Activity1066.lua:182) call getActivityReward with no award id.
func (c Child) AllowsNoAwardClaim() bool {
	return c.ActivityID == d.HalloweenActivityID || c.ActivityID == d.AnniversaryCakeActivityID
}

func permanentTiers(claims []appevents.Claim) []int64 {
	tiers := make([]int64, 0, len(claims))
	for _, claim := range claims {
		if claim.Period != appevents.PermanentPeriod() {
			continue
		}
		tiers = append(tiers, claim.Tier)
	}
	return tiers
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
