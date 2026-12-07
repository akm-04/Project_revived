// Package growthfund applies event 1004 Growth Fund
// (I11A_EVENTS_WAVE_E1_V1 section 2.2): the MID 229 details, the MID 232
// crystal purchase and the MID 231 level-gated tier claims, all through the
// shared MutationRunner, Entitlements and ChoiceGrant seams.
package growthfund

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	appevents "gxb.local/backend/v2/internal/application/events"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/growthfund"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

const (
	buyAction = "buy"
	buySchema = "gxb.events.growthfund.buy.v1"
)

// Store is the event 1004 purchase-state port.
type Store interface {
	ReadGrowthFundStateTx(context.Context, tx.Queryer, int64, identity.PlayerID) (d.State, bool, error)
	LockGrowthFundStateTx(context.Context, tx.Tx, int64, identity.PlayerID, d.State, time.Time) (d.State, error)
	SaveGrowthFundStateTx(context.Context, tx.Tx, int64, identity.PlayerID, d.State, time.Time) error
	PurgeGrowthFundSettledTx(context.Context, tx.Tx, time.Time, int) (int64, error)
}

// Claims reads the claimed tiers of the shared ledger.
type Claims interface {
	ClaimsForPlayerTx(context.Context, tx.Queryer, int64, int64, int) ([]appevents.Claim, error)
}

// Privileges is the existing Commerce VIP reader.
type Privileges interface {
	SnapshotTx(context.Context, tx.Queryer, identity.PlayerID, time.Time) (appi5.PrivilegeSnapshot, error)
}

// Gifts expands a pinned content revision's gift row into reward lines.
type Gifts interface {
	GiftTxAtRevision(context.Context, tx.Queryer, string, int64) ([]events.RewardLine, bool, error)
}

// Debiter is the i5 debit-only composition seam.
type Debiter interface {
	DebitMaterialCostTx(context.Context, tx.Tx, identity.PlayerID, appi5.MaterialCost, operation.Context) (appi5.MaterialDebitResult, error)
}

// Child is event 1004's module: the exact MID 229 details, the MID 231 claim
// arm, the MID 232 purchase command and the settlement/purge arms. Mutations
// is a pointer so composition can attach the shared runner after the module
// list exists.
type Child struct {
	Store        Store
	Claims       Claims
	Levels       appevents.LevelReader
	Privileges   Privileges
	Gifts        Gifts
	Debiter      Debiter
	Entitlements appevents.Entitlements
	Mutations    *appevents.MutationRunner
}

func (c *Child) detailsReady() bool {
	return c != nil && c.Store != nil && c.Claims != nil
}

func (c *Child) claimReady() bool {
	return c.detailsReady() && c.Levels != nil && c.Gifts != nil &&
		c.Entitlements.Claims != nil && c.Entitlements.Grant.Grants != nil
}

func (c *Child) buyReady() bool {
	return c != nil && c.Store != nil && c.Levels != nil && c.Privileges != nil && c.Debiter != nil && c.Mutations != nil
}

// DetailsTx is never the served path: the directory selects ExactDetailsTx for
// a transactional module.
func (c *Child) DetailsTx(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, at time.Time) (map[string]any, error) {
	return c.ExactDetailsTx(ctx, q, playerID, occurrence, appevents.DefinitionRecord{}, at)
}

// ExactDetailsTx builds the MID 229 object from indexed reads only. It never
// inserts, advances or otherwise writes the purchase row.
func (c *Child) ExactDetailsTx(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, _ appevents.DefinitionRecord, at time.Time) (map[string]any, error) {
	if !c.detailsReady() || q == nil || !playerID.Valid() || occurrence.ID <= 0 || at.IsZero() || occurrence.ActivityID != d.ActivityID {
		return nil, d.ErrInvalid
	}
	state, found, err := c.Store.ReadGrowthFundStateTx(ctx, q, occurrence.ID, playerID)
	if err != nil {
		return nil, err
	}
	if !found {
		state = d.NewState()
	}
	claims, err := c.Claims.ClaimsForPlayerTx(ctx, q, int64(playerID), occurrence.ID, appevents.MaxClaimsLimit)
	if err != nil {
		return nil, err
	}
	return d.Details(state, claimedRows(claims))
}

// ClaimRewardTx serves the MID 231 tier claim. The shared runner has already
// replayed an exact operation, locked the occurrence and loaded the pinned
// definition revision.
func (c *Child) ClaimRewardTx(ctx context.Context, scope appevents.MutationScope, request appevents.RewardRequest) (appevents.ClaimResult, error) {
	if !c.claimReady() || scope.Tx == nil || request.ActivityID != d.ActivityID || !request.HasAward {
		return appevents.ClaimResult{}, appevents.ErrClaimMalformed
	}
	if request.Choice < 0 || request.Choice > 1 || len(request.ChoiceIDs) > 0 {
		return appevents.ClaimResult{}, appevents.ErrClaimMalformed
	}
	row, found := d.RowOf(request.AwardID)
	if !found {
		return appevents.ClaimResult{}, fmt.Errorf("%w: award %d", appevents.ErrClaimMalformed, request.AwardID)
	}
	at := scope.TimedOperation.DecisionAt()
	if scope.Occurrence.State(at) != events.PhaseRunning {
		return appevents.ClaimResult{}, refused("the activity is not open for claims")
	}
	state, err := c.Store.LockGrowthFundStateTx(ctx, scope.Tx, scope.Occurrence.ID, scope.Actor.PlayerID, d.NewState(), at)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	if !state.IsBuy {
		return appevents.ClaimResult{}, refused("the fund is not bought")
	}
	level, foundLevel, err := c.Levels.PlayerLevelTx(ctx, scope.Tx, scope.Actor.PlayerID)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	if !foundLevel || level < row.Level {
		return appevents.ClaimResult{}, refused("the player level requirement is not met")
	}
	result, err := c.Entitlements.ClaimTx(ctx, scope, appevents.Entitlement{RowID: row.ID, Period: appevents.PermanentPeriod(), Choice: 1},
		func(ctx context.Context, read appevents.RewardReadScope) ([]events.RewardLine, error) {
			lines, found, err := c.Gifts.GiftTxAtRevision(ctx, read.Query, read.ContentRevision, row.GiftID)
			if err != nil {
				return nil, err
			}
			if !found || len(lines) == 0 {
				return nil, refused("the gift row is unavailable")
			}
			return lines, nil
		})
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	return appevents.ClaimResult{Awards: result.Awards}, nil
}

// Buy serves MID 232 (BUY_FUND): one 800-crystal purchase gated by the
// occurrence level, the Commerce VIP 2 rule and the one-row purchase state.
func (c *Child) Buy(ctx context.Context, actor identity.ActorContext, op operation.Context) (map[string]any, error) {
	if !c.buyReady() || !actor.PlayerID.Valid() {
		return nil, appevents.ErrUnavailable
	}
	parameters, err := json.Marshal(map[string]any{})
	if err != nil {
		return nil, err
	}
	mutation := appevents.MutationRequest{ActivityID: d.ActivityID, Action: buyAction,
		Parameters: parameters, ResultSchema: buySchema, PolicyVersion: d.PolicyID}
	raw, err := c.Mutations.Run(ctx, actor, op, mutation, c.buy)
	if err != nil {
		return nil, err
	}
	var reply map[string]any
	if err := json.Unmarshal(raw, &reply); err != nil {
		return nil, err
	}
	return reply, nil
}

func (c *Child) buy(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
	at := scope.TimedOperation.DecisionAt()
	if scope.Occurrence.State(at) != events.PhaseRunning {
		return nil, refused("the activity is not open for purchases")
	}
	if scope.Definition.Body.Archetype != events.ArchetypeMinigame {
		return nil, refused("this event archetype has no purchase")
	}
	level, found, err := c.Levels.PlayerLevelTx(ctx, scope.Tx, scope.Actor.PlayerID)
	if err != nil {
		return nil, err
	}
	if !found || level < d.LevelRequirement {
		return nil, refused("the player level requirement is not met")
	}
	privileges, err := c.Privileges.SnapshotTx(ctx, scope.Tx, scope.Actor.PlayerID, at)
	if err != nil {
		return nil, err
	}
	if privileges.VIPLevel < d.VIPRequirement {
		return nil, refused("the VIP requirement is not met")
	}
	state, err := c.Store.LockGrowthFundStateTx(ctx, scope.Tx, scope.Occurrence.ID, scope.Actor.PlayerID, d.NewState(), at)
	if err != nil {
		return nil, err
	}
	if state.IsBuy {
		return nil, refused("the fund is already bought")
	}
	cost := appi5.MaterialCost{Scalars: []appi5.ScalarMaterialCost{{ResourceKey: d.CrystalResourceKey, Amount: d.FundPrice}}}
	if _, err := c.Debiter.DebitMaterialCostTx(ctx, scope.Tx, scope.Actor.PlayerID, cost, scope.GrantOperation); err != nil {
		return nil, err
	}
	state.IsBuy = true
	state.BoughtAt = &at
	if err := c.Store.SaveGrowthFundStateTx(ctx, scope.Tx, scope.Occurrence.ID, scope.Actor.PlayerID, state, at); err != nil {
		return nil, err
	}
	return json.Marshal(map[string]any{"is_buy": int64(1)})
}

// CheckCatalogueTx is the module's pinned-readiness gate: every compiled
// growth-fund row's gift_id must exist with non-empty lines in the pinned
// content revision so deploy/schedule refuses older revisions.
func (c *Child) CheckCatalogueTx(ctx context.Context, q tx.Queryer, activityID int64, revision string) error {
	if c == nil || c.Gifts == nil || q == nil || activityID != d.ActivityID || revision == "" {
		return appevents.ErrCatalogueMissing
	}
	for _, row := range d.Rows() {
		lines, found, err := c.Gifts.GiftTxAtRevision(ctx, q, revision, row.GiftID)
		if err != nil {
			return err
		}
		if !found || len(lines) == 0 {
			return appevents.ErrCatalogueMissing
		}
	}
	return nil
}

// SettleMinigameTx settles nothing: an unbought or unclaimed fund simply ends
// with the occurrence.
func (c *Child) SettleMinigameTx(ctx context.Context, t tx.Tx, occurrence events.Occurrence, at time.Time) error {
	if !c.detailsReady() || t == nil || occurrence.ID <= 0 || at.IsZero() || occurrence.ActivityID != d.ActivityID {
		return d.ErrInvalid
	}
	return nil
}

// PurgeMinigameTx deletes one bounded batch of purchase rows 15 days after
// their occurrence settled.
func (c *Child) PurgeMinigameTx(ctx context.Context, t tx.Tx, settledBefore time.Time, limit int) (int64, error) {
	if !c.detailsReady() || t == nil || settledBefore.IsZero() || limit <= 0 {
		return 0, d.ErrInvalid
	}
	return c.Store.PurgeGrowthFundSettledTx(ctx, t, settledBefore, limit)
}

func claimedRows(claims []appevents.Claim) []int64 {
	out := make([]int64, 0, len(claims))
	for _, claim := range claims {
		if claim.Period != appevents.ClaimPeriodPermanent || claim.Tier < 1 || claim.Tier > d.RowCount {
			continue
		}
		out = append(out, claim.Tier)
	}
	return out
}

func refused(reason string) error {
	return fmt.Errorf("%w: %s", appevents.ErrClaimRejected, reason)
}

var (
	_ appevents.ActivityDetailBuilder      = (*Child)(nil)
	_ appevents.ExactActivityDetailBuilder = (*Child)(nil)
	_ appevents.TransactionalClaims        = (*Child)(nil)
	_ appevents.MinigameChild              = (*Child)(nil)
	_ appevents.CatalogueReadiness         = (*Child)(nil)
)
