package stockruntime

import (
	"context"
	"fmt"
	"math"
	"strconv"

	appevents "gxb.local/backend/v2/internal/application/events"
	app "gxb.local/backend/v2/internal/application/events/wavee14a"
	rt "gxb.local/backend/v2/internal/application/realtimeauth"
	"gxb.local/backend/v2/internal/domain/economy"
	d "gxb.local/backend/v2/internal/domain/events/wavee14a"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/protocol/httpedge"
)

const (
	// PolarNightInfoMID is MID 2880 POLAR_NIGHT_INFO (AllNight.lua:28).
	PolarNightInfoMID uint16 = 2880
	// PolarNightCampaignInfoMID is MID 2881 POLAR_NIGHT_CAMPAIGH_INFO
	// (AllNight.lua:63).
	PolarNightCampaignInfoMID uint16 = 2881
	// PolarNightStartFightMID is MID 2882 POLAR_NIGHT_START_FIGHT
	// (SelectTeamNewWindow.lua:5093).
	PolarNightStartFightMID uint16 = 2882
	// PolarNightFightResultMID is MID 2883 POLAR_NIGHT_FIGHT_RESULT
	// (BattleCreate.lua:4457).
	PolarNightFightResultMID uint16 = 2883
	// PolarNightSweepMID is MID 2884 POLAR_NIGHT_SWEEP (SweepWindow.lua:562).
	PolarNightSweepMID uint16 = 2884
	// PolarNightStarAwardsMID is MID 2885 POLAR_NIGHT_STAR_AWARDS
	// (AllNight.lua:55, AllNightMapWindow.lua:712).
	PolarNightStarAwardsMID uint16 = 2885
	// PolarNightFirstEnterMID is MID 2886 POLAR_NIGHT_FIRST_ENTER
	// (AllNight.lua:47).
	PolarNightFirstEnterMID uint16 = 2886
	// PolarNightLightDrawMID is MID 2887 POLAR_NIGHT_LIGHT_GACHA_DRAW
	// (AllNightLightGachaWindow.lua:105,184).
	PolarNightLightDrawMID uint16 = 2887
	// PolarNightLightNextPoolMID is MID 2888 POLAR_NIGHT_LIGHT_GACHA_NEXT_POOL
	// (AllNight.lua:131).
	PolarNightLightNextPoolMID uint16 = 2888
	// PolarNightDarkBuyMID is MID 2889 POLAR_NIGHT_DARK_GACHA_BUY
	// (AllNightDarkGachaAlertWindow.lua:30,55).
	PolarNightDarkBuyMID uint16 = 2889
	// PolarNightDarkDrawMID is MID 2890 POLAR_NIGHT_DARK_GACHA_DRAW
	// (AllNightDarkGachaWindow.lua:127,204).
	PolarNightDarkDrawMID uint16 = 2890
	// PolarNightDarkExtraMID is MID 2891 POLAR_NIGHT_DARK_GACHA_GET_EXTRA
	// (AllNightDarkGachaWindow.lua:293).
	PolarNightDarkExtraMID uint16 = 2891
	// PolarNightBossRankMID is MID 2892 POLAR_NIGHT_BOSS_RANK
	// (AllNightBossWindow.lua:83).
	PolarNightBossRankMID uint16 = 2892
	// PolarNightBossStartMID is MID 2893 POLAR_NIGHT_BOSS_START_FIGHT
	// (SelectTeamNewWindow.lua:4477).
	PolarNightBossStartMID uint16 = 2893
	// PolarNightBossResultMID is MID 2894 POLAR_NIGHT_BOSS_FIGHT_RESULT
	// (BattleCreate.lua:3537).
	PolarNightBossResultMID uint16 = 2894
	// PolarNightBossAwardMID is MID 2896 POLAR_NIGHT_BOSS_GET_AWARD
	// (AllNightBossWindow.lua:256). 2895 is dead client code and stays unserved.
	PolarNightBossAwardMID uint16 = 2896
)

// WaveE14AMIDs are the sixteen dedicated wire surfaces of activity 1199.
var WaveE14AMIDs = []uint16{
	PolarNightInfoMID, PolarNightCampaignInfoMID, PolarNightStartFightMID,
	PolarNightFightResultMID, PolarNightSweepMID, PolarNightStarAwardsMID,
	PolarNightFirstEnterMID, PolarNightLightDrawMID, PolarNightLightNextPoolMID,
	PolarNightDarkBuyMID, PolarNightDarkDrawMID, PolarNightDarkExtraMID,
	PolarNightBossRankMID, PolarNightBossStartMID, PolarNightBossResultMID,
	PolarNightBossAwardMID,
}

// WaveE14APort is activity 1199's application surface.
type WaveE14APort interface {
	Info(context.Context, identity.ActorContext, operation.Context) (map[string]any, error)
	CampaignInfo(context.Context, identity.ActorContext, operation.Context) (map[string]any, error)
	BossRank(context.Context, identity.ActorContext, operation.Context) (map[string]any, error)
	StartMapFight(context.Context, identity.ActorContext, app.MapStartRequest, operation.Context) (map[string]any, error)
	MapFightResult(context.Context, identity.ActorContext, app.MapResultRequest, operation.Context) (map[string]any, error)
	Sweep(context.Context, identity.ActorContext, app.SweepRequest, operation.Context) (map[string]any, error)
	StarAwards(context.Context, identity.ActorContext, app.StarAwardRequest, operation.Context) (map[string]any, error)
	FirstEnter(context.Context, identity.ActorContext, operation.Context) (map[string]any, error)
	LightDraw(context.Context, identity.ActorContext, app.LightDrawRequest, operation.Context) (map[string]any, error)
	LightNextPool(context.Context, identity.ActorContext, operation.Context) (map[string]any, error)
	DarkBuy(context.Context, identity.ActorContext, app.DarkBuyRequest, operation.Context) (map[string]any, error)
	DarkDraw(context.Context, identity.ActorContext, app.DarkDrawRequest, operation.Context) (map[string]any, error)
	DarkExtra(context.Context, identity.ActorContext, app.DarkExtraRequest, operation.Context) (map[string]any, error)
	BossStart(context.Context, identity.ActorContext, app.BossStartRequest, operation.Context) (map[string]any, error)
	BossResult(context.Context, identity.ActorContext, app.BossResultRequest, operation.Context) (map[string]any, error)
	BossGetAward(context.Context, identity.ActorContext, app.BossAwardRequest, operation.Context) (map[string]any, error)
}

// WaveE14ADispatcher serves MIDs 2880-2894 and 2896.
type WaveE14ADispatcher struct {
	Authority rt.GameplayAuthorityPort
	Service   WaveE14APort
}

func (dispatcher WaveE14ADispatcher) Dispatch(ctx context.Context, req httpedge.DispatchRequest) httpedge.Response {
	actor, fail := (HeroDispatcher{Authority: dispatcher.Authority}).actor(ctx, req)
	if fail != nil {
		return *fail
	}
	if dispatcher.Service == nil {
		return failureReply(defect(nil))
	}
	params, op := req.Envelope.Params, req.Envelope.Operation
	bad := badHero("wave_e14a_invalid_parameter")
	switch req.Envelope.MID {
	case PolarNightInfoMID:
		if !onlyStockGameplayParams(params) {
			return bad
		}
		return waveE14AAnswer(dispatcher.Service.Info(ctx, actor, op))
	case PolarNightCampaignInfoMID:
		if !onlyStockGameplayParams(params) {
			return bad
		}
		return waveE14AAnswer(dispatcher.Service.CampaignInfo(ctx, actor, op))
	case PolarNightBossRankMID:
		if !onlyStockGameplayParams(params) {
			return bad
		}
		return waveE14AAnswer(dispatcher.Service.BossRank(ctx, actor, op))
	case PolarNightFirstEnterMID:
		if !onlyStockGameplayParams(params) {
			return bad
		}
		return waveE14AAnswer(dispatcher.Service.FirstEnter(ctx, actor, op))
	case PolarNightLightNextPoolMID:
		if !onlyStockGameplayParams(params) {
			return bad
		}
		return waveE14AAnswer(dispatcher.Service.LightNextPool(ctx, actor, op))
	case PolarNightStartFightMID:
		request, ok := waveE14AMapStart(params)
		if !ok {
			return bad
		}
		return waveE14AAnswer(dispatcher.Service.StartMapFight(ctx, actor, request, op))
	case PolarNightFightResultMID:
		request, ok := waveE14AMapResult(params)
		if !ok {
			return bad
		}
		return waveE14AAnswer(dispatcher.Service.MapFightResult(ctx, actor, request, op))
	case PolarNightSweepMID:
		campaign, campaignOK := topFloorInteger(params, "campaign_id", true)
		count, countOK := topFloorInteger(params, "sweep_num", true)
		if !campaignOK || !countOK || !onlyStockGameplayParams(params, "campaign_id", "sweep_num") {
			return bad
		}
		return waveE14AAnswer(dispatcher.Service.Sweep(ctx, actor, app.SweepRequest{CampaignID: campaign, Count: count}, op))
	case PolarNightStarAwardsMID:
		mode, modeOK := topFloorInteger(params, "mode", true)
		tier, tierOK := topFloorInteger(params, "award_id", true)
		if !modeOK || !tierOK || !onlyStockGameplayParams(params, "mode", "award_id") {
			return bad
		}
		return waveE14AAnswer(dispatcher.Service.StarAwards(ctx, actor, app.StarAwardRequest{Mode: mode, Tier: tier}, op))
	case PolarNightLightDrawMID:
		times, ok := waveE14ATimes(params)
		if !ok || !onlyStockGameplayParams(params, "times") {
			return bad
		}
		return waveE14AAnswer(dispatcher.Service.LightDraw(ctx, actor, app.LightDrawRequest{Times: times}, op))
	case PolarNightDarkBuyMID:
		times, ok := waveE14ATimes(params)
		if !ok || !onlyStockGameplayParams(params, "times") {
			return bad
		}
		return waveE14AAnswer(dispatcher.Service.DarkBuy(ctx, actor, app.DarkBuyRequest{Times: times}, op))
	case PolarNightDarkDrawMID:
		times, timesOK := waveE14ATimes(params)
		sub, subOK := waveE14ASubPool(params)
		if !timesOK || !subOK || !onlyStockGameplayParams(params, "times", "sub_id") {
			return bad
		}
		return waveE14AAnswer(dispatcher.Service.DarkDraw(ctx, actor, app.DarkDrawRequest{Times: times, SubID: sub}, op))
	case PolarNightDarkExtraMID:
		sub, ok := waveE14ASubPool(params)
		if !ok || !onlyStockGameplayParams(params, "sub_id") {
			return bad
		}
		return waveE14AAnswer(dispatcher.Service.DarkExtra(ctx, actor, app.DarkExtraRequest{SubID: sub}, op))
	case PolarNightBossStartMID:
		request, ok := waveE14ABossStart(params)
		if !ok {
			return bad
		}
		return waveE14AAnswer(dispatcher.Service.BossStart(ctx, actor, request, op))
	case PolarNightBossResultMID:
		request, ok := waveE14ABossResult(params)
		if !ok {
			return bad
		}
		return waveE14AAnswer(dispatcher.Service.BossResult(ctx, actor, request, op))
	case PolarNightBossAwardMID:
		index, ok := topFloorInteger(params, "idx", true)
		if !ok || !onlyStockGameplayParams(params, "idx") {
			return bad
		}
		return waveE14AAnswer(dispatcher.Service.BossGetAward(ctx, actor, app.BossAwardRequest{Index: index}, op))
	}
	return bad
}

func waveE14AAnswer(body map[string]any, err error) httpedge.Response {
	if err != nil {
		return failureFromRows(waveE14AFailureRows, err)
	}
	return okI5(body)
}

// waveE14AMapStart reads SelectTeamNewWindow's 2882.
func waveE14AMapStart(params map[string]any) (app.MapStartRequest, bool) {
	campaign, campaignOK := topFloorInteger(params, "campaign_id", true)
	formation, formationOK := topFloorFormation(params["formation"])
	pet, petOK := topFloorInteger(params, "pet_id", false)
	if !campaignOK || !formationOK || !petOK || !waveE14ARentParams(params) {
		return app.MapStartRequest{}, false
	}
	if !onlyStockGameplayParams(params, append(waveE14ARentKeys(), "campaign_id", "formation", "pet_id")...) {
		return app.MapStartRequest{}, false
	}
	return app.MapStartRequest{CampaignID: campaign, Formation: formation, PetID: pet}, true
}

// waveE14AMapResult reads BattleCreate's 2883: the reviewed formation arrives
// as partner_ids, not as the start fight's pipe string.
func waveE14AMapResult(params map[string]any) (app.MapResultRequest, bool) {
	campaign, campaignOK := topFloorInteger(params, "campaign_id", true)
	star, starOK := topFloorInteger(params, "star", true)
	pet, petOK := topFloorInteger(params, "pet_id", false)
	formation, formationErr := decodeHeroFumoMaterials(params["partner_ids"])
	if !campaignOK || !starOK || !petOK || formationErr != nil {
		return app.MapResultRequest{}, false
	}
	if !onlyStockGameplayParams(params, "campaign_id", "star", "partner_ids", "pet_id") {
		return app.MapResultRequest{}, false
	}
	return app.MapResultRequest{CampaignID: campaign, Star: star, Formation: formation, PetID: pet}, true
}

// waveE14ABossStart reads SelectTeamNewWindow's 2893.
func waveE14ABossStart(params map[string]any) (app.BossStartRequest, bool) {
	formation, formationOK := topFloorFormation(params["formation"])
	pet, petOK := topFloorInteger(params, "pet_id", false)
	if !formationOK || !petOK || !waveE14ARentParams(params) {
		return app.BossStartRequest{}, false
	}
	if !onlyStockGameplayParams(params, append(waveE14ARentKeys(), "formation", "pet_id")...) {
		return app.BossStartRequest{}, false
	}
	return app.BossStartRequest{Formation: formation, PetID: pet}, true
}

// waveE14ABossResult reads BattleCreate's 2894: damage is the float the battle
// reports, and the hero rent pair rides along.
func waveE14ABossResult(params map[string]any) (app.BossResultRequest, bool) {
	star, starOK := topFloorInteger(params, "star", true)
	damage, damageOK := waveE14ADamage(params["damage"])
	formation, formationOK := topFloorFormation(params["formation"])
	pet, petOK := topFloorInteger(params, "pet_id", false)
	if !starOK || !damageOK || !formationOK || !petOK || !waveE14ARentParams(params) {
		return app.BossResultRequest{}, false
	}
	if !onlyStockGameplayParams(params, append(waveE14ARentKeys(), "star", "damage", "formation", "pet_id")...) {
		return app.BossResultRequest{}, false
	}
	return app.BossResultRequest{Star: star, Damage: damage, Formation: formation, PetID: pet}, true
}

// waveE14ATimes reads the 1/10 draw size of 2887, 2889 and 2890.
func waveE14ATimes(params map[string]any) (int64, bool) {
	return topFloorInteger(params, "times", true)
}

// waveE14ASubPool reads the dark gacha's sub_id of 2890 and 2891.
func waveE14ASubPool(params map[string]any) (int64, bool) {
	return topFloorInteger(params, "sub_id", true)
}

func waveE14ADamage(raw any) (int64, bool) {
	value, err := strconv.ParseFloat(fmt.Sprint(raw), 64)
	if err != nil || math.IsNaN(value) || math.IsInf(value, 0) || value < 0 {
		return 0, false
	}
	if value >= float64(d.DamageCap) {
		return d.DamageCap, true
	}
	return int64(value), true
}

// waveE14ARentKeys are every rent key both start endpoints and the boss result
// may carry: the client sends either the pet or the pet_id family, and the
// hero pair from handleRentParams.
func waveE14ARentKeys() []string {
	return []string{
		"rent_pet_player", "rent_pet", "rent_pet_player_id", "rent_pet_id",
		"rent_player_id", "rent_formation", "rent_hero_player", "rent_hero_id",
	}
}

// waveE14ARentParams validates each optional rent pair the client may send:
// both keys or neither, and each id well formed.
func waveE14ARentParams(params map[string]any) bool {
	if !waveE14APair(params, "rent_player_id", "rent_formation") {
		return false
	}
	if !waveE14APair(params, "rent_hero_player", "rent_hero_id") {
		return false
	}
	petPlayers := waveE14APresent(params, "rent_pet_player", "rent_pet_player_id")
	petUnits := waveE14APresent(params, "rent_pet", "rent_pet_id")
	if len(petPlayers) != len(petUnits) {
		return false
	}
	for index := range petPlayers {
		player, playerOK := topFloorIdentifier(params[petPlayers[index]], true)
		unit, unitOK := topFloorIdentifier(params[petUnits[index]], true)
		if !playerOK || !unitOK || player < 0 || unit <= 0 {
			return false
		}
	}
	return true
}

// waveE14APair accepts one optional two-key pair.
func waveE14APair(params map[string]any, playerKey, unitKey string) bool {
	playerRaw, hasPlayer := params[playerKey]
	unitRaw, hasUnit := params[unitKey]
	if hasPlayer != hasUnit {
		return false
	}
	if !hasPlayer {
		return true
	}
	player, playerOK := topFloorInteger(map[string]any{playerKey: playerRaw}, playerKey, true)
	unit, unitOK := topFloorIdentifier(unitRaw, true)
	return playerOK && unitOK && player > 0 && unit > 0
}

// waveE14APresent returns the present keys in their argument order.
func waveE14APresent(params map[string]any, keys ...string) []string {
	out := make([]string, 0, len(keys))
	for _, key := range keys {
		if raw, present := params[key]; present && raw != nil {
			out = append(out, key)
		}
	}
	return out
}

var waveE14AFailureRows = []failureRow{
	{match: appevents.ErrClaimMalformed, class: failureMalformed, detail: "wave_e14a_invalid_parameter"},
	{match: appevents.ErrClaimRejected, class: failureRefusal, code: unprovenRefusalCode},
	{match: economy.ErrInsufficientBalance, class: failureRefusal, balance: true},
	{match: appevents.ErrUnavailable, class: failureUnavailable},
}
