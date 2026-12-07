package wavee1a

import (
	"context"
	"fmt"
	"time"

	appevents "gxb.local/backend/v2/internal/application/events"
	"gxb.local/backend/v2/internal/domain/events"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// Claims reads the shared claim ledger rows of one occurrence.
type Claims interface {
	ClaimsForPlayerTx(context.Context, tx.Queryer, int64, int64, int) ([]appevents.Claim, error)
}

// Gifts expands one gift row of the caller-pinned content revision. It is the
// same content port events.definition.deploy uses, so a claim grants exactly the
// lines the deploy validated.
type Gifts interface {
	GiftTxAtRevision(context.Context, tx.Queryer, string, int64) ([]events.RewardLine, bool, error)
}

// Child is one Wave E1 Leaf A activity. The same value serves MID 229/234
// details, the pinned catalogue gate and the MID 231 claim.
type Child struct {
	ActivityID   int64
	Entitlements appevents.Entitlements
	Claims       Claims
	Charges      appevents.ChargeReads
	Levels       appevents.LevelReader
	Gifts        Gifts
}

func (c Child) ready() bool {
	if _, known := LevelRequirement(c.ActivityID); !known {
		return false
	}
	return c.Entitlements.Claims != nil && c.Claims != nil && c.Charges != nil && c.Levels != nil
}

func (c Child) claimReady() bool {
	return c.ready() && c.Gifts != nil && c.Entitlements.Grant.Grants != nil
}

// DetailsTx builds the MID 229/234 details object from indexed reads. It never
// writes and never advances shared state.
func (c Child) DetailsTx(ctx context.Context, query tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, at time.Time) (map[string]any, error) {
	if !c.ready() || query == nil || !playerID.Valid() || occurrence.ID <= 0 || at.IsZero() || occurrence.ActivityID != c.ActivityID {
		return nil, appevents.ErrUnavailable
	}
	level, levelKnown, err := c.Levels.PlayerLevelTx(ctx, query, playerID)
	if err != nil {
		return nil, err
	}
	claimedTiers, err := c.claimedTiers(ctx, query, playerID, occurrence.ID)
	if err != nil {
		return nil, err
	}
	switch c.ActivityID {
	case FirstRechargeActivityID:
		charge, _, err := c.Charges.LifetimeChargeTx(ctx, query, playerID)
		if err != nil {
			return nil, err
		}
		return FirstRechargeDetails(charge, len(claimedTiers) > 0), nil
	case SevenDayGoalActivityID:
		return SevenDayGoalDetails(permanentEndTime(occurrence), level, levelKnown, len(claimedTiers) > 0), nil
	case MondayPackActivityID:
		return MondayPackDetails(len(claimedTiers) > 0), nil
	case BeginnerAssistActivityID:
		charge, err := c.chargeCount(ctx, query, playerID, occurrence, at)
		if err != nil {
			return nil, err
		}
		return BeginnerAssistDetails(charge, claimedTiers), nil
	default:
		return nil, appevents.ErrUnavailable
	}
}

// permanentEndTime is the detail end_time of a permanent occurrence. A stored
// ends_at wins, so an operator-scheduled occurrence keeps its own countdown.
func permanentEndTime(occurrence events.Occurrence) int64 {
	if occurrence.EndsAt == nil {
		return 0
	}
	return occurrence.EndsAt.Unix()
}

// AllowsNoAwardClaim keeps the stock MID 231 request shape of 1001/1020/1096.
// Activity1099 always sends its tier as award_id.
func (c Child) AllowsNoAwardClaim() bool { return c.ActivityID != BeginnerAssistActivityID }

// ClaimRewardTx grants one row inside the shared MutationRunner transaction.
// Reservation comes first; only the winning reservation reads the fresh
// eligibility and expands the selected gift.
func (c Child) ClaimRewardTx(ctx context.Context, scope appevents.MutationScope, request appevents.RewardRequest) (appevents.ClaimResult, error) {
	if !c.claimReady() || request.ActivityID != c.ActivityID || scope.Tx == nil || scope.Occurrence.ID <= 0 {
		return appevents.ClaimResult{}, appevents.ErrUnavailable
	}
	at := scope.TimedOperation.DecisionAt()
	if at.IsZero() || !scope.Occurrence.Active(at) {
		return appevents.ClaimResult{}, refused("the activity is not running")
	}
	// Activity1020.lua:50-67 shows the claim button only once server_time
	// reaches end_time. A permanent occurrence has no end, so the gate applies
	// only to a finite schedule.
	if c.ActivityID == SevenDayGoalActivityID && scope.Occurrence.EndsAt != nil && at.Before(*scope.Occurrence.EndsAt) {
		return appevents.ClaimResult{}, refused("the seven-day goals are not complete before the end time")
	}
	if request.Choice != 0 || len(request.ChoiceIDs) > 0 {
		return appevents.ClaimResult{}, appevents.ErrClaimMalformed
	}
	tier := int64(1)
	choice := 1
	awardGiftID := int64(0)
	switch {
	case c.ActivityID == BeginnerAssistActivityID:
		if !request.HasAward {
			return appevents.ClaimResult{}, appevents.ErrClaimMalformed
		}
		if _, _, ok := BeginnerAssistTier(request.AwardID); !ok {
			return appevents.ClaimResult{}, refused("the award does not exist")
		}
		tier = request.AwardID
	case c.ActivityID == FirstRechargeActivityID && request.HasAward:
		// FirstStoreConfirmAwardWindow.lua:65 sends the 1-based
		// activity_first_charge row as award_id; it picks that row's gift but
		// keeps the single claim-ledger row, so one player cannot take two.
		giftID, ok := FirstRechargeGift(request.AwardID)
		if !ok {
			return appevents.ClaimResult{}, appevents.ErrClaimMalformed
		}
		awardGiftID = giftID
		choice = int(request.AwardID)
	case request.HasAward:
		// 1020/1096 send activity_id only; an award_id this row set cannot
		// express is the client's malformed request, not a silent pick.
		return appevents.ClaimResult{}, appevents.ErrClaimMalformed
	}
	result, err := c.Entitlements.ClaimTx(ctx, scope,
		appevents.Entitlement{RowID: tier, Period: appevents.PermanentPeriod(), Choice: choice},
		func(ctx context.Context, read appevents.RewardReadScope) ([]events.RewardLine, error) {
			giftID, err := c.eligibleGift(ctx, read, tier, awardGiftID)
			if err != nil {
				return nil, err
			}
			lines, found, err := c.Gifts.GiftTxAtRevision(ctx, read.Query, read.ContentRevision, giftID)
			if err != nil {
				return nil, err
			}
			if !found || len(lines) == 0 {
				return nil, appevents.ErrUnavailable
			}
			return lines, nil
		})
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	return appevents.ClaimResult{Awards: result.Awards}, nil
}

// eligibleGift applies the activity's fresh claim gate inside the winning
// reservation and names the gift it grants. awardGiftID is the row the request
// selected; zero keeps the activity's legacy single gift.
func (c Child) eligibleGift(ctx context.Context, read appevents.RewardReadScope, tier, awardGiftID int64) (int64, error) {
	level, levelKnown, err := c.Levels.PlayerLevelTx(ctx, read.Query, read.Actor.PlayerID)
	if err != nil {
		return 0, err
	}
	requirement, _ := LevelRequirement(c.ActivityID)
	if !levelKnown || level < requirement {
		return 0, refused("the player level requirement is not met")
	}
	switch c.ActivityID {
	case FirstRechargeActivityID:
		charge, _, err := c.Charges.LifetimeChargeTx(ctx, read.Query, read.Actor.PlayerID)
		if err != nil {
			return 0, err
		}
		if charge <= 0 {
			return 0, refused("the player has not recharged yet")
		}
		if awardGiftID > 0 {
			return awardGiftID, nil
		}
		return firstRechargeGiftID, nil
	case SevenDayGoalActivityID:
		giftID, ok := SevenDayGoalGift(level)
		if !ok {
			return 0, refused("the player has not reached the first goal level")
		}
		return giftID, nil
	case MondayPackActivityID:
		return mondayPackGiftID, nil
	case BeginnerAssistActivityID:
		threshold, giftID, ok := BeginnerAssistTier(tier)
		if !ok {
			return 0, refused("the award does not exist")
		}
		charge, err := c.chargeCount(ctx, read.Query, read.Actor.PlayerID, read.Occurrence, read.DecisionAt)
		if err != nil {
			return 0, err
		}
		if charge < threshold {
			return 0, refused("the recharge threshold is not met")
		}
		return giftID, nil
	default:
		return 0, appevents.ErrUnavailable
	}
}

// chargeCount sums the player's qualifying charge over the occurrence window.
func (c Child) chargeCount(ctx context.Context, query tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, at time.Time) (int64, error) {
	to := at
	if occurrence.EndsAt != nil && occurrence.EndsAt.Before(to) {
		to = *occurrence.EndsAt
	}
	if !to.After(occurrence.StartsAt) {
		return 0, nil
	}
	return c.Charges.PlayerChargeTx(ctx, query, playerID, occurrence.StartsAt, to)
}

// claimedTiers lists the permanent-period claim rows of one occurrence.
func (c Child) claimedTiers(ctx context.Context, query tx.Queryer, playerID identity.PlayerID, occurrenceID int64) ([]int64, error) {
	claims, err := c.Claims.ClaimsForPlayerTx(ctx, query, int64(playerID), occurrenceID, appevents.MaxClaimsLimit)
	if err != nil {
		return nil, err
	}
	tiers := make([]int64, 0, len(claims))
	for _, claim := range claims {
		if claim.Period == appevents.PermanentPeriod() {
			tiers = append(tiers, claim.Tier)
		}
	}
	return tiers, nil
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
	for _, giftID := range GiftIDs(activityID) {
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

// SettleMinigameTx settles nothing: every award is a per-player claim and the
// client keeps no unclaimed tier mail.
func (Child) SettleMinigameTx(context.Context, tx.Tx, events.Occurrence, time.Time) error {
	return nil
}

// PurgeMinigameTx deletes nothing: the activities keep no state of their own.
func (c Child) PurgeMinigameTx(context.Context, tx.Tx, time.Time, int) (int64, error) {
	return 0, nil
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
