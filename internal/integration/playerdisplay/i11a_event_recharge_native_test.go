//go:build postgres

package playerdisplay_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"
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
	"gxb.local/backend/v2/internal/adapters/postgres/operatorstore"
	"gxb.local/backend/v2/internal/adapters/stockruntime"
	"gxb.local/backend/v2/internal/application/activitydirectory"
	apphero "gxb.local/backend/v2/internal/application/characterhero"
	cp "gxb.local/backend/v2/internal/application/commerceprivilege"
	appevents "gxb.local/backend/v2/internal/application/events"
	appeventsrecharge "gxb.local/backend/v2/internal/application/events/recharge"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/application/operator"
	"gxb.local/backend/v2/internal/domain/grant"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/clock"
	"gxb.local/backend/v2/internal/foundation/eventrecharge"
	"gxb.local/backend/v2/internal/foundation/tx"
	heroproj "gxb.local/backend/v2/internal/projection/hero"
	"gxb.local/backend/v2/internal/protocol/httpedge"
	"gxb.local/backend/v2/internal/protocol/replyconformance"
)

type rechargeFixture struct {
	modules    appevents.Modules
	mizhu      appeventsrecharge.Child
	goddess    appeventsrecharge.Child
	claims     appevents.ClaimService
	dispatcher stockruntime.ActivityRewardDispatcher
	activity   stockruntime.ActivityDispatcher
}

// rechargeServices builds the production constructors of both boards: the same
// children feed the module list, the MID 231 arm and MID 229.
func rechargeServices(t *testing.T, p *pg.Pool, a identity.ActorContext) rechargeFixture {
	t.Helper()
	content := contentstore.Store{Queryer: p}
	values := i5store.Store{Queryer: p}
	runner := tx.Runner{DB: p}
	i5svc := compositeI5(p)
	heroDB := characterstore.Store{Queryer: p}
	heroSvc := apphero.Service{AcquisitionStore: heroDB, Acquisition: content,
		CollectionAdmission: apphero.CatalogCollectionAdmission{Content: content},
		FreshFacets:         characterbirth.FreshHeroFacets(), Content: content, Progression: content,
		ProgressionStore: heroDB, Economy: appi5.HeroProgressionDebiter{Store: values, Content: content}}
	child := func(activityID int64) appeventsrecharge.Child {
		return appeventsrecharge.Child{
			ActivityID: activityID, Runner: runner, Store: eventstore.Store{}, Events: eventstore.Store{},
			Content: content, Charges: commerceprivilegestore.Store{}, Fence: values,
			Players: i4store.PlayerRootLocker{}, Grants: i5svc,
		}
	}
	mizhu, goddess := child(eventrecharge.MizhuActivityID), child(eventrecharge.GoddessActivityID)
	modules, err := appevents.NewModules(append(appevents.CoreModules(), appeventsrecharge.Module(mizhu), appeventsrecharge.Module(goddess))...)
	if err != nil {
		t.Fatal(err)
	}
	choiceGrant := appevents.ChoiceGrant{HeroContent: content, Heroes: heroSvc, Fragments: content, Grants: i5svc, HeroWire: heroproj.StockAwardHero}
	claims := appevents.ClaimService{
		Runner: runner, Store: eventstore.Store{}, Fence: values, Players: i4store.PlayerRootLocker{},
		Levels: i4store.PlayerDirectoryReader{}, Content: content,
		Minigames:   map[int64]appevents.MinigameClaim{eventrecharge.MizhuActivityID: mizhu, eventrecharge.GoddessActivityID: goddess},
		Modules:     modules,
		ChoiceGrant: choiceGrant,
	}
	registrations := appevents.ActivityRegistrations(eventstore.Store{}, p, nil, modules, []int64{eventrecharge.MizhuActivityID, eventrecharge.GoddessActivityID})
	registry, err := activitydirectory.NewRegistry(registrations, nil)
	if err != nil {
		t.Fatal(err)
	}
	runtime := activitydirectory.Runtime{Directory: activitydirectory.Directory{Registry: registry}, Time: pg.AuthoritativeTime{Queryer: p}}
	return rechargeFixture{
		modules: modules, mizhu: mizhu, goddess: goddess, claims: claims,
		dispatcher: stockruntime.ActivityRewardDispatcher{Authority: playtestAuthority{a}, Service: claims},
		activity:   stockruntime.ActivityDispatcher{Authority: playtestAuthority{a}, Service: runtime, Reads: runner, Levels: i4store.PlayerDirectoryReader{}},
	}
}

func (f rechargeFixture) rewardFor(a identity.ActorContext) stockruntime.ActivityRewardDispatcher {
	dispatcher := f.dispatcher
	dispatcher.Authority = playtestAuthority{a}
	return dispatcher
}

func (f rechargeFixture) activityFor(a identity.ActorContext) stockruntime.ActivityDispatcher {
	dispatcher := f.activity
	dispatcher.Authority = playtestAuthority{a}
	return dispatcher
}

func rechargeOperatorBus(t *testing.T, p *pg.Pool, modules appevents.Modules) operator.Bus {
	t.Helper()
	hooks, err := appevents.NewHookRegistry()
	if err != nil {
		t.Fatal(err)
	}
	commands := appevents.Commands{Store: eventstore.Store{}, Coverage: eventsCoverage{}, Gifts: eventstore.ContentGifts{}, Catalogue: eventstore.ContentCatalogue{}, Hooks: hooks, DisplayUnsafe: appevents.DisplayUnsafeActivities{}, Modules: modules}
	return operator.Bus{Runner: tx.Runner{DB: p}, Clock: clock.System{}, Store: operatorstore.Store{}, Handlers: commands.Handlers()}
}

// deployRechargeDefinitions deploys the shipped 1102 and 1103 revisions.
func deployRechargeDefinitions(t *testing.T, p *pg.Pool, modules appevents.Modules) {
	t.Helper()
	bus := rechargeOperatorBus(t, p, modules)
	for _, activityID := range []int64{eventrecharge.MizhuActivityID, eventrecharge.GoddessActivityID} {
		path := fmt.Sprintf("../../../internal/content/events/definitions/%d.json", activityID)
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		key := uuid()
		command, err := operator.NewCommand("events.definition.deploy", operator.Envelope{Principal: "root", Role: operator.RoleRoot, Scope: "global", Reason: "i11a event recharge native", SemanticKey: key.String()}, json.RawMessage(raw))
		if err != nil {
			t.Fatal(err)
		}
		outcome, err := bus.Execute(ctx, command)
		if err != nil || outcome.State != operator.StateApplied {
			t.Fatalf("deploy %d: %v %s %s", activityID, err, outcome.State, outcome.Result)
		}
	}
}

func scheduleRechargeOccurrence(t *testing.T, p *pg.Pool, modules appevents.Modules, server, activityID int64, start time.Time, duration string) appevents.OccurrenceView {
	t.Helper()
	payload, _ := json.Marshal(map[string]any{"activity_id": activityID, "logical_server_ids": []int64{server}, "duration": duration, "start": start.UTC().Format(time.RFC3339)})
	key := uuid()
	command, err := operator.NewCommand("events.schedule", operator.Envelope{Principal: "root", Role: operator.RoleRoot, Scope: "global", Reason: "i11a event recharge native", SemanticKey: key.String()}, json.RawMessage(payload))
	if err != nil {
		t.Fatal(err)
	}
	outcome, err := rechargeOperatorBus(t, p, modules).Execute(ctx, command)
	if err != nil || outcome.State != operator.StateApplied {
		t.Fatalf("schedule %d: %v %s %s", activityID, err, outcome.State, outcome.Result)
	}
	var result struct {
		Occurrences []appevents.OccurrenceView `json:"occurrences"`
	}
	if err := json.Unmarshal(outcome.Result, &result); err != nil || len(result.Occurrences) != 1 {
		t.Fatalf("schedule result %s: %v", outcome.Result, err)
	}
	return result.Occurrences[0]
}

// rechargeDetails reads one board through MID 229 and returns its details map.
func rechargeDetails(t *testing.T, fixture rechargeFixture, a identity.ActorContext, activityID int64) map[string]any {
	t.Helper()
	response := fixture.activityFor(a).Dispatch(ctx, playtestRequest(a, 229, map[string]any{}))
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
		if row["table_id"] != activityID {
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

func claimRecharge(t *testing.T, fixture rechargeFixture, a identity.ActorContext, activityID, awardID, subAwardID int64) httpedge.Response {
	t.Helper()
	params := map[string]any{"activity_id": activityID, "award_id": awardID}
	if subAwardID >= 0 {
		params["sub_award_id"] = subAwardID
	}
	return fixture.rewardFor(a).Dispatch(ctx, playtestRequest(a, 231, params))
}

func requireRechargeClaimOK(t *testing.T, response httpedge.Response) {
	t.Helper()
	if response.HTTPStatus != http.StatusOK {
		t.Fatalf("claim: %d %#v", response.HTTPStatus, response.Body)
	}
	replyconformance.Check(t, 231, response.Body)
}

func requireRechargeRefused(t *testing.T, response httpedge.Response) {
	t.Helper()
	if response.HTTPStatus != http.StatusConflict || response.Body["error_code"] != int64(35028) {
		t.Fatalf("want 409/35028, got %d %#v", response.HTTPStatus, response.Body)
	}
}

func ledgerRowCount(t *testing.T, p *pg.Pool, player identity.PlayerID) int64 {
	t.Helper()
	var count int64
	if err := p.QueryRow(ctx, `SELECT count(*) FROM commerce_charge_events WHERE player_id=$1`, int64(player)).Scan(&count); err != nil {
		t.Fatal(err)
	}
	return count
}

func tapRecharge(t *testing.T, p *pg.Pool, revision string, a identity.ActorContext, chargeID int64, intent string) {
	t.Helper()
	if _, err := chargeService(p).Tap(ctx, a, cp.TapRequest{ChargeID: chargeID, IntentID: intent}, opPinned(revision)); err != nil {
		t.Fatal("tap", chargeID, err)
	}
}

func TestEventRechargeChargeLedger(t *testing.T) {
	p := pool(t)
	revision := installed(t, p)
	a := bornActorOn(t, p, 2)
	before := ledgerRowCount(t, p, a.PlayerID)
	intent := uuid().String()
	tapRecharge(t, p, revision, a, 80001002, intent)
	if got := ledgerRowCount(t, p, a.PlayerID); got != before+1 {
		t.Fatalf("a tap wrote %d ledger rows, want one", got-before)
	}
	var chargeID, diamonds, server int64
	if err := p.QueryRow(ctx, `SELECT charge_id,qualifying_diamonds,logical_server_id FROM commerce_charge_events WHERE player_id=$1 ORDER BY at DESC LIMIT 1`, int64(a.PlayerID)).Scan(&chargeID, &diamonds, &server); err != nil {
		t.Fatal(err)
	}
	if chargeID != 80001002 || diamonds != 10000 || server != int64(a.LogicalServerID) {
		t.Fatalf("ledger row = %d/%d/%d, want the base product diamonds 10000", chargeID, diamonds, server)
	}
	// The replayed tap finds its receipt before the settle, so it writes none.
	if _, err := chargeService(p).Tap(ctx, a, cp.TapRequest{ChargeID: 80001002, IntentID: intent}, opPinned(revision)); err != nil {
		t.Fatal(err)
	}
	if got := ledgerRowCount(t, p, a.PlayerID); got != before+1 {
		t.Fatalf("a replayed tap wrote another ledger row: %d", got)
	}
	// A gift/operator crystal grant never writes a ledger row.
	plan := grant.Plan{PlayerID: a.PlayerID, Source: grant.SourceIdentity{Domain: "operator", Operation: "grant", BusinessKey: "i11a-recharge-native", PolicyVersion: "I11A_EVENT_RECHARGE_V1"}, Lines: []grant.Line{{Kind: grant.ScalarCurrency, ResourceKey: "crystal", Amount: 5000}}}
	if _, err := compositeI5(p).SettleGrant(ctx, a, plan, opPinned(revision)); err != nil {
		t.Fatal(err)
	}
	if got := ledgerRowCount(t, p, a.PlayerID); got != before+1 {
		t.Fatalf("a non-tap crystal grant wrote a ledger row: %d", got)
	}
	// The lock-free charge reads see the same ledger: charged inside the tap's
	// own instant, not after it (the operator grant above wrote no row).
	store := commerceprivilegestore.Store{}
	var chargedAt time.Time
	if err := p.QueryRow(ctx, `SELECT at FROM commerce_charge_events WHERE player_id=$1 ORDER BY at DESC LIMIT 1`, int64(a.PlayerID)).Scan(&chargedAt); err != nil {
		t.Fatal(err)
	}
	if charged, err := store.PlayerChargedTx(ctx, p, a.PlayerID, chargedAt, chargedAt.Add(time.Microsecond)); err != nil || !charged {
		t.Fatalf("PlayerChargedTx inside the tap instant = %v, %v", charged, err)
	}
	if charged, err := store.PlayerChargedTx(ctx, p, a.PlayerID, chargedAt.Add(time.Microsecond), time.Now().UTC().Add(time.Hour)); err != nil || charged {
		t.Fatalf("a non-tap grant must leave PlayerChargedTx false: %v, %v", charged, err)
	}
	detail := map[string]any{"17": map[string]any{}}
	if err := (cp.BootstrapProjection{Provider: privilegeProvider(p)}).OverlayMID1(ctx, p, a, false, time.Now().UTC(), detail); err != nil {
		t.Fatal(err)
	}
	lifetime, rooted, err := store.LifetimeChargeTx(ctx, p, a.PlayerID)
	if err != nil || !rooted || lifetime != detail["17"].(map[string]any)["charge"] {
		t.Fatalf("LifetimeChargeTx = (%d, %v, %v), MID 1 player.charge = %v", lifetime, rooted, err, detail["17"])
	}
}

func TestEventMizhuDetailsAndClaims(t *testing.T) {
	p := pool(t)
	revision := installed(t, p)
	first := bornActorOn(t, p, 3)
	second := bornActorOn(t, p, 3)
	fixture := rechargeServices(t, p, first)
	deployRechargeDefinitions(t, p, fixture.modules)
	scheduleRechargeOccurrence(t, p, fixture.modules, int64(first.LogicalServerID), eventrecharge.MizhuActivityID, time.Now().UTC().Add(-time.Hour), "48h")

	if got := rechargeDetails(t, fixture, first, eventrecharge.MizhuActivityID); got["charge_count"] != int64(0) || got["whole_charge_count"] != int64(0) {
		t.Fatalf("fresh 1102 details = %#v", got)
	}
	tapRecharge(t, p, revision, first, 80001002, uuid().String())
	mine := rechargeDetails(t, fixture, first, eventrecharge.MizhuActivityID)
	theirs := rechargeDetails(t, fixture, second, eventrecharge.MizhuActivityID)
	if mine["charge_count"] != int64(10000) || mine["whole_charge_count"] != int64(10000) {
		t.Fatalf("1102 details after the tap = %#v", mine)
	}
	if theirs["charge_count"] != int64(0) || theirs["whole_charge_count"] != int64(10000) {
		t.Fatalf("the server total must be shared, the personal one not: %#v", theirs)
	}
	selfAwarded := mine["self_awarded"].(map[string]any)
	wholeAwarded := mine["whole_awarded"].(map[string]any)
	if len(selfAwarded) != 7 || len(wholeAwarded) != 6 {
		t.Fatalf("details maps = %d/%d ids, want 7/6", len(selfAwarded), len(wholeAwarded))
	}

	requireRechargeRefused(t, claimRecharge(t, fixture, second, eventrecharge.MizhuActivityID, 1001, -1))
	requireRechargeRefused(t, claimRecharge(t, fixture, second, eventrecharge.MizhuActivityID, 1008, -1))
	requireRechargeRefused(t, claimRecharge(t, fixture, first, eventrecharge.MizhuActivityID, 1008, -1))

	requireRechargeClaimOK(t, claimRecharge(t, fixture, first, eventrecharge.MizhuActivityID, 1001, -1))
	if got := stackQuantity(t, p, first.PlayerID, 50001174); got != 1 {
		t.Fatalf("row 1001 item 50001174 = %d, want 1", got)
	}
	if self := rechargeDetails(t, fixture, first, eventrecharge.MizhuActivityID)["self_awarded"].(map[string]any); self["1001"] != int64(1) || self["1002"] != int64(0) {
		t.Fatalf("self_awarded after the claim = %#v", self)
	}
	requireRechargeClaimOK(t, claimRecharge(t, fixture, first, eventrecharge.MizhuActivityID, 1001, -1))
	if got := stackQuantity(t, p, first.PlayerID, 50001174); got != 1 {
		t.Fatalf("a replayed 1102 claim granted again: %d", got)
	}

	// Ten more taps reach the first server tier (100000 diamonds).
	for index := 0; index < 10; index++ {
		tapRecharge(t, p, revision, first, 80001002, uuid().String())
	}
	if got := rechargeDetails(t, fixture, first, eventrecharge.MizhuActivityID)["whole_charge_count"]; got != int64(110000) {
		t.Fatalf("whole_charge_count = %#v, want 110000", got)
	}
	requireRechargeClaimOK(t, claimRecharge(t, fixture, first, eventrecharge.MizhuActivityID, 1008, -1))
	if got := stackQuantity(t, p, first.PlayerID, 50001002); got != 10 {
		t.Fatalf("row 1008 item 50001002 = %d, want 10", got)
	}
	// The second player still needs a personal recharge before a server tier.
	requireRechargeRefused(t, claimRecharge(t, fixture, second, eventrecharge.MizhuActivityID, 1008, -1))
	tapRecharge(t, p, revision, second, 80001002, uuid().String())
	requireRechargeClaimOK(t, claimRecharge(t, fixture, second, eventrecharge.MizhuActivityID, 1008, -1))

	// The 1102 definition declares its 24 h grace day: a claim after end_now
	// still succeeds (Activity1102.lua:291).
	occurrence := occurrencesOf(t, p, eventrecharge.MizhuActivityID)
	endNowOccurrence(t, p, occurrence)
	requireRechargeClaimOK(t, claimRecharge(t, fixture, first, eventrecharge.MizhuActivityID, 1002, -1))
	requireRechargeClaimOK(t, claimRecharge(t, fixture, first, eventrecharge.MizhuActivityID, 1002, 1))

	if response := claimRecharge(t, fixture, first, eventrecharge.MizhuActivityID, 1002, 2); response.HTTPStatus != http.StatusBadRequest {
		t.Fatalf("sub_award_id 2 = %d %#v, want 400", response.HTTPStatus, response.Body)
	}
}

func occurrencesOf(t *testing.T, p *pg.Pool, activityID int64) appevents.OccurrenceView {
	t.Helper()
	var id, revision int64
	if err := p.QueryRow(ctx, `SELECT id,revision FROM event_occurrences WHERE activity_id=$1 ORDER BY id DESC LIMIT 1`, activityID).Scan(&id, &revision); err != nil {
		t.Fatal(err)
	}
	return appevents.OccurrenceView{ID: id, ActivityID: activityID, Revision: revision}
}

func TestEventGoddessDailyAndTotal(t *testing.T) {
	p := pool(t)
	revision := installed(t, p)
	a := bornActorOn(t, p, 4)
	fixture := rechargeServices(t, p, a)
	deployRechargeDefinitions(t, p, fixture.modules)
	scheduleRechargeOccurrence(t, p, fixture.modules, int64(a.LogicalServerID), eventrecharge.GoddessActivityID, time.Now().UTC().Add(-48*time.Hour), "72h")

	// Day one: a 250 diamond tap reaches the 100 daily tier (score 1).
	tapRecharge(t, p, revision, a, 80001001, uuid().String())
	if daily := rechargeDetails(t, fixture, a, eventrecharge.GoddessActivityID)["daily_charge_count"]; daily != int64(250) {
		t.Fatalf("the 1103 daily charge = %#v, want 250", daily)
	}
	claim := claimRecharge(t, fixture, a, eventrecharge.GoddessActivityID, 1001, 1)
	requireRechargeClaimOK(t, claim)
	baseInfo, ok := claim.Body["base_info"].(map[string]any)
	if !ok {
		t.Fatalf("1103 claim reply has no base_info: %#v", claim.Body)
	}
	if baseInfo["daily_awarded"].(map[string]any)["1001"] != int64(1) {
		t.Fatalf("base_info after the daily claim = %#v", baseInfo)
	}
	detailsAfterClaim := rechargeDetails(t, fixture, a, eventrecharge.GoddessActivityID)
	if comparison := baseInfo["daily_charge_count"]; comparison != detailsAfterClaim["daily_charge_count"] {
		t.Fatalf("base_info %v != MID 229 details %v", comparison, detailsAfterClaim["daily_charge_count"])
	}

	// Move that charge and its claim to the previous game day: day two starts
	// with no daily charge, no daily claim and the score kept.
	yesterday, today := previousDayToken(t, p, a, eventrecharge.GoddessActivityID)
	exec(t, p, `UPDATE commerce_charge_events SET at=at-interval '1 day' WHERE player_id=$1`, int64(a.PlayerID))
	exec(t, p, `UPDATE player_event_claims SET period=$2 WHERE player_id=$1 AND tier=1001`, int64(a.PlayerID), yesterday)
	dayTwo := rechargeDetails(t, fixture, a, eventrecharge.GoddessActivityID)
	if dayTwo["daily_charge_count"] != int64(0) || dayTwo["daily_awarded"].(map[string]any)["1001"] != int64(0) {
		t.Fatalf("day two details = %#v", dayTwo)
	}
	if dayTwo["total_point"] != int64(1) {
		t.Fatalf("day two total_point = %#v, want the previous day's 1", dayTwo["total_point"])
	}
	requireRechargeRefused(t, claimRecharge(t, fixture, a, eventrecharge.GoddessActivityID, 1001, 1))

	// A new day's 5000 diamond tap reaches every daily tier and adds 26 score.
	tapRecharge(t, p, revision, a, 80001003, uuid().String())
	requireRechargeClaimOK(t, claimRecharge(t, fixture, a, eventrecharge.GoddessActivityID, 1001, 1))
	dayTwo = rechargeDetails(t, fixture, a, eventrecharge.GoddessActivityID)
	if dayTwo["daily_awarded"].(map[string]any)["1001"] != int64(1) || dayTwo["total_point"] != int64(27) {
		t.Fatalf("day two after the claims = %#v, want total 27", dayTwo)
	}
	var periods int
	if err := p.QueryRow(ctx, `SELECT count(*) FROM player_event_claims WHERE player_id=$1 AND tier=1001`, int64(a.PlayerID)).Scan(&periods); err != nil || periods != 2 {
		t.Fatalf("tier 1001 claim rows = %d, %v; want one per game day", periods, err)
	}

	// The total tab reads the summed daily points: 27 reaches the 9 point tier.
	total := claimRecharge(t, fixture, a, eventrecharge.GoddessActivityID, 1010, 1)
	requireRechargeClaimOK(t, total)
	totalInfo := total.Body["base_info"].(map[string]any)
	if totalInfo["whole_awarded"].(map[string]any)["1010"] != int64(1) {
		t.Fatalf("base_info after the total claim = %#v", totalInfo)
	}
	replay := claimRecharge(t, fixture, a, eventrecharge.GoddessActivityID, 1010, 1)
	requireRechargeClaimOK(t, replay)
	if got := stackQuantity(t, p, a.PlayerID, 50001177); got != 2 {
		t.Fatalf("total tier 1010 granted %d of 50001177, want one grant of 2", got)
	}
	if today <= yesterday {
		t.Fatalf("day tokens %s/%s", yesterday, today)
	}
}

func previousDayToken(t *testing.T, p *pg.Pool, a identity.ActorContext, activityID int64) (string, string) {
	t.Helper()
	var today string
	if err := p.QueryRow(ctx, `SELECT period FROM player_event_claims WHERE player_id=$1 AND tier=1001 ORDER BY claimed_at DESC LIMIT 1`, int64(a.PlayerID)).Scan(&today); err != nil {
		t.Fatal(err)
	}
	day, err := strconv.ParseInt(strings.TrimPrefix(today, "day:"), 10, 64)
	if err != nil || !strings.HasPrefix(today, "day:") {
		t.Fatalf("daily claim period = %q, want the game-day token", today)
	}
	return "day:" + strconv.FormatInt(day-1, 10), today
}

func TestEventRechargeModuleDropped(t *testing.T) {
	p := pool(t)
	installed(t, p)
	a := bornActorOn(t, p, 4)
	fixture := rechargeServices(t, p, a)
	deployRechargeDefinitions(t, p, fixture.modules)
	scheduleRechargeOccurrence(t, p, fixture.modules, int64(a.LogicalServerID), eventrecharge.MizhuActivityID, time.Now().UTC().Add(-time.Hour), "48h")

	// Without the 1102/1103 modules MID 229 falls back to DISPLAY-only and the
	// stored MINIGAME occurrence is not listed, while MID 231 has no child arm.
	bare, err := appevents.NewModules(appevents.CoreModules()...)
	if err != nil {
		t.Fatal(err)
	}
	stripped := rechargeFixture{modules: bare, claims: fixture.claims}
	stripped.claims.Modules = bare
	registrations := appevents.ActivityRegistrations(eventstore.Store{}, p, nil, bare, []int64{eventrecharge.MizhuActivityID})
	registry, err := activitydirectory.NewRegistry(registrations, nil)
	if err != nil {
		t.Fatal(err)
	}
	runtime := activitydirectory.Runtime{Directory: activitydirectory.Directory{Registry: registry}, Time: pg.AuthoritativeTime{Queryer: p}}
	stripped.activity = stockruntime.ActivityDispatcher{Authority: playtestAuthority{a}, Service: runtime, Reads: tx.Runner{DB: p}, Levels: i4store.PlayerDirectoryReader{}}
	stripped.dispatcher = stockruntime.ActivityRewardDispatcher{Authority: playtestAuthority{a}, Service: stripped.claims}

	response := stripped.activityFor(a).Dispatch(ctx, playtestRequest(a, 229, map[string]any{}))
	if response.HTTPStatus != http.StatusOK {
		t.Fatalf("229: %d %#v", response.HTTPStatus, response.Body)
	}
	if rows, ok := response.Body["list"].([]any); !ok || len(rows) != 0 {
		t.Fatalf("229 without the module listed %#v", response.Body["list"])
	}
	requireRechargeRefused(t, claimRecharge(t, stripped, a, eventrecharge.MizhuActivityID, 1001, -1))
}
