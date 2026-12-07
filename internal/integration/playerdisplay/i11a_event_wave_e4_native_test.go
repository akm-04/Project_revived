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
	"gxb.local/backend/v2/internal/adapters/postgres/bookstore"
	"gxb.local/backend/v2/internal/adapters/postgres/characterbirth"
	"gxb.local/backend/v2/internal/adapters/postgres/characterstore"
	"gxb.local/backend/v2/internal/adapters/postgres/commerceprivilegestore"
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
	"gxb.local/backend/v2/internal/application/commerceprivilege"
	appevents "gxb.local/backend/v2/internal/application/events"
	appeventsiappacks "gxb.local/backend/v2/internal/application/events/iappacks"
	appeventsmonthcard "gxb.local/backend/v2/internal/application/events/monthcard"
	appeventssmallmonthcard "gxb.local/backend/v2/internal/application/events/smallmonthcard"
	appeventsvipweekly "gxb.local/backend/v2/internal/application/events/vipweekly"
	appgen "gxb.local/backend/v2/internal/application/generation"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/application/operator"
	eventiappacks "gxb.local/backend/v2/internal/domain/events/iappacks"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/clock"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/tx"
	heroproj "gxb.local/backend/v2/internal/projection/hero"
)

type waveE4Fixture struct {
	modules  appevents.Modules
	activity stockruntime.ActivityDispatcher
	reward   stockruntime.ActivityRewardDispatcher
	water    stockruntime.WaterMushroomDispatcher
	charge   commerceprivilege.Charge
}

var waveE4AllIDs = []int64{1044, 1084, 1097, 1173, 1115, 1176, 1191, 1150, 1172, 1204, 1233}

func waveE4Services(t *testing.T, p *pg.Pool) waveE4Fixture {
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

	vipWeekly := appeventsvipweekly.Child{
		Claims: eventstore.Store{}, Gifts: eventstore.ContentGifts{}, Privileges: privileges, Balances: values,
		Grant: choiceGrant,
	}
	smallMC := &appeventssmallmonthcard.Child{
		Claims: eventstore.Store{}, Entitlements: appevents.Entitlements{Claims: eventstore.Store{}, Grant: choiceGrant},
	}
	monthCard := appeventsmonthcard.Child{
		Claims: eventstore.Store{}, Gifts: eventstore.ContentGifts{}, Privileges: privileges,
		Entitlements: appevents.Entitlements{Claims: eventstore.Store{}, Grant: choiceGrant},
	}
	resolver := appeventsiappacks.Resolver{
		Occurrences: eventstore.Store{}, Charges: commerceprivilegestore.Store{}, Claims: eventstore.Store{},
		Gifts: eventstore.ContentGifts{}, Definitions: eventstore.Store{}, Grant: choiceGrant,
	}
	iapChild := func(id int64) appeventsiappacks.Child {
		return appeventsiappacks.Child{ActivityID: id, Resolver: resolver}
	}

	modules, err := appevents.NewModules(
		appeventsvipweekly.Module(vipWeekly),
		appeventssmallmonthcard.Module(smallMC),
		appeventsmonthcard.Module(monthCard),
		appeventsiappacks.Module(iapChild(eventiappacks.TimeLimit1115ActivityID)),
		appeventsiappacks.Module(iapChild(eventiappacks.TimeLimit1176ActivityID)),
		appeventsiappacks.Module(iapChild(eventiappacks.TimeLimit1191ActivityID)),
		appeventsiappacks.Module(iapChild(eventiappacks.MonthLimit1150ActivityID)),
		appeventsiappacks.Module(iapChild(eventiappacks.MonthLimit1172ActivityID)),
		appeventsiappacks.Module(iapChild(eventiappacks.MonthLimit1204ActivityID)),
		appeventsiappacks.Module(iapChild(eventiappacks.Select1233ActivityID)),
	)
	if err != nil {
		t.Fatal(err)
	}
	mutations := appevents.MutationRunner{
		Timed:  appgen.TimedRunner{Binder: appgen.Binder{Time: pg.AuthoritativeTime{Queryer: p}}, Runner: runner},
		Events: eventstore.Store{}, Fence: values, Players: i4store.PlayerRootLocker{},
		Receipts: receipts, ReceiptRead: kernelstore.Reader{Queryer: p}, Modules: modules,
	}
	smallMC.Mutations = &mutations

	claims, err := appevents.NewClaimService(appevents.ClaimService{
		Runner: runner, Store: eventstore.Store{}, Fence: values, Players: i4store.PlayerRootLocker{},
		Levels: i4store.PlayerDirectoryReader{}, Content: content,
		Modules: modules, Mutations: mutations, ChoiceGrant: choiceGrant,
	})
	if err != nil {
		t.Fatal(err)
	}
	registrations := appevents.ActivityRegistrations(eventstore.Store{}, p, nil, modules, waveE4AllIDs)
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
		EventPacks:  resolver,
		Grants:      i5svc,
		Effects:     appi5.PrivilegeTransitionOwner{Store: values, Content: content},
		Directory:   i4store.DirectoryLevelProjection{},
		Receipts:    receipts,
		ReceiptRead: kernelstore.Reader{Queryer: p},
	}

	return waveE4Fixture{
		modules:  modules,
		activity: stockruntime.ActivityDispatcher{Service: runtime, Reads: runner, Levels: i4store.PlayerDirectoryReader{}},
		reward:   stockruntime.ActivityRewardDispatcher{Service: claims},
		water:    stockruntime.WaterMushroomDispatcher{Service: smallMC},
		charge:   charge,
	}
}

func (f waveE4Fixture) forActor(a identity.ActorContext) waveE4Fixture {
	f.activity.Authority = playtestAuthority{a}
	f.reward.Authority = playtestAuthority{a}
	f.water.Authority = playtestAuthority{a}
	return f
}

func TestEventWaveE4Native(t *testing.T) {
	p := pool(t)
	rev := installed(t, p)
	a := bornActor(t, p)
	exec(t, p, `INSERT INTO player_hero_roots(player_id,next_partner_id,sort_type,state_version,created_at,updated_at)VALUES($1,1,0,1,clock_timestamp(),clock_timestamp()) ON CONFLICT(player_id) DO NOTHING`, int64(a.PlayerID))
	tr, err := p.Begin(ctx, tx.Options{})
	if err != nil {
		t.Fatal(err)
	}
	seedAt := time.Now().UTC().Add(-time.Hour)
	for _, fn := range []func() error{
		func() error { return (spiritstore.Store{}).EnsureRootTx(ctx, tr, a.PlayerID, rev, seedAt) },
		func() error { return (inscriptionstore.Store{}).EnsureRootTx(ctx, tr, a.PlayerID, rev, seedAt) },
		func() error { return (bookstore.Store{}).EnsureRootTx(ctx, tr, a.PlayerID, rev, seedAt) },
		func() error { return (librarystore.Store{}).EnsurePlayerRootTx(ctx, tr, a.PlayerID, seedAt) },
		func() error { return (dormstore.Store{}).EnsureRootTx(ctx, tr, a.PlayerID, rev, seedAt) },
		func() error { return (coursestore.Store{}).EnsureRootTx(ctx, tr, a.PlayerID, rev, seedAt) },
		func() error { return (elementstore.Store{}).EnsureRootTx(ctx, tr, a.PlayerID, rev, seedAt) },
	} {
		if err := fn(); err != nil {
			_ = tr.Rollback(ctx)
			t.Fatal(err)
		}
	}
	if err := tr.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	f := waveE4Services(t, p).forActor(a)

	// Deploy and schedule all 11 Wave E4 definitions.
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
	for _, id := range waveE4AllIDs {
		raw, err := os.ReadFile(fmt.Sprintf("../../../internal/content/events/definitions/%d.json", id))
		if err != nil {
			t.Fatalf("read %d.json: %v", id, err)
		}
		key, _ := ids.NewUUID()
		cmd, err := operator.NewCommand("events.definition.deploy", operator.Envelope{Principal: "root", Role: operator.RoleRoot, Scope: "global", Reason: "wave e4 native", SemanticKey: key.String()}, json.RawMessage(raw))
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
		payload, _ := json.Marshal(map[string]any{"activity_id": id, "logical_server_ids": []int64{1}, "duration": "30d", "start": start})
		skey, _ := ids.NewUUID()
		scmd, err := operator.NewCommand("events.schedule", operator.Envelope{Principal: "root", Role: operator.RoleRoot, Scope: "global", Reason: "wave e4 native", SemanticKey: skey.String()}, json.RawMessage(payload))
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

	// 1. Event 1173 refuses claim before month card is active.
	if resp := f.reward.Dispatch(ctx, playtestRequestOp(a, 231, map[string]any{"activity_id": 1173}, op())); resp.HTTPStatus == http.StatusOK {
		t.Fatalf("1173 claimed without active month card: %#v", resp.Body)
	}

	// Buy base Month Card (80001001) -> grants VIP + crystal + activates month card.
	if _, err := f.charge.Tap(ctx, a, commerceprivilege.TapRequest{ChargeID: 80001001, IntentID: "e4-mc-1"}, opPinned(rev)); err != nil {
		t.Fatalf("tap 80001001: %v", err)
	}

	// Now 1173 claim succeeds and updates details.is_awarded=1.
	if resp := f.reward.Dispatch(ctx, playtestRequestOp(a, 231, map[string]any{"activity_id": 1173}, op())); resp.HTTPStatus != http.StatusOK {
		t.Fatalf("1173 claim with active month card failed: %d %#v", resp.HTTPStatus, resp.Body)
	}
	if det := detailsOf(1173); asInt64(det["is_awarded"]) != 1 {
		t.Fatalf("1173 details after claim = %#v", det)
	}

	// 2. Event 1044 VIP Weekly Pack: row 1 costs 100 crystal, VIP>=1 (already satisfied by 80001001).
	if resp := f.reward.Dispatch(ctx, playtestRequestOp(a, 231, map[string]any{"activity_id": 1044, "award_id": 1}, op())); resp.HTTPStatus != http.StatusOK {
		t.Fatalf("1044 row 1 buy failed: %d %#v", resp.HTTPStatus, resp.Body)
	}
	if det := detailsOf(1044); asInt64(det["buy_nums"].([]any)[0]) != 1 {
		t.Fatalf("1044 details = %#v", det)
	}
	if resp := f.reward.Dispatch(ctx, playtestRequestOp(a, 231, map[string]any{"activity_id": 1044, "award_id": 1}, op())); resp.HTTPStatus == http.StatusOK {
		t.Fatalf("1044 row 1 second buy should be refused: %#v", resp.Body)
	}

	// 3. Event 1097 Growing Mushroom: MID 1888 waters once, refuses second same day.
	if resp := f.water.Dispatch(ctx, playtestRequestOp(a, 1888, map[string]any{}, op())); resp.HTTPStatus != http.StatusOK {
		t.Fatalf("MID 1888 first water failed: %d %#v", resp.HTTPStatus, resp.Body)
	}
	if det := detailsOf(1097); asInt64(det["grow_day"]) != 1 || asInt64(det["is_login"]) != 1 {
		t.Fatalf("1097 details after water = %#v", det)
	}
	if resp := f.water.Dispatch(ctx, playtestRequestOp(a, 1888, map[string]any{}, op())); resp.HTTPStatus == http.StatusOK {
		t.Fatalf("MID 1888 second water same day should be refused: %#v", resp.Body)
	}

	// 4. Event 1115 Holiday IAP pack (positive-diamond 80003001).
	if det := detailsOf(1115); asInt64(det["is_can_buy"]) != 1 {
		t.Fatalf("1115 before buy = %#v", det)
	}
	if _, err := f.charge.Tap(ctx, a, commerceprivilege.TapRequest{ChargeID: 80003001, IntentID: "e4-1115-1"}, opPinned(rev)); err != nil {
		t.Fatalf("tap 80003001: %v", err)
	}
	if det := detailsOf(1115); asInt64(det["is_can_buy"]) != 0 {
		t.Fatalf("1115 after buy = %#v", det)
	}
	if _, err := f.charge.Tap(ctx, a, commerceprivilege.TapRequest{ChargeID: 80003001, IntentID: "e4-1115-2"}, opPinned(rev)); err == nil {
		t.Fatal("1115 second tap should be refused")
	}

	// 5. Event 1233 Select Gift (zero-diamond 81006001/81006002): buying one blocks BOTH choices immediately.
	if det := detailsOf(1233); asInt64(det["buy_id"]) != 0 {
		t.Fatalf("1233 before buy = %#v", det)
	}
	if _, err := f.charge.Tap(ctx, a, commerceprivilege.TapRequest{ChargeID: 81006001, IntentID: "e4-1233-1"}, opPinned(rev)); err != nil {
		t.Fatalf("tap 81006001: %v", err)
	}
	if det := detailsOf(1233); asInt64(det["buy_id"]) != 81006001 {
		t.Fatalf("1233 after buy = %#v", det)
	}
	if _, err := f.charge.Tap(ctx, a, commerceprivilege.TapRequest{ChargeID: 81006001, IntentID: "e4-1233-dup"}, opPinned(rev)); err == nil {
		t.Fatal("1233 same-choice repeat tap should be refused")
	}
	if _, err := f.charge.Tap(ctx, a, commerceprivilege.TapRequest{ChargeID: 81006002, IntentID: "e4-1233-other"}, opPinned(rev)); err == nil {
		t.Fatal("1233 other-choice tap should be refused")
	}
}
