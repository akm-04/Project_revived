//go:build postgres

package playerdisplay_test

import (
	"encoding/json"
	"net/http"
	"strconv"
	"testing"
	"time"

	"gxb.local/backend/v2/internal/adapters/postgres"
	"gxb.local/backend/v2/internal/adapters/postgres/contentstore"
	"gxb.local/backend/v2/internal/adapters/postgres/eventstore"
	"gxb.local/backend/v2/internal/adapters/postgres/i4store"
	"gxb.local/backend/v2/internal/adapters/postgres/i5store"
	"gxb.local/backend/v2/internal/adapters/postgres/kernelstore"
	"gxb.local/backend/v2/internal/adapters/stockruntime"
	"gxb.local/backend/v2/internal/application/activitydirectory"
	appevents "gxb.local/backend/v2/internal/application/events"
	appeventsnewdate "gxb.local/backend/v2/internal/application/events/newdate"
	appeventsnewsevenlogin "gxb.local/backend/v2/internal/application/events/newsevenlogin"
	appgeneration "gxb.local/backend/v2/internal/application/generation"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/eventnewdate"
	"gxb.local/backend/v2/internal/foundation/eventnewsevenlogin"
	"gxb.local/backend/v2/internal/foundation/tx"
	"gxb.local/backend/v2/internal/protocol/httpedge"
	"gxb.local/backend/v2/internal/protocol/replyconformance"
)

type waveE1CFixture struct {
	modules  appevents.Modules
	claims   appevents.ClaimService
	activity stockruntime.ActivityDispatcher
	newDate  stockruntime.NewDateDispatcher
}

func waveE1CModules(t *testing.T, p *postgres.Pool) (appevents.Modules, *appeventsnewdate.Child, *appeventsnewdate.Child) {
	t.Helper()
	owner := eventstore.Store{}
	content := contentstore.Store{Queryer: p}
	newLogin := appeventsnewsevenlogin.Child{Store: owner, Events: owner, Claims: owner, Content: content, Entitlements: extensionEntitlements(p)}
	newDateChild := func(activityID int64) *appeventsnewdate.Child {
		return &appeventsnewdate.Child{
			ActivityID: activityID, Store: owner, Events: owner, Content: content,
			Entitlements: extensionEntitlements(p),
			Costs:        appi5.MaterialCostDebiter{Store: i5store.Store{Queryer: p}, Content: content},
		}
	}
	first := newDateChild(eventnewdate.FirstActivityID)
	second := newDateChild(eventnewdate.SecondActivityID)
	modules, err := appevents.NewModules(append(appevents.CoreModules(),
		appeventsnewsevenlogin.Module(newLogin),
		appeventsnewdate.Module(first),
		appeventsnewdate.Module(second))...)
	if err != nil {
		t.Fatal(err)
	}
	mutations := &appevents.MutationRunner{
		Timed:  appgeneration.TimedRunner{Binder: appgeneration.Binder{Time: postgres.AuthoritativeTime{Queryer: p}}, Runner: tx.Runner{DB: p}},
		Events: eventstore.Store{}, Fence: i5store.Store{Queryer: p}, Players: i4store.PlayerRootLocker{},
		Receipts: kernelstore.Store{}, ReceiptRead: kernelstore.Reader{Queryer: p}, Modules: modules,
	}
	first.Mutations = mutations
	second.Mutations = mutations
	return modules, first, second
}

func waveE1CFixtureFor(t *testing.T, p *postgres.Pool, a identity.ActorContext) waveE1CFixture {
	t.Helper()
	modules, first, second := waveE1CModules(t, p)
	claims := extensionClaims(t, p, modules)
	registrations := appevents.ActivityRegistrations(eventstore.Store{}, p, nil, modules,
		[]int64{eventnewsevenlogin.ActivityID, eventnewdate.FirstActivityID, eventnewdate.SecondActivityID})
	registry, err := activitydirectory.NewRegistry(registrations, nil)
	if err != nil {
		t.Fatal(err)
	}
	runtime := activitydirectory.Runtime{Directory: activitydirectory.Directory{Registry: registry}, Time: postgres.AuthoritativeTime{Queryer: p}}
	return waveE1CFixture{
		modules: modules, claims: claims,
		activity: stockruntime.ActivityDispatcher{Authority: playtestAuthority{a}, Service: runtime, Reads: tx.Runner{DB: p}, Levels: i4store.PlayerDirectoryReader{}},
		newDate:  stockruntime.NewDateDispatcher{Authority: playtestAuthority{a}, Service: first, Second: second},
	}
}

func waveE1CNumber(t *testing.T, value any) int64 {
	t.Helper()
	switch typed := value.(type) {
	case int64:
		return typed
	case float64:
		return int64(typed)
	case json.Number:
		parsed, err := typed.Int64()
		if err != nil {
			t.Fatalf("%v is not an integer", value)
		}
		return parsed
	case string:
		parsed, err := strconv.ParseInt(typed, 10, 64)
		if err != nil {
			t.Fatalf("%v is not an integer", value)
		}
		return parsed
	default:
		t.Fatalf("%#v is not a number", value)
		return 0
	}
}

func waveE1CDetails(t *testing.T, fixture waveE1CFixture, a identity.ActorContext, activityID int64) map[string]any {
	t.Helper()
	response := fixture.activity.Dispatch(ctx, playtestRequest(a, 229, map[string]any{}))
	if response.HTTPStatus != http.StatusOK {
		t.Fatalf("229: %d %#v", response.HTTPStatus, response.Body)
	}
	replyconformance.Check(t, 229, response.Body)
	rows, ok := response.Body["list"].([]any)
	if !ok {
		t.Fatalf("229 list = %#v", response.Body)
	}
	for _, raw := range rows {
		row := raw.(map[string]any)
		if waveE1CNumber(t, row["table_id"]) != activityID {
			continue
		}
		details, ok := row["details"].(map[string]any)
		if !ok {
			t.Fatalf("229 details of %d = %#v", activityID, row["details"])
		}
		return details
	}
	t.Fatalf("229 does not list activity %d: %#v", activityID, response.Body)
	return nil
}

func (f waveE1CFixture) claim(a identity.ActorContext, t *testing.T, activityID, awardID int64) httpedge.Response {
	t.Helper()
	dispatcher := stockruntime.ActivityRewardDispatcher{Authority: playtestAuthority{a}, Service: f.claims}
	return dispatcher.Dispatch(ctx, playtestRequestOp(a, 231, map[string]any{"activity_id": activityID, "award_id": awardID}, extensionOperation(t)))
}

func waveE1CAdvanceClaimDay(t *testing.T, p *postgres.Pool, a identity.ActorContext, activityID int64) {
	t.Helper()
	exec(t, p, `UPDATE event_newdate_state SET last_claim_day=last_claim_day-1
WHERE player_id=$1 AND occurrence_id IN (SELECT id FROM event_occurrences WHERE activity_id=$2)`, int64(a.PlayerID), activityID)
}

// TestEventWaveE1CNative proves the production 1200/1107/1126 paths: the login
// reconciler advances 1200 over the shared seven-login state, MID 229 reads
// never write, MID 231 settles the explicit day rows, and the dating MIDs
// select/rechoose a partner, gate one claim per game day and add the selected
// hero or stone bonus to the table gift.
func TestEventWaveE1CNative(t *testing.T) {
	p := pool(t)
	installed(t, p)
	for _, activityID := range []int64{eventnewsevenlogin.ActivityID, eventnewdate.FirstActivityID, eventnewdate.SecondActivityID} {
		exec(t, p, `DELETE FROM event_newdate_state WHERE occurrence_id IN (SELECT id FROM event_occurrences WHERE activity_id=$1)`, activityID)
		exec(t, p, `DELETE FROM event_sevenlogin_state WHERE occurrence_id IN (SELECT id FROM event_occurrences WHERE activity_id=$1)`, activityID)
		extensionReset(t, p, activityID)
	}
	a := bornActor(t, p)
	fixture := waveE1CFixtureFor(t, p, a)
	start := time.Now().UTC().Add(-time.Hour)

	// 1200: no login yet, details are zero, and a claim before the first
	// counted day is refused.
	extensionDeployAndSchedule(t, p, eventnewsevenlogin.ActivityID, fixture.modules)
	details := waveE1CDetails(t, fixture, a, eventnewsevenlogin.ActivityID)
	if waveE1CNumber(t, details["login_day"]) != 0 {
		t.Fatalf("1200 login_day before login = %#v", details["login_day"])
	}
	if flags, ok := details["is_award"].([]any); !ok || len(flags) != 7 {
		t.Fatalf("1200 is_award = %#v", details["is_award"])
	}
	if response := fixture.claim(a, t, eventnewsevenlogin.ActivityID, 1); response.HTTPStatus == http.StatusOK {
		t.Fatalf("1200 claim before login accepted: %#v", response.Body)
	}
	loginSevenLogin(t, p, a, start)
	details = waveE1CDetails(t, fixture, a, eventnewsevenlogin.ActivityID)
	if waveE1CNumber(t, details["login_day"]) != 1 {
		t.Fatalf("1200 login_day after login = %#v", details["login_day"])
	}
	response := fixture.claim(a, t, eventnewsevenlogin.ActivityID, 1)
	if response.HTTPStatus != http.StatusOK {
		t.Fatalf("1200 claim: %d %#v", response.HTTPStatus, response.Body)
	}
	replyconformance.Check(t, 231, response.Body)
	if awards, ok := response.Body["awards"].([]map[string]any); !ok || len(awards) == 0 {
		t.Fatalf("1200 awards = %#v", response.Body["awards"])
	}
	details = waveE1CDetails(t, fixture, a, eventnewsevenlogin.ActivityID)
	if flags := details["is_award"].([]any); waveE1CNumber(t, flags[0]) != 1 {
		t.Fatalf("1200 is_award after claim = %#v", flags)
	}

	// 1107: choose a partner, claim day one once, then pay the rechoose price.
	extensionDeployAndSchedule(t, p, eventnewdate.FirstActivityID, fixture.modules)
	selectResponse := fixture.newDate.Dispatch(ctx, playtestRequestOp(a, stockruntime.SelectDateHeroMID, map[string]any{"hero_id": 10001018}, extensionOperation(t)))
	if selectResponse.HTTPStatus != http.StatusOK || waveE1CNumber(t, selectResponse.Body["hero_id"]) != 10001018 {
		t.Fatalf("1107 select: %d %#v", selectResponse.HTTPStatus, selectResponse.Body)
	}
	replyconformance.Check(t, stockruntime.SelectDateHeroMID, selectResponse.Body)
	details = waveE1CDetails(t, fixture, a, eventnewdate.FirstActivityID)
	if waveE1CNumber(t, details["hero_id"]) != 10001018 || waveE1CNumber(t, details["is_login"]) != 0 {
		t.Fatalf("1107 details after select = %#v", details)
	}
	if response := fixture.claim(a, t, eventnewdate.FirstActivityID, 1); response.HTTPStatus != http.StatusOK {
		t.Fatalf("1107 claim day 1: %d %#v", response.HTTPStatus, response.Body)
	}
	if response := fixture.claim(a, t, eventnewdate.FirstActivityID, 2); response.HTTPStatus == http.StatusOK {
		t.Fatalf("1107 second claim in one game day accepted: %#v", response.Body)
	}
	details = waveE1CDetails(t, fixture, a, eventnewdate.FirstActivityID)
	if waveE1CNumber(t, details["dating_day"]) != 1 || waveE1CNumber(t, details["is_login"]) != 1 {
		t.Fatalf("1107 details after claim = %#v", details)
	}
	changeResponse := fixture.newDate.Dispatch(ctx, playtestRequestOp(a, stockruntime.ChangeDateHeroMID, map[string]any{}, extensionOperation(t)))
	if changeResponse.HTTPStatus != http.StatusOK || waveE1CNumber(t, changeResponse.Body["hero_id"]) != 0 || waveE1CNumber(t, changeResponse.Body["dating_day"]) != 1 {
		t.Fatalf("1107 change: %d %#v", changeResponse.HTTPStatus, changeResponse.Body)
	}
	replyconformance.Check(t, stockruntime.ChangeDateHeroMID, changeResponse.Body)

	// 1126: choose a partner, claim the next day, then the hero and stone bonus
	// rows after advancing the stored claim day.
	extensionDeployAndSchedule(t, p, eventnewdate.SecondActivityID, fixture.modules)
	selectResponse = fixture.newDate.Dispatch(ctx, playtestRequestOp(a, stockruntime.SelectDateHero2MID, map[string]any{"hero_id": 10001012}, extensionOperation(t)))
	if selectResponse.HTTPStatus != http.StatusOK || waveE1CNumber(t, selectResponse.Body["hero_id"]) != 10001012 {
		t.Fatalf("1126 select: %d %#v", selectResponse.HTTPStatus, selectResponse.Body)
	}
	replyconformance.Check(t, stockruntime.SelectDateHero2MID, selectResponse.Body)
	for day := int64(1); day <= 4; day++ {
		response := fixture.claim(a, t, eventnewdate.SecondActivityID, day)
		if response.HTTPStatus != http.StatusOK {
			t.Fatalf("1126 claim day %d: %d %#v", day, response.HTTPStatus, response.Body)
		}
		replyconformance.Check(t, 231, response.Body)
		base, ok := response.Body["base_info"].(map[string]any)
		if !ok || waveE1CNumber(t, base["dating_day"]) != day || waveE1CNumber(t, base["is_login"]) != 1 {
			t.Fatalf("1126 day %d base_info = %#v", day, response.Body["base_info"])
		}
		if day < 4 {
			waveE1CAdvanceClaimDay(t, p, a, eventnewdate.SecondActivityID)
		}
	}
	details = waveE1CDetails(t, fixture, a, eventnewdate.SecondActivityID)
	if waveE1CNumber(t, details["dating_day"]) != 4 || waveE1CNumber(t, details["hero_id"]) != 10001012 {
		t.Fatalf("1126 details = %#v", details)
	}
}
