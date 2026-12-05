//go:build postgres

package playerdisplay_test

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"reflect"
	"testing"
	"time"

	pg "gxb.local/backend/v2/internal/adapters/postgres"
	"gxb.local/backend/v2/internal/adapters/postgres/campaignstore"
	"gxb.local/backend/v2/internal/adapters/postgres/characterstore"
	"gxb.local/backend/v2/internal/adapters/postgres/contentstore"
	"gxb.local/backend/v2/internal/adapters/postgres/eventstore"
	"gxb.local/backend/v2/internal/adapters/postgres/i4store"
	"gxb.local/backend/v2/internal/adapters/postgres/i5store"
	"gxb.local/backend/v2/internal/adapters/postgres/kernelstore"
	"gxb.local/backend/v2/internal/adapters/postgres/petcampaignstore"
	"gxb.local/backend/v2/internal/adapters/stockruntime"
	"gxb.local/backend/v2/internal/application/activitydirectory"
	appevents "gxb.local/backend/v2/internal/application/events"
	appeventsnewopenservice "gxb.local/backend/v2/internal/application/events/newopenservice"
	appeventssevenlogin "gxb.local/backend/v2/internal/application/events/sevenlogin"
	appgeneration "gxb.local/backend/v2/internal/application/generation"
	"gxb.local/backend/v2/internal/application/operator"
	apppetcampaign "gxb.local/backend/v2/internal/application/petcampaign"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/domain/objective"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
	"gxb.local/backend/v2/internal/protocol/httpedge"
	"gxb.local/backend/v2/internal/protocol/replyconformance"
)

// newOpenServiceForce is zero: the native scenario does not exercise the
// strongest-hero force mission.
type newOpenServiceForce struct{}

func (newOpenServiceForce) MaxHeroForceTx(context.Context, tx.Queryer, identity.PlayerID, string, time.Time, []int64) (int64, error) {
	return 0, nil
}

type newOpenServiceFixture struct {
	modules    appevents.Modules
	child      appeventsnewopenservice.Child
	claims     appevents.ClaimService
	dispatcher stockruntime.ActivityRewardDispatcher
	activity   stockruntime.ActivityDispatcher
}

func newOpenServiceServices(t *testing.T, p *pg.Pool, a identity.ActorContext) newOpenServiceFixture {
	t.Helper()
	content := contentstore.Store{Queryer: p}
	values := i5store.Store{Queryer: p}
	runner := tx.Runner{DB: p}
	child := appeventsnewopenservice.Child{
		Claims: eventstore.Store{}, Gifts: eventstore.ContentGifts{},
		Entitlements: appevents.Entitlements{Claims: eventstore.Store{}, Grant: appevents.ChoiceGrant{Grants: compositeI5(p)}},
		Facts:        eventstore.Store{}, Spends: values, Gains: values,
		Levels: i4store.PlayerDirectoryReader{}, Campaigns: campaignstore.TutorialMilestones{},
		Heroes: characterstore.Store{Queryer: p}, Force: newOpenServiceForce{},
		Tower: apppetcampaign.Mode{Store: petcampaignstore.Store{}}, Logins: eventstore.Store{}, Content: content,
	}
	modules, err := appevents.NewModules(append(appevents.CoreModules(), appeventsnewopenservice.Module(child))...)
	if err != nil {
		t.Fatal(err)
	}
	timed := appgeneration.TimedRunner{Binder: appgeneration.Binder{Time: pg.AuthoritativeTime{Queryer: p}}, Runner: runner}
	claims, err := appevents.NewClaimService(appevents.ClaimService{
		Runner: runner, Store: eventstore.Store{}, Fence: values, Players: i4store.PlayerRootLocker{},
		Levels: i4store.PlayerDirectoryReader{}, Content: content, Modules: modules,
		Mutations: appevents.MutationRunner{Timed: timed, Events: eventstore.Store{}, Fence: values,
			Players: i4store.PlayerRootLocker{}, Receipts: kernelstore.Store{}, ReceiptRead: kernelstore.Reader{Queryer: p}},
	})
	if err != nil {
		t.Fatal(err)
	}
	registrations := appevents.ActivityRegistrations(eventstore.Store{}, p, nil, modules, []int64{appeventsnewopenservice.ActivityID})
	registry, err := activitydirectory.NewRegistry(registrations, nil)
	if err != nil {
		t.Fatal(err)
	}
	runtime := activitydirectory.Runtime{Directory: activitydirectory.Directory{Registry: registry}, Time: pg.AuthoritativeTime{Queryer: p}}
	return newOpenServiceFixture{
		modules: modules, child: child, claims: claims,
		dispatcher: stockruntime.ActivityRewardDispatcher{Authority: playtestAuthority{a}, Service: claims},
		activity:   stockruntime.ActivityDispatcher{Authority: playtestAuthority{a}, Service: runtime, Reads: runner, Levels: i4store.PlayerDirectoryReader{}},
	}
}

func (f newOpenServiceFixture) rewardFor(a identity.ActorContext) stockruntime.ActivityRewardDispatcher {
	dispatcher := f.dispatcher
	dispatcher.Authority = playtestAuthority{a}
	return dispatcher
}

func (f newOpenServiceFixture) activityFor(a identity.ActorContext) stockruntime.ActivityDispatcher {
	dispatcher := f.activity
	dispatcher.Authority = playtestAuthority{a}
	return dispatcher
}

func deployNewOpenServiceDefinition(t *testing.T, p *pg.Pool, modules appevents.Modules) {
	t.Helper()
	raw, err := os.ReadFile("../../../internal/content/events/definitions/1167.json")
	if err != nil {
		t.Fatal(err)
	}
	key, _ := ids.NewUUID()
	command, err := operator.NewCommand("events.definition.deploy", operator.Envelope{Principal: "root", Role: operator.RoleRoot, Scope: "global", Reason: "i11a event newopenservice native", SemanticKey: key.String()}, json.RawMessage(raw))
	if err != nil {
		t.Fatal(err)
	}
	outcome, err := petgiftOperatorBus(t, p, modules).Execute(ctx, command)
	if err != nil || outcome.State != operator.StateApplied {
		t.Fatalf("deploy 1167: %v %s %s", err, outcome.State, outcome.Result)
	}
}

func scheduleNewOpenServiceOccurrence(t *testing.T, p *pg.Pool, modules appevents.Modules, server int64, start time.Time) appevents.OccurrenceView {
	t.Helper()
	payload, _ := json.Marshal(map[string]any{"activity_id": appeventsnewopenservice.ActivityID, "logical_server_ids": []int64{server}, "duration": "168h", "start": start.UTC().Format(time.RFC3339)})
	key, _ := ids.NewUUID()
	command, err := operator.NewCommand("events.schedule", operator.Envelope{Principal: "root", Role: operator.RoleRoot, Scope: "global", Reason: "i11a event newopenservice native", SemanticKey: key.String()}, json.RawMessage(payload))
	if err != nil {
		t.Fatal(err)
	}
	outcome, err := petgiftOperatorBus(t, p, modules).Execute(ctx, command)
	if err != nil || outcome.State != operator.StateApplied {
		t.Fatalf("schedule 1167: %v %s %s", err, outcome.State, outcome.Result)
	}
	var result struct {
		Occurrences []appevents.OccurrenceView `json:"occurrences"`
	}
	if err := json.Unmarshal(outcome.Result, &result); err != nil || len(result.Occurrences) != 1 {
		t.Fatalf("schedule result %s: %v", outcome.Result, err)
	}
	return result.Occurrences[0]
}

func newOpenServiceDetails(t *testing.T, fixture newOpenServiceFixture, a identity.ActorContext) map[string]any {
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
		if petgiftNumber(t, row["table_id"]) != appeventsnewopenservice.ActivityID {
			continue
		}
		details, ok := row["details"].(map[string]any)
		if !ok {
			t.Fatalf("229 details of 1167 = %#v", row["details"])
		}
		return details
	}
	t.Fatalf("229 does not list activity 1167: %#v", response.Body)
	return nil
}

func newOpenServiceSingleDetails(t *testing.T, fixture newOpenServiceFixture, a identity.ActorContext) map[string]any {
	t.Helper()
	response := fixture.activityFor(a).Dispatch(ctx, playtestRequest(a, 234, map[string]any{"activity_id": appeventsnewopenservice.ActivityID}))
	if response.HTTPStatus != http.StatusOK {
		t.Fatalf("234: %d %#v cause=%v", response.HTTPStatus, response.Body, response.Cause)
	}
	replyconformance.Check(t, 234, response.Body)
	details, ok := response.Body["details"].(map[string]any)
	if !ok {
		t.Fatalf("234 details of 1167 = %#v", response.Body["details"])
	}
	return details
}

func newOpenServiceMission(t *testing.T, details map[string]any, missionID int64) map[string]any {
	t.Helper()
	raw, ok := details["mission_list"].([]any)
	if !ok {
		t.Fatalf("mission_list = %#v", details["mission_list"])
	}
	for _, cell := range raw {
		row, ok := cell.(map[string]any)
		if !ok {
			t.Fatalf("mission row = %#v", cell)
		}
		if petgiftNumber(t, row["mission_id"]) == missionID {
			return row
		}
	}
	t.Fatalf("mission %d is not listed", missionID)
	return nil
}

func claimNewOpenService(t *testing.T, fixture newOpenServiceFixture, a identity.ActorContext, op operation.Context, awardID, subAwardID int64) httpedge.Response {
	t.Helper()
	return fixture.rewardFor(a).Dispatch(ctx, playtestRequestOp(a, 231, map[string]any{
		"activity_id": int64(appeventsnewopenservice.ActivityID), "award_id": awardID, "sub_award_id": subAwardID,
	}, op))
}

// completedMissions are one day-1..3 mission per producer seam so the milestone
// below is reached by seven real claims.
var completedMissions = []int64{1001, 1002, 1003, 1005, 2002, 2005, 3005}

// milestoneItemID is gift 90034101's only reward row (gift.lua).
const milestoneItemID int64 = 50001046

func TestEventNewOpenService1167Native(t *testing.T) {
	p := pool(t)
	installed(t, p)
	a := bornActorOn(t, p, 2)
	fixture := newOpenServiceServices(t, p, a)
	deployNewOpenServiceDefinition(t, p, fixture.modules)
	occurrence := scheduleNewOpenServiceOccurrence(t, p, fixture.modules, int64(a.LogicalServerID), time.Now().UTC().Add(-48*time.Hour))
	seedNewOpenServiceLoginDay(t, p, a)
	seedNewOpenServiceFacts(t, p, a, occurrence.StartsAt)

	details := newOpenServiceDetails(t, fixture, a)
	if len(details["mission_list"].([]any)) != appeventsnewopenservice.MissionCount {
		t.Fatalf("mission_list = %#v", details["mission_list"])
	}
	baseInfo := details["base_info"].(map[string]any)
	if petgiftNumber(t, baseInfo["finish_count"]) != 0 {
		t.Fatalf("finish_count = %v", baseInfo["finish_count"])
	}
	giftAwards, ok := baseInfo["gift_awards"].([]any)
	if !ok || len(giftAwards) != appeventsnewopenservice.MilestoneCount {
		t.Fatalf("gift_awards = %#v", baseInfo["gift_awards"])
	}
	dayCount := petgiftNumber(t, details["day_count"])
	if dayCount < 3 {
		t.Fatalf("day_count = %v", dayCount)
	}
	loginDays := petgiftNumber(t, newOpenServiceMission(t, details, 1001)["count"])
	if loginDays != 1 {
		t.Fatalf("login days = %d, want 1 (elapsed day_count %d)", loginDays, dayCount)
	}
	if loginDays == dayCount {
		t.Fatalf("login days reuse the elapsed event day: %d", loginDays)
	}
	if got := petgiftNumber(t, newOpenServiceMission(t, details, 2001)["count"]); got != 1 {
		t.Fatalf("day-2 login mission = %d, want 1", got)
	}
	if petgiftNumber(t, details["now_time"]) == 0 || petgiftNumber(t, details["start_time"]) == 0 {
		t.Fatalf("times = %v/%v", details["now_time"], details["start_time"])
	}
	for _, missionID := range completedMissions {
		mission, found := appeventsnewopenservice.MissionOf(missionID)
		if !found {
			t.Fatalf("mission %d is not in the table", missionID)
		}
		row := newOpenServiceMission(t, details, missionID)
		if petgiftNumber(t, row["count"]) < mission.Requirement {
			t.Fatalf("mission %d = %#v, want at least %d", missionID, row, mission.Requirement)
		}
	}

	for _, missionID := range completedMissions {
		response := claimNewOpenService(t, fixture, a, op(), 1, missionID)
		if response.HTTPStatus != http.StatusOK {
			t.Fatalf("claim %d: %d %#v cause=%v", missionID, response.HTTPStatus, response.Body, response.Cause)
		}
		replyconformance.Check(t, 231, response.Body)
		awards, ok := response.Body["awards"].([]map[string]any)
		if !ok || len(awards) == 0 {
			t.Fatalf("mission %d awards = %#v", missionID, response.Body["awards"])
		}
	}

	details = newOpenServiceDetails(t, fixture, a)
	if petgiftNumber(t, details["base_info"].(map[string]any)["finish_count"]) != int64(len(completedMissions)) {
		t.Fatalf("finish_count after claims = %#v", details["base_info"])
	}

	before := newOpenServiceItemStack(t, p, a, milestoneItemID)
	milestoneOperation := op()
	response := claimNewOpenService(t, fixture, a, milestoneOperation, 2, 1)
	if response.HTTPStatus != http.StatusOK {
		t.Fatalf("milestone 1: %d %#v cause=%v", response.HTTPStatus, response.Body, response.Cause)
	}
	replyconformance.Check(t, 231, response.Body)
	awards, ok := response.Body["awards"].([]map[string]any)
	if !ok || len(awards) == 0 {
		t.Fatalf("milestone awards = %#v", response.Body["awards"])
	}
	if after := newOpenServiceItemStack(t, p, a, milestoneItemID); after != before+1 {
		t.Fatalf("milestone item stack = %d, want %d", after, before+1)
	}
	details = newOpenServiceDetails(t, fixture, a)
	milestoneAwards, ok := details["base_info"].(map[string]any)["gift_awards"].([]any)
	if !ok || len(milestoneAwards) == 0 || petgiftNumber(t, milestoneAwards[0]) != 1 {
		t.Fatalf("gift_awards after milestone = %#v", details["base_info"].(map[string]any)["gift_awards"])
	}
	if got := newOpenServiceSingleDetails(t, fixture, a); petgiftNumber(t, got["day_count"]) < 3 {
		t.Fatalf("234 details = %#v", got)
	}

	replay := claimNewOpenService(t, fixture, a, milestoneOperation, 2, 1)
	if replay.HTTPStatus != http.StatusOK {
		t.Fatalf("milestone replay: %d %#v cause=%v", replay.HTTPStatus, replay.Body, replay.Cause)
	}
	if !reflect.DeepEqual(replay.Body["awards"], response.Body["awards"]) {
		t.Fatalf("replay awards = %#v, want %#v", replay.Body["awards"], response.Body["awards"])
	}
	if after := newOpenServiceItemStack(t, p, a, milestoneItemID); after != before+1 {
		t.Fatalf("replay granted again: stack = %d, want %d", after, before+1)
	}

	requireNewOpenServiceRefused(t, claimNewOpenService(t, fixture, a, op(), 1, 1001), http.StatusConflict)
	requireNewOpenServiceRefused(t, claimNewOpenService(t, fixture, a, op(), 1, 7001), http.StatusConflict)
	requireNewOpenServiceRefused(t, claimNewOpenService(t, fixture, a, op(), 2, 1), http.StatusConflict)
	requireNewOpenServiceRefused(t, claimNewOpenService(t, fixture, a, op(), 3, 1001), http.StatusConflict)
}

// seedNewOpenServiceLoginDay runs the real login reconciler so event 1167's
// extra occurrence gets its first distinct login day.
func seedNewOpenServiceLoginDay(t *testing.T, p *pg.Pool, a identity.ActorContext) {
	t.Helper()
	reconciler := appeventssevenlogin.LoginReconciler{Store: eventstore.Store{}, Events: eventstore.Store{}, Players: i4store.PlayerRootLocker{}, ExtraActivityIDs: []int64{appeventsnewopenservice.ActivityID}}
	transaction, err := p.Begin(ctx, tx.Options{Isolation: tx.Serializable})
	if err != nil {
		t.Fatal(err)
	}
	defer transaction.Rollback(ctx)
	if err := reconciler.ReconcileCharacterLogin(ctx, transaction, a, op(), time.Now().UTC()); err != nil {
		t.Fatalf("login reconciler: %v", err)
	}
	if err := transaction.Commit(ctx); err != nil {
		t.Fatal(err)
	}
}

// seedNewOpenServiceFacts writes the producer facts the seven claims read.
func seedNewOpenServiceFacts(t *testing.T, p *pg.Pool, a identity.ActorContext, start time.Time) {
	t.Helper()
	occurredAt := start.Add(time.Minute)
	rows := []appevents.PlayerFactRow{
		newOpenServiceFact(t, a, "items-energy", "stamina", "STAMINA_PURCHASED", 1, occurredAt),
		newOpenServiceFact(t, a, "summon", "small-vending", "VENDING_SMALL_PURCHASED", 10, occurredAt),
		newOpenServiceFact(t, a, "top-floor", "top-floor-fight", objective.PVPFightKind, 5, occurredAt),
		newOpenServiceFact(t, a, "character-hero", "skill", "HERO_SKILL_UPGRADED", 50, occurredAt),
		newOpenServiceFact(t, a, "championsleague", "champion", objective.ChampionStageClearKind, 1, occurredAt),
		newOpenServiceFact(t, a, "character-hero", "enchant", "EQUIPMENT_ENCHANTED", 5, occurredAt),
	}
	transaction, err := p.Begin(ctx, tx.Options{Isolation: tx.Serializable})
	if err != nil {
		t.Fatal(err)
	}
	defer transaction.Rollback(ctx)
	store := eventstore.Store{}
	for _, row := range rows {
		if _, err := store.InsertPlayerFactTx(ctx, transaction, row); err != nil {
			t.Fatalf("insert fact %s: %v", row.Kind, err)
		}
	}
	if err := transaction.Commit(ctx); err != nil {
		t.Fatal(err)
	}
}

func newOpenServiceFact(t *testing.T, a identity.ActorContext, domain, key, kind string, delta int64, at time.Time) appevents.PlayerFactRow {
	t.Helper()
	fact := objective.Fact{PlayerID: a.PlayerID, SourceDomain: domain, SourceBusinessKey: key, Kind: kind, Delta: delta}
	factKey, err := fact.Key()
	if err != nil {
		t.Fatal(err)
	}
	return appevents.PlayerFactRow{PlayerID: a.PlayerID, FactKey: factKey, Kind: kind, SourceDomain: domain, SourceBusinessKey: key, Delta: delta, OccurredAt: at}
}

func newOpenServiceItemStack(t *testing.T, p *pg.Pool, a identity.ActorContext, itemID int64) int64 {
	t.Helper()
	stack, _, err := (i5store.Store{}).ReadStackTx(ctx, p, a.PlayerID, itemID)
	if err != nil {
		t.Fatal(err)
	}
	return stack.Quantity
}

func TestEventNewOpenServiceRetires1042(t *testing.T) {
	p := pool(t)
	installed(t, p)
	a := bornActorOn(t, p, 2)
	fixture := newOpenServiceServices(t, p, a)
	if _, served := fixture.modules.Served(1042); served {
		t.Fatal("1042 is still served by the module list")
	}
	if fixture.modules.Minigame(1042) != nil {
		t.Fatal("1042 still has a MINIGAME owner")
	}
	raw, err := os.ReadFile("../../../internal/content/events/definitions/1042.json")
	if err != nil {
		t.Fatal(err)
	}
	key, _ := ids.NewUUID()
	command, err := operator.NewCommand("events.definition.deploy", operator.Envelope{Principal: "root", Role: operator.RoleRoot, Scope: "global", Reason: "i11a event newopenservice retire 1042", SemanticKey: key.String()}, json.RawMessage(raw))
	if err != nil {
		t.Fatal(err)
	}
	outcome, err := petgiftOperatorBus(t, p, fixture.modules).Execute(ctx, command)
	if err != nil {
		t.Fatal(err)
	}
	if outcome.State != operator.StateRefused {
		t.Fatalf("deploy 1042 state = %s %s", outcome.State, outcome.Result)
	}
	var refusal struct {
		Code    string `json:"error_code"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal(outcome.Result, &refusal); err != nil {
		t.Fatal(err)
	}
	if refusal.Code != appevents.CodeDefinitionInvalid {
		t.Fatalf("refusal = %#v", refusal)
	}
}

func requireNewOpenServiceRefused(t *testing.T, response httpedge.Response, status int) {
	t.Helper()
	if response.HTTPStatus != status || petgiftNumber(t, response.Body["error_code"]) == 0 {
		t.Fatalf("want %d with an error code, got %d %#v", status, response.HTTPStatus, response.Body)
	}
}
