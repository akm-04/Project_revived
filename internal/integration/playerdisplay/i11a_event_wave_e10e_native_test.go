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
	"gxb.local/backend/v2/internal/adapters/postgres/contentstore"
	"gxb.local/backend/v2/internal/adapters/postgres/eventstore"
	"gxb.local/backend/v2/internal/adapters/postgres/i4store"
	"gxb.local/backend/v2/internal/adapters/postgres/i5store"
	"gxb.local/backend/v2/internal/adapters/postgres/kernelstore"
	"gxb.local/backend/v2/internal/adapters/stockruntime"
	"gxb.local/backend/v2/internal/application/activitydirectory"
	appevents "gxb.local/backend/v2/internal/application/events"
	appwavee10e "gxb.local/backend/v2/internal/application/events/wavee10e"
	appgen "gxb.local/backend/v2/internal/application/generation"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	d "gxb.local/backend/v2/internal/domain/events/wavee10e"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

var waveE10EActivityIDs = []int64{d.LoveLetterActivityID, d.SakuraFestivalActivityID}

type waveE10EFixture struct {
	modules    appevents.Modules
	activity   stockruntime.ActivityDispatcher
	reward     stockruntime.ActivityRewardDispatcher
	loveLetter stockruntime.WaveE10EDispatcher
	sakura     stockruntime.WaveE10EDispatcher
}

func waveE10EServices(t *testing.T, p *postgres.Pool) waveE10EFixture {
	t.Helper()
	child := func(activityID int64) *appwavee10e.Child {
		return &appwavee10e.Child{
			ActivityID: activityID, ClaimCounts: eventstore.Store{}, ClaimResets: eventstore.Store{},
			Privileges: privilegeProvider(p), Rewards: eventstore.ContentCatalogue{},
			Costs:        appi5.MaterialCostDebiter{Store: i5store.Store{Queryer: p}, Content: contentstore.Store{Queryer: p}},
			Entitlements: extensionEntitlements(p),
		}
	}
	loveLetter := child(d.LoveLetterActivityID)
	sakura := child(d.SakuraFestivalActivityID)
	modules, err := appevents.NewModules(appwavee10e.Module(loveLetter), appwavee10e.Module(sakura))
	if err != nil {
		t.Fatal(err)
	}
	runner := tx.Runner{DB: p}
	mutations := appevents.MutationRunner{
		Timed:  appgen.TimedRunner{Binder: appgen.Binder{Time: postgres.AuthoritativeTime{Queryer: p}}, Runner: runner},
		Events: eventstore.Store{}, Fence: i5store.Store{Queryer: p}, Players: i4store.PlayerRootLocker{},
		Receipts: kernelstore.Store{}, ReceiptRead: kernelstore.Reader{Queryer: p}, Modules: modules,
	}
	loveLetter.Mutations = &mutations
	sakura.Mutations = &mutations
	service, err := appevents.NewClaimService(appevents.ClaimService{
		Runner: runner, Store: eventstore.Store{}, Fence: i5store.Store{Queryer: p}, Players: i4store.PlayerRootLocker{},
		Levels: i4store.PlayerDirectoryReader{}, Content: contentstore.Store{Queryer: p}, Modules: modules,
		Mutations: mutations, ChoiceGrant: extensionEntitlements(p).Grant,
	})
	if err != nil {
		t.Fatal(err)
	}
	registrations := appevents.ActivityRegistrations(eventstore.Store{}, p, nil, modules, waveE10EActivityIDs)
	registry, err := activitydirectory.NewRegistry(registrations, nil)
	if err != nil {
		t.Fatal(err)
	}
	runtime := activitydirectory.Runtime{Directory: activitydirectory.Directory{Registry: registry}, Time: postgres.AuthoritativeTime{Queryer: p}}
	return waveE10EFixture{
		modules:    modules,
		activity:   stockruntime.ActivityDispatcher{Service: runtime, Reads: runner, Levels: i4store.PlayerDirectoryReader{}},
		reward:     stockruntime.ActivityRewardDispatcher{Service: service},
		loveLetter: stockruntime.WaveE10EDispatcher{Service: loveLetter},
		sakura:     stockruntime.WaveE10EDispatcher{Service: sakura},
	}
}

func (f waveE10EFixture) forActor(a identity.ActorContext) waveE10EFixture {
	f.activity.Authority = playtestAuthority{a}
	f.reward.Authority = playtestAuthority{a}
	f.loveLetter.Authority = playtestAuthority{a}
	f.sakura.Authority = playtestAuthority{a}
	return f
}

func waveE10ECall(t *testing.T, dispatcher stockruntime.WaveE10EDispatcher, a identity.ActorContext, mid uint16, params map[string]any, op operation.Context) (int, map[string]any) {
	t.Helper()
	response := dispatcher.Dispatch(ctx, playtestRequestOp(a, mid, params, op))
	return response.HTTPStatus, response.Body
}

func waveE10EClaim(t *testing.T, reward stockruntime.ActivityRewardDispatcher, a identity.ActorContext, params map[string]any, op operation.Context) (int, map[string]any) {
	t.Helper()
	response := reward.Dispatch(ctx, playtestRequestOp(a, 231, params, op))
	return response.HTTPStatus, response.Body
}

func waveE10ENumber(t *testing.T, value any) int64 {
	t.Helper()
	switch number := value.(type) {
	case int64:
		return number
	case float64:
		return int64(number)
	case json.Number:
		parsed, err := number.Int64()
		if err != nil {
			t.Fatalf("reply number = %#v: %v", value, err)
		}
		return parsed
	default:
		t.Fatalf("reply number = %#v", value)
		return 0
	}
}

func waveE10EStack(t *testing.T, p *postgres.Pool, a identity.ActorContext, itemID int64) int64 {
	t.Helper()
	var quantity int64
	if err := p.QueryRow(ctx, "SELECT COALESCE((SELECT quantity FROM player_item_stacks WHERE player_id=$1 AND item_id=$2),0)", int64(a.PlayerID), itemID).Scan(&quantity); err != nil {
		t.Fatalf("stack %d: %v", itemID, err)
	}
	return quantity
}

func waveE10ESetStack(t *testing.T, p *postgres.Pool, a identity.ActorContext, itemID, quantity int64) {
	t.Helper()
	exec(t, p, "INSERT INTO player_item_stacks(player_id,item_id,quantity,state_version,acquired_at,updated_at)VALUES($1,$2,$3,1,clock_timestamp(),clock_timestamp()) ON CONFLICT(player_id,item_id)DO UPDATE SET quantity=excluded.quantity,state_version=player_item_stacks.state_version+1,updated_at=excluded.updated_at", int64(a.PlayerID), itemID, quantity)
}

func waveE10EOccurrence(t *testing.T, p *postgres.Pool, activityID int64) int64 {
	t.Helper()
	var occurrenceID int64
	if err := p.QueryRow(ctx, "SELECT id FROM event_occurrences WHERE activity_id=$1 ORDER BY id DESC LIMIT 1", activityID).Scan(&occurrenceID); err != nil {
		t.Fatalf("occurrence %d: %v", activityID, err)
	}
	return occurrenceID
}

func waveE10EClaimCount(t *testing.T, p *postgres.Pool, a identity.ActorContext, occurrenceID int64, period string) int64 {
	t.Helper()
	var count int64
	if err := p.QueryRow(ctx, "SELECT COUNT(*) FROM player_event_claims WHERE player_id=$1 AND occurrence_id=$2 AND period=$3", int64(a.PlayerID), occurrenceID, period).Scan(&count); err != nil {
		t.Fatalf("claim count %d/%s: %v", occurrenceID, period, err)
	}
	return count
}

func waveE10EAllClaims(t *testing.T, p *postgres.Pool, a identity.ActorContext, occurrenceID int64) int64 {
	t.Helper()
	var count int64
	if err := p.QueryRow(ctx, "SELECT COUNT(*) FROM player_event_claims WHERE player_id=$1 AND occurrence_id=$2", int64(a.PlayerID), occurrenceID).Scan(&count); err != nil {
		t.Fatalf("claim count %d: %v", occurrenceID, err)
	}
	return count
}

func waveE10EInsertClaim(t *testing.T, p *postgres.Pool, a identity.ActorContext, occurrenceID, tier int64, period string, choice int) {
	t.Helper()
	exec(t, p, "INSERT INTO player_event_claims(player_id,occurrence_id,tier,period,choice,claimed_at,grant_receipt)VALUES($1,$2,$3,$4,$5,$6,$7)",
		int64(a.PlayerID), occurrenceID, tier, period, choice, time.Now().UTC(), fmt.Sprintf("wavee10e-native-%d-%s-%d", occurrenceID, period, tier))
}

func waveE10EIntList(t *testing.T, value any) []int64 {
	t.Helper()
	switch list := value.(type) {
	case []int64:
		return list
	case []any:
		out := make([]int64, 0, len(list))
		for _, element := range list {
			out = append(out, waveE10ENumber(t, element))
		}
		return out
	default:
		t.Fatalf("integer list = %#v", value)
		return nil
	}
}

func waveE10EBuyTimes(t *testing.T, value any) map[string]int64 {
	t.Helper()
	switch times := value.(type) {
	case map[string]int64:
		return times
	case map[string]any:
		out := make(map[string]int64, len(times))
		for id, count := range times {
			out[id] = waveE10ENumber(t, count)
		}
		return out
	default:
		t.Fatalf("buy_times = %#v", value)
		return nil
	}
}

func TestEventWaveE10ENative(t *testing.T) {
	p := pool(t)
	revision := installed(t, p)
	for _, activityID := range waveE10EActivityIDs {
		extensionReset(t, p, activityID)
	}
	a := bornActor(t, p)
	f := waveE10EServices(t, p).forActor(a)
	start := time.Now().UTC().Add(-time.Hour)
	for _, activityID := range waveE10EActivityIDs {
		waveE8D1DeployAndSchedule(t, p, f.modules, activityID, "7d", start)
	}
	exec(t, p, "INSERT INTO commerce_privilege_roots(player_id,logical_server_id,qualifying_charge,vip_level,monthly_state,content_revision,policy_version,origin_class,issuer,reason,state_version,created_at,updated_at)VALUES($1,$2,20000,9,'QUALIFIED_ABSENT',$3,'C4A_MANUAL_PRIVILEGE_SNAPSHOT_V1','MANUAL_PRESERVATION','e10e-native','e10e vip',1,$4,$4) ON CONFLICT(player_id) DO UPDATE SET vip_level=9,logical_server_id=excluded.logical_server_id,state_version=commerce_privilege_roots.state_version+1,created_at=excluded.created_at,updated_at=excluded.updated_at", int64(a.PlayerID), int64(a.LogicalServerID), revision, time.Now().UTC().Add(-time.Hour))
	exec(t, p, "INSERT INTO player_currency_balances(player_id,resource_key,amount,state_version,updated_at)VALUES($1,'crystal',20000,1,clock_timestamp()) ON CONFLICT(player_id,resource_key) DO UPDATE SET amount=20000,state_version=player_currency_balances.state_version+1,updated_at=clock_timestamp()", int64(a.PlayerID))
	waveE10ESetStack(t, p, a, d.LoveLetterLetterItemID, 10)

	// 1183: an empty ledger shows zero pity progress.
	if details := waveE2Details(t, f.activity, a, d.LoveLetterActivityID); waveE10ENumber(t, details["award_times"]) != 0 {
		t.Fatalf("1183 details = %#v", details)
	}

	// 1183: ten crystal draws cost 2500, then one crystal draw costs 288. The
	// exact operation replay returns the same body.
	tenOp := op()
	tenStatus, tenBody := waveE10ECall(t, f.loveLetter, a, stockruntime.LoveLetterRaffleMID, map[string]any{"times": 10, "raffle_type": 1}, tenOp)
	if tenStatus != http.StatusOK {
		t.Fatalf("1183 ten draws: %d %#v", tenStatus, tenBody)
	}
	if awards := waveE1BAwards(t, tenBody["awards"]); len(awards) != 10 {
		t.Fatalf("1183 ten draw awards = %d", len(awards))
	}
	if got := crystalBalance(t, p, a); got != 20000-d.LoveLetterCrystalTen {
		t.Fatalf("1183 crystal after ten = %d", got)
	}
	tenRaw, _ := json.Marshal(tenBody)
	replayStatus, replayBody := waveE10ECall(t, f.loveLetter, a, stockruntime.LoveLetterRaffleMID, map[string]any{"times": 10, "raffle_type": 1}, tenOp)
	replayRaw, _ := json.Marshal(replayBody)
	if replayStatus != http.StatusOK || !bytes.Equal(tenRaw, replayRaw) {
		t.Fatalf("1183 replay = %d %#v", replayStatus, replayBody)
	}
	oneOp := op()
	oneStatus, oneBody := waveE10ECall(t, f.loveLetter, a, stockruntime.LoveLetterRaffleMID, map[string]any{"times": 1, "raffle_type": 1}, oneOp)
	if oneStatus != http.StatusOK {
		t.Fatalf("1183 one draw: %d %#v", oneStatus, oneBody)
	}
	if got := crystalBalance(t, p, a); got != 20000-d.LoveLetterCrystalTen-d.LoveLetterCrystalOnce {
		t.Fatalf("1183 crystal after one = %d", got)
	}

	// 1183: ten letter draws spend ten tokens.
	letterStatus, letterBody := waveE10ECall(t, f.loveLetter, a, stockruntime.LoveLetterRaffleMID, map[string]any{"times": 10, "raffle_type": 2}, op())
	if letterStatus != http.StatusOK {
		t.Fatalf("1183 letter draws: %d %#v", letterStatus, letterBody)
	}
	if got := waveE10EStack(t, p, a, d.LoveLetterLetterItemID); got != 0 {
		t.Fatalf("1183 letters = %d", got)
	}
	// A fresh letter draw with no tokens is a balance refusal.
	if status, body := waveE10ECall(t, f.loveLetter, a, stockruntime.LoveLetterRaffleMID, map[string]any{"times": 1, "raffle_type": 2}, op()); status != http.StatusConflict {
		t.Fatalf("1183 no-letter draw = %d %#v", status, body)
	}

	// 1183: 40 pity rows make the guarantee box due; it pays one rarity-3 row
	// and resets the counter.
	occurrenceID := waveE10EOccurrence(t, p, d.LoveLetterActivityID)
	var draws int64
	if err := p.QueryRow(ctx, "SELECT COUNT(*) FROM player_event_claims WHERE player_id=$1 AND occurrence_id=$2 AND period='draw'", int64(a.PlayerID), occurrenceID).Scan(&draws); err != nil {
		t.Fatal(err)
	}
	for tier := draws + 1; tier <= draws+40; tier++ {
		waveE10EInsertClaim(t, p, a, occurrenceID, tier, "draw", 1)
	}
	guaranteeOp := op()
	guaranteeStatus, guaranteeBody := waveE10ECall(t, f.loveLetter, a, stockruntime.LoveLetterGuaranteeMID, map[string]any{}, guaranteeOp)
	if guaranteeStatus != http.StatusOK {
		t.Fatalf("1183 guarantee: %d %#v", guaranteeStatus, guaranteeBody)
	}
	if waveE10ENumber(t, guaranteeBody["award_times"]) != 0 {
		t.Fatalf("1183 guarantee award_times = %#v", guaranteeBody["award_times"])
	}
	guaranteeAwards := waveE1BAwards(t, guaranteeBody["awards"])
	if len(guaranteeAwards) != 1 {
		t.Fatalf("1183 guarantee awards = %#v", guaranteeAwards)
	}
	guaranteedItem := waveE10ENumber(t, guaranteeAwards[0]["table_id"])
	foundRarity := int64(0)
	for _, row := range d.LoveLetterRows {
		if row.ItemID == guaranteedItem {
			foundRarity = row.Rarity
			break
		}
	}
	if foundRarity != 3 {
		t.Fatalf("1183 guarantee item %d rarity = %d, want 3", guaranteedItem, foundRarity)
	}
	// Replaying the same operation returns the same body without granting or
	// recording again.
	guaranteeRaw, _ := json.Marshal(guaranteeBody)
	guaranteeClaims := waveE10EClaimCount(t, p, a, occurrenceID, "draw")
	guaranteeCrystal := crystalBalance(t, p, a)
	guaranteeLetters := waveE10EStack(t, p, a, d.LoveLetterLetterItemID)
	guaranteeHeroes := scalar(t, p, `SELECT count(*) FROM player_heroes WHERE player_id=$1`, int64(a.PlayerID))
	replayGuaranteeStatus, replayGuaranteeBody := waveE10ECall(t, f.loveLetter, a, stockruntime.LoveLetterGuaranteeMID, map[string]any{}, guaranteeOp)
	replayGuaranteeRaw, _ := json.Marshal(replayGuaranteeBody)
	if replayGuaranteeStatus != http.StatusOK || !bytes.Equal(guaranteeRaw, replayGuaranteeRaw) {
		t.Fatalf("1183 guarantee replay = %d %#v", replayGuaranteeStatus, replayGuaranteeBody)
	}
	if got := waveE10EClaimCount(t, p, a, occurrenceID, "draw"); got != guaranteeClaims {
		t.Fatalf("1183 guarantee replay claims = %d, want %d", got, guaranteeClaims)
	}
	if got := crystalBalance(t, p, a); got != guaranteeCrystal {
		t.Fatalf("1183 guarantee replay crystal = %d, want %d", got, guaranteeCrystal)
	}
	if got := waveE10EStack(t, p, a, d.LoveLetterLetterItemID); got != guaranteeLetters {
		t.Fatalf("1183 guarantee replay letters = %d, want %d", got, guaranteeLetters)
	}
	if got := scalar(t, p, `SELECT count(*) FROM player_heroes WHERE player_id=$1`, int64(a.PlayerID)); got != guaranteeHeroes {
		t.Fatalf("1183 guarantee replay heroes = %d, want %d", got, guaranteeHeroes)
	}
	if status, body := waveE10ECall(t, f.loveLetter, a, stockruntime.LoveLetterGuaranteeMID, map[string]any{}, op()); status != http.StatusConflict {
		t.Fatalf("1183 second guarantee = %d %#v", status, body)
	}
	if details := waveE2Details(t, f.activity, a, d.LoveLetterActivityID); waveE10ENumber(t, details["award_times"]) != 0 {
		t.Fatalf("1183 details after guarantee = %#v", details)
	}

	// 1183: 4:1 scroll exchange debits four source scrolls and grants one.
	costItem, getItem := int64(40001117), int64(40001121)
	waveE10ESetStack(t, p, a, costItem, 4)
	changeParams := map[string]any{"cost_item": costItem, "get_item": getItem, "num": 1}
	// The exchange is VIP 9 only (Activity1183.lua:77-87): a VIP 8 player is
	// refused before any scroll is spent.
	exec(t, p, "UPDATE commerce_privilege_roots SET vip_level=8, state_version=state_version+1, updated_at=clock_timestamp() WHERE player_id=$1", int64(a.PlayerID))
	if status, body := waveE10ECall(t, f.loveLetter, a, stockruntime.LoveLetterChangeMID, changeParams, op()); status != http.StatusConflict {
		t.Fatalf("1183 VIP 8 change = %d %#v", status, body)
	}
	if got := waveE10EStack(t, p, a, costItem); got != 4 {
		t.Fatalf("1183 VIP 8 change source stack = %d", got)
	}
	exec(t, p, "UPDATE commerce_privilege_roots SET vip_level=9, state_version=state_version+1, updated_at=clock_timestamp() WHERE player_id=$1", int64(a.PlayerID))
	changeOp := op()
	changeStatus, changeBody := waveE10ECall(t, f.loveLetter, a, stockruntime.LoveLetterChangeMID, changeParams, changeOp)
	if changeStatus != http.StatusOK {
		t.Fatalf("1183 change: %d %#v", changeStatus, changeBody)
	}
	if awards := waveE1BAwards(t, changeBody["awards"]); len(awards) != 1 || waveE10ENumber(t, awards[0]["table_id"]) != getItem {
		t.Fatalf("1183 change awards = %#v", changeBody["awards"])
	}
	if got := waveE10EStack(t, p, a, costItem); got != 0 {
		t.Fatalf("1183 change source stack = %d", got)
	}
	if got := waveE10EStack(t, p, a, getItem); got != 1 {
		t.Fatalf("1183 change target stack = %d", got)
	}
	changeRaw, _ := json.Marshal(changeBody)
	changeClaims := waveE10EAllClaims(t, p, a, occurrenceID)
	replayChangeStatus, replayChangeBody := waveE10ECall(t, f.loveLetter, a, stockruntime.LoveLetterChangeMID, changeParams, changeOp)
	replayChangeRaw, _ := json.Marshal(replayChangeBody)
	if replayChangeStatus != http.StatusOK || !bytes.Equal(changeRaw, replayChangeRaw) {
		t.Fatalf("1183 change replay = %d %#v", replayChangeStatus, replayChangeBody)
	}
	if got := waveE10EAllClaims(t, p, a, occurrenceID); got != changeClaims {
		t.Fatalf("1183 change replay claims = %d, want %d", got, changeClaims)
	}
	if got := waveE10EStack(t, p, a, costItem); got != 0 {
		t.Fatalf("1183 change replay source stack = %d", got)
	}
	if got := waveE10EStack(t, p, a, getItem); got != 1 {
		t.Fatalf("1183 change replay target stack = %d", got)
	}
	if status, body := waveE10ECall(t, f.loveLetter, a, stockruntime.LoveLetterChangeMID, map[string]any{"cost_item": costItem, "get_item": getItem, "num": 1}, op()); status != http.StatusConflict {
		t.Fatalf("1183 change without scrolls = %d %#v", status, body)
	}

	// 1144: an empty ledger shows zero satisfaction and no purchases.
	details := waveE2Details(t, f.activity, a, d.SakuraFestivalActivityID)
	base := details["base_info"].(map[string]any)
	if waveE10ENumber(t, base["satisfy"]) != 0 {
		t.Fatalf("1144 details = %#v", details)
	}
	if used := waveE10EIntList(t, base["used_items"]); len(used) != 0 {
		t.Fatalf("1144 used_items = %#v", base["used_items"])
	}

	// 1144: compose the three-material recipe for 5 satisfaction, then the
	// one-satisfaction recipe.
	waveE10ESetStack(t, p, a, 50005196, 2)
	waveE10ESetStack(t, p, a, 50005197, 2)
	waveE10ESetStack(t, p, a, 50005198, 2)
	sakuraOccurrence := waveE10EOccurrence(t, p, d.SakuraFestivalActivityID)
	composeParams := map[string]any{"item_id": 50005199}
	composeOp := op()
	composeStatus, composeBody := waveE10ECall(t, f.sakura, a, stockruntime.SakuraComposeItemMID, composeParams, composeOp)
	if composeStatus != http.StatusOK {
		t.Fatalf("1144 compose: %d %#v", composeStatus, composeBody)
	}
	composeBase := composeBody["base_info"].(map[string]any)
	if waveE10ENumber(t, composeBase["satisfy"]) != 5 {
		t.Fatalf("1144 compose base_info = %#v", composeBase)
	}
	if got := waveE10EStack(t, p, a, 50005198); got != 1 {
		t.Fatalf("1144 compose material 50005198 = %d", got)
	}
	composeRaw, _ := json.Marshal(composeBody)
	composeClaims := waveE10EClaimCount(t, p, a, sakuraOccurrence, "compose")
	replayComposeStatus, replayComposeBody := waveE10ECall(t, f.sakura, a, stockruntime.SakuraComposeItemMID, composeParams, composeOp)
	replayComposeRaw, _ := json.Marshal(replayComposeBody)
	if replayComposeStatus != http.StatusOK || !bytes.Equal(composeRaw, replayComposeRaw) {
		t.Fatalf("1144 compose replay = %d %#v", replayComposeStatus, replayComposeBody)
	}
	if got := waveE10EClaimCount(t, p, a, sakuraOccurrence, "compose"); got != composeClaims {
		t.Fatalf("1144 compose replay claims = %d, want %d", got, composeClaims)
	}
	for _, material := range []int64{50005196, 50005197, 50005198} {
		if got := waveE10EStack(t, p, a, material); got != 1 {
			t.Fatalf("1144 compose replay material %d = %d", material, got)
		}
	}
	secondStatus, secondBody := waveE10ECall(t, f.sakura, a, stockruntime.SakuraComposeItemMID, map[string]any{"item_id": 50005202}, op())
	if secondStatus != http.StatusOK {
		t.Fatalf("1144 second compose: %d %#v", secondStatus, secondBody)
	}
	if got := waveE10ENumber(t, secondBody["base_info"].(map[string]any)["satisfy"]); got != 6 {
		t.Fatalf("1144 second satisfaction = %d", got)
	}

	// 1144: row 7 costs one satisfaction and records one purchase.
	exchangeParams := map[string]any{"activity_id": d.SakuraFestivalActivityID, "award_id": 7}
	exchangeOp := op()
	status, exchangeBody := waveE10EClaim(t, f.reward, a, exchangeParams, exchangeOp)
	if status != http.StatusOK {
		t.Fatalf("1144 exchange: %d %#v", status, exchangeBody)
	}
	if got := waveE10ENumber(t, exchangeBody["base_info"].(map[string]any)["satisfy"]); got != 5 {
		t.Fatalf("1144 exchange satisfaction = %d", got)
	}
	if times := waveE10EBuyTimes(t, exchangeBody["buy_times"]); times["7"] != 1 {
		t.Fatalf("1144 buy_times = %#v", exchangeBody["buy_times"])
	}
	exchangeRaw, _ := json.Marshal(exchangeBody)
	replayStatus, replayExchange := waveE10EClaim(t, f.reward, a, exchangeParams, exchangeOp)
	replayExchangeRaw, _ := json.Marshal(replayExchange)
	if replayStatus != http.StatusOK || !bytes.Equal(exchangeRaw, replayExchangeRaw) {
		t.Fatalf("1144 exchange replay = %d %#v", replayStatus, replayExchange)
	}

	// 1144: row 2 costs 220; seed satisfaction with compiled compose rows so
	// the limit can be exercised twice.
	var composed int64
	if err := p.QueryRow(ctx, "SELECT COUNT(*) FROM player_event_claims WHERE player_id=$1 AND occurrence_id=$2 AND period='compose'", int64(a.PlayerID), sakuraOccurrence).Scan(&composed); err != nil {
		t.Fatal(err)
	}
	for offset := int64(1); offset <= 100; offset++ {
		waveE10EInsertClaim(t, p, a, sakuraOccurrence, composed+offset, "compose", 1)
	}
	limited := map[string]any{"activity_id": d.SakuraFestivalActivityID, "award_id": 2}
	firstStatus, firstBody := waveE10EClaim(t, f.reward, a, limited, op())
	if firstStatus != http.StatusOK {
		t.Fatalf("1144 row 2 first: %d %#v", firstStatus, firstBody)
	}
	if got := waveE10ENumber(t, firstBody["base_info"].(map[string]any)["satisfy"]); got != 6-1+500-220 {
		t.Fatalf("1144 row 2 first satisfaction = %d", got)
	}
	secondStatus, secondBuy := waveE10EClaim(t, f.reward, a, map[string]any{"activity_id": d.SakuraFestivalActivityID, "award_id": 2}, op())
	if secondStatus != http.StatusOK {
		t.Fatalf("1144 row 2 second: %d %#v", secondStatus, secondBuy)
	}
	if times := waveE10EBuyTimes(t, secondBuy["buy_times"]); times["2"] != 2 {
		t.Fatalf("1144 row 2 buy_times = %#v", secondBuy["buy_times"])
	}
	if status, body := waveE10EClaim(t, f.reward, a, map[string]any{"activity_id": d.SakuraFestivalActivityID, "award_id": 2}, op()); status != http.StatusConflict {
		t.Fatalf("1144 row 2 limit = %d %#v", status, body)
	}

	// 1144: details refresh reads the same aggregates.
	details = waveE2Details(t, f.activity, a, d.SakuraFestivalActivityID)
	base = details["base_info"].(map[string]any)
	if got := waveE10ENumber(t, base["satisfy"]); got != 6-1+500-440 {
		t.Fatalf("1144 final satisfaction = %d", got)
	}
	used := waveE10EIntList(t, base["used_items"])
	if len(used) != 2 || used[0] != 50005199 || used[1] != 50005202 {
		t.Fatalf("1144 final used_items = %#v", base["used_items"])
	}
	if times := waveE10EBuyTimes(t, details["buy_times"]); times["2"] != 2 || times["7"] != 1 {
		t.Fatalf("1144 final buy_times = %#v", details["buy_times"])
	}
}
