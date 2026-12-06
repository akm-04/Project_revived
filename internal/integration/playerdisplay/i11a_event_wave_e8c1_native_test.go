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
	"gxb.local/backend/v2/internal/adapters/postgres/eventstore"
	"gxb.local/backend/v2/internal/adapters/stockruntime"
	"gxb.local/backend/v2/internal/application/activitydirectory"
	appevents "gxb.local/backend/v2/internal/application/events"
	appwavee8c1 "gxb.local/backend/v2/internal/application/events/wavee8c1"
	"gxb.local/backend/v2/internal/application/operator"
	eventscontent "gxb.local/backend/v2/internal/content/events"
	"gxb.local/backend/v2/internal/domain/events/wavee8c1"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/domain/modes"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/tx"
	"gxb.local/backend/v2/internal/protocol/replyconformance"
)

var waveE8C1ActivityIDs = []int64{
	wavee8c1.HalloweenActivityID,
	wavee8c1.LanternActivityID,
	wavee8c1.AnniversaryCakeActivityID,
	wavee8c1.AnniversaryShareActivityID,
}

func waveE8C1Modules(t *testing.T, p *postgres.Pool) appevents.Modules {
	t.Helper()
	child := func(activityID int64) appwavee8c1.Child {
		return appwavee8c1.Child{
			ActivityID:   activityID,
			Entitlements: extensionEntitlements(p),
			Claims:       eventstore.Store{},
			Gifts:        eventstore.ContentGifts{},
		}
	}
	modules, err := appevents.NewModules(append(appevents.CoreModules(),
		appwavee8c1.Module(child(wavee8c1.HalloweenActivityID)),
		appwavee8c1.Module(child(wavee8c1.LanternActivityID)),
		appwavee8c1.Module(child(wavee8c1.AnniversaryCakeActivityID)),
		appwavee8c1.Module(child(wavee8c1.AnniversaryShareActivityID)))...)
	if err != nil {
		t.Fatal(err)
	}
	return modules
}

// waveE8C1DeployAndSchedule deploys the shipped definition and starts the
// occurrence at a chosen instant, so 1066 can be driven onto the second game day.
func waveE8C1DeployAndSchedule(t *testing.T, p *postgres.Pool, modules appevents.Modules, activityID int64, duration string, start time.Time) {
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
	command, err := operator.NewCommand("events.definition.deploy", operator.Envelope{Principal: "root", Role: operator.RoleRoot, Scope: "global", Reason: "T0076-E8C1 native", SemanticKey: key.String()}, body)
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
	command, err = operator.NewCommand("events.schedule", operator.Envelope{Principal: "root", Role: operator.RoleRoot, Scope: "global", Reason: "T0076-E8C1 native", SemanticKey: key.String()}, payload)
	if err != nil {
		t.Fatal(err)
	}
	outcome, err = extensionBus(t, p, modules).Execute(ctx, command)
	if err != nil || outcome.State != operator.StateApplied {
		t.Fatalf("schedule %d: %v %s %s", activityID, err, outcome.State, outcome.Result)
	}
}

func waveE8C1Activity(t *testing.T, p *postgres.Pool, a identity.ActorContext, modules appevents.Modules) stockruntime.ActivityDispatcher {
	t.Helper()
	registrations := appevents.ActivityRegistrations(eventstore.Store{}, p, nil, modules, waveE8C1ActivityIDs)
	registry, err := activitydirectory.NewRegistry(registrations, nil)
	if err != nil {
		t.Fatal(err)
	}
	runtime := activitydirectory.Runtime{Directory: activitydirectory.Directory{Registry: registry}, Time: postgres.AuthoritativeTime{Queryer: p}}
	return stockruntime.ActivityDispatcher{Authority: playtestAuthority{a}, Service: runtime, Reads: tx.Runner{DB: p}}
}

func waveE8C1Claim(t *testing.T, reward stockruntime.ActivityRewardDispatcher, a identity.ActorContext, params map[string]any) (int, map[string]any) {
	t.Helper()
	response := reward.Dispatch(ctx, playtestRequestOp(a, 231, params, op()))
	return response.HTTPStatus, response.Body
}

func requireWaveE8C1ClaimOK(t *testing.T, reward stockruntime.ActivityRewardDispatcher, a identity.ActorContext, params map[string]any, label string) (map[string]any, []byte) {
	t.Helper()
	status, body := waveE8C1Claim(t, reward, a, params)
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

func requireWaveE8C1Status(t *testing.T, reward stockruntime.ActivityRewardDispatcher, a identity.ActorContext, params map[string]any, want int, label string) {
	t.Helper()
	if status, body := waveE8C1Claim(t, reward, a, params); status != want {
		t.Fatalf("%s: %d %#v, want %d", label, status, body, want)
	}
}

// TestEventWaveE8C1Native drives the four holiday and anniversary windows through
// the real operator deploy, the real pinned content catalogue and the shared
// claim ledger: 1017 claims the current login day, 1041 projects its six-lantern
// window, 1066 eats the current day's cake and reads act_info.award_flag back,
// and 1095 claims its single share award.
func TestEventWaveE8C1Native(t *testing.T) {
	p := pool(t)
	installed(t, p)
	for _, activityID := range waveE8C1ActivityIDs {
		extensionReset(t, p, activityID)
	}
	a := bornActor(t, p)
	modules := waveE8C1Modules(t, p)
	now := time.Now().UTC()
	previousGameDay := modes.DayBegins(modes.Day(now)).Add(-time.Hour)
	for _, spec := range []struct {
		activityID int64
		duration   string
		start      time.Time
	}{
		{wavee8c1.HalloweenActivityID, "72h", now.Add(-time.Hour)},
		{wavee8c1.LanternActivityID, "144h", now.Add(-time.Hour)},
		{wavee8c1.AnniversaryCakeActivityID, "120h", previousGameDay},
		{wavee8c1.AnniversaryShareActivityID, "7d", now.Add(-time.Hour)},
	} {
		waveE8C1DeployAndSchedule(t, p, modules, spec.activityID, spec.duration, spec.start)
	}
	activity := waveE8C1Activity(t, p, a, modules)
	service := extensionClaims(t, p, modules)
	reward := stockruntime.ActivityRewardDispatcher{Authority: playtestAuthority{a}, Service: service}

	// Fresh details are indexed reads only.
	halloween := waveE2Details(t, activity, a, wavee8c1.HalloweenActivityID)
	if halloween["day_count"] != int64(1) || halloween["can_award"] != int64(1) ||
		halloween["is_awarded"] != int64(0) || halloween["is_awards"] != "0|0|0" {
		t.Fatalf("1017 fresh details = %#v", halloween)
	}
	lantern := waveE2Details(t, activity, a, wavee8c1.LanternActivityID)
	if lantern["days"] != int64(1) {
		t.Fatalf("1041 fresh details = %#v", lantern)
	}
	for _, key := range []string{"subject_status", "ans_status", "open_time"} {
		vector, ok := lantern[key].([]any)
		if !ok || len(vector) != 6 {
			t.Fatalf("1041 %s = %#v", key, lantern[key])
		}
		for index, value := range vector {
			if waveE8C1Number(t, value) != 0 {
				t.Fatalf("1041 %s[%d] = %#v, want the unbuilt riddle producer's zero", key, index, value)
			}
		}
	}
	cake := waveE2Details(t, activity, a, wavee8c1.AnniversaryCakeActivityID)
	if cake["day"] != int64(2) {
		t.Fatalf("1066 fresh details = %#v, want day 2 from a previous-game-day start", cake)
	}
	flags, ok := cake["award_flag"].([]any)
	if !ok || len(flags) != 5 {
		t.Fatalf("1066 award_flag = %#v", cake["award_flag"])
	}
	for index, value := range flags {
		if waveE8C1Number(t, value) != 0 {
			t.Fatalf("1066 award_flag[%d] = %#v, want 0", index, value)
		}
	}
	share := waveE2Details(t, activity, a, wavee8c1.AnniversaryShareActivityID)
	if share["is_award"] != int64(0) {
		t.Fatalf("1095 fresh details = %#v", share)
	}

	// The stock request shapes: only 1017 and 1066 accept a missing award id.
	if !service.DailyClaimAvailable(wavee8c1.HalloweenActivityID) || !service.DailyClaimAvailable(wavee8c1.AnniversaryCakeActivityID) {
		t.Fatal("1017 and 1066 must accept a no-award MID 231 request")
	}
	for _, activityID := range []int64{wavee8c1.LanternActivityID, wavee8c1.AnniversaryShareActivityID} {
		if service.DailyClaimAvailable(activityID) {
			t.Fatalf("%d must require its award_id", activityID)
		}
	}
	requireWaveE8C1Status(t, reward, a, map[string]any{"activity_id": wavee8c1.HalloweenActivityID, "award_id": 1}, http.StatusBadRequest, "1017 with award id")
	requireWaveE8C1Status(t, reward, a, map[string]any{"activity_id": wavee8c1.AnniversaryCakeActivityID, "award_id": 1}, http.StatusBadRequest, "1066 with award id")
	requireWaveE8C1Status(t, reward, a, map[string]any{"activity_id": wavee8c1.AnniversaryShareActivityID}, http.StatusBadRequest, "1095 without award id")
	requireWaveE8C1Status(t, reward, a, map[string]any{"activity_id": wavee8c1.AnniversaryShareActivityID, "award_id": 2}, http.StatusConflict, "1095 unknown award")
	requireWaveE8C1Status(t, reward, a, map[string]any{"activity_id": wavee8c1.LanternActivityID}, http.StatusBadRequest, "1041 without award id")
	requireWaveE8C1Status(t, reward, a, map[string]any{"activity_id": wavee8c1.LanternActivityID, "award_id": 1}, http.StatusConflict, "1041 has no MID 231 claim")

	// 1017: day one's gift (90001022) grants once and the details move on.
	itemBefore := stackQuantity(t, p, a.PlayerID, 50001002)
	_, firstRaw := requireWaveE8C1ClaimOK(t, reward, a, map[string]any{"activity_id": wavee8c1.HalloweenActivityID}, "1017 day one")
	if got := stackQuantity(t, p, a.PlayerID, 50001002) - itemBefore; got != 10 {
		t.Fatalf("1017 granted %d of 50001002, want 10", got)
	}
	if details := waveE2Details(t, activity, a, wavee8c1.HalloweenActivityID); details["can_award"] != int64(0) ||
		details["is_awarded"] != int64(1) || details["is_awards"] != "1|0|0" {
		t.Fatalf("1017 claimed details = %#v", details)
	}
	itemAfter := stackQuantity(t, p, a.PlayerID, 50001002)
	status, replay := waveE8C1Claim(t, reward, a, map[string]any{"activity_id": wavee8c1.HalloweenActivityID})
	replayRaw, _ := json.Marshal(replay)
	if status != http.StatusOK || !bytes.Equal(firstRaw, replayRaw) || stackQuantity(t, p, a.PlayerID, 50001002) != itemAfter {
		t.Fatal("1017 duplicate claim answered another body or granted again")
	}

	// 1066: the second game day eats cake two (90001387) and the reply carries
	// the refreshed act_info.award_flag the window assigns.
	cakeBefore := stackQuantity(t, p, a.PlayerID, 50001012)
	reply, cakeRaw := requireWaveE8C1ClaimOK(t, reward, a, map[string]any{"activity_id": wavee8c1.AnniversaryCakeActivityID}, "1066 day two")
	if got := stackQuantity(t, p, a.PlayerID, 50001012) - cakeBefore; got != 10 {
		t.Fatalf("1066 granted %d of 50001012, want 10", got)
	}
	actInfo, ok := reply["act_info"].(map[string]any)
	if !ok {
		t.Fatalf("1066 reply has no act_info: %#v", reply)
	}
	replyFlags := waveE8C1Flags(t, actInfo["award_flag"])
	if len(replyFlags) != 5 || replyFlags[0] != 0 || replyFlags[1] != 1 {
		t.Fatalf("1066 act_info = %#v", actInfo)
	}
	if details := waveE2Details(t, activity, a, wavee8c1.AnniversaryCakeActivityID); waveE8C1Number(t, details["award_flag"].([]any)[1]) != 1 {
		t.Fatalf("1066 claimed details = %#v", details)
	}
	cakeAfter := stackQuantity(t, p, a.PlayerID, 50001012)
	cakeStatus, cakeReplay := waveE8C1Claim(t, reward, a, map[string]any{"activity_id": wavee8c1.AnniversaryCakeActivityID})
	cakeReplayRaw, _ := json.Marshal(cakeReplay)
	if cakeStatus != http.StatusOK || !bytes.Equal(cakeRaw, cakeReplayRaw) || stackQuantity(t, p, a.PlayerID, 50001012) != cakeAfter {
		t.Fatalf("1066 duplicate claim: %d %#v", cakeStatus, cakeReplay)
	}

	// 1095: award 1 grants the single activity gift (99010001) once; both an
	// exact replay and a fresh duplicate answer the stored awards.
	shareBefore := stackQuantity(t, p, a.PlayerID, 50001016)
	firstOp := op()
	firstShare := reward.Dispatch(ctx, playtestRequestOp(a, 231, map[string]any{"activity_id": wavee8c1.AnniversaryShareActivityID, "award_id": 1}, firstOp))
	if firstShare.HTTPStatus != http.StatusOK {
		t.Fatalf("1095 award 1: %d %#v", firstShare.HTTPStatus, firstShare.Body)
	}
	replyconformance.Check(t, 231, firstShare.Body)
	if got := stackQuantity(t, p, a.PlayerID, 50001016) - shareBefore; got != 2 {
		t.Fatalf("1095 granted %d of 50001016, want 2", got)
	}
	if details := waveE2Details(t, activity, a, wavee8c1.AnniversaryShareActivityID); details["is_award"] != int64(1) {
		t.Fatalf("1095 claimed details = %#v", details)
	}
	shareAfter := stackQuantity(t, p, a.PlayerID, 50001016)
	exactReplay := reward.Dispatch(ctx, playtestRequestOp(a, 231, map[string]any{"activity_id": wavee8c1.AnniversaryShareActivityID, "award_id": 1}, firstOp))
	if exactReplay.HTTPStatus != http.StatusOK || !bytes.Equal([]byte(mustJSON(t, firstShare.Body)), []byte(mustJSON(t, exactReplay.Body))) {
		t.Fatalf("1095 exact replay: %d %#v", exactReplay.HTTPStatus, exactReplay.Body)
	}
	duplicate, duplicateRaw := requireWaveE8C1ClaimOK(t, reward, a, map[string]any{"activity_id": wavee8c1.AnniversaryShareActivityID, "award_id": 1}, "1095 duplicate")
	if !bytes.Equal([]byte(mustJSON(t, duplicate)), duplicateRaw) || stackQuantity(t, p, a.PlayerID, 50001016) != shareAfter {
		t.Fatal("1095 duplicate claim granted again")
	}

	// 1041 never claims, so its ledger stays empty.
	var lanternClaims int64
	if err := p.QueryRow(ctx, "SELECT COUNT(*) FROM player_event_claims WHERE occurrence_id IN (SELECT id FROM event_occurrences WHERE activity_id=$1)", wavee8c1.LanternActivityID).Scan(&lanternClaims); err != nil {
		t.Fatal(err)
	}
	if lanternClaims != 0 {
		t.Fatalf("1041 wrote %d claim rows", lanternClaims)
	}
}

// waveE8C1Flags reads one day vector: a details vector is normalised through
// JSON ([]any of json.Number) while the claim reply keeps the typed []int64.
func waveE8C1Flags(t *testing.T, value any) []int64 {
	t.Helper()
	switch typed := value.(type) {
	case []int64:
		return typed
	case []any:
		out := make([]int64, len(typed))
		for index, element := range typed {
			out[index] = waveE8C1Number(t, element)
		}
		return out
	default:
		t.Fatalf("details vector %#v is not a number array", value)
		return nil
	}
}

// waveE8C1Number reads one details number: the directory normalises typed
// vectors through JSON, so elements arrive as json.Number, int64 or float64.
func waveE8C1Number(t *testing.T, value any) int64 {
	t.Helper()
	switch typed := value.(type) {
	case int64:
		return typed
	case int:
		return int64(typed)
	case float64:
		return int64(typed)
	case json.Number:
		number, err := typed.Int64()
		if err != nil {
			t.Fatalf("details number %q: %v", typed, err)
		}
		return number
	default:
		t.Fatalf("details value %#v is not a number", value)
		return 0
	}
}

func mustJSON(t *testing.T, body map[string]any) string {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}
