//go:build postgres

package playerdisplay_test

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"reflect"
	"strconv"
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
	appeventslvbu "gxb.local/backend/v2/internal/application/events/lvbu"
	appgen "gxb.local/backend/v2/internal/application/generation"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/application/operator"
	"gxb.local/backend/v2/internal/content/builtin"
	domevents "gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/lvbu"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/domain/modes"
	"gxb.local/backend/v2/internal/foundation/clock"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
	"gxb.local/backend/v2/internal/projection/hero"
	"gxb.local/backend/v2/internal/protocol/httpedge"
	"gxb.local/backend/v2/internal/protocol/replyconformance"
)

type lvbuFixture struct {
	service    appeventslvbu.Service
	dispatcher stockruntime.LvbuDispatcher
	activity   stockruntime.ActivityDispatcher
}

func lvbuServices(t *testing.T, p *pg.Pool) lvbuFixture {
	t.Helper()
	content := contentstore.Store{Queryer: p}
	values := i5store.Store{Queryer: p}
	runner := tx.Runner{DB: p}
	receipts := kernelstore.Store{}
	i5svc := appi5.Service{Runner: runner, Store: values, Content: content, Privileges: privilegeProvider(p),
		Functions: appi5.PetStarterFunctionAnnouncements{}, Directory: i4store.DirectoryLevelProjection{},
		Backpack: values, Receipts: receipts, ReceiptRead: kernelstore.Reader{Queryer: p},
		RedeemSecret: []byte("i11a-event-lvbu-fixture-key-0000000")}
	heroDB := characterstore.Store{Queryer: p}
	heroSvc := apphero.Service{AcquisitionStore: heroDB, Acquisition: content,
		CollectionAdmission: apphero.CatalogCollectionAdmission{Content: content},
		FreshFacets:         characterbirth.FreshHeroFacets(), Content: content, Progression: content,
		ProgressionStore: heroDB, Economy: appi5.HeroProgressionDebiter{Store: values, Content: content}}
	service := appeventslvbu.Service{
		Timed: appgen.TimedRunner{Binder: appgen.Binder{Time: pg.AuthoritativeTime{Queryer: p}}, Runner: runner},
		Fresh: p, Store: eventstore.Store{}, Events: eventstore.Store{}, Content: content,
		Fence: values, Players: i4store.PlayerRootLocker{},
		Costs: appi5.MaterialCostDebiter{Store: values, Content: content}, Grants: i5svc,
		Receipts: receipts, ReceiptRead: kernelstore.Reader{Queryer: p},
		Heroes: heroSvc, HeroWire: hero.StockAwardHero, Fragments: content, Roster: heroDB,
		Awakenings: characterstore.RawAwakeningStore{}, Privileges: privilegeProvider(p), Stacks: values, Balances: values,
	}
	modules, err := appevents.NewModules(append(appevents.CoreModules(), appeventslvbu.Module(eventstore.Store{}, content, appi5.SettlementMail{Store: values}, &appeventslvbu.Service{}))...)
	if err != nil {
		t.Fatal(err)
	}
	registrations := appevents.ActivityRegistrations(eventstore.Store{}, p, nil, modules, []int64{1083})
	registry, err := activitydirectory.NewRegistry(registrations, nil)
	if err != nil {
		t.Fatal(err)
	}
	runtime := activitydirectory.Runtime{Directory: activitydirectory.Directory{Registry: registry}, Time: pg.AuthoritativeTime{Queryer: p}}
	return lvbuFixture{
		service:    service,
		dispatcher: stockruntime.LvbuDispatcher{Service: service},
		activity:   stockruntime.ActivityDispatcher{Service: runtime, Reads: runner, Levels: i4store.PlayerDirectoryReader{}},
	}
}

func (f lvbuFixture) forActor(a identity.ActorContext) (stockruntime.LvbuDispatcher, stockruntime.ActivityDispatcher) {
	lvbu := f.dispatcher
	lvbu.Authority = playtestAuthority{a}
	activity := f.activity
	activity.Authority = playtestAuthority{a}
	return lvbu, activity
}

func lvbuCommands(t *testing.T, p *pg.Pool) appevents.Commands {
	t.Helper()
	hooks, err := appevents.NewHookRegistry()
	if err != nil {
		t.Fatal(err)
	}
	modules, err := appevents.NewModules(append(appevents.CoreModules(), appeventslvbu.Module(eventstore.Store{}, contentstore.Store{Queryer: p}, appi5.SettlementMail{Store: i5store.Store{Queryer: p}}, &appeventslvbu.Service{}))...)
	if err != nil {
		t.Fatal(err)
	}
	return appevents.Commands{Store: eventstore.Store{}, Coverage: eventsCoverage{}, Gifts: eventstore.ContentGifts{}, Catalogue: eventstore.ContentCatalogue{}, Hooks: hooks, DisplayUnsafe: appevents.DisplayUnsafeActivities{}, Modules: modules}
}

func deployEventsDefinition(t *testing.T, p *pg.Pool, activityID int64) {
	t.Helper()
	raw, err := os.ReadFile("../../../internal/content/events/definitions/" + strconv.FormatInt(activityID, 10) + ".json")
	if err != nil {
		t.Fatal(err)
	}
	commands := lvbuCommands(t, p)
	bus := operator.Bus{Runner: tx.Runner{DB: p}, Clock: clock.System{}, Store: operatorstore.Store{}, Handlers: commands.Handlers()}
	key, _ := ids.NewUUID()
	command, err := operator.NewCommand("events.definition.deploy", operator.Envelope{Principal: "root", Role: operator.RoleRoot, Scope: "global", Reason: "i11a event lvbu native", SemanticKey: key.String()}, json.RawMessage(raw))
	if err != nil {
		t.Fatal(err)
	}
	outcome, err := bus.Execute(ctx, command)
	if err != nil {
		t.Fatal(err)
	}
	if outcome.State != operator.StateApplied && !strings.Contains(string(outcome.Result), appevents.CodeRevisionExists) {
		t.Fatalf("deploy %d: %s %s", activityID, outcome.State, outcome.Result)
	}
}

func scheduleLvbu(t *testing.T, p *pg.Pool, start time.Time) {
	t.Helper()
	commands := lvbuCommands(t, p)
	bus := operator.Bus{Runner: tx.Runner{DB: p}, Clock: clock.System{}, Store: operatorstore.Store{}, Handlers: commands.Handlers()}
	payload, _ := json.Marshal(map[string]any{"activity_id": 1083, "logical_server_ids": []int64{1}, "duration": "permanent", "start": start.UTC().Format(time.RFC3339)})
	key, _ := ids.NewUUID()
	command, err := operator.NewCommand("events.schedule", operator.Envelope{Principal: "root", Role: operator.RoleRoot, Scope: "global", Reason: "i11a event lvbu native", SemanticKey: key.String()}, json.RawMessage(payload))
	if err != nil {
		t.Fatal(err)
	}
	outcome, err := bus.Execute(ctx, command)
	if err != nil {
		t.Fatal(err)
	}
	if outcome.State != operator.StateApplied && !strings.Contains(string(outcome.Result), appevents.CodeOverlap) {
		t.Fatalf("schedule 1083: %s %s", outcome.State, outcome.Result)
	}
}

func lvbuOccurrence(t *testing.T, p *pg.Pool, server identity.LogicalServerID) int64 {
	t.Helper()
	var id int64
	if err := p.Raw().QueryRow(ctx, `SELECT id FROM event_occurrences WHERE logical_server_id=$1 AND activity_id=1083 AND settled_at IS NULL ORDER BY id DESC LIMIT 1`, int64(server)).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func lvbuCatalog(t *testing.T) d.Catalog {
	t.Helper()
	catalog, err := builtin.Load()
	if err != nil {
		t.Fatal(err)
	}
	return catalog.EventLvbu.Catalog
}

func setLvbuWalk(t *testing.T, p *pg.Pool, a identity.ActorContext, occurrenceID, walk int64) {
	t.Helper()
	now := time.Now().UTC()
	initial, err := d.Initial(lvbuCatalog(t), modes.Day(now))
	if err != nil {
		t.Fatal(err)
	}
	tr, err := p.Begin(ctx, tx.Options{Isolation: tx.Serializable})
	if err != nil {
		t.Fatal(err)
	}
	defer tr.Rollback(ctx)
	store := eventstore.Store{}
	state, score, err := store.LockLvbuStateTx(ctx, tr, a.PlayerID, occurrenceID, initial, now)
	if err != nil {
		t.Fatal(err)
	}
	state.Walk = walk
	if err := store.SaveLvbuStateTx(ctx, tr, a.PlayerID, occurrenceID, state, score, now); err != nil {
		t.Fatal(err)
	}
	if err := tr.Commit(ctx); err != nil {
		t.Fatal(err)
	}
}

func currencyAmount(t *testing.T, p *pg.Pool, a identity.ActorContext, key string) int64 {
	t.Helper()
	var amount int64
	if err := p.Raw().QueryRow(ctx, `SELECT COALESCE((SELECT amount FROM player_currency_balances WHERE player_id=$1 AND resource_key=$2),0)`, int64(a.PlayerID), key).Scan(&amount); err != nil {
		t.Fatal(err)
	}
	return amount
}

func requireLvbuRefused(t *testing.T, response httpedge.Response) {
	t.Helper()
	if response.HTTPStatus != http.StatusConflict || response.Body["error_code"] != int64(35028) {
		t.Fatalf("expected 409 refusal, got %d %#v", response.HTTPStatus, response.Body)
	}
}

func requireLvbuOK(t *testing.T, response httpedge.Response) map[string]any {
	t.Helper()
	if response.HTTPStatus != http.StatusOK {
		t.Fatalf("expected 200, got %d %#v cause=%v", response.HTTPStatus, response.Body, response.Cause)
	}
	return response.Body
}

func requireLvbuReply(t *testing.T, mid uint16, response httpedge.Response) map[string]any {
	t.Helper()
	body := requireLvbuOK(t, response)
	replyconformance.Check(t, mid, body)
	return body
}

func parsePipe(text string) []int64 {
	parts := strings.Split(text, "|")
	out := make([]int64, 0, len(parts))
	for _, part := range parts {
		value, err := strconv.ParseInt(part, 10, 64)
		if err == nil {
			out = append(out, value)
		}
	}
	return out
}

func outsideCandidate(candidates []int64) int64 {
	inside := make(map[int64]struct{}, len(candidates))
	for _, id := range candidates {
		inside[id] = struct{}{}
	}
	for id := int64(1); ; id++ {
		if _, found := inside[id]; !found {
			return id
		}
	}
}

func TestEventLvbuL1DetailsAndRules(t *testing.T) {
	p := pool(t)
	installed(t, p)
	deployEventsDefinition(t, p, 1083)
	scheduleLvbu(t, p, time.Now().UTC().Add(-time.Hour))
	services := lvbuServices(t, p)
	occurrence := lvbuOccurrence(t, p, 1)

	t.Run("details fresh player", func(t *testing.T) {
		a := actor(t, p)
		_, activity := services.forActor(a)
		response := activity.Dispatch(ctx, playtestRequest(a, 234, map[string]any{"activity_id": int64(1083)}))
		body := requireLvbuOK(t, response)
		details, ok := body["details"].(map[string]any)
		if !ok {
			t.Fatalf("details %#v", body["details"])
		}
		want := map[string]any{
			"free_summon_times": int64(1), "lucky_star": int64(0), "is_awards": "0|0|0|0|0",
			"daily_enter": int64(0), "exchange_times": []any{int64(0), int64(0), int64(0), int64(0), int64(0), int64(0), int64(0), int64(0), int64(0), int64(0), int64(0), int64(0), int64(0), int64(0)},
			"partner_ids": "10001001|10001002|10001003|10001004|10001005", "random_ids": "", "cur_select": "",
			"campaign_id": int64(0), "event_id": int64(0), "status": int64(0), "walk": int64(10),
			"fengxian_times": int64(0), "lvbusp_times": int64(0), "normal": int64(0), "super": int64(0),
			"summon_times": int64(0), "free_change_times": int64(1),
		}
		if len(details) != len(want) {
			t.Fatalf("details fields %d want %d: %#v", len(details), len(want), details)
		}
		for key, value := range want {
			if got := details[key]; !reflect.DeepEqual(got, value) {
				t.Fatalf("details[%s] = %#v want %#v", key, got, value)
			}
		}
		if _, _, found, err := (eventstore.Store{}).ReadLvbuStateTx(ctx, p, a.PlayerID, occurrence); err != nil || found {
			t.Fatalf("the details read inserted a row: found=%v err=%v", found, err)
		}
	})

	t.Run("details lazy reset stays read only", func(t *testing.T) {
		a := actor(t, p)
		now := time.Now().UTC()
		stale, err := d.Initial(lvbuCatalog(t), modes.Day(now)-1)
		if err != nil {
			t.Fatal(err)
		}
		stale.Walk = 0
		stale.CampaignID = 4
		tr, err := p.Begin(ctx, tx.Options{Isolation: tx.Serializable})
		if err != nil {
			t.Fatal(err)
		}
		if err := (eventstore.Store{}).SaveLvbuStateTx(ctx, tr, a.PlayerID, occurrence, stale, 0, now); err != nil {
			t.Fatal(err)
		}
		if err := tr.Commit(ctx); err != nil {
			t.Fatal(err)
		}
		_, activity := services.forActor(a)
		body := requireLvbuReply(t, 234, activity.Dispatch(ctx, playtestRequest(a, 234, map[string]any{"activity_id": int64(1083)})))
		details, ok := body["details"].(map[string]any)
		if !ok {
			t.Fatalf("details %#v", body["details"])
		}
		if details["walk"] != int64(10) || details["campaign_id"] != int64(4) {
			t.Fatalf("lazy reset details %#v", details)
		}
		stored, _, found, err := (eventstore.Store{}).ReadLvbuStateTx(ctx, p, a.PlayerID, occurrence)
		if err != nil || !found || stored.Walk != 0 || stored.ResetDay != stale.ResetDay {
			t.Fatalf("the details read wrote the reset: %+v found=%v err=%v", stored, found, err)
		}
	})

	// Bug #153: the client's LvbuFestival.initialTeam takes the length of
	// xyd.splitToNumber(details.partner_ids), so the wire must always carry the
	// five ids; an empty string becomes nil and crashes the page. This pins the
	// mid-run wire after a roll, a team set and a move.
	t.Run("details mid-run keeps the five-hero team", func(t *testing.T) {
		a := actor(t, p)
		lvbu, activity := services.forActor(a)
		rolled := requireLvbuReply(t, 1424, lvbu.Dispatch(ctx, playtestRequest(a, 1424, map[string]any{})))
		candidates := rolled["partner_ids"].([]int64)
		picked := []string{}
		seen := map[int64]bool{}
		for _, id := range candidates {
			if !seen[id] && len(picked) < 5 {
				seen[id] = true
				picked = append(picked, strconv.FormatInt(id, 10))
			}
		}
		team := strings.Join(picked, "|")
		requireLvbuReply(t, 1425, lvbu.Dispatch(ctx, playtestRequest(a, 1425, map[string]any{"team_str": team})))
		requireLvbuReply(t, 1426, lvbu.Dispatch(ctx, playtestRequest(a, 1426, map[string]any{"campaign_id": int64(0), "event_id": int64(0), "is_succ": int64(1)})))
		body := requireLvbuReply(t, 234, activity.Dispatch(ctx, playtestRequest(a, 234, map[string]any{"activity_id": int64(1083)})))
		details, ok := body["details"].(map[string]any)
		if !ok {
			t.Fatalf("details %#v", body["details"])
		}
		if details["partner_ids"] != team || details["cur_select"] != team || details["random_ids"] != "" {
			t.Fatalf("mid-run details %#v", details)
		}
		if ids := parsePipe(details["partner_ids"].(string)); len(ids) != 5 {
			t.Fatalf("mid-run partner_ids %q", details["partner_ids"])
		}
	})

	t.Run("random team free then paid and set team", func(t *testing.T) {
		a := actor(t, p)
		lvbu, _ := services.forActor(a)
		first := requireLvbuReply(t, 1424, lvbu.Dispatch(ctx, playtestRequest(a, 1424, map[string]any{})))
		if first["free_change_times"] != int64(0) {
			t.Fatalf("free change %#v", first)
		}
		candidates, _ := first["partner_ids"].([]int64)
		if len(candidates) != 15 {
			t.Fatalf("random ids %#v", first["partner_ids"])
		}
		outside := outsideCandidate(candidates)
		bad := []string{strconv.FormatInt(candidates[0], 10), strconv.FormatInt(candidates[1], 10), strconv.FormatInt(candidates[2], 10), strconv.FormatInt(candidates[3], 10), strconv.FormatInt(outside, 10)}
		requireLvbuRefused(t, lvbu.Dispatch(ctx, playtestRequest(a, 1425, map[string]any{"team_str": strings.Join(bad, "|")})))
		// Groups draw their pool with replacement, so a hero can repeat across groups.
		picked := []string{}
		seen := map[int64]bool{}
		for _, id := range candidates {
			if !seen[id] && len(picked) < 5 {
				seen[id] = true
				picked = append(picked, strconv.FormatInt(id, 10))
			}
		}
		team := strings.Join(picked, "|")
		good := requireLvbuReply(t, 1425, lvbu.Dispatch(ctx, playtestRequest(a, 1425, map[string]any{"team_str": team})))
		if good["partner_ids"] != team || good["cur_select"] != team || good["random_ids"] != "" {
			t.Fatalf("set team %#v", good)
		}
		second := requireLvbuReply(t, 1424, lvbu.Dispatch(ctx, playtestRequest(a, 1424, map[string]any{})))
		if second["free_change_times"] != int64(0) {
			t.Fatalf("paid change %#v", second)
		}
		if got := currencyAmount(t, p, a, "crystal"); got != 800 {
			t.Fatalf("crystal after paid change %d", got)
		}
	})

	t.Run("selection and daily entry replies", func(t *testing.T) {
		a := actor(t, p)
		lvbu, _ := services.forActor(a)
		rolled := requireLvbuReply(t, 1424, lvbu.Dispatch(ctx, playtestRequest(a, 1424, map[string]any{})))
		candidates := rolled["partner_ids"].([]int64)
		selection := strings.Join([]string{
			strconv.FormatInt(candidates[0], 10), strconv.FormatInt(candidates[1], 10), strconv.FormatInt(candidates[2], 10),
		}, "|")
		requireLvbuReply(t, 1434, lvbu.Dispatch(ctx, playtestRequest(a, 1434, map[string]any{"team_str": selection})))
		given := requireLvbuReply(t, 1435, lvbu.Dispatch(ctx, playtestRequest(a, 1435, map[string]any{})))
		if given["cur_select"] != "" || given["random_ids"] != "" {
			t.Fatalf("give up %#v", given)
		}
		requireLvbuReply(t, 1536, lvbu.Dispatch(ctx, playtestRequest(a, 1536, map[string]any{"story_id": int64(10831001), "is_assist": true})))
	})

	t.Run("go forward grants once and replays", func(t *testing.T) {
		a := actor(t, p)
		lvbu, _ := services.forActor(a)
		requireLvbuReply(t, 1426, lvbu.Dispatch(ctx, playtestRequest(a, 1426, map[string]any{"campaign_id": int64(0), "event_id": int64(0), "is_succ": int64(1)})))
		requireLvbuReply(t, 1426, lvbu.Dispatch(ctx, playtestRequest(a, 1426, map[string]any{"campaign_id": int64(1), "event_id": int64(10002), "is_succ": int64(1)})))
		third := playtestRequest(a, 1426, map[string]any{"campaign_id": int64(2), "event_id": int64(11111), "is_succ": int64(1)})
		body := requireLvbuOK(t, lvbu.Dispatch(ctx, third))
		if body["campaign_id"] != int64(3) || body["event_id"] != int64(10003) || body["walk"] != int64(7) {
			t.Fatalf("third move %#v", body)
		}
		if got := currencyAmount(t, p, a, "lvbu_coin"); got != 10000 {
			t.Fatalf("lvbu_coin after grant %d", got)
		}
		replay := requireLvbuOK(t, lvbu.Dispatch(ctx, third))
		firstWire, _ := json.Marshal(body)
		replayWire, _ := json.Marshal(replay)
		if string(firstWire) != string(replayWire) {
			t.Fatalf("replay reply %s want %s", replayWire, firstWire)
		}
		if got := currencyAmount(t, p, a, "lvbu_coin"); got != 10000 {
			t.Fatalf("replay granted again: %d", got)
		}
	})

	t.Run("walk zero refuses forward and buys walk", func(t *testing.T) {
		a := actor(t, p)
		lvbu, _ := services.forActor(a)
		setLvbuWalk(t, p, a, occurrence, 0)
		requireLvbuRefused(t, lvbu.Dispatch(ctx, playtestRequest(a, 1426, map[string]any{"campaign_id": int64(0), "event_id": int64(0), "is_succ": int64(1)})))
		bought := requireLvbuReply(t, 1427, lvbu.Dispatch(ctx, playtestRequest(a, 1427, map[string]any{})))
		if bought["walk"] != int64(10) {
			t.Fatalf("buy walk %#v", bought)
		}
		if got := currencyAmount(t, p, a, "crystal"); got != 800 {
			t.Fatalf("crystal after buy %d", got)
		}
		requireLvbuRefused(t, lvbu.Dispatch(ctx, playtestRequest(a, 1427, map[string]any{})))
	})

	t.Run("purge only past the clear window", func(t *testing.T) {
		a := actor(t, p)
		now := time.Now().UTC()
		initial, err := d.Initial(lvbuCatalog(t), modes.Day(now))
		if err != nil {
			t.Fatal(err)
		}
		var definitionRevision int64
		if err := p.Raw().QueryRow(ctx, `SELECT definition_revision FROM event_occurrences WHERE id=$1`, occurrence).Scan(&definitionRevision); err != nil {
			t.Fatal(err)
		}
		insert := func(settled time.Time) int64 {
			var id int64
			err := p.Raw().QueryRow(ctx, `INSERT INTO event_occurrences(logical_server_id,activity_id,definition_revision,starts_at,ends_at,claim_until,source,revision,settled_at,created_at)VALUES(1,1083,$6,$1,$2,$3,'OPERATOR',1,$4,$5) RETURNING id`,
				now.Add(-30*24*time.Hour), now.Add(-29*24*time.Hour), now.Add(-28*24*time.Hour), settled, now, definitionRevision).Scan(&id)
			if err != nil {
				t.Fatal(err)
			}
			return id
		}
		old := insert(now.Add(-16 * 24 * time.Hour))
		recent := insert(now.Add(-14 * 24 * time.Hour))
		store := eventstore.Store{}
		for _, occurrenceID := range []int64{old, recent, occurrence} {
			tr, err := p.Begin(ctx, tx.Options{Isolation: tx.Serializable})
			if err != nil {
				t.Fatal(err)
			}
			if err := store.SaveLvbuStateTx(ctx, tr, a.PlayerID, occurrenceID, initial, 0, now); err != nil {
				t.Fatal(err)
			}
			if err := tr.Commit(ctx); err != nil {
				t.Fatal(err)
			}
		}
		tr, err := p.Begin(ctx, tx.Options{Isolation: tx.Serializable})
		if err != nil {
			t.Fatal(err)
		}
		deleted, err := (appeventslvbu.Child{Store: store}).PurgeMinigameTx(ctx, tr, now.Add(-15*24*time.Hour), 500)
		if err != nil {
			t.Fatal(err)
		}
		if err := tr.Commit(ctx); err != nil {
			t.Fatal(err)
		}
		if deleted != 1 {
			t.Fatalf("purged %d rows, want one", deleted)
		}
		for _, check := range []struct {
			occurrence int64
			want       bool
		}{{old, false}, {recent, true}, {occurrence, true}} {
			_, _, found, err := store.ReadLvbuStateTx(ctx, p, a.PlayerID, check.occurrence)
			if err != nil {
				t.Fatal(err)
			}
			if found != check.want {
				t.Fatalf("occurrence %d kept=%v want %v", check.occurrence, found, check.want)
			}
		}
	})

	t.Run("settlement job calls the child purge", func(t *testing.T) {
		probe := &probeChild{}
		modules, err := appevents.NewModules(append(appevents.CoreModules(), appevents.Module{ActivityID: 1083, Archetype: domevents.ArchetypeMinigame, Minigame: probe})...)
		if err != nil {
			t.Fatal(err)
		}
		jobs := appevents.Jobs{Runner: tx.Runner{DB: p}, Operations: operation.Factory{Clock: clock.System{}}, Store: eventstore.Store{}, Clock: clock.System{}, Players: i4store.EventPlayerSource{}, Mail: appi5.SettlementMail{Store: i5store.Store{Queryer: p}}, Modules: modules}
		if err := jobs.SettleDue(ctx); err != nil {
			t.Fatal(err)
		}
		if probe.purges != 1 || probe.settles != 0 {
			t.Fatalf("job child calls purges=%d settles=%d", probe.purges, probe.settles)
		}
		if probe.cutoff.IsZero() || time.Since(probe.cutoff) < 14*24*time.Hour {
			t.Fatalf("purge cutoff %v", probe.cutoff)
		}
	})
}

type probeChild struct {
	purges  int
	settles int
	cutoff  time.Time
}

func (c *probeChild) SettleMinigameTx(context.Context, tx.Tx, domevents.Occurrence, time.Time) error {
	c.settles++
	return nil
}

func (c *probeChild) PurgeMinigameTx(_ context.Context, _ tx.Tx, cutoff time.Time, _ int) (int64, error) {
	c.purges++
	c.cutoff = cutoff
	return 0, nil
}
