// Package wavee14b applies event 1132, Snow Brawl, on the shared event
// foundation. The player state, the arena point board, the fight records and
// the replayable battle reports are rows of the shared claim ledger, so the
// wave adds no migration and no occurrence-level table.
package wavee14b

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"time"

	appevents "gxb.local/backend/v2/internal/application/events"
	gen "gxb.local/backend/v2/internal/application/generation"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/application/playerdirectory"
	cd "gxb.local/backend/v2/internal/domain/combat"
	"gxb.local/backend/v2/internal/domain/economy"
	"gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/wavee14b"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

const (
	gachaAction   = "snow-gacha"
	gachaSchema   = "gxb.events.wavee14b.gacha.v1"
	addExpAction  = "snow-add-exp"
	addExpSchema  = "gxb.events.wavee14b.add_exp.v1"
	addAttrAction = "snow-add-attr"
	addAttrSchema = "gxb.events.wavee14b.add_attr.v1"
	recycleAction = "snow-recycle"
	recycleSchema = "gxb.events.wavee14b.recycle.v1"
	defenseAction = "snow-defense"
	defenseSchema = "gxb.events.wavee14b.defense.v1"
	matchAction   = "snow-match"
	matchSchema   = "gxb.events.wavee14b.match.v1"
	fightAction   = "snow-fight"
	fightSchema   = "gxb.events.wavee14b.fight.v1"
	effectAction  = "snow-effect"
	effectSchema  = "gxb.events.wavee14b.effect.v1"
	buyAction     = "snow-buy"
	buySchema     = "gxb.events.wavee14b.buy.v1"
)

// Claims is the shared claim-ledger surface the child needs.
type Claims interface {
	ClaimTx(context.Context, tx.Queryer, int64, int64, int64, string) (*appevents.Claim, error)
	InsertClaimTx(context.Context, tx.Tx, appevents.Claim) (appevents.Claim, bool, error)
	UpdateClaimReplyTx(context.Context, tx.Tx, appevents.Claim, json.RawMessage) error
	RecentClaimsTx(context.Context, tx.Queryer, int64, int64, string, int) ([]appevents.Claim, error)
}

// Board reads the occurrence-level point ranking.
type Board interface {
	WaveE14BPointRankTx(context.Context, tx.Queryer, int64, string, int) ([]appevents.RankEntry, error)
	WaveE14BPlayerPointRankTx(context.Context, tx.Queryer, int64, string, identity.PlayerID) (int64, error)
}

// Occurrences reads the running occurrence of one compiled activity.
type Occurrences interface {
	ActiveOccurrenceTx(context.Context, tx.Queryer, int64, int64, time.Time) (*events.Occurrence, error)
}

// Profiles reads the canonical player directory cards of the rank and match
// rows.
type Profiles interface {
	ProfilesTx(context.Context, tx.Queryer, []identity.PlayerID) (map[identity.PlayerID]playerdirectory.Profile, error)
}

// Costs debits the level, attribute, challenge item and diamond costs.
type Costs interface {
	DebitMaterialCostTx(context.Context, tx.Tx, identity.PlayerID, appi5.MaterialCost, operation.Context) (appi5.MaterialDebitResult, error)
}

// Clock reads PostgreSQL authoritative time for the read-only routes.
type Clock interface {
	Now(context.Context) (time.Time, error)
}

// Child is event 1132's application surface. Mutations is a pointer so the
// composition root attaches the shared runner after the module list exists.
type Child struct {
	Claims       Claims
	Board        Board
	Occurrences  Occurrences
	Profiles     Profiles
	Costs        Costs
	Entitlements appevents.Entitlements
	Clock        Clock
	Reads        tx.Runner
	Fresh        tx.Queryer
	Mutations    *appevents.MutationRunner
	// Fight composition. Timed and Content pin the frozen battle; Fence and
	// Players guard the settlement; Combat is the shared battle engine.
	Timed   gen.TimedRunner
	Content Content
	Fence   Fence
	Players Players
	Combat  Combat
}

// Request shapes of the stock MIDs.

type AddExpRequest struct {
	ActivityID int64
	TableID    int64
	ItemNum    int64
}

type AddAttrRequest struct {
	ActivityID int64
	TableID    int64
	Indexes    []int64
	Nums       []int64
}

type DefenseRequest struct {
	ActivityID int64
	Formation  []int64
}

type EnemyRequest struct {
	ActivityID int64
	EnemyID    int64
}

type FightRequest struct {
	ActivityID int64
	Formation  []int64
	EnemyID    int64
}

type EffectRequest struct {
	ActivityID int64
	EffectID   int64
}

type BuyRequest struct {
	GearID int64
}

// Response is one MID reply plus the duplicate flag of a replayed fight.
type Response struct {
	Body      map[string]any
	Duplicate bool
}

func (c *Child) ready() bool {
	return c != nil && c.Claims != nil && c.Board != nil && c.Occurrences != nil && c.Profiles != nil &&
		c.Costs != nil && c.Entitlements.Claims != nil && c.Entitlements.Grant.Grants != nil &&
		c.Mutations != nil && c.Reads.DB != nil
}

func (c *Child) readReady() bool {
	return c != nil && c.Claims != nil && c.Board != nil && c.Occurrences != nil && c.Profiles != nil &&
		c.Clock != nil && c.Reads.DB != nil
}

// Module registers event 1132 as a MINIGAME child of the shared runtime.
func Module(child *Child) appevents.Module {
	if child == nil {
		child = &Child{}
	}
	return appevents.Module{
		ActivityID: d.ActivityID, Archetype: events.ArchetypeMinigame, Details: child, Minigame: child, Catalogue: child,
		BattleModes: []cd.ModeRegistration{SnowBrawlModeRegistration()},
	}
}

// DetailsTx builds the MID 229/234 object SnowActivity.lua reads.
func (c *Child) DetailsTx(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, at time.Time) (map[string]any, error) {
	if c == nil || c.Claims == nil || q == nil || !playerID.Valid() || occurrence.ID <= 0 || at.IsZero() || occurrence.ActivityID != d.ActivityID {
		return nil, appevents.ErrUnavailable
	}
	state, _, err := c.loadState(ctx, q, playerID, occurrence.ID)
	if err != nil {
		return nil, err
	}
	return Details(state, playerID), nil
}

// CheckCatalogueTx is the pinned-catalogue gate: the items the event grants are
// compiled rows of the deploy's content revision, so a non-empty revision is
// the whole requirement.
func (c *Child) CheckCatalogueTx(_ context.Context, q tx.Queryer, activityID int64, revision string) error {
	if c == nil || q == nil || activityID != d.ActivityID || revision == "" {
		return appevents.ErrCatalogueMissing
	}
	return nil
}

// SettleMinigameTx settles nothing: every reward grants in its own mutation.
func (c *Child) SettleMinigameTx(ctx context.Context, t tx.Tx, occurrence events.Occurrence, at time.Time) error {
	if c == nil || t == nil || occurrence.ID <= 0 || at.IsZero() || occurrence.ActivityID != d.ActivityID {
		return appevents.ErrUnavailable
	}
	return nil
}

// PurgeMinigameTx deletes nothing: the state follows the kept claim ledger.
func (c *Child) PurgeMinigameTx(context.Context, tx.Tx, time.Time, int) (int64, error) {
	return 0, nil
}

// Details is the MID 229/234 object; it is pure so it can be tested without a
// transaction.
func Details(state d.State, playerID identity.PlayerID) map[string]any {
	state = state.Normalize()
	skillIDs := make([]any, 6)
	attrs := make([]any, d.AttrSlots)
	for index := range attrs {
		attrs[index] = state.PromoteAttrs[index]
	}
	unlocked := make([]any, 0, 6)
	for _, effectID := range d.UnlockedEffects(state.Level) {
		unlocked = append(unlocked, effectID)
	}
	return map[string]any{
		"base_info": map[string]any{
			"coin":        state.Coin,
			"gacha_count": state.GachaCount,
			"effect_id":   state.EffectID,
		},
		"snowman_info": map[string]any{
			"player_id": int64(playerID), "partner_id": d.PartnerID, "table_id": d.PartnerID,
			"star": int64(5), "lev": state.Level, "exp": state.Exp, "color": state.Color,
			"skill_ids": skillIDs, "promote_attrs": attrs,
		},
		"arena_info": map[string]any{
			"point": state.Point, "rank": state.Rank, "defense": intList(state.Defense),
		},
		"unlock_effects": unlocked,
	}
}

// Gacha serves MID 2529 SNOW_GACHA: one token per weighted pull.
func (c *Child) Gacha(ctx context.Context, actor identity.ActorContext, op operation.Context) (map[string]any, error) {
	if !c.ready() || !actor.PlayerID.Valid() || !actor.LogicalServerID.Valid() {
		return nil, appevents.ErrUnavailable
	}
	activity, err := c.activityNow(ctx, actor.LogicalServerID, op)
	if err != nil {
		return nil, err
	}
	return c.run(ctx, actor, op, activity, gachaAction, gachaSchema, json.RawMessage(`{}`), c.gachaBody)
}

func (c *Child) gachaBody(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
	if err := c.requireRunning(scope); err != nil {
		return nil, err
	}
	state, stored, err := c.stateTx(ctx, scope)
	if err != nil {
		return nil, err
	}
	next, row, err := d.DrawGacha(state, drawValue(scope, gachaAction, 0))
	if err != nil {
		return nil, ruleError(err)
	}
	awards, err := c.grant(ctx, scope, "gacha", int64(row.ID), []events.RewardLine{
		{Kind: events.RewardKindItem, ItemID: row.ItemID, Amount: row.ItemNum},
	})
	if err != nil {
		return nil, err
	}
	if err := c.saveState(ctx, scope, next, stored); err != nil {
		return nil, err
	}
	return json.Marshal(map[string]any{"base_info": baseInfo(next), "awards": awards})
}

// Recycle serves MID 2532 SNOW_GACHA_EXTRA: 200 pulls buy the recycle gift.
func (c *Child) Recycle(ctx context.Context, actor identity.ActorContext, op operation.Context) (map[string]any, error) {
	if !c.ready() || !actor.PlayerID.Valid() || !actor.LogicalServerID.Valid() {
		return nil, appevents.ErrUnavailable
	}
	activity, err := c.activityNow(ctx, actor.LogicalServerID, op)
	if err != nil {
		return nil, err
	}
	return c.run(ctx, actor, op, activity, recycleAction, recycleSchema, json.RawMessage(`{}`), c.recycleBody)
}

func (c *Child) recycleBody(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
	if err := c.requireRunning(scope); err != nil {
		return nil, err
	}
	state, stored, err := c.stateTx(ctx, scope)
	if err != nil {
		return nil, err
	}
	next, reward, err := d.Recycle(state)
	if err != nil {
		return nil, ruleError(err)
	}
	awards, err := c.grant(ctx, scope, "recycle", next.GachaCount, []events.RewardLine{
		{Kind: events.RewardKindItem, ItemID: reward.ItemID, Amount: reward.Amount},
	})
	if err != nil {
		return nil, err
	}
	if err := c.saveState(ctx, scope, next, stored); err != nil {
		return nil, err
	}
	return json.Marshal(map[string]any{"base_info": baseInfo(next), "awards": awards})
}

// Buy serves MID 2541 SNOW_GACHA_BUY: diamonds buy a token pack.
func (c *Child) Buy(ctx context.Context, actor identity.ActorContext, request BuyRequest, op operation.Context) (map[string]any, error) {
	if !c.ready() || !actor.PlayerID.Valid() || !actor.LogicalServerID.Valid() {
		return nil, appevents.ErrUnavailable
	}
	row, found := d.ShopRowFor(request.GearID)
	if !found {
		return nil, appevents.ErrClaimMalformed
	}
	activity, err := c.activityNow(ctx, actor.LogicalServerID, op)
	if err != nil {
		return nil, err
	}
	return c.run(ctx, actor, op, activity, buyAction, buySchema, mustJSON(request), func(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
		return c.buyBody(ctx, scope, row)
	})
}

func (c *Child) buyBody(ctx context.Context, scope appevents.MutationScope, row d.ShopRow) (json.RawMessage, error) {
	if err := c.requireRunning(scope); err != nil {
		return nil, err
	}
	state, stored, err := c.stateTx(ctx, scope)
	if err != nil {
		return nil, err
	}
	if row.Diamond > 0 {
		if _, err := c.Costs.DebitMaterialCostTx(ctx, scope.Tx, scope.Actor.PlayerID,
			appi5.MaterialCost{Scalars: []appi5.ScalarMaterialCost{{ResourceKey: "crystal", Amount: row.Diamond}}}, scope.GrantOperation); err != nil {
			return nil, err
		}
	}
	next, err := d.BuyTokens(state, row)
	if err != nil {
		return nil, ruleError(err)
	}
	if err := c.saveState(ctx, scope, next, stored); err != nil {
		return nil, err
	}
	return json.Marshal(map[string]any{"base_info": baseInfo(next)})
}

// AddExp serves MID 2530 SNOW_ACTIVITY_ADD_EXP.
func (c *Child) AddExp(ctx context.Context, actor identity.ActorContext, request AddExpRequest, op operation.Context) (map[string]any, error) {
	if !c.ready() || !actor.PlayerID.Valid() || !actor.LogicalServerID.Valid() || request.ActivityID != d.ActivityID || request.ItemNum <= 0 || request.TableID != d.PartnerID {
		return nil, appevents.ErrClaimMalformed
	}
	return c.run(ctx, actor, op, d.ActivityID, addExpAction, addExpSchema, mustJSON(request), func(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
		return c.addExpBody(ctx, scope, request.ItemNum)
	})
}

func (c *Child) addExpBody(ctx context.Context, scope appevents.MutationScope, itemNum int64) (json.RawMessage, error) {
	if err := c.requireRunning(scope); err != nil {
		return nil, err
	}
	state, stored, err := c.stateTx(ctx, scope)
	if err != nil {
		return nil, err
	}
	next, err := d.AddExp(state, itemNum)
	if err != nil {
		return nil, ruleError(err)
	}
	if _, err := c.Costs.DebitMaterialCostTx(ctx, scope.Tx, scope.Actor.PlayerID,
		appi5.MaterialCost{Stacks: []appi5.StackMaterialCost{{ItemID: d.LevelItemID, Amount: itemNum}}}, scope.GrantOperation); err != nil {
		return nil, err
	}
	if err := c.saveState(ctx, scope, next, stored); err != nil {
		return nil, err
	}
	return json.Marshal(map[string]any{"exp": next.Exp, "color": next.Color})
}

// AddAttr serves MID 2531 SNOW_ACTIVITY_ADD_ATTR.
func (c *Child) AddAttr(ctx context.Context, actor identity.ActorContext, request AddAttrRequest, op operation.Context) (map[string]any, error) {
	if !c.ready() || !actor.PlayerID.Valid() || !actor.LogicalServerID.Valid() || request.ActivityID != d.ActivityID || request.TableID != d.PartnerID || len(request.Indexes) != len(request.Nums) || len(request.Indexes) == 0 {
		return nil, appevents.ErrClaimMalformed
	}
	return c.run(ctx, actor, op, d.ActivityID, addAttrAction, addAttrSchema, mustJSON(request), func(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
		return c.addAttrBody(ctx, scope, request.Indexes, request.Nums)
	})
}

func (c *Child) addAttrBody(ctx context.Context, scope appevents.MutationScope, indexes, nums []int64) (json.RawMessage, error) {
	if err := c.requireRunning(scope); err != nil {
		return nil, err
	}
	state, stored, err := c.stateTx(ctx, scope)
	if err != nil {
		return nil, err
	}
	next, err := d.AddAttr(state, indexes, nums)
	if err != nil {
		return nil, ruleError(err)
	}
	points := int64(0)
	for _, num := range nums {
		points += num
	}
	if _, err := c.Costs.DebitMaterialCostTx(ctx, scope.Tx, scope.Actor.PlayerID,
		appi5.MaterialCost{Stacks: []appi5.StackMaterialCost{{ItemID: d.AttrItemID, Amount: points}}}, scope.GrantOperation); err != nil {
		return nil, err
	}
	if err := c.saveState(ctx, scope, next, stored); err != nil {
		return nil, err
	}
	return json.Marshal(map[string]any{"promote_attrs": intList(next.PromoteAttrs)})
}

// EditDefense serves MID 2533 SNOW_ACTIVITY_EDIT_DEFENSE.
func (c *Child) EditDefense(ctx context.Context, actor identity.ActorContext, request DefenseRequest, op operation.Context) (map[string]any, error) {
	if !c.ready() || !actor.PlayerID.Valid() || !actor.LogicalServerID.Valid() {
		return nil, appevents.ErrUnavailable
	}
	if request.ActivityID != d.ActivityID {
		return nil, appevents.ErrClaimMalformed
	}
	if err := d.ValidateFormation(request.Formation); err != nil {
		return nil, ruleError(err)
	}
	return c.run(ctx, actor, op, d.ActivityID, defenseAction, defenseSchema, mustJSON(request), func(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
		return c.defenseBody(ctx, scope, request.Formation)
	})
}

func (c *Child) defenseBody(ctx context.Context, scope appevents.MutationScope, formation []int64) (json.RawMessage, error) {
	if err := c.requireRunning(scope); err != nil {
		return nil, err
	}
	state, stored, err := c.stateTx(ctx, scope)
	if err != nil {
		return nil, err
	}
	next, err := d.SetDefense(state, formation)
	if err != nil {
		return nil, ruleError(err)
	}
	if err := c.saveState(ctx, scope, next, stored); err != nil {
		return nil, err
	}
	return json.Marshal(map[string]any{"arena_info": arenaInfo(next)})
}

// EquipEffect serves MID 2537 SNOW_ACTIVITY_EQUIP_EFFECT.
func (c *Child) EquipEffect(ctx context.Context, actor identity.ActorContext, request EffectRequest, op operation.Context) (map[string]any, error) {
	if !c.ready() || !actor.PlayerID.Valid() || !actor.LogicalServerID.Valid() || request.ActivityID != d.ActivityID {
		return nil, appevents.ErrUnavailable
	}
	return c.run(ctx, actor, op, d.ActivityID, effectAction, effectSchema, mustJSON(request), func(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
		return c.effectBody(ctx, scope, request.EffectID)
	})
}

func (c *Child) effectBody(ctx context.Context, scope appevents.MutationScope, effectID int64) (json.RawMessage, error) {
	if err := c.requireRunning(scope); err != nil {
		return nil, err
	}
	state, stored, err := c.stateTx(ctx, scope)
	if err != nil {
		return nil, err
	}
	next, err := d.EquipEffect(state, effectID)
	if err != nil {
		return nil, ruleError(err)
	}
	if err := c.saveState(ctx, scope, next, stored); err != nil {
		return nil, err
	}
	return json.Marshal(map[string]any{"base_info": baseInfo(next)})
}

// requireRunning is the mutation gate: every mutating MID of this wave needs
// the occurrence in PHASE_RUNNING. Active would also admit the claim window,
// where the client has already closed the activity.
func (c *Child) requireRunning(scope appevents.MutationScope) error {
	if scope.Occurrence.State(scope.TimedOperation.DecisionAt()) != events.PhaseRunning {
		return refused("the activity is not running")
	}
	return nil
}

func (c *Child) grant(ctx context.Context, scope appevents.MutationScope, label string, key int64, lines []events.RewardLine) ([]map[string]any, error) {
	if len(lines) == 0 {
		return []map[string]any{}, nil
	}
	businessKey := fmt.Sprintf("events:e14b:%d:%d:%s:%d:%s", scope.Occurrence.ID, int64(scope.Actor.PlayerID), label, key, scope.TimedOperation.Operation().ID.String())
	return c.Entitlements.Grant.GrantLines(ctx, scope.Tx, scope.Actor, scope.GrantOperation, &scope.Occurrence, lines, scope.ContentRevision, businessKey)
}

func (c *Child) stateTx(ctx context.Context, scope appevents.MutationScope) (d.State, *appevents.Claim, error) {
	state, stored, err := c.loadState(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence.ID)
	if err != nil {
		return d.State{}, nil, err
	}
	return state.Normalize(), stored, nil
}

func (c *Child) loadState(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrenceID int64) (d.State, *appevents.Claim, error) {
	claim, err := c.Claims.ClaimTx(ctx, q, int64(playerID), occurrenceID, 1, d.StatePeriod)
	if err != nil {
		return d.State{}, nil, err
	}
	if claim == nil || len(claim.AwardBody) == 0 {
		return d.NewState(), nil, nil
	}
	var state d.State
	if err := json.Unmarshal(claim.AwardBody, &state); err != nil {
		return d.State{}, nil, err
	}
	return state.Normalize(), claim, nil
}

func (c *Child) saveState(ctx context.Context, scope appevents.MutationScope, state d.State, stored *appevents.Claim) error {
	body, err := json.Marshal(state.Normalize())
	if err != nil {
		return err
	}
	if stored != nil {
		stored.PayloadVersion = 1
		return c.Claims.UpdateClaimReplyTx(ctx, scope.Tx, *stored, body)
	}
	claim := appevents.Claim{
		PlayerID: int64(scope.Actor.PlayerID), OccurrenceID: scope.Occurrence.ID, Tier: 1,
		Period: d.StatePeriod, Choice: 1, ClaimedAt: scope.TimedOperation.DecisionAt().UTC(),
		GrantReceipt: fmt.Sprintf("events:e14b:%d:%d:state", scope.Occurrence.ID, int64(scope.Actor.PlayerID)),
		AwardBody:    body, PayloadVersion: 1,
	}
	inserted, won, err := c.Claims.InsertClaimTx(ctx, scope.Tx, claim)
	if err != nil {
		return err
	}
	if !won {
		inserted.PayloadVersion = 1
		return c.Claims.UpdateClaimReplyTx(ctx, scope.Tx, inserted, body)
	}
	return nil
}

func (c *Child) activityNow(ctx context.Context, server identity.LogicalServerID, op operation.Context) (int64, error) {
	at, err := c.Clock.Now(ctx)
	if err != nil {
		return 0, err
	}
	var activity int64
	_, err = c.Reads.Run(ctx, op, appi5.DefaultProfile(), tx.Options{Isolation: tx.RepeatableRead, ReadOnly: true}, tx.RetryPolicy{MaxAttempts: 1}, nil,
		func(ctx context.Context, scope tx.Scope) error {
			occurrence, err := c.Occurrences.ActiveOccurrenceTx(ctx, scope.Tx, int64(server), d.ActivityID, at)
			if err != nil {
				return err
			}
			if occurrence == nil || !occurrence.Active(at) {
				return refused("the activity is not running")
			}
			activity = occurrence.ActivityID
			return nil
		})
	return activity, err
}

func (c *Child) activeOccurrence(ctx context.Context, q tx.Queryer, server identity.LogicalServerID, at time.Time) (*events.Occurrence, error) {
	occurrence, err := c.Occurrences.ActiveOccurrenceTx(ctx, q, int64(server), d.ActivityID, at)
	if err != nil {
		return nil, err
	}
	if occurrence == nil || occurrence.State(at) != events.PhaseRunning {
		return nil, refused("the activity is not running")
	}
	return occurrence, nil
}

func (c *Child) run(ctx context.Context, actor identity.ActorContext, op operation.Context, activity int64, action, schema string, parameters json.RawMessage, body appevents.MutationBody) (map[string]any, error) {
	raw, err := c.Mutations.Run(ctx, actor, op, appevents.MutationRequest{
		ActivityID: activity, Action: action, Parameters: parameters, ResultSchema: schema, PolicyVersion: d.PolicyID,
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

func baseInfo(state d.State) map[string]any {
	state = state.Normalize()
	return map[string]any{"coin": state.Coin, "gacha_count": state.GachaCount, "effect_id": state.EffectID}
}

func arenaInfo(state d.State) map[string]any {
	state = state.Normalize()
	return map[string]any{"point": state.Point, "rank": state.Rank, "defense": intList(state.Defense)}
}

func intList(values []int64) []any {
	out := make([]any, 0, len(values))
	for _, value := range values {
		out = append(out, value)
	}
	return out
}

func drawValue(scope appevents.MutationScope, label string, ordinal uint64) uint64 {
	derived := scope.GrantOperation.Derive(label, ordinal)
	return binary.BigEndian.Uint64(derived[:8])
}

func mustJSON(value any) json.RawMessage {
	raw, _ := json.Marshal(value)
	return raw
}

func ruleError(err error) error {
	switch {
	case errors.Is(err, d.ErrInvalid):
		return appevents.ErrClaimMalformed
	case errors.Is(err, d.ErrRefused):
		return fmt.Errorf("%w: %v", appevents.ErrClaimRejected, err)
	case errors.Is(err, economy.ErrInsufficientBalance):
		return err
	default:
		return err
	}
}

func refused(reason string) error {
	return fmt.Errorf("%w: %s", appevents.ErrClaimRejected, reason)
}

func parseKey(raw string) (int64, bool) {
	value, err := strconv.ParseInt(raw, 10, 64)
	return value, err == nil && value > 0
}

var (
	_ appevents.ActivityDetailBuilder = (*Child)(nil)
	_ appevents.MinigameChild         = (*Child)(nil)
	_ appevents.CatalogueReadiness    = (*Child)(nil)
)
