//go:build postgres

package playerdisplay_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
	"time"

	"gxb.local/backend/v2/internal/adapters/postgres"
	"gxb.local/backend/v2/internal/adapters/postgres/commerceprivilegestore"
	"gxb.local/backend/v2/internal/adapters/postgres/contentstore"
	"gxb.local/backend/v2/internal/adapters/postgres/eventstore"
	"gxb.local/backend/v2/internal/adapters/postgres/i4store"
	"gxb.local/backend/v2/internal/adapters/postgres/i5store"
	"gxb.local/backend/v2/internal/adapters/postgres/kernelstore"
	"gxb.local/backend/v2/internal/adapters/postgres/rankingstore"
	"gxb.local/backend/v2/internal/adapters/stockruntime"
	"gxb.local/backend/v2/internal/application/activitydirectory"
	appevents "gxb.local/backend/v2/internal/application/events"
	appwavee11c "gxb.local/backend/v2/internal/application/events/wavee11c"
	appgen "gxb.local/backend/v2/internal/application/generation"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	d "gxb.local/backend/v2/internal/domain/events/wavee11c"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/domain/modes"
	eventranking "gxb.local/backend/v2/internal/domain/ranking"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

var waveE11CActivityIDs = []int64{d.Activity1125ID, d.Activity1129ID, d.Activity1152ID}

type waveE11CFixture struct {
	modules  appevents.Modules
	activity stockruntime.ActivityDispatcher
	reward   stockruntime.ActivityRewardDispatcher
	events   stockruntime.WaveE11CDispatcher
}

func waveE11CServices(t *testing.T, p *postgres.Pool) waveE11CFixture {
	t.Helper()
	child := func(activityID int64) *appwavee11c.Child {
		return &appwavee11c.Child{
			ActivityID: activityID,
			Claims:     eventstore.Store{}, Support: eventstore.Store{}, Scores: eventstore.Store{},
			Profiles: i4store.PlayerDirectoryReader{}, Gifts: eventstore.ContentGifts{},
			Charges:      commerceprivilegestore.Store{},
			Rankings:     eventstore.RankingBridge{Store: rankingstore.Store{}},
			BoardPolicy:  eventranking.TopForceBoard.Policy,
			Costs:        appi5.MaterialCostDebiter{Store: i5store.Store{Queryer: p}, Content: contentstore.Store{Queryer: p}},
			Entitlements: extensionEntitlements(p),
			Occurrences:  eventstore.Store{}, Reader: tx.Runner{DB: p},
		}
	}
	snow := child(d.Activity1125ID)
	support := child(d.Activity1129ID)
	party := child(d.Activity1152ID)
	modules, err := appevents.NewModules(appwavee11c.Module(snow), appwavee11c.Module(support), appwavee11c.Module(party))
	if err != nil {
		t.Fatal(err)
	}
	runner := tx.Runner{DB: p}
	mutations := appevents.MutationRunner{
		Timed:  appgen.TimedRunner{Binder: appgen.Binder{Time: postgres.AuthoritativeTime{Queryer: p}}, Runner: runner},
		Events: eventstore.Store{}, Fence: i5store.Store{Queryer: p}, Players: i4store.PlayerRootLocker{},
		Receipts: kernelstore.Store{}, ReceiptRead: kernelstore.Reader{Queryer: p}, Modules: modules,
	}
	snow.Mutations = &mutations
	support.Mutations = &mutations
	party.Mutations = &mutations
	service, err := appevents.NewClaimService(appevents.ClaimService{
		Runner: runner, Store: eventstore.Store{}, Fence: i5store.Store{Queryer: p}, Players: i4store.PlayerRootLocker{},
		Levels: i4store.PlayerDirectoryReader{}, Content: contentstore.Store{Queryer: p}, Modules: modules,
		Mutations: mutations, ChoiceGrant: extensionEntitlements(p).Grant,
	})
	if err != nil {
		t.Fatal(err)
	}
	registrations := appevents.ActivityRegistrations(eventstore.Store{}, p, nil, modules, waveE11CActivityIDs)
	registry, err := activitydirectory.NewRegistry(registrations, nil)
	if err != nil {
		t.Fatal(err)
	}
	runtime := activitydirectory.Runtime{Directory: activitydirectory.Directory{Registry: registry}, Time: postgres.AuthoritativeTime{Queryer: p}}
	return waveE11CFixture{
		modules:  modules,
		activity: stockruntime.ActivityDispatcher{Service: runtime, Reads: runner, Levels: i4store.PlayerDirectoryReader{}},
		reward:   stockruntime.ActivityRewardDispatcher{Service: service},
		events:   stockruntime.WaveE11CDispatcher{Snow: snow, Support: support, Party: party},
	}
}

func (f waveE11CFixture) forActor(a identity.ActorContext) waveE11CFixture {
	f.activity.Authority = playtestAuthority{a}
	f.reward.Authority = playtestAuthority{a}
	f.events.Authority = playtestAuthority{a}
	return f
}

func waveE11CCall(t *testing.T, dispatcher stockruntime.WaveE11CDispatcher, a identity.ActorContext, mid uint16, params map[string]any, op operation.Context) (int, map[string]any) {
	t.Helper()
	response := dispatcher.Dispatch(ctx, playtestRequestOp(a, mid, params, op))
	return response.HTTPStatus, response.Body
}

func waveE11CDetails234(t *testing.T, dispatcher stockruntime.ActivityDispatcher, a identity.ActorContext, activityID int64) map[string]any {
	t.Helper()
	response := dispatcher.Dispatch(ctx, playtestRequest(a, 234, map[string]any{"activity_id": activityID}))
	if response.HTTPStatus != http.StatusOK {
		t.Fatalf("234 %d: %d %#v", activityID, response.HTTPStatus, response.Body)
	}
	details, ok := response.Body["details"].(map[string]any)
	if !ok {
		t.Fatalf("234 %d details = %#v", activityID, response.Body)
	}
	return details
}

func waveE11CBaseInfo(t *testing.T, details map[string]any) map[string]any {
	t.Helper()
	base, ok := details["base_info"].(map[string]any)
	if !ok {
		t.Fatalf("base_info = %#v", details)
	}
	return base
}

func waveE11CNum(t *testing.T, value any) int64 {
	t.Helper()
	if n, ok := value.(json.Number); ok {
		v, err := n.Int64()
		if err != nil {
			t.Fatalf("json.Number %q: %v", n, err)
		}
		return v
	}
	return number(t, value)
}

func waveE11CClaims(t *testing.T, p *postgres.Pool, a identity.ActorContext, activityID int64, period string) int64 {
	t.Helper()
	return scalar(t, p, `SELECT COUNT(*) FROM player_event_claims WHERE player_id=$1
		AND occurrence_id IN (SELECT id FROM event_occurrences WHERE activity_id=$2) AND period=$3`,
		int64(a.PlayerID), activityID, period)
}

func waveE11CSetCrystal(t *testing.T, p *postgres.Pool, a identity.ActorContext, amount int64) {
	t.Helper()
	exec(t, p, `UPDATE player_currency_balances SET amount=$2, state_version=state_version+1, updated_at=clock_timestamp()
		WHERE player_id=$1 AND resource_key='crystal'`, int64(a.PlayerID), amount)
}

// waveE11CSwing lands one guaranteed super snow swing (hit rate 10000) and
// returns the MID 231 reply. awardID is the client's 1-based details.models
// position (SnowBallWindow.lua:488,659), not the model id.
func waveE11CSwing(t *testing.T, reward stockruntime.ActivityRewardDispatcher, a identity.ActorContext, awardID int64) map[string]any {
	t.Helper()
	status, body := waveE10EClaim(t, reward, a, map[string]any{
		"activity_id": d.Activity1125ID, "award_id": awardID, "sub_award_id": int64(1),
	}, op())
	if status != http.StatusOK {
		t.Fatalf("1125 swing %d: %d %#v", awardID, status, body)
	}
	if number(t, body["is_hit"]) != 1 {
		t.Fatalf("1125 swing %d is_hit = %#v", awardID, body["is_hit"])
	}
	return body
}

func TestEventWaveE11CNative(t *testing.T) {
	p := pool(t)
	installed(t, p)
	for _, activityID := range waveE11CActivityIDs {
		extensionReset(t, p, activityID)
	}
	a := bornActorOn(t, p, 1)
	b := bornActorOn(t, p, 1)
	base := waveE11CServices(t, p)
	f := base.forActor(a)
	fb := base.forActor(b)
	start := time.Now().UTC().Add(-time.Hour)
	for _, activityID := range waveE11CActivityIDs {
		waveE8D1DeployAndSchedule(t, p, base.modules, activityID, "7d", start)
	}
	exec(t, p, `UPDATE player_directory_profiles SET name=$2,lev=30 WHERE player_id=$1`, int64(a.PlayerID), "snow-a")
	exec(t, p, `UPDATE player_directory_profiles SET name=$2,lev=30 WHERE player_id=$1`, int64(b.PlayerID), "snow-b")

	// 1125: MID 229 and MID 234 serve the same 30-model snow list.
	details := waveE2Details(t, f.activity, a, d.Activity1125ID)
	models := waveE10EIntList(t, details["models"])
	if len(models) != int(d.SnowBallModelInitNum) {
		t.Fatalf("1125 models = %d, want %d", len(models), d.SnowBallModelInitNum)
	}
	for _, model := range models {
		if _, found := d.SnowBallModelOf(model); !found {
			t.Fatalf("1125 model %d is not an activity_snowball row", model)
		}
	}
	if lookup := waveE11CDetails234(t, f.activity, a, d.Activity1125ID); len(waveE10EIntList(t, lookup["models"])) != len(models) {
		t.Fatalf("1125 MID 234 models = %#v", lookup)
	}

	// 2466 buys ten normal snow balls for one hundred crystal. The same
	// operation replays the stored body; a short balance rolls back.
	startCrystal := crystalBalance(t, p, a)
	startBalls := waveE10EStack(t, p, a, d.SnowBallItemID)
	buyOp := op()
	buyStatus, buyBody := waveE11CCall(t, f.events, a, stockruntime.SnowBallBuyMID, map[string]any{}, buyOp)
	if buyStatus != http.StatusOK {
		t.Fatalf("1125 buy: %d %#v", buyStatus, buyBody)
	}
	if got := crystalBalance(t, p, a); got != startCrystal-d.SnowBallBuyCost {
		t.Fatalf("1125 buy crystal = %d, want %d", got, startCrystal-d.SnowBallBuyCost)
	}
	if got := waveE10EStack(t, p, a, d.SnowBallItemID); got != startBalls+d.SnowBallBuyNum {
		t.Fatalf("1125 buy balls = %d, want %d", got, startBalls+d.SnowBallBuyNum)
	}
	buyRaw, _ := json.Marshal(buyBody)
	replayStatus, replayBody := waveE11CCall(t, f.events, a, stockruntime.SnowBallBuyMID, map[string]any{}, buyOp)
	replayRaw, _ := json.Marshal(replayBody)
	if replayStatus != http.StatusOK || !bytes.Equal(buyRaw, replayRaw) {
		t.Fatalf("1125 buy replay = %d %#v", replayStatus, replayBody)
	}
	if got := crystalBalance(t, p, a); got != startCrystal-d.SnowBallBuyCost {
		t.Fatalf("1125 buy replay crystal = %d", got)
	}
	if got := waveE10EStack(t, p, a, d.SnowBallItemID); got != startBalls+d.SnowBallBuyNum {
		t.Fatalf("1125 buy replay balls = %d", got)
	}
	waveE11CSetCrystal(t, p, a, 50)
	shortStatus, shortBody := waveE11CCall(t, f.events, a, stockruntime.SnowBallBuyMID, map[string]any{}, op())
	if shortStatus != http.StatusConflict {
		t.Fatalf("1125 short buy = %d %#v", shortStatus, shortBody)
	}
	if got := crystalBalance(t, p, a); got != 50 {
		t.Fatalf("1125 short buy crystal = %d, want 50", got)
	}
	if got := waveE10EStack(t, p, a, d.SnowBallItemID); got != startBalls+d.SnowBallBuyNum {
		t.Fatalf("1125 short buy balls = %d", got)
	}
	waveE11CSetCrystal(t, p, a, 1000)

	// Normal background swing (award_id: 0, sub_award_id: 0) spends 1 normal
	// ball, returns is_hit=0 with empty awards, and does not change rank score.
	beforeBgBalls := waveE10EStack(t, p, a, d.SnowBallItemID)
	bgStatus, bgBody := waveE10EClaim(t, f.reward, a, map[string]any{
		"activity_id": d.Activity1125ID, "award_id": int64(0), "sub_award_id": int64(0), "snow_type": int64(d.SnowBallNormalType),
	}, op())
	if bgStatus != http.StatusOK {
		t.Fatalf("1125 background swing: %d %#v", bgStatus, bgBody)
	}
	if waveE11CNum(t, bgBody["is_hit"]) != 0 {
		t.Fatalf("1125 background swing is_hit = %#v, want 0", bgBody["is_hit"])
	}
	if bgAwards := waveE1BAwards(t, bgBody["awards"]); len(bgAwards) != 0 {
		t.Fatalf("1125 background swing awards = %#v, want empty", bgBody["awards"])
	}
	if got := waveE10EStack(t, p, a, d.SnowBallItemID); got != beforeBgBalls-1 {
		t.Fatalf("1125 background swing normal balls = %d, want %d", got, beforeBgBalls-1)
	}

	// Two guaranteed super swings for A and one for B order the 2467 board.
	waveE10ESetStack(t, p, a, d.SnowBallSuperItemID, 3)
	waveE10ESetStack(t, p, b, d.SnowBallSuperItemID, 3)
	waveE11CSwing(t, fb.reward, b, 1)
	waveE11CSwing(t, f.reward, a, 1)
	waveE11CSwing(t, f.reward, a, 1)

	// Enforce per-model DailyLimit on hits: find a limited model in A's board,
	// seed DailyLimit hits for today, and verify the next hit is refused without
	// spending a super snowball.
	snowDetails := waveE2Details(t, f.activity, a, d.Activity1125ID)
	if modelIDs := waveE10EIntList(t, snowDetails["models"]); len(modelIDs) > 0 {
		for idx, mid := range modelIDs {
			m, ok := d.SnowBallModelOf(mid)
			if !ok || m.DailyLimit <= 0 {
				continue
			}
			snowOccID := waveE10EOccurrence(t, p, d.Activity1125ID)
			dayPeriod := fmt.Sprintf("sb-%d-%d", m.ModelID, modes.Day(time.Now().UTC()))
			for tier := int64(1); tier <= m.DailyLimit; tier++ {
				exec(t, p, `INSERT INTO player_event_claims(player_id,occurrence_id,tier,period,choice,claimed_at,grant_receipt,award_body)
					VALUES($1,$2,$3,$4,1,$5,$6,'{}'::jsonb) ON CONFLICT DO NOTHING`,
					int64(a.PlayerID), snowOccID, tier, dayPeriod, time.Now().UTC(), fmt.Sprintf("wave-e11c-limit-%d-%d-%d", snowOccID, m.ModelID, tier))
			}
			beforeSuper := waveE10EStack(t, p, a, d.SnowBallSuperItemID)
			limStatus, limBody := waveE10EClaim(t, f.reward, a, map[string]any{
				"activity_id": d.Activity1125ID, "award_id": int64(idx + 1), "sub_award_id": int64(d.SnowBallSuperType),
			}, op())
			if limStatus != http.StatusConflict {
				t.Fatalf("1125 daily limit hit = %d %#v, want 409", limStatus, limBody)
			}
			if got := waveE10EStack(t, p, a, d.SnowBallSuperItemID); got != beforeSuper {
				t.Fatalf("1125 daily limit refusal spent super ball: got %d, want %d", got, beforeSuper)
			}
			break
		}
	}

	rankStatus, rankBody := waveE11CCall(t, f.events, a, stockruntime.SnowBallRankMID, map[string]any{}, op())
	if rankStatus != http.StatusOK {
		t.Fatalf("1125 rank: %d %#v", rankStatus, rankBody)
	}
	rows, ok := rankBody["list"].([]any)
	if !ok || len(rows) != 2 {
		t.Fatalf("1125 rank list = %#v", rankBody["list"])
	}
	first, ok := rows[0].(map[string]any)
	if !ok {
		t.Fatalf("1125 rank row = %#v", rows[0])
	}
	second, ok := rows[1].(map[string]any)
	if !ok {
		t.Fatalf("1125 rank row = %#v", rows[1])
	}
	if number(t, first["player_id"]) != int64(a.PlayerID) || number(t, first["score"]) != 2 || number(t, first["rank"]) != 1 {
		t.Fatalf("1125 rank first = %#v", first)
	}
	if first["player_name"] != "snow-a" || number(t, first["lev"]) != 30 {
		t.Fatalf("1125 rank first card = %#v", first)
	}
	if number(t, second["player_id"]) != int64(b.PlayerID) || number(t, second["score"]) != 1 || number(t, second["rank"]) != 2 {
		t.Fatalf("1125 rank second = %#v", second)
	}
	if number(t, rankBody["self_rank"]) != 1 || number(t, rankBody["self_score"]) != 2 {
		t.Fatalf("1125 rank self = %#v", rankBody)
	}
	_, rankB := waveE11CCall(t, fb.events, b, stockruntime.SnowBallRankMID, map[string]any{}, op())
	if number(t, rankB["self_rank"]) != 2 || number(t, rankB["self_score"]) != 1 {
		t.Fatalf("1125 rank B self = %#v", rankB)
	}

	// 1129: MID 229 and MID 234 serve the fresh support details.
	details = waveE2Details(t, f.activity, a, d.Activity1129ID)
	supportBase := waveE11CBaseInfo(t, details)
	if number(t, details["server_support"]) != 0 || number(t, supportBase["person_support"]) != 0 || number(t, supportBase["free_times"]) != 1 {
		t.Fatalf("1129 details = %#v", details)
	}
	if flags := waveE10EIntList(t, supportBase["is_awards"]); len(flags) != 3 || flags[0] != 0 {
		t.Fatalf("1129 is_awards = %#v", supportBase["is_awards"])
	}
	if lookup := waveE11CDetails234(t, f.activity, a, d.Activity1129ID); number(t, lookup["server_support"]) != 0 {
		t.Fatalf("1129 MID 234 = %#v", lookup)
	}

	// 2544: the first support of the day is free, the next costs 100 crystal.
	callCrystal := crystalBalance(t, p, a)
	freeStatus, freeBody := waveE11CCall(t, f.events, a, stockruntime.DaCallMID, map[string]any{}, op())
	if freeStatus != http.StatusOK {
		t.Fatalf("1129 free call: %d %#v", freeStatus, freeBody)
	}
	if got := crystalBalance(t, p, a); got != callCrystal {
		t.Fatalf("1129 free call crystal = %d, want %d", got, callCrystal)
	}
	if got := number(t, waveE11CBaseInfo(t, freeBody)["person_support"]); got != 1 {
		t.Fatalf("1129 free call person_support = %d", got)
	}
	if got := number(t, waveE11CBaseInfo(t, freeBody)["free_times"]); got != 0 {
		t.Fatalf("1129 free call free_times = %d", got)
	}
	paidOp := op()
	paidStatus, paidBody := waveE11CCall(t, f.events, a, stockruntime.DaCallMID, map[string]any{}, paidOp)
	if paidStatus != http.StatusOK {
		t.Fatalf("1129 paid call: %d %#v", paidStatus, paidBody)
	}
	if got := crystalBalance(t, p, a); got != callCrystal-d.SupportCost {
		t.Fatalf("1129 paid call crystal = %d, want %d", got, callCrystal-d.SupportCost)
	}
	if got := number(t, waveE11CBaseInfo(t, paidBody)["person_support"]); got != 2 {
		t.Fatalf("1129 paid call person_support = %d", got)
	}
	paidRaw, _ := json.Marshal(paidBody)
	replayStatus, replayBody = waveE11CCall(t, f.events, a, stockruntime.DaCallMID, map[string]any{}, paidOp)
	replayRaw, _ = json.Marshal(replayBody)
	if replayStatus != http.StatusOK || !bytes.Equal(paidRaw, replayRaw) {
		t.Fatalf("1129 paid call replay = %d %#v", replayStatus, replayBody)
	}
	if got := crystalBalance(t, p, a); got != callCrystal-d.SupportCost {
		t.Fatalf("1129 paid call replay crystal = %d", got)
	}
	if got := waveE11CClaims(t, p, a, d.Activity1129ID, "support"); got != 2 {
		t.Fatalf("1129 paid call replay claims = %d, want 2", got)
	}

	// A short balance refuses the call and rolls the claim back.
	waveE11CSetCrystal(t, p, a, 50)
	shortStatus, shortBody = waveE11CCall(t, f.events, a, stockruntime.DaCallMID, map[string]any{}, op())
	if shortStatus != http.StatusConflict {
		t.Fatalf("1129 short call = %d %#v", shortStatus, shortBody)
	}
	if got := crystalBalance(t, p, a); got != 50 {
		t.Fatalf("1129 short call crystal = %d, want 50", got)
	}
	if got := waveE11CClaims(t, p, a, d.Activity1129ID, "support"); got != 2 {
		t.Fatalf("1129 short call claims = %d, want 2", got)
	}
	details = waveE2Details(t, f.activity, a, d.Activity1129ID)
	if got := number(t, waveE11CBaseInfo(t, details)["person_support"]); got != 2 {
		t.Fatalf("1129 short call person_support = %d, want 2", got)
	}
	waveE11CSetCrystal(t, p, a, 1000)
	for index := 0; index < 3; index++ {
		status, body := waveE11CCall(t, f.events, a, stockruntime.DaCallMID, map[string]any{}, op())
		if status != http.StatusOK {
			t.Fatalf("1129 call #%d: %d %#v", index+3, status, body)
		}
	}
	details = waveE2Details(t, f.activity, a, d.Activity1129ID)
	if got := number(t, waveE11CBaseInfo(t, details)["person_support"]); got != 5 {
		t.Fatalf("1129 person_support = %d, want 5", got)
	}

	// The personal row opens at five popularity and pays its gift once.
	claimStatus, claimBody := waveE10EClaim(t, f.reward, a, map[string]any{
		"activity_id": d.Activity1129ID, "award_id": int64(1),
	}, op())
	if claimStatus != http.StatusOK {
		t.Fatalf("1129 row 1 claim: %d %#v", claimStatus, claimBody)
	}
	if awards := waveE1BAwards(t, claimBody["awards"]); len(awards) == 0 {
		t.Fatalf("1129 row 1 awards = %#v", claimBody["awards"])
	}
	details = waveE2Details(t, f.activity, a, d.Activity1129ID)
	if flags := waveE10EIntList(t, waveE11CBaseInfo(t, details)["is_awards"]); len(flags) != 3 || flags[0] != 1 {
		t.Fatalf("1129 is_awards after claim = %#v", waveE11CBaseInfo(t, details)["is_awards"])
	}

	// 1152: MID 229 and MID 234 serve day one, stage one and its nine missions.
	details = waveE2Details(t, f.activity, a, d.Activity1152ID)
	if number(t, details["day_count"]) != 1 {
		t.Fatalf("1152 day_count = %#v", details["day_count"])
	}
	if got := number(t, waveE11CBaseInfo(t, details)["stars"]); got != 0 {
		t.Fatalf("1152 stars = %d, want 0", got)
	}
	missions, ok := details["mission_list"].([]any)
	if !ok || len(missions) != 9 {
		t.Fatalf("1152 mission_list = %#v", details["mission_list"])
	}
	firstMission, ok := missions[0].(map[string]any)
	if !ok {
		t.Fatalf("1152 mission row = %#v", missions[0])
	}
	if number(t, firstMission["mission_id"]) != 1001 || number(t, firstMission["is_complete"]) != 1 || number(t, firstMission["is_award"]) != 0 {
		t.Fatalf("1152 mission 1001 = %#v", firstMission)
	}
	if lookup := waveE11CDetails234(t, f.activity, a, d.Activity1152ID); number(t, lookup["day_count"]) != 1 {
		t.Fatalf("1152 MID 234 = %#v", lookup)
	}

	// The login mission is complete on the first day and pays one star.
	loginStatus, loginBody := waveE10EClaim(t, f.reward, a, map[string]any{
		"activity_id": d.Activity1152ID, "award_id": int64(1001),
	}, op())
	if loginStatus != http.StatusOK {
		t.Fatalf("1152 login claim: %d %#v", loginStatus, loginBody)
	}
	if got := waveE11CNum(t, waveE11CBaseInfo(t, loginBody)["stars"]); got != 1 {
		t.Fatalf("1152 login claim stars = %d, want 1", got)
	}

	// 2572 refuses the five-star box at one star, then pays it at five.
	belowStatus, belowBody := waveE11CCall(t, f.events, a, stockruntime.PartyStarAwardMID, map[string]any{"award_id": int64(1)}, op())
	if belowStatus != http.StatusConflict {
		t.Fatalf("1152 star award at one star = %d %#v", belowStatus, belowBody)
	}
	occurrenceID := waveE10EOccurrence(t, p, d.Activity1152ID)
	for _, tier := range []int64{1002, 1003, 1004, 1005} {
		exec(t, p, `INSERT INTO player_event_claims(player_id,occurrence_id,tier,period,choice,claimed_at,grant_receipt,award_body)
			VALUES($1,$2,$3,'party-stage-1',1,$4,$5,'{}'::jsonb)`,
			int64(a.PlayerID), occurrenceID, tier, time.Now().UTC(), fmt.Sprintf("wave-e11c-%d-%d", occurrenceID, tier))
	}
	details = waveE2Details(t, f.activity, a, d.Activity1152ID)
	if got := number(t, waveE11CBaseInfo(t, details)["stars"]); got != 5 {
		t.Fatalf("1152 stars = %d, want 5", got)
	}
	starOp := op()
	starStatus, starBody := waveE11CCall(t, f.events, a, stockruntime.PartyStarAwardMID, map[string]any{"award_id": int64(1)}, starOp)
	if starStatus != http.StatusOK {
		t.Fatalf("1152 star award: %d %#v", starStatus, starBody)
	}
	if awards := waveE1BAwards(t, starBody["awards"]); len(awards) == 0 {
		t.Fatalf("1152 star award awards = %#v", starBody["awards"])
	}
	starRaw, _ := json.Marshal(starBody)
	replayStarStatus, replayStarBody := waveE11CCall(t, f.events, a, stockruntime.PartyStarAwardMID, map[string]any{"award_id": int64(1)}, starOp)
	replayStarRaw, _ := json.Marshal(replayStarBody)
	if replayStarStatus != http.StatusOK || !bytes.Equal(starRaw, replayStarRaw) {
		t.Fatalf("1152 star award replay = %d %#v", replayStarStatus, replayStarBody)
	}
	if got := waveE11CClaims(t, p, a, d.Activity1152ID, "party-star-extra"); got != 1 {
		t.Fatalf("1152 star award replay claims = %d, want 1", got)
	}
	details = waveE2Details(t, f.activity, a, d.Activity1152ID)
	if flags := waveE10EIntList(t, waveE11CBaseInfo(t, details)["is_extra_awards"]); len(flags) != 3 || flags[0] != 1 {
		t.Fatalf("1152 is_extra_awards = %#v", waveE11CBaseInfo(t, details)["is_extra_awards"])
	}
	if status, body := waveE11CCall(t, f.events, a, stockruntime.PartyStarAwardMID, map[string]any{"award_id": int64(1)}, op()); status != http.StatusConflict {
		t.Fatalf("1152 second star award = %d %#v", status, body)
	}
}
