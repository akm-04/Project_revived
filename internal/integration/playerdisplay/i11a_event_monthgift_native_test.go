//go:build postgres

package playerdisplay_test

import (
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	pg "gxb.local/backend/v2/internal/adapters/postgres"
	"gxb.local/backend/v2/internal/adapters/postgres/bookstore"
	"gxb.local/backend/v2/internal/adapters/postgres/characterbirth"
	"gxb.local/backend/v2/internal/adapters/postgres/characterstore"
	"gxb.local/backend/v2/internal/adapters/postgres/contentstore"
	"gxb.local/backend/v2/internal/adapters/postgres/coursestore"
	"gxb.local/backend/v2/internal/adapters/postgres/dormstore"
	"gxb.local/backend/v2/internal/adapters/postgres/elementstore"
	"gxb.local/backend/v2/internal/adapters/postgres/eventstore"
	"gxb.local/backend/v2/internal/adapters/postgres/i4store"
	"gxb.local/backend/v2/internal/adapters/postgres/i5store"
	"gxb.local/backend/v2/internal/adapters/postgres/inscriptionstore"
	"gxb.local/backend/v2/internal/adapters/postgres/kernelstore"
	"gxb.local/backend/v2/internal/adapters/postgres/librarystore"
	"gxb.local/backend/v2/internal/adapters/postgres/operatorstore"
	"gxb.local/backend/v2/internal/adapters/postgres/spiritstore"
	"gxb.local/backend/v2/internal/adapters/stockruntime"
	"gxb.local/backend/v2/internal/application/activitydirectory"
	apphero "gxb.local/backend/v2/internal/application/characterhero"
	appevents "gxb.local/backend/v2/internal/application/events"
	appeventsmonthgift "gxb.local/backend/v2/internal/application/events/monthgift"
	appgen "gxb.local/backend/v2/internal/application/generation"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/application/operator"
	d "gxb.local/backend/v2/internal/domain/events/monthgift"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/clock"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/tx"
	heroproj "gxb.local/backend/v2/internal/projection/hero"
	"gxb.local/backend/v2/internal/protocol/replyconformance"
)

type monthGiftFixture struct {
	child    *appeventsmonthgift.Child
	modules  appevents.Modules
	claim    stockruntime.MonthGiftDispatcher
	activity stockruntime.ActivityDispatcher
}

func monthGiftServices(t *testing.T, p *pg.Pool) monthGiftFixture {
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
	grant := appevents.ChoiceGrant{HeroContent: content, Heroes: heroSvc, Fragments: content, Grants: i5svc,
		HeroWire: heroproj.StockAwardHero, Exchange: i5svc}
	child := &appeventsmonthgift.Child{
		Claims: eventstore.Store{}, Stacks: values, Gifts: eventstore.ContentGifts{},
		Entitlements: appevents.Entitlements{Claims: eventstore.Store{}, Grant: grant},
	}
	modules, err := appevents.NewModules(appeventsmonthgift.Module(child))
	if err != nil {
		t.Fatal(err)
	}
	mutations := appevents.MutationRunner{
		Timed:  appgen.TimedRunner{Binder: appgen.Binder{Time: pg.AuthoritativeTime{Queryer: p}}, Runner: runner},
		Events: eventstore.Store{}, Fence: values, Players: i4store.PlayerRootLocker{},
		Receipts: receipts, ReceiptRead: kernelstore.Reader{Queryer: p}, Modules: modules,
	}
	child.Mutations = &mutations
	registrations := appevents.ActivityRegistrations(eventstore.Store{}, p, nil, modules, []int64{d.ActivityID})
	registry, err := activitydirectory.NewRegistry(registrations, nil)
	if err != nil {
		t.Fatal(err)
	}
	runtime := activitydirectory.Runtime{Directory: activitydirectory.Directory{Registry: registry}, Time: pg.AuthoritativeTime{Queryer: p}}
	return monthGiftFixture{
		child: child, modules: modules,
		claim:    stockruntime.MonthGiftDispatcher{Service: child},
		activity: stockruntime.ActivityDispatcher{Service: runtime, Reads: runner, Levels: i4store.PlayerDirectoryReader{}},
	}
}

func (fixture monthGiftFixture) forActor(a identity.ActorContext) monthGiftFixture {
	fixture.claim.Authority = playtestAuthority{a}
	fixture.activity.Authority = playtestAuthority{a}
	return fixture
}

func monthGiftCommands(t *testing.T, p *pg.Pool) appevents.Commands {
	t.Helper()
	hooks, err := appevents.NewHookRegistry()
	if err != nil {
		t.Fatal(err)
	}
	fixture := monthGiftServices(t, p)
	return appevents.Commands{Store: eventstore.Store{}, Coverage: eventsCoverage{}, Gifts: eventstore.ContentGifts{},
		Catalogue: eventstore.ContentCatalogue{}, Hooks: hooks, DisplayUnsafe: appevents.DisplayUnsafeActivities{},
		Content: contentstore.Store{Queryer: p}, Modules: fixture.modules}
}

func deployMonthGiftDefinition(t *testing.T, p *pg.Pool) {
	t.Helper()
	raw, err := os.ReadFile("../../../internal/content/events/definitions/1228.json")
	if err != nil {
		t.Fatal(err)
	}
	bus := operator.Bus{Runner: tx.Runner{DB: p}, Clock: clock.System{}, Store: operatorstore.Store{}, Handlers: monthGiftCommands(t, p).Handlers()}
	key, _ := ids.NewUUID()
	command, err := operator.NewCommand("events.definition.deploy", operator.Envelope{Principal: "root", Role: operator.RoleRoot, Scope: "global", Reason: "i11a event month gift native", SemanticKey: key.String()}, json.RawMessage(raw))
	if err != nil {
		t.Fatal(err)
	}
	outcome, err := bus.Execute(ctx, command)
	if err != nil {
		t.Fatal(err)
	}
	if outcome.State != operator.StateApplied && !strings.Contains(string(outcome.Result), appevents.CodeRevisionExists) {
		t.Fatalf("deploy 1228: %s %s", outcome.State, outcome.Result)
	}
}

func scheduleMonthGift(t *testing.T, p *pg.Pool, start time.Time) {
	t.Helper()
	bus := operator.Bus{Runner: tx.Runner{DB: p}, Clock: clock.System{}, Store: operatorstore.Store{}, Handlers: monthGiftCommands(t, p).Handlers()}
	payload, _ := json.Marshal(map[string]any{"activity_id": d.ActivityID, "logical_server_ids": []int64{1}, "duration": "30d", "start": start.UTC().Format(time.RFC3339)})
	key, _ := ids.NewUUID()
	command, err := operator.NewCommand("events.schedule", operator.Envelope{Principal: "root", Role: operator.RoleRoot, Scope: "global", Reason: "i11a event month gift native", SemanticKey: key.String()}, json.RawMessage(payload))
	if err != nil {
		t.Fatal(err)
	}
	outcome, err := bus.Execute(ctx, command)
	if err != nil {
		t.Fatal(err)
	}
	if outcome.State != operator.StateApplied && !strings.Contains(string(outcome.Result), appevents.CodeOverlap) {
		t.Fatalf("schedule 1228: %s %s", outcome.State, outcome.Result)
	}
}

func monthGiftOccurrence(t *testing.T, p *pg.Pool, server identity.LogicalServerID) int64 {
	t.Helper()
	var id int64
	if err := p.Raw().QueryRow(ctx, "SELECT id FROM event_occurrences WHERE logical_server_id=$1 AND activity_id=$2 AND settled_at IS NULL ORDER BY id DESC LIMIT 1", int64(server), d.ActivityID).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func setMonthGiftItem(t *testing.T, p *pg.Pool, a identity.ActorContext, quantity int64) {
	t.Helper()
	exec(t, p, "INSERT INTO player_item_stacks(player_id,item_id,quantity,state_version,acquired_at,updated_at)VALUES($1,$2,$3,1,clock_timestamp(),clock_timestamp()) ON CONFLICT(player_id,item_id)DO UPDATE SET quantity=excluded.quantity,state_version=player_item_stacks.state_version+1,updated_at=excluded.updated_at", int64(a.PlayerID), d.GiftItemID, quantity)
}

func monthGiftWeek(t *testing.T, p *pg.Pool, occurrenceID int64, weeks int) {
	t.Helper()
	exec(t, p, "UPDATE event_occurrences SET starts_at=clock_timestamp()-($2 * interval '7 days') WHERE id=$1", occurrenceID, weeks)
}

func monthGiftDetails(t *testing.T, fixture monthGiftFixture, a identity.ActorContext) map[string]any {
	t.Helper()
	body := waveE1BReply(t, fixture.activity.Dispatch(ctx, playtestRequestOp(a, 234, map[string]any{"activity_id": d.ActivityID}, op())))
	return body["details"].(map[string]any)
}

func monthGiftFlags(t *testing.T, details map[string]any) []int64 {
	t.Helper()
	values, ok := details["is_award"].([]any)
	if !ok || len(values) != int(d.RowCount) {
		t.Fatalf("is_award = %#v", details["is_award"])
	}
	flags := make([]int64, len(values))
	for index, value := range values {
		number, ok := value.(json.Number)
		if !ok {
			t.Fatalf("is_award[%d] = %#v", index, value)
		}
		flag, err := number.Int64()
		if err != nil {
			t.Fatalf("is_award[%d] = %#v", index, value)
		}
		flags[index] = flag
	}
	return flags
}

func TestEventMonthGiftNative(t *testing.T) {
	p := pool(t)
	rev := installed(t, p)
	deployMonthGiftDefinition(t, p)
	scheduleMonthGift(t, p, time.Now().UTC().Add(-time.Hour))
	a := actor(t, p)
	exec(t, p, `INSERT INTO player_hero_roots(player_id,next_partner_id,sort_type,state_version,created_at,updated_at)VALUES($1,1,0,1,clock_timestamp(),clock_timestamp()) ON CONFLICT(player_id) DO NOTHING`, int64(a.PlayerID))
	tr, err := p.Begin(ctx, tx.Options{})
	if err != nil {
		t.Fatal(err)
	}
	at := time.Now().UTC().Add(-time.Hour)
	for _, fn := range []func() error{
		func() error { return (spiritstore.Store{}).EnsureRootTx(ctx, tr, a.PlayerID, rev, at) },
		func() error { return (inscriptionstore.Store{}).EnsureRootTx(ctx, tr, a.PlayerID, rev, at) },
		func() error { return (bookstore.Store{}).EnsureRootTx(ctx, tr, a.PlayerID, rev, at) },
		func() error { return (librarystore.Store{}).EnsurePlayerRootTx(ctx, tr, a.PlayerID, at) },
		func() error { return (dormstore.Store{}).EnsureRootTx(ctx, tr, a.PlayerID, rev, at) },
		func() error { return (coursestore.Store{}).EnsureRootTx(ctx, tr, a.PlayerID, rev, at) },
		func() error { return (elementstore.Store{}).EnsureRootTx(ctx, tr, a.PlayerID, rev, at) },
	} {
		if err := fn(); err != nil {
			_ = tr.Rollback(ctx)
			t.Fatal(err)
		}
	}
	if err := tr.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	fixture := monthGiftServices(t, p).forActor(a)
	occurrenceID := monthGiftOccurrence(t, p, a.LogicalServerID)

	details := monthGiftDetails(t, fixture, a)
	if details["is_buy"] != int64(0) {
		t.Fatalf("details before item = %#v", details)
	}
	if flags := monthGiftFlags(t, details); flags[0] != 0 {
		t.Fatalf("flags before item = %v", flags)
	}
	if refused := fixture.claim.Dispatch(ctx, playtestRequestOp(a, 3032, map[string]any{}, op())); refused.HTTPStatus != http.StatusConflict {
		t.Fatalf("claim without item = %d %#v", refused.HTTPStatus, refused.Body)
	}

	setMonthGiftItem(t, p, a, 1)
	details = monthGiftDetails(t, fixture, a)
	if details["is_buy"] != int64(1) {
		t.Fatalf("details after item = %#v", details)
	}

	firstOp := op()
	first := waveE1BReply(t, fixture.claim.Dispatch(ctx, playtestRequestOp(a, 3032, map[string]any{}, firstOp)))
	awards := waveE1BAwards(t, first["awards"])
	if len(awards) == 0 {
		t.Fatalf("week 1 awards = %#v", first["awards"])
	}
	replyconformance.Check(t, 3032, first)
	foundWeekOneGift := false
	for _, award := range awards {
		if waveE1BNumber(t, award["table_id"]) == 50005041 && waveE1BNumber(t, award["item_num"]) == 5 {
			foundWeekOneGift = true
		}
	}
	if !foundWeekOneGift {
		t.Fatalf("week 1 did not grant gift 90001768: %#v", awards)
	}
	replay := waveE1BReply(t, fixture.claim.Dispatch(ctx, playtestRequestOp(a, 3032, map[string]any{}, firstOp)))
	firstAwardsJSON, _ := json.Marshal(first["awards"])
	replayAwardsJSON, _ := json.Marshal(replay["awards"])
	if string(replayAwardsJSON) != string(firstAwardsJSON) {
		t.Fatalf("replay mismatch: first=%s replay=%s", firstAwardsJSON, replayAwardsJSON)
	}
	if refused := fixture.claim.Dispatch(ctx, playtestRequestOp(a, 3032, map[string]any{}, op())); refused.HTTPStatus != http.StatusConflict {
		t.Fatalf("duplicate week 1 = %d %#v", refused.HTTPStatus, refused.Body)
	}
	details = monthGiftDetails(t, fixture, a)
	if flags := monthGiftFlags(t, details); flags[0] != 1 {
		t.Fatalf("flags after week 1 = %v", flags)
	}

	monthGiftWeek(t, p, occurrenceID, 1)
	details = monthGiftDetails(t, fixture, a)
	if flags := monthGiftFlags(t, details); flags[0] != 1 || flags[1] != 0 {
		t.Fatalf("flags in week 2 = %v", flags)
	}
	second := waveE1BReply(t, fixture.claim.Dispatch(ctx, playtestRequestOp(a, 3032, map[string]any{}, op())))
	if len(waveE1BAwards(t, second["awards"])) == 0 {
		t.Fatalf("week 2 awards = %#v", second["awards"])
	}
	if refused := fixture.claim.Dispatch(ctx, playtestRequestOp(a, 3032, map[string]any{}, op())); refused.HTTPStatus != http.StatusConflict {
		t.Fatalf("duplicate week 2 = %d %#v", refused.HTTPStatus, refused.Body)
	}

	setMonthGiftItem(t, p, a, 0)
	details = monthGiftDetails(t, fixture, a)
	if details["is_buy"] != int64(0) {
		t.Fatalf("details after losing item = %#v", details)
	}
	monthGiftWeek(t, p, occurrenceID, 2)
	if refused := fixture.claim.Dispatch(ctx, playtestRequestOp(a, 3032, map[string]any{}, op())); refused.HTTPStatus != http.StatusConflict {
		t.Fatalf("claim without item in week 3 = %d %#v", refused.HTTPStatus, refused.Body)
	}

	// Week 5 exercises dropbox 470009 (gift 90001772, hero or currency drop) and exact replay stability.
	setMonthGiftItem(t, p, a, 1)
	monthGiftWeek(t, p, occurrenceID, 4)
	weekFiveOp := op()
	weekFive := waveE1BReply(t, fixture.claim.Dispatch(ctx, playtestRequestOp(a, 3032, map[string]any{}, weekFiveOp)))
	weekFiveAwards := waveE1BAwards(t, weekFive["awards"])
	if len(weekFiveAwards) == 0 {
		t.Fatalf("week 5 awards = %#v", weekFive["awards"])
	}
	replyconformance.Check(t, 3032, weekFive)
	weekFiveReplay := waveE1BReply(t, fixture.claim.Dispatch(ctx, playtestRequestOp(a, 3032, map[string]any{}, weekFiveOp)))
	w5JSON, _ := json.Marshal(weekFive["awards"])
	w5ReplayJSON, _ := json.Marshal(weekFiveReplay["awards"])
	if string(w5ReplayJSON) != string(w5JSON) {
		t.Fatalf("week 5 replay mismatch: first=%s replay=%s", w5JSON, w5ReplayJSON)
	}
	if refused := fixture.claim.Dispatch(ctx, playtestRequestOp(a, 3032, map[string]any{}, op())); refused.HTTPStatus != http.StatusConflict {
		t.Fatalf("duplicate week 5 = %d %#v", refused.HTTPStatus, refused.Body)
	}
	details = monthGiftDetails(t, fixture, a)
	if flags := monthGiftFlags(t, details); flags[4] != 1 {
		t.Fatalf("flags after week 5 = %v", flags)
	}
}
