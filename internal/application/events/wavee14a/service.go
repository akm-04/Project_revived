// Package wavee14a applies event 1199, Eternal Night (Polar Night), MIDs
// 2880-2894 and 2896, on the shared event foundation. Per-player map, gacha and
// boss state are JSON claim rows; the boss damage board reuses the shared
// period-scoped aggregate rows, so the wave adds no migration.
package wavee14a

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	appevents "gxb.local/backend/v2/internal/application/events"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/application/playerdirectory"
	"gxb.local/backend/v2/internal/domain/economy"
	"gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/wavee14a"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

const (
	mapStartAction   = "polar-night-map-start"
	mapStartSchema   = "gxb.events.wavee14a.map_start.v1"
	mapResultAction  = "polar-night-map-result"
	mapResultSchema  = "gxb.events.wavee14a.map_result.v1"
	sweepAction      = "polar-night-sweep"
	sweepSchema      = "gxb.events.wavee14a.sweep.v1"
	starAwardAction  = "polar-night-star-award"
	starAwardSchema  = "gxb.events.wavee14a.star_award.v1"
	firstEnterAction = "polar-night-first-enter"
	firstEnterSchema = "gxb.events.wavee14a.first_enter.v1"
	lightDrawAction  = "polar-night-light-draw"
	lightDrawSchema  = "gxb.events.wavee14a.light_draw.v1"
	nextPoolAction   = "polar-night-next-pool"
	nextPoolSchema   = "gxb.events.wavee14a.next_pool.v1"
	darkBuyAction    = "polar-night-dark-buy"
	darkBuySchema    = "gxb.events.wavee14a.dark_buy.v1"
	darkDrawAction   = "polar-night-dark-draw"
	darkDrawSchema   = "gxb.events.wavee14a.dark_draw.v1"
	darkExtraAction  = "polar-night-dark-extra"
	darkExtraSchema  = "gxb.events.wavee14a.dark_extra.v1"
	bossStartAction  = "polar-night-boss-start"
	bossStartSchema  = "gxb.events.wavee14a.boss_start.v1"
	bossResultAction = "polar-night-boss-result"
	bossResultSchema = "gxb.events.wavee14a.boss_result.v1"
	bossAwardAction  = "polar-night-boss-award"
	bossAwardSchema  = "gxb.events.wavee14a.boss_award.v1"

	// fightExistCode is battleConst.errorIdFightExist, the code the boss result
	// callback accepts as a success without a reward.
	fightExistCode int64 = 30005
)

// Claims is the shared claim-ledger surface the child needs.
type Claims interface {
	ClaimTx(context.Context, tx.Queryer, int64, int64, int64, string) (*appevents.Claim, error)
	InsertClaimTx(context.Context, tx.Tx, appevents.Claim) (appevents.Claim, bool, error)
	UpdateClaimReplyTx(context.Context, tx.Tx, appevents.Claim, json.RawMessage) error
}

// Board reads the occurrence-level damage aggregates of the shared ledger.
type Board interface {
	WaveE13AHurtOfTx(context.Context, tx.Queryer, int64, string, identity.PlayerID) (int64, error)
	WaveE13AHurtRankTx(context.Context, tx.Queryer, int64, string, int) ([]appevents.RankEntry, error)
	WaveE13APlayerRankTx(context.Context, tx.Queryer, int64, string, identity.PlayerID) (int64, error)
}

// Occurrences reads the running occurrence of one compiled activity.
type Occurrences interface {
	ActiveOccurrenceTx(context.Context, tx.Queryer, int64, int64, time.Time) (*events.Occurrence, error)
}

// Profiles reads the canonical player directory cards of the rank rows.
type Profiles interface {
	ProfilesTx(context.Context, tx.Queryer, []identity.PlayerID) (map[identity.PlayerID]playerdirectory.Profile, error)
}

// Costs debits pool coins, gacha coins, tickets and crystals through i5.
type Costs interface {
	DebitMaterialCostTx(context.Context, tx.Tx, identity.PlayerID, appi5.MaterialCost, operation.Context) (appi5.MaterialDebitResult, error)
}

// Catalogue proves the pinned content revision carries every reward line.
type Catalogue interface {
	CheckRewardsTxAtRevision(context.Context, tx.Queryer, string, []events.RewardLine) error
}

// Energy debits the campaign's energy cost.
type Energy interface {
	DebitTemporalTx(context.Context, tx.Tx, identity.PlayerID, string, int64, operation.Context) (economy.TemporalState, error)
}

// Clock reads PostgreSQL authoritative time for the read-only routes.
type Clock interface {
	Now(context.Context) (time.Time, error)
}

// Request shapes of the stock MIDs.

type MapStartRequest struct {
	CampaignID int64
	Formation  []int64
	PetID      int64
}

type MapResultRequest struct {
	CampaignID int64
	Star       int64
	Formation  []int64
	PetID      int64
}

type SweepRequest struct {
	CampaignID int64
	Count      int64
}

type StarAwardRequest struct {
	Mode int64
	Tier int64
}

type LightDrawRequest struct {
	Times int64
}

type DarkBuyRequest struct {
	Times int64
}

type DarkDrawRequest struct {
	Times int64
	SubID int64
}

type DarkExtraRequest struct {
	SubID int64
}

type BossStartRequest struct {
	Formation []int64
	PetID     int64
}

type BossResultRequest struct {
	Star      int64
	Damage    int64
	Formation []int64
	PetID     int64
}

type BossAwardRequest struct {
	Index int64
}

// Child is event 1199's application surface. Mutations is a pointer so the
// composition root attaches the shared runner after the module list exists.
type Child struct {
	Claims       Claims
	Board        Board
	Occurrences  Occurrences
	Profiles     Profiles
	Costs        Costs
	Energy       Energy
	Catalogue    Catalogue
	Entitlements appevents.Entitlements
	Clock        Clock
	Reads        tx.Runner
	Mutations    *appevents.MutationRunner
}

func (c *Child) ready() bool {
	return c != nil && c.Claims != nil && c.Board != nil && c.Occurrences != nil &&
		c.Profiles != nil && c.Costs != nil && c.Energy != nil && c.Entitlements.Claims != nil &&
		c.Entitlements.Grant.Grants != nil && c.Mutations != nil && c.Reads.DB != nil
}

func (c *Child) readReady() bool {
	return c != nil && c.Claims != nil && c.Board != nil && c.Occurrences != nil &&
		c.Profiles != nil && c.Clock != nil && c.Reads.DB != nil
}

func (c *Child) detailsReady() bool {
	return c != nil && c.Claims != nil
}

// DetailsTx builds the MID 229 details object. Activity1199 reads
// campaign_info.campaign_list from the activity entry itself, so the details
// object carries it and the activity projection lifts it to the row.
func (c *Child) DetailsTx(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, at time.Time) (map[string]any, error) {
	if !c.detailsReady() || q == nil || !playerID.Valid() || occurrence.ID <= 0 || at.IsZero() ||
		occurrence.ActivityID != d.ActivityID {
		return nil, appevents.ErrUnavailable
	}
	state, _, err := c.loadMapState(ctx, q, playerID, occurrence.ID)
	if err != nil {
		return nil, err
	}
	state = state.Normalize()
	return map[string]any{
		"campaign_info": map[string]any{"campaign_list": CampaignList(state)},
	}, nil
}

// SettleMinigameTx settles nothing: every reward grants at its own action.
func (c *Child) SettleMinigameTx(ctx context.Context, t tx.Tx, occurrence events.Occurrence, at time.Time) error {
	if c == nil || t == nil || occurrence.ID <= 0 || at.IsZero() || occurrence.ActivityID != d.ActivityID {
		return appevents.ErrUnavailable
	}
	return nil
}

// PurgeMinigameTx deletes nothing: the state lives in the kept claim ledger.
func (c *Child) PurgeMinigameTx(context.Context, tx.Tx, time.Time, int) (int64, error) {
	return 0, nil
}

// CheckCatalogueTx proves the pinned revision resolves both currencies and
// every item the map, gacha, star, mission and drop tables can grant.
func (c *Child) CheckCatalogueTx(ctx context.Context, q tx.Queryer, activityID int64, revision string) error {
	if c == nil || q == nil || revision == "" || c.Catalogue == nil || activityID != d.ActivityID {
		return appevents.ErrCatalogueMissing
	}
	lines := []events.RewardLine{
		{Kind: events.RewardKindCurrency, ResourceKey: "crystal", Amount: 1},
		{Kind: events.RewardKindCurrency, ResourceKey: "mana", Amount: 1},
	}
	for _, row := range d.PoolRows {
		lines = append(lines, events.RewardLine{Kind: events.RewardKindItem, ItemID: row.ItemID, Amount: 1})
	}
	for _, table := range [][]d.DarkRow{d.DarkPoolOne, d.DarkPoolTwo} {
		for _, row := range table {
			lines = append(lines, events.RewardLine{Kind: events.RewardKindItem, ItemID: row.ItemID, Amount: 1})
		}
	}
	for _, campaign := range d.Campaigns {
		if campaign.FirstNum > 0 {
			lines = append(lines, events.RewardLine{Kind: events.RewardKindItem, ItemID: campaign.FirstItem, Amount: 1})
		}
	}
	for _, tier := range d.StarAwards {
		lines = append(lines, rewardLines(tier.ItemIDs, tier.ItemNums)...)
	}
	for _, mission := range d.Missions {
		lines = append(lines, rewardLines(mission.ItemIDs, mission.ItemNums)...)
	}
	for _, drop := range d.DropRows {
		lines = append(lines, events.RewardLine{Kind: events.RewardKindItem, ItemID: drop.ItemID, Amount: 1})
	}
	for _, reward := range d.DarkExtras {
		lines = append(lines, rewardLines(reward.ItemIDs, reward.ItemNums)...)
	}
	if err := c.Catalogue.CheckRewardsTxAtRevision(ctx, q, revision, lines); err != nil {
		if errors.Is(err, economy.ErrUnknownResource) {
			return appevents.ErrCatalogueMissing
		}
		return err
	}
	return nil
}

// Module registers event 1199 as a MINIGAME child of the shared runtime.
func Module(child *Child) appevents.Module {
	return appevents.Module{ActivityID: d.ActivityID, Archetype: events.ArchetypeMinigame, Details: child, Minigame: child, Catalogue: child}
}

// Info serves MID 2880 POLAR_NIGHT_INFO.
func (c *Child) Info(ctx context.Context, actor identity.ActorContext, op operation.Context) (map[string]any, error) {
	if !c.readReady() || !actor.PlayerID.Valid() || !actor.LogicalServerID.Valid() {
		return nil, appevents.ErrUnavailable
	}
	at, err := c.Clock.Now(ctx)
	if err != nil {
		return nil, err
	}
	var out map[string]any
	_, err = c.Reads.Run(ctx, op, appi5.DefaultProfile(), tx.Options{Isolation: tx.RepeatableRead, ReadOnly: true}, tx.RetryPolicy{MaxAttempts: 1}, nil,
		func(ctx context.Context, scope tx.Scope) error {
			occurrence, err := c.activeOccurrence(ctx, scope.Tx, actor.LogicalServerID, at)
			if err != nil {
				return err
			}
			gacha, _, err := c.loadGachaState(ctx, scope.Tx, actor.PlayerID, occurrence.ID)
			if err != nil {
				return err
			}
			mapState, _, err := c.loadMapState(ctx, scope.Tx, actor.PlayerID, occurrence.ID)
			if err != nil {
				return err
			}
			boss, _, err := c.loadBossState(ctx, scope.Tx, actor.PlayerID, occurrence.ID)
			if err != nil {
				return err
			}
			damage, rank, err := c.bossStanding(ctx, scope.Tx, occurrence.ID, actor.PlayerID)
			if err != nil {
				return err
			}
			out = InfoReply(*occurrence, gacha.Normalize(), rank, damage, boss.AwardFlags(), storyStage(mapState.Normalize()))
			return nil
		})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// CampaignInfo serves MID 2881 POLAR_NIGHT_CAMPAIGH_INFO.
func (c *Child) CampaignInfo(ctx context.Context, actor identity.ActorContext, op operation.Context) (map[string]any, error) {
	if !c.readReady() || !actor.PlayerID.Valid() || !actor.LogicalServerID.Valid() {
		return nil, appevents.ErrUnavailable
	}
	at, err := c.Clock.Now(ctx)
	if err != nil {
		return nil, err
	}
	var out map[string]any
	_, err = c.Reads.Run(ctx, op, appi5.DefaultProfile(), tx.Options{Isolation: tx.RepeatableRead, ReadOnly: true}, tx.RetryPolicy{MaxAttempts: 1}, nil,
		func(ctx context.Context, scope tx.Scope) error {
			occurrence, err := c.activeOccurrence(ctx, scope.Tx, actor.LogicalServerID, at)
			if err != nil {
				return err
			}
			state, _, err := c.loadMapState(ctx, scope.Tx, actor.PlayerID, occurrence.ID)
			if err != nil {
				return err
			}
			out = CampaignInfoReply(state.Normalize())
			return nil
		})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// BossRank serves MID 2892 POLAR_NIGHT_BOSS_RANK.
func (c *Child) BossRank(ctx context.Context, actor identity.ActorContext, op operation.Context) (map[string]any, error) {
	if !c.readReady() || !actor.PlayerID.Valid() || !actor.LogicalServerID.Valid() {
		return nil, appevents.ErrUnavailable
	}
	at, err := c.Clock.Now(ctx)
	if err != nil {
		return nil, err
	}
	var out map[string]any
	_, err = c.Reads.Run(ctx, op, appi5.DefaultProfile(), tx.Options{Isolation: tx.RepeatableRead, ReadOnly: true}, tx.RetryPolicy{MaxAttempts: 1}, nil,
		func(ctx context.Context, scope tx.Scope) error {
			occurrence, err := c.activeOccurrence(ctx, scope.Tx, actor.LogicalServerID, at)
			if err != nil {
				return err
			}
			ranks, err := c.Board.WaveE13AHurtRankTx(ctx, scope.Tx, occurrence.ID, d.BossHurtPeriod, d.RankLimit)
			if err != nil {
				return err
			}
			out, err = c.rankReply(ctx, scope.Tx, ranks, int64(actor.LogicalServerID))
			return err
		})
	if err != nil {
		return nil, err
	}
	return out, nil
}

func (c *Child) rankReply(ctx context.Context, q tx.Queryer, ranks []appevents.RankEntry, region int64) (map[string]any, error) {
	players := make([]identity.PlayerID, 0, len(ranks))
	for _, entry := range ranks {
		players = append(players, entry.PlayerID)
	}
	profiles, err := c.Profiles.ProfilesTx(ctx, q, players)
	if err != nil {
		return nil, err
	}
	return BossRankReply(ranks, profiles, region), nil
}

func (c *Child) bossStanding(ctx context.Context, q tx.Queryer, occurrenceID int64, playerID identity.PlayerID) (damage, rank int64, err error) {
	damage, err = c.Board.WaveE13AHurtOfTx(ctx, q, occurrenceID, d.BossHurtPeriod, playerID)
	if err != nil {
		return 0, 0, err
	}
	rank, err = c.Board.WaveE13APlayerRankTx(ctx, q, occurrenceID, d.BossHurtPeriod, playerID)
	if err != nil {
		return 0, 0, err
	}
	return damage, rank, nil
}

// StartMapFight serves MID 2882 POLAR_NIGHT_START_FIGHT.
func (c *Child) StartMapFight(ctx context.Context, actor identity.ActorContext, request MapStartRequest, op operation.Context) (map[string]any, error) {
	if !c.ready() || !actor.PlayerID.Valid() || !actor.LogicalServerID.Valid() {
		return nil, appevents.ErrUnavailable
	}
	if _, found := d.CampaignByID(request.CampaignID); !found {
		return nil, appevents.ErrClaimMalformed
	}
	if err := validateFormation(request.Formation); err != nil {
		return nil, ruleError(err)
	}
	return c.run(ctx, actor, op, mapStartAction, mapStartSchema, mustJSON(request),
		func(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
			if err := requireRunning(scope); err != nil {
				return nil, err
			}
			campaign, _ := d.CampaignByID(request.CampaignID)
			state, stored, err := c.loadMapState(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence.ID)
			if err != nil {
				return nil, err
			}
			state = state.Normalize()
			if !state.Unlocked(campaign) {
				return nil, refused("the prior campaign is not cleared")
			}
			state.FightingCampaign = campaign.ID
			if err := c.saveMapState(ctx, scope, state, stored); err != nil {
				return nil, err
			}
			return json.RawMessage(`{}`), nil
		})
}

// MapFightResult serves MID 2883 POLAR_NIGHT_FIGHT_RESULT. A result without an
// open attempt answers an empty items array and grants nothing.
func (c *Child) MapFightResult(ctx context.Context, actor identity.ActorContext, request MapResultRequest, op operation.Context) (map[string]any, error) {
	if !c.ready() || !actor.PlayerID.Valid() || !actor.LogicalServerID.Valid() {
		return nil, appevents.ErrUnavailable
	}
	if _, found := d.CampaignByID(request.CampaignID); !found {
		return nil, appevents.ErrClaimMalformed
	}
	if request.Star < 0 || request.Star > d.MaxStar {
		return nil, appevents.ErrClaimMalformed
	}
	if err := validateFormation(request.Formation); err != nil {
		return nil, ruleError(err)
	}
	return c.run(ctx, actor, op, mapResultAction, mapResultSchema, mustJSON(request),
		func(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
			if err := requireRunning(scope); err != nil {
				return nil, err
			}
			return c.mapResultBody(ctx, scope, request)
		})
}

func (c *Child) mapResultBody(ctx context.Context, scope appevents.MutationScope, request MapResultRequest) (json.RawMessage, error) {
	campaign, _ := d.CampaignByID(request.CampaignID)
	state, stored, err := c.loadMapState(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence.ID)
	if err != nil {
		return nil, err
	}
	state = state.Normalize()
	if state.FightingCampaign != campaign.ID {
		return json.Marshal(EmptyItems())
	}
	energyCost := campaign.LoseCost
	if request.Star > 0 {
		energyCost = campaign.WinCost
	}
	if err := c.debitEnergy(ctx, scope, energyCost); err != nil {
		return nil, err
	}
	next, firstClear := state.Improve(campaign, request.Star)
	next.FightingCampaign = 0
	lines := make([]events.RewardLine, 0, 8)
	if request.Star > 0 {
		if firstClear && campaign.FirstNum > 0 {
			lines = append(lines, events.RewardLine{Kind: events.RewardKindItem, ItemID: campaign.FirstItem, Amount: campaign.FirstNum})
		}
		if campaign.Mana > 0 {
			lines = append(lines, events.RewardLine{Kind: events.RewardKindCurrency, ResourceKey: "mana", Amount: campaign.Mana})
		}
		lines = append(lines, c.rollCampaignDrops(campaign, scope, 0)...)
	}
	if err := c.saveMapState(ctx, scope, next, stored); err != nil {
		return nil, err
	}
	items := map[string]any{"items": []any{}}
	if len(lines) > 0 {
		awards, err := c.grant(ctx, scope, lines, "map")
		if err != nil {
			return nil, err
		}
		items = MapResultReply(awardsToItems(awards))
	}
	return json.Marshal(items)
}

// Sweep serves MID 2884 POLAR_NIGHT_SWEEP. Only a three-star hard campaign may
// be swept, as AllNightMapDetailWindow.lua shows its sweep panel.
func (c *Child) Sweep(ctx context.Context, actor identity.ActorContext, request SweepRequest, op operation.Context) (map[string]any, error) {
	if !c.ready() || !actor.PlayerID.Valid() || !actor.LogicalServerID.Valid() {
		return nil, appevents.ErrUnavailable
	}
	campaign, found := d.CampaignByID(request.CampaignID)
	if !found || campaign.Type != 2 {
		return nil, appevents.ErrClaimMalformed
	}
	if request.Count < 1 || request.Count > 10 {
		return nil, appevents.ErrClaimMalformed
	}
	return c.run(ctx, actor, op, sweepAction, sweepSchema, mustJSON(request),
		func(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
			if err := requireRunning(scope); err != nil {
				return nil, err
			}
			state, _, err := c.loadMapState(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence.ID)
			if err != nil {
				return nil, err
			}
			if state.Normalize().StarOf(campaign.ID) < d.MaxStar {
				return nil, refused("the campaign is not three-star cleared")
			}
			if _, err := c.Costs.DebitMaterialCostTx(ctx, scope.Tx, scope.Actor.PlayerID,
				appi5.MaterialCost{Stacks: []appi5.StackMaterialCost{{ItemID: d.SweepItemID, Amount: request.Count}}}, scope.GrantOperation); err != nil {
				return nil, err
			}
			if err := c.debitEnergy(ctx, scope, campaign.WinCost*request.Count); err != nil {
				return nil, err
			}
			rows := make([][]map[string]any, 0, request.Count)
			lines := make([]events.RewardLine, 0, request.Count*4)
			for index := int64(0); index < request.Count; index++ {
				row := make([]map[string]any, 0, 2)
				if campaign.Mana > 0 {
					lines = append(lines, events.RewardLine{Kind: events.RewardKindCurrency, ResourceKey: "mana", Amount: campaign.Mana})
				}
				for _, drop := range c.rollCampaignDrops(campaign, scope, index) {
					lines = append(lines, drop)
					row = append(row, map[string]any{"item_id": drop.ItemID, "item_num": drop.Amount})
				}
				rows = append(rows, row)
			}
			if len(lines) > 0 {
				if _, err := c.grant(ctx, scope, lines, "sweep"); err != nil {
					return nil, err
				}
			}
			return json.Marshal(SweepReply(rows, campaign))
		})
}

// StarAwards serves MID 2885 POLAR_NIGHT_STAR_AWARDS.
func (c *Child) StarAwards(ctx context.Context, actor identity.ActorContext, request StarAwardRequest, op operation.Context) (map[string]any, error) {
	if !c.ready() || !actor.PlayerID.Valid() || !actor.LogicalServerID.Valid() {
		return nil, appevents.ErrUnavailable
	}
	if request.Tier < 1 || request.Tier > d.StarTiers || (request.Mode != 0 && request.Mode != 1) {
		return nil, appevents.ErrClaimMalformed
	}
	return c.run(ctx, actor, op, starAwardAction, starAwardSchema, mustJSON(request),
		func(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
			if err := requireAwardable(scope); err != nil {
				return nil, err
			}
			state, stored, err := c.loadMapState(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence.ID)
			if err != nil {
				return nil, err
			}
			next, tier, err := state.Normalize().ClaimStarAward(request.Tier)
			if err != nil {
				return nil, ruleError(err)
			}
			if err := c.saveMapState(ctx, scope, next, stored); err != nil {
				return nil, err
			}
			awards := []map[string]any{}
			lines := rewardLines(tier.ItemIDs, tier.ItemNums)
			if len(lines) > 0 {
				awards, err = c.grant(ctx, scope, lines, "star-award")
				if err != nil {
					return nil, err
				}
			}
			return json.Marshal(StarAwardReply(awards, next.StarAwardFlags()))
		})
}

// FirstEnter serves MID 2886 POLAR_NIGHT_FIRST_ENTER.
func (c *Child) FirstEnter(ctx context.Context, actor identity.ActorContext, op operation.Context) (map[string]any, error) {
	if !c.ready() || !actor.PlayerID.Valid() || !actor.LogicalServerID.Valid() {
		return nil, appevents.ErrUnavailable
	}
	return c.run(ctx, actor, op, firstEnterAction, firstEnterSchema, json.RawMessage(`{}`),
		func(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
			if err := requireRunning(scope); err != nil {
				return nil, err
			}
			state, stored, err := c.loadMapState(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence.ID)
			if err != nil {
				return nil, err
			}
			state = state.Normalize()
			state.FirstEnter = 1
			if err := c.saveMapState(ctx, scope, state, stored); err != nil {
				return nil, err
			}
			return json.RawMessage(`{}`), nil
		})
}

// LightDraw serves MID 2887 POLAR_NIGHT_LIGHT_GACHA_DRAW.
func (c *Child) LightDraw(ctx context.Context, actor identity.ActorContext, request LightDrawRequest, op operation.Context) (map[string]any, error) {
	if !c.ready() || !actor.PlayerID.Valid() || !actor.LogicalServerID.Valid() {
		return nil, appevents.ErrUnavailable
	}
	if !validDrawTimes(request.Times) {
		return nil, appevents.ErrClaimMalformed
	}
	return c.run(ctx, actor, op, lightDrawAction, lightDrawSchema, mustJSON(request),
		func(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
			if err := requireRunning(scope); err != nil {
				return nil, err
			}
			if _, err := c.Costs.DebitMaterialCostTx(ctx, scope.Tx, scope.Actor.PlayerID,
				appi5.MaterialCost{Stacks: []appi5.StackMaterialCost{{ItemID: d.PoolCoinItemID, Amount: d.PoolCostPerDraw * request.Times}}}, scope.GrantOperation); err != nil {
				return nil, err
			}
			state, stored, err := c.loadGachaState(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence.ID)
			if err != nil {
				return nil, err
			}
			operationContext := scope.TimedOperation.Operation()
			rows, next := state.Normalize().DrawLight(request.Times, func(ordinal int64) uint64 {
				return rollValue(operationContext, "events.wavee14a.light/v1", uint64(ordinal))
			})
			if err := c.saveGachaState(ctx, scope, next, stored); err != nil {
				return nil, err
			}
			awards := make([]map[string]any, 0, len(rows))
			lines := make([]events.RewardLine, 0, len(rows))
			for _, row := range rows {
				awards = append(awards, LightAward(row.ItemID, row.Num))
				lines = append(lines, events.RewardLine{Kind: events.RewardKindItem, ItemID: row.ItemID, Amount: row.Num})
			}
			if len(lines) > 0 {
				if _, err := c.grant(ctx, scope, lines, "light"); err != nil {
					return nil, err
				}
			}
			return json.Marshal(LightDrawReply(awards, next))
		})
}

// LightNextPool serves MID 2888 POLAR_NIGHT_LIGHT_GACHA_NEXT_POOL.
func (c *Child) LightNextPool(ctx context.Context, actor identity.ActorContext, op operation.Context) (map[string]any, error) {
	if !c.ready() || !actor.PlayerID.Valid() || !actor.LogicalServerID.Valid() {
		return nil, appevents.ErrUnavailable
	}
	return c.run(ctx, actor, op, nextPoolAction, nextPoolSchema, json.RawMessage(`{}`),
		func(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
			if err := requireRunning(scope); err != nil {
				return nil, err
			}
			state, stored, err := c.loadGachaState(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence.ID)
			if err != nil {
				return nil, err
			}
			next, err := state.Normalize().NextPool()
			if err != nil {
				return nil, ruleError(err)
			}
			if err := c.saveGachaState(ctx, scope, next, stored); err != nil {
				return nil, err
			}
			return json.Marshal(NextPoolReply(next))
		})
}

// DarkBuy serves MID 2889 POLAR_NIGHT_DARK_GACHA_BUY.
func (c *Child) DarkBuy(ctx context.Context, actor identity.ActorContext, request DarkBuyRequest, op operation.Context) (map[string]any, error) {
	if !c.ready() || !actor.PlayerID.Valid() || !actor.LogicalServerID.Valid() {
		return nil, appevents.ErrUnavailable
	}
	if !validDrawTimes(request.Times) {
		return nil, appevents.ErrClaimMalformed
	}
	return c.run(ctx, actor, op, darkBuyAction, darkBuySchema, mustJSON(request),
		func(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
			if err := requireRunning(scope); err != nil {
				return nil, err
			}
			if _, err := c.Costs.DebitMaterialCostTx(ctx, scope.Tx, scope.Actor.PlayerID,
				appi5.MaterialCost{Scalars: []appi5.ScalarMaterialCost{{ResourceKey: "crystal", Amount: d.GachaCostPerCoin * request.Times}}}, scope.GrantOperation); err != nil {
				return nil, err
			}
			awards, err := c.grant(ctx, scope, []events.RewardLine{
				{Kind: events.RewardKindItem, ItemID: d.GachaCoinItemID, Amount: request.Times},
			}, "dark-buy")
			if err != nil {
				return nil, err
			}
			return json.Marshal(map[string]any{"awards": awards})
		})
}

// DarkDraw serves MID 2890 POLAR_NIGHT_DARK_GACHA_DRAW.
func (c *Child) DarkDraw(ctx context.Context, actor identity.ActorContext, request DarkDrawRequest, op operation.Context) (map[string]any, error) {
	if !c.ready() || !actor.PlayerID.Valid() || !actor.LogicalServerID.Valid() {
		return nil, appevents.ErrUnavailable
	}
	if !validDrawTimes(request.Times) || (request.SubID != 1 && request.SubID != 2) {
		return nil, appevents.ErrClaimMalformed
	}
	return c.run(ctx, actor, op, darkDrawAction, darkDrawSchema, mustJSON(request),
		func(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
			if err := requireRunning(scope); err != nil {
				return nil, err
			}
			if _, err := c.Costs.DebitMaterialCostTx(ctx, scope.Tx, scope.Actor.PlayerID,
				appi5.MaterialCost{Stacks: []appi5.StackMaterialCost{{ItemID: d.GachaCoinItemID, Amount: request.Times}}}, scope.GrantOperation); err != nil {
				return nil, err
			}
			state, stored, err := c.loadGachaState(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence.ID)
			if err != nil {
				return nil, err
			}
			operationContext := scope.TimedOperation.Operation()
			rows, next, err := state.Normalize().DrawDark(request.SubID, request.Times, func(ordinal int64) uint64 {
				return rollValue(operationContext, "events.wavee14a.dark/v1", uint64(ordinal))
			})
			if err != nil {
				return nil, ruleError(err)
			}
			if err := c.saveGachaState(ctx, scope, next, stored); err != nil {
				return nil, err
			}
			awards := make([]map[string]any, 0, len(rows))
			lines := make([]events.RewardLine, 0, len(rows))
			for _, row := range rows {
				awards = append(awards, LightAward(row.ItemID, row.Num))
				lines = append(lines, events.RewardLine{Kind: events.RewardKindItem, ItemID: row.ItemID, Amount: row.Num})
			}
			if _, err := c.grant(ctx, scope, lines, "dark"); err != nil {
				return nil, err
			}
			return json.Marshal(DarkDrawReply(awards, next.AwardTimes))
		})
}

// DarkExtra serves MID 2891 POLAR_NIGHT_DARK_GACHA_GET_EXTRA. Each completed
// pity cycle spends its thirty award_times.
func (c *Child) DarkExtra(ctx context.Context, actor identity.ActorContext, request DarkExtraRequest, op operation.Context) (map[string]any, error) {
	if !c.ready() || !actor.PlayerID.Valid() || !actor.LogicalServerID.Valid() {
		return nil, appevents.ErrUnavailable
	}
	if request.SubID != 1 && request.SubID != 2 {
		return nil, appevents.ErrClaimMalformed
	}
	return c.run(ctx, actor, op, darkExtraAction, darkExtraSchema, mustJSON(request),
		func(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
			if err := requireAwardable(scope); err != nil {
				return nil, err
			}
			state, stored, err := c.loadGachaState(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence.ID)
			if err != nil {
				return nil, err
			}
			state = state.Normalize()
			if state.AwardTimes < d.GachaPity {
				return nil, refused("the pity counter is not full")
			}
			reward, found := d.DarkExtras[request.SubID]
			if !found {
				return nil, appevents.ErrUnavailable
			}
			awards, err := c.grant(ctx, scope, rewardLines(reward.ItemIDs, reward.ItemNums), "dark-extra")
			if err != nil {
				return nil, err
			}
			if len(awards) == 0 {
				awards = []map[string]any{}
			}
			state.AwardTimes -= d.GachaPity
			if err := c.saveGachaState(ctx, scope, state, stored); err != nil {
				return nil, err
			}
			return json.Marshal(ExtraReply(awards, state.AwardTimes))
		})
}

// BossStart serves MID 2893 POLAR_NIGHT_BOSS_START_FIGHT.
func (c *Child) BossStart(ctx context.Context, actor identity.ActorContext, request BossStartRequest, op operation.Context) (map[string]any, error) {
	if !c.ready() || !actor.PlayerID.Valid() || !actor.LogicalServerID.Valid() {
		return nil, appevents.ErrUnavailable
	}
	if err := validateFormation(request.Formation); err != nil {
		return nil, ruleError(err)
	}
	return c.run(ctx, actor, op, bossStartAction, bossStartSchema, mustJSON(request),
		func(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
			if err := requireRunning(scope); err != nil {
				return nil, err
			}
			state, stored, err := c.loadBossState(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence.ID)
			if err != nil {
				return nil, err
			}
			state = state.Normalize()
			if state.Fighting == 1 {
				return nil, refused("an attempt is already open")
			}
			if _, err := c.Costs.DebitMaterialCostTx(ctx, scope.Tx, scope.Actor.PlayerID,
				appi5.MaterialCost{Stacks: []appi5.StackMaterialCost{{ItemID: d.BossTicketItemID, Amount: 1}}}, scope.GrantOperation); err != nil {
				return nil, err
			}
			state.Fighting = 1
			if err := c.saveBossState(ctx, scope, state, stored); err != nil {
				return nil, err
			}
			return json.RawMessage(`{}`), nil
		})
}

// BossResult serves MID 2894 POLAR_NIGHT_BOSS_FIGHT_RESULT. A fresh call with
// no open attempt answers the stock 30005 fight-exist body, which the client's
// callback accepts as a success, without a second grant.
func (c *Child) BossResult(ctx context.Context, actor identity.ActorContext, request BossResultRequest, op operation.Context) (map[string]any, error) {
	if !c.ready() || !actor.PlayerID.Valid() || !actor.LogicalServerID.Valid() {
		return nil, appevents.ErrUnavailable
	}
	if request.Star < 0 || request.Star > 1 || request.Damage < 0 {
		return nil, appevents.ErrClaimMalformed
	}
	if err := validateFormation(request.Formation); err != nil {
		return nil, ruleError(err)
	}
	return c.run(ctx, actor, op, bossResultAction, bossResultSchema, mustJSON(request),
		func(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
			if err := requireRunning(scope); err != nil {
				return nil, err
			}
			return c.bossResultBody(ctx, scope, request)
		})
}

func (c *Child) bossResultBody(ctx context.Context, scope appevents.MutationScope, request BossResultRequest) (json.RawMessage, error) {
	state, stored, err := c.loadBossState(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence.ID)
	if err != nil {
		return nil, err
	}
	state = state.Normalize()
	if state.Fighting != 1 {
		damage, rank, err := c.bossStanding(ctx, scope.Tx, scope.Occurrence.ID, scope.Actor.PlayerID)
		if err != nil {
			return nil, err
		}
		pre, err := c.preNPC(ctx, scope.Tx, scope.Occurrence.ID, scope.Actor.PlayerID, int64(scope.Actor.LogicalServerID))
		if err != nil {
			return nil, err
		}
		return json.Marshal(BossResultReply(rank, damage, pre, []map[string]any{}, fightExistCode))
	}
	accepted := d.ClampBossDamage(request.Damage)
	state.Fighting = 0
	previous, err := c.Board.WaveE13AHurtOfTx(ctx, scope.Tx, scope.Occurrence.ID, d.BossHurtPeriod, scope.Actor.PlayerID)
	if err != nil {
		return nil, err
	}
	total := previous + accepted
	if accepted > 0 {
		if _, _, err := c.Claims.InsertClaimTx(ctx, scope.Tx, appevents.Claim{
			PlayerID: int64(scope.Actor.PlayerID), OccurrenceID: scope.Occurrence.ID, Tier: total,
			Period: d.BossHurtPeriod, Choice: 1, ClaimedAt: scope.TimedOperation.DecisionAt().UTC(),
			GrantReceipt: fmt.Sprintf("events:e14a:%d:%d:boss-hurt:%d", scope.Occurrence.ID, int64(scope.Actor.PlayerID), total),
			AwardBody:    json.RawMessage(`{}`), PayloadVersion: 1,
		}); err != nil {
			return nil, err
		}
	}
	if err := c.saveBossState(ctx, scope, state, stored); err != nil {
		return nil, err
	}
	rank, err := c.Board.WaveE13APlayerRankTx(ctx, scope.Tx, scope.Occurrence.ID, d.BossHurtPeriod, scope.Actor.PlayerID)
	if err != nil {
		return nil, err
	}
	pre, err := c.preNPC(ctx, scope.Tx, scope.Occurrence.ID, scope.Actor.PlayerID, int64(scope.Actor.LogicalServerID))
	if err != nil {
		return nil, err
	}
	return json.Marshal(BossResultReply(rank, total, pre, []map[string]any{}, 0))
}

// BossGetAward serves MID 2896 POLAR_NIGHT_BOSS_GET_AWARD.
func (c *Child) BossGetAward(ctx context.Context, actor identity.ActorContext, request BossAwardRequest, op operation.Context) (map[string]any, error) {
	if !c.ready() || !actor.PlayerID.Valid() || !actor.LogicalServerID.Valid() {
		return nil, appevents.ErrUnavailable
	}
	if _, found := d.MissionByIndex(request.Index); !found {
		return nil, appevents.ErrClaimMalformed
	}
	return c.run(ctx, actor, op, bossAwardAction, bossAwardSchema, mustJSON(request),
		func(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
			if err := requireAwardable(scope); err != nil {
				return nil, err
			}
			state, stored, err := c.loadBossState(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence.ID)
			if err != nil {
				return nil, err
			}
			damage, err := c.Board.WaveE13AHurtOfTx(ctx, scope.Tx, scope.Occurrence.ID, d.BossHurtPeriod, scope.Actor.PlayerID)
			if err != nil {
				return nil, err
			}
			next, mission, err := state.Normalize().ClaimAward(request.Index, damage)
			if err != nil {
				return nil, ruleError(err)
			}
			if err := c.saveBossState(ctx, scope, next, stored); err != nil {
				return nil, err
			}
			awards, err := c.grant(ctx, scope, rewardLines(mission.ItemIDs, mission.ItemNums), "boss-award")
			if err != nil {
				return nil, err
			}
			return json.Marshal(AwardReply(awards))
		})
}

func (c *Child) preNPC(ctx context.Context, q tx.Queryer, occurrenceID int64, viewer identity.PlayerID, region int64) (map[string]any, error) {
	ranks, err := c.Board.WaveE13AHurtRankTx(ctx, q, occurrenceID, d.BossHurtPeriod, d.RankLimit)
	if err != nil {
		return nil, err
	}
	position := -1
	for index, entry := range ranks {
		if entry.PlayerID == viewer {
			position = index
			break
		}
	}
	if position <= 0 {
		return EmptyPreNPC(), nil
	}
	ahead := ranks[position-1]
	profiles, err := c.Profiles.ProfilesTx(ctx, q, []identity.PlayerID{ahead.PlayerID})
	if err != nil {
		return nil, err
	}
	return PreNPC(profiles[ahead.PlayerID], ahead.Rank, ahead.Score, region), nil
}

func (c *Child) rollCampaignDrops(campaign d.Campaign, scope appevents.MutationScope, batchIndex int64) []events.RewardLine {
	if campaign.Dropbox == 0 {
		return nil
	}
	operationContext := scope.TimedOperation.Operation()
	rows := d.DropRowsFor(campaign.Dropbox)
	lines := make([]events.RewardLine, 0, len(rows))
	for index, row := range rows {
		// shortcut: campaign_dropbox increase_rate is above 10000 for later hard
		// stages, so every rate at or above 10000 is one guaranteed drop; the
		// extra quantity the client never shows is not stated by the source.
		rate := row.Rate
		if rate > 10000 {
			rate = 10000
		}
		if rate <= 0 {
			continue
		}
		value := rollValue(operationContext, "events.wavee14a.campaign.drop/v1", uint64(batchIndex)*1024+uint64(index)) % 10000
		if int64(value) >= rate {
			continue
		}
		lines = append(lines, events.RewardLine{Kind: events.RewardKindItem, ItemID: row.ItemID, Amount: 1})
	}
	return lines
}

func (c *Child) grant(ctx context.Context, scope appevents.MutationScope, lines []events.RewardLine, label string) ([]map[string]any, error) {
	if len(lines) == 0 {
		return []map[string]any{}, nil
	}
	businessKey := fmt.Sprintf("events:e14a:%d:%d:%s:%s", scope.Occurrence.ID, int64(scope.Actor.PlayerID), label, scope.TimedOperation.Operation().ID.String())
	return c.Entitlements.Grant.GrantLines(ctx, scope.Tx, scope.Actor, scope.GrantOperation, &scope.Occurrence, lines, scope.ContentRevision, businessKey)
}

func (c *Child) debitEnergy(ctx context.Context, scope appevents.MutationScope, amount int64) error {
	if amount <= 0 {
		return nil
	}
	_, err := c.Energy.DebitTemporalTx(ctx, scope.Tx, scope.Actor.PlayerID, "energy", amount, scope.GrantOperation)
	return err
}

func (c *Child) activeOccurrence(ctx context.Context, q tx.Queryer, server identity.LogicalServerID, at time.Time) (*events.Occurrence, error) {
	occurrence, err := c.Occurrences.ActiveOccurrenceTx(ctx, q, int64(server), d.ActivityID, at)
	if err != nil {
		return nil, err
	}
	if occurrence == nil || !occurrence.Active(at) {
		return nil, refused("the activity is not running")
	}
	return occurrence, nil
}

func (c *Child) run(ctx context.Context, actor identity.ActorContext, op operation.Context, action, schema string, parameters json.RawMessage, body appevents.MutationBody) (map[string]any, error) {
	raw, err := c.Mutations.Run(ctx, actor, op, appevents.MutationRequest{
		ActivityID: d.ActivityID, Action: action, Parameters: parameters, ResultSchema: schema, PolicyVersion: d.PolicyID,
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

func (c *Child) loadMapState(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrenceID int64) (d.MapState, *appevents.Claim, error) {
	claim, body, err := c.loadState(ctx, q, playerID, occurrenceID, d.MapStatePeriod)
	if err != nil {
		return d.MapState{}, nil, err
	}
	if body == nil {
		return d.NewMapState(), nil, nil
	}
	var state d.MapState
	if err := json.Unmarshal(body, &state); err != nil {
		return d.MapState{}, nil, err
	}
	return state.Normalize(), claim, nil
}

func (c *Child) loadGachaState(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrenceID int64) (d.GachaState, *appevents.Claim, error) {
	claim, body, err := c.loadState(ctx, q, playerID, occurrenceID, d.GachaStatePeriod)
	if err != nil {
		return d.GachaState{}, nil, err
	}
	if body == nil {
		return d.NewGachaState(), nil, nil
	}
	var state d.GachaState
	if err := json.Unmarshal(body, &state); err != nil {
		return d.GachaState{}, nil, err
	}
	return state.Normalize(), claim, nil
}

func (c *Child) loadBossState(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrenceID int64) (d.BossState, *appevents.Claim, error) {
	claim, body, err := c.loadState(ctx, q, playerID, occurrenceID, d.BossStatePeriod)
	if err != nil {
		return d.BossState{}, nil, err
	}
	if body == nil {
		return d.NewBossState(), nil, nil
	}
	var state d.BossState
	if err := json.Unmarshal(body, &state); err != nil {
		return d.BossState{}, nil, err
	}
	return state.Normalize(), claim, nil
}

func (c *Child) loadState(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrenceID int64, period string) (*appevents.Claim, json.RawMessage, error) {
	claim, err := c.Claims.ClaimTx(ctx, q, int64(playerID), occurrenceID, 1, period)
	if err != nil || claim == nil || len(claim.AwardBody) == 0 {
		return claim, nil, err
	}
	return claim, claim.AwardBody, nil
}

func (c *Child) saveMapState(ctx context.Context, scope appevents.MutationScope, state d.MapState, stored *appevents.Claim) error {
	return c.saveState(ctx, scope, d.MapStatePeriod, state.Normalize(), stored)
}

func (c *Child) saveGachaState(ctx context.Context, scope appevents.MutationScope, state d.GachaState, stored *appevents.Claim) error {
	return c.saveState(ctx, scope, d.GachaStatePeriod, state.Normalize(), stored)
}

func (c *Child) saveBossState(ctx context.Context, scope appevents.MutationScope, state d.BossState, stored *appevents.Claim) error {
	return c.saveState(ctx, scope, d.BossStatePeriod, state.Normalize(), stored)
}

func (c *Child) saveState(ctx context.Context, scope appevents.MutationScope, period string, state any, stored *appevents.Claim) error {
	body, err := json.Marshal(state)
	if err != nil {
		return err
	}
	if stored != nil {
		stored.PayloadVersion = 1
		return c.Claims.UpdateClaimReplyTx(ctx, scope.Tx, *stored, body)
	}
	_, _, err = c.Claims.InsertClaimTx(ctx, scope.Tx, appevents.Claim{
		PlayerID: int64(scope.Actor.PlayerID), OccurrenceID: scope.Occurrence.ID, Tier: 1,
		Period: period, Choice: 1, ClaimedAt: scope.TimedOperation.DecisionAt().UTC(),
		GrantReceipt: fmt.Sprintf("events:e14a:%d:%d:%s", scope.Occurrence.ID, int64(scope.Actor.PlayerID), period),
		AwardBody:    body, PayloadVersion: 1,
	})
	return err
}

func requireRunning(scope appevents.MutationScope) error {
	if scope.Occurrence.State(scope.TimedOperation.DecisionAt()) != events.PhaseRunning {
		return refused("the activity is not running")
	}
	return nil
}

func requireAwardable(scope appevents.MutationScope) error {
	phase := scope.Occurrence.State(scope.TimedOperation.DecisionAt())
	if phase != events.PhaseRunning && phase != events.PhaseClaimWindow {
		return refused("the award window is closed")
	}
	return nil
}

func validDrawTimes(times int64) bool {
	return times == d.LightDrawOne || times == d.LightDrawTen
}

func validateFormation(formation []int64) error {
	if len(formation) < 1 || len(formation) > 5 {
		return d.ErrInvalid
	}
	seen := make(map[int64]struct{}, len(formation))
	for _, id := range formation {
		if id <= 0 {
			return d.ErrInvalid
		}
		if _, repeated := seen[id]; repeated {
			return d.ErrInvalid
		}
		seen[id] = struct{}{}
	}
	return nil
}

func rewardLines(ids, nums []int64) []events.RewardLine {
	lines := make([]events.RewardLine, 0, len(ids))
	for index, itemID := range ids {
		if index >= len(nums) || itemID <= 0 || nums[index] <= 0 {
			continue
		}
		lines = append(lines, events.RewardLine{Kind: events.RewardKindItem, ItemID: itemID, Amount: nums[index]})
	}
	return lines
}

func awardsToItems(awards []map[string]any) []map[string]any {
	out := make([]map[string]any, 0, len(awards))
	for _, award := range awards {
		itemID, _ := award["table_id"].(int64)
		itemNum, _ := award["item_num"].(int64)
		if itemID <= 0 || itemNum <= 0 {
			continue
		}
		out = append(out, map[string]any{"item_id": itemID, "item_num": itemNum})
	}
	return out
}

func storyStage(state d.MapState) int64 {
	stage := int64(1)
	for _, campaign := range d.Campaigns {
		if campaign.Type == 1 && state.StarOf(campaign.ID) > 0 {
			stage++
		}
	}
	return stage
}

func rollValue(op operation.Context, label string, ordinal uint64) uint64 {
	derived := op.Derive(label, ordinal)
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
	case errors.Is(err, d.ErrRefused), errors.Is(err, d.ErrPoolIncomplete):
		return fmt.Errorf("%w: %v", appevents.ErrClaimRejected, err)
	default:
		return err
	}
}

func refused(reason string) error {
	return fmt.Errorf("%w: %s", appevents.ErrClaimRejected, reason)
}

var (
	_ appevents.ActivityDetailBuilder = (*Child)(nil)
	_ appevents.MinigameChild         = (*Child)(nil)
)
