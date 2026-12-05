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
	"gxb.local/backend/v2/internal/adapters/postgres/characterbirth"
	"gxb.local/backend/v2/internal/adapters/postgres/characterstore"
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
	appeventszhuge "gxb.local/backend/v2/internal/application/events/zhuge"
	appgen "gxb.local/backend/v2/internal/application/generation"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/application/operator"
	"gxb.local/backend/v2/internal/content/builtin"
	d "gxb.local/backend/v2/internal/domain/events/zhuge"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/domain/modes"
	"gxb.local/backend/v2/internal/foundation/clock"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/tx"
	heroproj "gxb.local/backend/v2/internal/projection/hero"
	"gxb.local/backend/v2/internal/protocol/httpedge"
	"gxb.local/backend/v2/internal/protocol/replyconformance"
)

// zhugeNativeServer is a server no other native schedules activity 1109 on.
const zhugeNativeServer identity.LogicalServerID = 2

type zhugeNativeFixture struct {
	modules  appevents.Modules
	service  appeventszhuge.Service
	claims   appevents.ClaimService
	zhuge    stockruntime.ZhugeDispatcher
	reward   stockruntime.ActivityRewardDispatcher
	activity stockruntime.ActivityDispatcher
}

// zhugeNativeDependencies builds the production constructors: the same child
// feeds the module list, MID 229 details, the MID 231 arm and the MIDs.
func zhugeNativeDependencies(t *testing.T, p *pg.Pool) (appeventszhuge.Service, appevents.ClaimService, appevents.Modules) {
	t.Helper()
	content := contentstore.Store{Queryer: p}
	values := i5store.Store{Queryer: p}
	runner := tx.Runner{DB: p}
	receipts := kernelstore.Store{}
	i5svc := compositeI5(p)
	service := appeventszhuge.Service{
		Timed: appgen.TimedRunner{Binder: appgen.Binder{Time: pg.AuthoritativeTime{Queryer: p}}, Runner: runner},
		Fresh: p, Store: eventstore.Store{}, Events: eventstore.Store{}, Content: content,
		Fence: values, Players: i4store.PlayerRootLocker{},
		Costs: appi5.MaterialCostDebiter{Store: values, Content: content}, Grants: i5svc,
		Receipts: receipts, ReceiptRead: kernelstore.Reader{Queryer: p},
		Roster: characterstore.Store{Queryer: p}, Stacks: values, Privileges: privilegeProvider(p), Levels: i4store.PlayerDirectoryReader{},
		Facts: eventstore.Store{}, Spends: values, Gains: values,
	}
	modules, err := appevents.NewModules(append(appevents.CoreModules(), appeventszhuge.Module(eventstore.Store{}, content, appeventszhuge.Service{}, appeventszhuge.NotebookReads{Facts: eventstore.Store{}, Spends: values, Gains: values}))...)
	if err != nil {
		t.Fatal(err)
	}
	heroDB := characterstore.Store{Queryer: p}
	heroSvc := apphero.Service{AcquisitionStore: heroDB, Acquisition: content,
		CollectionAdmission: apphero.CatalogCollectionAdmission{Content: content},
		FreshFacets:         characterbirth.FreshHeroFacets(), Content: content, Progression: content,
		ProgressionStore: heroDB, Economy: appi5.HeroProgressionDebiter{Store: values, Content: content}}
	service.Heroes = heroSvc
	service.HeroWire = heroproj.StockAwardHero
	service.Fragments = content
	service.Directory = i4store.PlayerDirectoryReader{Queryer: p}
	claims := appevents.ClaimService{
		Runner: runner, Store: eventstore.Store{}, Fence: values, Players: i4store.PlayerRootLocker{},
		Levels: i4store.PlayerDirectoryReader{}, Content: content,
		Minigames:   map[int64]appevents.MinigameClaim{appeventszhuge.ActivityID: service},
		Modules:     modules,
		ChoiceGrant: appevents.ChoiceGrant{HeroContent: content, Heroes: heroSvc, Fragments: content, Grants: i5svc, HeroWire: heroproj.StockAwardHero},
	}
	return service, claims, modules
}

func zhugeNativeFixtureFor(t *testing.T, p *pg.Pool, a identity.ActorContext, service appeventszhuge.Service, claims appevents.ClaimService, modules appevents.Modules) zhugeNativeFixture {
	t.Helper()
	claims.Modules = modules
	registrations := appevents.ActivityRegistrations(eventstore.Store{}, p, nil, modules, []int64{appeventszhuge.ActivityID})
	registry, err := activitydirectory.NewRegistry(registrations, nil)
	if err != nil {
		t.Fatal(err)
	}
	runtime := activitydirectory.Runtime{Directory: activitydirectory.Directory{Registry: registry}, Time: pg.AuthoritativeTime{Queryer: p}}
	authority := playtestAuthority{a}
	return zhugeNativeFixture{
		modules: modules, service: service, claims: claims,
		zhuge:    stockruntime.ZhugeDispatcher{Authority: authority, Service: service},
		reward:   stockruntime.ActivityRewardDispatcher{Authority: authority, Service: claims},
		activity: stockruntime.ActivityDispatcher{Authority: authority, Service: runtime, Reads: tx.Runner{DB: p}, Levels: i4store.PlayerDirectoryReader{}},
	}
}

// zhugeNativeCommands is the events operator surface with the 1109 module
// built, as the composition root builds it (the deploy guard needs the owner).
func zhugeNativeCommands(t *testing.T, p *pg.Pool, modules appevents.Modules) appevents.Commands {
	t.Helper()
	hooks, err := appevents.NewHookRegistry()
	if err != nil {
		t.Fatal(err)
	}
	return appevents.Commands{Store: eventstore.Store{}, Coverage: eventsCoverage{}, Gifts: eventstore.ContentGifts{}, Catalogue: eventstore.ContentCatalogue{}, Hooks: hooks, DisplayUnsafe: appevents.DisplayUnsafeActivities{}, Modules: modules}
}

func deployZhugeDefinition(t *testing.T, p *pg.Pool, modules appevents.Modules) {
	t.Helper()
	raw, err := os.ReadFile("../../../internal/content/events/definitions/1109.json")
	if err != nil {
		t.Fatal(err)
	}
	bus := operator.Bus{Runner: tx.Runner{DB: p}, Clock: clock.System{}, Store: operatorstore.Store{}, Handlers: zhugeNativeCommands(t, p, modules).Handlers()}
	key, _ := ids.NewUUID()
	command, err := operator.NewCommand("events.definition.deploy", operator.Envelope{Principal: "root", Role: operator.RoleRoot, Scope: "global", Reason: "i11a event zhuge native", SemanticKey: key.String()}, json.RawMessage(raw))
	if err != nil {
		t.Fatal(err)
	}
	outcome, err := bus.Execute(ctx, command)
	if err != nil {
		t.Fatal(err)
	}
	if outcome.State != operator.StateApplied {
		t.Fatalf("deploy 1109: %s %s", outcome.State, outcome.Result)
	}
	latest, err := (eventstore.Store{}).LatestDefinitionTx(ctx, p, appeventszhuge.ActivityID)
	if err != nil {
		t.Fatal(err)
	}
	if latest == nil || latest.Body.Archetype != "MINIGAME" {
		t.Fatalf("latest 1109 definition = %+v, want the shipped MINIGAME revision", latest)
	}
}

func zhugeNativeOccurrence(t *testing.T, p *pg.Pool, server identity.LogicalServerID, modules appevents.Modules) int64 {
	t.Helper()
	deployZhugeDefinition(t, p, modules)
	payload, _ := json.Marshal(map[string]any{"activity_id": int64(appeventszhuge.ActivityID), "logical_server_ids": []int64{int64(server)}, "duration": "permanent", "start": time.Now().UTC().Add(-time.Hour).Format(time.RFC3339)})
	key, _ := ids.NewUUID()
	command, err := operator.NewCommand("events.schedule", operator.Envelope{Principal: "root", Role: operator.RoleRoot, Scope: "global", Reason: "i11a event zhuge native", SemanticKey: key.String()}, json.RawMessage(payload))
	if err != nil {
		t.Fatal(err)
	}
	bus := operator.Bus{Runner: tx.Runner{DB: p}, Clock: clock.System{}, Store: operatorstore.Store{}, Handlers: zhugeNativeCommands(t, p, modules).Handlers()}
	outcome, err := bus.Execute(ctx, command)
	if err != nil {
		t.Fatal(err)
	}
	if outcome.State != operator.StateApplied && !strings.Contains(string(outcome.Result), appevents.CodeOverlap) {
		t.Fatalf("schedule 1109: %s %s", outcome.State, outcome.Result)
	}
	var occurrence int64
	if err := p.Raw().QueryRow(ctx, "SELECT id FROM event_occurrences WHERE logical_server_id=$1 AND activity_id=$2 AND settled_at IS NULL ORDER BY id DESC LIMIT 1", int64(server), int64(appeventszhuge.ActivityID)).Scan(&occurrence); err != nil {
		t.Fatal(err)
	}
	return occurrence
}

func zhugeNativeLevel(t *testing.T, p *pg.Pool, a identity.ActorContext) {
	t.Helper()
	exec(t, p, "UPDATE player_directory_profiles SET lev=60 WHERE player_id=$1", int64(a.PlayerID))
	exec(t, p, "UPDATE player_progression SET level=60 WHERE player_id=$1", int64(a.PlayerID))
}

// zhugeActiveBundle installs the builtin bundle and makes it the active
// content revision: the L3 shop overlay changes the 1109 catalogue, and the
// deployed template activation predates it.
func zhugeActiveBundle(t *testing.T, p *pg.Pool) string {
	t.Helper()
	revision := installed(t, p)
	exec(t, p, `UPDATE gxb_content_activation SET revision_id=$1, activation_version=activation_version+1, activated_at=clock_timestamp() WHERE slot='content'`, revision)
	return revision
}

func zhugeCatalog(t *testing.T) d.Catalog {
	t.Helper()
	loaded, err := builtin.Load()
	if err != nil {
		t.Fatal(err)
	}
	return loaded.EventZhuge.Catalog
}

func setZhugeState(t *testing.T, p *pg.Pool, a identity.ActorContext, occurrence int64, apply func(*d.State)) {
	t.Helper()
	catalog := zhugeCatalog(t)
	now := time.Now().UTC()
	initial, err := d.Initial(catalog, modes.Day(now))
	if err != nil {
		t.Fatal(err)
	}
	transaction, err := p.Begin(ctx, tx.Options{Isolation: tx.Serializable})
	if err != nil {
		t.Fatal(err)
	}
	defer transaction.Rollback(ctx)
	store := eventstore.Store{}
	state, _, err := store.LockZhugeStateTx(ctx, transaction, a.PlayerID, occurrence, initial, now)
	if err != nil {
		t.Fatal(err)
	}
	apply(&state)
	if err := store.SaveZhugeStateTx(ctx, transaction, a.PlayerID, occurrence, state, state.Base.LeastUseCost, now); err != nil {
		t.Fatal(err)
	}
	if err := transaction.Commit(ctx); err != nil {
		t.Fatal(err)
	}
}

func grantZhugeStack(t *testing.T, p *pg.Pool, a identity.ActorContext, itemID, quantity int64) {
	t.Helper()
	exec(t, p, "INSERT INTO player_item_stacks(player_id,item_id,quantity,state_version,acquired_at,updated_at)VALUES($1,$2,$3,1,clock_timestamp(),clock_timestamp()) ON CONFLICT(player_id,item_id)DO UPDATE SET quantity=excluded.quantity,state_version=player_item_stacks.state_version+1,updated_at=excluded.updated_at", int64(a.PlayerID), itemID, quantity)
}

func grantZhugeCrystal(t *testing.T, p *pg.Pool, a identity.ActorContext, amount int64) {
	t.Helper()
	exec(t, p, "INSERT INTO player_currency_balances(player_id,resource_key,amount,state_version,updated_at)VALUES($1,'crystal',$2,1,clock_timestamp()) ON CONFLICT(player_id,resource_key)DO UPDATE SET amount=excluded.amount,state_version=player_currency_balances.state_version+1,updated_at=excluded.updated_at", int64(a.PlayerID), amount)
}

func zhugeDetailsRow(t *testing.T, fixture zhugeNativeFixture, a identity.ActorContext) map[string]any {
	t.Helper()
	response := fixture.activity.Dispatch(ctx, playtestRequest(a, 229, map[string]any{}))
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
		if row["table_id"] != int64(appeventszhuge.ActivityID) {
			continue
		}
		details, ok := row["details"].(map[string]any)
		if !ok {
			t.Fatalf("229 details of 1109 = %#v", row["details"])
		}
		return details
	}
	t.Fatalf("229 does not list activity 1109: %#v", response.Body)
	return nil
}

func requireZhugeReply(t *testing.T, mid uint16, response httpedge.Response) map[string]any {
	t.Helper()
	if response.HTTPStatus != http.StatusOK {
		t.Fatalf("MID %d: %d %#v cause=%v", mid, response.HTTPStatus, response.Body, response.Cause)
	}
	replyconformance.Check(t, mid, response.Body)
	return response.Body
}

func requireZhugeRefused(t *testing.T, response httpedge.Response) {
	t.Helper()
	if response.HTTPStatus != http.StatusConflict {
		t.Fatalf("want 409 refusal, got %d %#v", response.HTTPStatus, response.Body)
	}
}

func zhugeBase(body map[string]any) map[string]any {
	return body["base_info"].(map[string]any)
}

// zhugePoints returns the wire points array; element 0 is point index 1.
func zhugePoints(body map[string]any) []any {
	return body["map_info"].(map[string]any)["points"].([]any)
}

func zhugePoint(body map[string]any, index int64) map[string]any {
	return zhugePoints(body)[index-1].(map[string]any)
}

func zhugeSafeDialog(catalog d.Catalog, id int64, seen map[int64]bool) bool {
	if seen[id] {
		return true
	}
	seen[id] = true
	dialog, present := catalog.Dialog(id)
	if !present {
		return false
	}
	if dialog.ResultType == 0 {
		for _, next := range dialog.Next {
			if next == -1 {
				continue
			}
			if !zhugeSafeDialog(catalog, next, seen) {
				return false
			}
		}
		return true
	}
	return dialog.ResultType != 1 && dialog.ResultType != 2 && dialog.ResultType != 5 && dialog.ResultType != 7
}

func zhugeSafeEvent(catalog d.Catalog, eventID int64) bool {
	event, present := catalog.MazeEvent(eventID)
	if !present {
		return false
	}
	for _, dialogID := range event.Dialogs {
		if !zhugeSafeDialog(catalog, dialogID, map[int64]bool{}) {
			return false
		}
	}
	return true
}

func zhugeEventCell(t *testing.T, state d.State, catalog d.Catalog) (int64, int64) {
	t.Helper()
	for index := int64(1); index <= d.PageCells; index++ {
		// The first page is the only reachable page before any area passes:
		// Move refuses an index outside the current page (transitions.go:417).
		point := state.Map.Points[index]
		if point.EventID == 0 || point.IsPassed != 0 {
			continue
		}
		if !zhugeSafeEvent(catalog, point.EventID) {
			continue
		}
		return index, point.EventID
	}
	return 0, 0
}

// zhugeVisibilityRow returns the 1109 row of a MID 229 list or the MID 234
// single row.
func zhugeVisibilityRow(t *testing.T, mid uint16, body map[string]any) map[string]any {
	t.Helper()
	if mid == 234 {
		if body["table_id"] != int64(appeventszhuge.ActivityID) {
			t.Fatalf("MID 234 row = %#v", body)
		}
		return body
	}
	rows, ok := body["list"].([]any)
	if !ok {
		t.Fatalf("MID 229 list = %#v", body["list"])
	}
	for _, raw := range rows {
		row, ok := raw.(map[string]any)
		if !ok || row["table_id"] != int64(appeventszhuge.ActivityID) {
			continue
		}
		return row
	}
	t.Fatalf("MID 229 does not carry activity 1109: %#v", body)
	return nil
}

// zhugeStoredState reads the progress row directly. The wire now hides an
// unrevealed object (event_id 0), so a native that must pick an event area
// reads the server state instead of the client-visible reply; the reply is
// still the thing under test for visibility and moves.
func zhugeStoredState(t *testing.T, p *pg.Pool, a identity.ActorContext, occurrence int64) d.State {
	t.Helper()
	state, _, found, err := (eventstore.Store{}).ReadZhugeStateTx(ctx, p, a.PlayerID, occurrence)
	if err != nil || !found {
		t.Fatalf("stored zhuge state: found=%v err=%v", found, err)
	}
	return state
}

// TestEventZhugeLobbyVisibilityNative pins every MID 229/234 value the stock
// lobby reads before the player taps the icon: MainSceneTopWindow.lua:310-320
// (activity.lua row 1109 is_show 0) calls Activities.lua:1338
// isZhugeActivityShow, which needs isActivityOpen (Activities.lua:1379: a row
// with table_id 1109 and is_open 1) and details.base_info.is_passed
// (Activities.lua:1340), and getActEndTime reads end_time (MainSceneTopWindow
// :3167). The client's own level_req 10 gate hides a fresh player's icon; the
// server lists the row for every level.
func TestEventZhugeLobbyVisibilityNative(t *testing.T) {
	p := pool(t)
	zhugeActiveBundle(t, p)
	service, claims, modules := zhugeNativeDependencies(t, p)
	zhugeNativeOccurrence(t, p, zhugeNativeServer, modules)

	cases := []struct {
		name  string
		level func(*testing.T, *pg.Pool, identity.ActorContext)
	}{
		{"fresh player", func(*testing.T, *pg.Pool, identity.ActorContext) {}},
		{"level 60 player", zhugeNativeLevel},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			a := bornActorOn(t, p, zhugeNativeServer)
			testCase.level(t, p, a)
			fixture := zhugeNativeFixtureFor(t, p, a, service, claims, modules)
			for _, mid := range []uint16{229, 234} {
				params := map[string]any{}
				if mid == 234 {
					params["activity_id"] = int64(appeventszhuge.ActivityID)
				}
				response := fixture.activity.Dispatch(ctx, playtestRequest(a, mid, params))
				if response.HTTPStatus != http.StatusOK {
					t.Fatalf("MID %d: %d %#v cause=%v", mid, response.HTTPStatus, response.Body, response.Cause)
				}
				replyconformance.Check(t, mid, response.Body)
				row := zhugeVisibilityRow(t, mid, response.Body)
				wire, err := json.Marshal(row)
				if err != nil {
					t.Fatal(err)
				}
				t.Logf("MID %d 1109 row: %s", mid, wire)
				if row["table_id"] != int64(appeventszhuge.ActivityID) || row["is_open"] != int64(1) {
					t.Fatalf("MID %d row = %s, want table_id 1109 and is_open 1", mid, wire)
				}
				if row["days"] != int64(9) {
					t.Fatalf("MID %d days = %#v, want the activity.lua row's 9", mid, row["days"])
				}
				start, startOK := row["start_time"].(int64)
				end, endOK := row["end_time"].(int64)
				now := time.Now().UTC().Unix()
				if !startOK || !endOK || start > now || end <= now {
					t.Fatalf("MID %d start/end = %#v/%#v, want a window around %d", mid, row["start_time"], row["end_time"], now)
				}
				details, ok := row["details"].(map[string]any)
				if !ok {
					t.Fatalf("MID %d details = %#v", mid, row["details"])
				}
				base, ok := details["base_info"].(map[string]any)
				if !ok {
					t.Fatalf("MID %d details.base_info missing; Activities.lua:1340 indexes it", mid)
				}
				if _, present := base["is_passed"]; !present {
					t.Fatalf("MID %d details.base_info.is_passed missing; Activities.lua:1340 reads it", mid)
				}
				if _, present := details["awards"]; !present {
					t.Fatalf("MID %d details.awards missing", mid)
				}
			}
		})
	}
}

func TestEventZhugeL2Natives(t *testing.T) {
	p := pool(t)
	zhugeActiveBundle(t, p)
	service, claims, modules := zhugeNativeDependencies(t, p)
	occurrence := zhugeNativeOccurrence(t, p, zhugeNativeServer, modules)

	t.Run("box draw grants the bamboo dot overlay", func(t *testing.T) {
		a := bornActorOn(t, p, zhugeNativeServer)
		zhugeNativeLevel(t, p, a)
		fixture := zhugeNativeFixtureFor(t, p, a, service, claims, modules)
		grantZhugeStack(t, p, a, d.NotebookItem, 1000)
		found := false
		for attempt := 0; attempt < 120 && !found; attempt++ {
			body := requireZhugeReply(t, 2188, fixture.zhuge.Dispatch(ctx, playtestRequest(a, 2188, map[string]any{"summon_type": int64(26), "summon_index": int64(1)})))
			for _, raw := range body["awards"].([]any) {
				row := raw.(map[string]any)
				if row["table_id"] != int64(60001129) {
					continue
				}
				if row["item_num"] != int64(3) {
					t.Fatalf("bamboo dot row = %#v", row)
				}
				found = true
			}
		}
		if !found {
			t.Fatal("120 box draws never granted the section 7 bamboo dot row")
		}
		if got := stackQuantity(t, p, a.PlayerID, 60001129); got < 3 {
			t.Fatalf("bamboo dot stack = %d, want at least 3", got)
		}
	})

	t.Run("a replayed box draw grants once", func(t *testing.T) {
		a := bornActorOn(t, p, zhugeNativeServer)
		zhugeNativeLevel(t, p, a)
		fixture := zhugeNativeFixtureFor(t, p, a, service, claims, modules)
		grantZhugeStack(t, p, a, d.NotebookItem, 10)
		original := op()
		first := requireZhugeReply(t, 2188, fixture.zhuge.Dispatch(ctx, playtestRequestOp(a, 2188, map[string]any{"summon_type": int64(26), "summon_index": int64(1)}, original)))
		replay := requireZhugeReply(t, 2188, fixture.zhuge.Dispatch(ctx, playtestRequestOp(a, 2188, map[string]any{"summon_type": int64(26), "summon_index": int64(1)}, original)))
		firstWire, _ := json.Marshal(first)
		replayWire, _ := json.Marshal(replay)
		if string(firstWire) != string(replayWire) {
			t.Fatalf("replay reply %s, want %s", replayWire, firstWire)
		}
		if got := stackQuantity(t, p, a.PlayerID, d.NotebookItem); got != 9 {
			t.Fatalf("box material after the replay = %d, want 9", got)
		}
	})

	t.Run("white-II box needs a three-star KongMing", func(t *testing.T) {
		a := bornActorOn(t, p, zhugeNativeServer)
		zhugeNativeLevel(t, p, a)
		fixture := zhugeNativeFixtureFor(t, p, a, service, claims, modules)
		grantZhugeStack(t, p, a, d.NotebookItem, 10)
		requireZhugeRefused(t, fixture.zhuge.Dispatch(ctx, playtestRequest(a, 2188, map[string]any{"summon_type": int64(32), "summon_index": int64(1)})))
		if got := stackQuantity(t, p, a.PlayerID, d.NotebookItem); got != 10 {
			t.Fatalf("a refused box charged %d material", 10-got)
		}
	})

	t.Run("exchange pays azure shards and enforces its condition", func(t *testing.T) {
		a := bornActorOn(t, p, zhugeNativeServer)
		zhugeNativeLevel(t, p, a)
		fixture := zhugeNativeFixtureFor(t, p, a, service, claims, modules)
		grantZhugeStack(t, p, a, 50001391, 100)
		requireZhugeRefused(t, fixture.zhuge.Dispatch(ctx, playtestRequest(a, 2199, map[string]any{"id": int64(1)})))
		body := requireZhugeReply(t, 2199, fixture.zhuge.Dispatch(ctx, playtestRequest(a, 2199, map[string]any{"id": int64(26)})))
		awards := body["awards"].([]any)
		if len(awards) != 1 || awards[0].(map[string]any)["table_id"] != int64(50002008) {
			t.Fatalf("exchange awards = %#v", awards)
		}
		if got := stackQuantity(t, p, a.PlayerID, 50001391); got != 97 {
			t.Fatalf("azure shards after the exchange = %d, want 97", got)
		}
		if got := stackQuantity(t, p, a.PlayerID, 50002008); got != 1 {
			t.Fatalf("exchange item = %d, want 1", got)
		}
		requireZhugeRefused(t, fixture.zhuge.Dispatch(ctx, playtestRequest(a, 2199, map[string]any{"id": int64(26)})))
		if got := stackQuantity(t, p, a.PlayerID, 50001391); got != 97 {
			t.Fatalf("a refused exchange charged %d shards", 97-got)
		}
	})

	t.Run("row 30 exchanges three azure shards for ten bamboo dots", func(t *testing.T) {
		a := bornActorOn(t, p, zhugeNativeServer)
		zhugeNativeLevel(t, p, a)
		fixture := zhugeNativeFixtureFor(t, p, a, service, claims, modules)
		grantZhugeStack(t, p, a, 50001391, 6)
		body := requireZhugeReply(t, 2199, fixture.zhuge.Dispatch(ctx, playtestRequest(a, 2199, map[string]any{"id": int64(30)})))
		awards := body["awards"].([]any)
		if len(awards) != 1 {
			t.Fatalf("row 30 awards = %#v", awards)
		}
		row := awards[0].(map[string]any)
		if row["table_id"] != int64(60001129) || row["item_num"] != int64(10) {
			t.Fatalf("row 30 award = %#v", row)
		}
		if got := stackQuantity(t, p, a.PlayerID, 50001391); got != 3 {
			t.Fatalf("azure shards after row 30 = %d, want 3", got)
		}
		if got := stackQuantity(t, p, a.PlayerID, 60001129); got != 10 {
			t.Fatalf("bamboo dots after row 30 = %d, want 10", got)
		}
		second := requireZhugeReply(t, 2199, fixture.zhuge.Dispatch(ctx, playtestRequest(a, 2199, map[string]any{"id": int64(30)})))
		if len(second["awards"].([]any)) != 1 {
			t.Fatalf("row 30 is unlimited but the second buy = %#v", second["awards"])
		}
		if got := stackQuantity(t, p, a.PlayerID, 50001391); got != 0 {
			t.Fatalf("azure shards after the second row 30 buy = %d, want 0", got)
		}
		requireZhugeRefused(t, fixture.zhuge.Dispatch(ctx, playtestRequest(a, 2199, map[string]any{"id": int64(30)})))
	})

	t.Run("boss damage clamps and the first clear pays", func(t *testing.T) {
		a := bornActorOn(t, p, zhugeNativeServer)
		zhugeNativeLevel(t, p, a)
		fixture := zhugeNativeFixtureFor(t, p, a, service, claims, modules)
		grantZhugeStack(t, p, a, 50001391, 4)
		first := requireZhugeReply(t, 2193, fixture.zhuge.Dispatch(ctx, playtestRequest(a, 2193, map[string]any{"damage": int64(3000000)})))
		boss := first["boss_info"].(map[string]any)
		if boss["cur_damage"] != int64(2000000) || boss["free_times"] != int64(0) {
			t.Fatalf("first boss hit = %#v", boss)
		}
		current := first
		for hit := 0; hit < 4; hit++ {
			current = requireZhugeReply(t, 2193, fixture.zhuge.Dispatch(ctx, playtestRequest(a, 2193, map[string]any{"damage": int64(9000000)})))
		}
		boss = current["boss_info"].(map[string]any)
		if boss["cur_damage"] != int64(10000000) || boss["is_passed"] != int64(1) {
			t.Fatalf("boss after five hits = %#v", boss)
		}
		if got := stackQuantity(t, p, a.PlayerID, 50000000); got != 1 {
			t.Fatalf("first clear award = %d, want 1", got)
		}
		requireZhugeRefused(t, fixture.zhuge.Dispatch(ctx, playtestRequest(a, 2193, map[string]any{"damage": int64(1)})))
	})

	t.Run("a paid boss hit without a shard refuses", func(t *testing.T) {
		a := bornActorOn(t, p, zhugeNativeServer)
		zhugeNativeLevel(t, p, a)
		fixture := zhugeNativeFixtureFor(t, p, a, service, claims, modules)
		requireZhugeReply(t, 2193, fixture.zhuge.Dispatch(ctx, playtestRequest(a, 2193, map[string]any{"damage": int64(1000)})))
		response := fixture.zhuge.Dispatch(ctx, playtestRequest(a, 2193, map[string]any{"damage": int64(1000)}))
		if response.HTTPStatus != http.StatusConflict {
			t.Fatalf("paid hit without a shard = %d %#v", response.HTTPStatus, response.Body)
		}
	})

	t.Run("notebook task win pays the white cube", func(t *testing.T) {
		a := bornActorOn(t, p, zhugeNativeServer)
		zhugeNativeLevel(t, p, a)
		fixture := zhugeNativeFixtureFor(t, p, a, service, claims, modules)
		setZhugeState(t, p, a, occurrence, func(state *d.State) {
			state.Note = d.NoteInfo{BlackTask: 1, WhiteTask: 19, CurSelect: 19}
		})
		body := requireZhugeReply(t, 2186, fixture.zhuge.Dispatch(ctx, playtestRequest(a, 2186, map[string]any{"is_win": int64(1)})))
		note := body["note_info"].(map[string]any)
		if note["cur_select"] != int64(0) {
			t.Fatalf("note_info after the win = %#v", note)
		}
		awards := body["awards"].([]any)
		if len(awards) != 1 || awards[0].(map[string]any)["table_id"] != int64(50001389) {
			t.Fatalf("note awards = %#v", awards)
		}
		if got := stackQuantity(t, p, a.PlayerID, 50001389); got != 1 {
			t.Fatalf("white cube = %d, want 1", got)
		}
		requireZhugeRefused(t, fixture.zhuge.Dispatch(ctx, playtestRequest(a, 2186, map[string]any{"is_win": int64(1)})))
	})

	t.Run("sweep draws ten bundles and spends the skin cost", func(t *testing.T) {
		a := bornActorOn(t, p, zhugeNativeServer)
		zhugeNativeLevel(t, p, a)
		fixture := zhugeNativeFixtureFor(t, p, a, service, claims, modules)
		requireZhugeRefused(t, fixture.zhuge.Dispatch(ctx, playtestRequest(a, 2178, map[string]any{})))
		setZhugeState(t, p, a, occurrence, func(state *d.State) {
			state.Base.IsPassed = 1
			state.Base.LeastUseCost = 25
			state.Base.SkinLeastUseCost = 25
			state.Base.SweepEnergy = 30
		})
		body := requireZhugeReply(t, 2178, fixture.zhuge.Dispatch(ctx, playtestRequest(a, 2178, map[string]any{})))
		bundles := body["result_awards"].([]any)
		if len(bundles) != int(d.SweepDraws) {
			t.Fatalf("sweep bundles = %d, want %d", len(bundles), d.SweepDraws)
		}
		base := zhugeBase(body)
		if base["sweep_energy"] != int64(5) {
			t.Fatalf("sweep energy = %#v, want 5", base["sweep_energy"])
		}
		first := bundles[0].([]any)[0].([]any)[0].(map[string]any)
		if first["table_id"].(int64) <= 0 || first["item_num"].(int64) <= 0 {
			t.Fatalf("first sweep row = %#v", first)
		}
	})

	t.Run("shop buy spends crystal and caps the bag", func(t *testing.T) {
		a := bornActorOn(t, p, zhugeNativeServer)
		zhugeNativeLevel(t, p, a)
		fixture := zhugeNativeFixtureFor(t, p, a, service, claims, modules)
		body := requireZhugeReply(t, 2191, fixture.zhuge.Dispatch(ctx, playtestRequest(a, 2191, map[string]any{"item_ids": "50001384"})))
		if body["cur_shop_num"] != int64(1) {
			t.Fatalf("shop bag after one buy = %#v", body["cur_shop_num"])
		}
		if got := currencyAmount(t, p, a, "crystal"); got != 950 {
			t.Fatalf("crystal after the shop buy = %d, want 950", got)
		}
		if got := stackQuantity(t, p, a.PlayerID, 50001384); got != 1 {
			t.Fatalf("shop item = %d, want 1", got)
		}
		setZhugeState(t, p, a, occurrence, func(state *d.State) {
			state.Base.CurShopNum = 10
		})
		requireZhugeRefused(t, fixture.zhuge.Dispatch(ctx, playtestRequest(a, 2191, map[string]any{"item_ids": "50001384"})))
	})

	t.Run("use item heals a roster member", func(t *testing.T) {
		a := bornActorOn(t, p, zhugeNativeServer)
		zhugeNativeLevel(t, p, a)
		fixture := zhugeNativeFixtureFor(t, p, a, service, claims, modules)
		setZhugeState(t, p, a, occurrence, func(state *d.State) {
			state.Members = []d.MemberInfo{{TableID: 10001008, InitID: 10001008, HP: 500, MaxHP: 1000, Health: 0, PartnerType: 0}}
			state.Base.CurShopNum = 1
		})
		grantZhugeStack(t, p, a, 50001384, 1)
		body := requireZhugeReply(t, 2192, fixture.zhuge.Dispatch(ctx, playtestRequest(a, 2192, map[string]any{"item_id": int64(50001384), "partner_id": int64(10001008)})))
		members := body["member_infos"].([]any)
		if len(members) != 1 || members[0].(map[string]any)["hp"] != int64(800) {
			t.Fatalf("member after the item = %#v", members)
		}
		if got := stackQuantity(t, p, a.PlayerID, 50001384); got != 0 {
			t.Fatalf("shop item after use = %d, want 0", got)
		}
		requireZhugeRefused(t, fixture.zhuge.Dispatch(ctx, playtestRequest(a, 2192, map[string]any{"item_id": int64(50001384), "partner_id": int64(10001008)})))
	})

	t.Run("adventure log returns the item log and rank", func(t *testing.T) {
		a := bornActorOn(t, p, zhugeNativeServer)
		zhugeNativeLevel(t, p, a)
		fixture := zhugeNativeFixtureFor(t, p, a, service, claims, modules)
		requireZhugeReply(t, 2191, fixture.zhuge.Dispatch(ctx, playtestRequest(a, 2191, map[string]any{"item_ids": "50001384"})))
		other := bornActorOn(t, p, zhugeNativeServer)
		setZhugeState(t, p, other, occurrence, func(state *d.State) {
			state.Base.LeastUseCost = 30
			state.Base.SkinLeastUseCost = 30
		})
		body := requireZhugeReply(t, 2200, fixture.zhuge.Dispatch(ctx, playtestRequest(a, 2200, map[string]any{})))
		logs := body["item_logs"].([]any)
		if len(logs) != 1 || logs[0].(map[string]any)["item_id"] != int64(50001384) || logs[0].(map[string]any)["time"].(int64) <= 0 {
			t.Fatalf("item log = %#v", logs)
		}
		rank := body["rank_list"].([]any)
		if len(rank) == 0 {
			t.Fatal("rank_list is empty")
		}
		found := false
		for _, raw := range rank {
			row := raw.(map[string]any)
			info := row["player_info"].(map[string]any)
			if info["player_id"] == int64(other.PlayerID) && row["cost"] == int64(30) {
				found = true
			}
		}
		if !found {
			t.Fatalf("rank_list does not carry the other player: %#v", rank)
		}
	})
}

// zhugeOpenCell returns one unpassed cell other than the event cell.
func zhugeOpenCell(t *testing.T, body map[string]any, eventCell int64) int64 {
	t.Helper()
	for index, raw := range zhugePoints(body) {
		point := raw.(map[string]any)
		candidate := int64(index + 1)
		if candidate == eventCell || point["is_passed"] != int64(0) {
			continue
		}
		return candidate
	}
	return 0
}

func TestEventZhugeL1Natives(t *testing.T) {
	p := pool(t)
	revision := installed(t, p)
	service, claims, modules := zhugeNativeDependencies(t, p)
	occurrence := zhugeNativeOccurrence(t, p, zhugeNativeServer, modules)

	t.Run("details of a never-played player carry is_passed", func(t *testing.T) {
		a := bornActorOn(t, p, zhugeNativeServer)
		zhugeNativeLevel(t, p, a)
		fixture := zhugeNativeFixtureFor(t, p, a, service, claims, modules)
		details := zhugeDetailsRow(t, fixture, a)
		base := details["base_info"].(map[string]any)
		if len(base) != 21 {
			t.Fatalf("base_info has %d fields, want 21", len(base))
		}
		if base["is_passed"] != int64(0) {
			t.Fatalf("details.base_info.is_passed = %#v, want 0", base["is_passed"])
		}
		boss := details["boss_info"].(map[string]any)
		if boss["total_hp"] != int64(10000000) || boss["free_times"] != int64(1) {
			t.Fatalf("boss_info = %#v", boss)
		}
		var rows int64
		if err := p.Raw().QueryRow(ctx, "SELECT count(*) FROM player_event_zhuge_state WHERE player_id=$1 AND occurrence_id=$2", int64(a.PlayerID), occurrence).Scan(&rows); err != nil {
			t.Fatal(err)
		}
		if rows != 0 {
			t.Fatalf("the details read inserted %d progress rows", rows)
		}
	})

	t.Run("team select debits the rental price", func(t *testing.T) {
		a := bornActorOn(t, p, zhugeNativeServer)
		zhugeNativeLevel(t, p, a)
		bornHero(t, p, a, revision, 10001008, 1)
		fixture := zhugeNativeFixtureFor(t, p, a, service, claims, modules)
		body := requireZhugeReply(t, 2176, fixture.zhuge.Dispatch(ctx, playtestRequest(a, 2176, map[string]any{"partner_ids": "10001008", "rent_partner_ids": "10001002"})))
		members := body["member_infos"].([]any)
		if len(members) != 2 {
			t.Fatalf("member_infos = %d, want 2", len(members))
		}
		owned := members[0].(map[string]any)
		rented := members[1].(map[string]any)
		if owned["table_id"] != int64(10001008) || owned["partner_type"] != int64(0) || owned["hp"] != owned["max_hp"] {
			t.Fatalf("owned member = %#v", owned)
		}
		if rented["table_id"] != int64(10001002) || rented["partner_type"] != int64(1) {
			t.Fatalf("rented member = %#v", rented)
		}
		if got := zhugeBase(body)["extra_partner_num"]; got != int64(2) {
			t.Fatalf("extra_partner_num = %#v, want 2", got)
		}
		if got := currencyAmount(t, p, a, "crystal"); got != 950 {
			t.Fatalf("crystal after the rental = %d, want 950", got)
		}
	})

	t.Run("reset generates forty client-indexed points", func(t *testing.T) {
		a := bornActorOn(t, p, zhugeNativeServer)
		zhugeNativeLevel(t, p, a)
		fixture := zhugeNativeFixtureFor(t, p, a, service, claims, modules)
		body := requireZhugeReply(t, 2182, fixture.zhuge.Dispatch(ctx, playtestRequest(a, 2182, map[string]any{})))
		points := zhugePoints(body)
		if len(points) != d.BlockCount {
			t.Fatalf("wire points = %d, want %d", len(points), d.BlockCount)
		}
		first := points[0].(map[string]any)
		if first["x"] != int64(1) || first["y"] != int64(1) {
			t.Fatalf("points[1] = x%v y%v, want the map's first cell", first["x"], first["y"])
		}
		last := points[d.BlockCount-1].(map[string]any)
		if last["x"] != int64(d.MapRows) || last["y"] != int64(d.MapColumns) {
			t.Fatalf("points[40] = x%v y%v, want the map's last cell", last["x"], last["y"])
		}
		gameMap := body["map_info"].(map[string]any)["map"].([]any)
		if len(gameMap) != d.MapRows {
			t.Fatalf("map rows = %d, want %d", len(gameMap), d.MapRows)
		}
		for rowIndex, raw := range gameMap {
			row := raw.([]int64)
			if len(row) != d.MapColumns {
				t.Fatalf("map row %d columns = %d", rowIndex, len(row))
			}
		}
		base := zhugeBase(body)
		if base["block_num"] != int64(d.BlockCount) || base["cur_energy"] != int64(d.MaxEnergy) {
			t.Fatalf("base after reset = %#v", base)
		}
	})

	t.Run("a move charges point plus one stamina", func(t *testing.T) {
		a := bornActorOn(t, p, zhugeNativeServer)
		zhugeNativeLevel(t, p, a)
		bornHero(t, p, a, revision, 10001008, 1)
		fixture := zhugeNativeFixtureFor(t, p, a, service, claims, modules)
		requireZhugeReply(t, 2182, fixture.zhuge.Dispatch(ctx, playtestRequest(a, 2182, map[string]any{})))
		requireZhugeReply(t, 2176, fixture.zhuge.Dispatch(ctx, playtestRequest(a, 2176, map[string]any{"partner_ids": "10001008"})))
		state := zhugeStoredState(t, p, a, occurrence)
		var index, pointCost int64
		for candidate := int64(1); candidate <= d.PageCells; candidate++ {
			if state.Map.Points[candidate].EventID == 0 {
				index, pointCost = candidate, state.Map.Points[candidate].Point
				break
			}
		}
		if index == 0 {
			t.Fatal("the generated page has no road area")
		}
		body := requireZhugeReply(t, 2181, fixture.zhuge.Dispatch(ctx, playtestRequest(a, 2181, map[string]any{"index": index})))
		base := zhugeBase(body)
		if base["cur_energy"] != int64(d.MaxEnergy)-pointCost-1 || base["cur_cost"] != pointCost+1 {
			t.Fatalf("move cost = energy %v cost %v, want %d", base["cur_energy"], base["cur_cost"], pointCost+1)
		}
		if base["cur_point"] != index || base["free_times"] != int64(0) || base["status"] != int64(1) {
			t.Fatalf("base after the first move = %#v", base)
		}
		moved := zhugePoint(body, index)
		if moved["is_passed"] != int64(1) || moved["is_searched"] != int64(1) {
			t.Fatalf("moved point = %#v", moved)
		}
		if got := currencyAmount(t, p, a, "crystal"); got != 1000 {
			t.Fatalf("the free first move charged %d crystal", 1000-got)
		}
	})

	t.Run("a dialog pair resolves the area", func(t *testing.T) {
		a := bornActorOn(t, p, zhugeNativeServer)
		zhugeNativeLevel(t, p, a)
		bornHero(t, p, a, revision, 10001008, 1)
		fixture := zhugeNativeFixtureFor(t, p, a, service, claims, modules)
		catalog := zhugeCatalog(t)
		var cell, eventID int64
		for attempt := 0; attempt < 8 && cell == 0; attempt++ {
			requireZhugeReply(t, 2182, fixture.zhuge.Dispatch(ctx, playtestRequest(a, 2182, map[string]any{})))
			requireZhugeReply(t, 2176, fixture.zhuge.Dispatch(ctx, playtestRequest(a, 2176, map[string]any{"partner_ids": "10001008"})))
			state := zhugeStoredState(t, p, a, occurrence)
			cell, eventID = zhugeEventCell(t, state, catalog)
			if cell == 0 {
				continue
			}
			requireZhugeReply(t, 2181, fixture.zhuge.Dispatch(ctx, playtestRequest(a, 2181, map[string]any{"index": cell})))
		}
		if cell == 0 {
			t.Fatal("eight generated maps carried no safe maze event")
		}
		event, present := catalog.MazeEvent(eventID)
		if !present || len(event.Dialogs) == 0 {
			t.Fatalf("event %d has no dialogs", eventID)
		}
		current := requireZhugeReply(t, 2197, fixture.zhuge.Dispatch(ctx, playtestRequest(a, 2197, map[string]any{"index": cell, "event_id": eventID, "dialog_id": event.Dialogs[0]})))
		for step := 0; step < 12; step++ {
			point := zhugePoint(current, cell)
			if point["is_passed"] == int64(1) {
				break
			}
			dialogID := point["dialog_id"].(int64)
			dialog, present := catalog.Dialog(dialogID)
			if !present {
				t.Fatalf("dialog %d missing", dialogID)
			}
			params := map[string]any{}
			if dialog.ResultType == 8 {
				params["open_index"] = zhugeOpenCell(t, current, cell)
			}
			current = requireZhugeReply(t, 2198, fixture.zhuge.Dispatch(ctx, playtestRequest(a, 2198, map[string]any{"index": cell, "event_id": eventID, "dialog_id": dialogID, "params": params})))
		}
		if got := zhugePoint(current, cell)["is_passed"]; got != int64(1) {
			t.Fatalf("area %d is not passed after the dialog pair: %#v", cell, zhugePoint(current, cell))
		}
	})

	t.Run("energy recovery uses picnic boxes first", func(t *testing.T) {
		a := bornActorOn(t, p, zhugeNativeServer)
		zhugeNativeLevel(t, p, a)
		bornHero(t, p, a, revision, 10001008, 1)
		fixture := zhugeNativeFixtureFor(t, p, a, service, claims, modules)
		reset := requireZhugeReply(t, 2182, fixture.zhuge.Dispatch(ctx, playtestRequest(a, 2182, map[string]any{})))
		requireZhugeReply(t, 2176, fixture.zhuge.Dispatch(ctx, playtestRequest(a, 2176, map[string]any{"partner_ids": "10001008"})))
		var index, pointCost int64
		for candidate, raw := range zhugePoints(reset) {
			point := raw.(map[string]any)
			if point["point"].(int64) > 0 {
				index, pointCost = int64(candidate+1), point["point"].(int64)
				break
			}
		}
		requireZhugeReply(t, 2181, fixture.zhuge.Dispatch(ctx, playtestRequest(a, 2181, map[string]any{"index": index})))
		before := int64(d.MaxEnergy) - pointCost - 1
		grantZhugeStack(t, p, a, d.RecoverItem, 2)
		body := requireZhugeReply(t, 2196, fixture.zhuge.Dispatch(ctx, playtestRequest(a, 2196, map[string]any{"recover_type": int64(1), "num": int64(1)})))
		if body["cost_type"] != int64(0) {
			t.Fatalf("box recovery cost_type = %#v, want 0", body["cost_type"])
		}
		if got := stackQuantity(t, p, a.PlayerID, d.RecoverItem); got != 1 {
			t.Fatalf("picnic boxes after one box recovery = %d, want 1", got)
		}
		if got := currencyAmount(t, p, a, "crystal"); got != 1000 {
			t.Fatalf("box recovery charged %d crystal", 1000-got)
		}
		wantEnergy := before + d.RecoverUnits
		if wantEnergy > int64(d.MaxEnergy) {
			wantEnergy = int64(d.MaxEnergy)
		}
		if got := zhugeBase(body)["cur_energy"]; got != wantEnergy {
			t.Fatalf("box recovery energy = %#v, want %d", got, wantEnergy)
		}
		setZhugeState(t, p, a, occurrence, func(state *d.State) {
			state.Base.CurEnergy = 5
		})
		exec(t, p, "UPDATE player_item_stacks SET quantity=0 WHERE player_id=$1 AND item_id=$2", int64(a.PlayerID), d.RecoverItem)
		crystal := requireZhugeReply(t, 2196, fixture.zhuge.Dispatch(ctx, playtestRequest(a, 2196, map[string]any{"recover_type": int64(2), "num": int64(1)})))
		if crystal["cost_type"] != int64(2) {
			t.Fatalf("crystal recovery cost_type = %#v, want 2", crystal["cost_type"])
		}
		if got := currencyAmount(t, p, a, "crystal"); got != 1000-int64(d.RecoverCost) {
			t.Fatalf("crystal after the paid recovery = %d", got)
		}
		if got := zhugeBase(crystal)["cur_energy"]; got != 5+int64(d.RecoverUnits) {
			t.Fatalf("paid recovery energy = %#v", got)
		}
	})

	t.Run("skip completes the run and sets is_passed", func(t *testing.T) {
		a := bornActorOn(t, p, zhugeNativeServer)
		zhugeNativeLevel(t, p, a)
		fixture := zhugeNativeFixtureFor(t, p, a, service, claims, modules)
		grantZhugeCrystal(t, p, a, 3000)
		body := requireZhugeReply(t, 2203, fixture.zhuge.Dispatch(ctx, playtestRequest(a, 2203, map[string]any{})))
		if body["is_complete"] != int64(1) || body["is_first_complete"] != int64(1) {
			t.Fatalf("skip completion = %#v", body)
		}
		base := zhugeBase(body)
		if base["is_passed"] != int64(1) || base["pass_count"] != int64(d.BlockCount) || base["cur_energy"] != int64(0) {
			t.Fatalf("base after skip = %#v", base)
		}
		if got := currencyAmount(t, p, a, "crystal"); got != 3000-int64(d.SkipCrystal) {
			t.Fatalf("crystal after skip = %d", got)
		}
	})

	t.Run("notebook claim pays once per day", func(t *testing.T) {
		a := bornActorOn(t, p, zhugeNativeServer)
		zhugeNativeLevel(t, p, a)
		fixture := zhugeNativeFixtureFor(t, p, a, service, claims, modules)
		setZhugeState(t, p, a, occurrence, func(state *d.State) {
			for index := range state.Base.Missions {
				state.Base.Missions[index] = 100000
			}
		})
		first := requireZhugeReply(t, 231, fixture.reward.Dispatch(ctx, playtestRequest(a, 231, map[string]any{"activity_id": int64(appeventszhuge.ActivityID)})))
		awards, ok := first["awards"].([]map[string]any)
		if !ok || len(awards) != 1 {
			t.Fatalf("claim awards = %#v", first["awards"])
		}
		row := awards[0]
		if row["table_id"] != int64(d.NotebookItem) || row["item_num"] != int64(d.NotebookNum) {
			t.Fatalf("claim award = %#v", row)
		}
		if got := stackQuantity(t, p, a.PlayerID, d.NotebookItem); got != int64(d.NotebookNum) {
			t.Fatalf("notebook item after the claim = %d", got)
		}
		requireZhugeRefused(t, fixture.reward.Dispatch(ctx, playtestRequest(a, 231, map[string]any{"activity_id": int64(appeventszhuge.ActivityID)})))
		if got := stackQuantity(t, p, a.PlayerID, d.NotebookItem); got != int64(d.NotebookNum) {
			t.Fatalf("a refused same-day claim granted again: %d", got)
		}
	})

	t.Run("a replayed claim grants once", func(t *testing.T) {
		a := bornActorOn(t, p, zhugeNativeServer)
		zhugeNativeLevel(t, p, a)
		fixture := zhugeNativeFixtureFor(t, p, a, service, claims, modules)
		setZhugeState(t, p, a, occurrence, func(state *d.State) {
			for index := range state.Base.Missions {
				state.Base.Missions[index] = 100000
			}
		})
		original := op()
		first := requireZhugeReply(t, 231, fixture.reward.Dispatch(ctx, playtestRequestOp(a, 231, map[string]any{"activity_id": int64(appeventszhuge.ActivityID)}, original)))
		replay := requireZhugeReply(t, 231, fixture.reward.Dispatch(ctx, playtestRequestOp(a, 231, map[string]any{"activity_id": int64(appeventszhuge.ActivityID)}, original)))
		firstWire, _ := json.Marshal(first)
		replayWire, _ := json.Marshal(replay)
		if string(firstWire) != string(replayWire) {
			t.Fatalf("replay reply %s, want %s", replayWire, firstWire)
		}
		if got := stackQuantity(t, p, a.PlayerID, d.NotebookItem); got != int64(d.NotebookNum) {
			t.Fatalf("a replayed claim granted %d, want %d", got, d.NotebookNum)
		}
	})

	t.Run("dropping the module turns 1109 off", func(t *testing.T) {
		a := bornActorOn(t, p, zhugeNativeServer)
		zhugeNativeLevel(t, p, a)
		bare, err := appevents.NewModules(appevents.CoreModules()...)
		if err != nil {
			t.Fatal(err)
		}
		if bare.Minigame(appeventszhuge.ActivityID) != nil {
			t.Fatal("the bare module list still serves 1109")
		}
		fixture := zhugeNativeFixtureFor(t, p, a, service, claims, bare)
		response := fixture.activity.Dispatch(ctx, playtestRequest(a, 229, map[string]any{}))
		if response.HTTPStatus != http.StatusOK {
			t.Fatalf("229: %d %#v", response.HTTPStatus, response.Body)
		}
		for _, raw := range response.Body["list"].([]any) {
			if raw.(map[string]any)["table_id"] == int64(appeventszhuge.ActivityID) {
				t.Fatalf("229 still lists 1109 without its module: %#v", response.Body)
			}
		}
		requireZhugeRefused(t, fixture.reward.Dispatch(ctx, playtestRequest(a, 231, map[string]any{"activity_id": int64(appeventszhuge.ActivityID)})))
	})
}

// zhugeBattleCell finds a first-page zero-cost event whose dialogs include a
// type 7 battle row; the existing safe-event helper deliberately skips those.
func zhugeBattleCell(t *testing.T, state d.State, catalog d.Catalog) (int64, int64, int64) {
	t.Helper()
	for index := int64(1); index <= d.PageCells; index++ {
		point := state.Map.Points[index]
		if point.EventID == 0 || point.IsPassed != 0 {
			continue
		}
		event, present := catalog.MazeEvent(point.EventID)
		if !present {
			continue
		}
		for _, dialogID := range event.Dialogs {
			dialog, present := catalog.Dialog(dialogID)
			if present && dialog.ResultType == 7 {
				return index, point.EventID, dialogID
			}
		}
	}
	return 0, 0, 0
}

// TestEventZhugeL3BattleNative runs 2198 type 7 through the real combat
// resolver: the reply carries the replay report string, the win/loss state
// matches the report, and a resent operation replays the stored report.
func TestEventZhugeL3BattleNative(t *testing.T) {
	p := pool(t)
	revision := zhugeActiveBundle(t, p)
	service, claims, modules := zhugeNativeDependencies(t, p)
	service.Combat = combatService(t, p)
	service.BattleCounts = libraryService(p, p)
	occurrence := zhugeNativeOccurrence(t, p, zhugeNativeServer, modules)
	a := bornActorOn(t, p, zhugeNativeServer)
	zhugeNativeLevel(t, p, a)
	bornHero(t, p, a, revision, 10001008, 10001008)
	fixture := zhugeNativeFixtureFor(t, p, a, service, claims, modules)
	catalog := zhugeCatalog(t)
	var cell, eventID, dialogID int64
	for attempt := 0; attempt < 12 && cell == 0; attempt++ {
		requireZhugeReply(t, 2182, fixture.zhuge.Dispatch(ctx, playtestRequest(a, 2182, map[string]any{})))
		requireZhugeReply(t, 2176, fixture.zhuge.Dispatch(ctx, playtestRequest(a, 2176, map[string]any{"partner_ids": "10001008"})))
		state := zhugeStoredState(t, p, a, occurrence)
		cell, eventID, dialogID = zhugeBattleCell(t, state, catalog)
		if cell == 0 {
			continue
		}
		requireZhugeReply(t, 2181, fixture.zhuge.Dispatch(ctx, playtestRequest(a, 2181, map[string]any{"index": cell})))
	}
	if cell == 0 {
		t.Fatal("twelve generated maps carried no type 7 maze event")
	}
	requireZhugeReply(t, 2197, fixture.zhuge.Dispatch(ctx, playtestRequest(a, 2197, map[string]any{"index": cell, "event_id": eventID, "dialog_id": dialogID})))
	request := playtestRequest(a, 2198, map[string]any{"index": cell, "event_id": eventID, "dialog_id": dialogID,
		"params": map[string]any{"team_str": "10001008", "pet_id": int64(0)}})
	first := requireZhugeReply(t, 2198, fixture.zhuge.Dispatch(ctx, request))
	report, ok := first["battle_report"].(string)
	if !ok || report == "" {
		t.Fatalf("battle_report = %#v", first["battle_report"])
	}
	var decoded map[string]any
	if err := json.Unmarshal([]byte(report), &decoded); err != nil {
		t.Fatalf("battle_report is not JSON: %v", err)
	}
	if _, present := decoded["fighter"]; !present {
		t.Fatalf("battle_report has no fighter map: %s", report)
	}
	base := zhugeBase(first)
	passed := zhugePoint(first, cell)["is_passed"].(int64)
	switch base["fight_fail"] {
	case int64(0):
		if passed != int64(1) {
			t.Fatalf("a won battle left the point unpassed: %#v", base)
		}
	case int64(1):
		if passed != int64(0) {
			t.Fatalf("a lost battle passed the point: %#v", base)
		}
	default:
		t.Fatalf("fight_fail = %#v", base["fight_fail"])
	}
	var count int64
	if err := p.Raw().QueryRow(ctx, `SELECT count FROM library_hero_battle_counts WHERE player_id=$1 AND partner_id=$2`, int64(a.PlayerID), int64(10001008)).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Fatalf("Girls Log battle count after the first settlement = %d, want 1", count)
	}
	second := requireZhugeReply(t, 2198, fixture.zhuge.Dispatch(ctx, request))
	if second["battle_report"] != report {
		t.Fatalf("the resent operation returned a different report")
	}
	if err := p.Raw().QueryRow(ctx, `SELECT count FROM library_hero_battle_counts WHERE player_id=$1 AND partner_id=$2`, int64(a.PlayerID), int64(10001008)).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Fatalf("a replayed operation counted the battle again: %d", count)
	}
}
