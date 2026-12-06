//go:build postgres

package playerdisplay_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"testing"
	"time"

	pg "gxb.local/backend/v2/internal/adapters/postgres"
	"gxb.local/backend/v2/internal/adapters/postgres/characterbirth"
	"gxb.local/backend/v2/internal/adapters/postgres/characterstore"
	"gxb.local/backend/v2/internal/adapters/postgres/contentstore"
	"gxb.local/backend/v2/internal/adapters/postgres/eventstore"
	"gxb.local/backend/v2/internal/adapters/postgres/i4store"
	"gxb.local/backend/v2/internal/adapters/postgres/i5store"
	"gxb.local/backend/v2/internal/adapters/postgres/kernelstore"
	"gxb.local/backend/v2/internal/adapters/postgres/operatorstore"
	"gxb.local/backend/v2/internal/adapters/postgres/socialrecallstore"
	"gxb.local/backend/v2/internal/adapters/stockruntime"
	"gxb.local/backend/v2/internal/application/activitydirectory"
	apphero "gxb.local/backend/v2/internal/application/characterhero"
	appevents "gxb.local/backend/v2/internal/application/events"
	appeventswavee8h "gxb.local/backend/v2/internal/application/events/wavee8h"
	appgen "gxb.local/backend/v2/internal/application/generation"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/application/operator"
	"gxb.local/backend/v2/internal/application/socialrecall"
	eventscontent "gxb.local/backend/v2/internal/content/events"
	domainevents "gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/wavee8h"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/clock"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
	heroproj "gxb.local/backend/v2/internal/projection/hero"
	"gxb.local/backend/v2/internal/protocol/httpedge"
	"gxb.local/backend/v2/internal/protocol/replyconformance"
)

type waveE8HFixture struct {
	modules  appevents.Modules
	activity stockruntime.ActivityDispatcher
	reward   stockruntime.ActivityRewardDispatcher
	recall   stockruntime.WaveE8HDispatcher
}

func waveE8HServices(t *testing.T, p *pg.Pool) waveE8HFixture {
	t.Helper()
	content := contentstore.Store{Queryer: p}
	values := i5store.Store{Queryer: p}
	heroDB := characterstore.Store{Queryer: p}
	i5svc := compositeI5(p)
	heroSvc := apphero.Service{AcquisitionStore: heroDB, Acquisition: content,
		CollectionAdmission: apphero.CatalogCollectionAdmission{Content: content},
		FreshFacets:         characterbirth.FreshHeroFacets(), Content: content, Progression: content,
		ProgressionStore: heroDB, Economy: appi5.HeroProgressionDebiter{Store: values, Content: content}}
	choiceGrant := appevents.ChoiceGrant{HeroContent: content, Heroes: heroSvc, Fragments: content, Grants: i5svc,
		HeroWire: heroproj.StockAwardHero}
	child := &appeventswavee8h.Child{
		ActivityID: d.ActivityID, Claims: eventstore.Store{}, Gifts: eventstore.ContentGifts{},
		Recalls: socialrecallstore.ReturningReader{},
		Bindings: socialrecall.ReturningBinder{
			Players: i4store.PlayerRootLocker{}, Directory: i4store.PlayerDirectoryReader{}, Owner: socialrecallstore.Store{},
		},
		Names:        i4store.PlayerDirectoryReader{},
		Entitlements: appevents.Entitlements{Claims: eventstore.Store{}, Grant: choiceGrant},
	}
	modules, err := appevents.NewModules(appeventswavee8h.Module(child))
	if err != nil {
		t.Fatal(err)
	}
	mutations := appevents.MutationRunner{
		Timed:  appgen.TimedRunner{Binder: appgen.Binder{Time: pg.AuthoritativeTime{Queryer: p}}, Runner: tx.Runner{DB: p}},
		Events: eventstore.Store{}, Fence: values, Players: i4store.PlayerRootLocker{},
		Receipts: kernelstore.Store{}, ReceiptRead: kernelstore.Reader{Queryer: p}, Modules: modules,
	}
	child.Mutations = &mutations
	claims, err := appevents.NewClaimService(appevents.ClaimService{
		Runner: tx.Runner{DB: p}, Store: eventstore.Store{}, Fence: values, Players: i4store.PlayerRootLocker{},
		Levels: i4store.PlayerDirectoryReader{}, Content: content,
		Modules: modules, Mutations: mutations, ChoiceGrant: choiceGrant,
	})
	if err != nil {
		t.Fatal(err)
	}
	registrations := appevents.ActivityRegistrations(eventstore.Store{}, p, nil, modules, []int64{d.ActivityID})
	registry, err := activitydirectory.NewRegistry(registrations, nil)
	if err != nil {
		t.Fatal(err)
	}
	runtime := activitydirectory.Runtime{Directory: activitydirectory.Directory{Registry: registry}, Time: pg.AuthoritativeTime{Queryer: p}}
	return waveE8HFixture{
		modules:  modules,
		activity: stockruntime.ActivityDispatcher{Service: runtime, Reads: tx.Runner{DB: p}, Levels: i4store.PlayerDirectoryReader{}},
		reward:   stockruntime.ActivityRewardDispatcher{Service: claims},
		recall:   stockruntime.WaveE8HDispatcher{Service: child},
	}
}

func (f waveE8HFixture) forActor(a identity.ActorContext) waveE8HFixture {
	f.activity.Authority = playtestAuthority{a}
	f.reward.Authority = playtestAuthority{a}
	f.recall.Authority = playtestAuthority{a}
	return f
}

func waveE8HDetails(t *testing.T, f waveE8HFixture, a identity.ActorContext) (map[string]any, map[string]any, []any, []any) {
	t.Helper()
	body := waveE1BReply(t, f.activity.Dispatch(ctx, playtestRequestOp(a, 234, map[string]any{"activity_id": d.ActivityID}, op())))
	if violations := (replyconformance.Checker{}).Check(234, body); len(violations) != 0 {
		t.Fatalf("MID 234 reply conformance for 1178: %v", violations)
	}
	details, _ := body["details"].(map[string]any)
	if details == nil {
		t.Fatalf("MID 234 missing details: %#v", body)
	}
	base, _ := details["base_info"].(map[string]any)
	mission, _ := details["mission_info"].(map[string]any)
	if base == nil || mission == nil {
		t.Fatalf("details shape = %#v", details)
	}
	counts, ok := mission["counts"].([]any)
	if !ok {
		t.Fatalf("counts must be an array: %#v", mission["counts"])
	}
	awarded, ok := mission["is_awarded"].([]any)
	if !ok {
		t.Fatalf("is_awarded must be an array: %#v", mission["is_awarded"])
	}
	return base, mission, counts, awarded
}

// waveE8HRecallRows seeds one completed recall task the event projection reads.
func waveE8HRecallRows(t *testing.T, p *pg.Pool, caller, target identity.PlayerID, server identity.LogicalServerID, revision string, completed time.Time) {
	t.Helper()
	key, _ := ids.NewUUID()
	exec(t, p, `INSERT INTO social_recall_tasks(operation_id,caller_player_id,target_player_id,logical_server_id,content_revision,policy_version,started_at,expires_at,status,completed_at,baseline_academy_level,baseline_owned_hero_count,baseline_charge_total,state_version,updated_at) VALUES($1,$2,$3,$4,$5,'WAVE_E8H_NATIVE',$6,$7,'COMPLETED',$8,0,0,0,1,$8)`,
		key.String(), int64(caller), int64(target), int32(server), revision, completed.Add(-time.Minute), completed.Add(time.Minute), completed)
}

func waveE8HConfirm(t *testing.T, f waveE8HFixture, a identity.ActorContext, summoner identity.PlayerID, at operation.Context) httpedge.Response {
	t.Helper()
	return f.recall.Dispatch(ctx, playtestRequestOp(a, 2730, map[string]any{"recalled_player": int64(summoner)}, at))
}

// TestEventWaveE8HNative deploys and schedules 1178 through the operator
// commands production uses, proves the MID 234 projection, binds the summoner
// through MID 2730 with an exact replay, claims a recalled-friend mission
// through MID 231, and answers a post-end replay from the stored receipt.
func TestEventWaveE8HNative(t *testing.T) {
	p := pool(t)
	revision := installed(t, p)
	extensionReset(t, p, d.ActivityID)
	actor := bornActor(t, p)
	summoner := bornActorOn(t, p, actor.LogicalServerID)
	friend := bornActorOn(t, p, actor.LogicalServerID)
	f := waveE8HServices(t, p).forActor(actor)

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
	files, err := eventscontent.Definitions()
	if err != nil {
		t.Fatal(err)
	}
	var body json.RawMessage
	var days int64
	for _, file := range files {
		definition, err := domainevents.ParseDefinition(file.Body)
		if err != nil {
			t.Fatalf("%s: %v", file.Name, err)
		}
		if definition.ActivityID == d.ActivityID {
			body = json.RawMessage(file.Body)
			days = definition.DefaultDays
		}
	}
	if len(body) == 0 {
		t.Fatal("no shipped definition 1178.json")
	}
	key, _ := ids.NewUUID()
	cmd, err := operator.NewCommand("events.definition.deploy", operator.Envelope{Principal: "root", Role: operator.RoleRoot, Scope: "global", Reason: "wave e8h native", SemanticKey: key.String()}, body)
	if err != nil {
		t.Fatal(err)
	}
	outcome, err := bus.Execute(ctx, cmd)
	if err != nil || outcome.State != operator.StateApplied {
		t.Fatalf("deploy: %v %s %s", err, outcome.State, outcome.Result)
	}
	start := time.Now().UTC().Add(-time.Hour).Format(time.RFC3339)
	payload, err := json.Marshal(map[string]any{"activity_id": d.ActivityID, "logical_server_ids": []int64{int64(actor.LogicalServerID)},
		"duration": fmt.Sprintf("%dh", days*24), "start": start})
	if err != nil {
		t.Fatal(err)
	}
	skey, _ := ids.NewUUID()
	scmd, err := operator.NewCommand("events.schedule", operator.Envelope{Principal: "root", Role: operator.RoleRoot, Scope: "global", Reason: "wave e8h native", SemanticKey: skey.String()}, payload)
	if err != nil {
		t.Fatal(err)
	}
	soutcome, err := bus.Execute(ctx, scmd)
	if err != nil || soutcome.State != operator.StateApplied {
		t.Fatalf("schedule: %v %s %s", err, soutcome.State, soutcome.Result)
	}

	base, _, counts, awarded := waveE8HDetails(t, f, actor)
	if waveE8BNumber(t, base["recall_time"]) != 0 || waveE8BNumber(t, base["recalled_player"]) != 0 {
		t.Fatalf("initial base_info = %#v", base)
	}
	if len(counts) != 27 || len(awarded) != 27 {
		t.Fatalf("initial arrays = %d/%d, want 27/27", len(counts), len(awarded))
	}
	if waveE8BNumber(t, counts[17]) != 0 {
		t.Fatalf("initial mission 18 count = %#v", counts[17])
	}

	// MID 2730 records the summoner the returning player names.
	confirmOp := op()
	first := waveE8HConfirm(t, f, actor, summoner.PlayerID, confirmOp)
	if first.HTTPStatus != http.StatusOK {
		t.Fatalf("MID 2730 status=%d body=%#v", first.HTTPStatus, first.Body)
	}
	base, _, _, _ = waveE8HDetails(t, f, actor)
	if waveE8BNumber(t, base["recalled_player"]) != int64(summoner.PlayerID) || waveE8BNumber(t, base["recall_time"]) <= 0 {
		t.Fatalf("bound base_info = %#v", base)
	}
	replay := waveE8HConfirm(t, f, actor, summoner.PlayerID, confirmOp)
	if replay.HTTPStatus != http.StatusOK || !reflect.DeepEqual(replay.Body, first.Body) {
		t.Fatalf("MID 2730 exact replay status=%d body=%#v first=%#v", replay.HTTPStatus, replay.Body, first.Body)
	}

	// A completed recall where the actor is the caller feeds missions 18-20.
	moment := time.Now().UTC().Add(-2 * time.Minute)
	waveE8HRecallRows(t, p, actor.PlayerID, friend.PlayerID, actor.LogicalServerID, revision, moment)
	base, _, counts, awarded = waveE8HDetails(t, f, actor)
	if got := waveE8BNumber(t, counts[17]); got != 1 {
		t.Fatalf("mission 18 count = %d, want 1 (%#v)", got, counts[17])
	}
	if got := waveE8BNumber(t, awarded[17]); got != 0 {
		t.Fatalf("mission 18 is_awarded = %d, want 0", got)
	}

	claim := func(awardID int64, at operation.Context) httpedge.Response {
		t.Helper()
		return f.reward.Dispatch(ctx, playtestRequestOp(actor, 231, map[string]any{"activity_id": d.ActivityID, "award_id": awardID}, at))
	}
	claimOp := op()
	claimed := claim(18, claimOp)
	claimedBody := waveE1BReply(t, claimed)
	awards := waveE8AAwards(t, claimedBody["awards"])
	if _, amount := waveE8AAwardItem(t, awards, 50001011); amount != 10 {
		t.Fatalf("mission 18 awards = %#v", awards)
	}
	_, _, _, awarded = waveE8HDetails(t, f, actor)
	if got := waveE8BNumber(t, awarded[17]); got != 1 {
		t.Fatalf("mission 18 is_awarded after claim = %d", got)
	}

	// End the occurrence; the stored operation still answers both MIDs.
	ended := time.Now().UTC().Add(-time.Minute)
	exec(t, p, `UPDATE event_occurrences SET ends_at=$1, claim_until=$1 WHERE activity_id=$2 AND logical_server_id=$3`,
		ended, d.ActivityID, int64(actor.LogicalServerID))
	postEnd := claim(18, claimOp)
	if postEnd.HTTPStatus != http.StatusOK || !reflect.DeepEqual(postEnd.Body, claimed.Body) {
		t.Fatalf("post-end claim replay status=%d body=%#v", postEnd.HTTPStatus, postEnd.Body)
	}
	postEndConfirm := waveE8HConfirm(t, f, actor, summoner.PlayerID, confirmOp)
	if postEndConfirm.HTTPStatus != http.StatusOK || !reflect.DeepEqual(postEndConfirm.Body, first.Body) {
		t.Fatalf("post-end confirm replay status=%d body=%#v", postEndConfirm.HTTPStatus, postEndConfirm.Body)
	}
}
