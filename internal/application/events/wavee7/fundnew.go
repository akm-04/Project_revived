package wavee7

import (
	"context"
	"time"

	appevents "gxb.local/backend/v2/internal/application/events"
	"gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/wavee7"
	"gxb.local/backend/v2/internal/domain/grant"
	"gxb.local/backend/v2/internal/domain/identity"
	dp "gxb.local/backend/v2/internal/domain/privilege"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// FundNew is event 1166's module: MID 229 details, the level rebate MID 231
// claim and the tap resolver for the three fund charge ids.
type FundNew struct {
	Occurrences  Occurrences
	Purchases    Purchases
	Claims       Claims
	Levels       Levels
	Entitlements appevents.Entitlements
}

func (c *FundNew) detailsReady() bool {
	return c != nil && c.Purchases != nil && c.Claims != nil
}

func (c *FundNew) claimReady() bool {
	return c.detailsReady() && c.Levels != nil && c.Entitlements.Claims != nil && c.Entitlements.Grant.Grants != nil
}

func (c *FundNew) resolverReady() bool {
	return c != nil && c.Occurrences != nil && c.Purchases != nil
}

func (c *FundNew) DetailsTx(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, at time.Time) (map[string]any, error) {
	return c.ExactDetailsTx(ctx, q, playerID, occurrence, appevents.DefinitionRecord{}, at)
}

// ExactDetailsTx builds the MID 229 object from indexed reads only.
func (c *FundNew) ExactDetailsTx(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, _ appevents.DefinitionRecord, at time.Time) (map[string]any, error) {
	if !c.detailsReady() || q == nil || !playerID.Valid() || occurrence.ID <= 0 || at.IsZero() || occurrence.ActivityID != d.FundNewActivityID {
		return nil, d.ErrInvalid
	}
	return c.detailsTx(ctx, q, playerID, occurrence, at)
}

func (c *FundNew) detailsTx(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, at time.Time) (map[string]any, error) {
	counts, err := paidCountsTx(ctx, q, c.Purchases, playerID, occurrence, at, d.FundChargeIDs())
	if err != nil {
		return nil, err
	}
	claims, err := c.Claims.ClaimsForPlayerTx(ctx, q, int64(playerID), occurrence.ID, appevents.MaxClaimsLimit)
	if err != nil {
		return nil, err
	}
	claimed := make(map[int64]bool, len(claims))
	for _, claim := range claims {
		if claim.Period == appevents.ClaimPeriodPermanent {
			claimed[claim.Tier] = true
		}
	}
	bought := make([]bool, d.FundTierCount)
	tiers := d.FundTiers()
	for index, tier := range tiers {
		bought[index] = counts[tier.ChargeID] > 0
	}
	flags := make(map[int64][]bool, len(tiers))
	for _, tier := range tiers {
		rows := d.FundRebates(tier.ID)
		tierFlags := make([]bool, len(rows))
		for index, rebate := range rows {
			tierFlags[index] = claimed[d.FundRowID(tier.ID, rebate.Level)]
		}
		flags[tier.ID] = tierFlags
	}
	return d.FundDetails(bought, flags)
}

// ClaimRewardTx serves MID 231: award_id is the tier, sub_award_id the 1-based
// position of the rebate row in that tier's client list.
func (c *FundNew) ClaimRewardTx(ctx context.Context, scope appevents.MutationScope, request appevents.RewardRequest) (appevents.ClaimResult, error) {
	if !c.claimReady() || request.ActivityID != d.FundNewActivityID || !request.HasAward {
		return appevents.ClaimResult{}, appevents.ErrClaimRejected
	}
	if request.Choice <= 0 || len(request.ChoiceIDs) > 0 {
		return appevents.ClaimResult{}, appevents.ErrClaimMalformed
	}
	at := scope.TimedOperation.DecisionAt()
	if scope.Occurrence.State(at) != events.PhaseRunning {
		return appevents.ClaimResult{}, appevents.ErrClaimRejected
	}
	tier, found := d.FundTierOf(request.AwardID)
	if !found {
		return appevents.ClaimResult{}, appevents.ErrClaimMalformed
	}
	rebate, found := d.FundRebateAt(tier.ID, int64(request.Choice))
	if !found {
		return appevents.ClaimResult{}, appevents.ErrClaimMalformed
	}
	counts, err := paidCountsTx(ctx, scope.Tx, c.Purchases, scope.Actor.PlayerID, scope.Occurrence, at, []int64{tier.ChargeID})
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	level, foundLevel, err := c.Levels.PlayerLevelTx(ctx, scope.Tx, scope.Actor.PlayerID)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	if !foundLevel {
		level = 0
	}
	claims, err := c.Claims.ClaimsForPlayerTx(ctx, scope.Tx, int64(scope.Actor.PlayerID), scope.Occurrence.ID, appevents.MaxClaimsLimit)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	rowID := d.FundRowID(tier.ID, rebate.Level)
	claimed := false
	for _, claim := range claims {
		if claim.Period == appevents.ClaimPeriodPermanent && claim.Tier == rowID {
			claimed = true
			break
		}
	}
	if err := d.FundClaimAllowed(tier, rebate, counts[tier.ChargeID] > 0, claimed, level); err != nil {
		return appevents.ClaimResult{}, claimRefused(err)
	}
	result, err := c.Entitlements.ClaimTx(ctx, scope, appevents.Entitlement{RowID: rowID, Period: appevents.PermanentPeriod(), Choice: 1},
		func(context.Context, appevents.RewardReadScope) ([]events.RewardLine, error) {
			return []events.RewardLine{{Kind: events.RewardKindCurrency, ResourceKey: "crystal", Amount: rebate.Diamonds}}, nil
		})
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	return appevents.ClaimResult{Awards: result.Awards}, nil
}

func (c *FundNew) OwnsCharge(chargeID int64) bool {
	_, found := d.FundTierOfCharge(chargeID)
	return found
}

// ResolveEventPackTx answers the commerceprivilege tap for one fund tier: the
// tier's diamond value is granted by the tap, the rebates stay claimable.
func (c *FundNew) ResolveEventPackTx(ctx context.Context, t tx.Tx, actor identity.ActorContext, chargeID int64, revision string, at time.Time, _ operation.Context) (dp.ChargeProduct, []grant.Line, error) {
	tier, found := d.FundTierOfCharge(chargeID)
	if !c.resolverReady() || !found || t == nil || revision == "" || at.IsZero() || !actor.PlayerID.Valid() || !actor.LogicalServerID.Valid() {
		return dp.ChargeProduct{}, nil, dp.ErrChargeRefused
	}
	occurrence, err := c.Occurrences.ActiveOccurrenceTx(ctx, t, int64(actor.LogicalServerID), d.FundNewActivityID, at)
	if err != nil {
		return dp.ChargeProduct{}, nil, err
	}
	if !running(occurrence, at) {
		return dp.ChargeProduct{}, nil, dp.ErrChargeRefused
	}
	counts, err := paidCountsTx(ctx, t, c.Purchases, actor.PlayerID, *occurrence, at, []int64{tier.ChargeID})
	if err != nil {
		return dp.ChargeProduct{}, nil, err
	}
	if counts[tier.ChargeID] > 0 {
		return dp.ChargeProduct{}, nil, dp.ErrChargeRefused
	}
	return dp.ChargeProduct{ID: chargeID, Diamond: tier.Diamond}, nil, nil
}

// CheckCatalogueTx is the module's pinned-readiness gate: the fund grants no
// gift row, so the activity id is the whole check.
func (c *FundNew) CheckCatalogueTx(ctx context.Context, q tx.Queryer, activityID int64, revision string) error {
	if c == nil || c.Purchases == nil || c.Claims == nil || q == nil || activityID != d.FundNewActivityID || revision == "" {
		return appevents.ErrCatalogueMissing
	}
	return nil
}

// SettleMinigameTx settles nothing: unclaimed rebates expire.
func (c *FundNew) SettleMinigameTx(ctx context.Context, t tx.Tx, occurrence events.Occurrence, at time.Time) error {
	if !c.detailsReady() || t == nil || occurrence.ID <= 0 || at.IsZero() || occurrence.ActivityID != d.FundNewActivityID {
		return d.ErrInvalid
	}
	return nil
}

// PurgeMinigameTx deletes nothing: the family keeps no state of its own.
func (c *FundNew) PurgeMinigameTx(context.Context, tx.Tx, time.Time, int) (int64, error) {
	return 0, nil
}

var (
	_ appevents.ActivityDetailBuilder      = (*FundNew)(nil)
	_ appevents.ExactActivityDetailBuilder = (*FundNew)(nil)
	_ appevents.TransactionalClaims        = (*FundNew)(nil)
	_ appevents.MinigameChild              = (*FundNew)(nil)
	_ appevents.CatalogueReadiness         = (*FundNew)(nil)
	_ PackResolver                         = (*FundNew)(nil)
)
