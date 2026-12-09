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
	appevents "gxb.local/backend/v2/internal/application/events"
	appeventswavee8f "gxb.local/backend/v2/internal/application/events/wavee8f"
	appgen "gxb.local/backend/v2/internal/application/generation"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/application/operator"
	eventscontent "gxb.local/backend/v2/internal/content/events"
	domainevents "gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/wavee8f"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/clock"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
	heroproj "gxb.local/backend/v2/internal/projection/hero"
	"gxb.local/backend/v2/internal/protocol/httpedge"
)

type waveE8FFixture struct {
	modules  appevents.Modules
	activity stockruntime.ActivityDispatcher
	reward   stockruntime.ActivityRewardDispatcher
}

var waveE8FAllIDs = []int64{d.PreorderActivityID, d.SaleActivityID}

// waveE8FServices builds the production constructors of both skin warm-up
// windows: the shared claim ledger, the commerceprivilege charge ledger and the
// pinned gift expansion.
func waveE8FServices(t *testing.T, p *pg.Pool) waveE8FFixture {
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
		HeroWire: heroproj.StockAwardHero}

	var modulesList []appevents.Module
	for _, activityID := range waveE8FAllIDs {
		modulesList = append(modulesList, appeventswavee8f.Module(appeventswavee8f.Child{
			ActivityID: activityID, Occurrences: eventstore.Store{}, Charges: commerceprivilegestore.Store{},
			Gifts: eventstore.ContentGifts{}, Entitlements: appevents.Entitlements{Claims: eventstore.Store{}, Grant: choiceGrant},
		}))
	}
	modules, err := appevents.NewModules(modulesList...)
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
	registrations := appevents.ActivityRegistrations(eventstore.Store{}, p, nil, modules, waveE8FAllIDs)
	registry, err := activitydirectory.NewRegistry(registrations, nil)
	if err != nil {
		t.Fatal(err)
	}
	runtime := activitydirectory.Runtime{Directory: activitydirectory.Directory{Registry: registry}, Time: pg.AuthoritativeTime{Queryer: p}}
	return waveE8FFixture{
		modules:  modules,
		activity: stockruntime.ActivityDispatcher{Service: runtime, Reads: runner, Levels: i4store.PlayerDirectoryReader{}},
		reward:   stockruntime.ActivityRewardDispatcher{Service: claims},
	}
}

func (f waveE8FFixture) forActor(a identity.ActorContext) waveE8FFixture {
	f.activity.Authority = playtestAuthority{a}
	f.reward.Authority = playtestAuthority{a}
	return f
}

// TestEventWaveE8FNative deploys and schedules both shipped skin warm-up
// definitions through the operator commands production uses, then proves the
// MID 234 details, the MID 231 claim, the inventory grant, an exact replay and
// the already-claimed refusal for each window.
func TestEventWaveE8FNative(t *testing.T) {
	p := pool(t)
	revision := installed(t, p)
	for _, activityID := range waveE8FAllIDs {
		extensionReset(t, p, activityID)
	}
	a := bornActor(t, p)
	exec(t, p, `DELETE FROM commerce_charge_events WHERE logical_server_id = $1`, int64(a.LogicalServerID))
	f := waveE8FServices(t, p).forActor(a)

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
	bodies := make(map[int64]json.RawMessage, len(waveE8FAllIDs))
	days := make(map[int64]int64, len(waveE8FAllIDs))
	for _, file := range files {
		definition, err := domainevents.ParseDefinition(file.Body)
		if err != nil {
			t.Fatalf("%s: %v", file.Name, err)
		}
		bodies[definition.ActivityID] = json.RawMessage(file.Body)
		days[definition.ActivityID] = definition.DefaultDays
	}
	start := time.Now().UTC().Add(-time.Hour).Format(time.RFC3339)
	for _, activityID := range waveE8FAllIDs {
		body, found := bodies[activityID]
		if !found {
			t.Fatalf("no shipped definition %d.json", activityID)
		}
		key, _ := ids.NewUUID()
		cmd, err := operator.NewCommand("events.definition.deploy", operator.Envelope{Principal: "root", Role: operator.RoleRoot, Scope: "global", Reason: "wave e8f native", SemanticKey: key.String()}, body)
		if err != nil {
			t.Fatal(err)
		}
		outcome, err := bus.Execute(ctx, cmd)
		if err != nil || outcome.State != operator.StateApplied {
			t.Fatalf("deploy %d: %v %s %s", activityID, err, outcome.State, outcome.Result)
		}
		payload, _ := json.Marshal(map[string]any{
			"activity_id": activityID, "logical_server_ids": []int64{int64(a.LogicalServerID)},
			"duration": fmt.Sprintf("%dh", days[activityID]*24), "start": start,
		})
		skey, _ := ids.NewUUID()
		scmd, err := operator.NewCommand("events.schedule", operator.Envelope{Principal: "root", Role: operator.RoleRoot, Scope: "global", Reason: "wave e8f native", SemanticKey: skey.String()}, json.RawMessage(payload))
		if err != nil {
			t.Fatal(err)
		}
		soutcome, err := bus.Execute(ctx, scmd)
		if err != nil || soutcome.State != operator.StateApplied {
			t.Fatalf("schedule %d: %v %s %s", activityID, err, soutcome.State, soutcome.Result)
		}
	}

	detailsOf := func(activityID int64) map[string]any {
		t.Helper()
		body := waveE1BReply(t, f.activity.Dispatch(ctx, playtestRequestOp(a, 234, map[string]any{"activity_id": activityID}, op())))
		if got := waveE8BNumber(t, body["table_id"]); got != activityID {
			t.Fatalf("MID 234 table_id = %d, want %d", got, activityID)
		}
		if got := waveE8BNumber(t, body["days"]); got != days[activityID] {
			t.Fatalf("MID 234(%d) days = %d, want %d", activityID, got, days[activityID])
		}
		details, _ := body["details"].(map[string]any)
		if details == nil {
			t.Fatalf("MID 234(%d) missing details: %#v", activityID, body)
		}
		return details
	}
	baseInfo := func(details map[string]any) map[string]any {
		t.Helper()
		base, _ := details["base_info"].(map[string]any)
		if base == nil {
			t.Fatalf("details carry no base_info: %#v", details)
		}
		return base
	}
	claim := func(activityID int64, at operation.Context) httpedge.Response {
		t.Helper()
		return f.reward.Dispatch(ctx, playtestRequestOp(a, 231, map[string]any{"activity_id": activityID}, at))
	}

	// 1189 before any charge: no popularity, no booking, no claim.
	details := detailsOf(d.PreorderActivityID)
	if waveE8BNumber(t, details["total_heat"]) != 0 || len(details) != 2 {
		t.Fatalf("1189 initial details = %#v", details)
	}
	base := baseInfo(details)
	if len(base) != 3 || waveE8BNumber(t, base["is_award"]) != 0 ||
		waveE8BNumber(t, base["is_order"]) != 0 || waveE8BNumber(t, base["total_charge"]) != 0 {
		t.Fatalf("1189 initial base_info = %#v", base)
	}
	requireRechargeRefused(t, claim(d.PreorderActivityID, op()))

	// A 500-diamond recharge books the skin (the booking needs 300) and adds
	// 3 popularity per diamond to the server.
	chargeTap(t, p, revision, a, 80001006, uuid().String())
	details = detailsOf(d.PreorderActivityID)
	if got := waveE8BNumber(t, details["total_heat"]); got != 1500 {
		t.Fatalf("1189 total_heat = %d, want 500*3: %#v", got, details)
	}
	base = baseInfo(details)
	if waveE8BNumber(t, base["total_charge"]) != 500 || waveE8BNumber(t, base["is_order"]) != 1 || waveE8BNumber(t, base["is_award"]) != 0 {
		t.Fatalf("1189 booked base_info = %#v", base)
	}

	// The pre-order claim grants gift 90094001 (50001807 and 120001154).
	first50001807 := waveE8AStackQuantity(t, p, a.PlayerID, 50001807)
	first120001154 := waveE8AStackQuantity(t, p, a.PlayerID, 120001154)
	preorderOp := op()
	firstPreorder := claim(d.PreorderActivityID, preorderOp)
	preorderBody := waveE1BReply(t, firstPreorder)
	if len(preorderBody) != 3 || preorderBody["awards"] == nil || preorderBody["base_info"] == nil {
		t.Fatalf("1189 reply fields = %#v", preorderBody)
	}
	awards := waveE8AAwards(t, preorderBody["awards"])
	if len(awards) != 2 {
		t.Fatalf("1189 awards = %#v", awards)
	}
	if _, amount := waveE8AAwardItem(t, awards, 50001807); amount != 1 {
		t.Fatalf("1189 award 50001807 = x%d", amount)
	}
	if _, amount := waveE8AAwardItem(t, awards, 120001154); amount != 1 {
		t.Fatalf("1189 award 120001154 = x%d", amount)
	}
	replyBase := baseInfo(preorderBody)
	if waveE8BNumber(t, replyBase["is_award"]) != 1 || waveE8BNumber(t, replyBase["is_order"]) != 1 || waveE8BNumber(t, replyBase["total_charge"]) != 500 {
		t.Fatalf("1189 reply base_info = %#v", replyBase)
	}
	if got := waveE8AStackQuantity(t, p, a.PlayerID, 50001807); got != first50001807+1 {
		t.Fatalf("1189 granted 50001807 = %d, want %d", got, first50001807+1)
	}
	if got := waveE8AStackQuantity(t, p, a.PlayerID, 120001154); got != first120001154+1 {
		t.Fatalf("1189 granted 120001154 = %d, want %d", got, first120001154+1)
	}
	details = detailsOf(d.PreorderActivityID)
	if waveE8BNumber(t, baseInfo(details)["is_award"]) != 1 || waveE8BNumber(t, details["total_heat"]) != 1500 {
		t.Fatalf("1189 after claim = %#v", details)
	}

	// The same operation replays the stored reply and grants nothing again;
	// a fresh operation is refused because the row is already claimed.
	replayPreorder := claim(d.PreorderActivityID, preorderOp)
	if replayPreorder.HTTPStatus != http.StatusOK || !reflect.DeepEqual(replayPreorder.Body, firstPreorder.Body) {
		t.Fatalf("1189 replay status=%d body=%#v first=%#v", replayPreorder.HTTPStatus, replayPreorder.Body, firstPreorder.Body)
	}
	if got := waveE8AStackQuantity(t, p, a.PlayerID, 120001154); got != first120001154+1 {
		t.Fatalf("1189 replay granted again: %d", got)
	}
	requireRechargeRefused(t, claim(d.PreorderActivityID, op()))

	// 1190 reads the pre-order popularity (1500 -> 0.7) and the booking
	// discount (600); the player's 500 charged diamonds are below the 2401 price.
	details = detailsOf(d.SaleActivityID)
	if len(details) != 3 || details["server_discount"] != 0.7 || waveE8BNumber(t, details["preorder_discount"]) != 600 {
		t.Fatalf("1190 details = %#v", details)
	}
	saleBase := baseInfo(details)
	if len(saleBase) != 2 || waveE8BNumber(t, saleBase["is_award"]) != 0 || waveE8BNumber(t, saleBase["charge"]) != 500 {
		t.Fatalf("1190 base_info = %#v", saleBase)
	}
	requireRechargeRefused(t, claim(d.SaleActivityID, op()))

	// A 10000-diamond recharge raises the server to the top tier and the
	// player's sale charge to 10500, above floor(4288*0.6)-600 = 1972.
	chargeTap(t, p, revision, a, 80001002, uuid().String())
	details = detailsOf(d.SaleActivityID)
	if details["server_discount"] != 0.6 || waveE8BNumber(t, details["preorder_discount"]) != 600 ||
		waveE8BNumber(t, baseInfo(details)["charge"]) != 10500 {
		t.Fatalf("1190 after recharge = %#v", details)
	}

	// The sale claim grants gift 90094002 (the skin 50001806).
	skinBefore := waveE8AStackQuantity(t, p, a.PlayerID, 50001806)
	saleOp := op()
	firstSale := claim(d.SaleActivityID, saleOp)
	saleBody := waveE1BReply(t, firstSale)
	if len(saleBody) != 3 || saleBody["awards"] == nil || saleBody["base_info"] == nil {
		t.Fatalf("1190 reply fields = %#v", saleBody)
	}
	saleAwards := waveE8AAwards(t, saleBody["awards"])
	if len(saleAwards) != 1 {
		t.Fatalf("1190 awards = %#v", saleAwards)
	}
	if item, amount := waveE8AAwardItem(t, saleAwards, 50001806); item != 50001806 || amount != 1 {
		t.Fatalf("1190 award = %d x%d", item, amount)
	}
	saleReplyBase := baseInfo(saleBody)
	if len(saleReplyBase) != 2 || waveE8BNumber(t, saleReplyBase["is_award"]) != 1 || waveE8BNumber(t, saleReplyBase["charge"]) != 10500 {
		t.Fatalf("1190 reply base_info = %#v", saleReplyBase)
	}
	if got := waveE8AStackQuantity(t, p, a.PlayerID, 50001806); got != skinBefore+1 {
		t.Fatalf("1190 granted skin = %d, want %d", got, skinBefore+1)
	}
	details = detailsOf(d.SaleActivityID)
	if waveE8BNumber(t, baseInfo(details)["is_award"]) != 1 {
		t.Fatalf("1190 after claim = %#v", details)
	}
	replaySale := claim(d.SaleActivityID, saleOp)
	if replaySale.HTTPStatus != http.StatusOK || !reflect.DeepEqual(replaySale.Body, firstSale.Body) {
		t.Fatalf("1190 replay status=%d body=%#v first=%#v", replaySale.HTTPStatus, replaySale.Body, firstSale.Body)
	}
	if got := waveE8AStackQuantity(t, p, a.PlayerID, 50001806); got != skinBefore+1 {
		t.Fatalf("1190 replay granted again: %d", got)
	}
	requireRechargeRefused(t, claim(d.SaleActivityID, op()))
}
