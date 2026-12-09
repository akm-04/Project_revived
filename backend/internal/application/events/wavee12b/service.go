// Package wavee12b applies Wave E12B event 1225, Happy Balloon Game, on the
// shared event foundation. The five dedicated MIDs run through the shared
// MutationRunner, and the whole mutable board is one row of the shared claim
// ledger, so the wave adds no migration and no state table.
package wavee12b

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	appevents "gxb.local/backend/v2/internal/application/events"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/wavee12b"
	"gxb.local/backend/v2/internal/domain/grant"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/domain/modes"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

const (
	drawAction     = "balloon-draw"
	drawSchema     = "gxb.events.wavee12b.balloon_draw.v1"
	nextAction     = "balloon-next"
	nextSchema     = "gxb.events.wavee12b.balloon_next.v1"
	refreshAction  = "balloon-refresh"
	refreshSchema  = "gxb.events.wavee12b.balloon_refresh.v1"
	missionAction  = "balloon-mission"
	missionSchema  = "gxb.events.wavee12b.balloon_mission.v1"
	buyAction      = "balloon-buy"
	buySchema      = "gxb.events.wavee12b.balloon_buy.v1"
	drawEntropy    = "events.wavee12b.draw/v1"
	nextEntropy    = "events.wavee12b.next_pool/v1"
	refreshEntropy = "events.wavee12b.refresh_pool/v1"
)

// Claims is the shared claim-ledger surface the per-player state row uses.
type Claims interface {
	RecentClaimsTx(context.Context, tx.Queryer, int64, int64, string, int) ([]appevents.Claim, error)
	InsertClaimTx(context.Context, tx.Tx, appevents.Claim) (appevents.Claim, bool, error)
	UpdateClaimReplyTx(context.Context, tx.Tx, appevents.Claim, json.RawMessage) error
}

// Child is event 1225. Mutations is a pointer so composition can attach the
// shared runner after the module list exists.
type Child struct {
	ActivityID   int64
	Claims       Claims
	Costs        appi5.TxMaterialCostDebiter
	Entitlements appevents.Entitlements
	Mutations    *appevents.MutationRunner
}

func (c *Child) detailsReady() bool {
	return c != nil && c.Claims != nil
}

func (c *Child) ready() bool {
	return c != nil && c.detailsReady() && c.Costs != nil && c.Entitlements.Claims != nil &&
		c.Entitlements.Grant.Grants != nil && c.Mutations != nil
}

// DetailsTx builds the MID 229/234 object from indexed reads only.
func (c *Child) DetailsTx(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, at time.Time) (map[string]any, error) {
	if !c.detailsReady() || q == nil || !playerID.Valid() || occurrence.ID <= 0 || at.IsZero() ||
		occurrence.ActivityID != c.ActivityID {
		return nil, appevents.ErrUnavailable
	}
	state, _, found, err := c.loadState(ctx, q, playerID, occurrence.ID)
	if err != nil {
		return nil, err
	}
	day := modes.Day(at)
	if !found {
		state = d.NewState(stateSeed(occurrence.ID, playerID), day)
	}
	return d.Details(state.Normalize(day)), nil
}

// ExactDetailsTx pins the details projection to the occurrence's exact
// definition revision and content.
func (c *Child) ExactDetailsTx(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, definition appevents.DefinitionRecord, at time.Time) (map[string]any, error) {
	if definition.ContentRevision == "" {
		return nil, appevents.ErrCatalogueMissing
	}
	if err := c.CheckCatalogueTx(ctx, q, occurrence.ActivityID, definition.ContentRevision); err != nil {
		return nil, err
	}
	return c.DetailsTx(ctx, q, playerID, occurrence, at)
}

// CheckCatalogueTx is the pinned-catalogue gate. The balloon collections are
// compiled tables rather than stored catalogue rows, so a non-empty revision
// the deploy pinned and the compiled table are the whole requirement.
func (c *Child) CheckCatalogueTx(_ context.Context, q tx.Queryer, activityID int64, revision string) error {
	if c == nil || q == nil || activityID != d.ActivityID || revision == "" {
		return appevents.ErrCatalogueMissing
	}
	if err := d.ValidateTables(); err != nil {
		return appevents.ErrUnavailable
	}
	return nil
}

// Draw serves MID 3024 BALLOON_DRAW_POOL.
func (c *Child) Draw(ctx context.Context, actor identity.ActorContext, pos int64, op operation.Context) (map[string]any, error) {
	if c == nil || !c.ready() || pos < 1 || pos > d.BalloonCells {
		return nil, appevents.ErrClaimMalformed
	}
	parameters, err := json.Marshal(map[string]int64{"pos": pos})
	if err != nil {
		return nil, err
	}
	return c.run(ctx, actor, op, appevents.MutationRequest{
		ActivityID: c.ActivityID, Action: drawAction, Parameters: parameters,
		ResultSchema: drawSchema, PolicyVersion: d.PolicyID,
	}, func(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
		return c.drawBody(ctx, scope, pos)
	})
}

func (c *Child) drawBody(ctx context.Context, scope appevents.MutationScope, pos int64) (json.RawMessage, error) {
	at := scope.TimedOperation.DecisionAt()
	if at.IsZero() || !scope.Occurrence.Active(at) {
		return nil, refused("the activity is not running")
	}
	state, stored, found, err := c.stateTx(ctx, scope, at)
	if err != nil {
		return nil, err
	}
	next, drop, err := d.Draw(state, pos, drawValue(scope.GrantOperation, drawEntropy, uint64(state.DrawnCount())))
	if err != nil {
		return nil, ruleError(err)
	}
	cost := appi5.MaterialCost{Stacks: []appi5.StackMaterialCost{{ItemID: d.DartItemID, Amount: d.DrawCost}}}
	awards, err := c.settle(ctx, scope, []events.RewardLine{drop.Line()}, cost, drawAction, pos)
	if err != nil {
		return nil, err
	}
	if err := c.saveState(ctx, scope, next, stored, found); err != nil {
		return nil, err
	}
	reply := d.Details(next)
	if awards == nil {
		awards = []map[string]any{}
	}
	reply["awards"] = awards
	return json.Marshal(reply)
}

// NextPool serves MID 3025 BALLOON_NEXT_POOL.
func (c *Child) NextPool(ctx context.Context, actor identity.ActorContext, op operation.Context) (map[string]any, error) {
	if c == nil || !c.ready() {
		return nil, appevents.ErrUnavailable
	}
	return c.run(ctx, actor, op, appevents.MutationRequest{
		ActivityID: c.ActivityID, Action: nextAction, Parameters: json.RawMessage(`{}`),
		ResultSchema: nextSchema, PolicyVersion: d.PolicyID,
	}, c.nextBody)
}

func (c *Child) nextBody(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
	at := scope.TimedOperation.DecisionAt()
	if at.IsZero() || !scope.Occurrence.Active(at) {
		return nil, refused("the activity is not running")
	}
	state, stored, found, err := c.stateTx(ctx, scope, at)
	if err != nil {
		return nil, err
	}
	next, err := d.Next(state,
		drawValue(scope.GrantOperation, nextEntropy, 0),
		drawValue(scope.GrantOperation, nextEntropy, 1))
	if err != nil {
		return nil, ruleError(err)
	}
	if err := c.saveState(ctx, scope, next, stored, found); err != nil {
		return nil, err
	}
	return json.Marshal(d.Details(next))
}

// RefreshPool serves MID 3026 BALLOON_REFRESH_POOL.
func (c *Child) RefreshPool(ctx context.Context, actor identity.ActorContext, op operation.Context) (map[string]any, error) {
	if c == nil || !c.ready() {
		return nil, appevents.ErrUnavailable
	}
	return c.run(ctx, actor, op, appevents.MutationRequest{
		ActivityID: c.ActivityID, Action: refreshAction, Parameters: json.RawMessage(`{}`),
		ResultSchema: refreshSchema, PolicyVersion: d.PolicyID,
	}, c.refreshBody)
}

func (c *Child) refreshBody(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
	at := scope.TimedOperation.DecisionAt()
	if at.IsZero() || !scope.Occurrence.Active(at) {
		return nil, refused("the activity is not running")
	}
	state, stored, found, err := c.stateTx(ctx, scope, at)
	if err != nil {
		return nil, err
	}
	next, price, err := d.Refresh(state,
		drawValue(scope.GrantOperation, refreshEntropy, 0),
		drawValue(scope.GrantOperation, refreshEntropy, 1))
	if err != nil {
		return nil, ruleError(err)
	}
	if price > 0 {
		cost := appi5.MaterialCost{Scalars: []appi5.ScalarMaterialCost{{ResourceKey: "crystal", Amount: price}}}
		if _, err := c.Costs.DebitMaterialCostTx(ctx, scope.Tx, scope.Actor.PlayerID, cost, scope.GrantOperation); err != nil {
			return nil, err
		}
	}
	if err := c.saveState(ctx, scope, next, stored, found); err != nil {
		return nil, err
	}
	return json.Marshal(d.Details(next))
}

// MissionAward serves MID 3027 BALLOON_MISSION_AWARD.
func (c *Child) MissionAward(ctx context.Context, actor identity.ActorContext, op operation.Context) (map[string]any, error) {
	if c == nil || !c.ready() {
		return nil, appevents.ErrUnavailable
	}
	return c.run(ctx, actor, op, appevents.MutationRequest{
		ActivityID: c.ActivityID, Action: missionAction, Parameters: json.RawMessage(`{}`),
		ResultSchema: missionSchema, PolicyVersion: d.PolicyID,
	}, c.missionBody)
}

func (c *Child) missionBody(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
	at := scope.TimedOperation.DecisionAt()
	if at.IsZero() || !scope.Occurrence.Active(at) {
		return nil, refused("the activity is not running")
	}
	state, stored, found, err := c.stateTx(ctx, scope, at)
	if err != nil {
		return nil, err
	}
	next, mission, err := d.ClaimMission(state)
	if err != nil {
		return nil, ruleError(err)
	}
	lines := []events.RewardLine{{Kind: events.RewardKindItem, ItemID: mission.ItemID, Amount: mission.ItemNum}}
	awards, err := c.Entitlements.Grant.GrantLines(ctx, scope.Tx, scope.Actor, scope.GrantOperation, &scope.Occurrence,
		lines, scope.ContentRevision, businessKey(scope, missionAction, mission.ID))
	if err != nil {
		return nil, err
	}
	if err := c.saveState(ctx, scope, next, stored, found); err != nil {
		return nil, err
	}
	if awards == nil {
		awards = []map[string]any{}
	}
	return json.Marshal(map[string]any{"awards": awards, "mission_info": d.MissionInfo(next)})
}

// Buy serves MID 3028 BALLOON_BUY.
func (c *Child) Buy(ctx context.Context, actor identity.ActorContext, num int64, op operation.Context) (map[string]any, error) {
	if c == nil || !c.ready() || num < 1 || num > (1<<62)/d.BuyPrice {
		return nil, appevents.ErrClaimMalformed
	}
	parameters, err := json.Marshal(map[string]int64{"num": num})
	if err != nil {
		return nil, err
	}
	return c.run(ctx, actor, op, appevents.MutationRequest{
		ActivityID: c.ActivityID, Action: buyAction, Parameters: parameters,
		ResultSchema: buySchema, PolicyVersion: d.PolicyID,
	}, func(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
		return c.buyBody(ctx, scope, num)
	})
}

func (c *Child) buyBody(ctx context.Context, scope appevents.MutationScope, num int64) (json.RawMessage, error) {
	at := scope.TimedOperation.DecisionAt()
	if at.IsZero() || !scope.Occurrence.Active(at) {
		return nil, refused("the activity is not running")
	}
	cost := appi5.MaterialCost{Scalars: []appi5.ScalarMaterialCost{{ResourceKey: "crystal", Amount: d.BuyPrice * num}}}
	lines := []events.RewardLine{{Kind: events.RewardKindItem, ItemID: d.DartItemID, Amount: num}}
	if _, err := c.settle(ctx, scope, lines, cost, buyAction, num); err != nil {
		return nil, err
	}
	return json.Marshal(map[string]any{})
}

// settle resolves the reward lines and closes the debit and grant locks in one
// i5 union, so a cost never precedes a lower-ranked grant lock.
func (c *Child) settle(ctx context.Context, scope appevents.MutationScope, lines []events.RewardLine, cost appi5.MaterialCost, label string, key int64) ([]map[string]any, error) {
	awards, fungible, err := c.Entitlements.Grant.ResolveLinesTx(ctx, scope.Tx, scope.Actor, scope.GrantOperation, lines, scope.ContentRevision)
	if err != nil {
		return nil, err
	}
	if len(fungible) == 0 {
		if _, err := c.Costs.DebitMaterialCostTx(ctx, scope.Tx, scope.Actor.PlayerID, cost, scope.GrantOperation); err != nil {
			return nil, err
		}
		return awards, nil
	}
	exchange := c.Entitlements.Grant.Exchange
	if exchange == nil {
		return nil, appevents.ErrUnavailable
	}
	prepared, err := exchange.PrepareMaterialExchangeGrantTx(ctx, scope.Tx, scope.Actor, appi5.MaterialExchangeRequest{
		Cost: cost,
		Restoration: grant.Plan{
			PlayerID: scope.Actor.PlayerID,
			Source: grant.SourceIdentity{
				Domain: "events", Operation: label, BusinessKey: businessKey(scope, label, key),
				Occurrence: fmt.Sprintf("%d", scope.Occurrence.ID), PolicyVersion: d.PolicyID,
			},
			Lines: fungible,
		},
	}, scope.GrantOperation)
	if err != nil {
		return nil, err
	}
	if _, err := exchange.ApplyMaterialExchangeTx(ctx, scope.Tx, prepared); err != nil {
		return nil, err
	}
	return awards, nil
}

// stateTx loads and normalizes the board, creating the untouched one when the
// player has never acted.
func (c *Child) stateTx(ctx context.Context, scope appevents.MutationScope, at time.Time) (d.State, appevents.Claim, bool, error) {
	state, stored, found, err := c.loadState(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence.ID)
	if err != nil {
		return d.State{}, appevents.Claim{}, false, err
	}
	day := modes.Day(at)
	if !found {
		return d.NewState(stateSeed(scope.Occurrence.ID, scope.Actor.PlayerID), day), stored, false, nil
	}
	return state.Normalize(day), stored, true, nil
}

func (c *Child) loadState(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrenceID int64) (d.State, appevents.Claim, bool, error) {
	rows, err := c.Claims.RecentClaimsTx(ctx, q, int64(playerID), occurrenceID, d.StatePeriod, 1)
	if err != nil {
		return d.State{}, appevents.Claim{}, false, err
	}
	if len(rows) == 0 || len(rows[0].AwardBody) == 0 {
		return d.State{}, appevents.Claim{}, false, nil
	}
	var state d.State
	if err := json.Unmarshal(rows[0].AwardBody, &state); err != nil {
		return d.State{}, appevents.Claim{}, false, err
	}
	return state, rows[0], true, nil
}

// saveState stores the whole mutable board in one claim row. The MutationRunner
// holds the player root lock, so the read-update pair cannot interleave.
func (c *Child) saveState(ctx context.Context, scope appevents.MutationScope, state d.State, stored appevents.Claim, found bool) error {
	body, err := json.Marshal(state)
	if err != nil {
		return err
	}
	if !found {
		claim := appevents.Claim{
			PlayerID: int64(scope.Actor.PlayerID), OccurrenceID: scope.Occurrence.ID, Tier: 1,
			Period: d.StatePeriod, Choice: 1, ClaimedAt: scope.TimedOperation.DecisionAt().UTC(),
			GrantReceipt: fmt.Sprintf("event:%d:%d:state", scope.Occurrence.ID, int64(scope.Actor.PlayerID)),
			AwardBody:    body, PayloadVersion: 1,
		}
		inserted, won, err := c.Claims.InsertClaimTx(ctx, scope.Tx, claim)
		if err != nil {
			return err
		}
		if won {
			return nil
		}
		stored = inserted
	}
	stored.PayloadVersion = 1
	return c.Claims.UpdateClaimReplyTx(ctx, scope.Tx, stored, body)
}

func (c *Child) run(ctx context.Context, actor identity.ActorContext, op operation.Context, request appevents.MutationRequest, body appevents.MutationBody) (map[string]any, error) {
	raw, err := c.Mutations.Run(ctx, actor, op, request, body)
	if err != nil {
		return nil, err
	}
	var reply map[string]any
	if err := json.Unmarshal(raw, &reply); err != nil {
		return nil, err
	}
	return reply, nil
}

// SettleMinigameTx settles nothing: every reward grants in its own mutation.
func (c *Child) SettleMinigameTx(ctx context.Context, t tx.Tx, occurrence events.Occurrence, at time.Time) error {
	if c == nil || !c.detailsReady() || t == nil || occurrence.ID <= 0 || at.IsZero() || occurrence.ActivityID != c.ActivityID {
		return appevents.ErrUnavailable
	}
	return nil
}

// PurgeMinigameTx deletes nothing: the state row follows the claim ledger and
// is kept with it.
func (c *Child) PurgeMinigameTx(context.Context, tx.Tx, time.Time, int) (int64, error) {
	return 0, nil
}

// Module is the activity's EA-17 registration.
func Module(child *Child) appevents.Module {
	return appevents.Module{
		ActivityID: child.ActivityID,
		Archetype:  events.ArchetypeMinigame,
		Details:    child,
		Minigame:   child,
		Catalogue:  child,
	}
}

func stateSeed(occurrenceID int64, playerID identity.PlayerID) uint64 {
	sum := sha256.Sum256([]byte(fmt.Sprintf("%d:%d", occurrenceID, int64(playerID))))
	return binary.BigEndian.Uint64(sum[:8])
}

func drawValue(operationContext operation.Context, label string, ordinal uint64) uint64 {
	derived := operationContext.Derive(label, ordinal)
	return binary.BigEndian.Uint64(derived[:8])
}

func businessKey(scope appevents.MutationScope, label string, key int64) string {
	return fmt.Sprintf("event:%d:%d:%s:%d:%s", scope.Occurrence.ID, int64(scope.Actor.PlayerID), label, key,
		scope.TimedOperation.Operation().ID.String())
}

func ruleError(err error) error {
	switch {
	case errors.Is(err, d.ErrInvalid):
		return appevents.ErrClaimMalformed
	case errors.Is(err, d.ErrRefused):
		return fmt.Errorf("%w: %v", appevents.ErrClaimRejected, err)
	default:
		return err
	}
}

func refused(reason string) error {
	return fmt.Errorf("%w: %s", appevents.ErrClaimRejected, reason)
}

var (
	_ appevents.ActivityDetailBuilder      = (*Child)(nil)
	_ appevents.ExactActivityDetailBuilder = (*Child)(nil)
	_ appevents.MinigameChild              = (*Child)(nil)
	_ appevents.CatalogueReadiness         = (*Child)(nil)
)
