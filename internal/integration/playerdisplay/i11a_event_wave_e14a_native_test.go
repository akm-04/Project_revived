//go:build postgres

package playerdisplay_test

import (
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
	"gxb.local/backend/v2/internal/application/activitydirectory"
	appevents "gxb.local/backend/v2/internal/application/events"
	appwavee14a "gxb.local/backend/v2/internal/application/events/wavee14a"
	appgen "gxb.local/backend/v2/internal/application/generation"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	d "gxb.local/backend/v2/internal/domain/events/wavee14a"
	"gxb.local/backend/v2/internal/domain/grant"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
	"gxb.local/backend/v2/internal/protocol/replyconformance"
)

type waveE14AFixture struct {
	modules    appevents.Modules
	child      *appwavee14a.Child
	activity   stockruntime.ActivityDispatcher
	dispatcher stockruntime.WaveE14ADispatcher
}

func waveE14AServices(t *testing.T, p *pg.Pool) waveE14AFixture {
	t.Helper()
	content := contentstore.Store{Queryer: p}
	entitlements := extensionEntitlements(p)
	child := &appwavee14a.Child{
		Claims: eventstore.Store{}, Board: eventstore.Store{}, Occurrences: eventstore.Store{},
		Profiles: i4store.PlayerDirectoryReader{},
		Costs:    appi5.MaterialCostDebiter{Store: i5store.Store{Queryer: p}, Content: content},
		Energy: appi5.Service{
			Runner:  tx.Runner{DB: p},
			Store:   i5store.Store{Queryer: p},
			Content: content, Privileges: privilegeProvider(p),
		},
		Catalogue:    eventstore.ContentCatalogue{},
		Entitlements: appevents.Entitlements{Claims: eventstore.Store{}, Grant: entitlements.Grant},
		Clock:        pg.AuthoritativeTime{Queryer: p}, Reads: tx.Runner{DB: p},
	}
	modules, err := appevents.NewModules(appwavee14a.Module(child))
	if err != nil {
		t.Fatal(err)
	}
	mutations := appevents.MutationRunner{
		Timed:  appgen.TimedRunner{Binder: appgen.Binder{Time: pg.AuthoritativeTime{Queryer: p}}, Runner: tx.Runner{DB: p}},
		Events: eventstore.Store{}, Fence: i5store.Store{Queryer: p}, Players: i4store.PlayerRootLocker{},
		Receipts: kernelstore.Store{}, ReceiptRead: kernelstore.Reader{Queryer: p}, Modules: modules,
	}
	child.Mutations = &mutations
	registrations := appevents.ActivityRegistrations(eventstore.Store{}, p, nil, modules, []int64{d.ActivityID})
	registry, err := activitydirectory.NewRegistry(registrations, nil)
	if err != nil {
		t.Fatal(err)
	}
	runtime := activitydirectory.Runtime{Directory: activitydirectory.Directory{Registry: registry}, Time: pg.AuthoritativeTime{Queryer: p}}
	return waveE14AFixture{
		modules:    modules,
		child:      child,
		activity:   stockruntime.ActivityDispatcher{Service: runtime, Reads: tx.Runner{DB: p}, Levels: i4store.PlayerDirectoryReader{}},
		dispatcher: stockruntime.WaveE14ADispatcher{Service: child},
	}
}

func (f waveE14AFixture) forActor(a identity.ActorContext) waveE14AFixture {
	authority := playtestAuthority{a}
	f.activity.Authority = authority
	f.dispatcher.Authority = authority
	return f
}

func waveE14ADispatch(t *testing.T, f waveE14AFixture, a identity.ActorContext, mid uint16, params map[string]any, ctxOp operation.Context) map[string]any {
	t.Helper()
	body := waveE1BReply(t, (stockruntime.Decorated{Next: f.dispatcher}).Dispatch(ctx, playtestRequestOp(a, mid, params, ctxOp)))
	if violations := (replyconformance.Checker{}).Check(mid, body); len(violations) != 0 {
		t.Fatalf("MID %d reply conformance: %v", mid, violations)
	}
	return body
}

// TestEventWaveE14ANative deploys 1199 Eternal Night through the operator
// commands production uses, then drives MIDs 2880-2894 and 2896: the entry
// reads, the story clear and its star award, the light and dark gacha, the boss
// attempt, its single settlement, the damage board and the mission awards.
func TestEventWaveE14ANative(t *testing.T) {
	p := pool(t)
	revision := installed(t, p)
	extensionReset(t, p, d.ActivityID)
	a := bornActor(t, p)
	waveE11EProfile(t, p, a.PlayerID, "E14A")
	f := waveE14AServices(t, p).forActor(a)
	now := time.Now().UTC()
	waveE8D1DeployAndSchedule(t, p, f.modules, d.ActivityID, "7d", now.Add(-time.Hour))
	waveE10HOccurrence(t, p, d.ActivityID)

	// MID 229 lists the activity and its top-level campaign_info map, which the
	// entry window uses to light the story and boss buttons.
	list := waveE1BReply(t, f.activity.Dispatch(ctx, playtestRequestOp(a, 229, map[string]any{}, op())))
	if violations := (replyconformance.Checker{}).Check(229, list); len(violations) != 0 {
		t.Fatalf("MID 229 reply conformance: %v", violations)
	}
	listed := false
	for _, entry := range waveE11EList(t, list["list"]) {
		row, _ := entry.(map[string]any)
		if waveE10CNumber(t, row["table_id"]) != d.ActivityID {
			continue
		}
		listed = true
		campaignInfo, _ := row["campaign_info"].(map[string]any)
		campaigns, _ := campaignInfo["campaign_list"].(map[string]any)
		if len(campaigns) != len(d.Campaigns) {
			t.Fatalf("MID 229 campaign_info = %#v", row["campaign_info"])
		}
	}
	if !listed {
		t.Fatalf("MID 229 did not list 1199: %#v", list)
	}

	// 2880 reports the open pool, the boss summary and the empty board; 2881
	// opens the map with the first-enter marker set.
	info := waveE14ADispatch(t, f, a, stockruntime.PolarNightInfoMID, map[string]any{}, op())
	if waveE10CNumber(t, info["pool_info"].(map[string]any)["base_info"].(map[string]any)["pool_id"]) != 1 ||
		waveE10CNumber(t, info["start_time"]) == 0 || waveE10CNumber(t, info["end_time"]) == 0 {
		t.Fatalf("2880 = %#v", info)
	}
	boss := info["boss_info"].(map[string]any)
	if waveE10CNumber(t, boss["rank"]) != 0 || waveE10CNumber(t, boss["self_damage"]) != 0 ||
		len(boss["person_awarded"].([]int64)) != d.MissionCount {
		t.Fatalf("2880 boss_info = %#v", boss)
	}
	mapInfo := waveE14ADispatch(t, f, a, stockruntime.PolarNightCampaignInfoMID, map[string]any{}, op())
	if waveE10CNumber(t, mapInfo["base_info"].(map[string]any)["first_enter"]) != 1 ||
		len(mapInfo["campaign_list"].(map[string]any)) != len(d.Campaigns) {
		t.Fatalf("2881 = %#v", mapInfo)
	}
	waveE14ADispatch(t, f, a, stockruntime.PolarNightFirstEnterMID, map[string]any{}, op())
	reentered := waveE14ADispatch(t, f, a, stockruntime.PolarNightCampaignInfoMID, map[string]any{}, op())
	if waveE10CNumber(t, reentered["base_info"].(map[string]any)["first_enter"]) != 0 {
		t.Fatalf("2886 did not clear first_enter: %#v", reentered)
	}

	// A three-star story clear pays the campaign mana and its first-clear gacha
	// coin, records the star, and opens star award tier one.
	waveE14ADispatch(t, f, a, stockruntime.PolarNightStartFightMID,
		map[string]any{"campaign_id": int64(1001), "formation": "111|222", "pet_id": float64(3)}, op())
	cleared := waveE14ADispatch(t, f, a, stockruntime.PolarNightFightResultMID,
		map[string]any{"campaign_id": int64(1001), "star": float64(3), "partner_ids": []any{float64(111), float64(222)}}, op())
	drops := waveE11EList(t, cleared["items"])
	if len(drops) == 0 || waveE10CNumber(t, drops[0].(map[string]any)["item_id"]) != d.Campaigns[0].FirstItem {
		t.Fatalf("2883 items = %#v", cleared["items"])
	}
	mapInfo = waveE14ADispatch(t, f, a, stockruntime.PolarNightCampaignInfoMID, map[string]any{}, op())
	if waveE10CNumber(t, mapInfo["campaign_list"].(map[string]any)["1001"].(map[string]any)["star"]) != 3 ||
		waveE10CNumber(t, mapInfo["base_info"].(map[string]any)["total_star"]) != 3 {
		t.Fatalf("2883 stored star = %#v", mapInfo)
	}
	starAward := waveE14ADispatch(t, f, a, stockruntime.PolarNightStarAwardsMID,
		map[string]any{"mode": float64(1), "award_id": float64(1)}, op())
	flags := waveE11EList(t, starAward["base_info"].(map[string]any)["star_award"])
	if len(waveE1BAwards(t, starAward["awards"])) != 2 || len(flags) != d.StarTiers || waveE10CNumber(t, flags[0]) != 1 {
		t.Fatalf("2885 = %#v", starAward)
	}
	if refused := f.dispatcher.Dispatch(ctx, playtestRequestOp(a, stockruntime.PolarNightStarAwardsMID,
		map[string]any{"mode": float64(1), "award_id": float64(1)}, op())); refused.HTTPStatus == http.StatusOK {
		t.Fatalf("2885 second claim = %#v, want a refusal", refused.Body)
	}

	// The hard chain is independent (last_campaign_id 0): a three-star clear
	// spends energy and unlocks 2884, which spends one sweep item and energy
	// per copy and answers the sweep window's rows.
	grantGenuine(t, p, a, revision, "e14a energy", []grant.Line{{Kind: grant.Temporal, ResourceKey: "energy", Amount: 1000}})
	grantGenuine(t, p, a, revision, "e14a sweep item", []grant.Line{{Kind: grant.StackItem, ItemID: d.SweepItemID, Amount: 1}})
	for _, campaignID := range []int64{2001, 2002, 2003} {
		waveE14ADispatch(t, f, a, stockruntime.PolarNightStartFightMID,
			map[string]any{"campaign_id": campaignID, "formation": "111|222"}, op())
		waveE14ADispatch(t, f, a, stockruntime.PolarNightFightResultMID,
			map[string]any{"campaign_id": campaignID, "star": float64(3), "partner_ids": []any{float64(111), float64(222)}}, op())
	}
	// 2884 answers items as one row per sweep, each an array of {item_id,
	// item_num}; replyconformance flattens that stock double array, so the
	// shape is asserted here instead of through the checker. Campaign 2003's
	// pool coin row is over 10000 per ten thousand, so it always drops.
	swept := waveE1BReply(t, (stockruntime.Decorated{Next: f.dispatcher}).Dispatch(ctx,
		playtestRequestOp(a, stockruntime.PolarNightSweepMID, map[string]any{"campaign_id": int64(2003), "sweep_num": float64(1)}, op())))
	rows := waveE11EList(t, swept["items"])
	if len(rows) != 1 || len(waveE11EList(t, rows[0])) == 0 || len(waveE11EList(t, swept["economys"])) != 1 ||
		waveE10CNumber(t, swept["campaign"].(map[string]any)["campaign_id"]) != 2003 {
		t.Fatalf("2884 = %#v", swept)
	}

	// Light gacha: twenty pool coins buy one and ten draws; the pool is twenty
	// rows, so the twenty-first award comes from a completed pool and 2888 is
	// still refused until every row has dropped.
	grantGenuine(t, p, a, revision, "e14a pool coin", []grant.Line{{Kind: grant.StackItem, ItemID: d.PoolCoinItemID, Amount: 110}})
	lightOne := waveE14ADispatch(t, f, a, stockruntime.PolarNightLightDrawMID, map[string]any{"times": float64(1)}, op())
	if len(waveE1BAwards(t, lightOne["awards"])) != 1 || len(lightOne["drop_info"].(map[string]any)) != 1 {
		t.Fatalf("2887 one = %#v", lightOne)
	}
	lightTen := waveE14ADispatch(t, f, a, stockruntime.PolarNightLightDrawMID, map[string]any{"times": float64(10)}, op())
	if len(waveE1BAwards(t, lightTen["awards"])) != 10 || len(lightTen["drop_info"].(map[string]any)) != 11 {
		t.Fatalf("2887 ten = %#v", lightTen)
	}
	if refused := f.dispatcher.Dispatch(ctx, playtestRequestOp(a, stockruntime.PolarNightLightNextPoolMID, map[string]any{}, op())); refused.HTTPStatus == http.StatusOK {
		t.Fatalf("2888 on an incomplete pool = %#v, want a refusal", refused.Body)
	}

	// Dark gacha: 150 crystal buys one coin; thirty draws fill the pity counter
	// and 2891 pays the sub-pool gift exactly once.
	grantGenuine(t, p, a, revision, "e14a crystal", []grant.Line{{Kind: grant.ScalarCurrency, ResourceKey: "crystal", Amount: 150}})
	bought := waveE14ADispatch(t, f, a, stockruntime.PolarNightDarkBuyMID, map[string]any{"times": float64(1)}, op())
	if awards := waveE1BAwards(t, bought["awards"]); len(awards) != 1 || waveE10CNumber(t, awards[0]["table_id"]) != d.GachaCoinItemID {
		t.Fatalf("2889 = %#v", bought)
	}
	grantGenuine(t, p, a, revision, "e14a gacha coin", []grant.Line{{Kind: grant.StackItem, ItemID: d.GachaCoinItemID, Amount: 29}})
	for draw := 0; draw < 3; draw++ {
		body := waveE14ADispatch(t, f, a, stockruntime.PolarNightDarkDrawMID,
			map[string]any{"times": float64(10), "sub_id": float64(1)}, op())
		if len(waveE1BAwards(t, body["awards"])) != 10 {
			t.Fatalf("2890 draw %d = %#v", draw, body)
		}
	}
	extra := waveE14ADispatch(t, f, a, stockruntime.PolarNightDarkExtraMID, map[string]any{"sub_id": float64(1)}, op())
	if waveE10CNumber(t, extra["award_times"]) != 0 || len(waveE1BAwards(t, extra["awards"])) == 0 {
		t.Fatalf("2891 = %#v", extra)
	}
	if refused := f.dispatcher.Dispatch(ctx, playtestRequestOp(a, stockruntime.PolarNightDarkExtraMID, map[string]any{"sub_id": float64(1)}, op())); refused.HTTPStatus == http.StatusOK {
		t.Fatalf("2891 with an empty pity counter = %#v, want a refusal", refused.Body)
	}

	// Boss: one ticket freezes the attempt; the result settles the reported
	// damage once, and the replay and the fresh duplicate grant nothing.
	grantGenuine(t, p, a, revision, "e14a boss ticket", []grant.Line{{Kind: grant.StackItem, ItemID: d.BossTicketItemID, Amount: 1}})
	waveE14ADispatch(t, f, a, stockruntime.PolarNightBossStartMID,
		map[string]any{"formation": "111|222", "pet_id": float64(3), "rent_pet_player_id": float64(9), "rent_pet_id": "77"}, op())
	if refused := f.dispatcher.Dispatch(ctx, playtestRequestOp(a, stockruntime.PolarNightBossStartMID,
		map[string]any{"formation": "111|222"}, op())); refused.HTTPStatus == http.StatusOK {
		t.Fatalf("2893 second open attempt = %#v, want a refusal", refused.Body)
	}
	resultOp := op()
	result := waveE14ADispatch(t, f, a, stockruntime.PolarNightBossResultMID,
		map[string]any{"star": float64(1), "damage": float64(600000), "formation": "111|222"}, resultOp)
	if waveE10CNumber(t, result["self_rank"]) != 1 || waveE10CNumber(t, result["self_damage"]) != 600000 {
		t.Fatalf("2894 = %#v", result)
	}
	pre := result["pre_np_info"].(map[string]any)
	if pre["rank"] == nil || pre["damage"] == nil {
		t.Fatalf("2894 pre_np_info = %#v", pre)
	}
	replay := waveE14ADispatch(t, f, a, stockruntime.PolarNightBossResultMID,
		map[string]any{"star": float64(1), "damage": float64(600000), "formation": "111|222"}, resultOp)
	if !sameWaveE10HReply(t, result, replay) {
		t.Fatalf("2894 replay = %#v, want the first reply", replay)
	}
	duplicate := waveE14ADispatch(t, f, a, stockruntime.PolarNightBossResultMID,
		map[string]any{"star": float64(1), "damage": float64(600000), "formation": "111|222"}, op())
	if waveE10CNumber(t, duplicate["error_code"]) != 30005 || waveE10CNumber(t, duplicate["self_damage"]) != 600000 {
		t.Fatalf("2894 duplicate = %#v", duplicate)
	}

	// The board shows the stored total; mission one pays its two lines.
	rank := waveE14ADispatch(t, f, a, stockruntime.PolarNightBossRankMID, map[string]any{}, op())
	rankRows := waveE11EList(t, rank["rank_list"])
	if len(rankRows) != 1 || waveE10CNumber(t, rankRows[0].(map[string]any)["damage"]) != 600000 {
		t.Fatalf("2892 = %#v", rank)
	}
	playerInfo := rankRows[0].(map[string]any)["player_info"].(map[string]any)
	if playerInfo["player_name"] != "E14A" || playerInfo["lev"] == nil {
		t.Fatalf("2892 player_info = %#v", playerInfo)
	}
	award := waveE14ADispatch(t, f, a, stockruntime.PolarNightBossAwardMID, map[string]any{"idx": float64(1)}, op())
	if awards := waveE1BAwards(t, award["awards"]); len(awards) != len(d.Missions[0].ItemIDs) {
		t.Fatalf("2896 = %#v", award)
	}
	if refused := f.dispatcher.Dispatch(ctx, playtestRequestOp(a, stockruntime.PolarNightBossAwardMID, map[string]any{"idx": float64(1)}, op())); refused.HTTPStatus == http.StatusOK {
		t.Fatalf("2896 second claim = %#v, want a refusal", refused.Body)
	}
}
