// Package wavee13b applies activity 1226 Summer Festival fishing on the shared
// event foundation: MIDs 3009/3016-3023 (Activity1226.lua and its main, shop
// and book windows). Every mutation runs through the shared MutationRunner, so
// the operation receipt, the exact definition revision and the pinned
// catalogue answer a replay before any rule runs. The equipped gear, exp, buy
// counters and the award flag live in one shared claim row and each fish's
// best catch is one more, so the wave adds no migration.
package wavee13b

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"time"

	appevents "gxb.local/backend/v2/internal/application/events"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/application/playerdirectory"
	"gxb.local/backend/v2/internal/domain/economy"
	"gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/wavee13b"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/payload"
	"gxb.local/backend/v2/internal/foundation/tx"
)

const (
	startAction   = "fishing-start"
	startSchema   = "gxb.events.wavee13b.fishing_start.v1"
	endAction     = "fishing-end"
	endSchema     = "gxb.events.wavee13b.fishing_end.v1"
	equipAction   = "fishing-equip"
	equipSchema   = "gxb.events.wavee13b.fishing_equip.v1"
	buyAction     = "fishing-buy"
	buySchema     = "gxb.events.wavee13b.fishing_buy.v1"
	collectAction = "fishing-collect"
	collectSchema = "gxb.events.wavee13b.fishing_collect.v1"
)

// Claims is the shared claim-ledger writer the state, catch and purchase rows
// use.
type Claims interface {
	ClaimTx(context.Context, tx.Queryer, int64, int64, int64, string) (*appevents.Claim, error)
	InsertClaimTx(context.Context, tx.Tx, appevents.Claim) (appevents.Claim, bool, error)
	UpdateClaimReplyTx(context.Context, tx.Tx, appevents.Claim, json.RawMessage) error
}

// Records reads the player's fish catch rows.
type Records interface {
	PlayerPeriodClaimsWithBodiesTx(context.Context, tx.Queryer, int64, int64, string, int) ([]appevents.Claim, error)
}

// ServerCollect reads one winner per fish for the book's region column.
type ServerCollect interface {
	OccurrenceFishCollectTx(context.Context, tx.Queryer, int64) ([]d.FishCollectRow, error)
}

// Gifts expands the collection reward gift from the pinned content revision.
type Gifts interface {
	GiftTxAtRevision(context.Context, tx.Queryer, string, int64) ([]events.RewardLine, bool, error)
}

// Stacks checks that the player owns a gear row before equipping it.
type Stacks interface {
	ListStacksTx(context.Context, tx.Queryer, identity.PlayerID) ([]economy.StackState, error)
}

// Catalogue proves the module's reward rows resolve from the pinned content
// revision (I11A_EVENTS_EXTENSION_RUNTIME_V1 exact-pin rule).
type Catalogue interface {
	CheckRewardsTxAtRevision(context.Context, tx.Queryer, string, []events.RewardLine) error
}

// Profiles reads the canonical names of the region's best-catch holders.
type Profiles interface {
	ProfilesTx(context.Context, tx.Queryer, []identity.PlayerID) (map[identity.PlayerID]playerdirectory.Profile, error)
}

// Occurrences reads the running occurrence of one compiled activity.
type Occurrences interface {
	ActiveOccurrenceTx(context.Context, tx.Queryer, int64, int64, time.Time) (*events.Occurrence, error)
}

// Clock reads PostgreSQL authoritative time for the read-only routes.
type Clock interface {
	Now(context.Context) (time.Time, error)
}

// Fishing is activity 1226. Mutations is a pointer so composition can attach
// the shared runner after the module list exists.
type Fishing struct {
	ActivityID    int64
	Claims        Claims
	Records       Records
	ServerCollect ServerCollect
	Gifts         Gifts
	Stacks        Stacks
	Profiles      Profiles
	Catalogue     Catalogue
	Events        Occurrences
	Clock         Clock
	Reads         tx.Runner
	Costs         appi5.TxMaterialCostDebiter
	Entitlements  appevents.Entitlements
	Mutations     *appevents.MutationRunner
}

type fishingState struct {
	Rod       int64            `json:"fishing_rod"`
	Hook      int64            `json:"fishing_hook"`
	Bait      int64            `json:"fishing_bait"`
	Exp       int64            `json:"fishing_exp"`
	BuyTimes  map[string]int64 `json:"buy_times"`
	BuyDay    string           `json:"buy_day"`
	BuySeq    int64            `json:"buy_seq"`
	Active    bool             `json:"active"`
	Collected bool             `json:"collected"`
}

type fishCatch struct {
	Count     int64 `json:"count"`
	MaxWeight int64 `json:"max_weight"`
}

func (f *Fishing) ready() bool {
	return f != nil && f.ActivityID == d.ActivityFishingID && f.Claims != nil && f.Records != nil &&
		f.ServerCollect != nil && f.Gifts != nil && f.Stacks != nil && f.Profiles != nil &&
		f.Catalogue != nil && f.Events != nil && f.Clock != nil && f.Costs != nil &&
		f.Entitlements.Claims != nil && f.Entitlements.Grant.Grants != nil && f.Mutations != nil
}

func (f *Fishing) readReady() bool {
	return f != nil && f.ActivityID == d.ActivityFishingID && f.Claims != nil && f.Records != nil &&
		f.ServerCollect != nil && f.Profiles != nil && f.Events != nil && f.Clock != nil && f.Reads.DB != nil
}

// Info serves MID 3009 ACTIVITY_FISHING_GET_INFO: the main window reads
// fishing_info and shop_info, and the gambling window the same reply feeds
// reads fish_fight_info. MIDs 3010-3015 are later, so the fight block is the
// empty default shape a closed match answers.
func (f *Fishing) Info(ctx context.Context, actor identity.ActorContext, op operation.Context) (map[string]any, error) {
	if !f.readReady() || !actor.PlayerID.Valid() {
		return nil, appevents.ErrUnavailable
	}
	at, err := f.Clock.Now(ctx)
	if err != nil {
		return nil, err
	}
	var reply map[string]any
	_, err = f.Reads.Run(ctx, op, appi5.DefaultProfile(), tx.Options{Isolation: tx.RepeatableRead, ReadOnly: true}, tx.RetryPolicy{MaxAttempts: 1}, nil,
		func(ctx context.Context, scope tx.Scope) error {
			occurrence, err := f.Events.ActiveOccurrenceTx(ctx, scope.Tx, int64(actor.LogicalServerID), d.ActivityFishingID, at)
			if err != nil {
				return err
			}
			if occurrence == nil {
				return refused("the activity is not running")
			}
			state, err := f.loadState(ctx, scope.Tx, actor.PlayerID, occurrence.ID)
			if err != nil {
				return err
			}
			// The main window indexes fishingInfo.fishhook (var_0_7) and the
			// shop window indexes buy_times by shop id, so the shop list is a
			// 1-based array in activity_fish_shop row order, not an object.
			reply = map[string]any{
				"start_time": occurrence.StartsAt.Unix(),
				"end_time":   occurrence.EndsAt.Unix(),
				"fishing_info": map[string]any{
					"fishing_rod": state.Rod, "fishhook": state.Hook,
					"fishing_bait": state.Bait, "fishing_exp": state.Exp,
				},
				"shop_info":       map[string]any{"buy_times": buyTimesList(displayBuyTimes(state, at))},
				"fish_fight_info": emptyFishFightInfo(),
			}
			return nil
		})
	if err != nil {
		return nil, err
	}
	return reply, nil
}

// Start serves MID 3016 ACTIVITY_FISHING_START: one equipped bait opens an
// attempt, exactly as the client removes a bait after the OK
// (ActivityFishingMainWindow.lua:424-438).
func (f *Fishing) Start(ctx context.Context, actor identity.ActorContext, op operation.Context) (map[string]any, error) {
	if !f.ready() || !actor.PlayerID.Valid() {
		return nil, appevents.ErrUnavailable
	}
	return f.run(ctx, actor, op,
		appevents.MutationRequest{ActivityID: d.ActivityFishingID, Action: startAction, Parameters: json.RawMessage(`{}`), ResultSchema: startSchema, PolicyVersion: d.PolicyID},
		f.startBody)
}

func (f *Fishing) startBody(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
	if !scope.Occurrence.Active(scope.TimedOperation.DecisionAt()) {
		return nil, refused("the activity is not running")
	}
	state, err := f.loadState(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence.ID)
	if err != nil {
		return nil, err
	}
	if state.Active {
		return nil, refused("a fishing attempt is already active")
	}
	baitID, found := d.EquipItemID(d.BaitEquip, state.Bait)
	if !found {
		return nil, appevents.ErrClaimMalformed
	}
	state.Active = true
	if err := f.saveState(ctx, scope, state); err != nil {
		return nil, err
	}
	_, err = f.Costs.DebitMaterialCostTx(ctx, scope.Tx, scope.Actor.PlayerID,
		appi5.MaterialCost{Stacks: []appi5.StackMaterialCost{{ItemID: baitID, Amount: 1}}}, scope.GrantOperation)
	if err != nil {
		return nil, err
	}
	return json.Marshal(map[string]any{})
}

// End serves MID 3017 ACTIVITY_FISHING_END. A success rolls one fish from the
// equipped gear weights, grants its activity_fish price in fishing coin, adds
// its exp to the book and records the catch; a failure closes the attempt.
func (f *Fishing) End(ctx context.Context, actor identity.ActorContext, success bool, op operation.Context) (map[string]any, error) {
	if !f.ready() || !actor.PlayerID.Valid() {
		return nil, appevents.ErrUnavailable
	}
	successValue := int64(0)
	if success {
		successValue = 1
	}
	parameters, err := json.Marshal(map[string]int64{"is_success": successValue})
	if err != nil {
		return nil, err
	}
	return f.run(ctx, actor, op,
		appevents.MutationRequest{ActivityID: d.ActivityFishingID, Action: endAction, Parameters: parameters, ResultSchema: endSchema, PolicyVersion: d.PolicyID},
		func(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
			return f.endBody(ctx, scope, success)
		})
}

func (f *Fishing) endBody(ctx context.Context, scope appevents.MutationScope, success bool) (json.RawMessage, error) {
	if !scope.Occurrence.Active(scope.TimedOperation.DecisionAt()) {
		return nil, refused("the activity is not running")
	}
	state, err := f.loadState(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence.ID)
	if err != nil {
		return nil, err
	}
	if !state.Active {
		return nil, refused("no fishing attempt is open")
	}
	state.Active = false
	if !success {
		if err := f.saveState(ctx, scope, state); err != nil {
			return nil, err
		}
		return json.Marshal(map[string]any{})
	}
	fish, weight, err := f.rollCatch(scope, state)
	if err != nil {
		return nil, err
	}
	previous, err := f.loadCatch(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence.ID, fish.ID)
	if err != nil {
		return nil, err
	}
	selfMax := weight > previous.MaxWeight
	serverMax, err := f.serverMax(ctx, scope.Tx, scope.Occurrence.ID, fish.ID, weight)
	if err != nil {
		return nil, err
	}
	if err := f.saveCatch(ctx, scope, fish.ID, fishCatch{Count: previous.Count + 1, MaxWeight: maxInt64(previous.MaxWeight, weight)}); err != nil {
		return nil, err
	}
	state.Exp += fish.Exp
	if err := f.saveState(ctx, scope, state); err != nil {
		return nil, err
	}
	// The operation id keeps two catches of the same fish two distinct grants;
	// a fixed key would replay the first grant forever.
	businessKey := fmt.Sprintf("events:e13b:%d:%d:fish:%d:%s", scope.Occurrence.ID, int64(scope.Actor.PlayerID), fish.ID, scope.GrantOperation.ID.String())
	if _, err := f.Entitlements.Grant.GrantLines(ctx, scope.Tx, scope.Actor, scope.GrantOperation, &scope.Occurrence,
		[]events.RewardLine{{Kind: events.RewardKindItem, ItemID: d.FishingCoinItemID, Amount: fish.Price}}, scope.ContentRevision, businessKey); err != nil {
		return nil, err
	}
	return json.Marshal(map[string]any{
		"fish_id": fish.ID, "fish_weight": tenthsToKilograms(weight),
		"self_max": boolInt(selfMax), "server_max": boolInt(serverMax),
	})
}

func (f *Fishing) rollCatch(scope appevents.MutationScope, state fishingState) (d.Fish, int64, error) {
	weights, err := d.RateWeight(state.Rod, state.Hook, state.Bait)
	if err != nil {
		return d.Fish{}, 0, appevents.ErrClaimMalformed
	}
	rarity, err := d.RarityByRoll(weights, drawValue(scope.GrantOperation, "events.wavee13b.fishing.rarity/v1", 1))
	if err != nil {
		return d.Fish{}, 0, appevents.ErrClaimMalformed
	}
	fish, err := d.FishByRarity(rarity, drawValue(scope.GrantOperation, "events.wavee13b.fishing.fish/v1", 1))
	if err != nil {
		return d.Fish{}, 0, appevents.ErrClaimMalformed
	}
	return fish, d.WeightByRoll(fish, drawValue(scope.GrantOperation, "events.wavee13b.fishing.weight/v1", 1)), nil
}

func (f *Fishing) serverMax(ctx context.Context, q tx.Queryer, occurrenceID, fishID, weight int64) (bool, error) {
	rows, err := f.ServerCollect.OccurrenceFishCollectTx(ctx, q, occurrenceID)
	if err != nil {
		return false, err
	}
	for _, row := range rows {
		if row.FishID == fishID && row.MaxWeight >= weight {
			return false, nil
		}
	}
	return true, nil
}

// ChangeEquip serves MIDs 3018/3019/3020: the client sends the one-based row the
// player tapped in the gear popup (ActivityFishingMainWindow.lua:145-160).
func (f *Fishing) ChangeEquip(ctx context.Context, actor identity.ActorContext, kind, index int64, op operation.Context) (map[string]any, error) {
	if !f.ready() || !actor.PlayerID.Valid() {
		return nil, appevents.ErrUnavailable
	}
	if _, found := d.EquipItemID(kind, index); !found {
		return nil, appevents.ErrClaimMalformed
	}
	parameters, err := json.Marshal(map[string]int64{"kind": kind, "index": index})
	if err != nil {
		return nil, err
	}
	return f.run(ctx, actor, op,
		appevents.MutationRequest{ActivityID: d.ActivityFishingID, Action: equipAction, Parameters: parameters, ResultSchema: equipSchema, PolicyVersion: d.PolicyID},
		func(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
			return f.equipBody(ctx, scope, kind, index)
		})
}

func (f *Fishing) equipBody(ctx context.Context, scope appevents.MutationScope, kind, index int64) (json.RawMessage, error) {
	if !scope.Occurrence.Active(scope.TimedOperation.DecisionAt()) {
		return nil, refused("the activity is not running")
	}
	itemID, found := d.EquipItemID(kind, index)
	if !found {
		return nil, appevents.ErrClaimMalformed
	}
	stacks, err := f.Stacks.ListStacksTx(ctx, scope.Tx, scope.Actor.PlayerID)
	if err != nil {
		return nil, err
	}
	owned := false
	for _, stack := range stacks {
		if stack.ItemID == itemID && stack.Quantity > 0 {
			owned = true
			break
		}
	}
	if !owned {
		return nil, refused("the gear row is not owned")
	}
	state, err := f.loadState(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence.ID)
	if err != nil {
		return nil, err
	}
	switch kind {
	case d.RodEquip:
		state.Rod = index
	case d.HookEquip:
		state.Hook = index
	case d.BaitEquip:
		state.Bait = index
	default:
		return nil, appevents.ErrClaimMalformed
	}
	if err := f.saveState(ctx, scope, state); err != nil {
		return nil, err
	}
	return json.Marshal(map[string]any{})
}

// Buy serves MID 3021 ACTIVITY_FISHING_BUY_ITEM: one shop row for num units.
// The purchase is one shared entitlement row, so the debit, the grant and the
// receipt are one transaction.
func (f *Fishing) Buy(ctx context.Context, actor identity.ActorContext, rowID, num int64, op operation.Context) (map[string]any, error) {
	if !f.ready() || !actor.PlayerID.Valid() {
		return nil, appevents.ErrUnavailable
	}
	if _, found := d.ShopRowOf(rowID); !found || num < 1 {
		return nil, appevents.ErrClaimMalformed
	}
	parameters, err := json.Marshal(map[string]int64{"id": rowID, "num": num})
	if err != nil {
		return nil, err
	}
	return f.run(ctx, actor, op,
		appevents.MutationRequest{ActivityID: d.ActivityFishingID, Action: buyAction, Parameters: parameters, ResultSchema: buySchema, PolicyVersion: d.PolicyID},
		func(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
			return f.buyBody(ctx, scope, rowID, num)
		})
}

func (f *Fishing) buyBody(ctx context.Context, scope appevents.MutationScope, rowID, num int64) (json.RawMessage, error) {
	at := scope.TimedOperation.DecisionAt()
	if !scope.Occurrence.Active(at) {
		return nil, refused("the activity is not running")
	}
	row, found := d.ShopRowOf(rowID)
	if !found || num < 1 {
		return nil, appevents.ErrClaimMalformed
	}
	state, err := f.loadState(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence.ID)
	if err != nil {
		return nil, err
	}
	if d.Level(state.Exp) < row.NeedLev {
		return nil, refused("the fishing level is too low")
	}
	resetDaily(&state, at)
	key := strconv.FormatInt(rowID, 10)
	if err := row.BuysAllowed(state.BuyTimes[key], num); err != nil {
		return nil, ruleError(err)
	}
	cost, found := row.UnitCost()
	if !found || cost.Amount > 0 && num > 0 && cost.Amount > (1<<62)/num {
		return nil, appevents.ErrClaimMalformed
	}
	material := appi5.MaterialCost{}
	if cost.ItemID > 0 {
		material.Stacks = []appi5.StackMaterialCost{{ItemID: cost.ItemID, Amount: cost.Amount * num}}
	} else {
		material.Scalars = []appi5.ScalarMaterialCost{{ResourceKey: cost.ResourceKey, Amount: cost.Amount * num}}
	}
	state.BuySeq++
	state.BuyTimes[key] += num
	if err := f.saveState(ctx, scope, state); err != nil {
		return nil, err
	}
	result, err := f.Entitlements.ClaimPurchaseTx(ctx, scope,
		appevents.Entitlement{RowID: state.BuySeq, Period: d.BuyPeriod, Choice: 1}, material,
		func(context.Context, appevents.RewardReadScope) ([]events.RewardLine, error) {
			return []events.RewardLine{{Kind: events.RewardKindItem, ItemID: row.ItemID, Amount: num}}, nil
		})
	if err != nil {
		return nil, err
	}
	return json.Marshal(map[string]any{"awards": awardsAny(result.Awards)})
}

// CollectInfo serves MID 3022 ACTIVITY_FISHING_COLLECT_INFO: the book window
// reads is_award, self_collect and server_collect
// (ActivityFishingBookWindow.lua:96-160).
func (f *Fishing) CollectInfo(ctx context.Context, actor identity.ActorContext, op operation.Context) (map[string]any, error) {
	if !f.readReady() || !actor.PlayerID.Valid() {
		return nil, appevents.ErrUnavailable
	}
	at, err := f.Clock.Now(ctx)
	if err != nil {
		return nil, err
	}
	var reply map[string]any
	_, err = f.Reads.Run(ctx, op, appi5.DefaultProfile(), tx.Options{Isolation: tx.RepeatableRead, ReadOnly: true}, tx.RetryPolicy{MaxAttempts: 1}, nil,
		func(ctx context.Context, scope tx.Scope) error {
			occurrence, err := f.Events.ActiveOccurrenceTx(ctx, scope.Tx, int64(actor.LogicalServerID), d.ActivityFishingID, at)
			if err != nil {
				return err
			}
			if occurrence == nil {
				return refused("the activity is not running")
			}
			state, err := f.loadState(ctx, scope.Tx, actor.PlayerID, occurrence.ID)
			if err != nil {
				return err
			}
			self, err := f.selfCollect(ctx, scope.Tx, actor.PlayerID, occurrence.ID)
			if err != nil {
				return err
			}
			server, err := f.serverCollect(ctx, scope.Tx, occurrence.ID)
			if err != nil {
				return err
			}
			reply = map[string]any{"is_award": boolInt(state.Collected), "self_collect": self, "server_collect": server}
			return nil
		})
	if err != nil {
		return nil, err
	}
	return reply, nil
}

func (f *Fishing) selfCollect(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrenceID int64) (map[string]any, error) {
	claims, err := f.Records.PlayerPeriodClaimsWithBodiesTx(ctx, q, int64(playerID), occurrenceID, d.FishPeriod, appevents.MaxClaimsLimit)
	if err != nil {
		return nil, err
	}
	self := emptySelfCollect()
	for _, claim := range claims {
		catch, err := decodeCatch(claim)
		if err != nil {
			return nil, err
		}
		if claim.Tier < 1 || claim.Tier > d.FishCount {
			continue
		}
		self[strconv.FormatInt(claim.Tier, 10)] = map[string]any{
			"count": catch.Count, "max_weight": tenthsToKilograms(catch.MaxWeight),
		}
	}
	return self, nil
}

func (f *Fishing) serverCollect(ctx context.Context, q tx.Queryer, occurrenceID int64) (map[string]any, error) {
	rows, err := f.ServerCollect.OccurrenceFishCollectTx(ctx, q, occurrenceID)
	if err != nil {
		return nil, err
	}
	players := make([]identity.PlayerID, 0, len(rows))
	for _, row := range rows {
		if row.PlayerID > 0 {
			players = append(players, identity.PlayerID(row.PlayerID))
		}
	}
	profiles, err := f.Profiles.ProfilesTx(ctx, q, players)
	if err != nil {
		return nil, err
	}
	server := emptyServerCollect()
	for _, row := range rows {
		if row.FishID < 1 || row.FishID > d.FishCount {
			continue
		}
		server[strconv.FormatInt(row.FishID, 10)] = map[string]any{
			"max_weight":  tenthsToKilograms(row.MaxWeight),
			"player_name": profiles[identity.PlayerID(row.PlayerID)].Name,
		}
	}
	return server, nil
}

// CollectAward serves MID 3023 ACTIVITY_FISHING_COLLECT_AWARD: the 16-fish book
// pays misc.lua activity_fishing_collection_reward once.
func (f *Fishing) CollectAward(ctx context.Context, actor identity.ActorContext, op operation.Context) (map[string]any, error) {
	if !f.ready() || !actor.PlayerID.Valid() {
		return nil, appevents.ErrUnavailable
	}
	return f.run(ctx, actor, op,
		appevents.MutationRequest{ActivityID: d.ActivityFishingID, Action: collectAction, Parameters: json.RawMessage(`{}`), ResultSchema: collectSchema, PolicyVersion: d.PolicyID},
		f.collectBody)
}

func (f *Fishing) collectBody(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
	if !scope.Occurrence.Active(scope.TimedOperation.DecisionAt()) {
		return nil, refused("the activity is not running")
	}
	state, err := f.loadState(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence.ID)
	if err != nil {
		return nil, err
	}
	if state.Collected {
		return nil, refused("the collection reward is already claimed")
	}
	claims, err := f.Records.PlayerPeriodClaimsWithBodiesTx(ctx, scope.Tx, int64(scope.Actor.PlayerID), scope.Occurrence.ID, d.FishPeriod, appevents.MaxClaimsLimit)
	if err != nil {
		return nil, err
	}
	caught := 0
	for _, claim := range claims {
		if claim.Tier < 1 || claim.Tier > d.FishCount {
			continue
		}
		catch, err := decodeCatch(claim)
		if err != nil {
			return nil, err
		}
		if catch.Count > 0 {
			caught++
		}
	}
	if !d.CollectionComplete(caught) {
		return nil, refused("the fish book is not complete")
	}
	lines, found, err := f.Gifts.GiftTxAtRevision(ctx, scope.Tx, scope.ContentRevision, d.CollectionGiftID)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, appevents.ErrCatalogueMissing
	}
	state.Collected = true
	if err := f.saveState(ctx, scope, state); err != nil {
		return nil, err
	}
	businessKey := fmt.Sprintf("events:e13b:%d:%d:collect", scope.Occurrence.ID, int64(scope.Actor.PlayerID))
	awards, err := f.Entitlements.Grant.GrantLines(ctx, scope.Tx, scope.Actor, scope.GrantOperation, &scope.Occurrence,
		lines, scope.ContentRevision, businessKey)
	if err != nil {
		return nil, err
	}
	return json.Marshal(map[string]any{"awards": awardsAny(awards)})
}

func (f *Fishing) run(ctx context.Context, actor identity.ActorContext, op operation.Context, request appevents.MutationRequest, body appevents.MutationBody) (map[string]any, error) {
	raw, err := f.Mutations.Run(ctx, actor, op, request, body)
	if err != nil {
		return nil, err
	}
	return decodeReply(raw)
}

func (f *Fishing) loadState(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrenceID int64) (fishingState, error) {
	var state fishingState
	claim, err := f.Claims.ClaimTx(ctx, q, int64(playerID), occurrenceID, d.StateTier, d.StatePeriod)
	if err != nil {
		return fishingState{}, err
	}
	if claim != nil && len(claim.AwardBody) != 0 {
		if err := payload.Decode("player_event_claims", claim.PayloadVersion, claim.AwardBody, &state); err != nil {
			return fishingState{}, err
		}
	}
	return normalizeState(state), nil
}

func (f *Fishing) saveState(ctx context.Context, scope appevents.MutationScope, state fishingState) error {
	body, version, err := payload.Encode(normalizeState(state))
	if err != nil {
		return err
	}
	return saveClaimBody(ctx, f.Claims, scope, d.StateTier, d.StatePeriod, 1, body, version)
}

func (f *Fishing) loadCatch(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrenceID, fishID int64) (fishCatch, error) {
	claim, err := f.Claims.ClaimTx(ctx, q, int64(playerID), occurrenceID, fishID, d.FishPeriod)
	if err != nil {
		return fishCatch{}, err
	}
	if claim == nil {
		return fishCatch{}, nil
	}
	return decodeCatch(*claim)
}

func (f *Fishing) saveCatch(ctx context.Context, scope appevents.MutationScope, fishID int64, catch fishCatch) error {
	body, version, err := payload.Encode(catch)
	if err != nil {
		return err
	}
	return saveClaimBody(ctx, f.Claims, scope, fishID, d.FishPeriod, 1, body, version)
}

func decodeCatch(claim appevents.Claim) (fishCatch, error) {
	var catch fishCatch
	if len(claim.AwardBody) == 0 {
		return catch, nil
	}
	if err := payload.Decode("player_event_claims", claim.PayloadVersion, claim.AwardBody, &catch); err != nil {
		return catch, err
	}
	return catch, nil
}

func saveClaimBody(ctx context.Context, claims Claims, scope appevents.MutationScope, tier int64, period string, choice int, body json.RawMessage, version int16) error {
	existing, err := claims.ClaimTx(ctx, scope.Tx, int64(scope.Actor.PlayerID), scope.Occurrence.ID, tier, period)
	if err != nil {
		return err
	}
	if existing == nil {
		_, _, err = claims.InsertClaimTx(ctx, scope.Tx, appevents.Claim{
			PlayerID: int64(scope.Actor.PlayerID), OccurrenceID: scope.Occurrence.ID, Tier: tier, Period: period,
			Choice: choice, ClaimedAt: scope.TimedOperation.DecisionAt().UTC(),
			GrantReceipt: fmt.Sprintf("events:e13b:%d:%d:%s:%d", scope.Occurrence.ID, int64(scope.Actor.PlayerID), period, tier),
			AwardBody:    body, PayloadVersion: version,
		})
		return err
	}
	existing.PayloadVersion = version
	return claims.UpdateClaimReplyTx(ctx, scope.Tx, *existing, body)
}

func normalizeState(state fishingState) fishingState {
	if state.Rod < 1 || state.Rod > d.EquipIndexes {
		state.Rod = 1
	}
	if state.Hook < 1 || state.Hook > d.EquipIndexes {
		state.Hook = 1
	}
	if state.Bait < 1 || state.Bait > d.EquipIndexes {
		state.Bait = 1
	}
	if state.Exp < 0 {
		state.Exp = 0
	}
	if state.BuySeq < 0 {
		state.BuySeq = 0
	}
	buyTimes := make(map[string]int64, len(d.ShopRows))
	for _, row := range d.ShopRows {
		key := strconv.FormatInt(row.ID, 10)
		count := state.BuyTimes[key]
		if count < 0 {
			count = 0
		}
		buyTimes[key] = count
	}
	state.BuyTimes = buyTimes
	return state
}

func displayBuyTimes(state fishingState, at time.Time) map[string]int64 {
	out := make(map[string]int64, len(state.BuyTimes))
	for key, value := range state.BuyTimes {
		out[key] = value
	}
	if state.BuyDay == appevents.GameDayPeriod(at) {
		return out
	}
	for _, row := range d.ShopRows {
		if row.DailyRefresh == 1 {
			out[strconv.FormatInt(row.ID, 10)] = 0
		}
	}
	return out
}

func resetDaily(state *fishingState, at time.Time) {
	day := appevents.GameDayPeriod(at)
	if state.BuyDay == day {
		return
	}
	for _, row := range d.ShopRows {
		if row.DailyRefresh == 1 {
			state.BuyTimes[strconv.FormatInt(row.ID, 10)] = 0
		}
	}
	state.BuyDay = day
}

func emptyFishFightInfo() map[string]any {
	return map[string]any{
		"base_info":   []any{},
		"player_info": []any{},
		"game_info":   []any{},
		"stage_info":  map[string]any{"round": int64(0), "stage": int64(0), "subDay": int64(0)},
	}
}

func emptySelfCollect() map[string]any {
	out := make(map[string]any, d.FishCount)
	for fishID := int64(1); fishID <= d.FishCount; fishID++ {
		out[strconv.FormatInt(fishID, 10)] = map[string]any{"count": int64(0), "max_weight": float64(0)}
	}
	return out
}

func emptyServerCollect() map[string]any {
	out := make(map[string]any, d.FishCount)
	for fishID := int64(1); fishID <= d.FishCount; fishID++ {
		out[strconv.FormatInt(fishID, 10)] = map[string]any{"max_weight": float64(0), "player_name": ""}
	}
	return out
}

func buyTimesList(values map[string]int64) []int64 {
	out := make([]int64, len(d.ShopRows))
	for index, row := range d.ShopRows {
		out[index] = values[strconv.FormatInt(row.ID, 10)]
	}
	return out
}

func tenthsToKilograms(value int64) float64 {
	return float64(value) / 10
}

func awardsAny(awards []map[string]any) []any {
	out := make([]any, 0, len(awards))
	for _, award := range awards {
		out = append(out, award)
	}
	return out
}

func boolInt(value bool) int64 {
	if value {
		return 1
	}
	return 0
}

func maxInt64(left, right int64) int64 {
	if left > right {
		return left
	}
	return right
}

func drawValue(operationContext operation.Context, label string, ordinal uint64) uint64 {
	derived := operationContext.Derive(label, ordinal)
	return binary.BigEndian.Uint64(derived[:8])
}

func decodeReply(raw json.RawMessage) (map[string]any, error) {
	var reply map[string]any
	if err := json.Unmarshal(raw, &reply); err != nil {
		return nil, err
	}
	return reply, nil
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

// CheckCatalogueTx is the pinned-catalogue gate: every shop item the module can
// grant and the collection gift must resolve from the occurrence's revision.
func (f *Fishing) CheckCatalogueTx(ctx context.Context, q tx.Queryer, activityID int64, revision string) error {
	if f == nil || q == nil || activityID != d.ActivityFishingID || revision == "" || f.Catalogue == nil || f.Gifts == nil {
		return appevents.ErrCatalogueMissing
	}
	lines := make([]events.RewardLine, 0, len(d.ShopRows)+1)
	lines = append(lines, events.RewardLine{Kind: events.RewardKindItem, ItemID: d.FishingCoinItemID, Amount: 1})
	for _, row := range d.ShopRows {
		lines = append(lines, events.RewardLine{Kind: events.RewardKindItem, ItemID: row.ItemID, Amount: 1})
	}
	if err := f.checkLines(ctx, q, revision, lines); err != nil {
		return err
	}
	gift, found, err := f.Gifts.GiftTxAtRevision(ctx, q, revision, d.CollectionGiftID)
	if err != nil {
		return err
	}
	if !found {
		return appevents.ErrCatalogueMissing
	}
	return f.checkLines(ctx, q, revision, gift)
}

func (f *Fishing) checkLines(ctx context.Context, q tx.Queryer, revision string, lines []events.RewardLine) error {
	if err := f.Catalogue.CheckRewardsTxAtRevision(ctx, q, revision, lines); err != nil {
		if errors.Is(err, economy.ErrUnknownResource) {
			return appevents.ErrCatalogueMissing
		}
		return err
	}
	return nil
}

// SettleMinigameTx settles nothing: every reward grants at the action.
func (f *Fishing) SettleMinigameTx(ctx context.Context, t tx.Tx, occurrence events.Occurrence, at time.Time) error {
	if f == nil || f.ActivityID != d.ActivityFishingID || t == nil || occurrence.ID <= 0 || at.IsZero() || occurrence.ActivityID != f.ActivityID {
		return appevents.ErrUnavailable
	}
	return nil
}

// PurgeMinigameTx deletes nothing: the state and catch rows are claims.
func (f *Fishing) PurgeMinigameTx(context.Context, tx.Tx, time.Time, int) (int64, error) {
	return 0, nil
}

// Module is 1226's EA-17 registration.
func Module(child *Fishing) appevents.Module {
	return appevents.Module{ActivityID: d.ActivityFishingID, Archetype: events.ArchetypeMinigame, Minigame: child, Catalogue: child}
}

var (
	_ appevents.MinigameChild = (*Fishing)(nil)
)
