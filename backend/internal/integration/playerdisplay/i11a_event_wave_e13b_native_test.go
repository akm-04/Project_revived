//go:build postgres

package playerdisplay_test

import (
	"bytes"
	"encoding/json"
	"math"
	"net/http"
	"testing"
	"time"

	"gxb.local/backend/v2/internal/adapters/postgres"
	"gxb.local/backend/v2/internal/adapters/postgres/contentstore"
	"gxb.local/backend/v2/internal/adapters/postgres/eventstore"
	"gxb.local/backend/v2/internal/adapters/postgres/i4store"
	"gxb.local/backend/v2/internal/adapters/postgres/i5store"
	"gxb.local/backend/v2/internal/adapters/postgres/kernelstore"
	"gxb.local/backend/v2/internal/adapters/stockruntime"
	appevents "gxb.local/backend/v2/internal/application/events"
	appwavee13b "gxb.local/backend/v2/internal/application/events/wavee13b"
	appgen "gxb.local/backend/v2/internal/application/generation"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	d "gxb.local/backend/v2/internal/domain/events/wavee13b"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
	"gxb.local/backend/v2/internal/protocol/replyconformance"
)

type waveE13BFixture struct {
	modules appevents.Modules
	events  stockruntime.WaveE13BFishingDispatcher
}

func waveE13BServices(t *testing.T, p *postgres.Pool) waveE13BFixture {
	t.Helper()
	child := &appwavee13b.Fishing{
		ActivityID: d.ActivityFishingID, Claims: eventstore.Store{},
		Records: eventstore.Store{}, ServerCollect: eventstore.Store{},
		Gifts: eventstore.ContentGifts{}, Stacks: i5store.Store{Queryer: p},
		Profiles: i4store.PlayerDirectoryReader{}, Catalogue: eventstore.ContentCatalogue{}, Events: eventstore.Store{},
		Clock:        postgres.AuthoritativeTime{Queryer: p},
		Reads:        tx.Runner{DB: p},
		Costs:        appi5.MaterialCostDebiter{Store: i5store.Store{Queryer: p}, Content: contentstore.Store{Queryer: p}},
		Entitlements: extensionEntitlements(p),
	}
	modules, err := appevents.NewModules(appwavee13b.Module(child))
	if err != nil {
		t.Fatal(err)
	}
	mutations := appevents.MutationRunner{
		Timed:  appgen.TimedRunner{Binder: appgen.Binder{Time: postgres.AuthoritativeTime{Queryer: p}}, Runner: tx.Runner{DB: p}},
		Events: eventstore.Store{}, Fence: i5store.Store{Queryer: p}, Players: i4store.PlayerRootLocker{},
		Receipts: kernelstore.Store{}, ReceiptRead: kernelstore.Reader{Queryer: p}, Modules: modules,
	}
	child.Mutations = &mutations
	return waveE13BFixture{modules: modules, events: stockruntime.WaveE13BFishingDispatcher{Fishing: child}}
}

func (f waveE13BFixture) forActor(a identity.ActorContext) waveE13BFixture {
	f.events.Authority = playtestAuthority{a}
	return f
}

func waveE13BCall(t *testing.T, dispatcher stockruntime.WaveE13BFishingDispatcher, a identity.ActorContext, mid uint16, params map[string]any, op operation.Context) (int, map[string]any) {
	t.Helper()
	response := dispatcher.Dispatch(ctx, playtestRequestOp(a, mid, params, op))
	return response.HTTPStatus, response.Body
}

func waveE13BSetMana(t *testing.T, p *postgres.Pool, a identity.ActorContext, amount int64) {
	t.Helper()
	exec(t, p, `INSERT INTO player_currency_balances(player_id,resource_key,amount,state_version,updated_at)
		VALUES($1,'mana',$2,1,clock_timestamp())
		ON CONFLICT(player_id,resource_key) DO UPDATE SET amount=excluded.amount,state_version=player_currency_balances.state_version+1,updated_at=clock_timestamp()`,
		int64(a.PlayerID), amount)
}

func waveE13BFloat(t *testing.T, value any) float64 {
	t.Helper()
	switch number := value.(type) {
	case float64:
		return number
	case int64:
		return float64(number)
	default:
		t.Fatalf("reply number = %#v", value)
		return 0
	}
}

func waveE13BTenths(t *testing.T, value any) int64 {
	t.Helper()
	return int64(math.Round(waveE13BFloat(t, value) * 10))
}

func waveE13BFishingInfo(t *testing.T, body map[string]any) map[string]any {
	t.Helper()
	info, ok := body["fishing_info"].(map[string]any)
	if !ok {
		t.Fatalf("fishing_info = %#v", body["fishing_info"])
	}
	return info
}

func waveE13BShopTimes(t *testing.T, body map[string]any) []int64 {
	t.Helper()
	shop, ok := body["shop_info"].(map[string]any)
	if !ok {
		t.Fatalf("shop_info = %#v", body["shop_info"])
	}
	switch typed := shop["buy_times"].(type) {
	case []int64:
		out := make([]int64, len(typed))
		copy(out, typed)
		return out
	case []any:
		out := make([]int64, len(typed))
		for index, value := range typed {
			out[index] = waveE1BNumber(t, value)
		}
		return out
	default:
		t.Fatalf("buy_times = %#v", shop["buy_times"])
		return nil
	}
}

func waveE13BCollectInfo(t *testing.T, dispatcher stockruntime.WaveE13BFishingDispatcher, a identity.ActorContext) map[string]any {
	t.Helper()
	status, body := waveE13BCall(t, dispatcher, a, stockruntime.FishingCollectInfoMID, map[string]any{}, op())
	if status != http.StatusOK {
		t.Fatalf("3022: %d %#v", status, body)
	}
	replyconformance.Check(t, stockruntime.FishingCollectInfoMID, body)
	return body
}

func waveE13BID(value int64) string {
	raw, _ := json.Marshal(value)
	return string(raw)
}

func TestEventWaveE13BNative(t *testing.T) {
	p := pool(t)
	extensionReset(t, p, d.ActivityFishingID)
	a := bornActorOn(t, p, 1)
	b := bornActorOn(t, p, 1)
	base := waveE13BServices(t, p)
	f := base.forActor(a)
	fb := base.forActor(b)
	start := time.Now().UTC().Add(-time.Hour)
	waveE8D1DeployAndSchedule(t, p, base.modules, d.ActivityFishingID, "7d", start)
	occurrenceID := waveE10EOccurrence(t, p, d.ActivityFishingID)
	for _, player := range []identity.ActorContext{a, b} {
		name := "AnglerA"
		if player.PlayerID == b.PlayerID {
			name = "AnglerB"
		}
		exec(t, p, `INSERT INTO player_directory_profiles(player_id,name,lev,created_at,updated_at)
			VALUES($1,$2,1,clock_timestamp(),clock_timestamp())
			ON CONFLICT(player_id) DO UPDATE SET name=excluded.name,updated_at=excluded.updated_at`,
			int64(player.PlayerID), name)
	}

	// MID 3009 opens both windows: fishing_info carries the three equipped rows
	// and exp, shop_info.buy_times is the 20-row purchase vector, and the
	// later-only fish_fight_info is the empty shape a closed match answers.
	status, body := waveE13BCall(t, f.events, a, stockruntime.FishingGetInfoMID, map[string]any{}, op())
	if status != http.StatusOK {
		t.Fatalf("3009: %d %#v", status, body)
	}
	replyconformance.Check(t, stockruntime.FishingGetInfoMID, body)
	info := waveE13BFishingInfo(t, body)
	if got := waveE1BNumber(t, info["fishing_rod"]); got != 1 {
		t.Fatalf("fresh rod = %d", got)
	}
	if got := waveE1BNumber(t, info["fishhook"]); got != 1 {
		t.Fatalf("fresh hook = %d", got)
	}
	if got := waveE1BNumber(t, info["fishing_bait"]); got != 1 {
		t.Fatalf("fresh bait = %d", got)
	}
	if got := waveE1BNumber(t, info["fishing_exp"]); got != 0 {
		t.Fatalf("fresh exp = %d", got)
	}
	times := waveE13BShopTimes(t, body)
	if len(times) != 20 || times[6] != 0 {
		t.Fatalf("buy_times len=%d sixth=%d all=%v", len(times), times[6], times)
	}
	fight, ok := body["fish_fight_info"].(map[string]any)
	if !ok {
		t.Fatalf("fish_fight_info = %#v", body["fish_fight_info"])
	}
	for _, key := range []string{"base_info", "player_info", "game_info"} {
		if rows, ok := fight[key].([]any); !ok || len(rows) != 0 {
			t.Fatalf("fish_fight_info.%s = %#v", key, fight[key])
		}
	}
	stage, ok := fight["stage_info"].(map[string]any)
	if !ok || waveE1BNumber(t, stage["round"]) != 0 || waveE1BNumber(t, stage["stage"]) != 0 || waveE1BNumber(t, stage["subDay"]) != 0 {
		t.Fatalf("stage_info = %#v", fight["stage_info"])
	}
	if waveE1BNumber(t, body["start_time"]) <= 0 || waveE1BNumber(t, body["end_time"]) <= waveE1BNumber(t, body["start_time"]) {
		t.Fatalf("3009 start_time/end_time = %v / %v", body["start_time"], body["end_time"])
	}

	// 3016 without the equipped bait is refused.
	status, body = waveE13BCall(t, f.events, a, stockruntime.FishingStartMID, map[string]any{}, op())
	if status != http.StatusConflict {
		t.Fatalf("3016 without bait: %d %#v", status, body)
	}

	// One bait opens and closes one attempt; 3017 grants the fish's
	// activity_fish price in fishing coin and adds its exp.
	waveE10ESetStack(t, p, a, d.BaitItemIDs[0], 2)
	status, body = waveE13BCall(t, f.events, a, stockruntime.FishingStartMID, map[string]any{}, op())
	if status != http.StatusOK {
		t.Fatalf("3016: %d %#v", status, body)
	}
	if got := waveE10EStack(t, p, a, d.BaitItemIDs[0]); got != 1 {
		t.Fatalf("bait after start = %d", got)
	}
	// A second distinct 3016 while an attempt is already active must be refused
	// without debiting extra bait.
	status, body = waveE13BCall(t, f.events, a, stockruntime.FishingStartMID, map[string]any{}, op())
	if status != http.StatusConflict {
		t.Fatalf("second active 3016: %d %#v", status, body)
	}
	if got := waveE10EStack(t, p, a, d.BaitItemIDs[0]); got != 1 {
		t.Fatalf("bait after refused active 3016 = %d, want 1", got)
	}
	endOp := op()
	status, body = waveE13BCall(t, f.events, a, stockruntime.FishingEndMID, map[string]any{"is_success": int64(1)}, endOp)
	if status != http.StatusOK {
		t.Fatalf("3017: %d %#v", status, body)
	}
	replyconformance.Check(t, stockruntime.FishingEndMID, body)
	fishID := waveE1BNumber(t, body["fish_id"])
	fish, found := d.FishOf(fishID)
	if !found {
		t.Fatalf("3017 fish_id = %d", fishID)
	}
	if body["fish_weight"] == nil {
		t.Fatal("3017 without fish_weight")
	}
	if got := waveE10EStack(t, p, a, d.FishingCoinItemID); got != fish.Price {
		t.Fatalf("coin after catch = %d, want %d", got, fish.Price)
	}
	if got := waveE1BNumber(t, body["self_max"]); got != 1 {
		t.Fatalf("3017 self_max = %d", got)
	}
	if got := waveE1BNumber(t, body["server_max"]); got != 1 {
		t.Fatalf("3017 first catch server_max = %d", got)
	}
	if got := waveE10EClaimCount(t, p, a, occurrenceID, d.FishPeriod); got != 1 {
		t.Fatalf("fish rows after catch = %d", got)
	}
	firstRaw, _ := json.Marshal(body)
	replayStatus, replayBody := waveE13BCall(t, f.events, a, stockruntime.FishingEndMID, map[string]any{"is_success": int64(1)}, endOp)
	replayRaw, _ := json.Marshal(replayBody)
	if replayStatus != http.StatusOK || !bytes.Equal(firstRaw, replayRaw) {
		t.Fatalf("3017 replay = %d %#v", replayStatus, replayBody)
	}
	if got := waveE10EStack(t, p, a, d.FishingCoinItemID); got != fish.Price {
		t.Fatalf("coin after replay = %d", got)
	}
	if got := waveE10EClaimCount(t, p, a, occurrenceID, d.FishPeriod); got != 1 {
		t.Fatalf("fish rows after replay = %d", got)
	}

	// A second 3017 without a start is refused.
	status, body = waveE13BCall(t, f.events, a, stockruntime.FishingEndMID, map[string]any{"is_success": int64(1)}, op())
	if status != http.StatusConflict {
		t.Fatalf("3017 without start: %d %#v", status, body)
	}

	// 3018/3019/3020 need the row in the bag; an owned rod is equipped and the
	// next 3009 reports it.
	for _, mid := range []uint16{stockruntime.FishingChangeRodMID, stockruntime.FishingChangeHookMID, stockruntime.FishingChangeBaitMID} {
		status, body = waveE13BCall(t, f.events, a, mid, map[string]any{"id": int64(2)}, op())
		if status != http.StatusConflict {
			t.Fatalf("%d without the row: %d %#v", mid, status, body)
		}
	}
	waveE10ESetStack(t, p, a, d.RodItemIDs[1], 1)
	status, body = waveE13BCall(t, f.events, a, stockruntime.FishingChangeRodMID, map[string]any{"id": int64(2)}, op())
	if status != http.StatusOK {
		t.Fatalf("3018: %d %#v", status, body)
	}
	status, body = waveE13BCall(t, f.events, a, stockruntime.FishingGetInfoMID, map[string]any{}, op())
	if status != http.StatusOK {
		t.Fatalf("3009 after equip: %d %#v", status, body)
	}
	if got := waveE1BNumber(t, waveE13BFishingInfo(t, body)["fishing_rod"]); got != 2 {
		t.Fatalf("equipped rod = %d, want 2", got)
	}

	// 3021: the level gate refuses the level-5 row, then row 5 spends 50000
	// mana per unit and reports the 3021 awards.
	waveE13BSetMana(t, p, a, 100000)
	status, body = waveE13BCall(t, f.events, a, stockruntime.FishingBuyItemMID, map[string]any{"id": int64(20), "num": int64(1)}, op())
	if status != http.StatusConflict {
		t.Fatalf("3021 level gate: %d %#v", status, body)
	}
	buyOp := op()
	status, body = waveE13BCall(t, f.events, a, stockruntime.FishingBuyItemMID, map[string]any{"id": int64(5), "num": int64(2)}, buyOp)
	if status != http.StatusOK {
		t.Fatalf("3021: %d %#v", status, body)
	}
	replyconformance.Check(t, stockruntime.FishingBuyItemMID, body)
	awards := waveE1BAwards(t, body["awards"])
	if len(awards) != 1 || waveE1BNumber(t, awards[0]["table_id"]) != 50002097 || waveE1BNumber(t, awards[0]["item_num"]) != 2 {
		t.Fatalf("3021 awards = %#v", body["awards"])
	}
	if got := waveE10EStack(t, p, a, 50002097); got != 3 {
		t.Fatalf("bait after buy = %d", got)
	}
	status, body = waveE13BCall(t, f.events, a, stockruntime.FishingGetInfoMID, map[string]any{}, op())
	if status != http.StatusOK {
		t.Fatalf("3009 after buy: %d %#v", status, body)
	}
	if got := waveE13BShopTimes(t, body)[4]; got != 2 {
		t.Fatalf("buy_times[5] = %d, want 2", got)
	}
	status, body = waveE13BCall(t, f.events, a, stockruntime.FishingBuyItemMID, map[string]any{"id": int64(5), "num": int64(2)}, buyOp)
	if status != http.StatusOK || waveE10EStack(t, p, a, 50002097) != 3 {
		t.Fatalf("3021 replay = %d %#v bait %d", status, body, waveE10EStack(t, p, a, 50002097))
	}

	// 3022 reports the player's own catches and the region winner per fish.
	body = waveE13BCollectInfo(t, f.events, a)
	self, ok := body["self_collect"].(map[string]any)
	if !ok || len(self) != 16 {
		t.Fatalf("self_collect = %#v", body["self_collect"])
	}
	own, ok := self[waveE13BID(fishID)].(map[string]any)
	if !ok || waveE1BNumber(t, own["count"]) != 1 || own["max_weight"] == nil {
		t.Fatalf("self_collect[%d] = %#v", fishID, self[waveE13BID(fishID)])
	}
	server, ok := body["server_collect"].(map[string]any)
	if !ok || len(server) != 16 {
		t.Fatalf("server_collect = %#v", body["server_collect"])
	}
	winner, ok := server[waveE13BID(fishID)].(map[string]any)
	if !ok || winner["player_name"] != "AnglerA" || winner["max_weight"] == nil {
		t.Fatalf("server winner = %#v", server[waveE13BID(fishID)])
	}
	if got := waveE1BNumber(t, body["is_award"]); got != 0 {
		t.Fatalf("fresh is_award = %d", got)
	}

	// 3023 refuses an incomplete book.
	status, body = waveE13BCall(t, f.events, a, stockruntime.FishingCollectAwardMID, map[string]any{}, op())
	if status != http.StatusConflict {
		t.Fatalf("3023 incomplete: %d %#v", status, body)
	}

	// Complete the book (the caught fish plus one row per remaining fish), then
	// 3023 grants the gift once and 3022 flips is_award.
	for fishIndex := int64(1); fishIndex <= d.FishCount; fishIndex++ {
		if fishIndex == fishID {
			continue
		}
		exec(t, p, `INSERT INTO player_event_claims(player_id,occurrence_id,tier,period,choice,claimed_at,grant_receipt,award_body,payload_version)
			VALUES($1,$2,$3,'fish',1,$4,$5,'{"count":1,"max_weight":100}'::jsonb,1) ON CONFLICT DO NOTHING`,
			int64(a.PlayerID), occurrenceID, fishIndex, time.Now().UTC(), "wave-e13b-seed-"+waveE13BID(fishIndex))
	}
	collectOp := op()
	status, body = waveE13BCall(t, f.events, a, stockruntime.FishingCollectAwardMID, map[string]any{}, collectOp)
	if status != http.StatusOK {
		t.Fatalf("3023: %d %#v", status, body)
	}
	replyconformance.Check(t, stockruntime.FishingCollectAwardMID, body)
	awards = waveE1BAwards(t, body["awards"])
	if len(awards) != 1 || waveE1BNumber(t, awards[0]["table_id"]) != 120001207 || waveE1BNumber(t, awards[0]["item_num"]) != 1 {
		t.Fatalf("3023 awards = %#v", body["awards"])
	}
	if got := waveE10EStack(t, p, a, 120001207); got != 1 {
		t.Fatalf("collection gift stack = %d", got)
	}
	collectRaw, _ := json.Marshal(body)
	replayStatus, replayBody = waveE13BCall(t, f.events, a, stockruntime.FishingCollectAwardMID, map[string]any{}, collectOp)
	replayRaw, _ = json.Marshal(replayBody)
	if replayStatus != http.StatusOK || !bytes.Equal(collectRaw, replayRaw) {
		t.Fatalf("3023 replay = %d %#v", replayStatus, replayBody)
	}
	if got := waveE10EStack(t, p, a, 120001207); got != 1 {
		t.Fatalf("gift stack after replay = %d", got)
	}
	body = waveE13BCollectInfo(t, f.events, a)
	if got := waveE1BNumber(t, body["is_award"]); got != 1 {
		t.Fatalf("3022 after award is_award = %d", got)
	}
	status, body = waveE13BCall(t, f.events, a, stockruntime.FishingCollectAwardMID, map[string]any{}, op())
	if status != http.StatusConflict {
		t.Fatalf("3023 second award: %d %#v", status, body)
	}

	// Another player's catch is compared against the region row: server_max is
	// 1 only when it beats every stored catch of that fish.
	waveE10ESetStack(t, p, b, d.BaitItemIDs[0], 1)
	status, body = waveE13BCall(t, fb.events, b, stockruntime.FishingStartMID, map[string]any{}, op())
	if status != http.StatusOK {
		t.Fatalf("b 3016: %d %#v", status, body)
	}
	status, body = waveE13BCall(t, fb.events, b, stockruntime.FishingEndMID, map[string]any{"is_success": int64(1)}, op())
	if status != http.StatusOK {
		t.Fatalf("b 3017: %d %#v", status, body)
	}
	bFishID := waveE1BNumber(t, body["fish_id"])
	bWeight := waveE13BTenths(t, body["fish_weight"])
	var aWeight int64
	if err := p.QueryRow(ctx, `SELECT COALESCE((SELECT COALESCE((award_body->>'max_weight')::bigint,0) FROM player_event_claims WHERE player_id=$1 AND occurrence_id=$2 AND tier=$3 AND period='fish'),0)`,
		int64(a.PlayerID), occurrenceID, bFishID).Scan(&aWeight); err != nil {
		t.Fatalf("a weight: %v", err)
	}
	wantServerMax := int64(1)
	if aWeight >= bWeight {
		wantServerMax = 0
	}
	if got := waveE1BNumber(t, body["server_max"]); got != wantServerMax {
		t.Fatalf("b server_max = %d, want %d (a weight %d, b weight %d)", got, wantServerMax, aWeight, bWeight)
	}
	body = waveE13BCollectInfo(t, fb.events, b)
	server = body["server_collect"].(map[string]any)
	winner = server[waveE13BID(bFishID)].(map[string]any)
	wantName := "AnglerB"
	if aWeight >= bWeight {
		wantName = "AnglerA"
	}
	if winner["player_name"] != wantName {
		t.Fatalf("region winner = %#v, want %s", winner["player_name"], wantName)
	}
}
