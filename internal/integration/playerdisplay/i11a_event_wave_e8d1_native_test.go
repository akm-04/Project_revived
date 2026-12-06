//go:build postgres

package playerdisplay_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strconv"
	"testing"
	"time"

	"gxb.local/backend/v2/internal/adapters/postgres"
	"gxb.local/backend/v2/internal/adapters/postgres/commerceprivilegestore"
	"gxb.local/backend/v2/internal/adapters/postgres/eventstore"
	"gxb.local/backend/v2/internal/adapters/postgres/i4store"
	"gxb.local/backend/v2/internal/adapters/stockruntime"
	"gxb.local/backend/v2/internal/application/activitydirectory"
	appevents "gxb.local/backend/v2/internal/application/events"
	appwavee8d1 "gxb.local/backend/v2/internal/application/events/wavee8d1"
	"gxb.local/backend/v2/internal/application/operator"
	eventscontent "gxb.local/backend/v2/internal/content/events"
	"gxb.local/backend/v2/internal/domain/events/wavee8d1"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/domain/modes"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/tx"
	"gxb.local/backend/v2/internal/protocol/replyconformance"
)

var waveE8D1ActivityIDs = []int64{
	wavee8d1.DailyRechargeActivityID,
	wavee8d1.ContractGiveawayActivityID,
	wavee8d1.SakuraRechargeActivityID,
	wavee8d1.IndonesianDateActivityID,
}

func waveE8D1Modules(t *testing.T, p *postgres.Pool) appevents.Modules {
	t.Helper()
	child := func(activityID int64) appwavee8d1.Child {
		return appwavee8d1.Child{
			ActivityID:   activityID,
			Entitlements: extensionEntitlements(p),
			Claims:       eventstore.Store{},
			Charges:      commerceprivilegestore.Store{},
			Levels:       i4store.PlayerDirectoryReader{},
			Gifts:        eventstore.ContentGifts{},
		}
	}
	modules, err := appevents.NewModules(append(appevents.CoreModules(),
		appwavee8d1.Module(child(wavee8d1.DailyRechargeActivityID)),
		appwavee8d1.Module(child(wavee8d1.ContractGiveawayActivityID)),
		appwavee8d1.Module(child(wavee8d1.SakuraRechargeActivityID)),
		appwavee8d1.Module(child(wavee8d1.IndonesianDateActivityID)))...)
	if err != nil {
		t.Fatal(err)
	}
	return modules
}

// waveE8D1DeployAndSchedule deploys the shipped definition and starts the
// occurrence at a chosen instant, so event 1002/1019 can be driven onto a
// specific game day.
func waveE8D1DeployAndSchedule(t *testing.T, p *postgres.Pool, modules appevents.Modules, activityID int64, duration string, start time.Time) {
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
	command, err := operator.NewCommand("events.definition.deploy", operator.Envelope{Principal: "root", Role: operator.RoleRoot, Scope: "global", Reason: "T0076-E8D1 native", SemanticKey: key.String()}, body)
	if err != nil {
		t.Fatal(err)
	}
	outcome, err := extensionBus(t, p, modules).Execute(ctx, command)
	if err != nil || outcome.State != operator.StateApplied {
		t.Fatalf("deploy %d: %v %s %s", activityID, err, outcome.State, outcome.Result)
	}
	payload, _ := json.Marshal(map[string]any{
		"activity_id": activityID, "logical_server_ids": []int64{1},
		"duration": duration, "start": start.Format(time.RFC3339),
	})
	key, _ = ids.NewUUID()
	command, err = operator.NewCommand("events.schedule", operator.Envelope{Principal: "root", Role: operator.RoleRoot, Scope: "global", Reason: "T0076-E8D1 native", SemanticKey: key.String()}, payload)
	if err != nil {
		t.Fatal(err)
	}
	outcome, err = extensionBus(t, p, modules).Execute(ctx, command)
	if err != nil || outcome.State != operator.StateApplied {
		t.Fatalf("schedule %d: %v %s %s", activityID, err, outcome.State, outcome.Result)
	}
}
func waveE8D1Activity(t *testing.T, p *postgres.Pool, a identity.ActorContext, modules appevents.Modules) stockruntime.ActivityDispatcher {
	t.Helper()
	registrations := appevents.ActivityRegistrations(eventstore.Store{}, p, nil, modules, waveE8D1ActivityIDs)
	registry, err := activitydirectory.NewRegistry(registrations, nil)
	if err != nil {
		t.Fatal(err)
	}
	runtime := activitydirectory.Runtime{Directory: activitydirectory.Directory{Registry: registry}, Time: postgres.AuthoritativeTime{Queryer: p}}
	return stockruntime.ActivityDispatcher{Authority: playtestAuthority{a}, Service: runtime, Reads: tx.Runner{DB: p}, Levels: i4store.PlayerDirectoryReader{}}
}

func waveE8D1Claim(t *testing.T, reward stockruntime.ActivityRewardDispatcher, a identity.ActorContext, params map[string]any) (int, map[string]any) {
	t.Helper()
	response := reward.Dispatch(ctx, playtestRequestOp(a, 231, params, op()))
	return response.HTTPStatus, response.Body
}

func requireWaveE8D1ClaimOK(t *testing.T, reward stockruntime.ActivityRewardDispatcher, a identity.ActorContext, params map[string]any, label string) (map[string]any, []byte) {
	t.Helper()
	status, body := waveE8D1Claim(t, reward, a, params)
	if status != http.StatusOK {
		t.Fatalf("%s: %d %#v", label, status, body)
	}
	replyconformance.Check(t, 231, body)
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	return body, raw
}

func requireWaveE8D1Conflict(t *testing.T, reward stockruntime.ActivityRewardDispatcher, a identity.ActorContext, params map[string]any, label string) {
	t.Helper()
	if status, body := waveE8D1Claim(t, reward, a, params); status != http.StatusConflict {
		t.Fatalf("%s: %d %#v, want 409", label, status, body)
	}
}

// TestEventWaveE8D1Native drives the four charge-threshold windows through the
// real operator deploy, the real charge ledger and the shared claim ledger:
// 1002 claims the current game day with no award id, 1019 opens row 1 only on
// event day 2 at level 15 and row 2 above 300 lifetime charge, 1047 walks five
// recharge tiers, and 1093 walks six sequential date steps.
func TestEventWaveE8D1Native(t *testing.T) {
	p := pool(t)
	revision := installed(t, p)
	for _, activityID := range waveE8D1ActivityIDs {
		extensionReset(t, p, activityID)
	}
	a := bornActor(t, p)
	modules := waveE8D1Modules(t, p)
	now := time.Now().UTC()
	previousGameDay := modes.DayBegins(modes.Day(now)).Add(-time.Hour)
	for _, spec := range []struct {
		activityID int64
		duration   string
		start      time.Time
	}{
		{wavee8d1.DailyRechargeActivityID, "3d", now.Add(-time.Hour)},
		{wavee8d1.ContractGiveawayActivityID, "3d", previousGameDay},
		{wavee8d1.SakuraRechargeActivityID, "7d", now.Add(-time.Hour)},
		{wavee8d1.IndonesianDateActivityID, "120h", now.Add(-time.Hour)},
	} {
		waveE8D1DeployAndSchedule(t, p, modules, spec.activityID, spec.duration, spec.start)
	}
	activity := waveE8D1Activity(t, p, a, modules)
	service := extensionClaims(t, p, modules)
	reward := stockruntime.ActivityRewardDispatcher{Authority: playtestAuthority{a}, Service: service}

	if !service.DailyClaimAvailable(wavee8d1.DailyRechargeActivityID) {
		t.Fatal("1002 must accept a no-award MID 231 request")
	}
	for _, activityID := range waveE8D1ActivityIDs[1:] {
		if service.DailyClaimAvailable(activityID) {
			t.Fatalf("%d must require its award_id", activityID)
		}
	}

	// Fresh details are indexed reads only.
	if details := waveE2Details(t, activity, a, wavee8d1.DailyRechargeActivityID); details["charge_count"] != int64(0) || details["can_award"] != int64(0) || details["is_awarded"] != int64(0) {
		t.Fatalf("1002 fresh details = %#v", details)
	}
	if details := waveE2Details(t, activity, a, wavee8d1.ContractGiveawayActivityID); details["day_count"] != int64(2) || details["is_awards"] != "0|0" || details["is_awarded"] != int64(0) {
		t.Fatalf("1019 fresh details = %#v", details)
	}
	if details := waveE2Details(t, activity, a, wavee8d1.SakuraRechargeActivityID); details["charge_count"] != int64(0) || details["is_awards"] != "0|0|0|0|0" {
		t.Fatalf("1047 fresh details = %#v", details)
	}
	if details := waveE2Details(t, activity, a, wavee8d1.IndonesianDateActivityID); details["day_count"] != int64(1) || details["charge_count"] != int64(0) || details["is_awarded"] != int64(0) {
		t.Fatalf("1093 fresh details = %#v", details)
	}

	// No charge, no claim.
	requireWaveE8D1Conflict(t, reward, a, map[string]any{"activity_id": wavee8d1.DailyRechargeActivityID}, "1002 without charge")
	requireWaveE8D1Conflict(t, reward, a, map[string]any{"activity_id": wavee8d1.ContractGiveawayActivityID, "award_id": 1}, "1019 row 1 at level 1")
	requireWaveE8D1Conflict(t, reward, a, map[string]any{"activity_id": wavee8d1.SakuraRechargeActivityID, "award_id": 1}, "1047 without charge")
	requireWaveE8D1Conflict(t, reward, a, map[string]any{"activity_id": wavee8d1.IndonesianDateActivityID, "award_id": 2}, "1093 out of order")

	// One 10000-diamond paid tap moves every recharge counter.
	tapRecharge(t, p, revision, a, 80001002, uuid().String())
	if details := waveE2Details(t, activity, a, wavee8d1.DailyRechargeActivityID); details["charge_count"] != int64(10000) || details["can_award"] != int64(1) {
		t.Fatalf("1002 charged details = %#v", details)
	}
	if details := waveE2Details(t, activity, a, wavee8d1.ContractGiveawayActivityID); details["is_awards"] != "0|0" {
		t.Fatalf("1019 charged details = %#v", details)
	}
	if details := waveE2Details(t, activity, a, wavee8d1.SakuraRechargeActivityID); details["charge_count"] != int64(10000) {
		t.Fatalf("1047 charged details = %#v", details)
	}
	if details := waveE2Details(t, activity, a, wavee8d1.IndonesianDateActivityID); details["charge_count"] != int64(10000) || details["day_count"] != int64(1) {
		t.Fatalf("1093 charged details = %#v", details)
	}

	// 1002: the server picks the current game day's row; the reply replays.
	itemBefore := stackQuantity(t, p, a.PlayerID, 50001002)
	_, firstRaw := requireWaveE8D1ClaimOK(t, reward, a, map[string]any{"activity_id": wavee8d1.DailyRechargeActivityID}, "1002 day claim")
	if got := stackQuantity(t, p, a.PlayerID, 50001002) - itemBefore; got != 10 {
		t.Fatalf("1002 granted %d of 50001002, want 10", got)
	}
	if details := waveE2Details(t, activity, a, wavee8d1.DailyRechargeActivityID); details["is_awarded"] != int64(1) || details["can_award"] != int64(0) {
		t.Fatalf("1002 claimed details = %#v", details)
	}
	itemAfter := stackQuantity(t, p, a.PlayerID, 50001002)
	status, replay := waveE8D1Claim(t, reward, a, map[string]any{"activity_id": wavee8d1.DailyRechargeActivityID})
	if status != http.StatusOK {
		t.Fatalf("1002 replay: %d %#v", status, replay)
	}
	replayRaw, _ := json.Marshal(replay)
	if !bytes.Equal(firstRaw, replayRaw) || stackQuantity(t, p, a.PlayerID, 50001002) != itemAfter {
		t.Fatal("1002 exact replay answered another body or granted again")
	}

	// 1019: row 1 opens on event day 2 at level 15, row 2 above lifetime 300.
	compositeLevel(t, p, a, revision, 15)
	boundary := stackQuantity(t, p, a.PlayerID, 40001005)
	requireWaveE8D1ClaimOK(t, reward, a, map[string]any{"activity_id": wavee8d1.ContractGiveawayActivityID, "award_id": 1}, "1019 row 1")
	requireWaveE8D1ClaimOK(t, reward, a, map[string]any{"activity_id": wavee8d1.ContractGiveawayActivityID, "award_id": 2}, "1019 row 2")
	if got := stackQuantity(t, p, a.PlayerID, 40001005) - boundary; got != 70 {
		t.Fatalf("1019 granted %d of 40001005, want 20+50", got)
	}
	if details := waveE2Details(t, activity, a, wavee8d1.ContractGiveawayActivityID); details["is_awards"] != "1|1" || details["is_awarded"] != int64(1) {
		t.Fatalf("1019 claimed details = %#v", details)
	}

	// 1047: two more taps reach the 24900 top row; each row claims once.
	tapRecharge(t, p, revision, a, 80001002, uuid().String())
	tapRecharge(t, p, revision, a, 80001002, uuid().String())
	if details := waveE2Details(t, activity, a, wavee8d1.SakuraRechargeActivityID); details["charge_count"] != int64(30000) {
		t.Fatalf("1047 charged details = %#v", details)
	}
	sakuraBefore := stackQuantity(t, p, a.PlayerID, 50005149)
	for row := int64(1); row <= 5; row++ {
		requireWaveE8D1ClaimOK(t, reward, a, map[string]any{"activity_id": wavee8d1.SakuraRechargeActivityID, "award_id": row}, "1047 row")
	}
	if got := stackQuantity(t, p, a.PlayerID, 50005149) - sakuraBefore; got != 25 {
		t.Fatalf("1047 granted %d of 50005149, want 5+20", got)
	}
	if details := waveE2Details(t, activity, a, wavee8d1.SakuraRechargeActivityID); details["is_awards"] != "1|1|1|1|1" {
		t.Fatalf("1047 claimed details = %#v", details)
	}

	// 1093: the six date steps are claimed in order and the reply carries the
	// refreshed is_awarded the window reads (Activity1093.lua:206).
	dateBefore := stackQuantity(t, p, a.PlayerID, 50001086)
	first, _ := requireWaveE8D1ClaimOK(t, reward, a, map[string]any{"activity_id": wavee8d1.IndonesianDateActivityID, "award_id": 1}, "1093 step 1")
	if first["is_awarded"] != int64(0) {
		t.Fatalf("1093 step 1 reply = %#v, want is_awarded=0 while steps 2..6 remain", first)
	}
	if got := stackQuantity(t, p, a.PlayerID, 50001086) - dateBefore; got != 5 {
		t.Fatalf("1093 step 1 granted %d of 50001086, want 5", got)
	}
	for row := int64(2); row <= 6; row++ {
		stepReply, _ := requireWaveE8D1ClaimOK(t, reward, a, map[string]any{"activity_id": wavee8d1.IndonesianDateActivityID, "award_id": row}, "1093 step")
		wantAwarded := int64(0)
		if row == 6 {
			wantAwarded = 1
		}
		if stepReply["is_awarded"] != wantAwarded {
			t.Fatalf("1093 step %d reply = %#v, want is_awarded=%d", row, stepReply, wantAwarded)
		}
	}
	if details := waveE2Details(t, activity, a, wavee8d1.IndonesianDateActivityID); details["day_count"] != int64(0) || details["is_awarded"] != int64(1) {
		t.Fatalf("1093 claimed details = %#v", details)
	}
	lastBefore := stackQuantity(t, p, a.PlayerID, 60001343)
	_, lastRaw := requireWaveE8D1ClaimOK(t, reward, a, map[string]any{"activity_id": wavee8d1.IndonesianDateActivityID, "award_id": 6}, "1093 step 6 replay")
	dateStatus, dateBody := waveE8D1Claim(t, reward, a, map[string]any{"activity_id": wavee8d1.IndonesianDateActivityID, "award_id": 6})
	dateRaw, _ := json.Marshal(dateBody)
	if dateStatus != http.StatusOK || !bytes.Equal(lastRaw, dateRaw) || stackQuantity(t, p, a.PlayerID, 60001343) != lastBefore {
		t.Fatalf("1093 step 6 replay: %d %#v", dateStatus, dateBody)
	}
}
