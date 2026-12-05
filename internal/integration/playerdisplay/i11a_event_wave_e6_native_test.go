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
	appeventsflipgift "gxb.local/backend/v2/internal/application/events/flipgift"
	appeventsmoonwheel "gxb.local/backend/v2/internal/application/events/moonwheel"
	appgen "gxb.local/backend/v2/internal/application/generation"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/application/operator"
	eventflipgift "gxb.local/backend/v2/internal/domain/events/flipgift"
	"gxb.local/backend/v2/internal/domain/grant"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/clock"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/tx"
	heroproj "gxb.local/backend/v2/internal/projection/hero"
)

type waveE6Fixture struct {
	modules   appevents.Modules
	activity  stockruntime.ActivityDispatcher
	reward    stockruntime.ActivityRewardDispatcher
	moonWheel stockruntime.MoonWheelDispatcher
	flipGift  stockruntime.FlipGiftDispatcher
	charge    commerceprivilege.Charge
	i5svc     appi5.Service
}

var waveE6AllIDs = []int64{
	1090,
	eventflipgift.ConsumeGiftActivityID,
	eventflipgift.ChargeGiftActivityID,
}

func waveE6Services(t *testing.T, p *pg.Pool) waveE6Fixture {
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

	moonWheel := &appeventsmoonwheel.Child{
		Store: eventstore.Store{}, Content: content, Privileges: privileges,
		Stacks: values, Charges: commerceprivilegestore.Store{}, Grant: choiceGrant,
	}
	consumeGift := &appeventsflipgift.Child{
		ActivityID: eventflipgift.ConsumeGiftActivityID, Store: eventstore.Store{}, Grant: choiceGrant,
	}
	chargeGift := &appeventsflipgift.Child{
		ActivityID: eventflipgift.ChargeGiftActivityID, Store: eventstore.Store{},
		Charges: commerceprivilegestore.Store{}, Grant: choiceGrant,
	}

	modules, err := appevents.NewModules(
		appeventsmoonwheel.Module(moonWheel),
		appeventsflipgift.Module(consumeGift),
		appeventsflipgift.Module(chargeGift),
	)
	if err != nil {
		t.Fatal(err)
	}
	mutations := appevents.MutationRunner{
		Timed:  appgen.TimedRunner{Binder: appgen.Binder{Time: pg.AuthoritativeTime{Queryer: p}}, Runner: runner},
		Events: eventstore.Store{}, Fence: values, Players: i4store.PlayerRootLocker{},
		Receipts: receipts, ReceiptRead: kernelstore.Reader{Queryer: p}, Modules: modules,
	}
	moonWheel.Mutations = &mutations
	consumeGift.Mutations = &mutations
	chargeGift.Mutations = &mutations

	claims, err := appevents.NewClaimService(appevents.ClaimService{
		Runner: runner, Store: eventstore.Store{}, Fence: values, Players: i4store.PlayerRootLocker{},
		Levels: i4store.PlayerDirectoryReader{}, Content: content,
		Modules: modules, Mutations: mutations, ChoiceGrant: choiceGrant,
	})
	if err != nil {
		t.Fatal(err)
	}
	registrations := appevents.ActivityRegistrations(eventstore.Store{}, p, nil, modules, waveE6AllIDs)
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
		Grants:      i5svc,
		Effects:     appi5.PrivilegeTransitionOwner{Store: values, Content: content},
		Directory:   i4store.DirectoryLevelProjection{},
		Receipts:    receipts,
		ReceiptRead: kernelstore.Reader{Queryer: p},
	}

	return waveE6Fixture{
		modules:   modules,
		activity:  stockruntime.ActivityDispatcher{Service: runtime, Reads: runner, Levels: i4store.PlayerDirectoryReader{}},
		reward:    stockruntime.ActivityRewardDispatcher{Service: claims},
		moonWheel: stockruntime.MoonWheelDispatcher{Service: moonWheel},
		flipGift:  stockruntime.FlipGiftDispatcher{Consume: consumeGift, Charge: chargeGift},
		charge:    charge,
		i5svc:     i5svc,
	}
}

func (f waveE6Fixture) forActor(a identity.ActorContext) waveE6Fixture {
	f.activity.Authority = playtestAuthority{a}
	f.reward.Authority = playtestAuthority{a}
	f.moonWheel.Authority = playtestAuthority{a}
	f.flipGift.Authority = playtestAuthority{a}
	return f
}

func TestEventWaveE6Native(t *testing.T) {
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
	f := waveE6Services(t, p).forActor(a)

	// Deploy and schedule all 3 Wave E6 definitions.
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
	for _, id := range waveE6AllIDs {
		raw, err := os.ReadFile(fmt.Sprintf("../../../internal/content/events/definitions/%d.json", id))
		if err != nil {
			t.Fatalf("read %d.json: %v", id, err)
		}
		key, _ := ids.NewUUID()
		cmd, err := operator.NewCommand("events.definition.deploy", operator.Envelope{Principal: "root", Role: operator.RoleRoot, Scope: "global", Reason: "wave e6 native", SemanticKey: key.String()}, json.RawMessage(raw))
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
		scheduleBody, _ := json.Marshal(map[string]any{"activity_id": id, "logical_server_ids": []int64{1}, "duration": "7d", "start": start})
		sKey, _ := ids.NewUUID()
		scmd, err := operator.NewCommand("events.schedule", operator.Envelope{Principal: "root", Role: operator.RoleRoot, Scope: "global", Reason: "wave e6 native", SemanticKey: sKey.String()}, json.RawMessage(scheduleBody))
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
	sliceLen := func(v any) int {
		switch s := v.(type) {
		case []any:
			return len(s)
		case []map[string]any:
			return len(s)
		case []int64:
			return len(s)
		case []int:
			return len(s)
		default:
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

	// Verify MID 234 returns details for all 3 Wave E6 activities.
	for _, id := range waveE6AllIDs {
		_ = detailsOf(id)
	}

	// 1) Event 1090 Lucky Wheel-Moon: MID 1554 1-pull, Charge.Tap recharge bonus, MID 231 shop exchange.
	det1090Before := detailsOf(1090)
	if asInt64(det1090Before["summon_times"]) != 0 {
		t.Fatalf("1090 initial summon_times = %v, want 0", det1090Before["summon_times"])
	}
	resp := f.moonWheel.Dispatch(ctx, playtestRequestOp(a, 1554, map[string]any{"summon_type": 23, "summon_index": 2}, op()))
	body := waveE1BReply(t, resp)
	if asInt64(body["summon_times"]) != 1 {
		t.Fatalf("1090 MID 1554 summon_times = %v, want 1", body["summon_times"])
	}
	if sliceLen(body["awards"]) == 0 {
		t.Fatalf("1090 MID 1554 awards empty: %#v", body)
	}

	// Recharge via Charge.Tap (product 80001001 = 100+ diamonds) feeds both 1090 recharge bonus and 1122 Charge Gift.
	if _, err := f.charge.Tap(ctx, a, commerceprivilege.TapRequest{ChargeID: 80001001, IntentID: "e6-charge-1"}, opPinned(rev)); err != nil {
		t.Fatalf("charge.Tap(80001001): %v", err)
	}
	// Grant Moon Essence (200001001) and crystal, then verify MID 231 shop row 1 exchange.
	seedGrant := func(key string, lines []grant.Line) {
		t.Helper()
		tr, err := p.Begin(ctx, tx.Options{})
		if err != nil {
			t.Fatal(err)
		}
		plan := grant.Plan{
			PlayerID: a.PlayerID,
			Source:   grant.SourceIdentity{Domain: "test", Operation: "seed", BusinessKey: key, Occurrence: key, PolicyVersion: "TEST_V1"},
			Lines:    lines,
		}
		if _, err := f.i5svc.SettleGrantTx(ctx, tr, a, plan, opPinned(rev), appi5.GrantTxOptions{AllowOverflowMail: true}); err != nil {
			_ = tr.Rollback(ctx)
			t.Fatalf("seed grant %s: %v", key, err)
		}
		if err := tr.Commit(ctx); err != nil {
			t.Fatal(err)
		}
	}
	seedGrant("e6-moon-essence-and-crystal", []grant.Line{
		{Kind: grant.StackItem, ItemID: 200001001, Amount: 10},
		{Kind: grant.ScalarCurrency, ResourceKey: "crystal", Amount: 10000},
	})
	resp = f.reward.Dispatch(ctx, playtestRequestOp(a, 231, map[string]any{"activity_id": 1090, "award_id": 1}, op()))
	body = waveE1BReply(t, resp)
	if sliceLen(body["awards"]) == 0 {
		t.Fatalf("1090 MID 231 shop row 1 awards empty: %#v", body)
	}
	det1090After := detailsOf(1090)
	if det1090After["exchange_times"] != "1|0|0|0|0|0|0|0|0" {
		t.Fatalf("1090 exchange_times = %#v, want 1|0|0|0|0|0|0|0|0", det1090After["exchange_times"])
	}

	// 2) Event 1121 Consume Gift: daily free 1x, second free refused, paid flips to 30+ pity, MID 231 cat claim.
	resp = f.flipGift.Dispatch(ctx, playtestRequestOp(a, 2464, map[string]any{"summon_type": 29, "summon_index": 1}, op()))
	body = waveE1BReply(t, resp)
	recInfo, _ := body["record_info"].(map[string]any)
	if recInfo == nil || asInt64(recInfo["cur_num"]) != 1 {
		t.Fatalf("1121 free flip record_info = %#v, want cur_num=1", body["record_info"])
	}
	respDup := f.flipGift.Dispatch(ctx, playtestRequestOp(a, 2464, map[string]any{"summon_type": 29, "summon_index": 1}, op()))
	if respDup.HTTPStatus == http.StatusOK {
		t.Fatalf("1121 second daily free flip unexpectedly succeeded: %#v", respDup.Body)
	}
	// Paid 1x (index 2) + 6x paid 5x (index 3) -> 1 + 1 + 30 = 32 flips (>= 30 pity).
	resp = f.flipGift.Dispatch(ctx, playtestRequestOp(a, 2464, map[string]any{"summon_type": 29, "summon_index": 2}, op()))
	_ = waveE1BReply(t, resp)
	for i := 0; i < 6; i++ {
		resp = f.flipGift.Dispatch(ctx, playtestRequestOp(a, 2464, map[string]any{"summon_type": 29, "summon_index": 3}, op()))
		body = waveE1BReply(t, resp)
	}
	recInfo, _ = body["record_info"].(map[string]any)
	if recInfo == nil || asInt64(recInfo["cur_num"]) != 2 || asInt64(recInfo["record"]) != 1 {
		t.Fatalf("1121 after 32 flips record_info = %#v, want cur_num=2 record=1", body["record_info"])
	}
	resp = f.reward.Dispatch(ctx, playtestRequestOp(a, 231, map[string]any{"activity_id": 1121}, op()))
	body = waveE1BReply(t, resp)
	if sliceLen(body["awards"]) == 0 {
		t.Fatalf("1121 MID 231 cat claim awards empty: %#v", body)
	}
	det1121After := detailsOf(1121)
	recAfter, _ := det1121After["record_info"].(map[string]any)
	if recAfter == nil || asInt64(recAfter["record"]) != 0 {
		t.Fatalf("1121 post-claim record_info = %#v, want record=0", det1121After["record_info"])
	}

	// 3) Event 1122 Charge Gift: Charge.Tap granted >= 1 flip time, MID 2465 1-flip succeeds.
	det1122Before := detailsOf(1122)
	timesBefore := asInt64(det1122Before["times"])
	if timesBefore < 1 {
		t.Fatalf("1122 times after Charge.Tap(80001001) = %d, want >= 1", timesBefore)
	}
	resp = f.flipGift.Dispatch(ctx, playtestRequestOp(a, 2465, map[string]any{"summon_type": 30, "summon_index": 1}, op()))
	body = waveE1BReply(t, resp)
	if sliceLen(body["awards"]) == 0 {
		t.Fatalf("1122 MID 2465 awards empty: %#v", body)
	}
	det1122After := detailsOf(1122)
	if asInt64(det1122After["times"]) != timesBefore-1 {
		t.Fatalf("1122 times after 1-flip = %v, want %d", det1122After["times"], timesBefore-1)
	}
}
