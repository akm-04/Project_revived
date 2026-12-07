//go:build postgres

package playerdisplay_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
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
	"gxb.local/backend/v2/internal/application/commerceprivilege"
	appevents "gxb.local/backend/v2/internal/application/events"
	appeventsiappacks "gxb.local/backend/v2/internal/application/events/iappacks"
	appeventswavee9a "gxb.local/backend/v2/internal/application/events/wavee9a"
	appgen "gxb.local/backend/v2/internal/application/generation"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/application/operator"
	eventiappacks "gxb.local/backend/v2/internal/domain/events/iappacks"
	d "gxb.local/backend/v2/internal/domain/events/wavee9a"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/clock"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
	heroproj "gxb.local/backend/v2/internal/projection/hero"
	"gxb.local/backend/v2/internal/protocol/httpedge"
	"gxb.local/backend/v2/internal/protocol/mids"
	"gxb.local/backend/v2/internal/protocol/replyconformance"
)

type waveE9AFixture struct {
	modules  appevents.Modules
	activity stockruntime.ActivityDispatcher
	reward   stockruntime.ActivityRewardDispatcher
	charge   stockruntime.ChargeDispatcher
}

var waveE9AAllIDs = []int64{
	d.NewYearActivityID, d.SkinActivityID, d.SpringFestivalActivityID,
	d.SakuraSellActivityID, eventiappacks.GoogleAd1163ActivityID,
}

func waveE9AServices(t *testing.T, p *pg.Pool) waveE9AFixture {
	t.Helper()
	content := contentstore.Store{Queryer: p}
	values := i5store.Store{Queryer: p}
	runner := tx.Runner{DB: p}
	receipts := kernelstore.Store{}
	i5svc := compositeI5(p)
	privileges := commerceprivilege.Provider{Store: commerceprivilegestore.Store{}, Content: content}
	heroDB := characterstore.Store{Queryer: p}
	heroSvc := apphero.Service{AcquisitionStore: heroDB, Acquisition: content,
		CollectionAdmission: apphero.CatalogCollectionAdmission{Content: content},
		FreshFacets:         characterbirth.FreshHeroFacets(), Content: content, Progression: content,
		ProgressionStore: heroDB, Economy: appi5.HeroProgressionDebiter{Store: values, Content: content}}
	choiceGrant := appevents.ChoiceGrant{HeroContent: content, Heroes: heroSvc, Fragments: content, Grants: i5svc,
		HeroWire: heroproj.StockAwardHero, Exchange: i5svc}

	child := func(activityID int64) appeventswavee9a.Child {
		return appeventswavee9a.Child{
			ActivityID: activityID, Claims: eventstore.Store{}, Gifts: eventstore.ContentGifts{},
			Privileges: privileges, Levels: i4store.PlayerDirectoryReader{},
			Entitlements: appevents.Entitlements{Claims: eventstore.Store{}, Grant: choiceGrant},
		}
	}
	iapResolver := appeventsiappacks.Resolver{
		Occurrences: eventstore.Store{}, Charges: commerceprivilegestore.Store{}, Claims: eventstore.Store{},
		Gifts: eventstore.ContentGifts{}, Definitions: eventstore.Store{}, Grant: choiceGrant,
	}
	googleAd := appeventsiappacks.Child{ActivityID: eventiappacks.GoogleAd1163ActivityID, Resolver: iapResolver}

	modules, err := appevents.NewModules(
		appeventswavee9a.Module(child(d.NewYearActivityID)),
		appeventswavee9a.Module(child(d.SkinActivityID)),
		appeventswavee9a.Module(child(d.SpringFestivalActivityID)),
		appeventswavee9a.Module(child(d.SakuraSellActivityID)),
		appeventsiappacks.Module(googleAd),
	)
	if err != nil {
		t.Fatal(err)
	}
	mutations := appevents.MutationRunner{
		Timed:  appgen.TimedRunner{Binder: appgen.Binder{Time: pg.AuthoritativeTime{Queryer: p}}, Runner: runner},
		Events: eventstore.Store{}, Fence: values, Players: i4store.PlayerRootLocker{},
		Receipts: receipts, ReceiptRead: kernelstore.Reader{Queryer: p}, Modules: modules,
	}
	claims, err := appevents.NewClaimService(appevents.ClaimService{
		Runner: runner, Store: eventstore.Store{}, Fence: values, Players: i4store.PlayerRootLocker{},
		Levels: i4store.PlayerDirectoryReader{}, Content: content,
		Modules: modules, Mutations: mutations, ChoiceGrant: choiceGrant,
	})
	if err != nil {
		t.Fatal(err)
	}
	registrations := appevents.ActivityRegistrations(eventstore.Store{}, p, nil, modules, waveE9AAllIDs)
	registry, err := activitydirectory.NewRegistry(registrations, nil)
	if err != nil {
		t.Fatal(err)
	}
	runtime := activitydirectory.Runtime{Directory: activitydirectory.Directory{Registry: registry}, Time: pg.AuthoritativeTime{Queryer: p}}

	charge := commerceprivilege.Charge{
		Timed:       appgen.TimedRunner{Binder: appgen.Binder{Time: pg.AuthoritativeTime{Queryer: p}}, Runner: runner},
		Fresh:       p,
		Fence:       values,
		Facts:       appi5.ObjectiveFacts{Owner: i5svc, Open: values},
		Store:       commerceprivilegestore.Store{},
		Content:     content,
		EventPacks:  iapResolver,
		Grants:      i5svc,
		Effects:     appi5.PrivilegeTransitionOwner{Store: values, Content: content},
		Directory:   i4store.DirectoryLevelProjection{},
		Receipts:    receipts,
		ReceiptRead: kernelstore.Reader{Queryer: p},
	}

	return waveE9AFixture{
		modules:  modules,
		activity: stockruntime.ActivityDispatcher{Service: runtime, Reads: runner, Levels: i4store.PlayerDirectoryReader{}},
		reward:   stockruntime.ActivityRewardDispatcher{Service: claims},
		charge:   stockruntime.ChargeDispatcher{Service: charge},
	}
}

func (f waveE9AFixture) as(actor identity.ActorContext) waveE9AFixture {
	f.activity.Authority = playtestAuthority{actor}
	f.reward.Authority = playtestAuthority{actor}
	f.charge.Authority = playtestAuthority{actor}
	return f
}

// waveE9ASeedPurchases writes count historical ordinal purchases of one row, so
// a test can cross the claim-page boundary without spending the crystal.
func waveE9ASeedPurchases(t *testing.T, p *pg.Pool, player identity.PlayerID, occurrenceID, tier int64, count int) {
	t.Helper()
	if _, err := p.Raw().Exec(ctx, `INSERT INTO player_event_claims(player_id,occurrence_id,tier,period,choice,claimed_at,grant_receipt,award_body,payload_version)
SELECT $1,$2,$3,'buy:'||g,1,clock_timestamp(),'buy:'||g,'{"awards":[]}'::jsonb,1 FROM generate_series(1,$4) g`,
		int64(player), occurrenceID, tier, count); err != nil {
		t.Fatal(err)
	}
}

func TestEventWaveE9ANative(t *testing.T) {
	p := pool(t)
	rev := installed(t, p)
	a := bornActor(t, p)
	setDirectoryLevel(t, p, a, 30)
	exec(t, p, `UPDATE player_progression SET level=30 WHERE player_id=$1`, int64(a.PlayerID))
	exec(t, p, `UPDATE player_currency_balances SET amount=100000 WHERE player_id=$1 AND resource_key='crystal'`, int64(a.PlayerID))
	exec(t, p, `INSERT INTO player_hero_roots(player_id,next_partner_id,sort_type,state_version,created_at,updated_at)VALUES($1,1,0,1,clock_timestamp(),clock_timestamp()) ON CONFLICT(player_id) DO NOTHING`, int64(a.PlayerID))
	f := waveE9AServices(t, p).as(a)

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
	start := time.Now().UTC().Add(-time.Hour).Format(time.RFC3339)
	for _, activityID := range waveE9AAllIDs {
		raw, err := os.ReadFile(fmt.Sprintf("../../../internal/content/events/definitions/%d.json", activityID))
		if err != nil {
			t.Fatalf("read %d.json: %v", activityID, err)
		}
		key, _ := ids.NewUUID()
		cmd, err := operator.NewCommand("events.definition.deploy", operator.Envelope{Principal: "root", Role: operator.RoleRoot, Scope: "global", Reason: "wave e9a native", SemanticKey: key.String()}, json.RawMessage(raw))
		if err != nil {
			t.Fatal(err)
		}
		outcome, err := bus.Execute(ctx, cmd)
		if err != nil {
			t.Fatalf("deploy %d: %v", activityID, err)
		}
		if outcome.State != operator.StateApplied && !strings.Contains(string(outcome.Result), appevents.CodeRevisionExists) {
			t.Fatalf("deploy %d: %s %s", activityID, outcome.State, outcome.Result)
		}
		scheduleBody, _ := json.Marshal(map[string]any{"activity_id": activityID, "logical_server_ids": []int64{1}, "duration": "7d", "start": start})
		sKey, _ := ids.NewUUID()
		scmd, err := operator.NewCommand("events.schedule", operator.Envelope{Principal: "root", Role: operator.RoleRoot, Scope: "global", Reason: "wave e9a native", SemanticKey: sKey.String()}, json.RawMessage(scheduleBody))
		if err != nil {
			t.Fatal(err)
		}
		soutcome, err := bus.Execute(ctx, scmd)
		if err != nil {
			t.Fatalf("schedule %d: %v", activityID, err)
		}
		if soutcome.State != operator.StateApplied && !strings.Contains(string(soutcome.Result), appevents.CodeOverlap) {
			t.Fatalf("schedule %d: %s %s", activityID, soutcome.State, soutcome.Result)
		}
	}

	detailsAnyOf := func(activityID int64) any {
		t.Helper()
		response := f.activity.Dispatch(ctx, playtestRequestOp(a, 234, map[string]any{"activity_id": activityID}, op()))
		body := waveE1BReply(t, response)
		replyconformance.Check(t, 234, body)
		details, present := body["details"]
		if !present {
			t.Fatalf("MID 234(%d) missing details: %#v", activityID, body)
		}
		return details
	}
	detailsOf := func(activityID int64) map[string]any {
		t.Helper()
		details, ok := detailsAnyOf(activityID).(map[string]any)
		if !ok {
			t.Fatalf("MID 234(%d) details is not an object", activityID)
		}
		return details
	}
	numbersOf := func(t *testing.T, value any) []int64 {
		t.Helper()
		rows, ok := value.([]any)
		if !ok {
			t.Fatalf("details array = %#v", value)
		}
		out := make([]int64, len(rows))
		for index, row := range rows {
			out[index] = e7bNumber(t, row)
		}
		return out
	}
	claim := func(params map[string]any, at operation.Context) httpedge.Response {
		t.Helper()
		return f.reward.Dispatch(ctx, playtestRequestOp(a, 231, params, at))
	}

	// 1028 New Year Gift Packs: both detail arrays index rows from 1.
	details := detailsOf(d.NewYearActivityID)
	if got := numbersOf(t, details["buy_nums"]); len(got) != 4 || got[0] != 0 {
		t.Fatalf("1028 buy_nums = %v", got)
	}
	if got := numbersOf(t, details["server_nums"]); len(got) != 4 || got[0] != 0 {
		t.Fatalf("1028 server_nums = %v", got)
	}

	// 1031 Skin Sale: details is an array of {id, can_buy}; the request carries
	// details[1].id as award_id.
	skinDetails, ok := detailsAnyOf(d.SkinActivityID).([]any)
	if !ok || len(skinDetails) != 1 {
		t.Fatalf("1031 details = %#v", skinDetails)
	}
	skinRow, _ := skinDetails[0].(map[string]any)
	if skinRow == nil || e7bNumber(t, skinRow["id"]) != 1 || e7bNumber(t, skinRow["can_buy"]) != 1 {
		t.Fatalf("1031 details = %#v", skinDetails)
	}

	// 1039 Spring Festival Packs and 1046 Sakura Sale index buy_nums by row id.
	if got := numbersOf(t, detailsOf(d.SpringFestivalActivityID)["buy_nums"]); len(got) != 9 || got[0] != 0 {
		t.Fatalf("1039 buy_nums = %v", got)
	}
	if got := numbersOf(t, detailsOf(d.SakuraSellActivityID)["buy_nums"]); len(got) != 12 || got[0] != 0 {
		t.Fatalf("1046 buy_nums = %v", got)
	}

	// 1163 Google-ad gift bags: buy_count is one count per charge id.
	if got := numbersOf(t, detailsOf(eventiappacks.GoogleAd1163ActivityID)["buy_count"]); len(got) != 2 || got[0] != 0 {
		t.Fatalf("1163 buy_count = %v", got)
	}

	// 1028 row 1 (gift 90001060, dropbox 190006) is a real claim; its exact
	// operation replays the stored snapshot and a fresh operation refuses the
	// reached per-player limit.
	crystalBefore := waveE1BCrystalBalance(t, p, a)
	newYearOp := op()
	newYearFirst := waveE1BReply(t, claim(map[string]any{"activity_id": d.NewYearActivityID, "award_id": 1}, newYearOp))
	replyconformance.Check(t, 231, newYearFirst)
	if awards := waveE1BAwards(t, newYearFirst["awards"]); len(awards) == 0 {
		t.Fatalf("1028 awards = %#v", newYearFirst["awards"])
	}
	if got, want := waveE1BCrystalBalance(t, p, a), crystalBefore-188; got != want {
		t.Fatalf("1028 crystal = %d, want %d", got, want)
	}
	if details := detailsOf(d.NewYearActivityID); numbersOf(t, details["buy_nums"])[0] != 1 {
		t.Fatalf("1028 after buy = %#v", details)
	}
	newYearReplay := waveE1BReply(t, claim(map[string]any{"activity_id": d.NewYearActivityID, "award_id": 1}, newYearOp))
	if first, second := mustJSON(t, newYearFirst), mustJSON(t, newYearReplay); first != second {
		t.Fatalf("1028 exact replay changed: %s != %s", first, second)
	}
	if response := claim(map[string]any{"activity_id": d.NewYearActivityID, "award_id": 1}, op()); response.HTTPStatus != http.StatusConflict {
		t.Fatalf("1028 fresh repeat = %d %#v", response.HTTPStatus, response.Body)
	}

	// 1028 rows 2-4 open summon_id 8/9; their gacha outcome is UNKNOWN, so the
	// request is refused before any debit.
	crystalBefore = waveE1BCrystalBalance(t, p, a)
	if response := claim(map[string]any{"activity_id": d.NewYearActivityID, "award_id": 3}, op()); response.HTTPStatus != http.StatusConflict {
		t.Fatalf("1028 summon gift = %d %#v", response.HTTPStatus, response.Body)
	}
	if got := waveE1BCrystalBalance(t, p, a); got != crystalBefore {
		t.Fatalf("1028 summon refusal debited %d crystal", crystalBefore-got)
	}

	// 1031 one skin row: details can_buy flips to 0 and a fresh repeat answers
	// the stored awards without a second debit.
	skinOp := op()
	skinFirst := waveE1BReply(t, claim(map[string]any{"activity_id": d.SkinActivityID, "award_id": 1}, skinOp))
	replyconformance.Check(t, 231, skinFirst)
	skinDetails, _ = detailsAnyOf(d.SkinActivityID).([]any)
	skinRow, _ = skinDetails[0].(map[string]any)
	if e7bNumber(t, skinRow["can_buy"]) != 0 {
		t.Fatalf("1031 after buy = %#v", skinDetails)
	}
	crystalBefore = waveE1BCrystalBalance(t, p, a)
	skinRepeat := waveE1BReply(t, claim(map[string]any{"activity_id": d.SkinActivityID, "award_id": 1}, op()))
	if got := waveE1BCrystalBalance(t, p, a); got != crystalBefore {
		t.Fatalf("1031 duplicate claim debited %d crystal", crystalBefore-got)
	}
	if first, second := mustJSON(t, skinFirst), mustJSON(t, skinRepeat); first != second {
		t.Fatalf("1031 duplicate awards changed: %s != %s", first, second)
	}

	// 1039 row 1 and 1046 row 9 are ordinary crystal purchases.
	springFirst := waveE1BReply(t, claim(map[string]any{"activity_id": d.SpringFestivalActivityID, "award_id": 1}, op()))
	replyconformance.Check(t, 231, springFirst)
	if got := numbersOf(t, detailsOf(d.SpringFestivalActivityID)["buy_nums"]); got[0] != 1 {
		t.Fatalf("1039 after buy = %v", got)
	}
	if response := claim(map[string]any{"activity_id": d.SpringFestivalActivityID, "award_id": 1}, op()); response.HTTPStatus != http.StatusConflict {
		t.Fatalf("1039 fresh repeat = %d %#v", response.HTTPStatus, response.Body)
	}

	// 1039 row 2 is unlimited: more purchases than one claims page must still
	// count fully, and the next ordinal must not collide with row 1001's.
	var springOccurrenceID int64
	if err := p.Raw().QueryRow(ctx, `SELECT id FROM event_occurrences WHERE activity_id=$1 AND logical_server_id=$2 ORDER BY id DESC LIMIT 1`,
		d.SpringFestivalActivityID, int64(a.LogicalServerID)).Scan(&springOccurrenceID); err != nil {
		t.Fatal(err)
	}
	waveE9ASeedPurchases(t, p, a.PlayerID, springOccurrenceID, 2, 1200)
	if got := numbersOf(t, detailsOf(d.SpringFestivalActivityID)["buy_nums"]); len(got) != 9 || got[1] != 1200 {
		t.Fatalf("1039 unlimited buy_nums = %v", got)
	}
	springUnlimited := waveE1BReply(t, claim(map[string]any{"activity_id": d.SpringFestivalActivityID, "award_id": 2}, op()))
	replyconformance.Check(t, 231, springUnlimited)
	if got := numbersOf(t, detailsOf(d.SpringFestivalActivityID)["buy_nums"]); got[1] != 1201 {
		t.Fatalf("1039 after the 1201st buy = %v", got)
	}
	sakuraFirst := waveE1BReply(t, claim(map[string]any{"activity_id": d.SakuraSellActivityID, "award_id": 9}, op()))
	replyconformance.Check(t, 231, sakuraFirst)
	if got := numbersOf(t, detailsOf(d.SakuraSellActivityID)["buy_nums"]); got[8] != 1 {
		t.Fatalf("1046 after buy = %v", got)
	}

	// 1163 Google-ad gift bag through the real MID 32000 tap.
	tapOp := opPinned(rev)
	tap := f.charge.Dispatch(ctx, playtestRequestOp(a, mids.MIDRechargeTap, map[string]any{"charge_id": int64(80007016), "intent_id": "e9a-1163-1"}, tapOp))
	if tap.HTTPStatus != http.StatusOK {
		t.Fatalf("1163 tap = %d %#v", tap.HTTPStatus, tap.Body)
	}
	// charge_list.lua row 80007016 carries vip_exp 120 over diamond 0, so the
	// tap's VIP progress is the row's vip_exp, reported as the running total.
	if got := e7bNumber(t, segment(t, tap.Body)["charge"]); got != 120 {
		t.Fatalf("1163 vip charge = %d, want 120", got)
	}
	tapReplay := f.charge.Dispatch(ctx, playtestRequestOp(a, mids.MIDRechargeTap, map[string]any{"charge_id": int64(80007016), "intent_id": "e9a-1163-1"}, tapOp))
	if tapReplay.HTTPStatus != http.StatusOK || mustJSON(t, tap.Body) != mustJSON(t, tapReplay.Body) {
		t.Fatalf("1163 tap replay = %d %#v", tapReplay.HTTPStatus, tapReplay.Body)
	}
	if got := numbersOf(t, detailsOf(eventiappacks.GoogleAd1163ActivityID)["buy_count"]); got[0] != 1 || got[1] != 0 {
		t.Fatalf("1163 after tap = %v", got)
	}
	if again := f.charge.Dispatch(ctx, playtestRequestOp(a, mids.MIDRechargeTap, map[string]any{"charge_id": int64(80007016), "intent_id": "e9a-1163-2"}, opPinned(rev))); again.HTTPStatus != http.StatusConflict {
		t.Fatalf("1163 second tap = %d %#v", again.HTTPStatus, again.Body)
	}
	// Row 80007017 carries vip_exp 300, so its tap lifts the running total to 420.
	higherTap := f.charge.Dispatch(ctx, playtestRequestOp(a, mids.MIDRechargeTap, map[string]any{"charge_id": int64(80007017), "intent_id": "e9a-1163-3"}, opPinned(rev)))
	if higherTap.HTTPStatus != http.StatusOK {
		t.Fatalf("1163 second pack tap = %d %#v", higherTap.HTTPStatus, higherTap.Body)
	}
	if got := e7bNumber(t, segment(t, higherTap.Body)["charge"]); got != 420 {
		t.Fatalf("1163 vip charge after both packs = %d, want 420", got)
	}
	if got := numbersOf(t, detailsOf(eventiappacks.GoogleAd1163ActivityID)["buy_count"]); got[0] != 1 || got[1] != 1 {
		t.Fatalf("1163 after both taps = %v", got)
	}

	// An exact operation replay answers its stored snapshot after the
	// occurrence ended; a fresh operation is refused.
	exec(t, p, `UPDATE event_occurrences SET ends_at=now()-interval '2 minutes', claim_until=now()-interval '1 minute' WHERE activity_id=$1 AND logical_server_id=$2`, d.NewYearActivityID, int64(a.LogicalServerID))
	postEnd := waveE1BReply(t, claim(map[string]any{"activity_id": d.NewYearActivityID, "award_id": 1}, newYearOp))
	if first, second := mustJSON(t, newYearFirst), mustJSON(t, postEnd); first != second {
		t.Fatalf("1028 post-end replay changed: %s != %s", first, second)
	}
	if response := claim(map[string]any{"activity_id": d.NewYearActivityID, "award_id": 2}, op()); response.HTTPStatus != http.StatusConflict {
		t.Fatalf("1028 post-end fresh claim = %d %#v", response.HTTPStatus, response.Body)
	}
}
