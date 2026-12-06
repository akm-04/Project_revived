// Package wavee8i2 applies the three dedicated-MID activities of the wave:
// 1124 and 1231 Hot Spring gift sheets (MID 3105/3109 ACTIVITY_*_AWARD) and
// 1128 New Growth Fund (MID 2052 BUY_FUND_NEW plus the MID 231 level rebate).
// Every mutation runs through the shared MutationRunner, the shared claim
// ledger and ChoiceGrant; no activity keeps state of its own, so the wave adds
// no migration.
package wavee8i2

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	appevents "gxb.local/backend/v2/internal/application/events"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/wavee8i2"
	"gxb.local/backend/v2/internal/domain/identity"
	itemsenergy "gxb.local/backend/v2/internal/domain/itemsenergy"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

const (
	claimHotSpringAction = "claim_hot_spring_award"
	claimHotSpringSchema = "gxb.events.wavee8i2.claim_hot_spring.v1"
	buyFundAction        = "buy_fund_new"
	buyFundSchema        = "gxb.events.wavee8i2.buy_fund_new.v1"
)

// Claims reads the shared claim ledger rows of one occurrence.
type Claims interface {
	ClaimsForPlayerTx(context.Context, tx.Queryer, int64, int64, int) ([]appevents.Claim, error)
}

// Gifts expands one gift row of the caller-pinned content revision.
type Gifts interface {
	GiftTxAtRevision(context.Context, tx.Queryer, string, int64) ([]events.RewardLine, bool, error)
	GiftLinesTxAtRevision(context.Context, tx.Queryer, string, int64, itemsenergy.UniformSource) ([]events.RewardLine, bool, error)
}

// Privileges is the existing Commerce VIP reader.
type Privileges interface {
	SnapshotTx(context.Context, tx.Queryer, identity.PlayerID, time.Time) (appi5.PrivilegeSnapshot, error)
}

// Levels reads the actor's current level inside the caller's transaction.
type Levels interface {
	PlayerLevelTx(context.Context, tx.Queryer, identity.PlayerID) (int64, bool, error)
}

// Costs debits a material cost inside the caller's transaction.
type Costs interface {
	DebitMaterialCostTx(context.Context, tx.Tx, identity.PlayerID, appi5.MaterialCost, operation.Context) (appi5.MaterialDebitResult, error)
}

// AwardRequest is the parsed MID 3105/3109 request.
type AwardRequest struct {
	ActivityID int64 `json:"activity_id"`
	AwardID    int64 `json:"award_id"`
}

// FundBuyRequest is the parsed MID 2052 request.
type FundBuyRequest struct {
	FundID int64 `json:"fund_id"`
}

// HotSpring is event 1124's or 1231's module: the MID 229/234 details and the
// dedicated MID 3105/3109 claim.
type HotSpring struct {
	ActivityID   int64
	Claims       Claims
	Gifts        Gifts
	Charges      appevents.ChargeReads
	Entitlements appevents.Entitlements
	Mutations    *appevents.MutationRunner
}

func (c *HotSpring) detailsReady() bool {
	return c != nil && c.Claims != nil && c.Charges != nil &&
		(c.ActivityID == d.HotSpring1124ActivityID || c.ActivityID == d.HotSpring1231ActivityID)
}

func (c *HotSpring) claimReady() bool {
	return c.detailsReady() && c.Gifts != nil && c.Mutations != nil &&
		c.Entitlements.Claims != nil && c.Entitlements.Grant.Grants != nil
}

// DetailsTx builds the MID 229/234 object from indexed reads only.
func (c *HotSpring) DetailsTx(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, at time.Time) (map[string]any, error) {
	if !c.detailsReady() || q == nil || !playerID.Valid() || occurrence.ID <= 0 || at.IsZero() || occurrence.ActivityID != c.ActivityID {
		return nil, appevents.ErrUnavailable
	}
	claims, err := c.Claims.ClaimsForPlayerTx(ctx, q, int64(playerID), occurrence.ID, appevents.MaxClaimsLimit)
	if err != nil {
		return nil, err
	}
	charge, err := c.windowCharge(ctx, q, playerID, occurrence, at)
	if err != nil {
		return nil, err
	}
	return d.HotSpringDetails(c.ActivityID, permanentTiers(claims), charge)
}

// ExactDetailsTx pins the details projection to the occurrence's exact
// definition revision and content.
func (c *HotSpring) ExactDetailsTx(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, definition appevents.DefinitionRecord, at time.Time) (map[string]any, error) {
	if definition.ContentRevision == "" {
		return nil, appevents.ErrCatalogueMissing
	}
	if err := c.CheckCatalogueTx(ctx, q, occurrence.ActivityID, definition.ContentRevision); err != nil {
		return nil, err
	}
	return c.DetailsTx(ctx, q, playerID, occurrence, at)
}

// ClaimAward serves the dedicated MID 3105/3109 award claim.
func (c *HotSpring) ClaimAward(ctx context.Context, actor identity.ActorContext, request AwardRequest, current operation.Context) (map[string]any, error) {
	if !c.claimReady() || !actor.PlayerID.Valid() || !actor.LogicalServerID.Valid() {
		return nil, appevents.ErrUnavailable
	}
	if request.ActivityID != c.ActivityID || request.AwardID <= 0 {
		return nil, appevents.ErrClaimMalformed
	}
	if _, found := d.HotSpringRowOf(c.ActivityID, request.AwardID); !found {
		return nil, appevents.ErrClaimMalformed
	}
	parameters, err := json.Marshal(request)
	if err != nil {
		return nil, err
	}
	return c.run(ctx, actor, current, parameters, func(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
		return c.claim(ctx, scope, request)
	})
}

func (c *HotSpring) claim(ctx context.Context, scope appevents.MutationScope, request AwardRequest) (json.RawMessage, error) {
	at := scope.TimedOperation.DecisionAt()
	if at.IsZero() || scope.Occurrence.State(at) != events.PhaseRunning {
		return nil, refused("the activity is not running")
	}
	row, found := d.HotSpringRowOf(c.ActivityID, request.AwardID)
	if !found {
		return nil, malformed("the hot spring row does not exist")
	}
	result, err := c.Entitlements.ClaimTx(ctx, scope,
		appevents.Entitlement{RowID: row.ID, Period: appevents.PermanentPeriod(), Choice: 1},
		func(ctx context.Context, read appevents.RewardReadScope) ([]events.RewardLine, error) {
			claims, err := c.Claims.ClaimsForPlayerTx(ctx, read.Query, int64(read.Actor.PlayerID), read.Occurrence.ID, appevents.MaxClaimsLimit)
			if err != nil {
				return nil, err
			}
			claimed := permanentTiers(claims)
			// ClaimTx reserved this row before the callback; the level gate must
			// not see its own reservation.
			delete(claimed, row.ID)
			charge, err := c.windowCharge(ctx, read.Query, read.Actor.PlayerID, read.Occurrence, read.DecisionAt)
			if err != nil {
				return nil, err
			}
			if err := d.HotSpringClaimAllowed(c.ActivityID, row, claimed, charge); err != nil {
				return nil, claimRuleError(err)
			}
			return c.giftLines(ctx, read, row.GiftID)
		})
	if err != nil {
		return nil, err
	}
	return json.Marshal(map[string]any{"awards": result.Awards})
}

func (c *HotSpring) windowCharge(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, at time.Time) (int64, error) {
	from := occurrence.StartsAt.UTC()
	to := at.UTC()
	if occurrence.EndsAt != nil && occurrence.EndsAt.Before(to) {
		to = occurrence.EndsAt.UTC()
	}
	if !to.After(from) {
		return 0, nil
	}
	return c.Charges.PlayerChargeTx(ctx, q, playerID, from, to)
}

func (c *HotSpring) giftLines(ctx context.Context, read appevents.RewardReadScope, giftID int64) ([]events.RewardLine, error) {
	lines, found, err := c.Gifts.GiftLinesTxAtRevision(ctx, read.Query, read.ContentRevision, giftID, read.Stream)
	if err != nil {
		return nil, err
	}
	if !found || len(lines) == 0 {
		return nil, appevents.ErrUnavailable
	}
	return lines, nil
}

// CheckCatalogueTx is the pinned-catalogue gate: every hot-spring gift must
// expand from the caller's exact content revision.
func (c *HotSpring) CheckCatalogueTx(ctx context.Context, q tx.Queryer, activityID int64, revision string) error {
	if c == nil || c.Gifts == nil || q == nil || activityID != c.ActivityID || revision == "" {
		return appevents.ErrCatalogueMissing
	}
	for _, giftID := range d.HotSpringGiftIDs(activityID) {
		lines, found, err := c.Gifts.GiftTxAtRevision(ctx, q, revision, giftID)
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
func (c *HotSpring) SettleMinigameTx(_ context.Context, t tx.Tx, occurrence events.Occurrence, at time.Time) error {
	if !c.detailsReady() || t == nil || occurrence.ID <= 0 || at.IsZero() || occurrence.ActivityID != c.ActivityID {
		return d.ErrInvalid
	}
	return nil
}

// PurgeMinigameTx deletes nothing: the activity keeps no state of its own.
func (c *HotSpring) PurgeMinigameTx(context.Context, tx.Tx, time.Time, int) (int64, error) {
	return 0, nil
}

func (c *HotSpring) run(ctx context.Context, actor identity.ActorContext, current operation.Context, parameters json.RawMessage, body appevents.MutationBody) (map[string]any, error) {
	raw, err := c.Mutations.Run(ctx, actor, current, appevents.MutationRequest{
		ActivityID: c.ActivityID, Action: claimHotSpringAction, Parameters: parameters,
		ResultSchema: claimHotSpringSchema, PolicyVersion: d.PolicyID,
	}, body)
	if err != nil {
		return nil, err
	}
	var reply map[string]any
	if err := json.Unmarshal(raw, &reply); err != nil {
		return nil, err
	}
	return reply, nil
}

// Fund is event 1128's module: the MID 229/234 details, the dedicated MID 2052
// crystal purchase and the MID 231 level rebate.
type Fund struct {
	Claims       Claims
	Levels       Levels
	Privileges   Privileges
	Costs        Costs
	Entitlements appevents.Entitlements
	Mutations    *appevents.MutationRunner
}

func (c *Fund) detailsReady() bool {
	return c != nil && c.Claims != nil
}

func (c *Fund) claimReady() bool {
	return c.detailsReady() && c.Levels != nil &&
		c.Entitlements.Claims != nil && c.Entitlements.Grant.Grants != nil
}

func (c *Fund) mutationReady() bool {
	return c != nil && c.Mutations != nil && c.Privileges != nil && c.Costs != nil && c.Entitlements.Claims != nil
}

// DetailsTx builds the MID 229/234 object from the shared claim ledger.
func (c *Fund) DetailsTx(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, at time.Time) (map[string]any, error) {
	if !c.detailsReady() || q == nil || !playerID.Valid() || occurrence.ID <= 0 || at.IsZero() || occurrence.ActivityID != d.FundNewActivityID {
		return nil, appevents.ErrUnavailable
	}
	claims, err := c.Claims.ClaimsForPlayerTx(ctx, q, int64(playerID), occurrence.ID, appevents.MaxClaimsLimit)
	if err != nil {
		return nil, err
	}
	bought := make([]bool, d.FundTierCount)
	flags := make(map[int64][]bool, d.FundTierCount)
	for _, tier := range d.FundTiers() {
		tierFlags := make([]bool, d.FundRebateCount)
		for _, claim := range claims {
			if claim.Period != appevents.ClaimPeriodPermanent {
				continue
			}
			if claim.Tier == d.FundPurchaseRowID(tier.ID) {
				bought[tier.ID-1] = true
				continue
			}
			tierID, level, ok := d.FundRowParts(claim.Tier)
			if !ok || tierID != tier.ID {
				continue
			}
			if index, found := d.FundRebateIndex(tierID, level); found {
				tierFlags[index-1] = true
			}
		}
		flags[tier.ID] = tierFlags
	}
	return d.FundDetails(bought, flags)
}

// ExactDetailsTx pins the details projection to the occurrence's exact
// definition revision and content.
func (c *Fund) ExactDetailsTx(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, definition appevents.DefinitionRecord, at time.Time) (map[string]any, error) {
	if definition.ContentRevision == "" {
		return nil, appevents.ErrCatalogueMissing
	}
	if err := c.CheckCatalogueTx(ctx, q, occurrence.ActivityID, definition.ContentRevision); err != nil {
		return nil, err
	}
	return c.DetailsTx(ctx, q, playerID, occurrence, at)
}

// Buy serves MID 2052: one crystal purchase that marks the fund bought and
// grants nothing immediately (the rebates are the MID 231 claims).
func (c *Fund) Buy(ctx context.Context, actor identity.ActorContext, fundID int64, current operation.Context) (map[string]any, error) {
	if !c.mutationReady() || !actor.PlayerID.Valid() || !actor.LogicalServerID.Valid() {
		return nil, appevents.ErrUnavailable
	}
	if fundID <= 0 {
		return nil, appevents.ErrClaimMalformed
	}
	if _, found := d.FundTierOf(fundID); !found {
		return nil, appevents.ErrClaimMalformed
	}
	parameters, err := json.Marshal(FundBuyRequest{FundID: fundID})
	if err != nil {
		return nil, err
	}
	raw, err := c.Mutations.Run(ctx, actor, current, appevents.MutationRequest{
		ActivityID: d.FundNewActivityID, Action: buyFundAction, Parameters: parameters,
		ResultSchema: buyFundSchema, PolicyVersion: d.PolicyID,
	}, func(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
		return c.buy(ctx, scope, fundID)
	})
	if err != nil {
		return nil, err
	}
	var reply map[string]any
	if err := json.Unmarshal(raw, &reply); err != nil {
		return nil, err
	}
	return reply, nil
}

func (c *Fund) buy(ctx context.Context, scope appevents.MutationScope, fundID int64) (json.RawMessage, error) {
	at := scope.TimedOperation.DecisionAt()
	if at.IsZero() || scope.Occurrence.State(at) != events.PhaseRunning || scope.Definition.Body.Archetype != events.ArchetypeMinigame {
		return nil, refused("the activity is not running")
	}
	tier, found := d.FundTierOf(fundID)
	if !found {
		return nil, malformed("the fund does not exist")
	}
	claims, err := c.Claims.ClaimsForPlayerTx(ctx, scope.Tx, int64(scope.Actor.PlayerID), scope.Occurrence.ID, appevents.MaxClaimsLimit)
	if err != nil {
		return nil, err
	}
	bought := false
	for _, claim := range claims {
		if claim.Period == appevents.ClaimPeriodPermanent && claim.Tier == d.FundPurchaseRowID(tier.ID) {
			bought = true
			break
		}
	}
	privileges, err := c.Privileges.SnapshotTx(ctx, scope.Tx, scope.Actor.PlayerID, at)
	if err != nil {
		return nil, err
	}
	if err := d.FundPurchaseAllowed(tier, privileges.VIPLevel, bought); err != nil {
		return nil, claimRuleError(err)
	}
	claim := appevents.Claim{
		PlayerID: int64(scope.Actor.PlayerID), OccurrenceID: scope.Occurrence.ID,
		Tier: d.FundPurchaseRowID(tier.ID), Period: appevents.PermanentPeriod(), Choice: 1,
		ClaimedAt: at.UTC(), GrantReceipt: purchaseReceipt(scope, tier.ID),
	}
	if _, inserted, err := c.Entitlements.Claims.InsertClaimTx(ctx, scope.Tx, claim); err != nil {
		return nil, err
	} else if !inserted {
		return nil, refused("the fund is already bought")
	}
	cost := appi5.MaterialCost{Scalars: []appi5.ScalarMaterialCost{{ResourceKey: d.CrystalResourceKey, Amount: tier.Cost}}}
	if _, err := c.Costs.DebitMaterialCostTx(ctx, scope.Tx, scope.Actor.PlayerID, cost, scope.GrantOperation); err != nil {
		return nil, err
	}
	return json.Marshal(map[string]any{"is_buy": int64(1)})
}

// ClaimRewardTx serves MID 231: award_id is the fund and sub_award_id the
// one-based rebate row position the client sends (Activity1128.lua:263).
func (c *Fund) ClaimRewardTx(ctx context.Context, scope appevents.MutationScope, request appevents.RewardRequest) (appevents.ClaimResult, error) {
	if !c.claimReady() || request.ActivityID != d.FundNewActivityID || scope.Tx == nil || scope.Occurrence.ID <= 0 {
		return appevents.ClaimResult{}, appevents.ErrUnavailable
	}
	if !request.HasAward || request.Choice <= 0 || len(request.ChoiceIDs) > 0 {
		return appevents.ClaimResult{}, appevents.ErrClaimMalformed
	}
	at := scope.TimedOperation.DecisionAt()
	if at.IsZero() || scope.Occurrence.State(at) != events.PhaseRunning {
		return appevents.ClaimResult{}, refused("the activity is not running")
	}
	tier, found := d.FundTierOf(request.AwardID)
	if !found {
		return appevents.ClaimResult{}, appevents.ErrClaimMalformed
	}
	rebate, found := d.FundRebateAt(tier.ID, int64(request.Choice))
	if !found {
		return appevents.ClaimResult{}, appevents.ErrClaimMalformed
	}
	claims, err := c.Claims.ClaimsForPlayerTx(ctx, scope.Tx, int64(scope.Actor.PlayerID), scope.Occurrence.ID, appevents.MaxClaimsLimit)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	bought := false
	claimed := false
	rowID := d.FundRowID(tier.ID, rebate.Level)
	for _, claim := range claims {
		if claim.Period != appevents.ClaimPeriodPermanent {
			continue
		}
		if claim.Tier == d.FundPurchaseRowID(tier.ID) {
			bought = true
		}
		if claim.Tier == rowID {
			claimed = true
		}
	}
	level, foundLevel, err := c.Levels.PlayerLevelTx(ctx, scope.Tx, scope.Actor.PlayerID)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	if !foundLevel {
		level = 0
	}
	if err := d.FundClaimAllowed(tier, rebate, bought, claimed, level); err != nil {
		return appevents.ClaimResult{}, claimRuleError(err)
	}
	result, err := c.Entitlements.ClaimTx(ctx, scope,
		appevents.Entitlement{RowID: rowID, Period: appevents.PermanentPeriod(), Choice: 1},
		func(context.Context, appevents.RewardReadScope) ([]events.RewardLine, error) {
			return []events.RewardLine{{Kind: events.RewardKindCurrency, ResourceKey: d.CrystalResourceKey, Amount: rebate.Diamonds}}, nil
		})
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	return appevents.ClaimResult{Awards: result.Awards}, nil
}

// CheckCatalogueTx is the module's pinned-readiness gate: the fund grants
// currency only, so a non-empty content revision is the whole check.
func (c *Fund) CheckCatalogueTx(_ context.Context, q tx.Queryer, activityID int64, revision string) error {
	if c == nil || q == nil || activityID != d.FundNewActivityID || revision == "" {
		return appevents.ErrCatalogueMissing
	}
	return nil
}

// SettleMinigameTx settles nothing: unclaimed rebates expire with the window.
func (c *Fund) SettleMinigameTx(_ context.Context, t tx.Tx, occurrence events.Occurrence, at time.Time) error {
	if !c.detailsReady() || t == nil || occurrence.ID <= 0 || at.IsZero() || occurrence.ActivityID != d.FundNewActivityID {
		return d.ErrInvalid
	}
	return nil
}

// PurgeMinigameTx deletes nothing: the family keeps no state of its own.
func (c *Fund) PurgeMinigameTx(context.Context, tx.Tx, time.Time, int) (int64, error) {
	return 0, nil
}

// HotSpringModule is activity 1124's or 1231's EA-17 registration.
func HotSpringModule(child *HotSpring) appevents.Module {
	return appevents.Module{
		ActivityID: child.ActivityID, Archetype: events.ArchetypeMinigame,
		Details: child, Minigame: child, Catalogue: child,
	}
}

// FundModule is event 1128's EA-17 registration.
func FundModule(child *Fund) appevents.Module {
	return appevents.Module{
		ActivityID: d.FundNewActivityID, Archetype: events.ArchetypeMinigame,
		Details: child, Minigame: child, TransactionalClaims: child, Catalogue: child,
	}
}

func permanentTiers(claims []appevents.Claim) map[int64]bool {
	out := make(map[int64]bool, len(claims))
	for _, claim := range claims {
		if claim.Period == appevents.ClaimPeriodPermanent && claim.Tier > 0 {
			out[claim.Tier] = true
		}
	}
	return out
}

func purchaseReceipt(scope appevents.MutationScope, fundID int64) string {
	return fmt.Sprintf("events:v2:%d:%d:fund-buy:%d:%s", scope.Occurrence.ID, int64(scope.Actor.PlayerID), fundID, scope.TimedOperation.Operation().ID.String())
}

func claimRuleError(err error) error {
	switch {
	case errors.Is(err, d.ErrRefused):
		return refused(err.Error())
	case errors.Is(err, d.ErrInvalid):
		return malformed(err.Error())
	default:
		return err
	}
}

func refused(reason string) error {
	return fmt.Errorf("%w: %s", appevents.ErrClaimRejected, reason)
}

func malformed(reason string) error {
	return fmt.Errorf("%w: %s", appevents.ErrClaimMalformed, reason)
}

var (
	_ appevents.ActivityDetailBuilder      = (*HotSpring)(nil)
	_ appevents.ExactActivityDetailBuilder = (*HotSpring)(nil)
	_ appevents.MinigameChild              = (*HotSpring)(nil)
	_ appevents.CatalogueReadiness         = (*HotSpring)(nil)
	_ appevents.ActivityDetailBuilder      = (*Fund)(nil)
	_ appevents.ExactActivityDetailBuilder = (*Fund)(nil)
	_ appevents.TransactionalClaims        = (*Fund)(nil)
	_ appevents.MinigameChild              = (*Fund)(nil)
	_ appevents.CatalogueReadiness         = (*Fund)(nil)
)
