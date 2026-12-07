//go:build postgres

package playerdisplay_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"reflect"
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
	appeventskitelogin "gxb.local/backend/v2/internal/application/events/kitelogin"
	appeventswavee7 "gxb.local/backend/v2/internal/application/events/wavee7"
	appgen "gxb.local/backend/v2/internal/application/generation"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/application/operator"
	d "gxb.local/backend/v2/internal/domain/events/wavee7"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/domain/modes"
	"gxb.local/backend/v2/internal/foundation/clock"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/tx"
	heroproj "gxb.local/backend/v2/internal/projection/hero"
)

type waveE7Fixture struct {
	modules  appevents.Modules
	activity stockruntime.ActivityDispatcher
	reward   stockruntime.ActivityRewardDispatcher
	charge   commerceprivilege.Charge
}

var waveE7AllIDs = []int64{1054, 1136, 1156, 1166}

func waveE7Services(t *testing.T, p *pg.Pool) waveE7Fixture {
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

	kiteLogin := &appeventskitelogin.Child{
		Store: eventstore.Store{}, Claims: eventstore.Store{},
		Gifts: eventstore.ContentGifts{}, Entitlements: appevents.Entitlements{Claims: eventstore.Store{}, Grant: choiceGrant},
	}
	levelCharge := &appeventswavee7.LevelCharge{
		Occurrences: eventstore.Store{}, Purchases: commerceprivilegestore.Store{},
		Levels: i4store.PlayerDirectoryReader{}, Gifts: eventstore.ContentGifts{}, Grant: choiceGrant,
	}
	cultivate := &appeventswavee7.Cultivate{
		Occurrences: eventstore.Store{}, Purchases: commerceprivilegestore.Store{}, Claims: eventstore.Store{},
		Spends: values, Heroes: heroDB, Lifetime: commerceprivilegestore.Store{}, Stones: content,
		Gifts: eventstore.ContentGifts{}, Grant: choiceGrant,
		Entitlements: appevents.Entitlements{Claims: eventstore.Store{}, Grant: choiceGrant},
	}
	fundNew := &appeventswavee7.FundNew{
		Occurrences: eventstore.Store{}, Purchases: commerceprivilegestore.Store{}, Claims: eventstore.Store{},
		Levels: i4store.PlayerDirectoryReader{}, Entitlements: appevents.Entitlements{Claims: eventstore.Store{}, Grant: choiceGrant},
	}
	modules, err := appevents.NewModules(
		appeventskitelogin.Module(kiteLogin),
		appeventswavee7.LevelChargeModule(levelCharge),
		appeventswavee7.CultivateModule(cultivate),
		appeventswavee7.FundNewModule(fundNew),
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
	registrations := appevents.ActivityRegistrations(eventstore.Store{}, p, nil, modules, waveE7AllIDs)
	registry, err := activitydirectory.NewRegistry(registrations, nil)
	if err != nil {
		t.Fatal(err)
	}
	runtime := activitydirectory.Runtime{Directory: activitydirectory.Directory{Registry: registry}, Time: pg.AuthoritativeTime{Queryer: p}}

	packResolver := appeventsiappacks.Resolver{
		Occurrences: eventstore.Store{}, Charges: commerceprivilegestore.Store{}, Claims: eventstore.Store{},
		Gifts: eventstore.ContentGifts{}, Definitions: eventstore.Store{}, Grant: choiceGrant,
	}
	resolver := appeventswavee7.Router{Resolvers: []appeventswavee7.PackResolver{levelCharge, cultivate, fundNew}, Fallback: packResolver}
	charge := commerceprivilege.Charge{
		Timed:       appgen.TimedRunner{Binder: appgen.Binder{Time: pg.AuthoritativeTime{Queryer: p}}, Runner: runner},
		Fresh:       p,
		Fence:       values,
		Facts:       appi5.ObjectiveFacts{Owner: i5svc, Open: values},
		Store:       commerceprivilegestore.Store{},
		Content:     content,
		EventPacks:  resolver,
		Grants:      i5svc,
		Effects:     appi5.PrivilegeTransitionOwner{Store: values, Content: content},
		Directory:   i4store.DirectoryLevelProjection{},
		Receipts:    receipts,
		ReceiptRead: kernelstore.Reader{Queryer: p},
	}

	return waveE7Fixture{
		modules:  modules,
		activity: stockruntime.ActivityDispatcher{Service: runtime, Reads: runner, Levels: i4store.PlayerDirectoryReader{}},
		reward:   stockruntime.ActivityRewardDispatcher{Service: claims},
		charge:   charge,
	}
}

func (f waveE7Fixture) forActor(a identity.ActorContext) waveE7Fixture {
	f.activity.Authority = playtestAuthority{a}
	f.reward.Authority = playtestAuthority{a}
	return f
}

func TestEventWaveE7Native(t *testing.T) {
	p := pool(t)
	rev := installed(t, p)
	a := bornActor(t, p)
	exec(t, p, `INSERT INTO player_hero_roots(player_id,next_partner_id,sort_type,state_version,created_at,updated_at)VALUES($1,1,0,1,clock_timestamp(),clock_timestamp()) ON CONFLICT(player_id) DO NOTHING`, int64(a.PlayerID))
	bornHero(t, p, a, rev, 10001117, 1)
	// The 1136 rows unlock at level 10/20 and the 1166 rebates at level 10; one
	// directory level serves both.
	exec(t, p, `UPDATE player_progression SET level=20 WHERE player_id=$1`, int64(a.PlayerID))
	exec(t, p, `UPDATE player_directory_profiles SET lev=20 WHERE player_id=$1`, int64(a.PlayerID))

	f := waveE7Services(t, p).forActor(a)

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
	for _, id := range waveE7AllIDs {
		start := time.Now().UTC().Add(-time.Hour)
		if id == d.CultivateActivityID {
			start = time.Now().UTC().Add(-6 * 24 * time.Hour)
		}
		raw, err := os.ReadFile(fmt.Sprintf("../../../internal/content/events/definitions/%d.json", id))
		if err != nil {
			t.Fatalf("read %d.json: %v", id, err)
		}
		key, _ := ids.NewUUID()
		cmd, err := operator.NewCommand("events.definition.deploy", operator.Envelope{Principal: "root", Role: operator.RoleRoot, Scope: "global", Reason: "wave e7 native", SemanticKey: key.String()}, json.RawMessage(raw))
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
		payload, _ := json.Marshal(map[string]any{"activity_id": id, "logical_server_ids": []int64{1}, "duration": "30d", "start": start.Format(time.RFC3339)})
		skey, _ := ids.NewUUID()
		scmd, err := operator.NewCommand("events.schedule", operator.Envelope{Principal: "root", Role: operator.RoleRoot, Scope: "global", Reason: "wave e7 native", SemanticKey: skey.String()}, json.RawMessage(payload))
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

	asInt64 := func(v any) int64 {
		t.Helper()
		switch x := v.(type) {
		case int64:
			return x
		case int:
			return int64(x)
		case float64:
			return int64(x)
		case json.Number:
			n, err := x.Int64()
			if err != nil {
				t.Fatalf("bad json.Number %q: %v", x, err)
			}
			return n
		default:
			t.Fatalf("unexpected number %T (%#v)", v, v)
			return 0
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
	occurrenceID := func(activityID int64) int64 {
		t.Helper()
		var id int64
		if err := p.Raw().QueryRow(ctx, `SELECT id FROM event_occurrences WHERE activity_id=$1 AND logical_server_id=1 ORDER BY id DESC LIMIT 1`, activityID).Scan(&id); err != nil {
			t.Fatalf("occurrence %d: %v", activityID, err)
		}
		return id
	}

	// 1. 1054: one counted login day, the no-award MID 231 claim, then refusal.
	exec(t, p, `INSERT INTO event_sevenlogin_state(occurrence_id,player_id,login_days,last_login_day,updated_at)VALUES($1,$2,1,current_date,clock_timestamp())`, occurrenceID(1054), int64(a.PlayerID))
	det := detailsOf(1054)
	if asInt64(det["award_count"]) != 0 || asInt64(det["can_award"]) != 1 || asInt64(det["is_awarded"]) != 0 || det["is_awards"] != "0|0|0|0|0|0|0" {
		t.Fatalf("1054 before claim = %#v", det)
	}
	claim1054 := op()
	first1054 := f.reward.Dispatch(ctx, playtestRequestOp(a, 231, map[string]any{"activity_id": 1054}, claim1054))
	if first1054.HTTPStatus != http.StatusOK {
		t.Fatalf("1054 claim failed: %d %#v", first1054.HTTPStatus, first1054.Body)
	}
	det = detailsOf(1054)
	if asInt64(det["award_count"]) != 1 || asInt64(det["can_award"]) != 0 || asInt64(det["is_awarded"]) != 1 || det["is_awards"] != "1|0|0|0|0|0|0" {
		t.Fatalf("1054 after claim = %#v", det)
	}
	// The same exact operation replays the stored reply and grants nothing twice.
	replay1054 := f.reward.Dispatch(ctx, playtestRequestOp(a, 231, map[string]any{"activity_id": 1054}, claim1054))
	if replay1054.HTTPStatus != http.StatusOK || !reflect.DeepEqual(replay1054.Body, first1054.Body) {
		t.Fatalf("1054 replay status=%d body=%#v first=%#v", replay1054.HTTPStatus, replay1054.Body, first1054.Body)
	}
	if det = detailsOf(1054); det["is_awards"] != "1|0|0|0|0|0|0" {
		t.Fatalf("1054 replay changed awards = %#v", det)
	}
	if resp := f.reward.Dispatch(ctx, playtestRequestOp(a, 231, map[string]any{"activity_id": 1054}, op())); resp.HTTPStatus == http.StatusOK {
		t.Fatalf("1054 repeat claim should be refused: %#v", resp.Body)
	}

	// 2. 1136: level 20 unlocks rows 1 and 2; buying the discount id awards row 2.
	det = detailsOf(1136)
	infos := det["award_infos"].(map[string]any)
	if asInt64(infos["1"].(map[string]any)["open_time"]) == 0 || asInt64(infos["2"].(map[string]any)["open_time"]) == 0 || asInt64(infos["3"].(map[string]any)["open_time"]) != 0 {
		t.Fatalf("1136 open times = %#v", infos)
	}
	if _, err := f.charge.Tap(ctx, a, commerceprivilege.TapRequest{ChargeID: 80004007, IntentID: "e7-1136-1"}, opPinned(rev)); err != nil {
		t.Fatalf("tap 80004007: %v", err)
	}
	det = detailsOf(1136)
	infos = det["award_infos"].(map[string]any)
	if asInt64(infos["2"].(map[string]any)["is_awarded"]) != 1 || asInt64(infos["1"].(map[string]any)["is_awarded"]) != 0 {
		t.Fatalf("1136 after buy = %#v", infos)
	}
	if _, err := f.charge.Tap(ctx, a, commerceprivilege.TapRequest{ChargeID: 80004002, IntentID: "e7-1136-2"}, opPinned(rev)); err == nil {
		t.Fatal("1136 second buy of the same row should be refused")
	}

	// 3. 1156: day 7; the 1136 tap already unlocked the server-selected hero.
	det = detailsOf(1156)
	if asInt64(det["day"]) != 7 || asInt64(det["hero"]) != 10001117 {
		t.Fatalf("1156 details = %#v", det)
	}
	if _, err := f.charge.Tap(ctx, a, commerceprivilege.TapRequest{ChargeID: 90003901, IntentID: "e7-1156-1"}, opPinned(rev)); err != nil {
		t.Fatalf("tap 90003901: %v", err)
	}
	// Type-1 row 1 carries StoneNums=100 of the hero's stone (40001117).
	if got := waveE7StackQuantity(t, p, a.PlayerID, 40001117); got != 100 {
		t.Fatalf("1156 tap hero stone quantity = %d, want 100", got)
	}
	det = detailsOf(1156)
	if asInt64(det["awards"].([]any)[0]) != 1 {
		t.Fatalf("1156 awards after buy = %#v", det["awards"])
	}
	var startsAt time.Time
	if err := p.Raw().QueryRow(ctx, `SELECT starts_at FROM event_occurrences WHERE id=$1`, occurrenceID(1156)).Scan(&startsAt); err != nil {
		t.Fatalf("1156 start: %v", err)
	}
	day7Start := modes.DayBegins(modes.Day(startsAt) + 6)
	exec(t, p, `INSERT INTO player_spend_events(player_id,resource,at,amount,state_version)VALUES($1,'scalar:crystal',$2,4000,1)`, int64(a.PlayerID), day7Start.Add(time.Hour))
	claim1156 := op()
	first1156 := f.reward.Dispatch(ctx, playtestRequestOp(a, 231, map[string]any{"activity_id": 1156, "award_id": 12}, claim1156))
	if first1156.HTTPStatus != http.StatusOK {
		t.Fatalf("1156 claim 12 failed: %d %#v", first1156.HTTPStatus, first1156.Body)
	}
	// Type-2 row 12 adds StoneNums=50 of the same hero stone.
	if got := waveE7StackQuantity(t, p, a.PlayerID, 40001117); got != 150 {
		t.Fatalf("1156 claim hero stone quantity = %d, want 150", got)
	}
	replay1156 := f.reward.Dispatch(ctx, playtestRequestOp(a, 231, map[string]any{"activity_id": 1156, "award_id": 12}, claim1156))
	if replay1156.HTTPStatus != http.StatusOK || !reflect.DeepEqual(replay1156.Body, first1156.Body) {
		t.Fatalf("1156 replay status=%d body=%#v first=%#v", replay1156.HTTPStatus, replay1156.Body, first1156.Body)
	}
	if got := waveE7StackQuantity(t, p, a.PlayerID, 40001117); got != 150 {
		t.Fatalf("1156 replay granted the hero stone again: %d", got)
	}
	if resp := f.reward.Dispatch(ctx, playtestRequestOp(a, 231, map[string]any{"activity_id": 1156, "award_id": 13}, op())); resp.HTTPStatus == http.StatusOK {
		t.Fatalf("1156 claim 13 below 8800 should be refused: %#v", resp.Body)
	}
	exec(t, p, `INSERT INTO player_spend_events(player_id,resource,at,amount,state_version)VALUES($1,'scalar:crystal',$2,5000,2)`, int64(a.PlayerID), day7Start.Add(2*time.Hour))
	if resp := f.reward.Dispatch(ctx, playtestRequestOp(a, 231, map[string]any{"activity_id": 1156, "award_id": 13}, op())); resp.HTTPStatus != http.StatusOK {
		t.Fatalf("1156 claim 13 failed: %d %#v", resp.HTTPStatus, resp.Body)
	}
	det = detailsOf(1156)
	if asInt64(det["awards"].([]any)[11]) != 1 || asInt64(det["awards"].([]any)[12]) != 1 || asInt64(det["consume7"]) != 9000 {
		t.Fatalf("1156 after claims = %#v", det)
	}

	// 4. 1166: buying tier 1 unlocks the level-10 rebate (sub_award_id 1 is
	// the first listed rebate); a higher position refuses.
	if asInt64(detailsOf(1166)["is_buy"].([]any)[0]) != 0 {
		t.Fatalf("1166 bought before tap")
	}
	if _, err := f.charge.Tap(ctx, a, commerceprivilege.TapRequest{ChargeID: 80007018, IntentID: "e7-1166-1"}, opPinned(rev)); err != nil {
		t.Fatalf("tap 80007018: %v", err)
	}
	det = detailsOf(1166)
	if asInt64(det["is_buy"].([]any)[0]) != 1 {
		t.Fatalf("1166 is_buy = %#v", det["is_buy"])
	}
	claim1166 := op()
	first1166 := f.reward.Dispatch(ctx, playtestRequestOp(a, 231, map[string]any{"activity_id": 1166, "award_id": 1, "sub_award_id": 1}, claim1166))
	if first1166.HTTPStatus != http.StatusOK {
		t.Fatalf("1166 claim position 1 failed: %d %#v", first1166.HTTPStatus, first1166.Body)
	}
	replay1166 := f.reward.Dispatch(ctx, playtestRequestOp(a, 231, map[string]any{"activity_id": 1166, "award_id": 1, "sub_award_id": 1}, claim1166))
	if replay1166.HTTPStatus != http.StatusOK || !reflect.DeepEqual(replay1166.Body, first1166.Body) {
		t.Fatalf("1166 replay status=%d body=%#v first=%#v", replay1166.HTTPStatus, replay1166.Body, first1166.Body)
	}
	if resp := f.reward.Dispatch(ctx, playtestRequestOp(a, 231, map[string]any{"activity_id": 1166, "award_id": 1, "sub_award_id": 1}, op())); resp.HTTPStatus == http.StatusOK {
		t.Fatalf("1166 repeat claim should be refused: %#v", resp.Body)
	}
	if resp := f.reward.Dispatch(ctx, playtestRequestOp(a, 231, map[string]any{"activity_id": 1166, "award_id": 1, "sub_award_id": 3}, op())); resp.HTTPStatus == http.StatusOK {
		t.Fatalf("1166 position 3 at level 20 should be refused: %#v", resp.Body)
	}
	det = detailsOf(1166)
	if asInt64(det["is_awards_1"].([]any)[0]) != 1 {
		t.Fatalf("1166 claimed flags = %#v", det["is_awards_1"])
	}
}

func waveE7StackQuantity(t *testing.T, p *pg.Pool, player identity.PlayerID, itemID int64) int64 {
	t.Helper()
	var quantity int64
	if err := p.Raw().QueryRow(ctx, "SELECT COALESCE((SELECT quantity FROM player_item_stacks WHERE player_id=$1 AND item_id=$2),0)", int64(player), itemID).Scan(&quantity); err != nil {
		t.Fatalf("item %d quantity: %v", itemID, err)
	}
	return quantity
}
