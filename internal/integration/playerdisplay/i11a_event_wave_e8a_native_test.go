//go:build postgres

package playerdisplay_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"reflect"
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
	appeventssevenlogin "gxb.local/backend/v2/internal/application/events/sevenlogin"
	appeventswavee8a "gxb.local/backend/v2/internal/application/events/wavee8a"
	appgen "gxb.local/backend/v2/internal/application/generation"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/application/operator"
	d "gxb.local/backend/v2/internal/domain/events/wavee8a"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/clock"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/tx"
	heroproj "gxb.local/backend/v2/internal/projection/hero"
)

type waveE8AFixture struct {
	modules  appevents.Modules
	activity stockruntime.ActivityDispatcher
	reward   stockruntime.ActivityRewardDispatcher
}

var waveE8AAllIDs = []int64{1034, 1043, 1048}

func waveE8AServices(t *testing.T, p *pg.Pool) waveE8AFixture {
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
	for _, activityID := range waveE8AAllIDs {
		child := &appeventswavee8a.Child{
			ActivityID: activityID,
			Store:      eventstore.Store{}, Claims: eventstore.Store{}, Gifts: eventstore.ContentGifts{},
			Entitlements: appevents.Entitlements{Claims: eventstore.Store{}, Grant: choiceGrant},
		}
		modulesList = append(modulesList, appeventswavee8a.Module(child))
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
	registrations := appevents.ActivityRegistrations(eventstore.Store{}, p, nil, modules, waveE8AAllIDs)
	registry, err := activitydirectory.NewRegistry(registrations, nil)
	if err != nil {
		t.Fatal(err)
	}
	runtime := activitydirectory.Runtime{Directory: activitydirectory.Directory{Registry: registry}, Time: pg.AuthoritativeTime{Queryer: p}}
	return waveE8AFixture{
		modules:  modules,
		activity: stockruntime.ActivityDispatcher{Service: runtime, Reads: runner, Levels: i4store.PlayerDirectoryReader{}},
		reward:   stockruntime.ActivityRewardDispatcher{Service: claims},
	}
}

func (f waveE8AFixture) forActor(a identity.ActorContext) waveE8AFixture {
	f.activity.Authority = playtestAuthority{a}
	f.reward.Authority = playtestAuthority{a}
	return f
}

func TestEventWaveE8ANative(t *testing.T) {
	p := pool(t)
	_ = installed(t, p)
	a := bornActor(t, p)
	f := waveE8AServices(t, p).forActor(a)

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
	for _, id := range waveE8AAllIDs {
		raw, err := os.ReadFile(fmt.Sprintf("../../../internal/content/events/definitions/%d.json", id))
		if err != nil {
			t.Fatalf("read %d.json: %v", id, err)
		}
		key, _ := ids.NewUUID()
		cmd, err := operator.NewCommand("events.definition.deploy", operator.Envelope{Principal: "root", Role: operator.RoleRoot, Scope: "global", Reason: "wave e8a native", SemanticKey: key.String()}, json.RawMessage(raw))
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
		payload, _ := json.Marshal(map[string]any{"activity_id": id, "logical_server_ids": []int64{1}, "duration": "30d", "start": time.Now().UTC().Add(-time.Hour).Format(time.RFC3339)})
		skey, _ := ids.NewUUID()
		scmd, err := operator.NewCommand("events.schedule", operator.Envelope{Principal: "root", Role: operator.RoleRoot, Scope: "global", Reason: "wave e8a native", SemanticKey: skey.String()}, json.RawMessage(payload))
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

	occurrenceID := func(activityID int64) int64 {
		t.Helper()
		var id int64
		if err := p.Raw().QueryRow(ctx, "SELECT id FROM event_occurrences WHERE activity_id=$1 AND logical_server_id=1 ORDER BY id DESC LIMIT 1", activityID).Scan(&id); err != nil {
			t.Fatalf("occurrence %d: %v", activityID, err)
		}
		return id
	}
	setLoginDay := func(activityID int64, day int64) {
		t.Helper()
		exec(t, p, "INSERT INTO event_sevenlogin_state(occurrence_id,player_id,login_days,last_login_day,updated_at)VALUES($1,$2,$3,current_date,clock_timestamp()) ON CONFLICT(occurrence_id,player_id) DO UPDATE SET login_days=excluded.login_days,updated_at=excluded.updated_at", occurrenceID(activityID), int64(a.PlayerID), day)
	}
	detailsOf := func(activityID int64) map[string]any {
		t.Helper()
		body := waveE1BReply(t, f.activity.Dispatch(ctx, playtestRequestOp(a, 234, map[string]any{"activity_id": activityID}, op())))
		details, _ := body["details"].(map[string]any)
		if details == nil {
			t.Fatalf("MID 234(%d) missing details: %#v", activityID, body)
		}
		return details
	}
	// Prove the shared sevenlogin LoginReconciler (wired in main_postgres.go
	// ExtraActivityIDs) advances 1034, 1043, and 1048 across the 05:00 GMT+8
	// boundary without double-counting within the same game day.
	reconciler := appeventssevenlogin.LoginReconciler{
		Store:            eventstore.Store{},
		Events:           eventstore.Store{},
		Players:          i4store.PlayerRootLocker{},
		ExtraActivityIDs: waveE8AAllIDs,
	}
	reconcileAt := func(at time.Time) {
		t.Helper()
		tr, err := p.Begin(ctx, tx.Options{})
		if err != nil {
			t.Fatalf("begin tx: %v", err)
		}
		defer tr.Rollback(ctx)
		if err := reconciler.ReconcileCharacterLogin(ctx, tr, a, op(), at); err != nil {
			t.Fatalf("reconcile login at %s: %v", at.Format(time.RFC3339), err)
		}
		if err := tr.Commit(ctx); err != nil {
			t.Fatalf("commit tx: %v", err)
		}
	}
	loginDays := func(activityID int64) int64 {
		t.Helper()
		var days int64
		if err := p.Raw().QueryRow(ctx, "SELECT login_days FROM event_sevenlogin_state WHERE occurrence_id=$1 AND player_id=$2", occurrenceID(activityID), int64(a.PlayerID)).Scan(&days); err != nil {
			t.Fatalf("login_days %d: %v", activityID, err)
		}
		return days
	}
	gmt8 := time.FixedZone("GMT+8", 8*3600)
	nowGMT8 := time.Now().In(gmt8)
	// Pick a timestamp on the next 05:00 GMT+8 boundary inside the 30d window:
	// beforeBoundary (04:30) and sameDay (04:45) share one game day;
	// afterBoundary (05:05) crosses into the next game day.
	nextDay := time.Date(nowGMT8.Year(), nowGMT8.Month(), nowGMT8.Day()+1, 4, 30, 0, 0, gmt8)
	reconcileAt(nextDay)
	reconcileAt(nextDay.Add(15 * time.Minute))
	for _, id := range waveE8AAllIDs {
		if got := loginDays(id); got != 1 {
			t.Fatalf("reconciler same-day login_days(%d) = %d, want 1", id, got)
		}
	}
	reconcileAt(nextDay.Add(35 * time.Minute))
	for _, id := range waveE8AAllIDs {
		if got := loginDays(id); got != 2 {
			t.Fatalf("reconciler across 05:00 GMT+8 login_days(%d) = %d, want 2", id, got)
		}
	}

	// 1034: one counted login day, the gift id as award_id, the item grant, a
	// same-operation replay and the day-2 unlock.
	setLoginDay(d.SpringLoginActivityID, 1)
	details := detailsOf(d.SpringLoginActivityID)
	if waveE8ANumber(t, details["award_count"]) != 0 || waveE8ANumber(t, details["can_award"]) != 1 || waveE8ANumber(t, details["is_awarded"]) != 0 {
		t.Fatalf("1034 before claim = %#v", details)
	}
	stackBefore := waveE8AStackQuantity(t, p, a.PlayerID, 50001009)
	springOp := op()
	firstSpring := f.reward.Dispatch(ctx, playtestRequestOp(a, 231, map[string]any{"activity_id": 1034, "award_id": 90006001}, springOp))
	springBody := waveE1BReply(t, firstSpring)
	springAwards := waveE8AAwards(t, springBody["awards"])
	if len(springAwards) != 3 {
		t.Fatalf("1034 awards = %#v", springAwards)
	}
	springItem, springAmount := waveE8AAwardItem(t, springAwards, 50001009)
	if springItem != 50001009 || springAmount != 2 {
		t.Fatalf("1034 award item = %d x%d, want 50001009 x2", springItem, springAmount)
	}
	if got := waveE8AStackQuantity(t, p, a.PlayerID, 50001009); got != stackBefore+2 {
		t.Fatalf("1034 granted stack = %d, want %d", got, stackBefore+2)
	}
	details = detailsOf(d.SpringLoginActivityID)
	if waveE8ANumber(t, details["award_count"]) != 1 || waveE8ANumber(t, details["can_award"]) != 0 || waveE8ANumber(t, details["is_awarded"]) != 1 {
		t.Fatalf("1034 after claim = %#v", details)
	}
	replaySpring := f.reward.Dispatch(ctx, playtestRequestOp(a, 231, map[string]any{"activity_id": 1034, "award_id": 90006001}, springOp))
	if replaySpring.HTTPStatus != http.StatusOK || !reflect.DeepEqual(replaySpring.Body, firstSpring.Body) {
		t.Fatalf("1034 replay status=%d body=%#v first=%#v", replaySpring.HTTPStatus, replaySpring.Body, firstSpring.Body)
	}
	if got := waveE8AStackQuantity(t, p, a.PlayerID, 50001009); got != stackBefore+2 {
		t.Fatalf("1034 replay granted again: %d", got)
	}
	if resp := f.reward.Dispatch(ctx, playtestRequestOp(a, 231, map[string]any{"activity_id": 1034, "award_id": 90006002}, op())); resp.HTTPStatus == http.StatusOK {
		t.Fatalf("1034 day-2 gift before day 2 should be refused: %#v", resp.Body)
	}
	if resp := f.reward.Dispatch(ctx, playtestRequestOp(a, 231, map[string]any{"activity_id": 1034}, op())); resp.HTTPStatus == http.StatusOK {
		t.Fatalf("1034 without award_id should be refused: %#v", resp.Body)
	}
	setLoginDay(d.SpringLoginActivityID, 2)
	details = detailsOf(d.SpringLoginActivityID)
	if waveE8ANumber(t, details["award_count"]) != 1 || waveE8ANumber(t, details["can_award"]) != 1 || waveE8ANumber(t, details["is_awarded"]) != 0 {
		t.Fatalf("1034 day2 details = %#v", details)
	}
	dayTwoSpring := f.reward.Dispatch(ctx, playtestRequestOp(a, 231, map[string]any{"activity_id": 1034, "award_id": 90006002}, op()))
	dayTwoBody := waveE1BReply(t, dayTwoSpring)
	if len(waveE8AAwards(t, dayTwoBody["awards"])) == 0 {
		t.Fatalf("1034 day2 awards = %#v", dayTwoBody)
	}
	details = detailsOf(d.SpringLoginActivityID)
	if waveE8ANumber(t, details["award_count"]) != 2 {
		t.Fatalf("1034 day2 after claim = %#v", details)
	}

	// 1043: no award id, day_count and the three-slot pipe flags.
	setLoginDay(d.PeaceLoginActivityID, 1)
	details = detailsOf(d.PeaceLoginActivityID)
	if waveE8ANumber(t, details["day_count"]) != 1 || waveE8ANumber(t, details["can_award"]) != 1 ||
		waveE8ANumber(t, details["is_awarded"]) != 0 || details["is_awards"] != "0|0|0" {
		t.Fatalf("1043 before claim = %#v", details)
	}
	peaceOp := op()
	firstPeace := f.reward.Dispatch(ctx, playtestRequestOp(a, 231, map[string]any{"activity_id": 1043}, peaceOp))
	peaceBody := waveE1BReply(t, firstPeace)
	if len(waveE8AAwards(t, peaceBody["awards"])) == 0 {
		t.Fatalf("1043 awards = %#v", peaceBody)
	}
	details = detailsOf(d.PeaceLoginActivityID)
	if details["is_awards"] != "1|0|0" || waveE8ANumber(t, details["is_awarded"]) != 1 || waveE8ANumber(t, details["can_award"]) != 0 {
		t.Fatalf("1043 after claim = %#v", details)
	}
	replayPeace := f.reward.Dispatch(ctx, playtestRequestOp(a, 231, map[string]any{"activity_id": 1043}, peaceOp))
	if replayPeace.HTTPStatus != http.StatusOK || !reflect.DeepEqual(replayPeace.Body, firstPeace.Body) {
		t.Fatalf("1043 replay status=%d body=%#v first=%#v", replayPeace.HTTPStatus, replayPeace.Body, firstPeace.Body)
	}
	setLoginDay(d.PeaceLoginActivityID, 2)
	if waveE8ANumber(t, detailsOf(d.PeaceLoginActivityID)["can_award"]) != 1 {
		t.Fatalf("1043 day2 should unlock")
	}
	waveE1BReply(t, f.reward.Dispatch(ctx, playtestRequestOp(a, 231, map[string]any{"activity_id": 1043}, op())))
	details = detailsOf(d.PeaceLoginActivityID)
	if details["is_awards"] != "1|1|0" || waveE8ANumber(t, details["is_awarded"]) != 1 {
		t.Fatalf("1043 day2 after claim = %#v", details)
	}

	// 1048: no award id, award_count plus the seven-slot pipe flags.
	setLoginDay(d.SakuraLoginActivityID, 1)
	details = detailsOf(d.SakuraLoginActivityID)
	if waveE8ANumber(t, details["day_count"]) != 1 || waveE8ANumber(t, details["award_count"]) != 0 ||
		waveE8ANumber(t, details["can_award"]) != 1 || details["is_awards"] != "0|0|0|0|0|0|0" {
		t.Fatalf("1048 before claim = %#v", details)
	}
	sakuraOp := op()
	firstSakura := f.reward.Dispatch(ctx, playtestRequestOp(a, 231, map[string]any{"activity_id": 1048}, sakuraOp))
	sakuraBody := waveE1BReply(t, firstSakura)
	if len(waveE8AAwards(t, sakuraBody["awards"])) == 0 {
		t.Fatalf("1048 awards = %#v", sakuraBody)
	}
	details = detailsOf(d.SakuraLoginActivityID)
	if details["is_awards"] != "1|0|0|0|0|0|0" || waveE8ANumber(t, details["award_count"]) != 1 ||
		waveE8ANumber(t, details["is_awarded"]) != 1 || waveE8ANumber(t, details["can_award"]) != 0 {
		t.Fatalf("1048 after claim = %#v", details)
	}
	replaySakura := f.reward.Dispatch(ctx, playtestRequestOp(a, 231, map[string]any{"activity_id": 1048}, sakuraOp))
	if replaySakura.HTTPStatus != http.StatusOK || !reflect.DeepEqual(replaySakura.Body, firstSakura.Body) {
		t.Fatalf("1048 replay status=%d body=%#v first=%#v", replaySakura.HTTPStatus, replaySakura.Body, firstSakura.Body)
	}
	setLoginDay(d.SakuraLoginActivityID, 2)
	waveE1BReply(t, f.reward.Dispatch(ctx, playtestRequestOp(a, 231, map[string]any{"activity_id": 1048}, op())))
	details = detailsOf(d.SakuraLoginActivityID)
	if details["is_awards"] != "1|1|0|0|0|0|0" || waveE8ANumber(t, details["award_count"]) != 2 {
		t.Fatalf("1048 day2 after claim = %#v", details)
	}
}

func waveE8ANumber(t *testing.T, value any) int64 {
	t.Helper()
	switch number := value.(type) {
	case int64:
		return number
	case int:
		return int64(number)
	case float64:
		return int64(number)
	case json.Number:
		parsed, err := number.Int64()
		if err != nil {
			t.Fatalf("bad json.Number %q: %v", number, err)
		}
		return parsed
	default:
		t.Fatalf("unexpected number %T (%#v)", value, value)
		return 0
	}
}

func waveE8AAwards(t *testing.T, value any) []map[string]any {
	t.Helper()
	switch rows := value.(type) {
	case []map[string]any:
		return rows
	case []any:
		out := make([]map[string]any, 0, len(rows))
		for _, row := range rows {
			award, ok := row.(map[string]any)
			if !ok {
				t.Fatalf("award = %#v", row)
			}
			out = append(out, award)
		}
		return out
	default:
		t.Fatalf("awards = %#v", value)
		return nil
	}
}

func waveE8AAwardItem(t *testing.T, awards []map[string]any, itemID int64) (int64, int64) {
	t.Helper()
	for _, award := range awards {
		if waveE8ANumber(t, award["table_id"]) != itemID {
			continue
		}
		return itemID, waveE8ANumber(t, award["item_num"])
	}
	t.Fatalf("award %d missing from %#v", itemID, awards)
	return 0, 0
}

func waveE8AStackQuantity(t *testing.T, p *pg.Pool, player identity.PlayerID, itemID int64) int64 {
	t.Helper()
	var quantity int64
	if err := p.Raw().QueryRow(ctx, "SELECT COALESCE((SELECT quantity FROM player_item_stacks WHERE player_id=$1 AND item_id=$2),0)", int64(player), itemID).Scan(&quantity); err != nil {
		t.Fatalf("item %d quantity: %v", itemID, err)
	}
	return quantity
}
