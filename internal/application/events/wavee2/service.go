package wavee2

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

// Gifts expands one gift row of the caller-pinned content revision.
type Gifts interface {
	GiftTxAtRevision(context.Context, tx.Queryer, string, int64) ([]events.RewardLine, bool, error)
}

// Child is one Wave E2 activity: MID 229/234 details, the pinned catalogue gate
// and the MID 231 claim all read the same rule table.
type Child struct {
	ActivityID   int64
	Entitlements appevents.Entitlements
	Claims       Claims
	Charges      appevents.ChargeReads
	Spends       appevents.SpendReads
	Gifts        Gifts
}

func (c Child) detailsReady() bool {
	rule, known := RuleOf(c.ActivityID)
	if !known || c.Claims == nil {
		return false
	}
	if rule.Kind == KindSpend {
		return c.Spends != nil
	}
	return c.Charges != nil
}

func (c Child) claimReady() bool {
	return c.detailsReady() && c.Gifts != nil && c.Entitlements.Claims != nil && c.Entitlements.Grant.Grants != nil
}

// DetailsTx builds the MID 229/234 details object from indexed reads. It never
// writes and never advances shared state.
func (c Child) DetailsTx(ctx context.Context, query tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, at time.Time) (map[string]any, error) {
	rule, known := RuleOf(c.ActivityID)
	if !known || !c.detailsReady() || query == nil || !playerID.Valid() || occurrence.ID <= 0 || at.IsZero() || occurrence.ActivityID != c.ActivityID {
		return nil, appevents.ErrUnavailable
	}
	claimedTiers, err := c.claimedTiers(ctx, query, playerID, occurrence.ID)
	if err != nil {
		return nil, err
	}
	progress, err := c.progressTx(ctx, query, playerID, rule, occurrence, at)
	if err != nil {
		return nil, err
	}
	return rule.Details(progress, claimedTiers), nil
}

// ClaimRewardTx grants one tier inside the shared MutationRunner transaction.
// Reservation comes first; only the winning reservation reads the fresh
// progress and expands the selected gift.
func (c Child) ClaimRewardTx(ctx context.Context, scope appevents.MutationScope, request appevents.RewardRequest) (appevents.ClaimResult, error) {
	rule, known := RuleOf(c.ActivityID)
	if !known || !c.claimReady() || request.ActivityID != c.ActivityID || scope.Tx == nil || scope.Occurrence.ID <= 0 {
		return appevents.ClaimResult{}, appevents.ErrUnavailable
	}
	if !request.HasAward || request.Choice != 0 || len(request.ChoiceIDs) > 0 {
		return appevents.ClaimResult{}, appevents.ErrClaimMalformed
	}
	tier, found := rule.TierOf(request.AwardID)
	if !found {
		return appevents.ClaimResult{}, refused("the award does not exist")
	}
	at := scope.TimedOperation.DecisionAt()
	if at.IsZero() || !scope.Occurrence.Active(at) {
		return appevents.ClaimResult{}, refused("the activity is not running")
	}
	result, err := c.Entitlements.ClaimTx(ctx, scope,
		appevents.Entitlement{RowID: tier.ID, Period: appevents.PermanentPeriod(), Choice: 1},
		func(ctx context.Context, read appevents.RewardReadScope) ([]events.RewardLine, error) {
			progress, err := c.progressTx(ctx, read.Query, read.Actor.PlayerID, rule, read.Occurrence, read.DecisionAt)
			if err != nil {
				return nil, err
			}
			if progress < tier.Threshold {
				return nil, refused("the threshold is not met")
			}
			lines, found, err := c.Gifts.GiftTxAtRevision(ctx, read.Query, read.ContentRevision, tier.GiftID)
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

// progressTx reads the rule's accumulated progress. Charge activities sum the
// occurrence window; 1035 reads the lifetime charge; spend activities sum the
// i5 spend ledger for the rule's resource key.
func (c Child) progressTx(ctx context.Context, query tx.Queryer, playerID identity.PlayerID, rule Rule, occurrence events.Occurrence, at time.Time) (int64, error) {
	switch rule.Kind {
	case KindLifetimeCharge:
		charge, _, err := c.Charges.LifetimeChargeTx(ctx, query, playerID)
		return charge, err
	case KindCharge:
		from, to, ok := progressWindow(occurrence, at)
		if !ok {
			return 0, nil
		}
		return c.Charges.PlayerChargeTx(ctx, query, playerID, from, to)
	case KindSpend:
		from, to, ok := progressWindow(occurrence, at)
		if !ok {
			return 0, nil
		}
		return c.Spends.SpendWindowTx(ctx, query, playerID, rule.Resource, from, to)
	default:
		return 0, appevents.ErrUnavailable
	}
}

// progressWindow is the occurrence window capped at the decision instant.
func progressWindow(occurrence events.Occurrence, at time.Time) (time.Time, time.Time, bool) {
	to := at
	if occurrence.EndsAt != nil && occurrence.EndsAt.Before(to) {
		to = *occurrence.EndsAt
	}
	if !to.After(occurrence.StartsAt) {
		return time.Time{}, time.Time{}, false
	}
	return occurrence.StartsAt, to, true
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
	rule, known := RuleOf(activityID)
	if !known || activityID != c.ActivityID || query == nil {
		return appevents.ErrCatalogueMissing
	}
	if c.Gifts == nil || revision == "" {
		return appevents.ErrUnavailable
	}
	for _, giftID := range rule.GiftIDs() {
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

func refused(reason string) error {
	return fmt.Errorf("%w: %s", appevents.ErrClaimRejected, reason)
}

var (
	_ appevents.ActivityDetailBuilder = Child{}
	_ appevents.TransactionalClaims   = Child{}
	_ appevents.MinigameChild         = Child{}
	_ appevents.CatalogueReadiness    = Child{}
)
