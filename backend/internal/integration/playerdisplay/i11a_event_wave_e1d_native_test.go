//go:build postgres

package playerdisplay_test

import (
	"encoding/json"
	"net/http"
	"os"
	"strconv"
	"testing"
	"time"

	pg "gxb.local/backend/v2/internal/adapters/postgres"
	"gxb.local/backend/v2/internal/adapters/postgres/achievementstore"
	"gxb.local/backend/v2/internal/adapters/postgres/campaignstore"
	"gxb.local/backend/v2/internal/adapters/postgres/commerceprivilegestore"
	"gxb.local/backend/v2/internal/adapters/postgres/contentstore"
	"gxb.local/backend/v2/internal/adapters/postgres/eventstore"
	"gxb.local/backend/v2/internal/adapters/postgres/i4store"
	"gxb.local/backend/v2/internal/adapters/postgres/i5store"
	"gxb.local/backend/v2/internal/adapters/postgres/kernelstore"
	"gxb.local/backend/v2/internal/adapters/stockruntime"
	appachievement "gxb.local/backend/v2/internal/application/achievement"
	"gxb.local/backend/v2/internal/application/activitydirectory"
	appcampaign "gxb.local/backend/v2/internal/application/campaign"
	appevents "gxb.local/backend/v2/internal/application/events"
	appeventsopenservice "gxb.local/backend/v2/internal/application/events/openservice"
	appgeneration "gxb.local/backend/v2/internal/application/generation"
	"gxb.local/backend/v2/internal/application/operator"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/domain/modes"
	"gxb.local/backend/v2/internal/foundation/eventopenservice"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/observability"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
	"gxb.local/backend/v2/internal/protocol/httpedge"
	"gxb.local/backend/v2/internal/protocol/replyconformance"
)

type openserviceFixture struct {
	modules    appevents.Modules
	child      appeventsopenservice.Child
	claims     appevents.ClaimService
	dispatcher stockruntime.ActivityRewardDispatcher
	activity   stockruntime.ActivityDispatcher
}

func openserviceServices(t *testing.T, p *pg.Pool, a identity.ActorContext) openserviceFixture {
	t.Helper()
	content := contentstore.Store{Queryer: p}
	values := i5store.Store{Queryer: p}
	runner := tx.Runner{DB: p}
	child := appeventsopenservice.Child{
		Claims: eventstore.Store{}, Content: content,
		Entitlements: appevents.Entitlements{Claims: eventstore.Store{}, Grant: appevents.ChoiceGrant{Grants: compositeI5(p)}},
		Charges:      commerceprivilegestore.Store{}, Facts: eventstore.Store{},
		Levels:    i4store.PlayerDirectoryReader{},
		Campaigns: campaignstore.TutorialMilestones{},
		Stars:     appcampaign.Mode{Store: campaignstore.Store{}, Content: content},
		Trophies:  appachievement.Service{Store: achievementstore.Store{Metrics: observability.NopMetrics{}}, Content: content},
	}
	modules, err := appevents.NewModules(append(appevents.CoreModules(), appeventsopenservice.Module(child))...)
	if err != nil {
		t.Fatal(err)
	}
	timed := appgeneration.TimedRunner{Binder: appgeneration.Binder{Time: pg.AuthoritativeTime{Queryer: p}}, Runner: runner}
	claims, err := appevents.NewClaimService(appevents.ClaimService{
		Runner: runner, Store: eventstore.Store{}, Fence: values, Players: i4store.PlayerRootLocker{},
		Levels: i4store.PlayerDirectoryReader{}, Content: content, Modules: modules,
		Mutations: appevents.MutationRunner{Timed: timed, Events: eventstore.Store{}, Fence: values,
			Players: i4store.PlayerRootLocker{}, Receipts: kernelstore.Store{}, ReceiptRead: kernelstore.Reader{Queryer: p}},
	})
	if err != nil {
		t.Fatal(err)
	}
	registrations := appevents.ActivityRegistrations(eventstore.Store{}, p, nil, modules, []int64{eventopenservice.ActivityID})
	registry, err := activitydirectory.NewRegistry(registrations, nil)
	if err != nil {
		t.Fatal(err)
	}
	runtime := activitydirectory.Runtime{Directory: activitydirectory.Directory{Registry: registry}, Time: pg.AuthoritativeTime{Queryer: p}}
	return openserviceFixture{
		modules: modules, child: child, claims: claims,
		dispatcher: stockruntime.ActivityRewardDispatcher{Authority: playtestAuthority{a}, Service: claims},
		activity:   stockruntime.ActivityDispatcher{Authority: playtestAuthority{a}, Service: runtime, Reads: runner, Levels: i4store.PlayerDirectoryReader{}},
	}
}

func (f openserviceFixture) rewardFor(a identity.ActorContext) stockruntime.ActivityRewardDispatcher {
	dispatcher := f.dispatcher
	dispatcher.Authority = playtestAuthority{a}
	return dispatcher
}

func (f openserviceFixture) activityFor(a identity.ActorContext) stockruntime.ActivityDispatcher {
	dispatcher := f.activity
	dispatcher.Authority = playtestAuthority{a}
	return dispatcher
}

func deployOpenServiceDefinition(t *testing.T, p *pg.Pool, modules appevents.Modules) {
	t.Helper()
	raw, err := os.ReadFile("../../../internal/content/events/definitions/1042.json")
	if err != nil {
		t.Fatal(err)
	}
	key, _ := ids.NewUUID()
	command, err := operator.NewCommand("events.definition.deploy", operator.Envelope{Principal: "root", Role: operator.RoleRoot, Scope: "global", Reason: "i11a event openservice native", SemanticKey: key.String()}, json.RawMessage(raw))
	if err != nil {
		t.Fatal(err)
	}
	outcome, err := petgiftOperatorBus(t, p, modules).Execute(ctx, command)
	if err != nil || outcome.State != operator.StateApplied {
		t.Fatalf("deploy 1042: %v %s %s", err, outcome.State, outcome.Result)
	}
}

func scheduleOpenServiceOccurrence(t *testing.T, p *pg.Pool, modules appevents.Modules, server int64, start time.Time) appevents.OccurrenceView {
	t.Helper()
	payload, _ := json.Marshal(map[string]any{"activity_id": eventopenservice.ActivityID, "logical_server_ids": []int64{server}, "duration": "168h", "start": start.UTC().Format(time.RFC3339)})
	key, _ := ids.NewUUID()
	command, err := operator.NewCommand("events.schedule", operator.Envelope{Principal: "root", Role: operator.RoleRoot, Scope: "global", Reason: "i11a event openservice native", SemanticKey: key.String()}, json.RawMessage(payload))
	if err != nil {
		t.Fatal(err)
	}
	outcome, err := petgiftOperatorBus(t, p, modules).Execute(ctx, command)
	if err != nil || outcome.State != operator.StateApplied {
		t.Fatalf("schedule 1042: %v %s %s", err, outcome.State, outcome.Result)
	}
	var result struct {
		Occurrences []appevents.OccurrenceView `json:"occurrences"`
	}
	if err := json.Unmarshal(outcome.Result, &result); err != nil || len(result.Occurrences) != 1 {
		t.Fatalf("schedule result %s: %v", outcome.Result, err)
	}
	return result.Occurrences[0]
}

func openserviceDetails(t *testing.T, fixture openserviceFixture, a identity.ActorContext) map[string]any {
	t.Helper()
	response := fixture.activityFor(a).Dispatch(ctx, playtestRequest(a, 229, map[string]any{}))
	if response.HTTPStatus != http.StatusOK {
		t.Fatalf("229: %d %#v cause=%v", response.HTTPStatus, response.Body, response.Cause)
	}
	replyconformance.Check(t, 229, response.Body)
	rows, ok := response.Body["list"].([]any)
	if !ok {
		t.Fatalf("229 list = %#v", response.Body)
	}
	for _, raw := range rows {
		row := raw.(map[string]any)
		if petgiftNumber(t, row["table_id"]) != eventopenservice.ActivityID {
			continue
		}
		details, ok := row["details"].(map[string]any)
		if !ok {
			t.Fatalf("229 details of 1042 = %#v", row["details"])
		}
		return details
	}
	t.Fatalf("229 does not list activity 1042: %#v", response.Body)
	return nil
}

func openserviceIDs(t *testing.T, details map[string]any, key string) map[int64]bool {
	t.Helper()
	raw, ok := details[key].([]any)
	if !ok {
		t.Fatalf("%s = %#v, want an array", key, details[key])
	}
	out := make(map[int64]bool, len(raw))
	for _, cell := range raw {
		s, ok := cell.(string)
		if !ok {
			t.Fatalf("%s element = %#v (%T), want string task ID", key, cell, cell)
		}
		v, err := strconv.ParseInt(s, 10, 64)
		if err != nil {
			t.Fatalf("%s element %q: %v", key, s, err)
		}
		out[v] = true
	}
	return out
}

func openserviceUndo(t *testing.T, details map[string]any) map[int64]int64 {
	t.Helper()
	raw, ok := details["undo_details"].([]any)
	if !ok {
		t.Fatalf("undo_details = %#v, want an array", details["undo_details"])
	}
	out := make(map[int64]int64, len(raw))
	for _, cell := range raw {
		entry, ok := cell.(map[string]any)
		if !ok {
			t.Fatalf("undo entry = %#v", cell)
		}
		out[petgiftNumber(t, entry["id"])] = petgiftNumber(t, entry["count"])
	}
	return out
}

func claimOpenService(t *testing.T, fixture openserviceFixture, a identity.ActorContext, op operation.Context, awardID int64) httpedge.Response {
	t.Helper()
	return fixture.rewardFor(a).Dispatch(ctx, playtestRequestOp(a, 231, map[string]any{"activity_id": int64(eventopenservice.ActivityID), "award_id": awardID}, op))
}

func giveOpenServiceFact(t *testing.T, p *pg.Pool, a identity.ActorContext, kind string, amount int64, at time.Time) {
	t.Helper()
	exec(t, p, `INSERT INTO event_player_facts(player_id,fact_key,kind,source_domain,source_business_key,delta,value,occurred_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8)`,
		int64(a.PlayerID), "openservice-native-"+uuid().String(), kind, "native", "openservice-native", amount, amount, at.UTC())
}

func TestEventOpenServiceNative(t *testing.T) {
	p := pool(t)
	revision := installed(t, p)
	a := bornActorOn(t, p, 2)
	fixture := openserviceServices(t, p, a)
	deployOpenServiceDefinition(t, p, fixture.modules)
	// Start at the current game day so day_count is 1 at any hour, even within an hour after 05:00 GMT+8.
	scheduleOpenServiceOccurrence(t, p, fixture.modules, int64(a.LogicalServerID), modes.DayBegins(modes.Day(time.Now().UTC())))

	catalog, err := (contentstore.Store{Queryer: p}).EventOpenServiceCatalogTx(ctx, p, revision)
	if err != nil {
		t.Fatal("catalogue", err)
	}
	if len(catalog.Rows) != eventopenservice.RowCount {
		t.Fatalf("catalogue rows = %d, want %d", len(catalog.Rows), eventopenservice.RowCount)
	}

	details := openserviceDetails(t, fixture, a)
	if got := petgiftNumber(t, details["day_count"]); got != 1 {
		t.Fatalf("day_count = %d, want 1", got)
	}
	if got := openserviceIDs(t, details, "got_ids"); len(got) != 0 {
		t.Fatalf("got_ids = %v", got)
	}
	if got := openserviceIDs(t, details, "done_ids"); len(got) != 0 {
		t.Fatalf("done_ids = %v", got)
	}
	undo := openserviceUndo(t, details)
	if len(undo) != eventopenservice.RowCount {
		t.Fatalf("undo rows = %d, want %d", len(undo), eventopenservice.RowCount)
	}
	if undo[1301] != 0 || undo[1101] != 0 {
		t.Fatalf("undo counts = %d/%d, want 0", undo[1301], undo[1101])
	}

	giveOpenServiceFact(t, p, a, "VENDING_JUICE_PURCHASED", 20, time.Now().UTC())
	details = openserviceDetails(t, fixture, a)
	done := openserviceIDs(t, details, "done_ids")
	for _, want := range []int64{1301, 1302, 1303} {
		if !done[want] {
			t.Fatalf("task %d is not done: %v", want, done)
		}
	}
	if done[1304] || done[2101] {
		t.Fatalf("incomplete or locked task is done: %v", done)
	}
	if got := openserviceUndo(t, details)[1304]; got != 20 {
		t.Fatalf("task 1304 count = %d, want 20", got)
	}

	claimOp := opPinned(revision)
	awards := requireOpenServiceClaimOK(t, claimOpenService(t, fixture, a, claimOp, 1303))
	if len(awards) != 1 || petgiftNumber(t, awards[0]["mana"]) != 30000 {
		t.Fatalf("awards = %#v", awards)
	}
	replay := requireOpenServiceClaimOK(t, claimOpenService(t, fixture, a, claimOp, 1303))
	if len(replay) != 1 || petgiftNumber(t, replay[0]["mana"]) != 30000 {
		t.Fatalf("replay = %#v", replay)
	}
	requireOpenServiceRefused(t, claimOpenService(t, fixture, a, opPinned(revision), 1303))
	requireOpenServiceRefused(t, claimOpenService(t, fixture, a, opPinned(revision), 1304))
	requireOpenServiceRefused(t, claimOpenService(t, fixture, a, opPinned(revision), 2101))

	details = openserviceDetails(t, fixture, a)
	if !openserviceIDs(t, details, "got_ids")[1303] {
		t.Fatalf("claimed task 1303 is not in got_ids: %#v", details["got_ids"])
	}
}

func requireOpenServiceClaimOK(t *testing.T, response httpedge.Response) []map[string]any {
	t.Helper()
	if response.HTTPStatus != http.StatusOK {
		t.Fatalf("claim: %d %#v cause=%v", response.HTTPStatus, response.Body, response.Cause)
	}
	replyconformance.Check(t, 231, response.Body)
	awards, ok := response.Body["awards"].([]map[string]any)
	if !ok {
		t.Fatalf("awards = %#v", response.Body["awards"])
	}
	return awards
}

func requireOpenServiceRefused(t *testing.T, response httpedge.Response) {
	t.Helper()
	if response.HTTPStatus != http.StatusConflict || petgiftNumber(t, response.Body["error_code"]) != 35028 {
		t.Fatalf("want 409/35028, got %d %#v", response.HTTPStatus, response.Body)
	}
}
