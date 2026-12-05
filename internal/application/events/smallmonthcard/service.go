// Package smallmonthcard applies event 1097's Growing Mushroom rules
// (I11A_EVENTS_WAVE_E4_V1 section 1.1): the MID 229 details, the MID 1888
// one-water-per-day command and the no-award MID 231 sixty-crystal daily claim,
// all persisted in the shared claim ledger. It keeps no state table, so it adds
// no migration.
package smallmonthcard

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"time"

	appevents "gxb.local/backend/v2/internal/application/events"
	"gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/smallmonthcard"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

const (
	waterAction = "water"
	waterSchema = "gxb.events.smallmonthcard.water.v1"
	claimSchema = "gxb.events.smallmonthcard.claim.v1"
)

// Claims reads and reserves the shared claim ledger rows of one occurrence.
type Claims interface {
	ClaimsForPlayerTx(context.Context, tx.Queryer, int64, int64, int) ([]appevents.Claim, error)
	InsertClaimTx(context.Context, tx.Tx, appevents.Claim) (appevents.Claim, bool, error)
}

// Child is event 1097's module: the details projection, the MID 1888 watering
// command and the MID 231 daily claim. Mutations is a pointer so composition
// can attach the shared runner after the module list exists.
type Child struct {
	Claims       Claims
	Entitlements appevents.Entitlements
	Mutations    *appevents.MutationRunner
}

func (c *Child) detailsReady() bool {
	return c != nil && c.Claims != nil
}

func (c *Child) claimReady() bool {
	return c.detailsReady() && c.Entitlements.Claims != nil && c.Entitlements.Grant.Grants != nil
}

// DetailsTx builds the MID 229 object from indexed reads only. It never inserts
// a claim or writes inventory.
func (c *Child) DetailsTx(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, at time.Time) (map[string]any, error) {
	if !c.detailsReady() || q == nil || !playerID.Valid() || occurrence.ID <= 0 || at.IsZero() || occurrence.ActivityID != d.ActivityID {
		return nil, d.ErrInvalid
	}
	return c.details(ctx, q, playerID, occurrence, at)
}

func (c *Child) details(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, at time.Time) (map[string]any, error) {
	claims, err := c.Claims.ClaimsForPlayerTx(ctx, q, int64(playerID), occurrence.ID, appevents.MaxClaimsLimit)
	if err != nil {
		return nil, err
	}
	return d.Details(d.StateOf(records(claims), at)), nil
}

// Water serves MID 1888 WATER_MUSHROOM. The stock client sends an empty request
// and assigns the reply itself to its details object (Activity1097.lua:51-69),
// so the reply is the refreshed details, not a wrapper.
func (c *Child) Water(ctx context.Context, actor identity.ActorContext, op operation.Context) (map[string]any, error) {
	if !c.detailsReady() || c.Mutations == nil || !actor.PlayerID.Valid() {
		return nil, appevents.ErrUnavailable
	}
	parameters, err := json.Marshal(map[string]any{})
	if err != nil {
		return nil, err
	}
	mutation := appevents.MutationRequest{ActivityID: d.ActivityID, Action: waterAction,
		Parameters: parameters, ResultSchema: waterSchema, PolicyVersion: d.PolicyID}
	raw, err := c.Mutations.Run(ctx, actor, op, mutation, c.water)
	if err != nil {
		return nil, err
	}
	var reply map[string]any
	if err := json.Unmarshal(raw, &reply); err != nil {
		return nil, err
	}
	return reply, nil
}

func (c *Child) water(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
	at := scope.TimedOperation.DecisionAt()
	if at.IsZero() || scope.Occurrence.ID <= 0 || scope.Occurrence.ActivityID != d.ActivityID ||
		scope.Occurrence.State(at) != events.PhaseRunning || scope.Definition.Body.Archetype != events.ArchetypeMinigame {
		return nil, refused("the activity is not running")
	}
	claims, err := c.Claims.ClaimsForPlayerTx(ctx, scope.Tx, int64(scope.Actor.PlayerID), scope.Occurrence.ID, appevents.MaxClaimsLimit)
	if err != nil {
		return nil, err
	}
	state := d.StateOf(records(claims), at)
	if err := d.CheckWater(state); err != nil {
		return nil, refused(err.Error())
	}
	period := d.DayPeriod(at)
	_, inserted, err := c.Claims.InsertClaimTx(ctx, scope.Tx, appevents.Claim{
		PlayerID: int64(scope.Actor.PlayerID), OccurrenceID: scope.Occurrence.ID, Tier: d.WaterTier, Period: period,
		Choice: 1, ClaimedAt: at.UTC(), GrantReceipt: waterReceipt(scope.Occurrence.ID, int64(scope.Actor.PlayerID), period),
	})
	if err != nil {
		return nil, err
	}
	if !inserted {
		return nil, refused("the mushroom was already watered today")
	}
	claims, err = c.Claims.ClaimsForPlayerTx(ctx, scope.Tx, int64(scope.Actor.PlayerID), scope.Occurrence.ID, appevents.MaxClaimsLimit)
	if err != nil {
		return nil, err
	}
	return json.Marshal(d.Details(d.StateOf(records(claims), at)))
}

// ClaimRewardTx answers the no-award MID 231 daily claim: while the mushroom is
// ripe and under thirty paid days, one claim per GMT+8 day grants sixty crystal
// and answers the refreshed details as base_info (Activity1097.lua:40-47).
func (c *Child) ClaimRewardTx(ctx context.Context, scope appevents.MutationScope, request appevents.RewardRequest) (appevents.ClaimResult, error) {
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
	claims, err := c.Claims.ClaimsForPlayerTx(ctx, scope.Tx, int64(scope.Actor.PlayerID), scope.Occurrence.ID, appevents.MaxClaimsLimit)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	if err := d.CheckClaim(d.StateOf(records(claims), at)); err != nil {
		return appevents.ClaimResult{}, refused(err.Error())
	}
	result, err := c.Entitlements.ClaimTx(ctx, scope,
		appevents.Entitlement{RowID: d.ClaimTier, Period: d.DayPeriod(at), Choice: 1},
		func(context.Context, appevents.RewardReadScope) ([]events.RewardLine, error) {
			return []events.RewardLine{{Kind: events.RewardKindCurrency, ResourceKey: d.CrystalKey, Amount: d.DailyCrystal}}, nil
		})
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	baseInfo, err := c.details(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence, at)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	return appevents.ClaimResult{Awards: result.Awards, BaseInfo: baseInfo}, nil
}

// CheckCatalogueTx is the pinned-catalogue gate. This activity grants crystal
// only, so a valid revision with no gift row to expand passes.
func (c *Child) CheckCatalogueTx(ctx context.Context, q tx.Queryer, activityID int64, revision string) error {
	if !c.detailsReady() || q == nil || activityID != d.ActivityID || revision == "" {
		return appevents.ErrCatalogueMissing
	}
	return nil
}

// AllowsNoAwardClaim keeps the stock MID 231 request shape: Activity1097.lua:38
// sends no award_id.
func (c *Child) AllowsNoAwardClaim() bool { return true }

// SettleMinigameTx settles nothing: the claim ledger keeps every day row.
func (c *Child) SettleMinigameTx(ctx context.Context, t tx.Tx, occurrence events.Occurrence, at time.Time) error {
	if !c.detailsReady() || t == nil || occurrence.ID <= 0 || at.IsZero() || occurrence.ActivityID != d.ActivityID {
		return d.ErrInvalid
	}
	return nil
}

// PurgeMinigameTx deletes nothing: the activity owns no state table to purge.
func (c *Child) PurgeMinigameTx(ctx context.Context, t tx.Tx, settledBefore time.Time, limit int) (int64, error) {
	if !c.detailsReady() || t == nil || settledBefore.IsZero() || limit <= 0 {
		return 0, d.ErrInvalid
	}
	return 0, nil
}

func records(claims []appevents.Claim) []d.Record {
	out := make([]d.Record, 0, len(claims))
	for _, claim := range claims {
		out = append(out, d.Record{Tier: claim.Tier, Period: claim.Period})
	}
	return out
}

func waterReceipt(occurrenceID, playerID int64, period string) string {
	return "events:smallmonthcard:water:" + strconv.FormatInt(occurrenceID, 10) + ":" + strconv.FormatInt(playerID, 10) + ":" + period
}

func refused(reason string) error {
	return fmt.Errorf("%w: %s", appevents.ErrClaimRejected, reason)
}

var (
	_ appevents.ActivityDetailBuilder    = (*Child)(nil)
	_ appevents.TransactionalDailyClaims = (*Child)(nil)
	_ appevents.MinigameChild            = (*Child)(nil)
	_ appevents.CatalogueReadiness       = (*Child)(nil)
)
