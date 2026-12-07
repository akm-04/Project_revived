package stockruntime

import (
	"context"
	"testing"
	"time"

	app "gxb.local/backend/v2/internal/application/events/wavee14b"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/operation"
)

// snowBrawlPort records which MID reached the application surface.
type snowBrawlPort struct {
	calls  map[string]int
	report string
}

func (p *snowBrawlPort) hit(name string) (map[string]any, error) {
	if p.calls == nil {
		p.calls = map[string]int{}
	}
	p.calls[name]++
	return map[string]any{"ok": name}, nil
}

func (p *snowBrawlPort) Gacha(context.Context, identity.ActorContext, operation.Context) (map[string]any, error) {
	return p.hit("gacha")
}
func (p *snowBrawlPort) AddExp(_ context.Context, _ identity.ActorContext, request app.AddExpRequest, _ operation.Context) (map[string]any, error) {
	p.report = string(rune('0' + request.ItemNum))
	return p.hit("add_exp")
}
func (p *snowBrawlPort) AddAttr(_ context.Context, _ identity.ActorContext, request app.AddAttrRequest, _ operation.Context) (map[string]any, error) {
	p.report = string(rune('0' + len(request.Indexes)))
	return p.hit("add_attr")
}
func (p *snowBrawlPort) Recycle(context.Context, identity.ActorContext, operation.Context) (map[string]any, error) {
	return p.hit("recycle")
}
func (p *snowBrawlPort) EditDefense(_ context.Context, _ identity.ActorContext, request app.DefenseRequest, _ operation.Context) (map[string]any, error) {
	p.report = string(rune('0' + len(request.Formation)))
	return p.hit("defense")
}
func (p *snowBrawlPort) Match(context.Context, identity.ActorContext, operation.Context) (map[string]any, error) {
	return p.hit("match")
}
func (p *snowBrawlPort) EnemyInfo(_ context.Context, _ identity.ActorContext, request app.EnemyRequest, _ operation.Context) (map[string]any, error) {
	p.report = string(rune('0' + request.EnemyID))
	return p.hit("enemy")
}
func (p *snowBrawlPort) FightResult(_ context.Context, _ identity.ActorContext, request app.FightRequest, _ operation.Context) (app.Response, error) {
	body, err := p.hit("fight")
	p.report = string(rune('0' + request.EnemyID))
	return app.Response{Body: body}, err
}
func (p *snowBrawlPort) EquipEffect(_ context.Context, _ identity.ActorContext, request app.EffectRequest, _ operation.Context) (map[string]any, error) {
	p.report = string(rune('0' + request.EffectID))
	return p.hit("effect")
}
func (p *snowBrawlPort) RankList(context.Context, identity.ActorContext, operation.Context) (map[string]any, error) {
	return p.hit("rank")
}
func (p *snowBrawlPort) BattleRecords(context.Context, identity.ActorContext, operation.Context) (map[string]any, error) {
	return p.hit("records")
}
func (p *snowBrawlPort) ReplayReport(_ context.Context, _ identity.ActorContext, key string, _ operation.Context) (map[string]any, error) {
	p.report = key
	return p.hit("report")
}
func (p *snowBrawlPort) Buy(_ context.Context, _ identity.ActorContext, request app.BuyRequest, _ operation.Context) (map[string]any, error) {
	p.report = string(rune('0' + request.GearID))
	return p.hit("buy")
}

func TestWaveE14BRoutesEveryMID(t *testing.T) {
	const activity = int64(1132)
	cases := []struct {
		mid    uint16
		params map[string]any
		want   string
	}{
		{SnowGachaMID, map[string]any{}, "gacha"},
		{SnowAddExpMID, map[string]any{"activity_id": activity, "table_id": int64(70001002), "item_num": int64(1)}, "add_exp"},
		{SnowAddAttrMID, map[string]any{"activity_id": activity, "table_id": int64(70001002), "attr_indexes": []any{int64(1)}, "attr_nums": []any{int64(2)}}, "add_attr"},
		{SnowGachaExtraMID, map[string]any{}, "recycle"},
		{SnowEditDefenseMID, map[string]any{"activity_id": activity, "formation": []any{int64(31), int64(32)}}, "defense"},
		{SnowMatchEnemyMID, map[string]any{"activity_id": activity}, "match"},
		{SnowEnemyInfoMID, map[string]any{"activity_id": activity, "enemy_id": int64(5)}, "enemy"},
		{SnowFightResultMID, map[string]any{"activity_id": activity, "formation": []any{int64(31)}, "enemy_id": int64(5)}, "fight"},
		{SnowEquipEffectMID, map[string]any{"activity_id": activity, "effect_id": int64(1)}, "effect"},
		{SnowRankListMID, map[string]any{"activity_id": activity}, "rank"},
		{SnowBattleRecordsMID, map[string]any{"activity_id": activity}, "records"},
		{SnowGetReportMID, map[string]any{"activity_id": activity, "report_key": "7"}, "report"},
		{SnowGachaBuyMID, map[string]any{"gear_id": int64(1)}, "buy"},
	}
	for _, testCase := range cases {
		port := &snowBrawlPort{}
		dispatcher := WaveE14BDispatcher{Authority: httpAuthority{actorForHTTP(t)}, Service: port}
		response := dispatcher.Dispatch(context.Background(), activityReq(testCase.mid, testCase.params, time.Unix(10, 0).UTC()))
		if response.HTTPStatus != 200 {
			t.Fatalf("MID %d: %+v", testCase.mid, response)
		}
		if port.calls[testCase.want] != 1 {
			t.Fatalf("MID %d reached %v, want %s", testCase.mid, port.calls, testCase.want)
		}
	}
}

func TestWaveE14BRejectsUnknownParams(t *testing.T) {
	port := &snowBrawlPort{}
	dispatcher := WaveE14BDispatcher{Authority: httpAuthority{actorForHTTP(t)}, Service: port}
	response := dispatcher.Dispatch(context.Background(), activityReq(SnowGetReportMID, map[string]any{"activity_id": int64(1132), "report_key": "7", "invented": int64(1)}, time.Unix(10, 0).UTC()))
	if response.HTTPStatus == 200 || port.calls["report"] != 0 {
		t.Fatalf("an unknown parameter was accepted: %+v", response)
	}
}

func TestWaveE14BDecodesRequests(t *testing.T) {
	addExp, ok := waveE14BAddExp(map[string]any{"activity_id": int64(1132), "table_id": int64(70001002), "item_num": int64(3)})
	if !ok || addExp.ItemNum != 3 || addExp.TableID != 70001002 {
		t.Fatalf("add exp = %+v %v", addExp, ok)
	}
	addAttr, ok := waveE14BAddAttr(map[string]any{"activity_id": int64(1132), "table_id": int64(70001002), "attr_indexes": []any{int64(1), int64(2)}, "attr_nums": []any{int64(1), int64(2)}})
	if !ok || len(addAttr.Indexes) != 2 || addAttr.Nums[1] != 2 {
		t.Fatalf("add attr = %+v %v", addAttr, ok)
	}
	defense, ok := waveE14BDefense(map[string]any{"activity_id": int64(1132), "formation": []any{int64(31), int64(32)}})
	if !ok || len(defense.Formation) != 2 || defense.Formation[1] != 32 {
		t.Fatalf("defense = %+v %v", defense, ok)
	}
	fight, ok := waveE14BFight(map[string]any{"activity_id": int64(1132), "formation": []any{int64(31)}, "enemy_id": int64(9)})
	if !ok || fight.EnemyID != 9 || len(fight.Formation) != 1 {
		t.Fatalf("fight = %+v %v", fight, ok)
	}
	if key, ok := waveE14BReport(map[string]any{"activity_id": int64(1132), "report_key": int64(8)}); !ok || key != "8" {
		t.Fatalf("numeric report key = %q %v", key, ok)
	}
	if _, ok := waveE14BAddExp(map[string]any{"activity_id": int64(1132), "table_id": int64(70001002)}); ok {
		t.Fatal("a missing item_num was accepted")
	}
}
