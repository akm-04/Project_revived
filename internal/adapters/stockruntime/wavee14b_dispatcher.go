package stockruntime

import (
	"context"
	"strconv"

	appevents "gxb.local/backend/v2/internal/application/events"
	app "gxb.local/backend/v2/internal/application/events/wavee14b"
	rt "gxb.local/backend/v2/internal/application/realtimeauth"
	"gxb.local/backend/v2/internal/domain/economy"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/protocol/httpedge"
)

const (
	// SnowGachaMID is MID 2529 SNOW_GACHA (SnowGachaWindow.lua:87).
	SnowGachaMID uint16 = 2529
	// SnowAddExpMID is MID 2530 SNOW_ACTIVITY_ADD_EXP (SnowLevUpWindow.lua:142).
	SnowAddExpMID uint16 = 2530
	// SnowAddAttrMID is MID 2531 SNOW_ACTIVITY_ADD_ATTR (SnowInfoWindow.lua:761).
	SnowAddAttrMID uint16 = 2531
	// SnowGachaExtraMID is MID 2532 SNOW_GACHA_EXTRA (SnowGachaWindow.lua:138).
	SnowGachaExtraMID uint16 = 2532
	// SnowEditDefenseMID is MID 2533 SNOW_ACTIVITY_EDIT_DEFENSE (SnowSelectTeamWindow.lua:188).
	SnowEditDefenseMID uint16 = 2533
	// SnowMatchEnemyMID is MID 2534 SNOW_ACTIVITY_MATCH_ENEMY (SnowSelectEnemyWindow.lua:58).
	SnowMatchEnemyMID uint16 = 2534
	// SnowEnemyInfoMID is MID 2535 SNOW_ACTIVITY_GET_ENEMY_INFO (SnowSelectEnemyWindow.lua:80).
	SnowEnemyInfoMID uint16 = 2535
	// SnowFightResultMID is MID 2536 SNOW_ACTIVITY_FIGHT_RESULT (SnowSelectTeamWindow.lua:216).
	SnowFightResultMID uint16 = 2536
	// SnowEquipEffectMID is MID 2537 SNOW_ACTIVITY_EQUIP_EFFECT (SnowInfoWindow.lua:922).
	SnowEquipEffectMID uint16 = 2537
	// SnowRankListMID is MID 2538 SNOW_ACTIVITY_RANK_LIST (SnowActivity.lua:225).
	SnowRankListMID uint16 = 2538
	// SnowBattleRecordsMID is MID 2539 SNOW_ACTIVITY_BATTLE_RECORDS (SnowBattleWindow.lua:132).
	SnowBattleRecordsMID uint16 = 2539
	// SnowGetReportMID is MID 2540 SNOW_ACTIVITY_GET_REPORT (SnowRecordsWindow.lua:119).
	SnowGetReportMID uint16 = 2540
	// SnowGachaBuyMID is MID 2541 SNOW_GACHA_BUY (SnowGachaBuyWindow.lua:41).
	SnowGachaBuyMID uint16 = 2541
)

// WaveE14BMIDs are the thirteen dedicated wire surfaces of event 1132.
var WaveE14BMIDs = []uint16{
	SnowGachaMID, SnowAddExpMID, SnowAddAttrMID, SnowGachaExtraMID, SnowEditDefenseMID,
	SnowMatchEnemyMID, SnowEnemyInfoMID, SnowFightResultMID, SnowEquipEffectMID,
	SnowRankListMID, SnowBattleRecordsMID, SnowGetReportMID, SnowGachaBuyMID,
}

// WaveE14BPort is event 1132's application surface.
type WaveE14BPort interface {
	Gacha(context.Context, identity.ActorContext, operation.Context) (map[string]any, error)
	AddExp(context.Context, identity.ActorContext, app.AddExpRequest, operation.Context) (map[string]any, error)
	AddAttr(context.Context, identity.ActorContext, app.AddAttrRequest, operation.Context) (map[string]any, error)
	Recycle(context.Context, identity.ActorContext, operation.Context) (map[string]any, error)
	EditDefense(context.Context, identity.ActorContext, app.DefenseRequest, operation.Context) (map[string]any, error)
	Match(context.Context, identity.ActorContext, operation.Context) (map[string]any, error)
	EnemyInfo(context.Context, identity.ActorContext, app.EnemyRequest, operation.Context) (map[string]any, error)
	FightResult(context.Context, identity.ActorContext, app.FightRequest, operation.Context) (app.Response, error)
	EquipEffect(context.Context, identity.ActorContext, app.EffectRequest, operation.Context) (map[string]any, error)
	RankList(context.Context, identity.ActorContext, operation.Context) (map[string]any, error)
	BattleRecords(context.Context, identity.ActorContext, operation.Context) (map[string]any, error)
	ReplayReport(context.Context, identity.ActorContext, string, operation.Context) (map[string]any, error)
	Buy(context.Context, identity.ActorContext, app.BuyRequest, operation.Context) (map[string]any, error)
}

// WaveE14BDispatcher serves MIDs 2529-2541.
type WaveE14BDispatcher struct {
	Authority rt.GameplayAuthorityPort
	Service   WaveE14BPort
}

func (d WaveE14BDispatcher) Dispatch(ctx context.Context, req httpedge.DispatchRequest) httpedge.Response {
	actor, fail := (HeroDispatcher{Authority: d.Authority}).actor(ctx, req)
	if fail != nil {
		return *fail
	}
	if d.Service == nil {
		return failureReply(defect(nil))
	}
	params, op := req.Envelope.Params, req.Envelope.Operation
	bad := badHero("wave_e14b_invalid_parameter")
	switch req.Envelope.MID {
	case SnowGachaMID:
		if !onlyStockGameplayParams(params) {
			return bad
		}
		body, err := d.Service.Gacha(ctx, actor, op)
		if err != nil {
			return failureFromRows(waveE14BFailureRows, err)
		}
		return okI5(body)
	case SnowAddExpMID:
		request, ok := waveE14BAddExp(params)
		if !ok {
			return bad
		}
		body, err := d.Service.AddExp(ctx, actor, request, op)
		if err != nil {
			return failureFromRows(waveE14BFailureRows, err)
		}
		return okI5(body)
	case SnowAddAttrMID:
		request, ok := waveE14BAddAttr(params)
		if !ok {
			return bad
		}
		body, err := d.Service.AddAttr(ctx, actor, request, op)
		if err != nil {
			return failureFromRows(waveE14BFailureRows, err)
		}
		return okI5(body)
	case SnowGachaExtraMID:
		if !onlyStockGameplayParams(params) {
			return bad
		}
		body, err := d.Service.Recycle(ctx, actor, op)
		if err != nil {
			return failureFromRows(waveE14BFailureRows, err)
		}
		return okI5(body)
	case SnowEditDefenseMID:
		request, ok := waveE14BDefense(params)
		if !ok {
			return bad
		}
		body, err := d.Service.EditDefense(ctx, actor, request, op)
		if err != nil {
			return failureFromRows(waveE14BFailureRows, err)
		}
		return okI5(body)
	case SnowMatchEnemyMID:
		if _, ok := waveE14BActivity(params); !ok {
			return bad
		}
		body, err := d.Service.Match(ctx, actor, op)
		if err != nil {
			return failureFromRows(waveE14BFailureRows, err)
		}
		return okI5(body)
	case SnowEnemyInfoMID:
		request, ok := waveE14BEnemy(params)
		if !ok {
			return bad
		}
		body, err := d.Service.EnemyInfo(ctx, actor, request, op)
		if err != nil {
			return failureFromRows(waveE14BFailureRows, err)
		}
		return okI5(body)
	case SnowFightResultMID:
		request, ok := waveE14BFight(params)
		if !ok {
			return bad
		}
		response, err := d.Service.FightResult(ctx, actor, request, op)
		if err != nil {
			return failureFromRows(waveE14BFailureRows, err)
		}
		return okI5(response.Body)
	case SnowEquipEffectMID:
		request, ok := waveE14BEffect(params)
		if !ok {
			return bad
		}
		body, err := d.Service.EquipEffect(ctx, actor, request, op)
		if err != nil {
			return failureFromRows(waveE14BFailureRows, err)
		}
		return okI5(body)
	case SnowRankListMID:
		if _, ok := waveE14BActivity(params); !ok {
			return bad
		}
		body, err := d.Service.RankList(ctx, actor, op)
		if err != nil {
			return failureFromRows(waveE14BFailureRows, err)
		}
		return okI5(body)
	case SnowBattleRecordsMID:
		if _, ok := waveE14BActivity(params); !ok {
			return bad
		}
		body, err := d.Service.BattleRecords(ctx, actor, op)
		if err != nil {
			return failureFromRows(waveE14BFailureRows, err)
		}
		return okI5(body)
	case SnowGetReportMID:
		request, ok := waveE14BReport(params)
		if !ok {
			return bad
		}
		body, err := d.Service.ReplayReport(ctx, actor, request, op)
		if err != nil {
			return failureFromRows(waveE14BFailureRows, err)
		}
		return okI5(body)
	case SnowGachaBuyMID:
		gear, ok := topFloorInteger(params, "gear_id", true)
		if !ok || !onlyStockGameplayParams(params, "gear_id") {
			return bad
		}
		body, err := d.Service.Buy(ctx, actor, app.BuyRequest{GearID: gear}, op)
		if err != nil {
			return failureFromRows(waveE14BFailureRows, err)
		}
		return okI5(body)
	}
	return bad
}

func waveE14BActivity(params map[string]any) (int64, bool) {
	activity, ok := topFloorInteger(params, "activity_id", true)
	return activity, ok && onlyStockGameplayParams(params, "activity_id")
}

func waveE14BAddExp(params map[string]any) (app.AddExpRequest, bool) {
	activity, activityOK := topFloorInteger(params, "activity_id", true)
	table, tableOK := topFloorInteger(params, "table_id", true)
	itemNum, itemNumOK := topFloorInteger(params, "item_num", true)
	allowed := onlyStockGameplayParams(params, "activity_id", "table_id", "item_num")
	if !allowed || !activityOK || !tableOK || !itemNumOK {
		return app.AddExpRequest{}, false
	}
	return app.AddExpRequest{ActivityID: activity, TableID: table, ItemNum: itemNum}, true
}

func waveE14BAddAttr(params map[string]any) (app.AddAttrRequest, bool) {
	activity, activityOK := topFloorInteger(params, "activity_id", true)
	table, tableOK := topFloorInteger(params, "table_id", true)
	indexes, indexesErr := int64List(params, "attr_indexes")
	nums, numsErr := int64List(params, "attr_nums")
	allowed := onlyStockGameplayParams(params, "activity_id", "table_id", "attr_indexes", "attr_nums")
	if !allowed || !activityOK || !tableOK || indexesErr != nil || numsErr != nil || len(indexes) == 0 || len(indexes) != len(nums) {
		return app.AddAttrRequest{}, false
	}
	return app.AddAttrRequest{ActivityID: activity, TableID: table, Indexes: indexes, Nums: nums}, true
}

func waveE14BDefense(params map[string]any) (app.DefenseRequest, bool) {
	activity, activityOK := topFloorInteger(params, "activity_id", true)
	formation, formationErr := int64List(params, "formation")
	allowed := onlyStockGameplayParams(params, "activity_id", "formation")
	if !allowed || !activityOK || formationErr != nil || len(formation) == 0 {
		return app.DefenseRequest{}, false
	}
	return app.DefenseRequest{ActivityID: activity, Formation: formation}, true
}

func waveE14BEnemyID(p map[string]any, key string) (int64, bool) {
	raw, present := p[key]
	if !present || raw == nil {
		return 0, false
	}
	n, err := feedbackInteger(raw, -9007199254740991, 9007199254740991)
	return n, err == nil && n != 0
}

func waveE14BEnemy(params map[string]any) (app.EnemyRequest, bool) {
	activity, activityOK := topFloorInteger(params, "activity_id", true)
	enemy, enemyOK := waveE14BEnemyID(params, "enemy_id")
	allowed := onlyStockGameplayParams(params, "activity_id", "enemy_id")
	if !allowed || !activityOK || !enemyOK {
		return app.EnemyRequest{}, false
	}
	return app.EnemyRequest{ActivityID: activity, EnemyID: enemy}, true
}

func waveE14BFight(params map[string]any) (app.FightRequest, bool) {
	activity, activityOK := topFloorInteger(params, "activity_id", true)
	formation, formationErr := int64List(params, "formation")
	enemy, enemyOK := waveE14BEnemyID(params, "enemy_id")
	allowed := onlyStockGameplayParams(params, "activity_id", "formation", "enemy_id")
	if !allowed || !activityOK || formationErr != nil || len(formation) == 0 || !enemyOK {
		return app.FightRequest{}, false
	}
	return app.FightRequest{ActivityID: activity, Formation: formation, EnemyID: enemy}, true
}

func waveE14BEffect(params map[string]any) (app.EffectRequest, bool) {
	activity, activityOK := topFloorInteger(params, "activity_id", true)
	effect, effectOK := topFloorInteger(params, "effect_id", true)
	allowed := onlyStockGameplayParams(params, "activity_id", "effect_id")
	if !allowed || !activityOK || !effectOK {
		return app.EffectRequest{}, false
	}
	return app.EffectRequest{ActivityID: activity, EffectID: effect}, true
}

// waveE14BReport reads the report key as the stock client echoes it: a string
// from the record row, or a bare integer.
func waveE14BReport(params map[string]any) (string, bool) {
	_, activityOK := topFloorInteger(params, "activity_id", true)
	raw, present := params["report_key"]
	if !activityOK || !present || raw == nil || !onlyStockGameplayParams(params, "activity_id", "report_key") {
		return "", false
	}
	switch value := raw.(type) {
	case string:
		if value == "" {
			return "", false
		}
		return value, true
	default:
		number, ok := topFloorInteger(params, "report_key", true)
		if !ok {
			return "", false
		}
		return strconv.FormatInt(number, 10), true
	}
}

var waveE14BFailureRows = []failureRow{
	{match: appevents.ErrClaimMalformed, class: failureMalformed, detail: "wave_e14b_invalid_parameter"},
	{match: appevents.ErrClaimRejected, class: failureRefusal, code: unprovenRefusalCode},
	{match: economy.ErrInsufficientBalance, class: failureRefusal, balance: true},
	{match: appevents.ErrUnavailable, class: failureUnavailable},
}
