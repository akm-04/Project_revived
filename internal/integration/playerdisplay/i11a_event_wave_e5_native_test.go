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
	appeventsacademymarket "gxb.local/backend/v2/internal/application/events/academymarket"
	appeventspointexchange "gxb.local/backend/v2/internal/application/events/pointexchange"
	appeventssecretshop "gxb.local/backend/v2/internal/application/events/secretshop"
	appeventsstoneexchange "gxb.local/backend/v2/internal/application/events/stoneexchange"
	appgen "gxb.local/backend/v2/internal/application/generation"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/application/operator"
	"gxb.local/backend/v2/internal/domain/events/secretshop"
	"gxb.local/backend/v2/internal/domain/events/stoneexchange"
	"gxb.local/backend/v2/internal/domain/grant"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/domain/objective"
	"gxb.local/backend/v2/internal/foundation/clock"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/tx"
	heroproj "gxb.local/backend/v2/internal/projection/hero"
)

type waveE5Fixture struct {
	modules       appevents.Modules
	activity      stockruntime.ActivityDispatcher
	reward        stockruntime.ActivityRewardDispatcher
	stoneExchange stockruntime.StoneExchangeDispatcher
	secretShop    stockruntime.SecretShopDispatcher
	academyMarket stockruntime.AcademyMarketDispatcher
	i5svc         appi5.Service
	content       contentstore.Store
	factObserver  appevents.FactObserver
}

var waveE5AllIDs = []int64{1018, 1180, 1185, 1229}

func waveE5Services(t *testing.T, p *pg.Pool) waveE5Fixture {
	t.Helper()
	content := contentstore.Store{Queryer: p}
	values := i5store.Store{Queryer: p}
	runner := tx.Runner{DB: p}
	receipts := kernelstore.Store{}
	i5svc := compositeI5(p)
	factObserver := appevents.FactObserver{Servers: i4store.PlayerDirectoryReader{}, Store: eventstore.Store{}}
	i5svc.FactObserver = factObserver
	heroDB := characterstore.Store{Queryer: p}
	heroSvc := apphero.Service{AcquisitionStore: heroDB, Acquisition: content,
		CollectionAdmission: apphero.CatalogCollectionAdmission{Content: content},
		FreshFacets:         characterbirth.FreshHeroFacets(), Content: content, Progression: content,
		ProgressionStore: heroDB, Economy: appi5.HeroProgressionDebiter{Store: values, Content: content}}
	choiceGrant := appevents.ChoiceGrant{HeroContent: content, Heroes: heroSvc, Fragments: content, Grants: i5svc,
		HeroWire: heroproj.StockAwardHero, Exchange: i5svc}

	pointEx := appeventspointexchange.Child{
		Claims: eventstore.Store{}, Gifts: eventstore.ContentGifts{}, Facts: eventstore.Store{},
		Gains: values, Grant: choiceGrant,
	}
	stoneEx := &appeventsstoneexchange.Child{
		Claims: eventstore.Store{}, Heroes: content, Grant: choiceGrant,
	}
	secret := &appeventssecretshop.Child{
		Store: eventstore.Store{}, Claims: eventstore.Store{}, Gifts: eventstore.ContentGifts{},
		Costs: appi5.MaterialCostDebiter{Store: values, Content: content}, Grant: choiceGrant,
		Entitlements: appevents.Entitlements{Claims: eventstore.Store{}, Grant: choiceGrant},
	}
	market := &appeventsacademymarket.Child{
		Store: eventstore.Store{}, Grant: choiceGrant,
	}

	modules, err := appevents.NewModules(
		appeventspointexchange.Module(pointEx),
		appeventsstoneexchange.Module(stoneEx),
		appeventssecretshop.Module(secret),
		appeventsacademymarket.Module(market),
	)
	if err != nil {
		t.Fatal(err)
	}
	mutations := appevents.MutationRunner{
		Timed:  appgen.TimedRunner{Binder: appgen.Binder{Time: pg.AuthoritativeTime{Queryer: p}}, Runner: runner},
		Events: eventstore.Store{}, Fence: values, Players: i4store.PlayerRootLocker{},
		Receipts: receipts, ReceiptRead: kernelstore.Reader{Queryer: p}, Modules: modules,
	}
	stoneEx.Mutations = &mutations
	secret.Mutations = &mutations
	market.Mutations = &mutations

	claims, err := appevents.NewClaimService(appevents.ClaimService{
		Runner: runner, Store: eventstore.Store{}, Fence: values, Players: i4store.PlayerRootLocker{},
		Levels: i4store.PlayerDirectoryReader{}, Content: content,
		Modules: modules, Mutations: mutations, ChoiceGrant: choiceGrant,
	})
	if err != nil {
		t.Fatal(err)
	}
	registrations := appevents.ActivityRegistrations(eventstore.Store{}, p, nil, modules, waveE5AllIDs)
	registry, err := activitydirectory.NewRegistry(registrations, nil)
	if err != nil {
		t.Fatal(err)
	}
	runtime := activitydirectory.Runtime{Directory: activitydirectory.Directory{Registry: registry}, Time: pg.AuthoritativeTime{Queryer: p}}

	return waveE5Fixture{
		modules:       modules,
		activity:      stockruntime.ActivityDispatcher{Service: runtime, Reads: runner, Levels: i4store.PlayerDirectoryReader{}},
		reward:        stockruntime.ActivityRewardDispatcher{Service: claims},
		stoneExchange: stockruntime.StoneExchangeDispatcher{Service: stoneEx},
		secretShop:    stockruntime.SecretShopDispatcher{Service: secret},
		academyMarket: stockruntime.AcademyMarketDispatcher{Service: market},
		i5svc:         i5svc,
		content:       content,
		factObserver:  factObserver,
	}
}

func (f waveE5Fixture) forActor(a identity.ActorContext) waveE5Fixture {
	f.activity.Authority = playtestAuthority{a}
	f.reward.Authority = playtestAuthority{a}
	f.stoneExchange.Authority = playtestAuthority{a}
	f.secretShop.Authority = playtestAuthority{a}
	f.academyMarket.Authority = playtestAuthority{a}
	return f
}

func TestEventWaveE5Native(t *testing.T) {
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
	f := waveE5Services(t, p).forActor(a)

	// Deploy and schedule all 4 Wave E5 definitions.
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
	for _, id := range waveE5AllIDs {
		raw, err := os.ReadFile(fmt.Sprintf("../../../internal/content/events/definitions/%d.json", id))
		if err != nil {
			t.Fatalf("read %d.json: %v", id, err)
		}
		key, _ := ids.NewUUID()
		cmd, err := operator.NewCommand("events.definition.deploy", operator.Envelope{Principal: "root", Role: operator.RoleRoot, Scope: "global", Reason: "wave e5 native", SemanticKey: key.String()}, json.RawMessage(raw))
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
		scmd, err := operator.NewCommand("events.schedule", operator.Envelope{Principal: "root", Role: operator.RoleRoot, Scope: "global", Reason: "wave e5 native", SemanticKey: sKey.String()}, json.RawMessage(scheduleBody))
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

	// Verify MID 234 returns details for all 4 Wave E5 activities.
	found := map[int64]map[string]any{}
	for _, id := range waveE5AllIDs {
		found[id] = detailsOf(id)
	}

	// 1. Event 1018 (Point Exchange): record DailySignInKind fact -> 5 points -> exchange offer 10003 (cost 5, beginDay 0) via MID 231.
	tr, err = p.Begin(ctx, tx.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.factObserver.ObserveTx(ctx, tr, opPinned(rev), objective.Fact{
		PlayerID:          a.PlayerID,
		SourceDomain:      "i5.sign_in",
		SourceBusinessKey: "signin:wave-e5-test:1",
		Kind:              objective.DailySignInKind,
		Delta:             1,
	}); err != nil {
		_ = tr.Rollback(ctx)
		t.Fatalf("observe daily sign-in: %v", err)
	}
	if err := tr.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	resp1018 := f.reward.Dispatch(ctx, playtestRequestOp(a, 231, map[string]any{
		"activity_id": int64(1018),
		"award_id":    int64(10003),
	}, op()))
	if resp1018.HTTPStatus != http.StatusOK {
		t.Fatalf("1018 MID 231 failed: status=%d body=%#v", resp1018.HTTPStatus, resp1018.Body)
	}

	// 2. Event 1229 (Contract Exchange): grant hero stones for partner 10001001, exchange row 1 x1 via MID 3033.
	summons, err := f.content.SummonCatalogTx(ctx, p, rev)
	if err != nil {
		t.Fatalf("summon catalog: %v", err)
	}
	hero1, ok := summons.Hero(10001001)
	if !ok || hero1.StoneItemID <= 0 {
		t.Fatalf("missing stone ID for partner 10001001")
	}
	stoneID := hero1.StoneItemID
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
	seedGrant("e5-stones-and-crystals", []grant.Line{
		{Kind: grant.StackItem, ItemID: stoneID, Amount: 4},
		{Kind: grant.ScalarCurrency, ResourceKey: "crystal", Amount: 50000},
		{Kind: grant.ScalarCurrency, ResourceKey: "mana", Amount: 5000000},
	})
	resp1229 := f.stoneExchange.Dispatch(ctx, playtestRequestOp(a, 3033, map[string]any{
		"id":   int64(1),
		"time": int64(1),
	}, op()))
	if resp1229.HTTPStatus != http.StatusOK {
		t.Fatalf("1229 MID 3033 failed: status=%d body=%#v", resp1229.HTTPStatus, resp1229.Body)
	}
	body1229 := waveE1BReply(t, resp1229)
	award1229, ok := body1229["awards"].(map[string]any)
	if !ok || asInt64(award1229["table_id"]) != stoneexchange.NormalTicketID || asInt64(award1229["item_num"]) != 1 {
		t.Fatalf("1229 MID 3033 awards=%#v want single object table_id=%d item_num=1", body1229["awards"], stoneexchange.NormalTicketID)
	}

	// 3. Event 1180 (Secret Shop): buy all 5 normal slots via MID 2752, claim mission 10001 via MID 2759, refresh via MID 2753.
	rawItems := found[1180]["item_info"].([]any)
	if len(rawItems) != secretshop.Slots {
		t.Fatalf("1180 initial item_info len=%d want %d", len(rawItems), secretshop.Slots)
	}
	normalPrices := map[int64]int64{}
	for _, entry := range secretshop.Catalog().NormalPool {
		normalPrices[entry.ItemID] = entry.Price
	}
	for slot := int64(1); slot <= secretshop.NormalSlots; slot++ {
		cell := rawItems[slot-1].(map[string]any)
		itemID := asInt64(cell["item_id"])
		discount := asInt64(cell["discount"])
		cost := secretshop.Cost(normalPrices[itemID], discount)
		respBuy := f.secretShop.Dispatch(ctx, playtestRequestOp(a, 2752, map[string]any{
			"id":       slot,
			"cost":     cost,
			"item_id":  itemID,
			"use_item": int64(0),
		}, op()))
		if respBuy.HTTPStatus != http.StatusOK {
			t.Fatalf("1180 MID 2752 slot %d failed: status=%d body=%#v", slot, respBuy.HTTPStatus, respBuy.Body)
		}
	}
	respTask := f.secretShop.Dispatch(ctx, playtestRequestOp(a, 2759, map[string]any{
		"mission_id": int64(10001),
	}, op()))
	if respTask.HTTPStatus != http.StatusOK {
		t.Fatalf("1180 MID 2759 mission 10001 failed: status=%d body=%#v", respTask.HTTPStatus, respTask.Body)
	}
	respRefresh := f.secretShop.Dispatch(ctx, playtestRequestOp(a, 2753, map[string]any{}, op()))
	if respRefresh.HTTPStatus != http.StatusOK {
		t.Fatalf("1180 MID 2753 refresh failed: status=%d body=%#v", respRefresh.HTTPStatus, respRefresh.Body)
	}

	// 4. Event 1185 (Academy Supermarket): MID 2762 get cart, 2763 add slot 2 (hero Sonya) & slot 13 (item x2), 2766 remove 1 of slot 13, 2765 pay bill, 2764 clear cart.
	respCart0 := f.academyMarket.Dispatch(ctx, playtestRequestOp(a, 2762, map[string]any{}, op()))
	if respCart0.HTTPStatus != http.StatusOK {
		t.Fatalf("1185 MID 2762 failed: status=%d body=%#v", respCart0.HTTPStatus, respCart0.Body)
	}
	for _, add := range []struct {
		slot, num int64
		key       string
	}{
		{2, 1, "e5-1185-add-hero"},
		{13, 2, "e5-1185-add-pack"},
	} {
		r := f.academyMarket.Dispatch(ctx, playtestRequestOp(a, 2763, map[string]any{"slot_id": add.slot, "num": add.num}, op()))
		if r.HTTPStatus != http.StatusOK {
			t.Fatalf("1185 MID 2763 %s failed: status=%d body=%#v", add.key, r.HTTPStatus, r.Body)
		}
	}
	respDel := f.academyMarket.Dispatch(ctx, playtestRequestOp(a, 2766, map[string]any{"slot_id": int64(13), "num": int64(1)}, op()))
	if respDel.HTTPStatus != http.StatusOK {
		t.Fatalf("1185 MID 2766 failed: status=%d body=%#v", respDel.HTTPStatus, respDel.Body)
	}
	respPay := f.academyMarket.Dispatch(ctx, playtestRequestOp(a, 2765, map[string]any{}, op()))
	if respPay.HTTPStatus != http.StatusOK {
		t.Fatalf("1185 MID 2765 pay failed: status=%d body=%#v", respPay.HTTPStatus, respPay.Body)
	}
	respClear := f.academyMarket.Dispatch(ctx, playtestRequestOp(a, 2764, map[string]any{}, op()))
	if respClear.HTTPStatus != http.StatusOK {
		t.Fatalf("1185 MID 2764 clear failed: status=%d body=%#v", respClear.HTTPStatus, respClear.Body)
	}
}
