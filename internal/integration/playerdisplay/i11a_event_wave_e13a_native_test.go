//go:build postgres

package playerdisplay_test

import (
	"net/http"
	"testing"
	"time"

	pg "gxb.local/backend/v2/internal/adapters/postgres"
	"gxb.local/backend/v2/internal/adapters/postgres/contentstore"
	"gxb.local/backend/v2/internal/adapters/postgres/eventstore"
	"gxb.local/backend/v2/internal/adapters/postgres/guildstore"
	"gxb.local/backend/v2/internal/adapters/postgres/i4store"
	"gxb.local/backend/v2/internal/adapters/postgres/i5store"
	"gxb.local/backend/v2/internal/adapters/postgres/kernelstore"
	"gxb.local/backend/v2/internal/adapters/stockruntime"
	"gxb.local/backend/v2/internal/application/activitydirectory"
	appevents "gxb.local/backend/v2/internal/application/events"
	appwavee13a "gxb.local/backend/v2/internal/application/events/wavee13a"
	appgen "gxb.local/backend/v2/internal/application/generation"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	d "gxb.local/backend/v2/internal/domain/events/wavee13a"
	"gxb.local/backend/v2/internal/domain/grant"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
	"gxb.local/backend/v2/internal/protocol/replyconformance"
)

var waveE13AActivityIDs = []int64{d.ActivityNianBossID, d.ActivityThiefBossID}

type waveE13AFixture struct {
	modules    appevents.Modules
	child      *appwavee13a.Child
	activity   stockruntime.ActivityDispatcher
	dispatcher stockruntime.WaveE13ADispatcher
}

func waveE13AServices(t *testing.T, p *pg.Pool) waveE13AFixture {
	t.Helper()
	content := contentstore.Store{Queryer: p}
	entitlements := extensionEntitlements(p)
	child := &appwavee13a.Child{
		Claims: eventstore.Store{}, Board: eventstore.Store{}, Occurrences: eventstore.Store{},
		Profiles: i4store.PlayerDirectoryReader{}, Guilds: guildstore.Store{},
		Costs:      appi5.MaterialCostDebiter{Store: i5store.Store{Queryer: p}, Content: content},
		Privileges: privilegeProvider(p),
		Catalogue:  eventstore.ContentCatalogue{},
		Entitlements: appevents.Entitlements{
			Claims: eventstore.Store{},
			Grant:  entitlements.Grant,
		},
		Clock: pg.AuthoritativeTime{Queryer: p}, Reads: tx.Runner{DB: p},
	}
	modules, err := appevents.NewModules(
		appwavee13a.Module(d.ActivityNianBossID, child),
		appwavee13a.Module(d.ActivityThiefBossID, child),
	)
	if err != nil {
		t.Fatal(err)
	}
	mutations := appevents.MutationRunner{
		Timed:  appgen.TimedRunner{Binder: appgen.Binder{Time: pg.AuthoritativeTime{Queryer: p}}, Runner: tx.Runner{DB: p}},
		Events: eventstore.Store{}, Fence: i5store.Store{Queryer: p}, Players: i4store.PlayerRootLocker{},
		Receipts: kernelstore.Store{}, ReceiptRead: kernelstore.Reader{Queryer: p}, Modules: modules,
	}
	child.Mutations = &mutations
	registrations := appevents.ActivityRegistrations(eventstore.Store{}, p, nil, modules, waveE13AActivityIDs)
	registry, err := activitydirectory.NewRegistry(registrations, nil)
	if err != nil {
		t.Fatal(err)
	}
	runtime := activitydirectory.Runtime{Directory: activitydirectory.Directory{Registry: registry}, Time: pg.AuthoritativeTime{Queryer: p}}
	return waveE13AFixture{
		modules:  modules,
		child:    child,
		activity: stockruntime.ActivityDispatcher{Service: runtime, Reads: tx.Runner{DB: p}, Levels: i4store.PlayerDirectoryReader{}},
		dispatcher: stockruntime.WaveE13ADispatcher{
			Service: child,
		},
	}
}

func (f waveE13AFixture) forActor(a identity.ActorContext) waveE13AFixture {
	authority := playtestAuthority{a}
	f.activity.Authority = authority
	f.dispatcher.Authority = authority
	return f
}

func waveE13ADispatch(t *testing.T, f waveE13AFixture, a identity.ActorContext, mid uint16, params map[string]any, op operation.Context) map[string]any {
	t.Helper()
	body := waveE1BReply(t, f.dispatcher.Dispatch(ctx, playtestRequestOp(a, mid, params, op)))
	if violations := (replyconformance.Checker{}).Check(mid, body); len(violations) != 0 {
		t.Fatalf("MID %d reply conformance: %v", mid, violations)
	}
	return body
}

func waveE13ABoss(t *testing.T, body map[string]any) map[string]any {
	t.Helper()
	boss, ok := body["boss_info"].(map[string]any)
	if !ok {
		t.Fatalf("boss_info = %#v", body["boss_info"])
	}
	return boss
}

// TestEventWaveE13ANative deploys 1038 Nian Boss and 1065 Thief Boss through
// the operator commands production uses, then drives MIDs 629-635 and the MID
// 229 list: the read of both bosses, the daily purchase, the frozen attempt and
// its single settlement, the sweep, the firecracker phase flip and both boards.
func TestEventWaveE13ANative(t *testing.T) {
	p := pool(t)
	revision := installed(t, p)
	for _, activityID := range waveE13AActivityIDs {
		extensionReset(t, p, activityID)
	}
	a := bornActor(t, p)
	waveE11EProfile(t, p, a.PlayerID, "E13A")
	f := waveE13AServices(t, p).forActor(a)
	now := time.Now().UTC()
	waveE8D1DeployAndSchedule(t, p, f.modules, d.ActivityThiefBossID, "7d", now.Add(-2*time.Hour))
	waveE8D1DeployAndSchedule(t, p, f.modules, d.ActivityNianBossID, "7d", now.Add(-time.Hour))
	nianOccurrence := waveE10HOccurrence(t, p, d.ActivityNianBossID)
	thiefOccurrence := waveE10HOccurrence(t, p, d.ActivityThiefBossID)

	// MID 229 lists both compiled activities, each pointing at its own boss.
	list := waveE1BReply(t, f.activity.Dispatch(ctx, playtestRequestOp(a, 229, map[string]any{}, op())))
	if violations := (replyconformance.Checker{}).Check(229, list); len(violations) != 0 {
		t.Fatalf("MID 229 reply conformance: %v", violations)
	}
	bosses := map[int64]int64{}
	for _, entry := range waveE11EList(t, list["list"]) {
		row, _ := entry.(map[string]any)
		details, _ := row["details"].(map[string]any)
		bosses[waveE10CNumber(t, row["table_id"])] = waveE10CNumber(t, details["boss_id"])
	}
	if bosses[d.ActivityNianBossID] != 10001 || bosses[d.ActivityThiefBossID] != 10002 {
		t.Fatalf("MID 229 boss ids = %v", bosses)
	}

	// A fresh 1038 answers its five daily challenges in the fire phase.
	info := waveE13ADispatch(t, f, a, stockruntime.NianBossInfoMID, map[string]any{}, op())
	if waveE10CNumber(t, info["challenge_times"]) != 5 || waveE10CNumber(t, info["buy_times"]) != 0 ||
		waveE10CNumber(t, info["can_sweep"]) != 0 || waveE10CNumber(t, info["total_hurt"]) != 0 {
		t.Fatalf("629 fresh = %#v", info)
	}
	fresh := waveE13ABoss(t, info)
	if waveE10CNumber(t, fresh["boss_id"]) != 10001 || waveE10CNumber(t, fresh["boss_brave"]) != 0 ||
		waveE10CNumber(t, fresh["fire_num"]) != 0 || waveE10CNumber(t, fresh["period"]) != 0 {
		t.Fatalf("629 fresh boss_info = %#v", fresh)
	}

	// VIP 0 allows one purchase: ten crystal adds five challenges, and the
	// second purchase is refused with no debit.
	grantGenuine(t, p, a, revision, "e13a crystal", []grant.Line{{Kind: grant.ScalarCurrency, ResourceKey: "crystal", Amount: 100}})
	crystalBefore := scalarBalance(t, p, a.PlayerID, "crystal")
	bought := waveE13ADispatch(t, f, a, stockruntime.NianBossBuyTimesMID, map[string]any{}, op())
	if waveE10CNumber(t, bought["buy_times"]) != 1 || waveE10CNumber(t, bought["challenge_times"]) != 10 {
		t.Fatalf("630 = %#v", bought)
	}
	cost, _ := d.BuyCost(0)
	if got := scalarBalance(t, p, a.PlayerID, "crystal"); got != crystalBefore-cost {
		t.Fatalf("crystal after one purchase = %d, want %d", got, crystalBefore-cost)
	}
	if refused := f.dispatcher.Dispatch(ctx, playtestRequestOp(a, stockruntime.NianBossBuyTimesMID, map[string]any{}, op())); refused.HTTPStatus == http.StatusOK {
		t.Fatalf("second VIP 0 purchase = %#v, want a refusal", refused.Body)
	}
	if got := scalarBalance(t, p, a.PlayerID, "crystal"); got != crystalBefore-cost {
		t.Fatalf("crystal after the refused purchase = %d, want %d", got, crystalBefore-cost)
	}

	// Before the fire threshold is reached, 631 start and 632 settlement must be
	// refused for Activity 1038 (Nian Boss).
	formation := "111|222|333"
	if refused := f.dispatcher.Dispatch(ctx, playtestRequestOp(a, stockruntime.NianBossStartFightMID, map[string]any{"campaign_id": int64(10001), "formation": formation}, op())); refused.HTTPStatus == http.StatusOK {
		t.Fatalf("631 start during fire phase = %#v, want a refusal", refused.Body)
	}
	if refused := f.dispatcher.Dispatch(ctx, playtestRequestOp(a, stockruntime.NianBossFightResultMID,
		map[string]any{"campaign_id": int64(10001), "campaign_type": int64(8), "total_damage": float64(1234), "formation": formation}, op())); refused.HTTPStatus == http.StatusOK {
		t.Fatalf("632 result during fire phase = %#v, want a refusal", refused.Body)
	}

	// One firecracker is +1 fire_num and +1 boss_brave. The seeded 9999 fires
	// mean the next one fills misc.fireTotalNum and opens the fight phase.
	grantGenuine(t, p, a, revision, "e13a cracker", []grant.Line{{Kind: grant.StackItem, ItemID: d.FireworkItemID, Amount: 2}})
	fire := waveE13ADispatch(t, f, a, stockruntime.NianBossFireMID, map[string]any{"campaign_id": int64(10001)}, op())
	if waveE10CNumber(t, fire["boss_id"]) != 10001 || waveE10CNumber(t, fire["boss_brave"]) != 1 ||
		waveE10CNumber(t, fire["fire_num"]) != 1 || waveE10CNumber(t, fire["period"]) != 0 {
		t.Fatalf("634 first fire = %#v", fire)
	}
	exec(t, p, "INSERT INTO player_event_claims(player_id,occurrence_id,tier,period,choice,claimed_at,grant_receipt,award_body,payload_version)SELECT $1,$2,gs,'fire',1,clock_timestamp(),'e13a-fire-'||gs,'{}'::jsonb,1 FROM generate_series(2,$3) gs",
		int64(a.PlayerID), nianOccurrence, d.FireThreshold(d.Campaigns[0])-1)
	flipped := waveE13ADispatch(t, f, a, stockruntime.NianBossFireMID, map[string]any{"campaign_id": int64(10001)}, op())
	if waveE10CNumber(t, flipped["period"]) != 1 || waveE10CNumber(t, flipped["fire_num"]) != 10000 ||
		waveE10CNumber(t, flipped["boss_brave"]) != 0 {
		t.Fatalf("634 phase flip = %#v", flipped)
	}
	if got := waveE10HItem(t, p, int64(a.PlayerID), d.FireworkItemID); got != 0 {
		t.Fatalf("firecrackers after two fires = %d, want 0", got)
	}
	if refused := f.dispatcher.Dispatch(ctx, playtestRequestOp(a, stockruntime.NianBossFireMID, map[string]any{"campaign_id": int64(10001)}, op())); refused.HTTPStatus == http.StatusOK {
		t.Fatalf("fire without a cracker = %#v, want a refusal", refused.Body)
	}

	// 631 freezes the attempt; a second start without a result is refused.
	waveE13ADispatch(t, f, a, stockruntime.NianBossStartFightMID, map[string]any{"campaign_id": int64(10001), "formation": formation}, op())
	if refused := f.dispatcher.Dispatch(ctx, playtestRequestOp(a, stockruntime.NianBossStartFightMID, map[string]any{"campaign_id": int64(10001), "formation": formation}, op())); refused.HTTPStatus == http.StatusOK {
		t.Fatalf("a second open attempt = %#v, want a refusal", refused.Body)
	}

	// 632 settles the attested damage once: rank one of the 1038 board, the
	// five-line newyear_boss_reward row 1 and the challenge spent.
	resultOp := op()
	result := waveE13ADispatch(t, f, a, stockruntime.NianBossFightResultMID,
		map[string]any{"campaign_id": int64(10001), "campaign_type": int64(8), "total_damage": float64(1234), "formation": formation}, resultOp)
	if waveE10CNumber(t, result["total_rank"]) != 1 {
		t.Fatalf("632 total_rank = %#v", result["total_rank"])
	}
	settled := waveE13ABoss(t, result)
	if waveE10CNumber(t, settled["damage"]) != 1234 || waveE10CNumber(t, settled["total_hurt"]) != 1234 ||
		waveE10CNumber(t, settled["total_rank"]) != 1 {
		t.Fatalf("632 boss_info = %#v", settled)
	}
	if awards := waveE1BAwards(t, result["award"].(map[string]any)["awards"]); len(awards) != 4 {
		t.Fatalf("632 rank one awards = %#v", awards)
	}
	if got := scalarBalance(t, p, a.PlayerID, "crystal"); got != crystalBefore-cost+480 {
		t.Fatalf("crystal after the rank one reward = %d, want %d", got, crystalBefore-cost+480)
	}
	if got := waveE10HClaimCount(t, p, int64(a.PlayerID), nianOccurrence, d.HurtPeriod); got != 1 {
		t.Fatalf("632 hurt rows = %d, want 1", got)
	}

	// The exact replay answers the stored receipt and grants nothing twice; a
	// fresh operation on the spent attempt answers the stock 30005 code.
	replay := waveE13ADispatch(t, f, a, stockruntime.NianBossFightResultMID,
		map[string]any{"campaign_id": int64(10001), "campaign_type": int64(8), "total_damage": float64(1234), "formation": formation}, resultOp)
	if !sameWaveE10HReply(t, result, replay) {
		t.Fatalf("632 replay = %#v, want the first reply", replay)
	}
	if got := scalarBalance(t, p, a.PlayerID, "crystal"); got != crystalBefore-cost+480 {
		t.Fatalf("crystal after the replay = %d, want %d", got, crystalBefore-cost+480)
	}
	if got := waveE10HClaimCount(t, p, int64(a.PlayerID), nianOccurrence, d.HurtPeriod); got != 1 {
		t.Fatalf("632 replay hurt rows = %d, want 1", got)
	}
	duplicate := waveE13ADispatch(t, f, a, stockruntime.NianBossFightResultMID,
		map[string]any{"campaign_id": int64(10001), "campaign_type": int64(8), "total_damage": float64(1234), "formation": formation}, op())
	if waveE10CNumber(t, duplicate["error_code"]) != 30005 || waveE10CNumber(t, waveE13ABoss(t, duplicate)["damage"]) != 0 {
		t.Fatalf("632 second settlement = %#v", duplicate)
	}

	// 633 sweeps the stored best hit and returns the sweep window's pre_info.
	sweep := waveE13ADispatch(t, f, a, stockruntime.NianBossSweepMID, map[string]any{"campaign_id": int64(10001)}, op())
	swept := waveE13ABoss(t, sweep)
	if waveE10CNumber(t, swept["damage"]) != 1234 || waveE10CNumber(t, swept["total_hurt"]) != 2468 {
		t.Fatalf("633 boss_info = %#v", swept)
	}
	pre, _ := swept["pre_info"].(map[string]any)
	if pre["player_name"] == nil || pre["avatar"] == nil || pre["lev"] == nil || pre["hurt"] == nil {
		t.Fatalf("633 pre_info = %#v", pre)
	}
	if awards := waveE1BAwards(t, sweep["award"].(map[string]any)["awards"]); len(awards) != 4 {
		t.Fatalf("633 awards = %#v", awards)
	}
	afterFlip := waveE13ADispatch(t, f, a, stockruntime.NianBossInfoMID, map[string]any{}, op())
	phase := waveE13ABoss(t, afterFlip)
	if waveE10CNumber(t, phase["period"]) != 1 || waveE10CNumber(t, phase["fire_num"]) != 10000 ||
		waveE10CNumber(t, phase["boss_brave"]) != 2468 {
		t.Fatalf("629 after the flip = %#v", phase)
	}

	// 1065 answers through the same 629/631/632 and shows its own rank board on
	// 635. Only the fight phase pays out; rank one of the anniversary table
	// awards five hundred crystal.
	waveE13ADispatch(t, f, a, stockruntime.NianBossStartFightMID, map[string]any{"campaign_id": int64(10002), "formation": formation}, op())
	thief := waveE13ADispatch(t, f, a, stockruntime.NianBossFightResultMID,
		map[string]any{"campaign_id": int64(10002), "campaign_type": int64(8), "total_damage": float64(500), "formation": formation}, op())
	if waveE10CNumber(t, waveE13ABoss(t, thief)["total_hurt"]) != 500 || waveE10CNumber(t, thief["total_rank"]) != 1 {
		t.Fatalf("1065 632 = %#v", thief)
	}
	if awards := waveE1BAwards(t, thief["award"].(map[string]any)["awards"]); len(awards) != 3 {
		t.Fatalf("1065 rank one awards = %#v", awards)
	}
	b := bornActor(t, p)
	waveE11EProfile(t, p, b.PlayerID, "E13A-B")
	exec(t, p, "INSERT INTO player_event_claims(player_id,occurrence_id,tier,period,choice,claimed_at,grant_receipt,award_body,payload_version)VALUES($1,$2,900,'hurt',1,clock_timestamp(),'e13a-thief-b','{}'::jsonb,1)",
		int64(b.PlayerID), thiefOccurrence)
	rank := waveE13ADispatch(t, f, a, stockruntime.ThiefBossRankMID, map[string]any{}, op())
	infos := waveE11EList(t, rank["boss_rank"].(map[string]any)["infos"])
	if len(infos) != 2 {
		t.Fatalf("635 infos = %#v", rank["boss_rank"])
	}
	first, _ := infos[0].(map[string]any)
	second, _ := infos[1].(map[string]any)
	if waveE10CNumber(t, first["total_hurt"]) != 900 || waveE10CNumber(t, second["total_hurt"]) != 500 {
		t.Fatalf("635 order = %#v", infos)
	}
	if first["player_name"] != "E13A-B" || second["player_name"] != "E13A" {
		t.Fatalf("635 names = %v / %v", first["player_name"], second["player_name"])
	}
	if _, ok := first["guild_name"]; !ok {
		t.Fatalf("635 row without guild_name = %#v", first)
	}

	// A player with no attempt open answers the stock 30005 fight-exist body
	// so its result window opens, and the answer settles and grants nothing.
	c := bornActor(t, p)
	waveE11EProfile(t, p, c.PlayerID, "E13A-C")
	cFixture := f.forActor(c)
	cPlayerCrystal := scalarBalance(t, p, c.PlayerID, "crystal")
	paid := waveE1BReply(t, cFixture.dispatcher.Dispatch(ctx, playtestRequestOp(c, stockruntime.NianBossFightResultMID,
		map[string]any{"campaign_id": int64(10001), "campaign_type": int64(8), "total_damage": float64(500), "formation": formation}, op())))
	if waveE10CNumber(t, paid["error_code"]) != 30005 || waveE10CNumber(t, waveE13ABoss(t, paid)["damage"]) != 0 {
		t.Fatalf("632 without an attempt = %#v", paid)
	}
	if awards := waveE1BAwards(t, paid["award"].(map[string]any)["awards"]); len(awards) != 0 {
		t.Fatalf("632 without an attempt awarded = %#v", awards)
	}
	if got := scalarBalance(t, p, c.PlayerID, "crystal"); got != cPlayerCrystal {
		t.Fatalf("crystal after the unpaid settlement = %d, want %d", got, cPlayerCrystal)
	}
	if got := waveE10HClaimCount(t, p, int64(c.PlayerID), nianOccurrence, d.HurtPeriod); got != 0 {
		t.Fatalf("unpaid settlement hurt rows = %d, want 0", got)
	}
}
