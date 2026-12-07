// Package wavee13a applies Wave E13A activities 1038 (Nian Boss) and 1065
// (Thief Boss), MIDs 629-635, on the shared event foundation. The player state,
// the server damage board and the fire count are append-only rows of the shared
// claim ledger, so the wave adds no migration and no occurrence-level table.
package wavee13a

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	appevents "gxb.local/backend/v2/internal/application/events"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/application/playerdirectory"
	"gxb.local/backend/v2/internal/domain/economy"
	"gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/wavee13a"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/domain/modes"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

const (
	buyAction    = "nian-boss-buy-times"
	buySchema    = "gxb.events.wavee13a.buy_times.v1"
	startAction  = "nian-boss-start-fight"
	startSchema  = "gxb.events.wavee13a.start_fight.v1"
	resultAction = "nian-boss-fight-result"
	resultSchema = "gxb.events.wavee13a.fight_result.v1"
	sweepAction  = "nian-boss-sweep"
	sweepSchema  = "gxb.events.wavee13a.sweep.v1"
	fireAction   = "nian-boss-fire"
	fireSchema   = "gxb.events.wavee13a.fire.v1"
)

// Claims is the shared claim-ledger surface the child needs.
type Claims interface {
	ClaimTx(context.Context, tx.Queryer, int64, int64, int64, string) (*appevents.Claim, error)
	InsertClaimTx(context.Context, tx.Tx, appevents.Claim) (appevents.Claim, bool, error)
	UpdateClaimReplyTx(context.Context, tx.Tx, appevents.Claim, json.RawMessage) error
}

// Board reads the occurrence-level aggregates and rank rows the claim ledger
// holds.
type Board interface {
	WaveE13AFireCountTx(context.Context, tx.Queryer, int64, string) (int64, error)
	WaveE13AHurtOfTx(context.Context, tx.Queryer, int64, string, identity.PlayerID) (int64, error)
	WaveE13AHurtTotalTx(context.Context, tx.Queryer, int64, string) (int64, error)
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

// Guilds reads the typed guild identity for the 635 rows.
type Guilds interface {
	GuildNamesTx(context.Context, tx.Queryer, identity.LogicalServerID, []identity.PlayerID) (map[identity.PlayerID]string, error)
}

// Costs debits the firecracker and the purchase price through i5.
type Costs interface {
	DebitMaterialCostTx(context.Context, tx.Tx, identity.PlayerID, appi5.MaterialCost, operation.Context) (appi5.MaterialDebitResult, error)
}

// Clock reads PostgreSQL authoritative time for the read-only routes.
type Clock interface {
	Now(context.Context) (time.Time, error)
}

// Catalogue proves the pinned content revision carries every reward line.
type Catalogue interface {
	CheckRewardsTxAtRevision(context.Context, tx.Queryer, string, []events.RewardLine) error
}

// Child is both activities' application surface. Mutations is a pointer so the
// composition root attaches the shared runner after the module list exists.
type Child struct {
	Claims       Claims
	Board        Board
	Occurrences  Occurrences
	Profiles     Profiles
	Guilds       Guilds
	Costs        Costs
	Privileges   appi5.PrivilegeSnapshotProvider
	Catalogue    Catalogue
	Entitlements appevents.Entitlements
	Clock        Clock
	Reads        tx.Runner
	Mutations    *appevents.MutationRunner
}

// Request shapes of the stock MIDs.

type StartRequest struct {
	CampaignID int64
	Formation  []int64
}

type ResultRequest struct {
	CampaignID int64
	Damage     int64
	Formation  []int64
}

type Response struct {
	Body      map[string]any
	Duplicate bool
}

func (c *Child) ready() bool {
	return c != nil && c.Claims != nil && c.Board != nil && c.Occurrences != nil && c.Profiles != nil &&
		c.Guilds != nil && c.Costs != nil && c.Privileges != nil && c.Entitlements.Claims != nil &&
		c.Entitlements.Grant.Grants != nil && c.Mutations != nil && c.Reads.DB != nil
}

func (c *Child) readReady() bool {
	return c != nil && c.Claims != nil && c.Board != nil && c.Occurrences != nil && c.Profiles != nil &&
		c.Guilds != nil && c.Clock != nil && c.Reads.DB != nil
}

// CheckCatalogueTx proves the pinned revision resolves both currencies and
// every item of the activity's rank reward table, the only grants the wave
// makes.
func (c *Child) CheckCatalogueTx(ctx context.Context, q tx.Queryer, activityID int64, revision string) error {
	if c == nil || q == nil || revision == "" || c.Catalogue == nil {
		return appevents.ErrCatalogueMissing
	}
	rewards := d.NianRewards
	if activityID == d.ActivityThiefBossID {
		rewards = d.ThiefRewards
	} else if activityID != d.ActivityNianBossID {
		return appevents.ErrCatalogueMissing
	}
	lines := []events.RewardLine{
		{Kind: events.RewardKindCurrency, ResourceKey: "crystal", Amount: 1},
		{Kind: events.RewardKindCurrency, ResourceKey: "mana", Amount: 1},
	}
	for _, reward := range rewards {
		for _, itemID := range reward.ItemIDs {
			lines = append(lines, events.RewardLine{Kind: events.RewardKindItem, ItemID: itemID, Amount: 1})
		}
	}
	if err := c.Catalogue.CheckRewardsTxAtRevision(ctx, q, revision, lines); err != nil {
		if errors.Is(err, economy.ErrUnknownResource) {
			return appevents.ErrCatalogueMissing
		}
		return err
	}
	return nil
}

// DetailsTx builds the MID 229 details object. Both stock windows read the
// activity row and their own MID 629 model, never activity details, so the
// object only carries the boss identity for a generic list.
func (c *Child) DetailsTx(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, at time.Time) (map[string]any, error) {
	if q == nil || !playerID.Valid() || occurrence.ID <= 0 || at.IsZero() {
		return nil, appevents.ErrUnavailable
	}
	campaign, found := d.CampaignFor(occurrence.ActivityID)
	if !found {
		return nil, appevents.ErrUnavailable
	}
	return map[string]any{"boss_id": campaign.BossID}, nil
}

// SettleMinigameTx settles nothing: every reward grants at the fight or sweep.
func (c *Child) SettleMinigameTx(ctx context.Context, t tx.Tx, occurrence events.Occurrence, at time.Time) error {
	if c == nil || t == nil || occurrence.ID <= 0 || at.IsZero() {
		return appevents.ErrUnavailable
	}
	if _, found := d.CampaignFor(occurrence.ActivityID); !found {
		return appevents.ErrUnavailable
	}
	return nil
}

// PurgeMinigameTx deletes nothing: the state lives in the kept claim ledger.
func (c *Child) PurgeMinigameTx(context.Context, tx.Tx, time.Time, int) (int64, error) {
	return 0, nil
}

// Module registers one activity id as a MINIGAME child of the shared runtime.
func Module(activityID int64, child *Child) appevents.Module {
	return appevents.Module{ActivityID: activityID, Archetype: events.ArchetypeMinigame, Details: child, Minigame: child, Catalogue: child}
}

// Info serves MID 629: whichever of 1038 and 1065 is running on the player's
// logical server answers from that occurrence.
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
			occurrence, err := c.openOccurrence(ctx, scope.Tx, actor.LogicalServerID, at)
			if err != nil {
				return err
			}
			campaign, _ := d.CampaignFor(occurrence.ActivityID)
			state, _, err := c.loadState(ctx, scope.Tx, actor.PlayerID, occurrence.ID, campaign)
			if err != nil {
				return err
			}
			out, err = c.infoBody(ctx, scope.Tx, occurrence, campaign, actor.PlayerID, state, at)
			return err
		})
	if err != nil {
		return nil, err
	}
	return out, nil
}

func (c *Child) infoBody(ctx context.Context, q tx.Queryer, occurrence *events.Occurrence, campaign d.Campaign, playerID identity.PlayerID, state d.State, at time.Time) (map[string]any, error) {
	state.Reset(campaign, modes.Day(at))
	state = state.Normalize(campaign)
	fires, err := c.Board.WaveE13AFireCountTx(ctx, q, occurrence.ID, d.FirePeriod)
	if err != nil {
		return nil, err
	}
	hurtTotal, err := c.Board.WaveE13AHurtTotalTx(ctx, q, occurrence.ID, d.HurtPeriod)
	if err != nil {
		return nil, err
	}
	ranks, err := c.Board.WaveE13AHurtRankTx(ctx, q, occurrence.ID, d.HurtPeriod, d.RankLimit)
	if err != nil {
		return nil, err
	}
	rank, err := c.playerRank(ctx, q, occurrence.ID, ranks, playerID)
	if err != nil {
		return nil, err
	}
	bossBrave, fireNum, period := d.BossBrave(campaign, fires, hurtTotal)
	top := c.topInfo(ctx, q, ranks)
	return map[string]any{
		"total_hurt":      state.TotalHurt,
		"total_rank":      rank,
		"challenge_times": state.ChallengeTimes,
		"can_sweep":       flag(state.CanSweep),
		"buy_times":       state.BuyTimes,
		"boss_info": map[string]any{
			"boss_brave": bossBrave,
			"boss_id":    campaign.BossID,
			"fire_num":   fireNum,
			"period":     period,
		},
		"top_info": top,
	}, nil
}

// BuyTimes serves MID 630: one purchase costs the next refresh_cost ladder
// entry and is capped by vip.num_boss.
func (c *Child) BuyTimes(ctx context.Context, actor identity.ActorContext, op operation.Context) (map[string]any, error) {
	if !c.ready() || !actor.PlayerID.Valid() || !actor.LogicalServerID.Valid() {
		return nil, appevents.ErrUnavailable
	}
	activity, err := c.activityNow(ctx, actor.LogicalServerID, op)
	if err != nil {
		return nil, err
	}
	return c.run(ctx, actor, op, activity, buyAction, buySchema, json.RawMessage(`{}`),
		func(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
			return c.buyBody(ctx, scope)
		})
}

func (c *Child) buyBody(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
	campaign, found := d.CampaignFor(scope.Occurrence.ActivityID)
	if !found {
		return nil, appevents.ErrUnavailable
	}
	if !scope.Occurrence.Active(scope.TimedOperation.DecisionAt()) {
		return nil, refused("the activity is not running")
	}
	at := scope.TimedOperation.DecisionAt()
	state, stored, err := c.loadState(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence.ID, campaign)
	if err != nil {
		return nil, err
	}
	state.Reset(campaign, modes.Day(at))
	privilege, err := c.Privileges.SnapshotTx(ctx, scope.Tx, scope.Actor.PlayerID, at)
	if err != nil {
		return nil, err
	}
	if !d.BuyAllowed(state.BuyTimes, privilege.VIPLevel) {
		return nil, refused("the daily purchase cap is reached")
	}
	cost, ok := d.BuyCost(state.BuyTimes)
	if !ok {
		return nil, refused("the purchase ladder is exhausted")
	}
	state.BuyTimes++
	state.ChallengeTimes += d.BuyAttempts
	if err := c.saveState(ctx, scope, state, stored); err != nil {
		return nil, err
	}
	if _, err := c.Costs.DebitMaterialCostTx(ctx, scope.Tx, scope.Actor.PlayerID,
		appi5.MaterialCost{Scalars: []appi5.ScalarMaterialCost{{ResourceKey: "crystal", Amount: cost}}}, scope.GrantOperation); err != nil {
		return nil, err
	}
	return json.Marshal(map[string]any{"buy_times": state.BuyTimes, "challenge_times": state.ChallengeTimes})
}

// StartFight serves MID 631: it freezes one active attempt for the boss.
func (c *Child) StartFight(ctx context.Context, actor identity.ActorContext, request StartRequest, op operation.Context) (map[string]any, error) {
	if !c.ready() || !actor.PlayerID.Valid() || !actor.LogicalServerID.Valid() {
		return nil, appevents.ErrUnavailable
	}
	if err := d.ValidateFormation(request.Formation); err != nil {
		return nil, ruleError(err)
	}
	activity, found := d.ActivityOf(request.CampaignID)
	if !found {
		return nil, appevents.ErrClaimMalformed
	}
	return c.run(ctx, actor, op, activity, startAction, startSchema, mustJSON(request),
		func(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
			return c.startBody(ctx, scope, request)
		})
}

func (c *Child) startBody(ctx context.Context, scope appevents.MutationScope, request StartRequest) (json.RawMessage, error) {
	campaign, found := d.CampaignFor(scope.Occurrence.ActivityID)
	if !found {
		return nil, appevents.ErrUnavailable
	}
	if !scope.Occurrence.Active(scope.TimedOperation.DecisionAt()) {
		return nil, refused("the activity is not running")
	}
	if request.CampaignID != campaign.BossID {
		return nil, refused("the campaign is not the running boss")
	}
	if err := c.requireFightPhase(ctx, scope.Tx, scope.Occurrence.ID, campaign); err != nil {
		return nil, err
	}
	state, stored, err := c.loadState(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence.ID, campaign)
	if err != nil {
		return nil, err
	}
	state.Reset(campaign, modes.Day(scope.TimedOperation.DecisionAt()))
	if state.Fighting {
		return nil, refused("an attempt is already open")
	}
	if state.ChallengeTimes <= 0 {
		return nil, refused("no challenge is left")
	}
	state.Fighting = true
	if err := c.saveState(ctx, scope, state, stored); err != nil {
		return nil, err
	}
	return json.RawMessage(`{}`), nil
}

// FightResult serves MID 632: the attested damage settles exactly once. A
// repeated terminal answers the stock 30005 fight-exist code, never a second
// grant.
func (c *Child) FightResult(ctx context.Context, actor identity.ActorContext, request ResultRequest, op operation.Context) (Response, error) {
	if !c.ready() || !actor.PlayerID.Valid() || !actor.LogicalServerID.Valid() {
		return Response{}, appevents.ErrUnavailable
	}
	if request.Damage < 0 {
		return Response{}, appevents.ErrClaimMalformed
	}
	if err := d.ValidateFormation(request.Formation); err != nil {
		return Response{}, ruleError(err)
	}
	activity, found := d.ActivityOf(request.CampaignID)
	if !found {
		return Response{}, appevents.ErrClaimMalformed
	}
	body, err := c.run(ctx, actor, op, activity, resultAction, resultSchema, mustJSON(request),
		func(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
			return c.resultBody(ctx, scope, request)
		})
	if err != nil {
		return Response{}, err
	}
	return Response{Body: body}, nil
}

func (c *Child) resultBody(ctx context.Context, scope appevents.MutationScope, request ResultRequest) (json.RawMessage, error) {
	campaign, found := d.CampaignFor(scope.Occurrence.ActivityID)
	if !found {
		return nil, appevents.ErrUnavailable
	}
	if !scope.Occurrence.Active(scope.TimedOperation.DecisionAt()) {
		return nil, refused("the activity is not running")
	}
	if request.CampaignID != campaign.BossID {
		return nil, refused("the campaign is not the running boss")
	}
	if err := c.requireFightPhase(ctx, scope.Tx, scope.Occurrence.ID, campaign); err != nil {
		return nil, err
	}
	at := scope.TimedOperation.DecisionAt()
	state, stored, err := c.loadState(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence.ID, campaign)
	if err != nil {
		return nil, err
	}
	state.Reset(campaign, modes.Day(at))
	if !state.Fighting {
		// The stock client accepts errorIdFightExist as success, so a delayed
		// duplicate terminal opens its result window without a second grant.
		// The shaped body keeps finishNianBoss/finishThiefBoss from indexing a
		// missing boss_info while the error_code suppresses the repeat reward.
		return c.duplicateReply(ctx, scope, state)
	}
	hurtBefore, err := c.Board.WaveE13AHurtTotalTx(ctx, scope.Tx, scope.Occurrence.ID, d.HurtPeriod)
	if err != nil {
		return nil, err
	}
	accepted := d.ClampDamage(request.Damage, hurtBefore, campaign.NeedBrave)
	state.Fighting = false
	state.ChallengeTimes = max(state.ChallengeTimes-1, 0)
	if accepted > 0 {
		state.TotalHurt += accepted
		state.BestDamage = max(state.BestDamage, accepted)
		state.CanSweep = true
		if err := c.appendHurt(ctx, scope, state.TotalHurt); err != nil {
			return nil, err
		}
	}
	if err := c.saveState(ctx, scope, state, stored); err != nil {
		return nil, err
	}
	return c.settleReply(ctx, scope, campaign, state, accepted, "result")
}

// duplicateReply is the stock 30005 answer: reply consumers require the 632
// body's error_code, and the two finish windows index boss_info, so the shape
// carries both while the actual damage settles nothing.
func (c *Child) duplicateReply(ctx context.Context, scope appevents.MutationScope, state d.State) (json.RawMessage, error) {
	ranks, err := c.Board.WaveE13AHurtRankTx(ctx, scope.Tx, scope.Occurrence.ID, d.HurtPeriod, d.RankLimit)
	if err != nil {
		return nil, err
	}
	rank, err := c.playerRank(ctx, scope.Tx, scope.Occurrence.ID, ranks, scope.Actor.PlayerID)
	if err != nil {
		return nil, err
	}
	pre, err := c.preInfo(ctx, scope.Tx, ranks, scope.Actor.PlayerID, scope.Actor.LogicalServerID)
	if err != nil {
		return nil, err
	}
	return json.Marshal(map[string]any{
		"error_code": int64(30005),
		"total_rank": rank,
		"boss_info": map[string]any{
			"total_rank":  rank,
			"damage":      int64(0),
			"total_hurt":  state.TotalHurt,
			"incr_damage": int64(0),
			"pre_info":    pre.fight,
		},
		"award": map[string]any{"awards": []any{}},
	})
}

// Sweep serves MID 633: it repeats the player's best hit against the boss.
func (c *Child) Sweep(ctx context.Context, actor identity.ActorContext, campaignID int64, op operation.Context) (map[string]any, error) {
	if !c.ready() || !actor.PlayerID.Valid() || !actor.LogicalServerID.Valid() {
		return nil, appevents.ErrUnavailable
	}
	activity, found := d.ActivityOf(campaignID)
	if !found {
		return nil, appevents.ErrClaimMalformed
	}
	return c.run(ctx, actor, op, activity, sweepAction, sweepSchema, mustJSON(map[string]int64{"campaign_id": campaignID}),
		func(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
			return c.sweepBody(ctx, scope, campaignID)
		})
}

func (c *Child) sweepBody(ctx context.Context, scope appevents.MutationScope, campaignID int64) (json.RawMessage, error) {
	campaign, found := d.CampaignFor(scope.Occurrence.ActivityID)
	if !found {
		return nil, appevents.ErrUnavailable
	}
	if !scope.Occurrence.Active(scope.TimedOperation.DecisionAt()) {
		return nil, refused("the activity is not running")
	}
	if campaignID != campaign.BossID {
		return nil, refused("the campaign is not the running boss")
	}
	if err := c.requireFightPhase(ctx, scope.Tx, scope.Occurrence.ID, campaign); err != nil {
		return nil, err
	}
	at := scope.TimedOperation.DecisionAt()
	state, stored, err := c.loadState(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence.ID, campaign)
	if err != nil {
		return nil, err
	}
	state.Reset(campaign, modes.Day(at))
	if !state.CanSweep {
		return nil, refused("sweep is not unlocked")
	}
	if state.ChallengeTimes <= 0 {
		return nil, refused("no challenge is left")
	}
	hurtBefore, err := c.Board.WaveE13AHurtTotalTx(ctx, scope.Tx, scope.Occurrence.ID, d.HurtPeriod)
	if err != nil {
		return nil, err
	}
	accepted := d.ClampDamage(state.BestDamage, hurtBefore, campaign.NeedBrave)
	if accepted <= 0 {
		return nil, refused("the boss has no damage room")
	}
	state.TotalHurt += accepted
	state.ChallengeTimes--
	if err := c.appendHurt(ctx, scope, state.TotalHurt); err != nil {
		return nil, err
	}
	if err := c.saveState(ctx, scope, state, stored); err != nil {
		return nil, err
	}
	return c.settleReply(ctx, scope, campaign, state, accepted, "sweep")
}

// settleReply writes the rank reward and builds the reply both 632 and 633
// share: the accepted damage, the player's standing and, for 633, the sweep
// window's pre_info row.
func (c *Child) settleReply(ctx context.Context, scope appevents.MutationScope, campaign d.Campaign, state d.State, accepted int64, label string) (json.RawMessage, error) {
	ranks, err := c.Board.WaveE13AHurtRankTx(ctx, scope.Tx, scope.Occurrence.ID, d.HurtPeriod, d.RankLimit)
	if err != nil {
		return nil, err
	}
	rank, err := c.playerRank(ctx, scope.Tx, scope.Occurrence.ID, ranks, scope.Actor.PlayerID)
	if err != nil {
		return nil, err
	}
	awards, err := c.grantReward(ctx, scope, campaign, rank, label)
	if err != nil {
		return nil, err
	}
	pre, err := c.preInfo(ctx, scope.Tx, ranks, scope.Actor.PlayerID, scope.Actor.LogicalServerID)
	if err != nil {
		return nil, err
	}
	bossInfo := map[string]any{
		"total_rank":  rank,
		"damage":      accepted,
		"total_hurt":  state.TotalHurt,
		"incr_damage": int64(0),
	}
	if label == "sweep" {
		bossInfo["pre_info"] = pre.sweep
	} else {
		bossInfo["pre_info"] = pre.fight
	}
	return json.Marshal(map[string]any{
		"total_rank": rank,
		"boss_info":  bossInfo,
		"award":      map[string]any{"awards": awards},
	})
}

func (c *Child) grantReward(ctx context.Context, scope appevents.MutationScope, campaign d.Campaign, rank int64, label string) ([]map[string]any, error) {
	reward := d.RewardFor(campaign.ActivityID, rank)
	lines := rewardLines(reward)
	if len(lines) == 0 {
		return []map[string]any{}, nil
	}
	businessKey := fmt.Sprintf("events:e13a:%d:%d:%s:%d:%s", scope.Occurrence.ID, int64(scope.Actor.PlayerID), label, rank, scope.TimedOperation.Operation().ID.String())
	return c.Entitlements.Grant.GrantLines(ctx, scope.Tx, scope.Actor, scope.GrantOperation, &scope.Occurrence, lines, scope.ContentRevision, businessKey)
}

func rewardLines(reward d.Reward) []events.RewardLine {
	lines := make([]events.RewardLine, 0, 2+len(reward.ItemIDs))
	if reward.Diamond > 0 {
		lines = append(lines, events.RewardLine{Kind: events.RewardKindCurrency, ResourceKey: "crystal", Amount: reward.Diamond})
	}
	if reward.Mana > 0 {
		lines = append(lines, events.RewardLine{Kind: events.RewardKindCurrency, ResourceKey: "mana", Amount: reward.Mana})
	}
	for index, itemID := range reward.ItemIDs {
		if index >= len(reward.ItemNums) {
			break
		}
		lines = append(lines, events.RewardLine{Kind: events.RewardKindItem, ItemID: itemID, Amount: reward.ItemNums[index]})
	}
	return lines
}

// Fire serves MID 634: one firecracker advances the shared fire count.
func (c *Child) Fire(ctx context.Context, actor identity.ActorContext, campaignID int64, op operation.Context) (map[string]any, error) {
	if !c.ready() || !actor.PlayerID.Valid() || !actor.LogicalServerID.Valid() {
		return nil, appevents.ErrUnavailable
	}
	activity, found := d.ActivityOf(campaignID)
	if !found {
		return nil, appevents.ErrClaimMalformed
	}
	return c.run(ctx, actor, op, activity, fireAction, fireSchema, mustJSON(map[string]int64{"campaign_id": campaignID}),
		func(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
			return c.fireBody(ctx, scope, campaignID)
		})
}

func (c *Child) fireBody(ctx context.Context, scope appevents.MutationScope, campaignID int64) (json.RawMessage, error) {
	campaign, found := d.CampaignFor(scope.Occurrence.ActivityID)
	if !found {
		return nil, appevents.ErrUnavailable
	}
	if !scope.Occurrence.Active(scope.TimedOperation.DecisionAt()) {
		return nil, refused("the activity is not running")
	}
	if campaignID != campaign.BossID || !campaign.FireEnabled {
		return nil, refused("the campaign has no fire phase")
	}
	fires, err := c.Board.WaveE13AFireCountTx(ctx, scope.Tx, scope.Occurrence.ID, d.FirePeriod)
	if err != nil {
		return nil, err
	}
	tier := fires + 1
	if _, inserted, err := c.Claims.InsertClaimTx(ctx, scope.Tx, appevents.Claim{
		PlayerID: int64(scope.Actor.PlayerID), OccurrenceID: scope.Occurrence.ID, Tier: tier,
		Period: d.FirePeriod, Choice: 1, ClaimedAt: scope.TimedOperation.DecisionAt().UTC(),
		GrantReceipt: fmt.Sprintf("events:e13a:%d:%d:fire:%d", scope.Occurrence.ID, int64(scope.Actor.PlayerID), tier),
		AwardBody:    json.RawMessage(`{}`), PayloadVersion: 1,
	}); err != nil {
		return nil, err
	} else if !inserted {
		return nil, refused("the fire is already recorded")
	}
	if _, err := c.Costs.DebitMaterialCostTx(ctx, scope.Tx, scope.Actor.PlayerID,
		appi5.MaterialCost{Stacks: []appi5.StackMaterialCost{{ItemID: d.FireworkItemID, Amount: 1}}}, scope.GrantOperation); err != nil {
		return nil, err
	}
	hurtTotal, err := c.Board.WaveE13AHurtTotalTx(ctx, scope.Tx, scope.Occurrence.ID, d.HurtPeriod)
	if err != nil {
		return nil, err
	}
	bossBrave, fireNum, period := d.BossBrave(campaign, fires+1, hurtTotal)
	return json.Marshal(map[string]any{
		"boss_brave": bossBrave,
		"boss_id":    campaign.BossID,
		"fire_num":   fireNum,
		"period":     period,
	})
}

// ThiefRank serves MID 635 THIEF_BOSS_RANK: activity 1065's own damage board.
func (c *Child) ThiefRank(ctx context.Context, actor identity.ActorContext, op operation.Context) (map[string]any, error) {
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
			occurrence, err := c.Occurrences.ActiveOccurrenceTx(ctx, scope.Tx, int64(actor.LogicalServerID), d.ActivityThiefBossID, at)
			if err != nil {
				return err
			}
			if occurrence == nil || !occurrence.Active(at) {
				return refused("the thief boss is not running")
			}
			ranks, err := c.Board.WaveE13AHurtRankTx(ctx, scope.Tx, occurrence.ID, d.HurtPeriod, d.RankLimit)
			if err != nil {
				return err
			}
			out, err = c.rankBody(ctx, scope.Tx, ranks, actor.LogicalServerID)
			return err
		})
	if err != nil {
		return nil, err
	}
	return out, nil
}

func (c *Child) rankBody(ctx context.Context, q tx.Queryer, ranks []appevents.RankEntry, server identity.LogicalServerID) (map[string]any, error) {
	players := make([]identity.PlayerID, 0, len(ranks))
	for _, entry := range ranks {
		players = append(players, entry.PlayerID)
	}
	profiles, err := c.Profiles.ProfilesTx(ctx, q, players)
	if err != nil {
		return nil, err
	}
	guildNames, err := c.Guilds.GuildNamesTx(ctx, q, server, players)
	if err != nil {
		return nil, err
	}
	infos := make([]any, 0, len(ranks))
	for _, entry := range ranks {
		profile := profiles[entry.PlayerID]
		infos = append(infos, map[string]any{
			"player_name":     profile.Name,
			"total_hurt":      entry.Score,
			"level":           profile.Level,
			"avatar_id":       profile.AvatarID,
			"avatar_frame_id": profile.AvatarFrameID,
			"guild_name":      guildNames[entry.PlayerID],
		})
	}
	return map[string]any{"boss_rank": map[string]any{"infos": infos}}, nil
}

type infoRows struct {
	fight map[string]any
	sweep map[string]any
}

// preInfo shapes the row ahead of the viewer twice: 632 reads
// pre_info.avatar_id and pre_rank, while the sweep window reads
// pre_info.avatar (NianBossSweepWindow.lua:13-16). Both stay present even when
// the viewer is first, because reply consumers require the paths.
func (c *Child) preInfo(ctx context.Context, q tx.Queryer, ranks []appevents.RankEntry, viewer identity.PlayerID, server identity.LogicalServerID) (infoRows, error) {
	position := -1
	for index, entry := range ranks {
		if entry.PlayerID == viewer {
			position = index
			break
		}
	}
	if position <= 0 {
		empty := map[string]any{"player_name": "", "avatar_id": int64(0), "avatar_frame_id": int64(0), "lev": int64(0), "hurt": int64(0), "pre_rank": int64(0)}
		sweep := map[string]any{"player_name": "", "avatar": int64(0), "avatar_frame_id": int64(0), "lev": int64(0), "hurt": int64(0)}
		return infoRows{fight: empty, sweep: sweep}, nil
	}
	ahead := ranks[position-1]
	profiles, err := c.Profiles.ProfilesTx(ctx, q, []identity.PlayerID{ahead.PlayerID})
	if err != nil {
		return infoRows{}, err
	}
	profile := profiles[ahead.PlayerID]
	return infoRows{
		fight: map[string]any{"player_name": profile.Name, "avatar_id": profile.AvatarID, "avatar_frame_id": profile.AvatarFrameID, "lev": profile.Level, "hurt": ahead.Score, "pre_rank": ahead.Rank},
		sweep: map[string]any{"player_name": profile.Name, "avatar": profile.AvatarID, "avatar_frame_id": profile.AvatarFrameID, "lev": profile.Level, "hurt": ahead.Score},
	}, nil
}

func (c *Child) topInfo(ctx context.Context, q tx.Queryer, ranks []appevents.RankEntry) map[string]any {
	if len(ranks) == 0 {
		return map[string]any{"player_name": "", "hurt": int64(0)}
	}
	profiles, err := c.Profiles.ProfilesTx(ctx, q, []identity.PlayerID{ranks[0].PlayerID})
	if err != nil {
		return map[string]any{"player_name": "", "hurt": int64(0)}
	}
	return map[string]any{"player_name": profiles[ranks[0].PlayerID].Name, "hurt": ranks[0].Score}
}

func (c *Child) loadState(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrenceID int64, campaign d.Campaign) (d.State, *appevents.Claim, error) {
	claim, err := c.Claims.ClaimTx(ctx, q, int64(playerID), occurrenceID, 1, d.StatePeriod)
	if err != nil {
		return d.State{}, nil, err
	}
	if claim == nil || len(claim.AwardBody) == 0 {
		return d.NewState(campaign, 0), nil, nil
	}
	var state d.State
	if err := json.Unmarshal(claim.AwardBody, &state); err != nil {
		return d.State{}, nil, err
	}
	return state.Normalize(campaign), claim, nil
}

func (c *Child) saveState(ctx context.Context, scope appevents.MutationScope, state d.State, stored *appevents.Claim) error {
	body, err := json.Marshal(state.Normalize(mustCampaign(scope.Occurrence.ActivityID)))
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
		GrantReceipt: fmt.Sprintf("events:e13a:%d:%d:state", scope.Occurrence.ID, int64(scope.Actor.PlayerID)),
		AwardBody:    body, PayloadVersion: 1,
	}
	_, _, err = c.Claims.InsertClaimTx(ctx, scope.Tx, claim)
	return err
}

// appendHurt stores one board row whose tier is the running total, so the
// board's order and the server total are plain indexed aggregates.
func (c *Child) appendHurt(ctx context.Context, scope appevents.MutationScope, total int64) error {
	if total <= 0 {
		return nil
	}
	_, _, err := c.Claims.InsertClaimTx(ctx, scope.Tx, appevents.Claim{
		PlayerID: int64(scope.Actor.PlayerID), OccurrenceID: scope.Occurrence.ID, Tier: total,
		Period: d.HurtPeriod, Choice: 1, ClaimedAt: scope.TimedOperation.DecisionAt().UTC(),
		GrantReceipt: fmt.Sprintf("events:e13a:%d:%d:hurt:%d", scope.Occurrence.ID, int64(scope.Actor.PlayerID), total),
		AwardBody:    json.RawMessage(`{}`), PayloadVersion: 1,
	})
	return err
}

// openOccurrence is the latest running occurrence of either activity. Both are
// per-server (activity.lua all_server=0), and only one boss answers 629.
func (c *Child) openOccurrence(ctx context.Context, q tx.Queryer, server identity.LogicalServerID, at time.Time) (*events.Occurrence, error) {
	var chosen *events.Occurrence
	for _, activityID := range []int64{d.ActivityNianBossID, d.ActivityThiefBossID} {
		occurrence, err := c.Occurrences.ActiveOccurrenceTx(ctx, q, int64(server), activityID, at)
		if err != nil {
			return nil, err
		}
		if occurrence == nil || !occurrence.Active(at) {
			continue
		}
		if chosen == nil || occurrence.StartsAt.After(chosen.StartsAt) {
			chosen = occurrence
		}
	}
	if chosen == nil {
		return nil, refused("neither boss activity is running")
	}
	return chosen, nil
}

func (c *Child) activityNow(ctx context.Context, server identity.LogicalServerID, op operation.Context) (int64, error) {
	at, err := c.Clock.Now(ctx)
	if err != nil {
		return 0, err
	}
	var activity int64
	_, err = c.Reads.Run(ctx, op, appi5.DefaultProfile(), tx.Options{Isolation: tx.RepeatableRead, ReadOnly: true}, tx.RetryPolicy{MaxAttempts: 1}, nil,
		func(ctx context.Context, scope tx.Scope) error {
			occurrence, err := c.openOccurrence(ctx, scope.Tx, server, at)
			if err != nil {
				return err
			}
			activity = occurrence.ActivityID
			return nil
		})
	return activity, err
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

func (c *Child) requireFightPhase(ctx context.Context, q tx.Queryer, occurrenceID int64, campaign d.Campaign) error {
	if !campaign.FireEnabled {
		return nil
	}
	fires, err := c.Board.WaveE13AFireCountTx(ctx, q, occurrenceID, d.FirePeriod)
	if err != nil {
		return err
	}
	_, _, period := d.FireProgress(campaign, fires)
	if period < 1 {
		return refused("the boss fight phase is not open")
	}
	return nil
}

func (c *Child) playerRank(ctx context.Context, q tx.Queryer, occurrenceID int64, ranks []appevents.RankEntry, playerID identity.PlayerID) (int64, error) {
	if rank := rankOf(ranks, playerID); rank > 0 {
		return rank, nil
	}
	return c.Board.WaveE13APlayerRankTx(ctx, q, occurrenceID, d.HurtPeriod, playerID)
}

func rankOf(ranks []appevents.RankEntry, playerID identity.PlayerID) int64 {
	for _, entry := range ranks {
		if entry.PlayerID == playerID {
			return entry.Rank
		}
	}
	return 0
}

func flag(value bool) int64 {
	if value {
		return 1
	}
	return 0
}

func mustCampaign(activityID int64) d.Campaign {
	campaign, _ := d.CampaignFor(activityID)
	return campaign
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
