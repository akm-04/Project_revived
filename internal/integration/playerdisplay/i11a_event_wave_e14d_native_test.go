//go:build postgres

package playerdisplay_test

import (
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
	appwavee14d "gxb.local/backend/v2/internal/application/events/wavee14d"
	appgen "gxb.local/backend/v2/internal/application/generation"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	d "gxb.local/backend/v2/internal/domain/events/wavee14d"
	"gxb.local/backend/v2/internal/domain/grant"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/tx"
	"gxb.local/backend/v2/internal/protocol/replyconformance"
)

type waveE14DFixture struct {
	modules    appevents.Modules
	child      *appwavee14d.Child
	dispatcher stockruntime.WaveE14DDispatcher
}

func waveE14DServices(t *testing.T, p *pg.Pool) waveE14DFixture {
	t.Helper()
	content := contentstore.Store{Queryer: p}
	values := i5store.Store{Queryer: p}
	child := &appwavee14d.Child{
		Claims: eventstore.Store{}, Board: eventstore.Store{}, Occurrences: eventstore.Store{},
		Directory: i4store.PlayerDirectoryReader{}, Inventory: values,
		Costs:        appi5.MaterialCostDebiter{Store: values, Content: content},
		Catalogue:    eventstore.ContentCatalogue{},
		Mail:         appi5.SettlementMail{Store: values},
		Entitlements: extensionEntitlements(p),
		Clock:        pg.AuthoritativeTime{Queryer: p}, Reads: tx.Runner{DB: p},
	}
	modules, err := appevents.NewModules(appwavee14d.Module(child))
	if err != nil {
		t.Fatal(err)
	}
	mutations := appevents.MutationRunner{
		Timed:  appgen.TimedRunner{Binder: appgen.Binder{Time: pg.AuthoritativeTime{Queryer: p}}, Runner: tx.Runner{DB: p}},
		Events: eventstore.Store{}, Fence: values, Players: i4store.PlayerRootLocker{},
		Receipts: kernelstore.Store{}, ReceiptRead: kernelstore.Reader{Queryer: p}, Modules: modules,
	}
	child.Mutations = &mutations
	return waveE14DFixture{modules: modules, child: child}
}

func (f waveE14DFixture) forActor(a identity.ActorContext) waveE14DFixture {
	authority := playtestAuthority{a}
	f.dispatcher = stockruntime.WaveE14DDispatcher{Authority: authority, Service: f.child}
	return f
}

func waveE14DCheck(t *testing.T, mid uint16, body map[string]any) map[string]any {
	t.Helper()
	if violations := (replyconformance.Checker{}).Check(mid, body); len(violations) != 0 {
		t.Fatalf("MID %d reply conformance: %v", mid, violations)
	}
	return body
}

// TestEventWaveE14DNative deploys 1232 through the production deploy/schedule
// flow, then drives the dashboard, the monopoly die, the boss lifecycle, the
// capsule and the party board.
func TestEventWaveE14DNative(t *testing.T) {
	p := pool(t)
	revision := installed(t, p)
	extensionReset(t, p, d.ActivityID)
	a := bornActor(t, p)
	waveE11EProfile(t, p, a.PlayerID, "E14D")
	f := waveE14DServices(t, p).forActor(a)
	waveE8D1DeployAndSchedule(t, p, f.modules, d.ActivityID, "7d", time.Now().UTC().Add(-time.Hour))
	grantGenuine(t, p, a, revision, "e14d crystal", []grant.Line{{Kind: grant.ScalarCurrency, ResourceKey: "crystal", Amount: 100000}})

	info := waveE14DCheck(t, 3040, waveE1BReply(t, f.dispatcher.Dispatch(ctx, playtestRequestOp(a, 3040, map[string]any{}, op()))))
	mono, _ := info["mono_info"].(map[string]any)
	if waveE10CNumber(t, mono["pos"]) != 1 || waveE10CNumber(t, mono["move_time"]) != 5 {
		t.Fatalf("3040 mono_info = %#v", mono)
	}
	boss, _ := info["boss_info"].(map[string]any)
	if waveE10CNumber(t, boss["challenge_time"]) != 5 || waveE10CNumber(t, boss["stage"]) != 1 {
		t.Fatalf("3040 boss_info = %#v", boss)
	}

	moved := waveE14DCheck(t, 3045, waveE1BReply(t, f.dispatcher.Dispatch(ctx, playtestRequestOp(a, 3045, map[string]any{}, op()))))
	if rows := waveE11EList(t, moved["move_info"]); len(rows) == 0 {
		t.Fatalf("3045 move_info = %#v", moved)
	}

	started := waveE14DCheck(t, 3046, waveE1BReply(t, f.dispatcher.Dispatch(ctx, playtestRequestOp(a, 3046, map[string]any{"formation": "111"}, op()))))
	if waveE10CNumber(t, started["is_fighting"]) != 1 {
		t.Fatalf("3046 = %#v", started)
	}
	formation := "111"
	result := waveE14DCheck(t, 3047, waveE1BReply(t, f.dispatcher.Dispatch(ctx, playtestRequestOp(a, 3047, map[string]any{"formation": formation, "damage": float64(1000000)}, op()))))
	if _, ok := result["awards"]; !ok {
		t.Fatalf("3047 = %#v", result)
	}
	repeat := waveE14DCheck(t, 3047, waveE1BReply(t, f.dispatcher.Dispatch(ctx, playtestRequestOp(a, 3047, map[string]any{"formation": formation, "damage": float64(1000000)}, op()))))
	if waveE10CNumber(t, repeat["error_code"]) != 30005 || len(waveE1BAwards(t, repeat["awards"])) != 0 {
		t.Fatalf("repeat 3047 = %#v", repeat)
	}
	bossInfo := waveE14DCheck(t, 3052, waveE1BReply(t, f.dispatcher.Dispatch(ctx, playtestRequestOp(a, 3052, map[string]any{}, op()))))
	if waveE10CNumber(t, bossInfo["point"]) <= 0 {
		t.Fatalf("3052 point = %#v", bossInfo["point"])
	}
	award := waveE14DCheck(t, 3049, waveE1BReply(t, f.dispatcher.Dispatch(ctx, playtestRequestOp(a, 3049, map[string]any{"award_id": int64(1)}, op()))))
	if len(waveE1BAwards(t, award["awards"])) == 0 {
		t.Fatalf("3049 awarded nothing")
	}
	all := waveE14DCheck(t, 3050, waveE1BReply(t, f.dispatcher.Dispatch(ctx, playtestRequestOp(a, 3050, map[string]any{}, op()))))
	if _, ok := all["info"]; !ok {
		t.Fatalf("3050 = %#v", all)
	}
	rank := waveE14DCheck(t, 3051, waveE1BReply(t, f.dispatcher.Dispatch(ctx, playtestRequestOp(a, 3051, map[string]any{}, op()))))
	if waveE10CNumber(t, rank["self_rank"]) != 1 {
		t.Fatalf("3051 self_rank = %#v", rank["self_rank"])
	}

	// The capsule: buy a coin, lock the three pools, draw and reset.
	bought := waveE14DCheck(t, 3044, waveE1BReply(t, f.dispatcher.Dispatch(ctx, playtestRequestOp(a, 3044, map[string]any{"num": int64(1)}, op()))))
	_ = bought
	locked := waveE14DCheck(t, 3041, waveE1BReply(t, f.dispatcher.Dispatch(ctx, playtestRequestOp(a, 3041, map[string]any{"pool_1": "1", "pool_2": "4|5", "pool_3": "12|13|14"}, op()))))
	if len(locked) != 0 {
		t.Fatalf("3041 body = %#v", locked)
	}
	drawn := waveE14DCheck(t, 3042, waveE1BReply(t, f.dispatcher.Dispatch(ctx, playtestRequestOp(a, 3042, map[string]any{"draw_time": int64(1)}, op()))))
	if len(waveE1BAwards(t, drawn["awards"])) == 0 {
		t.Fatalf("3042 awarded nothing")
	}

	// The party board: send one gift to another player, then read 3075/3073/3074.
	b := bornActor(t, p)
	waveE11EProfile(t, p, b.PlayerID, "E14D-B")
	grantGenuine(t, p, a, revision, "e14d gift", []grant.Line{{Kind: grant.StackItem, ItemID: 50002126, Amount: 1}})
	waveE14DCheck(t, 3053, waveE1BReply(t, f.dispatcher.Dispatch(ctx, playtestRequestOp(a, 3053, map[string]any{"to_player": int64(b.PlayerID), "ids": "1", "nums": "1", "show_point": int64(500)}, op()))))
	infoB := waveE14DCheck(t, 3075, waveE1BReply(t, f.dispatcher.Dispatch(ctx, playtestRequestOp(a, 3075, map[string]any{"player_id": int64(b.PlayerID)}, op()))))
	if waveE10CNumber(t, infoB["point"]) != 500 {
		t.Fatalf("3075 point = %#v", infoB["point"])
	}
	logs := f.dispatcher.Dispatch(ctx, playtestRequestOp(b, 3073, map[string]any{}, op()))
	if logs.HTTPStatus != 200 || logs.JSON == nil {
		t.Fatalf("3073 = %#v", logs)
	}
	partyRank := waveE14DCheck(t, 3074, waveE1BReply(t, f.dispatcher.Dispatch(ctx, playtestRequestOp(a, 3074, map[string]any{}, op()))))
	if waveE10CNumber(t, partyRank["self_rank"]) != 1 {
		t.Fatalf("3074 self_rank = %#v", partyRank["self_rank"])
	}
	waveE14DCheck(t, 3054, waveE1BReply(t, f.dispatcher.Dispatch(ctx, playtestRequestOp(a, 3054, map[string]any{"award_id": int64(1)}, op()))))

	// The collection board reads the inventory; the random list is a bare array.
	collection := waveE14DCheck(t, 3076, waveE1BReply(t, f.dispatcher.Dispatch(ctx, playtestRequestOp(a, 3076, map[string]any{}, op()))))
	if status := waveE11EList(t, collection["collect_status"]); len(status) != 8 {
		t.Fatalf("3076 collect_status = %#v", status)
	}
	random := f.dispatcher.Dispatch(ctx, playtestRequestOp(a, 3078, map[string]any{}, op()))
	if random.HTTPStatus != 200 || random.JSON == nil {
		t.Fatalf("3078 = %#v", random)
	}
}
