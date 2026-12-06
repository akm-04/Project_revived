//go:build postgres

package playerdisplay_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	pg "gxb.local/backend/v2/internal/adapters/postgres"
	"gxb.local/backend/v2/internal/adapters/postgres/characterbirth"
	"gxb.local/backend/v2/internal/adapters/postgres/characterstore"
	"gxb.local/backend/v2/internal/adapters/postgres/commerceprivilegestore"
	"gxb.local/backend/v2/internal/adapters/postgres/contentstore"
	"gxb.local/backend/v2/internal/adapters/postgres/eventstore"
	"gxb.local/backend/v2/internal/adapters/postgres/i4store"
	"gxb.local/backend/v2/internal/adapters/postgres/i5store"
	"gxb.local/backend/v2/internal/adapters/postgres/kernelstore"
	"gxb.local/backend/v2/internal/adapters/postgres/operatorstore"
	"gxb.local/backend/v2/internal/adapters/stockruntime"
	"gxb.local/backend/v2/internal/application/activitydirectory"
	apphero "gxb.local/backend/v2/internal/application/characterhero"
	appevents "gxb.local/backend/v2/internal/application/events"
	appeventsanniversarygacha "gxb.local/backend/v2/internal/application/events/anniversarygacha"
	appeventscardmatch "gxb.local/backend/v2/internal/application/events/cardmatch"
	appgen "gxb.local/backend/v2/internal/application/generation"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/application/operator"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/clock"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/tx"
	heroproj "gxb.local/backend/v2/internal/projection/hero"
)

type waveE7BFixture struct {
	modules   appevents.Modules
	activity  stockruntime.ActivityDispatcher
	reward    stockruntime.ActivityRewardDispatcher
	gacha     stockruntime.AnniversaryGachaDispatcher
	cardMatch stockruntime.CardMatchDispatcher
}

var waveE7BAllIDs = []int64{1187, 1161}

func waveE7BServices(t *testing.T, p *pg.Pool) waveE7BFixture {
	t.Helper()
	content := contentstore.Store{Queryer: p}
	values := i5store.Store{Queryer: p}
	runner := tx.Runner{DB: p}
	receipts := kernelstore.Store{}
	i5svc := compositeI5(p)
	heroDB := characterstore.Store{Queryer: p}
	heroSvc := apphero.Service{AcquisitionStore: heroDB, Acquisition: content,
		CollectionAdmission: apphero.CatalogCollectionAdmission{Content: content},
		FreshFacets:         characterbirth.FreshHeroFacets(), Content: content, Progression: content,
		ProgressionStore: heroDB, Economy: appi5.HeroProgressionDebiter{Store: values, Content: content}}
	choiceGrant := appevents.ChoiceGrant{HeroContent: content, Heroes: heroSvc, Fragments: content, Grants: i5svc,
		HeroWire: heroproj.StockAwardHero, Exchange: i5svc}

	gacha := &appeventsanniversarygacha.Child{
		Store: eventstore.Store{}, Logins: eventstore.Store{}, Facts: eventstore.Store{},
		ChargeCoins: commerceprivilegestore.Store{}, Grant: choiceGrant, TradingCards: summonMode(p),
	}
	cardMatch := &appeventscardmatch.Child{
		Store: eventstore.Store{}, Costs: appi5.MaterialCostDebiter{Store: values, Content: content},
		Grant: choiceGrant,
	}
	modules, err := appevents.NewModules(
		appeventsanniversarygacha.Module(gacha),
		appeventscardmatch.Module(cardMatch),
	)
	if err != nil {
		t.Fatal(err)
	}
	mutations := appevents.MutationRunner{
		Timed:  appgen.TimedRunner{Binder: appgen.Binder{Time: pg.AuthoritativeTime{Queryer: p}}, Runner: runner},
		Events: eventstore.Store{}, Fence: values, Players: i4store.PlayerRootLocker{},
		Receipts: receipts, ReceiptRead: kernelstore.Reader{Queryer: p}, Modules: modules,
	}
	gacha.Mutations = &mutations
	cardMatch.Mutations = &mutations

	claims, err := appevents.NewClaimService(appevents.ClaimService{
		Runner: runner, Store: eventstore.Store{}, Fence: values, Players: i4store.PlayerRootLocker{},
		Levels: i4store.PlayerDirectoryReader{}, Content: content,
		Modules: modules, Mutations: mutations, ChoiceGrant: choiceGrant,
	})
	if err != nil {
		t.Fatal(err)
	}
	registrations := appevents.ActivityRegistrations(eventstore.Store{}, p, nil, modules, waveE7BAllIDs)
	registry, err := activitydirectory.NewRegistry(registrations, nil)
	if err != nil {
		t.Fatal(err)
	}
	runtime := activitydirectory.Runtime{Directory: activitydirectory.Directory{Registry: registry}, Time: pg.AuthoritativeTime{Queryer: p}}

	return waveE7BFixture{
		modules:   modules,
		activity:  stockruntime.ActivityDispatcher{Service: runtime, Reads: runner, Levels: i4store.PlayerDirectoryReader{}},
		reward:    stockruntime.ActivityRewardDispatcher{Service: claims},
		gacha:     stockruntime.AnniversaryGachaDispatcher{Service: gacha},
		cardMatch: stockruntime.CardMatchDispatcher{Service: cardMatch},
	}
}

func (f waveE7BFixture) forActor(a identity.ActorContext) waveE7BFixture {
	f.activity.Authority = playtestAuthority{a}
	f.reward.Authority = playtestAuthority{a}
	f.gacha.Authority = playtestAuthority{a}
	f.cardMatch.Authority = playtestAuthority{a}
	return f
}

// e7bNumber reads a details array element, which the stock wire renders as a
// decimal string.
func e7bNumber(t *testing.T, v any) int64 {
	t.Helper()
	switch x := v.(type) {
	case string:
		n, err := strconv.ParseInt(x, 10, 64)
		if err != nil {
			t.Fatalf("details number %q: %v", x, err)
		}
		return n
	case json.Number:
		n, err := x.Int64()
		if err != nil {
			t.Fatalf("details number %q: %v", x, err)
		}
		return n
	case float64:
		return int64(x)
	case int64:
		return x
	default:
		t.Fatalf("unexpected details number %T (%#v)", v, v)
		return 0
	}
}

func e7bSliceLen(v any) int {
	switch s := v.(type) {
	case []any:
		return len(s)
	case []map[string]any:
		return len(s)
	case []int64:
		return len(s)
	default:
		return 0
	}
}

func TestEventWaveE7BNative(t *testing.T) {
	p := pool(t)
	_ = installed(t, p)
	a := bornActor(t, p)
	f := waveE7BServices(t, p).forActor(a)

	hooks, err := appevents.NewHookRegistry()
	if err != nil {
		t.Fatal(err)
	}
	commands := appevents.Commands{
		Store: eventstore.Store{}, Coverage: eventsCoverage{}, Gifts: eventstore.ContentGifts{},
		Catalogue: eventstore.ContentCatalogue{}, Hooks: hooks, DisplayUnsafe: appevents.DisplayUnsafeActivities{},
		Content: contentstore.Store{Queryer: p}, Modules: f.modules,
	}
	bus := operator.Bus{Runner: tx.Runner{DB: p}, Clock: clock.System{}, Store: operatorstore.Store{}, Handlers: commands.Handlers()}
	start := time.Now().UTC().Add(-48 * time.Hour).Format(time.RFC3339)
	for _, id := range waveE7BAllIDs {
		raw, err := os.ReadFile(fmt.Sprintf("../../../internal/content/events/definitions/%d.json", id))
		if err != nil {
			t.Fatalf("read %d.json: %v", id, err)
		}
		key, _ := ids.NewUUID()
		cmd, err := operator.NewCommand("events.definition.deploy", operator.Envelope{Principal: "root", Role: operator.RoleRoot, Scope: "global", Reason: "wave e7b native", SemanticKey: key.String()}, json.RawMessage(raw))
		if err != nil {
			t.Fatal(err)
		}
		outcome, err := bus.Execute(ctx, cmd)
		if err != nil {
			t.Fatalf("deploy %d: %v", id, err)
		}
		if outcome.State != operator.StateApplied && !strings.Contains(string(outcome.Result), appevents.CodeRevisionExists) {
			t.Fatalf("deploy %d: %s %s", id, outcome.State, outcome.Result)
		}
		scheduleBody, _ := json.Marshal(map[string]any{"activity_id": id, "logical_server_ids": []int64{1}, "duration": "7d", "start": start})
		sKey, _ := ids.NewUUID()
		scmd, err := operator.NewCommand("events.schedule", operator.Envelope{Principal: "root", Role: operator.RoleRoot, Scope: "global", Reason: "wave e7b native", SemanticKey: sKey.String()}, json.RawMessage(scheduleBody))
		if err != nil {
			t.Fatal(err)
		}
		soutcome, err := bus.Execute(ctx, scmd)
		if err != nil {
			t.Fatalf("schedule %d: %v", id, err)
		}
		if soutcome.State != operator.StateApplied && !strings.Contains(string(soutcome.Result), appevents.CodeOverlap) {
			t.Fatalf("schedule %d: %s %s", id, soutcome.State, soutcome.Result)
		}
	}

	detailsOf := func(activityID int64) map[string]any {
		t.Helper()
		resp := f.activity.Dispatch(ctx, playtestRequestOp(a, 234, map[string]any{"activity_id": activityID}, op()))
		body := waveE1BReply(t, resp)
		det, _ := body["details"].(map[string]any)
		if det == nil {
			t.Fatalf("MID 234(%d) missing details: %#v", activityID, body)
		}
		return det
	}

	// Event 1187: two distinct game days each reaching 150 daily-quest medals
	// give two draw coins; a partial 100-medal day does not add a coin.
	nowUTC := time.Now().UTC()
	exec(t, p, `INSERT INTO event_player_facts(player_id,fact_key,kind,source_domain,source_business_key,delta,value,occurred_at)
VALUES($1,$2,'DAILY_QUEST_MEDAL','native','e7b-medal-d1',150,150,$3),
      ($1,$4,'DAILY_QUEST_MEDAL','native','e7b-medal-d2',150,150,$5)`,
		int64(a.PlayerID), "e7b-medal-d1-"+uuid().String(), nowUTC.Add(-25*time.Hour),
		"e7b-medal-d2-"+uuid().String(), nowUTC.Add(-30*time.Minute))
	det1187 := detailsOf(1187)
	if waveE1BNumber(t, det1187["times"]) != 2 {
		t.Fatalf("1187 times = %v, want 2", det1187["times"])
	}
	recInfo, _ := det1187["record_info"].(map[string]any)
	if recInfo == nil || waveE1BNumber(t, recInfo["cur_num"]) != 0 || waveE1BNumber(t, recInfo["record"]) != 0 {
		t.Fatalf("1187 record_info = %#v", det1187["record_info"])
	}

	pull1Op := op()
	resp := f.reward.Dispatch(ctx, playtestRequestOp(a, 231, map[string]any{"activity_id": int64(1187), "sub_award_id": int64(1)}, pull1Op))
	body := waveE1BReply(t, resp)
	recInfo, _ = body["record_info"].(map[string]any)
	singleAwards := waveE1BAwards(t, body["awards"])
	if len(singleAwards) != 2 || singleAwards[1]["type"] != "summon_coin" || waveE1BNumber(t, singleAwards[1]["item_num"]) != 1 || recInfo == nil || waveE1BNumber(t, recInfo["cur_num"]) != 1 {
		t.Fatalf("1187 single pull reply = %#v", body)
	}
	// Exact-op replay on MID 231 must return identical state without spending a second coin.
	respReplay := f.reward.Dispatch(ctx, playtestRequestOp(a, 231, map[string]any{"activity_id": int64(1187), "sub_award_id": int64(1)}, pull1Op))
	bodyReplay := waveE1BReply(t, respReplay)
	if e7bSliceLen(bodyReplay["awards"]) != 2 || waveE1BNumber(t, detailsOf(1187)["times"]) != 1 {
		t.Fatalf("1187 single pull exact replay = %#v, times = %v", bodyReplay, detailsOf(1187)["times"])
	}
	resp = f.reward.Dispatch(ctx, playtestRequestOp(a, 231, map[string]any{"activity_id": int64(1187), "sub_award_id": int64(2)}, op()))
	body = waveE1BReply(t, resp)
	recInfo, _ = body["record_info"].(map[string]any)
	lastAwards := waveE1BAwards(t, body["awards"])
	if len(lastAwards) != 2 || lastAwards[1]["type"] != "summon_coin" || waveE1BNumber(t, lastAwards[1]["item_num"]) != 1 || recInfo == nil || waveE1BNumber(t, recInfo["cur_num"]) != 2 {
		t.Fatalf("1187 ten pull with one coin left = %#v", body)
	}
	if got := waveE1BNumber(t, detailsOf(1187)["times"]); got != 0 {
		t.Fatalf("1187 times after both pulls = %d, want 0", got)
	}

	// Three pulls short of nothing: seed the pity at 60 and claim the MID 3107 gift,
	// then verify exact-op replay does not double-grant or fail.
	exec(t, p, `UPDATE event_anniversary_gacha_state SET draws=60 WHERE player_id=$1 AND occurrence_id IN
(SELECT id FROM event_occurrences WHERE activity_id=1187)`, int64(a.PlayerID))
	giftOp := op()
	resp = f.gacha.Dispatch(ctx, playtestRequestOp(a, 3107, map[string]any{"activity_id": int64(1187), "award_id": int64(1)}, giftOp))
	body = waveE1BReply(t, resp)
	recInfo, _ = body["record_info"].(map[string]any)
	if e7bSliceLen(body["awards"]) != 1 || recInfo == nil || waveE1BNumber(t, recInfo["record"]) != 0 {
		t.Fatalf("1187 MID 3107 reply = %#v", body)
	}
	respGiftReplay := f.gacha.Dispatch(ctx, playtestRequestOp(a, 3107, map[string]any{"activity_id": int64(1187), "award_id": int64(1)}, giftOp))
	bodyGiftReplay := waveE1BReply(t, respGiftReplay)
	if e7bSliceLen(bodyGiftReplay["awards"]) != 1 {
		t.Fatalf("1187 MID 3107 exact replay = %#v", bodyGiftReplay)
	}

	// Event 1161: empty board first, then the paired slots and a charged new turn.
	det1161 := detailsOf(1161)
	if e7bSliceLen(det1161["cards"]) != 0 || e7bSliceLen(det1161["record"]) != 18 || e7bSliceLen(det1161["exchange_times"]) != 7 {
		t.Fatalf("1161 initial details = %#v", det1161)
	}
	resp = f.cardMatch.Dispatch(ctx, playtestRequestOp(a, 2581, map[string]any{"pos": int64(1)}, op()))
	body = waveE1BReply(t, resp)
	base, _ := body["base_info"].(map[string]any)
	if base == nil || e7bSliceLen(base["cards"]) != 9 || e7bSliceLen(base["record"]) != 18 {
		t.Fatalf("1161 first flip base_info = %#v", body)
	}
	if _, present := body["awards"]; present {
		t.Fatalf("1161 first flip carried awards: %#v", body)
	}
	if waveE1BNumber(t, detailsOf(1161)["scores"]) != 0 {
		t.Fatalf("1161 scores after a miss = %v", detailsOf(1161)["scores"])
	}
	resp = f.cardMatch.Dispatch(ctx, playtestRequestOp(a, 2581, map[string]any{"pos": int64(2)}, op()))
	body = waveE1BReply(t, resp)
	if e7bSliceLen(body["awards"]) != 1 {
		t.Fatalf("1161 matched pair awards = %#v", body)
	}
	turnOp := op()
	resp = f.cardMatch.Dispatch(ctx, playtestRequestOp(a, 2580, map[string]any{}, turnOp))
	body = waveE1BReply(t, resp)
	if e7bSliceLen(body["cards"]) != 9 || e7bSliceLen(body["record"]) != 18 {
		t.Fatalf("1161 MID 2580 reply = %#v", body)
	}
	// Exact-op replay on MID 2580 must not debit crystal a second time.
	respTurnReplay := f.cardMatch.Dispatch(ctx, playtestRequestOp(a, 2580, map[string]any{}, turnOp))
	_ = waveE1BReply(t, respTurnReplay)
	var crystal int64
	if err := p.Raw().QueryRow(ctx, `SELECT amount FROM player_currency_balances WHERE player_id=$1 AND resource_key='crystal'`, int64(a.PlayerID)).Scan(&crystal); err != nil {
		t.Fatal(err)
	}
	if crystal != 900 {
		t.Fatalf("crystal after new turn + exact replay = %d, want 900", crystal)
	}

	// The special pair pays one score, then the seven-row shop spends it. The
	// new turn reshuffled the board, so read the fresh one.
	board := detailsOf(1161)["cards"].([]any)
	special := -1
	for index, value := range board {
		if e7bNumber(t, value) == 16 {
			special = index + 1
			break
		}
	}
	if special < 1 {
		t.Fatalf("1161 board has no special card: %#v", board)
	}
	first := int64((special-1)*2 + 1)
	resp = f.cardMatch.Dispatch(ctx, playtestRequestOp(a, 2581, map[string]any{"pos": first}, op()))
	_ = waveE1BReply(t, resp)
	resp = f.cardMatch.Dispatch(ctx, playtestRequestOp(a, 2581, map[string]any{"pos": first + 1}, op()))
	body = waveE1BReply(t, resp)
	base, _ = body["base_info"].(map[string]any)
	if base == nil || e7bNumber(t, base["scores"]) != 1 {
		t.Fatalf("1161 special pair base_info = %#v", body)
	}
	resp = f.reward.Dispatch(ctx, playtestRequestOp(a, 231, map[string]any{"activity_id": int64(1161), "award_id": int64(4)}, op()))
	body = waveE1BReply(t, resp)
	if e7bSliceLen(body["awards"]) != 1 || waveE1BNumber(t, body["scores"]) != 0 {
		t.Fatalf("1161 shop reply = %#v", body)
	}
	resp = f.reward.Dispatch(ctx, playtestRequestOp(a, 231, map[string]any{"activity_id": int64(1161), "award_id": int64(4)}, op()))
	if resp.HTTPStatus == http.StatusOK {
		t.Fatalf("1161 shop spent the same score twice: %#v", resp.Body)
	}

	// Debit-failure rollback proof: drain crystal below 100 and confirm MID 2580
	// refuses without mutating crystal or resetting the board.
	exec(t, p, `UPDATE player_currency_balances SET amount=50 WHERE player_id=$1 AND resource_key='crystal'`, int64(a.PlayerID))
	beforeTurnCards := fmt.Sprintf("%v", detailsOf(1161)["cards"])
	respFail := f.cardMatch.Dispatch(ctx, playtestRequestOp(a, 2580, map[string]any{}, op()))
	if respFail.HTTPStatus == http.StatusOK {
		t.Fatalf("1161 MID 2580 succeeded with only 50 crystal: %#v", respFail.Body)
	}
	if err := p.Raw().QueryRow(ctx, `SELECT amount FROM player_currency_balances WHERE player_id=$1 AND resource_key='crystal'`, int64(a.PlayerID)).Scan(&crystal); err != nil {
		t.Fatal(err)
	}
	if crystal != 50 {
		t.Fatalf("crystal after failed MID 2580 = %d, want 50", crystal)
	}
	if afterTurnCards := fmt.Sprintf("%v", detailsOf(1161)["cards"]); afterTurnCards != beforeTurnCards {
		t.Fatalf("1161 board mutated on failed MID 2580: %s -> %s", beforeTurnCards, afterTurnCards)
	}
}
