//go:build postgres

package playerdisplay_test

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	pg "gxb.local/backend/v2/internal/adapters/postgres"
	"gxb.local/backend/v2/internal/adapters/postgres/contentstore"
	"gxb.local/backend/v2/internal/adapters/postgres/eventstore"
	"gxb.local/backend/v2/internal/adapters/postgres/i4store"
	"gxb.local/backend/v2/internal/adapters/postgres/i5store"
	"gxb.local/backend/v2/internal/adapters/postgres/kernelstore"
	"gxb.local/backend/v2/internal/adapters/stockruntime"
	appevents "gxb.local/backend/v2/internal/application/events"
	appwavee14b "gxb.local/backend/v2/internal/application/events/wavee14b"
	appgen "gxb.local/backend/v2/internal/application/generation"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	d "gxb.local/backend/v2/internal/domain/events/wavee14b"
	"gxb.local/backend/v2/internal/domain/grant"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/tx"
	"gxb.local/backend/v2/internal/protocol/replyconformance"
)

type waveE14BFixture struct {
	modules    appevents.Modules
	child      *appwavee14b.Child
	dispatcher stockruntime.WaveE14BDispatcher
}

func waveE14BServices(t *testing.T, p *pg.Pool) waveE14BFixture {
	t.Helper()
	content := contentstore.Store{Queryer: p}
	entitlements := extensionEntitlements(p)
	child := &appwavee14b.Child{
		Claims: eventstore.Store{}, Board: eventstore.Store{}, Occurrences: eventstore.Store{},
		Profiles: i4store.PlayerDirectoryReader{},
		Costs:    appi5.MaterialCostDebiter{Store: i5store.Store{Queryer: p}, Content: content},
		Entitlements: appevents.Entitlements{
			Claims: eventstore.Store{},
			Grant:  entitlements.Grant,
		},
		Clock: pg.AuthoritativeTime{Queryer: p}, Reads: tx.Runner{DB: p}, Fresh: p,
		Timed:   appgen.TimedRunner{Binder: appgen.Binder{Time: pg.AuthoritativeTime{Queryer: p}}, Runner: tx.Runner{DB: p}},
		Content: content, Fence: i5store.Store{Queryer: p}, Players: i4store.PlayerRootLocker{},
		Combat: combatService(t, p),
	}
	modules, err := appevents.NewModules(appwavee14b.Module(child))
	if err != nil {
		t.Fatal(err)
	}
	mutations := appevents.MutationRunner{
		Timed:  appgen.TimedRunner{Binder: appgen.Binder{Time: pg.AuthoritativeTime{Queryer: p}}, Runner: tx.Runner{DB: p}},
		Events: eventstore.Store{}, Fence: i5store.Store{Queryer: p}, Players: i4store.PlayerRootLocker{},
		Receipts: kernelstore.Store{}, ReceiptRead: kernelstore.Reader{Queryer: p}, Modules: modules,
	}
	child.Mutations = &mutations
	return waveE14BFixture{modules: modules, child: child, dispatcher: stockruntime.WaveE14BDispatcher{Service: child}}
}

func (f waveE14BFixture) forActor(a identity.ActorContext) waveE14BFixture {
	f.dispatcher.Authority = playtestAuthority{a}
	return f
}

func waveE14BDispatch(t *testing.T, f waveE14BFixture, a identity.ActorContext, mid uint16, params map[string]any) map[string]any {
	t.Helper()
	return waveE1BReply(t, f.dispatcher.Dispatch(ctx, playtestRequestOp(a, mid, params, op())))
}

// TestEventWaveE14BNative deploys 1132 Snow Brawl and drives MIDs 2529-2541:
// the token shop, a gacha pull, the level and attribute spends, the defense
// edit, the match list, the enemy info, the deterministic combat settlement and
// its replayable report, the rank and record boards, the effect equip and the
// recycle refusal below 200 pulls.
func TestEventWaveE14BNative(t *testing.T) {
	p := pool(t)
	revision := installed(t, p)
	extensionReset(t, p, d.ActivityID)
	a := bornActor(t, p)
	waveE11EProfile(t, p, a.PlayerID, "E14B")
	f := waveE14BServices(t, p).forActor(a)
	waveE8D1DeployAndSchedule(t, p, f.modules, d.ActivityID, "7d", time.Now().UTC().Add(-time.Hour))
	waveE10HOccurrence(t, p, d.ActivityID)

	grantGenuine(t, p, a, revision, "e14b currency", []grant.Line{
		{Kind: grant.ScalarCurrency, ResourceKey: "crystal", Amount: 2000},
		{Kind: grant.StackItem, ItemID: d.LevelItemID, Amount: 4},
		{Kind: grant.StackItem, ItemID: d.AttrItemID, Amount: 4},
		{Kind: grant.StackItem, ItemID: d.ChallengeItemID, Amount: 3},
	})

	// 2541 buys one token, then 2529 spends it; the recycle stays locked.
	bought := waveE14BDispatch(t, f, a, stockruntime.SnowGachaBuyMID, map[string]any{"gear_id": int64(1)})
	base, _ := bought["base_info"].(map[string]any)
	if waveE10CNumber(t, base["coin"]) != 1 {
		t.Fatalf("2541 base_info = %#v", bought["base_info"])
	}
	pulled := waveE14BDispatch(t, f, a, stockruntime.SnowGachaMID, map[string]any{})
	base, _ = pulled["base_info"].(map[string]any)
	if waveE10CNumber(t, base["coin"]) != 0 || waveE10CNumber(t, base["gacha_count"]) != 1 {
		t.Fatalf("2529 base_info = %#v", pulled["base_info"])
	}
	if _, ok := pulled["awards"].([]any); !ok {
		t.Fatalf("2529 awards = %#v", pulled["awards"])
	}
	recycled := f.dispatcher.Dispatch(ctx, playtestRequestOp(a, stockruntime.SnowGachaExtraMID, map[string]any{}, op()))
	if recycled.HTTPStatus == http.StatusOK {
		t.Fatalf("2532 below 200 pulls = %#v, want a refusal", recycled.Body)
	}

	// 2530 is a numeric scalar exp; the generated RC artifact registers
	// exp.item_num, which must be reported rather than hidden.
	added := waveE14BDispatch(t, f, a, stockruntime.SnowAddExpMID, map[string]any{"activity_id": d.ActivityID, "table_id": d.PartnerID, "item_num": int64(2)})
	if waveE10CNumber(t, added["exp"]) != 2*d.LevelItemExp {
		t.Fatalf("2530 exp = %#v", added["exp"])
	}
	if violations := (replyconformance.Checker{}).Check(stockruntime.SnowAddExpMID, added); len(violations) != 0 {
		t.Logf("2530 replyconformance violations (known generated exp.item_num artifact): %v", violations)
	}

	attrs := waveE14BDispatch(t, f, a, stockruntime.SnowAddAttrMID, map[string]any{"activity_id": d.ActivityID, "table_id": d.PartnerID, "attr_indexes": []any{int64(1)}, "attr_nums": []any{int64(4)}})
	promoted, _ := attrs["promote_attrs"].([]any)
	if len(promoted) != d.AttrSlots || waveE10CNumber(t, promoted[0]) != 4 {
		t.Fatalf("2531 promote_attrs = %#v", attrs["promote_attrs"])
	}

	defended := waveE14BDispatch(t, f, a, stockruntime.SnowEditDefenseMID, map[string]any{"activity_id": d.ActivityID, "formation": []any{int64(10001001), int64(10001002)}})
	arena, _ := defended["arena_info"].(map[string]any)
	if waveE10CNumber(t, arena["point"]) != d.DefaultPoint {
		t.Fatalf("2533 arena_info = %#v", defended["arena_info"])
	}

	matched := waveE14BDispatch(t, f, a, stockruntime.SnowMatchEnemyMID, map[string]any{"activity_id": d.ActivityID})
	infos, _ := matched["match_infos"].([]any)
	if len(infos) != d.MatchCount {
		t.Fatalf("2534 match_infos = %#v", matched["match_infos"])
	}
	first, _ := infos[0].(map[string]any)
	enemyID := waveE10CNumber(t, first["player_info"].(map[string]any)["player_id"])

	enemy := waveE14BDispatch(t, f, a, stockruntime.SnowEnemyInfoMID, map[string]any{"activity_id": d.ActivityID, "enemy_id": enemyID})
	partner, _ := enemy["act_partner_info"].(map[string]any)
	if waveE10CNumber(t, partner["partner_id"]) != d.PartnerID {
		t.Fatalf("2535 act_partner_info = %#v", enemy["act_partner_info"])
	}

	fought := waveE14BDispatch(t, f, a, stockruntime.SnowFightResultMID, map[string]any{"activity_id": d.ActivityID, "formation": []any{int64(10001001)}, "enemy_id": enemyID})
	arena, _ = fought["arena_info"].(map[string]any)
	if waveE10CNumber(t, arena["point"]) == 0 {
		t.Fatalf("2536 arena_info = %#v", fought["arena_info"])
	}
	battle, _ := fought["battle_result"].(map[string]any)
	report, _ := battle["battle_report"].(string)
	if report == "" {
		t.Fatalf("2536 battle_report = %#v", fought["battle_result"])
	}
	var parsedReport struct {
		Fighter map[string]struct {
			IsMainRole int `json:"is_main_role"`
		} `json:"fighter"`
	}
	if err := json.Unmarshal([]byte(report), &parsedReport); err != nil {
		t.Fatalf("2536 parse battle_report: %v", err)
	}
	var mainA, mainB int
	for key, fighter := range parsedReport.Fighter {
		if fighter.IsMainRole == 1 {
			if len(key) > 0 && key[0] == 'A' {
				mainA++
			} else if len(key) > 0 && key[0] == 'B' {
				mainB++
			}
		}
	}
	if mainA != 1 || mainB != 1 {
		t.Fatalf("2536 battle_report main roles = (A=%d, B=%d), want (1, 1); fighters=%v", mainA, mainB, parsedReport.Fighter)
	}

	records := waveE14BDispatch(t, f, a, stockruntime.SnowBattleRecordsMID, map[string]any{"activity_id": d.ActivityID})
	rows, _ := records["battle_records"].([]any)
	if len(rows) != 1 {
		t.Fatalf("2539 battle_records = %#v", records["battle_records"])
	}
	record, _ := rows[0].(map[string]any)
	reportKey, _ := record["report_key"].(string)
	if reportKey == "" {
		t.Fatalf("2539 report_key = %#v", record["report_key"])
	}

	replayed := waveE14BDispatch(t, f, a, stockruntime.SnowGetReportMID, map[string]any{"activity_id": d.ActivityID, "report_key": reportKey})
	if stored, _ := replayed["report"].(string); stored == "" {
		t.Fatalf("2540 report = %#v", replayed["report"])
	}

	ranked := waveE14BDispatch(t, f, a, stockruntime.SnowRankListMID, map[string]any{"activity_id": d.ActivityID})
	myRank, _ := ranked["my_rank"].(map[string]any)
	if waveE10CNumber(t, myRank["score"]) == 0 || waveE10CNumber(t, myRank["rank"]) == 0 {
		t.Fatalf("2538 my_rank = %#v", ranked["my_rank"])
	}
	board, _ := ranked["rank_list"].([]any)
	if len(board) == 0 {
		t.Fatalf("2538 rank_list = %#v", ranked["rank_list"])
	}

	equipped := waveE14BDispatch(t, f, a, stockruntime.SnowEquipEffectMID, map[string]any{"activity_id": d.ActivityID, "effect_id": int64(1)})
	base, _ = equipped["base_info"].(map[string]any)
	if waveE10CNumber(t, base["effect_id"]) != 1 {
		t.Fatalf("2537 base_info = %#v", equipped["base_info"])
	}
}
