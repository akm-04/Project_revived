package stockruntime

import (
	"context"
	"fmt"
	"math"
	"strconv"

	appevents "gxb.local/backend/v2/internal/application/events"
	app "gxb.local/backend/v2/internal/application/events/wavee13a"
	rt "gxb.local/backend/v2/internal/application/realtimeauth"
	"gxb.local/backend/v2/internal/domain/economy"
	d "gxb.local/backend/v2/internal/domain/events/wavee13a"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/protocol/httpedge"
)

const (
	// NianBossInfoMID is MID 629 NIAN_BOSS (mid.lua:331, NianBoss.lua:47).
	NianBossInfoMID uint16 = 629
	// NianBossBuyTimesMID is MID 630 NIAN_BOSS_BUY_TIMES (NianBoss.lua:53).
	NianBossBuyTimesMID uint16 = 630
	// NianBossStartFightMID is MID 631 NIAN_BOSS_START_FIGHT
	// (SelectTeamWindow.lua:4150,4225).
	NianBossStartFightMID uint16 = 631
	// NianBossFightResultMID is MID 632 NIAN_BOSS_FIGHT_RESULT
	// (BattleCreate.lua:3917,4637).
	NianBossFightResultMID uint16 = 632
	// NianBossSweepMID is MID 633 NIAN_BOSS_SWEEP (NianBoss.lua:62).
	NianBossSweepMID uint16 = 633
	// NianBossFireMID is MID 634 NIAN_BOSS_FIRE (Activity1038.lua:135).
	NianBossFireMID uint16 = 634
	// ThiefBossRankMID is MID 635 THIEF_BOSS_RANK (NianBoss.lua:76).
	ThiefBossRankMID uint16 = 635
)

// WaveE13AMIDs are the seven dedicated wire surfaces of activities 1038 and
// 1065.
var WaveE13AMIDs = []uint16{NianBossInfoMID, NianBossBuyTimesMID, NianBossStartFightMID, NianBossFightResultMID, NianBossSweepMID, NianBossFireMID, ThiefBossRankMID}

// WaveE13APort is both activities' application surface.
type WaveE13APort interface {
	Info(context.Context, identity.ActorContext, operation.Context) (map[string]any, error)
	BuyTimes(context.Context, identity.ActorContext, operation.Context) (map[string]any, error)
	StartFight(context.Context, identity.ActorContext, app.StartRequest, operation.Context) (map[string]any, error)
	FightResult(context.Context, identity.ActorContext, app.ResultRequest, operation.Context) (app.Response, error)
	Sweep(context.Context, identity.ActorContext, int64, operation.Context) (map[string]any, error)
	Fire(context.Context, identity.ActorContext, int64, operation.Context) (map[string]any, error)
	ThiefRank(context.Context, identity.ActorContext, operation.Context) (map[string]any, error)
}

// WaveE13ADispatcher serves MIDs 629-635.
type WaveE13ADispatcher struct {
	Authority rt.GameplayAuthorityPort
	Service   WaveE13APort
}

func (d WaveE13ADispatcher) Dispatch(ctx context.Context, req httpedge.DispatchRequest) httpedge.Response {
	actor, fail := (HeroDispatcher{Authority: d.Authority}).actor(ctx, req)
	if fail != nil {
		return *fail
	}
	if d.Service == nil {
		return failureReply(defect(nil))
	}
	params, op := req.Envelope.Params, req.Envelope.Operation
	bad := badHero("wave_e13a_invalid_parameter")
	switch req.Envelope.MID {
	case NianBossInfoMID:
		if !onlyStockGameplayParams(params) {
			return bad
		}
		body, err := d.Service.Info(ctx, actor, op)
		if err != nil {
			return failureFromRows(waveE13AFailureRows, err)
		}
		return okI5(body)
	case NianBossBuyTimesMID:
		if !onlyStockGameplayParams(params) {
			return bad
		}
		body, err := d.Service.BuyTimes(ctx, actor, op)
		if err != nil {
			return failureFromRows(waveE13AFailureRows, err)
		}
		return okI5(body)
	case NianBossStartFightMID:
		request, ok := waveE13AStart(params)
		if !ok {
			return bad
		}
		body, err := d.Service.StartFight(ctx, actor, request, op)
		if err != nil {
			return failureFromRows(waveE13AFailureRows, err)
		}
		return okI5(body)
	case NianBossFightResultMID:
		request, ok := waveE13AResult(params)
		if !ok {
			return bad
		}
		response, err := d.Service.FightResult(ctx, actor, request, op)
		if err != nil {
			return failureFromRows(waveE13AFailureRows, err)
		}
		return okI5(response.Body)
	case NianBossSweepMID:
		campaign, ok := waveE13ACampaign(params)
		if !ok {
			return bad
		}
		body, err := d.Service.Sweep(ctx, actor, campaign, op)
		if err != nil {
			return failureFromRows(waveE13AFailureRows, err)
		}
		return okI5(body)
	case NianBossFireMID:
		campaign, ok := waveE13ACampaign(params)
		if !ok {
			return bad
		}
		body, err := d.Service.Fire(ctx, actor, campaign, op)
		if err != nil {
			return failureFromRows(waveE13AFailureRows, err)
		}
		return okI5(body)
	case ThiefBossRankMID:
		if !onlyStockGameplayParams(params) {
			return bad
		}
		body, err := d.Service.ThiefRank(ctx, actor, op)
		if err != nil {
			return failureFromRows(waveE13AFailureRows, err)
		}
		return okI5(body)
	}
	return bad
}

// waveE13ACampaign reads the campaign_id both 633 and 634 send.
func waveE13ACampaign(params map[string]any) (int64, bool) {
	campaign, ok := topFloorInteger(params, "campaign_id", true)
	return campaign, ok && onlyStockGameplayParams(params, "campaign_id")
}

// waveE13AStart reads SelectTeamWindow's 631: the campaign, the pipe formation
// string and the optional rented hero, which the client-side battle plays.
func waveE13AStart(params map[string]any) (app.StartRequest, bool) {
	campaign, campaignOK := topFloorInteger(params, "campaign_id", true)
	formation, formationOK := topFloorFormation(params["formation"])
	allowed := onlyStockGameplayParams(params, "campaign_id", "formation", "rent_player_id", "rent_formation")
	if !allowed || !campaignOK || !formationOK || !waveE13ARentPair(params) {
		return app.StartRequest{}, false
	}
	return app.StartRequest{CampaignID: campaign, Formation: formation}, true
}

// waveE13ARentPair accepts the optional rented-hero pair exactly as
// SelectTeamWindow sends it: both keys, or neither.
func waveE13ARentPair(params map[string]any) bool {
	_, hasPlayer := params["rent_player_id"]
	formationRaw, hasFormation := params["rent_formation"]
	if hasPlayer != hasFormation {
		return false
	}
	if !hasPlayer {
		return true
	}
	_, playerOK := topFloorInteger(params, "rent_player_id", true)
	_, formationOK := topFloorIdentifier(formationRaw, true)
	return playerOK && formationOK
}

// waveE13AResult reads BattleCreate.nianBossResult/thiefBossResult's 632.
func waveE13AResult(params map[string]any) (app.ResultRequest, bool) {
	campaign, campaignOK := topFloorInteger(params, "campaign_id", true)
	kind, kindOK := topFloorInteger(params, "campaign_type", true)
	formation, formationOK := topFloorFormation(params["formation"])
	damage, damageOK := waveE13ADamage(params["total_damage"])
	allowed := onlyStockGameplayParams(params, "campaign_id", "campaign_type", "total_damage", "formation", "rent_formation", "rent_player_id")
	if !allowed || !campaignOK || !kindOK || !formationOK || !damageOK || kind != 8 || !waveE13ARentPair(params) {
		return app.ResultRequest{}, false
	}
	return app.ResultRequest{CampaignID: campaign, Damage: damage, Formation: formation}, true
}

func waveE13ADamage(raw any) (int64, bool) {
	value, err := strconv.ParseFloat(fmt.Sprint(raw), 64)
	if err != nil || math.IsNaN(value) || math.IsInf(value, 0) || value < 0 {
		return 0, false
	}
	if value >= float64(d.DamageCap) {
		return d.DamageCap, true
	}
	return int64(value), true
}

var waveE13AFailureRows = []failureRow{
	{match: appevents.ErrClaimMalformed, class: failureMalformed, detail: "wave_e13a_invalid_parameter"},
	{match: appevents.ErrClaimRejected, class: failureRefusal, code: unprovenRefusalCode},
	{match: economy.ErrInsufficientBalance, class: failureRefusal, balance: true},
	{match: appevents.ErrUnavailable, class: failureUnavailable},
}
