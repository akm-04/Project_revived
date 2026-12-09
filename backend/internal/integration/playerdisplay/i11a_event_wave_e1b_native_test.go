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
	appeventsgrowthfund "gxb.local/backend/v2/internal/application/events/growthfund"
	appeventsonlinegift "gxb.local/backend/v2/internal/application/events/onlinegift"
	appgen "gxb.local/backend/v2/internal/application/generation"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/application/operator"
	dg "gxb.local/backend/v2/internal/domain/events/growthfund"
	do "gxb.local/backend/v2/internal/domain/events/onlinegift"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/clock"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/tx"
	heroproj "gxb.local/backend/v2/internal/projection/hero"
	"gxb.local/backend/v2/internal/protocol/httpedge"
	"gxb.local/backend/v2/internal/protocol/replyconformance"
)

type waveE1BFixture struct {
	growth   *appeventsgrowthfund.Child
	online   *appeventsonlinegift.Child
	modules  appevents.Modules
	reward   stockruntime.ActivityRewardDispatcher
	buy      stockruntime.GrowthFundDispatcher
	activity stockruntime.ActivityDispatcher
}

func waveE1BServices(t *testing.T, p *pg.Pool) waveE1BFixture {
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
	growth := &appeventsgrowthfund.Child{
		Store: eventstore.Store{}, Claims: eventstore.Store{}, Levels: i4store.PlayerDirectoryReader{},
		Privileges: privilegeProvider(p), Gifts: eventstore.ContentGifts{},
		Debiter:      appi5.MaterialCostDebiter{Store: values, Content: content},
		Entitlements: appevents.Entitlements{Claims: eventstore.Store{}, Grant: grant},
	}
	online := &appeventsonlinegift.Child{
		Store: eventstore.Store{}, Levels: i4store.PlayerDirectoryReader{},
		Gifts: eventstore.ContentGifts{}, Grant: grant,
	}
	modules, err := appevents.NewModules(append(appevents.CoreModules(),
		appeventsgrowthfund.Module(growth), appeventsonlinegift.Module(online))...)
	if err != nil {
		t.Fatal(err)
	}
	mutations := appevents.MutationRunner{
		Timed:  appgen.TimedRunner{Binder: appgen.Binder{Time: pg.AuthoritativeTime{Queryer: p}}, Runner: runner},
		Events: eventstore.Store{}, Fence: values, Players: i4store.PlayerRootLocker{},
		Receipts: receipts, ReceiptRead: kernelstore.Reader{Queryer: p}, Modules: modules,
	}
	growth.Mutations = &mutations
	claims, err := appevents.NewClaimService(appevents.ClaimService{
		Runner: runner, Store: eventstore.Store{}, Fence: values, Players: i4store.PlayerRootLocker{},
		Levels: i4store.PlayerDirectoryReader{}, Content: content, Modules: modules, Mutations: mutations,
		ChoiceGrant: grant,
	})
	if err != nil {
		t.Fatal(err)
	}
	registrations := appevents.ActivityRegistrations(eventstore.Store{}, p, nil, modules, []int64{dg.ActivityID, do.ActivityID})
	registry, err := activitydirectory.NewRegistry(registrations, nil)
	if err != nil {
		t.Fatal(err)
	}
	runtime := activitydirectory.Runtime{Directory: activitydirectory.Directory{Registry: registry}, Time: pg.AuthoritativeTime{Queryer: p}}
	return waveE1BFixture{
		growth: growth, online: online, modules: modules,
		reward:   stockruntime.ActivityRewardDispatcher{Service: claims},
		buy:      stockruntime.GrowthFundDispatcher{Service: growth},
		activity: stockruntime.ActivityDispatcher{Service: runtime, Reads: runner, Levels: i4store.PlayerDirectoryReader{}},
	}
}

func (fixture waveE1BFixture) forActor(a identity.ActorContext) waveE1BFixture {
	fixture.reward.Authority = playtestAuthority{a}
	fixture.buy.Authority = playtestAuthority{a}
	fixture.activity.Authority = playtestAuthority{a}
	return fixture
}

func waveE1BCommands(t *testing.T, p *pg.Pool) appevents.Commands {
	t.Helper()
	hooks, err := appevents.NewHookRegistry()
	if err != nil {
		t.Fatal(err)
	}
	fixture := waveE1BServices(t, p)
	return appevents.Commands{Store: eventstore.Store{}, Coverage: eventsCoverage{}, Gifts: eventstore.ContentGifts{},
		Catalogue: eventstore.ContentCatalogue{}, Hooks: hooks, DisplayUnsafe: appevents.DisplayUnsafeActivities{},
		Content: contentstore.Store{Queryer: p}, Modules: fixture.modules}
}

func deployWaveE1BDefinition(t *testing.T, p *pg.Pool, name string, activityID int64) {
	t.Helper()
	raw, err := os.ReadFile("../../../internal/content/events/definitions/" + name)
	if err != nil {
		t.Fatal(err)
	}
	bus := operator.Bus{Runner: tx.Runner{DB: p}, Clock: clock.System{}, Store: operatorstore.Store{}, Handlers: waveE1BCommands(t, p).Handlers()}
	key, _ := ids.NewUUID()
	command, err := operator.NewCommand("events.definition.deploy", operator.Envelope{Principal: "root", Role: operator.RoleRoot, Scope: "global", Reason: "i11a event wave e1b native", SemanticKey: key.String()}, json.RawMessage(raw))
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

func scheduleWaveE1B(t *testing.T, p *pg.Pool, activityID int64, start time.Time) {
	t.Helper()
	commands := waveE1BCommands(t, p)
	bus := operator.Bus{Runner: tx.Runner{DB: p}, Clock: clock.System{}, Store: operatorstore.Store{}, Handlers: commands.Handlers()}
	payload, _ := json.Marshal(map[string]any{"activity_id": activityID, "logical_server_ids": []int64{1}, "duration": "permanent", "start": start.UTC().Format(time.RFC3339)})
	key, _ := ids.NewUUID()
	command, err := operator.NewCommand("events.schedule", operator.Envelope{Principal: "root", Role: operator.RoleRoot, Scope: "global", Reason: "i11a event wave e1b native", SemanticKey: key.String()}, json.RawMessage(payload))
	if err != nil {
		t.Fatal(err)
	}
	outcome, err := bus.Execute(ctx, command)
	if err != nil {
		t.Fatal(err)
	}
	if outcome.State != operator.StateApplied && !strings.Contains(string(outcome.Result), appevents.CodeOverlap) {
		t.Fatalf("schedule %d: %s %s", activityID, outcome.State, outcome.Result)
	}
}

func waveE1BOccurrence(t *testing.T, p *pg.Pool, server identity.LogicalServerID, activityID int64) int64 {
	t.Helper()
	var id int64
	if err := p.Raw().QueryRow(ctx, "SELECT id FROM event_occurrences WHERE logical_server_id=$1 AND activity_id=$2 AND settled_at IS NULL ORDER BY id DESC LIMIT 1", int64(server), activityID).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func waveE1BReply(t *testing.T, response httpedge.Response) map[string]any {
	t.Helper()
	if response.HTTPStatus != http.StatusOK {
		t.Fatalf("expected 200, got %d %#v cause=%v", response.HTTPStatus, response.Body, response.Cause)
	}
	return response.Body
}

func waveE1BNumber(t *testing.T, value any) int64 {
	t.Helper()
	switch number := value.(type) {
	case float64:
		return int64(number)
	case int64:
		return number
	case json.Number:
		parsed, err := number.Int64()
		if err != nil {
			t.Fatalf("reply number = %#v: %v", value, err)
		}
		return parsed
	default:
		t.Fatalf("reply number = %#v", value)
		return 0
	}
}

func waveE1BAwards(t *testing.T, value any) []map[string]any {
	t.Helper()
	switch awards := value.(type) {
	case []any:
		out := make([]map[string]any, 0, len(awards))
		for _, award := range awards {
			row, ok := award.(map[string]any)
			if !ok {
				t.Fatalf("award row = %#v", award)
			}
			out = append(out, row)
		}
		return out
	case []map[string]any:
		return awards
	default:
		t.Fatalf("awards = %#v", value)
		return nil
	}
}

func waveE1BCrystalBalance(t *testing.T, p *pg.Pool, a identity.ActorContext) int64 {
	t.Helper()
	var amount int64
	if err := p.Raw().QueryRow(ctx, "SELECT amount FROM player_currency_balances WHERE player_id=$1 AND resource_key='crystal'", int64(a.PlayerID)).Scan(&amount); err != nil {
		t.Fatal(err)
	}
	return amount
}

func setDirectoryLevel(t *testing.T, p *pg.Pool, a identity.ActorContext, level int64) {
	t.Helper()
	exec(t, p, "UPDATE player_directory_profiles SET lev=$2 WHERE player_id=$1", int64(a.PlayerID), level)
}

func waveE1BPurge(t *testing.T, p *pg.Pool, occurrenceID int64, purge func() (int64, error)) {
	t.Helper()
	exec(t, p, "UPDATE event_occurrences SET settled_at=clock_timestamp()-interval '16 days' WHERE id=$1", occurrenceID)
	if _, err := purge(); err != nil {
		t.Fatal(err)
	}
}

func TestEventGrowthFundNative(t *testing.T) {
	p := pool(t)
	rev := installed(t, p)
	deployWaveE1BDefinition(t, p, "1004.json", dg.ActivityID)
	scheduleWaveE1B(t, p, dg.ActivityID, time.Now().UTC().Add(-time.Hour))
	a := privilegeActor(t, p, rev)
	exec(t, p, "UPDATE player_currency_balances SET amount=5000 WHERE player_id=$1 AND resource_key='crystal'", int64(a.PlayerID))
	if _, err := privilegeService(p, p).ImportManual(ctx, authority(), importQ(a, uuid().String(), 3000), op()); err != nil {
		t.Fatalf("VIP import: %v", err)
	}
	setDirectoryLevel(t, p, a, 14)
	fixture := waveE1BServices(t, p).forActor(a)
	occurrenceID := waveE1BOccurrence(t, p, a.LogicalServerID, dg.ActivityID)

	details := waveE1BReply(t, fixture.activity.Dispatch(ctx, playtestRequestOp(a, 234, map[string]any{"activity_id": dg.ActivityID}, op())))["details"].(map[string]any)
	if details["is_buy"] != int64(0) || details["is_awards"] != "0|0|0|0|0|0|0" {
		t.Fatalf("details before buy = %#v", details)
	}

	if refused := fixture.reward.Dispatch(ctx, playtestRequestOp(a, 231, map[string]any{"activity_id": dg.ActivityID, "award_id": int64(1)}, op())); refused.HTTPStatus != http.StatusConflict {
		t.Fatalf("claim before buy = %d %#v", refused.HTTPStatus, refused.Body)
	}

	before := waveE1BCrystalBalance(t, p, a)
	buyOp := op()
	waveE1BReply(t, fixture.buy.Dispatch(ctx, playtestRequestOp(a, 232, map[string]any{}, buyOp)))
	if after := waveE1BCrystalBalance(t, p, a); before-after != dg.FundPrice {
		t.Fatalf("crystal %d -> %d, want debit %d", before, after, dg.FundPrice)
	}
	waveE1BReply(t, fixture.buy.Dispatch(ctx, playtestRequestOp(a, 232, map[string]any{}, buyOp)))
	if after := waveE1BCrystalBalance(t, p, a); after != before-dg.FundPrice {
		t.Fatalf("buy replay debited again: %d", after)
	}
	if refused := fixture.buy.Dispatch(ctx, playtestRequestOp(a, 232, map[string]any{}, op())); refused.HTTPStatus != http.StatusConflict {
		t.Fatalf("second buy = %d %#v", refused.HTTPStatus, refused.Body)
	}
	details = waveE1BReply(t, fixture.activity.Dispatch(ctx, playtestRequestOp(a, 234, map[string]any{"activity_id": dg.ActivityID}, op())))["details"].(map[string]any)
	if details["is_buy"] != int64(1) {
		t.Fatalf("details after buy = %#v", details)
	}

	if refused := fixture.reward.Dispatch(ctx, playtestRequestOp(a, 231, map[string]any{"activity_id": dg.ActivityID, "award_id": int64(1)}, op())); refused.HTTPStatus != http.StatusConflict {
		t.Fatalf("level 14 claim = %d %#v", refused.HTTPStatus, refused.Body)
	}
	setDirectoryLevel(t, p, a, 75)
	firstOp := op()
	first := waveE1BReply(t, fixture.reward.Dispatch(ctx, playtestRequestOp(a, 231, map[string]any{"activity_id": dg.ActivityID, "award_id": int64(1)}, firstOp)))
	if len(waveE1BAwards(t, first["awards"])) == 0 {
		t.Fatalf("tier 1 awards = %#v", first["awards"])
	}
	replyconformance.Check(t, 231, first)
	replay := waveE1BReply(t, fixture.reward.Dispatch(ctx, playtestRequestOp(a, 231, map[string]any{"activity_id": dg.ActivityID, "award_id": int64(1)}, firstOp)))
	if waveE1BNumber(t, int64(len(waveE1BAwards(t, replay["awards"])))) != waveE1BNumber(t, int64(len(waveE1BAwards(t, first["awards"])))) {
		t.Fatalf("tier 1 replay mismatch: first=%#v replay=%#v", first, replay)
	}
	for award := int64(2); award <= dg.RowCount; award++ {
		body := waveE1BReply(t, fixture.reward.Dispatch(ctx, playtestRequestOp(a, 231, map[string]any{"activity_id": dg.ActivityID, "award_id": award}, op())))
		if len(waveE1BAwards(t, body["awards"])) == 0 {
			t.Fatalf("tier %d awards = %#v", award, body["awards"])
		}
	}
	details = waveE1BReply(t, fixture.activity.Dispatch(ctx, playtestRequestOp(a, 234, map[string]any{"activity_id": dg.ActivityID}, op())))["details"].(map[string]any)
	if details["is_awards"] != "1|1|1|1|1|1|1" {
		t.Fatalf("details after all claims = %#v", details)
	}

	lowVIP := actor(t, p)
	exec(t, p, "UPDATE player_currency_balances SET amount=5000 WHERE player_id=$1 AND resource_key='crystal'", int64(lowVIP.PlayerID))
	setDirectoryLevel(t, p, lowVIP, 75)
	lowVIPFixture := waveE1BServices(t, p).forActor(lowVIP)
	if refused := lowVIPFixture.buy.Dispatch(ctx, playtestRequestOp(lowVIP, 232, map[string]any{}, op())); refused.HTTPStatus != http.StatusConflict {
		t.Fatalf("VIP 0 buy = %d %#v", refused.HTTPStatus, refused.Body)
	}

	lowLevel := privilegeActor(t, p, rev)
	exec(t, p, "UPDATE player_currency_balances SET amount=5000 WHERE player_id=$1 AND resource_key='crystal'", int64(lowLevel.PlayerID))
	if _, err := privilegeService(p, p).ImportManual(ctx, authority(), importQ(lowLevel, uuid().String(), 3000), op()); err != nil {
		t.Fatalf("low level VIP import: %v", err)
	}
	lowLevelFixture := waveE1BServices(t, p).forActor(lowLevel)
	if refused := lowLevelFixture.buy.Dispatch(ctx, playtestRequestOp(lowLevel, 232, map[string]any{}, op())); refused.HTTPStatus != http.StatusConflict {
		t.Fatalf("level 1 buy = %d %#v", refused.HTTPStatus, refused.Body)
	}

	waveE1BPurge(t, p, occurrenceID, func() (int64, error) {
		transaction, err := p.Begin(ctx, tx.Options{Isolation: tx.Serializable})
		if err != nil {
			t.Fatal(err)
		}
		defer transaction.Rollback(ctx)
		removed, err := fixture.growth.PurgeMinigameTx(ctx, transaction, time.Now().UTC(), 100)
		if err != nil {
			return 0, err
		}
		return removed, transaction.Commit(ctx)
	})
	var remaining int64
	if err := p.Raw().QueryRow(ctx, "SELECT count(*) FROM event_growthfund_state WHERE occurrence_id=$1", occurrenceID).Scan(&remaining); err != nil {
		t.Fatal(err)
	}
	if remaining != 0 {
		t.Fatalf("purge left %d growth fund rows", remaining)
	}
}

func TestEventOnlineGiftNative(t *testing.T) {
	p := pool(t)
	installed(t, p)
	deployWaveE1BDefinition(t, p, "1029.json", do.ActivityID)
	scheduleWaveE1B(t, p, do.ActivityID, time.Now().UTC().Add(-2*time.Hour))
	a := actor(t, p)
	setDirectoryLevel(t, p, a, 75)
	fixture := waveE1BServices(t, p).forActor(a)
	occurrenceID := waveE1BOccurrence(t, p, a.LogicalServerID, do.ActivityID)

	details := waveE1BReply(t, fixture.activity.Dispatch(ctx, playtestRequestOp(a, 234, map[string]any{"activity_id": do.ActivityID}, op())))["details"].(map[string]any)
	if details["gift_times"] != int64(0) || details["award_time"] == int64(0) || details["server_time"] == int64(0) {
		t.Fatalf("initial details = %#v", details)
	}

	lowLevel := actor(t, p)
	lowLevelFixture := waveE1BServices(t, p).forActor(lowLevel)
	if refused := lowLevelFixture.reward.Dispatch(ctx, playtestRequestOp(lowLevel, 231, map[string]any{"activity_id": do.ActivityID, "award_id": int64(90001063)}, op())); refused.HTTPStatus != http.StatusConflict {
		t.Fatalf("level 1 claim = %d %#v", refused.HTTPStatus, refused.Body)
	}

	if refused := fixture.reward.Dispatch(ctx, playtestRequestOp(a, 231, map[string]any{"activity_id": do.ActivityID, "award_id": int64(90001064)}, op())); refused.HTTPStatus != http.StatusConflict {
		t.Fatalf("out of order claim = %d %#v", refused.HTTPStatus, refused.Body)
	}

	firstOp := op()
	first := waveE1BReply(t, fixture.reward.Dispatch(ctx, playtestRequestOp(a, 231, map[string]any{"activity_id": do.ActivityID, "award_id": int64(90001063)}, firstOp)))
	if len(waveE1BAwards(t, first["awards"])) == 0 || waveE1BNumber(t, first["gift_times"]) != 1 ||
		waveE1BNumber(t, first["award_time"]) == 0 || waveE1BNumber(t, first["server_time"]) == 0 {
		t.Fatalf("first claim = %#v", first)
	}
	replyconformance.Check(t, 231, first)
	replay := waveE1BReply(t, fixture.reward.Dispatch(ctx, playtestRequestOp(a, 231, map[string]any{"activity_id": do.ActivityID, "award_id": int64(90001063)}, firstOp)))
	if waveE1BNumber(t, replay["gift_times"]) != waveE1BNumber(t, first["gift_times"]) ||
		waveE1BNumber(t, replay["award_time"]) != waveE1BNumber(t, first["award_time"]) ||
		waveE1BNumber(t, replay["server_time"]) != waveE1BNumber(t, first["server_time"]) {
		t.Fatalf("replay mismatch: first=%#v replay=%#v", first, replay)
	}

	for tier := 2; tier <= int(do.RowCount); tier++ {
		exec(t, p, "UPDATE event_onlinegift_state SET award_time=clock_timestamp()-interval '1 second' - ($3 * interval '1 second') WHERE player_id=$1 AND occurrence_id=$2", int64(a.PlayerID), occurrenceID, do.Rows()[tier-1].Seconds)
		body := waveE1BReply(t, fixture.reward.Dispatch(ctx, playtestRequestOp(a, 231, map[string]any{"activity_id": do.ActivityID, "award_id": do.Rows()[tier-1].GiftID}, op())))
		if len(waveE1BAwards(t, body["awards"])) == 0 || waveE1BNumber(t, body["gift_times"]) != int64(tier) {
			t.Fatalf("tier %d claim = %#v", tier, body)
		}
	}
	if refused := fixture.reward.Dispatch(ctx, playtestRequestOp(a, 231, map[string]any{"activity_id": do.ActivityID, "award_id": int64(90001066)}, op())); refused.HTTPStatus != http.StatusConflict {
		t.Fatalf("fifth claim = %d %#v", refused.HTTPStatus, refused.Body)
	}
	details = waveE1BReply(t, fixture.activity.Dispatch(ctx, playtestRequestOp(a, 234, map[string]any{"activity_id": do.ActivityID}, op())))["details"].(map[string]any)
	if details["gift_times"] != int64(4) {
		t.Fatalf("details after claims = %#v", details)
	}

	waveE1BPurge(t, p, occurrenceID, func() (int64, error) {
		transaction, err := p.Begin(ctx, tx.Options{Isolation: tx.Serializable})
		if err != nil {
			t.Fatal(err)
		}
		defer transaction.Rollback(ctx)
		removed, err := fixture.online.PurgeMinigameTx(ctx, transaction, time.Now().UTC(), 100)
		if err != nil {
			return 0, err
		}
		return removed, transaction.Commit(ctx)
	})
	var remaining int64
	if err := p.Raw().QueryRow(ctx, "SELECT count(*) FROM event_onlinegift_state WHERE occurrence_id=$1", occurrenceID).Scan(&remaining); err != nil {
		t.Fatal(err)
	}
	if remaining != 0 {
		t.Fatalf("purge left %d online gift rows", remaining)
	}
}
