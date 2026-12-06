//go:build postgres

package playerdisplay_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"strconv"
	"testing"
	"time"

	pg "gxb.local/backend/v2/internal/adapters/postgres"
	"gxb.local/backend/v2/internal/adapters/postgres/characterstore"
	"gxb.local/backend/v2/internal/adapters/postgres/eventstore"
	"gxb.local/backend/v2/internal/adapters/postgres/i4store"
	"gxb.local/backend/v2/internal/adapters/stockruntime"
	"gxb.local/backend/v2/internal/application/activitydirectory"
	appevents "gxb.local/backend/v2/internal/application/events"
	appeventswavee8e "gxb.local/backend/v2/internal/application/events/wavee8e"
	"gxb.local/backend/v2/internal/application/operator"
	eventscontent "gxb.local/backend/v2/internal/content/events"
	d "gxb.local/backend/v2/internal/domain/events/wavee8e"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/domain/objective"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
	"gxb.local/backend/v2/internal/protocol/httpedge"
)

var waveE8EActivityIDs = []int64{
	d.TrainingActivityID,
	d.SkinWarmup2ActivityID,
	d.CvWarmupActivityID,
	d.Training2ActivityID,
}

func waveE8EModules(t *testing.T, p *pg.Pool) appevents.Modules {
	t.Helper()
	child := func(activityID int64) appeventswavee8e.Child {
		return appeventswavee8e.Child{
			ActivityID: activityID, Claims: eventstore.Store{},
			Heroes: characterstore.Store{Queryer: p}, Gifts: eventstore.ContentGifts{},
			Entitlements: extensionEntitlements(p),
		}
	}
	modules, err := appevents.NewModules(append(appevents.CoreModules(),
		appeventswavee8e.Module(child(d.TrainingActivityID)),
		appeventswavee8e.Module(child(d.SkinWarmup2ActivityID)),
		appeventswavee8e.Module(child(d.CvWarmupActivityID)),
		appeventswavee8e.Module(child(d.Training2ActivityID)))...)
	if err != nil {
		t.Fatal(err)
	}
	return modules
}

// waveE8EDeployAndSchedule deploys the shipped definition and starts the
// occurrence now, so the fact window contains the rows the test appends.
func waveE8EDeployAndSchedule(t *testing.T, p *pg.Pool, modules appevents.Modules, activityID int64, duration string) {
	t.Helper()
	files, err := eventscontent.Definitions()
	if err != nil {
		t.Fatal(err)
	}
	var body json.RawMessage
	for _, file := range files {
		if file.Name == strconv.FormatInt(activityID, 10)+".json" {
			body = file.Body
		}
	}
	if body == nil {
		t.Fatalf("no shipped definition %d", activityID)
	}
	key, err := ids.NewUUID()
	if err != nil {
		t.Fatal(err)
	}
	command, err := operator.NewCommand("events.definition.deploy", operator.Envelope{Principal: "root", Role: operator.RoleRoot, Scope: "global", Reason: "T0076-E8E native", SemanticKey: key.String()}, body)
	if err != nil {
		t.Fatal(err)
	}
	outcome, err := extensionBus(t, p, modules).Execute(ctx, command)
	if err != nil || outcome.State != operator.StateApplied {
		t.Fatalf("deploy %d: %v %s %s", activityID, err, outcome.State, outcome.Result)
	}
	payload, _ := json.Marshal(map[string]any{
		"activity_id": activityID, "logical_server_ids": []int64{1},
		"duration": duration, "start": time.Now().UTC().Add(-time.Hour).Format(time.RFC3339),
	})
	key, _ = ids.NewUUID()
	command, err = operator.NewCommand("events.schedule", operator.Envelope{Principal: "root", Role: operator.RoleRoot, Scope: "global", Reason: "T0076-E8E native", SemanticKey: key.String()}, payload)
	if err != nil {
		t.Fatal(err)
	}
	outcome, err = extensionBus(t, p, modules).Execute(ctx, command)
	if err != nil || outcome.State != operator.StateApplied {
		t.Fatalf("schedule %d: %v %s %s", activityID, err, outcome.State, outcome.Result)
	}
}

func waveE8EActivity(t *testing.T, p *pg.Pool, a identity.ActorContext, modules appevents.Modules) stockruntime.ActivityDispatcher {
	t.Helper()
	registrations := appevents.ActivityRegistrations(eventstore.Store{}, p, nil, modules, waveE8EActivityIDs)
	registry, err := activitydirectory.NewRegistry(registrations, nil)
	if err != nil {
		t.Fatal(err)
	}
	runtime := activitydirectory.Runtime{Directory: activitydirectory.Directory{Registry: registry}, Time: pg.AuthoritativeTime{Queryer: p}}
	return stockruntime.ActivityDispatcher{Authority: playtestAuthority{a}, Service: runtime, Reads: tx.Runner{DB: p}, Levels: i4store.PlayerDirectoryReader{}}
}

// waveE8EFacts appends count facts of one kind inside the occurrence window.
func waveE8EFacts(t *testing.T, p *pg.Pool, a identity.ActorContext, kind, domain string, count int) {
	t.Helper()
	for index := 0; index < count; index++ {
		exec(t, p, `INSERT INTO event_player_facts(
			player_id,fact_key,kind,source_domain,source_business_key,delta,value,occurred_at)
			VALUES($1,$2,$3,$4,$5,1,1,clock_timestamp())`,
			int64(a.PlayerID), fmt.Sprintf("e8e-%s-%d-%s", kind, index, uuid().String()), kind, domain, uuid().String())
	}
}

// TestEventWaveE8ENative drives the four shipped E8E definitions through the
// production deploy and schedule commands, then proves the MID 229 details,
// the MID 231 mission grant, its exact replay, the already-claimed refusal and
// 1164's awardless participation row.
func TestEventWaveE8ENative(t *testing.T) {
	p := pool(t)
	revision := installed(t, p)
	for _, activityID := range waveE8EActivityIDs {
		extensionReset(t, p, activityID)
	}
	a := bornActor(t, p)
	bornHero(t, p, a, revision, d.TrainingPartnerID, d.TrainingPartnerID)
	bornHero(t, p, a, revision, d.Training2PartnerID, d.Training2PartnerID)
	exec(t, p, `DELETE FROM event_player_facts WHERE player_id=$1`, int64(a.PlayerID))
	modules := waveE8EModules(t, p)
	for _, spec := range []struct {
		activityID int64
		duration   string
	}{
		{d.TrainingActivityID, "120h"},
		{d.SkinWarmup2ActivityID, "192h"},
		{d.CvWarmupActivityID, "permanent"},
		{d.Training2ActivityID, "168h"},
	} {
		waveE8EDeployAndSchedule(t, p, modules, spec.activityID, spec.duration)
	}
	activity := waveE8EActivity(t, p, a, modules)
	service := extensionClaims(t, p, modules)
	reward := stockruntime.ActivityRewardDispatcher{Authority: playtestAuthority{a}, Service: service}

	// Fresh details carry the full mission table and nothing is complete.
	for _, activityID := range waveE8EActivityIDs[:3] {
		details := waveE2Details(t, activity, a, activityID)
		if _, present := details["mission_list"]; !present {
			t.Fatalf("%d fresh details = %#v", activityID, details)
		}
	}
	if details := waveE2Details(t, activity, a, d.SkinWarmup2ActivityID); details["server_count"] != int64(0) {
		t.Fatalf("1146 server_count = %#v", details["server_count"])
	}
	if response := waveE8EClaim(t, reward, a, map[string]any{"activity_id": d.TrainingActivityID, "award_id": 1}); response.HTTPStatus != http.StatusConflict {
		t.Fatalf("1140 without battles: %d %#v", response.HTTPStatus, response.Body)
	}

	// Five Top Floor fights and five campaign clears carry no formation, so
	// they must not complete the partner or faction battle rows; only the
	// partner-state rows (born at 5 stars) are complete.
	waveE8EFacts(t, p, a, objective.PVPFightKind, "top-floor", 5)
	waveE8EFacts(t, p, a, "CAMPAIGN_NORMAL_WIN", "campaign", 5)
	for _, activityID := range []int64{d.TrainingActivityID, d.Training2ActivityID} {
		details := waveE2Details(t, activity, a, activityID)
		list := details["mission_list"].([]any)
		for index := 0; index < 2; index++ {
			row := list[index].(map[string]any)
			if waveE8BNumber(t, row["count"]) != 0 || waveE8BNumber(t, row["is_complete"]) != 0 {
				t.Fatalf("%d unscoped battle row %d = %#v", activityID, index+1, row)
			}
		}
		for index := 2; index < 4; index++ {
			if waveE8BNumber(t, list[index].(map[string]any)["is_complete"]) != 1 {
				t.Fatalf("%d star row %d = %#v", activityID, index+1, list[index])
			}
		}
	}
	details1146 := waveE2Details(t, activity, a, d.SkinWarmup2ActivityID)
	list1146 := details1146["mission_list"].([]any)
	for index := 0; index < 3; index++ {
		row := list1146[index].(map[string]any)
		if waveE8BNumber(t, row["count"]) != 0 || waveE8BNumber(t, row["is_complete"]) != 0 {
			t.Fatalf("1146 faction row %d = %#v", index+1, row)
		}
	}
	if waveE8BNumber(t, details1146["server_count"]) != 0 {
		t.Fatalf("1146 server_count = %#v", details1146["server_count"])
	}
	for _, awardID := range []int64{3, 4} {
		if response := waveE8EClaim(t, reward, a, map[string]any{"activity_id": d.SkinWarmup2ActivityID, "award_id": awardID}); response.HTTPStatus != http.StatusConflict {
			t.Fatalf("1146 row %d without scoped facts = %d", awardID, response.HTTPStatus)
		}
	}

	var trainingClaimOp operation.Context
	var trainingFirst httpedge.Response
	// The gift of mission 3 grants 40001277 x20 for 1140 and 40001276 x20 for
	// 1197. A fresh operation that hits the stored entitlement returns its
	// complete projection, and the exact operation replay returns the frozen
	// snapshot.
	for _, spec := range []struct {
		activityID int64
		item       int64
	}{
		{d.TrainingActivityID, 40001277},
		{d.Training2ActivityID, 40001276},
	} {
		before := waveE8AStackQuantity(t, p, a.PlayerID, spec.item)
		claimOp := op()
		first := waveE8EClaimOp(t, reward, a, map[string]any{"activity_id": spec.activityID, "award_id": 3}, claimOp)
		body := waveE1BReply(t, first)
		awards := waveE8AAwards(t, body["awards"])
		if _, amount := waveE8AAwardItem(t, awards, spec.item); amount != 20 {
			t.Fatalf("%d awards = %#v", spec.activityID, awards)
		}
		if got := waveE8AStackQuantity(t, p, a.PlayerID, spec.item) - before; got != 20 {
			t.Fatalf("%d granted %d of %d", spec.activityID, got, spec.item)
		}
		if awards := body["base_info"].(map[string]any)["is_awards"].([]any); waveE8BNumber(t, awards[2]) != 1 {
			t.Fatalf("%d base_info = %#v", spec.activityID, body["base_info"])
		}
		replay := waveE8EClaimOp(t, reward, a, map[string]any{"activity_id": spec.activityID, "award_id": 3}, claimOp)
		if replay.HTTPStatus != http.StatusOK || !reflect.DeepEqual(replay.Body, first.Body) {
			t.Fatalf("%d replay status=%d body=%#v first=%#v", spec.activityID, replay.HTTPStatus, replay.Body, first.Body)
		}
		duplicate := waveE8EClaim(t, reward, a, map[string]any{"activity_id": spec.activityID, "award_id": 3})
		duplicateBody := waveE1BReply(t, duplicate)
		if duplicate.HTTPStatus != http.StatusOK {
			t.Fatalf("%d fresh duplicate = %d %#v", spec.activityID, duplicate.HTTPStatus, duplicate.Body)
		}
		if _, amount := waveE8AAwardItem(t, waveE8AAwards(t, duplicateBody["awards"]), spec.item); amount != 20 {
			t.Fatalf("%d fresh duplicate awards = %#v", spec.activityID, duplicateBody["awards"])
		}
		if awards := duplicateBody["base_info"].(map[string]any)["is_awards"].([]any); waveE8BNumber(t, awards[2]) != 1 {
			t.Fatalf("%d fresh duplicate base_info = %#v", spec.activityID, duplicateBody["base_info"])
		}
		if spec.activityID == d.TrainingActivityID {
			trainingClaimOp, trainingFirst = claimOp, first
		}
	}
	details := waveE2Details(t, activity, a, d.TrainingActivityID)
	if waveE8BNumber(t, details["base_info"].(map[string]any)["is_awards"].([]any)[2]) != 1 {
		t.Fatalf("1140 after claim = %#v", details)
	}

	// 1164 has no award: the claim records one participation row and returns
	// the refreshed base_info only.
	if !service.DailyClaimAvailable(d.CvWarmupActivityID) {
		t.Fatal("1164 must accept a no-award MID 231 request")
	}
	shareOp := op()
	firstShare := waveE8EClaimOp(t, reward, a, map[string]any{"activity_id": d.CvWarmupActivityID}, shareOp)
	shareBody := waveE1BReply(t, firstShare)
	if waveE8BNumber(t, shareBody["base_info"].(map[string]any)["is_awarded"]) != 1 {
		t.Fatalf("1164 reply = %#v", shareBody)
	}
	if awards, present := shareBody["awards"]; present && len(waveE8AAwards(t, awards)) != 0 {
		t.Fatalf("1164 awards = %#v", awards)
	}
	if details := waveE2Details(t, activity, a, d.CvWarmupActivityID); waveE8BNumber(t, details["base_info"].(map[string]any)["is_awarded"]) != 1 {
		t.Fatalf("1164 details = %#v", details)
	}
	replayShare := waveE8EClaimOp(t, reward, a, map[string]any{"activity_id": d.CvWarmupActivityID}, shareOp)
	if replayShare.HTTPStatus != http.StatusOK || !reflect.DeepEqual(replayShare.Body, firstShare.Body) {
		t.Fatalf("1164 replay status=%d body=%#v first=%#v", replayShare.HTTPStatus, replayShare.Body, firstShare.Body)
	}

	// The exact operation replay answers its frozen snapshot after the
	// occurrence has ended; a new operation on a new row is refused.
	exec(t, p, `UPDATE event_occurrences SET ends_at=now()-interval '2 minutes', claim_until=now()-interval '1 minute' WHERE activity_id=$1`, d.TrainingActivityID)
	postEnd := waveE8EClaimOp(t, reward, a, map[string]any{"activity_id": d.TrainingActivityID, "award_id": 3}, trainingClaimOp)
	if postEnd.HTTPStatus != http.StatusOK || !reflect.DeepEqual(postEnd.Body, trainingFirst.Body) {
		t.Fatalf("post-end replay status=%d body=%#v first=%#v", postEnd.HTTPStatus, postEnd.Body, trainingFirst.Body)
	}
	if response := waveE8EClaim(t, reward, a, map[string]any{"activity_id": d.TrainingActivityID, "award_id": 4}); response.HTTPStatus != http.StatusConflict {
		t.Fatalf("post-end fresh claim = %d %#v", response.HTTPStatus, response.Body)
	}
}

func waveE8EClaim(t *testing.T, reward stockruntime.ActivityRewardDispatcher, a identity.ActorContext, params map[string]any) httpedge.Response {
	t.Helper()
	return waveE8EClaimOp(t, reward, a, params, op())
}

func waveE8EClaimOp(t *testing.T, reward stockruntime.ActivityRewardDispatcher, a identity.ActorContext, params map[string]any, at operation.Context) httpedge.Response {
	t.Helper()
	return reward.Dispatch(ctx, playtestRequestOp(a, 231, params, at))
}
