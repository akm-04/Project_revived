//go:build postgres

package playerdisplay_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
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
	appeventsrechargeboard "gxb.local/backend/v2/internal/application/events/rechargeboard"
	appgeneration "gxb.local/backend/v2/internal/application/generation"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/application/operator"
	"gxb.local/backend/v2/internal/domain/grant"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/clock"
	"gxb.local/backend/v2/internal/foundation/eventrechargeboard"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
	heroproj "gxb.local/backend/v2/internal/projection/hero"
	"gxb.local/backend/v2/internal/protocol/httpedge"
	"gxb.local/backend/v2/internal/protocol/replyconformance"
)

type rechargeboardFixture struct {
	modules  appevents.Modules
	claims   appevents.ClaimService
	activity stockruntime.ActivityDispatcher
}

// rechargeboardServices builds the production constructors of the three
// boards: one module list, one MID 231 service and one MID 229 runtime.
func rechargeboardServices(t *testing.T, p *pg.Pool) rechargeboardFixture {
	t.Helper()
	return rechargeboardServicesWithGrant(t, p, nil)
}

func rechargeboardServicesWithGrant(t *testing.T, p *pg.Pool, grantOverride appevents.GrantSettler) rechargeboardFixture {
	t.Helper()
	content := contentstore.Store{Queryer: p}
	values := i5store.Store{Queryer: p}
	runner := tx.Runner{DB: p}
	receipts := kernelstore.Store{}
	i5svc := compositeI5(p)
	var grantSettler appevents.GrantSettler = i5svc
	if grantOverride != nil {
		grantSettler = grantOverride
	}
	heroDB := characterstore.Store{Queryer: p}
	heroSvc := apphero.Service{AcquisitionStore: heroDB, Acquisition: content,
		CollectionAdmission: apphero.CatalogCollectionAdmission{Content: content},
		FreshFacets:         characterbirth.FreshHeroFacets(), Content: content, Progression: content,
		ProgressionStore: heroDB, Economy: appi5.HeroProgressionDebiter{Store: values, Content: content}}
	choiceGrant := appevents.ChoiceGrant{HeroContent: content, Heroes: heroSvc, Fragments: content, Grants: grantSettler, HeroWire: heroproj.StockAwardHero, Exchange: i5svc}
	entitlements := appevents.Entitlements{Claims: eventstore.Store{}, Grant: choiceGrant}
	child := func(activityID int64) appeventsrechargeboard.Child {
		return appeventsrechargeboard.Child{ActivityID: activityID, Entitlements: entitlements, Content: content,
			Charges: commerceprivilegestore.Store{}, Levels: i4store.PlayerDirectoryReader{}}
	}
	modules, err := appevents.NewModules(append(appevents.CoreModules(),
		appeventsrechargeboard.Module(child(eventrechargeboard.PetDayActivityID)),
		appeventsrechargeboard.Module(child(eventrechargeboard.NewDayChargeActivityID)),
		appeventsrechargeboard.Module(child(eventrechargeboard.NewChargeActivityID)))...)
	if err != nil {
		t.Fatal(err)
	}
	timed := appgeneration.TimedRunner{Binder: appgeneration.Binder{Time: pg.AuthoritativeTime{Queryer: p}}, Runner: runner}
	claims, err := appevents.NewClaimService(appevents.ClaimService{
		Runner: runner, Store: eventstore.Store{}, Fence: values, Players: i4store.PlayerRootLocker{},
		Levels: i4store.PlayerDirectoryReader{}, Content: content, Modules: modules,
		Mutations: appevents.MutationRunner{Timed: timed, Events: eventstore.Store{}, Fence: values,
			Players: i4store.PlayerRootLocker{}, Receipts: receipts, ReceiptRead: kernelstore.Reader{Queryer: p}},
		ChoiceGrant: choiceGrant,
	})
	if err != nil {
		t.Fatal(err)
	}
	registrations := appevents.ActivityRegistrations(eventstore.Store{}, p, nil, modules,
		[]int64{eventrechargeboard.PetDayActivityID, eventrechargeboard.NewDayChargeActivityID, eventrechargeboard.NewChargeActivityID})
	registry, err := activitydirectory.NewRegistry(registrations, nil)
	if err != nil {
		t.Fatal(err)
	}
	runtime := activitydirectory.Runtime{Directory: activitydirectory.Directory{Registry: registry}, Time: pg.AuthoritativeTime{Queryer: p}}
	return rechargeboardFixture{modules: modules, claims: claims,
		activity: stockruntime.ActivityDispatcher{Service: runtime, Reads: runner, Levels: i4store.PlayerDirectoryReader{}}}
}

func (f rechargeboardFixture) activityFor(a identity.ActorContext) stockruntime.ActivityDispatcher {
	dispatcher := f.activity
	dispatcher.Authority = playtestAuthority{a}
	return dispatcher
}

func (f rechargeboardFixture) dispatcherFor(a identity.ActorContext) stockruntime.ActivityRewardDispatcher {
	return stockruntime.ActivityRewardDispatcher{Authority: playtestAuthority{a}, Service: f.claims}
}

func rechargeboardBus(t *testing.T, p *pg.Pool, modules appevents.Modules) operator.Bus {
	t.Helper()
	hooks, err := appevents.NewHookRegistry()
	if err != nil {
		t.Fatal(err)
	}
	commands := appevents.Commands{Store: eventstore.Store{}, Coverage: eventsCoverage{}, Gifts: eventstore.ContentGifts{},
		Catalogue: eventstore.ContentCatalogue{}, Hooks: hooks, DisplayUnsafe: appevents.DisplayUnsafeActivities{},
		Content: contentstore.Store{Queryer: p}, Modules: modules}
	return operator.Bus{Runner: tx.Runner{DB: p}, Clock: clock.System{}, Store: operatorstore.Store{}, Handlers: commands.Handlers()}
}

func deployRechargeboardDefinitions(t *testing.T, p *pg.Pool, modules appevents.Modules) {
	t.Helper()
	for _, activityID := range []int64{eventrechargeboard.PetDayActivityID, eventrechargeboard.NewDayChargeActivityID, eventrechargeboard.NewChargeActivityID} {
		raw, err := os.ReadFile(fmt.Sprintf("../../../internal/content/events/definitions/%d.json", activityID))
		if err != nil {
			t.Fatal(err)
		}
		key, err := ids.NewUUID()
		if err != nil {
			t.Fatal(err)
		}
		command, err := operator.NewCommand("events.definition.deploy", operator.Envelope{Principal: "root", Role: operator.RoleRoot, Scope: "global", Reason: "T0066 rechargeboard native", SemanticKey: key.String()}, json.RawMessage(raw))
		if err != nil {
			t.Fatal(err)
		}
		outcome, err := rechargeboardBus(t, p, modules).Execute(ctx, command)
		if err != nil || outcome.State != operator.StateApplied {
			t.Fatalf("deploy %d: %v %s %s", activityID, err, outcome.State, outcome.Result)
		}
	}
}

func rechargeboardDetails(t *testing.T, fixture rechargeboardFixture, a identity.ActorContext, activityID int64) map[string]any {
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

func rechargeboardClaim(t *testing.T, fixture rechargeboardFixture, a identity.ActorContext, activityID, awardID, subAwardID int64) httpedge.Response {
	t.Helper()
	params := map[string]any{"activity_id": activityID, "award_id": awardID}
	if subAwardID >= 0 {
		params["sub_award_id"] = subAwardID
	}
	return fixture.dispatcherFor(a).Dispatch(ctx, playtestRequest(a, 231, params))
}

func rechargeboardClaimService(t *testing.T, fixture rechargeboardFixture, a identity.ActorContext, op operation.Context, activityID, awardID int64, choice int) appevents.ClaimResult {
	t.Helper()
	result, err := fixture.claims.Claim(ctx, a, op, appevents.RewardRequest{ActivityID: activityID, AwardID: awardID, Choice: choice, HasAward: true})
	if err != nil {
		t.Fatalf("claim %d/%d: %v", activityID, awardID, err)
	}
	return result
}

func heroCount(t *testing.T, p *pg.Pool, player identity.PlayerID) int64 {
	t.Helper()
	var count int64
	if err := p.QueryRow(ctx, `SELECT count(*) FROM player_heroes WHERE player_id=$1`, int64(player)).Scan(&count); err != nil {
		t.Fatal(err)
	}
	return count
}

func raiseLevel(t *testing.T, p *pg.Pool, a identity.ActorContext, level int64) {
	t.Helper()
	exec(t, p, `UPDATE player_directory_profiles SET lev=$2 WHERE player_id=$1`, int64(a.PlayerID), level)
}

func shiftOccurrenceStart(t *testing.T, p *pg.Pool, activityID int64, server identity.LogicalServerID, days int) {
	t.Helper()
	exec(t, p, `UPDATE event_occurrences SET starts_at=starts_at-($3::int*interval '1 day') WHERE activity_id=$1 AND logical_server_id=$2`,
		activityID, int64(server), days)
}

func claimPeriod(t *testing.T, p *pg.Pool, player identity.PlayerID, occurrenceID, tier int64) string {
	t.Helper()
	var period string
	if err := p.QueryRow(ctx, `SELECT period FROM player_event_claims WHERE player_id=$1 AND occurrence_id=$2 AND tier=$3 ORDER BY claimed_at DESC LIMIT 1`,
		int64(player), occurrenceID, tier).Scan(&period); err != nil {
		t.Fatal(err)
	}
	return period
}

func previousGameDay(period string) string {
	day, err := strconv.ParseInt(strings.TrimPrefix(period, "day:"), 10, 64)
	if err != nil || !strings.HasPrefix(period, "day:") {
		return period
	}
	return "day:" + strconv.FormatInt(day-1, 10)
}

// deleteGrantReceipts clears the simulated previous day's i5 grant receipts.
// The daily period of a real new game day changes the grant business key; the
// test moves the rows to yesterday but cannot move the database clock, so the
// same-day key must be cleared before the fresh-day grant.
func deleteGrantReceipts(t *testing.T, p *pg.Pool, player identity.PlayerID) {
	t.Helper()
	if _, err := p.Raw().Exec(ctx, `DELETE FROM gxb_operation_receipts WHERE owner_key=$1 AND domain='grant' AND operation='settle'`, strconv.FormatInt(int64(player), 10)); err != nil {
		t.Fatal(err)
	}
}

func insertHistoricalClaims(t *testing.T, p *pg.Pool, player identity.PlayerID, occurrenceID, tier int64, count int) {
	t.Helper()
	if _, err := p.Raw().Exec(ctx, `INSERT INTO player_event_claims(player_id,occurrence_id,tier,period,choice,claimed_at,grant_receipt,award_body,payload_version)
SELECT $1,$2,$3,'old:'||g,1,clock_timestamp(),'old:'||g,'{"awards":[]}'::jsonb,1 FROM generate_series(1,$4) g`,
		int64(player), occurrenceID, tier, count); err != nil {
		t.Fatal(err)
	}
}

func TestRechargeboardPetDayDaysAndLevel(t *testing.T) {
	p := pool(t)
	installed(t, p)
	occurrenceStart := time.Now().UTC().Add(-time.Hour)
	a := bornActorOn(t, p, 2)
	raiseLevel(t, p, a, 10)
	fixture := rechargeboardServices(t, p)
	deployRechargeboardDefinitions(t, p, fixture.modules)
	scheduleRechargeOccurrence(t, p, fixture.modules, int64(a.LogicalServerID), eventrechargeboard.PetDayActivityID, occurrenceStart, "7d")

	details := rechargeboardDetails(t, fixture, a, eventrechargeboard.PetDayActivityID)
	if details["charge_count"] != int64(0) || details["award_ids"] != "1|2|8" ||
		details["can_award"] != "0|0|0" || details["is_awarded"] != "0|0|0" {
		t.Fatalf("fresh 1058 details = %#v", details)
	}

	revision := installed(t, p)
	tapRecharge(t, p, revision, a, 80001002, uuid().String())
	details = rechargeboardDetails(t, fixture, a, eventrechargeboard.PetDayActivityID)
	if details["charge_count"] != int64(10000) || details["can_award"] != "1|0|0" {
		t.Fatalf("1058 day one details = %#v", details)
	}
	requireRechargeRefused(t, rechargeboardClaim(t, fixture, a, eventrechargeboard.PetDayActivityID, 2, 1))

	first := rechargeboardClaimService(t, fixture, a, op(), eventrechargeboard.PetDayActivityID, 1, 5)
	if len(first.Awards) != 3 {
		t.Fatalf("1058 row 1 awards = %#v", first.Awards)
	}
	if stack := stackQuantity(t, p, a.PlayerID, 50001002); stack != 10 {
		t.Fatalf("row 1 item stack = %d, want 10", stack)
	}
	if heroes := heroCount(t, p, a.PlayerID); heroes != 1 {
		t.Fatalf("row 1 heroes = %d, want 1", heroes)
	}
	details = rechargeboardDetails(t, fixture, a, eventrechargeboard.PetDayActivityID)
	if details["is_awarded"] != "1|0|0" {
		t.Fatalf("1058 after row 1 = %#v", details)
	}

	// Same occurrence day: a fresh operation on the claimed row is a duplicate,
	// not another grant.
	requireRechargeClaimOK(t, rechargeboardClaim(t, fixture, a, eventrechargeboard.PetDayActivityID, 1, 5))
	if stack := stackQuantity(t, p, a.PlayerID, 50001002); stack != 10 {
		t.Fatalf("a duplicate 1058 claim granted again: %d", stack)
	}

	// Day 2: only the day-2 row is collectable.
	shiftOccurrenceStart(t, p, eventrechargeboard.PetDayActivityID, a.LogicalServerID, 1)
	details = rechargeboardDetails(t, fixture, a, eventrechargeboard.PetDayActivityID)
	if details["can_award"] != "0|1|0" {
		t.Fatalf("1058 day two can_award = %#v", details["can_award"])
	}
	requireRechargeClaimOK(t, rechargeboardClaim(t, fixture, a, eventrechargeboard.PetDayActivityID, 2, 1))
	if heroes := heroCount(t, p, a.PlayerID); heroes != 2 {
		t.Fatalf("day two heroes = %d, want 2", heroes)
	}

	// Day 4: the day-3 sparse row 8 expired with its own day (D4).
	shiftOccurrenceStart(t, p, eventrechargeboard.PetDayActivityID, a.LogicalServerID, 2)
	details = rechargeboardDetails(t, fixture, a, eventrechargeboard.PetDayActivityID)
	if details["can_award"] != "0|0|0" {
		t.Fatalf("1058 day four can_award = %#v", details["can_award"])
	}
	requireRechargeRefused(t, rechargeboardClaim(t, fixture, a, eventrechargeboard.PetDayActivityID, 8, 1))

	// Back on day 3 the sparse row id 8 is collectable, and its claim uses
	// award_id 8 (never the display position 3).
	shiftOccurrenceStart(t, p, eventrechargeboard.PetDayActivityID, a.LogicalServerID, -1)
	details = rechargeboardDetails(t, fixture, a, eventrechargeboard.PetDayActivityID)
	if details["can_award"] != "0|0|1" {
		t.Fatalf("1058 day three can_award = %#v", details["can_award"])
	}
	requireRechargeClaimOK(t, rechargeboardClaim(t, fixture, a, eventrechargeboard.PetDayActivityID, 8, 2))
	details = rechargeboardDetails(t, fixture, a, eventrechargeboard.PetDayActivityID)
	if details["is_awarded"] != "1|1|1" {
		t.Fatalf("1058 complete sequence = %#v", details)
	}

	// D10: a player below level_req 10 cannot claim, and raising the level opens
	// the same unclaimed row.
	low := bornActorOn(t, p, 2)
	requireRechargeRefused(t, rechargeboardClaim(t, fixture, low, eventrechargeboard.PetDayActivityID, 8, 1))
	raiseLevel(t, p, low, 10)
	tapRecharge(t, p, revision, low, 80001002, uuid().String())
	requireRechargeClaimOK(t, rechargeboardClaim(t, fixture, low, eventrechargeboard.PetDayActivityID, 8, 1))
}

func TestRechargeboardNewDayDailyReset(t *testing.T) {
	p := pool(t)
	installed(t, p)
	a := bornActorOn(t, p, 3)
	raiseLevel(t, p, a, 10)
	fixture := rechargeboardServices(t, p)
	deployRechargeboardDefinitions(t, p, fixture.modules)
	scheduleRechargeOccurrence(t, p, fixture.modules, int64(a.LogicalServerID), eventrechargeboard.NewDayChargeActivityID, time.Now().UTC().Add(-time.Hour), "7d")

	revision := installed(t, p)
	tapRecharge(t, p, revision, a, 80001002, uuid().String())
	details := rechargeboardDetails(t, fixture, a, eventrechargeboard.NewDayChargeActivityID)
	if details["charge_count"] != int64(10000) || details["is_awards"] != "0|0|0|0|0|0" {
		t.Fatalf("fresh 1072 details = %#v", details)
	}

	manaBefore := scalarAmount(t, p, a, "mana")
	requireRechargeClaimOK(t, rechargeboardClaim(t, fixture, a, eventrechargeboard.NewDayChargeActivityID, 6, 1))
	if mana := scalarAmount(t, p, a, "mana"); mana != manaBefore {
		t.Fatalf("1072 row 6 changed mana: %d -> %d", manaBefore, mana)
	}
	stackBefore := stackQuantity(t, p, a.PlayerID, 50001538)
	requireRechargeClaimOK(t, rechargeboardClaim(t, fixture, a, eventrechargeboard.NewDayChargeActivityID, 3, 1))
	if mana := scalarAmount(t, p, a, "mana"); mana != manaBefore+40000 {
		t.Fatalf("1072 row 3 mana = %d, want %d", mana, manaBefore+40000)
	}
	if stack := stackQuantity(t, p, a.PlayerID, 50001538); stack != stackBefore+4 {
		t.Fatalf("1072 row 3 stack = %d, want %d", stack, stackBefore+4)
	}
	details = rechargeboardDetails(t, fixture, a, eventrechargeboard.NewDayChargeActivityID)
	if details["is_awards"] != "0|0|1|0|0|1" {
		t.Fatalf("1072 after claims = %#v", details)
	}

	// Move the two claims and the tap to the previous game day: the board resets
	// daily, so today starts unclaimed with no charge.
	var occurrenceID int64
	if err := p.QueryRow(ctx, `SELECT id FROM event_occurrences WHERE activity_id=$1 AND logical_server_id=$2 ORDER BY id DESC LIMIT 1`,
		eventrechargeboard.NewDayChargeActivityID, int64(a.LogicalServerID)).Scan(&occurrenceID); err != nil {
		t.Fatal(err)
	}
	yesterday := previousGameDay(claimPeriod(t, p, a.PlayerID, occurrenceID, 6))
	exec(t, p, `UPDATE player_event_claims SET period=$3 WHERE player_id=$1 AND occurrence_id=$2 AND tier IN (3,6)`, int64(a.PlayerID), occurrenceID, yesterday)
	exec(t, p, `UPDATE commerce_charge_events SET at=at-interval '1 day' WHERE player_id=$1`, int64(a.PlayerID))
	deleteGrantReceipts(t, p, a.PlayerID)
	details = rechargeboardDetails(t, fixture, a, eventrechargeboard.NewDayChargeActivityID)
	if details["charge_count"] != int64(0) || details["is_awards"] != "0|0|0|0|0|0" {
		t.Fatalf("1072 day two reset = %#v", details)
	}

	tapRecharge(t, p, revision, a, 80001003, uuid().String())
	requireRechargeClaimOK(t, rechargeboardClaim(t, fixture, a, eventrechargeboard.NewDayChargeActivityID, 3, 2))
	requireRechargeClaimOK(t, rechargeboardClaim(t, fixture, a, eventrechargeboard.NewDayChargeActivityID, 6, 1))
	var periods int
	if err := p.QueryRow(ctx, `SELECT count(*) FROM player_event_claims WHERE player_id=$1 AND occurrence_id=$2 AND tier=3`,
		int64(a.PlayerID), occurrenceID).Scan(&periods); err != nil || periods != 2 {
		t.Fatalf("1072 daily claim rows = %d, %v; want one per game day", periods, err)
	}
}

func TestRechargeboardNewChargeGrantsAndOnceOnly(t *testing.T) {
	p := pool(t)
	installed(t, p)
	a := bornActorOn(t, p, 4)
	raiseLevel(t, p, a, 10)
	fixture := rechargeboardServices(t, p)
	deployRechargeboardDefinitions(t, p, fixture.modules)
	scheduleRechargeOccurrence(t, p, fixture.modules, int64(a.LogicalServerID), eventrechargeboard.NewChargeActivityID, time.Now().UTC().Add(-time.Hour), "permanent")

	revision := installed(t, p)
	tapRecharge(t, p, revision, a, 80001002, uuid().String())
	tapRecharge(t, p, revision, a, 80001003, uuid().String())
	details := rechargeboardDetails(t, fixture, a, eventrechargeboard.NewChargeActivityID)
	if details["charge_count"] != int64(15000) || details["is_awards"] != "0|0|0|0|0|0|0|0|0|0" {
		t.Fatalf("fresh 1073 details = %#v", details)
	}

	manaBefore := scalarAmount(t, p, a, "mana")
	stackBefore := stackQuantity(t, p, a.PlayerID, 50001002)
	heroesBefore := heroCount(t, p, a.PlayerID)
	firstOp := op()
	first := rechargeboardClaimService(t, fixture, a, firstOp, eventrechargeboard.NewChargeActivityID, 1, 1)
	if scalarAmount(t, p, a, "mana") != manaBefore+50000 {
		t.Fatalf("1073 row 1 mana = %d, want %d", scalarAmount(t, p, a, "mana"), manaBefore+50000)
	}
	if stackQuantity(t, p, a.PlayerID, 50001002) != stackBefore+5 {
		t.Fatalf("1073 row 1 stack = %d", stackQuantity(t, p, a.PlayerID, 50001002))
	}
	if heroCount(t, p, a.PlayerID) != heroesBefore+1 {
		t.Fatalf("1073 row 1 heroes = %d", heroCount(t, p, a.PlayerID))
	}

	firstRaw, err := json.Marshal(first)
	if err != nil {
		t.Fatal(err)
	}
	replay := rechargeboardClaimService(t, fixture, a, firstOp, eventrechargeboard.NewChargeActivityID, 1, 1)
	replayRaw, _ := json.Marshal(replay)
	if !reflect.DeepEqual(firstRaw, replayRaw) {
		t.Fatalf("1073 exact replay changed the reply: %s vs %s", firstRaw, replayRaw)
	}
	if scalarAmount(t, p, a, "mana") != manaBefore+50000 {
		t.Fatal("1073 exact replay granted again")
	}

	// A fresh operation on the same tier is a duplicate: stored awards and a
	// complete projection, never a second grant.
	duplicate := rechargeboardClaimService(t, fixture, a, op(), eventrechargeboard.NewChargeActivityID, 1, 1)
	if len(duplicate.Awards) != len(first.Awards) || duplicate.BaseInfo == nil || duplicate.BaseInfo["is_awards"] != "1|0|0|0|0|0|0|0|0|0" {
		t.Fatalf("1073 duplicate = %#v", duplicate)
	}
	if scalarAmount(t, p, a, "mana") != manaBefore+50000 {
		t.Fatal("1073 duplicate granted again")
	}

	manaBefore = scalarAmount(t, p, a, "mana")
	requireRechargeClaimOK(t, rechargeboardClaim(t, fixture, a, eventrechargeboard.NewChargeActivityID, 2, 1))
	if scalarAmount(t, p, a, "mana") != manaBefore+200000 {
		t.Fatalf("1073 row 2 mana = %d, want %d", scalarAmount(t, p, a, "mana"), manaBefore+200000)
	}
	requireRechargeClaimOK(t, rechargeboardClaim(t, fixture, a, eventrechargeboard.NewChargeActivityID, 10, 1))
	details = rechargeboardDetails(t, fixture, a, eventrechargeboard.NewChargeActivityID)
	if details["is_awards"] != "1|1|0|0|0|0|0|0|0|1" {
		t.Fatalf("1073 after claims = %#v", details)
	}

	// D5: no claim after the occurrence ends, even for an eligible unclaimed tier.
	occurrence := occurrencesOf(t, p, eventrechargeboard.NewChargeActivityID)
	endNowOccurrence(t, p, occurrence)
	requireRechargeRefused(t, rechargeboardClaim(t, fixture, a, eventrechargeboard.NewChargeActivityID, 3, 1))
}

func TestRechargeboardHistoryAndCatalogueGate(t *testing.T) {
	p := pool(t)
	installed(t, p)
	a := bornActorOn(t, p, 2)
	raiseLevel(t, p, a, 10)
	fixture := rechargeboardServices(t, p)
	deployRechargeboardDefinitions(t, p, fixture.modules)
	scheduleRechargeOccurrence(t, p, fixture.modules, int64(a.LogicalServerID), eventrechargeboard.NewDayChargeActivityID, time.Now().UTC().Add(-time.Hour), "permanent")

	var occurrenceID int64
	if err := p.QueryRow(ctx, `SELECT id FROM event_occurrences WHERE activity_id=$1 AND logical_server_id=$2 ORDER BY id DESC LIMIT 1`,
		eventrechargeboard.NewDayChargeActivityID, int64(a.LogicalServerID)).Scan(&occurrenceID); err != nil {
		t.Fatal(err)
	}
	// More historical daily claims than MaxClaimsLimit=1000: the board probes
	// only its six exact periods, so none of them hides or blocks a fresh claim.
	insertHistoricalClaims(t, p, a.PlayerID, occurrenceID, 1, 1200)
	details := rechargeboardDetails(t, fixture, a, eventrechargeboard.NewDayChargeActivityID)
	if details["is_awards"] != "0|0|0|0|0|0" {
		t.Fatalf("1072 history leak = %#v", details)
	}
	revision := installed(t, p)
	tapRecharge(t, p, revision, a, 80001001, uuid().String())
	requireRechargeClaimOK(t, rechargeboardClaim(t, fixture, a, eventrechargeboard.NewDayChargeActivityID, 1, 1))
	var rows int
	if err := p.QueryRow(ctx, `SELECT count(*) FROM player_event_claims WHERE player_id=$1 AND occurrence_id=$2 AND tier=1`,
		int64(a.PlayerID), occurrenceID).Scan(&rows); err != nil || rows != 1201 {
		t.Fatalf("1072 claim rows = %d, %v; want the 1200 history rows plus one", rows, err)
	}

	catalogue := fixture.modules.Catalogue(eventrechargeboard.NewDayChargeActivityID)
	if catalogue == nil {
		t.Fatal("1072 has no catalogue capability")
	}
	if err := catalogue.CheckCatalogueTx(ctx, p, eventrechargeboard.NewDayChargeActivityID, strings.Repeat("b", 64)); err == nil {
		t.Fatal("an absent pinned revision must refuse")
	}
}

type failingRechargeGrant struct{ err error }

func (f failingRechargeGrant) SettleGrantTx(context.Context, tx.Tx, identity.ActorContext, grant.Plan, operation.Context, appi5.GrantTxOptions) (appi5.GrantResult, error) {
	return appi5.GrantResult{}, f.err
}

func TestRechargeboardGrantFailureRollsBackClaim(t *testing.T) {
	p := pool(t)
	revision := installed(t, p)
	a := bornActorOn(t, p, 4)
	raiseLevel(t, p, a, 10)
	okFixture := rechargeboardServices(t, p)
	deployRechargeboardDefinitions(t, p, okFixture.modules)
	scheduleRechargeOccurrence(t, p, okFixture.modules, int64(a.LogicalServerID), eventrechargeboard.NewDayChargeActivityID, time.Now().UTC().Add(-time.Hour), "7d")
	tapRecharge(t, p, revision, a, 80001001, uuid().String())

	failFixture := rechargeboardServicesWithGrant(t, p, failingRechargeGrant{err: errors.New("injected grant failure")})
	resp := rechargeboardClaim(t, failFixture, a, eventrechargeboard.NewDayChargeActivityID, 1, 1)
	if resp.HTTPStatus == http.StatusOK {
		t.Fatalf("injected grant failure unexpectedly succeeded: %#v", resp.Body)
	}
	var claims int
	if err := p.QueryRow(ctx, `SELECT count(*) FROM player_event_claims WHERE player_id=$1`, int64(a.PlayerID)).Scan(&claims); err != nil || claims != 0 {
		t.Fatalf("claims after grant failure = %d, %v; want 0 (rolled back)", claims, err)
	}
	// A subsequent healthy claim succeeds cleanly because nothing leaked.
	requireRechargeClaimOK(t, rechargeboardClaim(t, okFixture, a, eventrechargeboard.NewDayChargeActivityID, 1, 1))
}
