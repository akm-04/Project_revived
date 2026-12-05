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
	appeventssolarwheel "gxb.local/backend/v2/internal/application/events/solarwheel"
	appgen "gxb.local/backend/v2/internal/application/generation"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/application/operator"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/clock"
	"gxb.local/backend/v2/internal/foundation/eventsolarwheel"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/tx"
	heroproj "gxb.local/backend/v2/internal/projection/hero"
	"gxb.local/backend/v2/internal/protocol/httpedge"
)

type solarWheelFixture struct {
	child    *appeventssolarwheel.Child
	modules  appevents.Modules
	claims   appevents.ClaimService
	activity stockruntime.ActivityDispatcher
}

func solarWheelServices(t *testing.T, p *pg.Pool) solarWheelFixture {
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
	child := &appeventssolarwheel.Child{
		Store: eventstore.Store{}, Content: content, Privileges: privilegeProvider(p), Stacks: values,
		Grant: appevents.ChoiceGrant{HeroContent: content, Heroes: heroSvc, Fragments: content, Grants: i5svc,
			HeroWire: heroproj.StockAwardHero, Exchange: i5svc},
	}
	modules, err := appevents.NewModules(append(appevents.CoreModules(), appeventssolarwheel.Module(child))...)
	if err != nil {
		t.Fatal(err)
	}
	mutations := appevents.MutationRunner{
		Timed:  appgen.TimedRunner{Binder: appgen.Binder{Time: pg.AuthoritativeTime{Queryer: p}}, Runner: runner},
		Events: eventstore.Store{}, Fence: values, Players: i4store.PlayerRootLocker{},
		Receipts: receipts, ReceiptRead: kernelstore.Reader{Queryer: p}, Modules: modules,
	}
	child.Mutations = &mutations
	claims, err := appevents.NewClaimService(appevents.ClaimService{
		Runner: runner, Store: eventstore.Store{}, Fence: values, Players: i4store.PlayerRootLocker{},
		Levels: i4store.PlayerDirectoryReader{}, Content: content, Modules: modules, Mutations: mutations,
		ChoiceGrant: child.Grant,
	})
	if err != nil {
		t.Fatal(err)
	}
	registrations := appevents.ActivityRegistrations(eventstore.Store{}, p, nil, modules, []int64{eventsolarwheel.ActivityID})
	registry, err := activitydirectory.NewRegistry(registrations, nil)
	if err != nil {
		t.Fatal(err)
	}
	runtime := activitydirectory.Runtime{Directory: activitydirectory.Directory{Registry: registry}, Time: pg.AuthoritativeTime{Queryer: p}}
	return solarWheelFixture{child: child, modules: modules, claims: claims,
		activity: stockruntime.ActivityDispatcher{Service: runtime, Reads: runner, Levels: i4store.PlayerDirectoryReader{}}}
}

func solarWheelCommands(t *testing.T, p *pg.Pool) appevents.Commands {
	t.Helper()
	hooks, err := appevents.NewHookRegistry()
	if err != nil {
		t.Fatal(err)
	}
	fixture := solarWheelServices(t, p)
	return appevents.Commands{Store: eventstore.Store{}, Coverage: eventsCoverage{}, Gifts: eventstore.ContentGifts{}, Catalogue: eventstore.ContentCatalogue{}, Hooks: hooks, DisplayUnsafe: appevents.DisplayUnsafeActivities{}, Content: contentstore.Store{Queryer: p}, Modules: fixture.modules}
}

func deploySolarWheelDefinition(t *testing.T, p *pg.Pool) {
	t.Helper()
	raw, err := os.ReadFile("../../../internal/content/events/definitions/1100.json")
	if err != nil {
		t.Fatal(err)
	}
	bus := operator.Bus{Runner: tx.Runner{DB: p}, Clock: clock.System{}, Store: operatorstore.Store{}, Handlers: solarWheelCommands(t, p).Handlers()}
	key, _ := ids.NewUUID()
	command, err := operator.NewCommand("events.definition.deploy", operator.Envelope{Principal: "root", Role: operator.RoleRoot, Scope: "global", Reason: "i11a event solarwheel native", SemanticKey: key.String()}, json.RawMessage(raw))
	if err != nil {
		t.Fatal(err)
	}
	outcome, err := bus.Execute(ctx, command)
	if err != nil {
		t.Fatal(err)
	}
	if outcome.State != operator.StateApplied && !strings.Contains(string(outcome.Result), appevents.CodeRevisionExists) {
		t.Fatalf("deploy 1100: %s %s", outcome.State, outcome.Result)
	}
}

func scheduleSolarWheel(t *testing.T, p *pg.Pool, start time.Time) {
	t.Helper()
	commands := solarWheelCommands(t, p)
	bus := operator.Bus{Runner: tx.Runner{DB: p}, Clock: clock.System{}, Store: operatorstore.Store{}, Handlers: commands.Handlers()}
	payload, _ := json.Marshal(map[string]any{"activity_id": 1100, "logical_server_ids": []int64{1}, "duration": "permanent", "start": start.UTC().Format(time.RFC3339)})
	key, _ := ids.NewUUID()
	command, err := operator.NewCommand("events.schedule", operator.Envelope{Principal: "root", Role: operator.RoleRoot, Scope: "global", Reason: "i11a event solarwheel native", SemanticKey: key.String()}, json.RawMessage(payload))
	if err != nil {
		t.Fatal(err)
	}
	outcome, err := bus.Execute(ctx, command)
	if err != nil {
		t.Fatal(err)
	}
	if outcome.State != operator.StateApplied && !strings.Contains(string(outcome.Result), appevents.CodeOverlap) {
		t.Fatalf("schedule 1100: %s %s", outcome.State, outcome.Result)
	}
}

func solarWheelOccurrence(t *testing.T, p *pg.Pool, server identity.LogicalServerID) int64 {
	t.Helper()
	var id int64
	if err := p.Raw().QueryRow(ctx, "SELECT id FROM event_occurrences WHERE logical_server_id=$1 AND activity_id=1100 AND settled_at IS NULL ORDER BY id DESC LIMIT 1", int64(server)).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func grantSolarWheelItems(t *testing.T, p *pg.Pool, a identity.ActorContext, itemID, quantity int64) {
	t.Helper()
	exec(t, p, "INSERT INTO player_item_stacks(player_id,item_id,quantity,state_version,acquired_at,updated_at)VALUES($1,$2,$3,1,clock_timestamp(),clock_timestamp()) ON CONFLICT(player_id,item_id)DO UPDATE SET quantity=excluded.quantity,state_version=player_item_stacks.state_version+1,updated_at=excluded.updated_at", int64(a.PlayerID), itemID, quantity)
}

func solarWheelStack(t *testing.T, p *pg.Pool, a identity.ActorContext, itemID int64) int64 {
	t.Helper()
	var quantity int64
	if err := p.Raw().QueryRow(ctx, "SELECT COALESCE((SELECT quantity FROM player_item_stacks WHERE player_id=$1 AND item_id=$2),0)", int64(a.PlayerID), itemID).Scan(&quantity); err != nil {
		t.Fatal(err)
	}
	return quantity
}

func solarWheelAwardCount(t *testing.T, value any) int {
	t.Helper()
	switch awards := value.(type) {
	case []any:
		return len(awards)
	case []map[string]any:
		return len(awards)
	default:
		t.Fatalf("reply awards = %#v", value)
		return 0
	}
}

func solarWheelNumber(t *testing.T, value any) int64 {
	t.Helper()
	switch number := value.(type) {
	case float64:
		return int64(number)
	case int64:
		return number
	default:
		t.Fatalf("reply number = %#v", value)
		return 0
	}
}

func solarWheelReply(t *testing.T, response httpedge.Response) map[string]any {
	t.Helper()
	if response.HTTPStatus != http.StatusOK {
		t.Fatalf("expected 200, got %d %#v cause=%v", response.HTTPStatus, response.Body, response.Cause)
	}
	return response.Body
}

func TestEventSolarWheelNative(t *testing.T) {
	p := pool(t)
	installed(t, p)
	deploySolarWheelDefinition(t, p)
	scheduleSolarWheel(t, p, time.Now().UTC().Add(-time.Hour))
	a := actor(t, p)
	exec(t, p, "UPDATE player_currency_balances SET amount=5000 WHERE player_id=$1 AND resource_key='crystal'", int64(a.PlayerID))
	grantSolarWheelItems(t, p, a, eventsolarwheel.EssenceItemID, 10)
	grantSolarWheelItems(t, p, a, eventsolarwheel.TicketItemID, 2)
	fixture := solarWheelServices(t, p)
	fixture.activity.Authority = playtestAuthority{a}

	details := solarWheelReply(t, fixture.activity.Dispatch(ctx, playtestRequestOp(a, 234, map[string]any{"activity_id": eventsolarwheel.ActivityID}, op())))["details"].(map[string]any)
	if details["free_summon_times"] != int64(1) || details["normal"] != int64(0) || details["super"] != int64(0) ||
		details["score"] != int64(0) || details["lucky_star"] != int64(10) || details["exchange_times"] != "0|0|0|0|0|0|0|0" {
		t.Fatalf("details = %#v", details)
	}

	summon := stockruntime.SolarWheelDispatcher{Authority: playtestAuthority{a}, Service: fixture.child}
	freebody := solarWheelReply(t, summon.Dispatch(ctx, playtestRequestOp(a, 1555, map[string]any{"summon_type": int64(25), "summon_index": int64(1)}, op())))
	if solarWheelAwardCount(t, freebody["awards"]) != 1 {
		t.Fatalf("free summon awards = %#v", freebody["awards"])
	}
	if solarWheelNumber(t, freebody["free_summon_times"]) != 0 || solarWheelNumber(t, freebody["score"]) != 1 {
		t.Fatalf("free summon body = %#v", freebody)
	}
	if refused := summon.Dispatch(ctx, playtestRequestOp(a, 1555, map[string]any{"summon_type": int64(25), "summon_index": int64(1)}, op())); refused.HTTPStatus != http.StatusConflict {
		t.Fatalf("second free summon = %d %#v", refused.HTTPStatus, refused.Body)
	}

	if bad := summon.Dispatch(ctx, playtestRequestOp(a, 1555, map[string]any{"summon_type": int64(25), "summon_index": int64(5)}, op())); bad.HTTPStatus != http.StatusBadRequest {
		t.Fatalf("invalid summon_index=5 = %d %#v", bad.HTTPStatus, bad.Body)
	}

	fiveOp := op()
	fivebody := solarWheelReply(t, summon.Dispatch(ctx, playtestRequestOp(a, 1555, map[string]any{"summon_type": int64(25), "summon_index": int64(3)}, fiveOp)))
	if solarWheelAwardCount(t, fivebody["awards"]) != 5 {
		t.Fatalf("five summon awards = %#v", fivebody["awards"])
	}
	fiveReplay := solarWheelReply(t, summon.Dispatch(ctx, playtestRequestOp(a, 1555, map[string]any{"summon_type": int64(25), "summon_index": int64(3)}, fiveOp)))
	if fmt.Sprintf("%v", fiveReplay["awards"]) != fmt.Sprintf("%v", fivebody["awards"]) ||
		solarWheelNumber(t, fiveReplay["score"]) != solarWheelNumber(t, fivebody["score"]) {
		t.Fatalf("five summon replay mismatch: first=%#v replay=%#v", fivebody, fiveReplay)
	}
	if got := solarWheelStack(t, p, a, eventsolarwheel.TicketItemID); got != 2 {
		t.Fatalf("ticket stack before ticket summon = %d", got)
	}
	ticketbody := solarWheelReply(t, summon.Dispatch(ctx, playtestRequestOp(a, 1555, map[string]any{"summon_type": int64(25), "summon_index": int64(4)}, op())))
	if solarWheelAwardCount(t, ticketbody["awards"]) != 1 {
		t.Fatalf("ticket summon awards = %#v", ticketbody["awards"])
	}
	if got := solarWheelStack(t, p, a, eventsolarwheel.TicketItemID); got != 1 {
		t.Fatalf("ticket stack after ticket summon = %d", got)
	}

	reward := stockruntime.ActivityRewardDispatcher{Authority: playtestAuthority{a}, Service: fixture.claims}
	essenceBeforeShop := solarWheelStack(t, p, a, eventsolarwheel.EssenceItemID)
	buybody := solarWheelReply(t, reward.Dispatch(ctx, playtestRequestOp(a, 231, map[string]any{"activity_id": eventsolarwheel.ActivityID, "award_id": int64(1)}, op())))
	if solarWheelAwardCount(t, buybody["awards"]) != 1 {
		t.Fatalf("shop awards = %#v", buybody["awards"])
	}
	if solarWheelNumber(t, buybody["lucky_star"]) != essenceBeforeShop-2 {
		t.Fatalf("shop lucky_star = %#v", buybody["lucky_star"])
	}
	if refused := reward.Dispatch(ctx, playtestRequestOp(a, 231, map[string]any{"activity_id": eventsolarwheel.ActivityID, "award_id": int64(1)}, op())); refused.HTTPStatus != http.StatusConflict {
		t.Fatalf("second shop buy = %d %#v", refused.HTTPStatus, refused.Body)
	}

	occurrenceID := solarWheelOccurrence(t, p, a.LogicalServerID)
	solarWheelPurge(t, p, fixture.child, occurrenceID)
	var remaining int64
	if err := p.Raw().QueryRow(ctx, "SELECT count(*) FROM event_solarwheel_state WHERE occurrence_id=$1", occurrenceID).Scan(&remaining); err != nil {
		t.Fatal(err)
	}
	if remaining != 0 {
		t.Fatalf("purge left %d state rows", remaining)
	}
}

func solarWheelPurge(t *testing.T, p *pg.Pool, child *appeventssolarwheel.Child, occurrenceID int64) {
	t.Helper()
	exec(t, p, "UPDATE event_occurrences SET settled_at=clock_timestamp()-interval '16 days' WHERE id=$1", occurrenceID)
	transaction, err := p.Begin(ctx, tx.Options{Isolation: tx.Serializable})
	if err != nil {
		t.Fatal(err)
	}
	defer transaction.Rollback(ctx)
	if _, err := child.PurgeMinigameTx(ctx, transaction, time.Now().UTC(), 100); err != nil {
		t.Fatal(err)
	}
	if err := transaction.Commit(ctx); err != nil {
		t.Fatal(err)
	}
}
