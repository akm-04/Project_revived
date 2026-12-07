//go:build postgres

package playerdisplay_test

import (
	"bytes"
	"encoding/json"
	"fmt"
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
	"gxb.local/backend/v2/internal/application/events/wavee1a"
	"gxb.local/backend/v2/internal/application/operator"
	eventscontent "gxb.local/backend/v2/internal/content/events"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

var waveE1AActivityIDs = []int64{
	wavee1a.FirstRechargeActivityID,
	wavee1a.SevenDayGoalActivityID,
	wavee1a.MondayPackActivityID,
	wavee1a.BeginnerAssistActivityID,
}

func waveE1AModules(t *testing.T, p *postgres.Pool) appevents.Modules {
	t.Helper()
	child := func(activityID int64) wavee1a.Child {
		return wavee1a.Child{
			ActivityID:   activityID,
			Entitlements: extensionEntitlements(p),
			Claims:       eventstore.Store{},
			Charges:      commerceprivilegestore.Store{},
			Levels:       i4store.PlayerDirectoryReader{},
			Gifts:        eventstore.ContentGifts{},
		}
	}
	modules, err := appevents.NewModules(append(appevents.CoreModules(),
		wavee1a.Module(child(wavee1a.FirstRechargeActivityID)),
		wavee1a.Module(child(wavee1a.SevenDayGoalActivityID)),
		wavee1a.Module(child(wavee1a.MondayPackActivityID)),
		wavee1a.Module(child(wavee1a.BeginnerAssistActivityID)))...)
	if err != nil {
		t.Fatal(err)
	}
	return modules
}

// waveE1ADeployAndSchedule deploys the shipped definition itself, so the
// pinned-catalogue gate expands every gift row the activity can grant.
func waveE1ADeployAndSchedule(t *testing.T, p *postgres.Pool, modules appevents.Modules, activityID int64, duration string) {
	t.Helper()
	files, err := eventscontent.Definitions()
	if err != nil {
		t.Fatal(err)
	}
	name := strconv.FormatInt(activityID, 10) + ".json"
	var body json.RawMessage
	for _, file := range files {
		if file.Name == name {
			body = file.Body
		}
	}
	if body == nil {
		t.Fatalf("no shipped definition %s", name)
	}
	key, err := ids.NewUUID()
	if err != nil {
		t.Fatal(err)
	}
	command, err := operator.NewCommand("events.definition.deploy", operator.Envelope{Principal: "root", Role: operator.RoleRoot, Scope: "global", Reason: "T0067-A native", SemanticKey: key.String()}, body)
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
	command, err = operator.NewCommand("events.schedule", operator.Envelope{Principal: "root", Role: operator.RoleRoot, Scope: "global", Reason: "T0067-A native", SemanticKey: key.String()}, payload)
	if err != nil {
		t.Fatal(err)
	}
	outcome, err = extensionBus(t, p, modules).Execute(ctx, command)
	if err != nil || outcome.State != operator.StateApplied {
		t.Fatalf("schedule %d: %v %s %s", activityID, err, outcome.State, outcome.Result)
	}
}

func waveE1AActivity(t *testing.T, p *postgres.Pool, a identity.ActorContext, modules appevents.Modules) stockruntime.ActivityDispatcher {
	t.Helper()
	registrations := appevents.ActivityRegistrations(eventstore.Store{}, p, nil, modules, waveE1AActivityIDs)
	registry, err := activitydirectory.NewRegistry(registrations, nil)
	if err != nil {
		t.Fatal(err)
	}
	runtime := activitydirectory.Runtime{Directory: activitydirectory.Directory{Registry: registry}, Time: postgres.AuthoritativeTime{Queryer: p}}
	return stockruntime.ActivityDispatcher{Authority: playtestAuthority{a}, Service: runtime, Reads: tx.Runner{DB: p}, Levels: i4store.PlayerDirectoryReader{}}
}

func waveE1ADetails(t *testing.T, dispatcher stockruntime.ActivityDispatcher, a identity.ActorContext, activityID int64) map[string]any {
	t.Helper()
	response := dispatcher.Dispatch(ctx, playtestRequest(a, 229, map[string]any{}))
	if response.HTTPStatus != http.StatusOK {
		t.Fatalf("229: %d %#v", response.HTTPStatus, response.Body)
	}
	rows, ok := response.Body["list"].([]any)
	if !ok {
		t.Fatalf("229 list = %#v", response.Body)
	}
	for _, element := range rows {
		row, ok := element.(map[string]any)
		if !ok || row["table_id"] != activityID {
			continue
		}
		details, ok := row["details"].(map[string]any)
		if !ok {
			t.Fatalf("%d details = %#v", activityID, row)
		}
		return details
	}
	t.Fatalf("activity %d is not listed: %#v", activityID, rows)
	return nil
}

func waveE1AClaim(t *testing.T, reward stockruntime.ActivityRewardDispatcher, a identity.ActorContext, op operation.Context, params map[string]any) (int, map[string]any) {
	t.Helper()
	response := reward.Dispatch(ctx, playtestRequestOp(a, 231, params, op))
	return response.HTTPStatus, response.Body
}

func requireWaveE1AClaimOK(t *testing.T, reward stockruntime.ActivityRewardDispatcher, a identity.ActorContext, params map[string]any, label string) (map[string]any, []byte) {
	t.Helper()
	status, body := waveE1AClaim(t, reward, a, op(), params)
	if status != http.StatusOK {
		t.Fatalf("%s: %d %#v", label, status, body)
	}
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	return body, raw
}

func TestEventWaveE1ALeafANative(t *testing.T) {
	p := pool(t)
	revision := installed(t, p)
	for _, activityID := range waveE1AActivityIDs {
		extensionReset(t, p, activityID)
	}
	a := bornActor(t, p)
	exec(t, p, "UPDATE player_directory_profiles SET lev=43 WHERE player_id=$1", int64(a.PlayerID))
	modules := waveE1AModules(t, p)
	for _, activityID := range waveE1AActivityIDs {
		duration := "permanent"
		if activityID == wavee1a.MondayPackActivityID {
			duration = "1d"
		}
		waveE1ADeployAndSchedule(t, p, modules, activityID, duration)
	}
	activity := waveE1AActivity(t, p, a, modules)
	service := extensionClaims(t, p, modules)
	reward := stockruntime.ActivityRewardDispatcher{Authority: playtestAuthority{a}, Service: service}
	if !service.DailyClaimAvailable(wavee1a.FirstRechargeActivityID) ||
		!service.DailyClaimAvailable(wavee1a.SevenDayGoalActivityID) ||
		!service.DailyClaimAvailable(wavee1a.MondayPackActivityID) {
		t.Fatal("1001/1020/1096 must accept the stock no-award MID 231 shape")
	}
	if service.DailyClaimAvailable(wavee1a.BeginnerAssistActivityID) {
		t.Fatal("1099 must require its award_id")
	}

	// Fresh details come from indexed reads only.
	firstRecharge := waveE1ADetails(t, activity, a, wavee1a.FirstRechargeActivityID)
	if firstRecharge["award_id"] != int64(90001001) || firstRecharge["charge"] != int64(0) ||
		firstRecharge["can_award"] != int64(0) || firstRecharge["is_awarded"] != int64(0) {
		t.Fatalf("1001 fresh details = %#v", firstRecharge)
	}
	if details := waveE1ADetails(t, activity, a, wavee1a.SevenDayGoalActivityID); details["end_time"] != int64(0) || details["can_award"] != int64(1) || details["is_awarded"] != int64(0) {
		t.Fatalf("1020 fresh details = %#v", details)
	}
	if details := waveE1ADetails(t, activity, a, wavee1a.MondayPackActivityID); details["is_awarded"] != int64(0) {
		t.Fatalf("1096 fresh details = %#v", details)
	}
	if details := waveE1ADetails(t, activity, a, wavee1a.BeginnerAssistActivityID); details["charge_count"] != int64(0) || details["award_count"] != int64(0) {
		t.Fatalf("1099 fresh details = %#v", details)
	}

	// MID 234 carries the same details, including the 1001 lifetime charge the
	// FirstStoreUnlimitWindow reads.
	lookup := activity.Dispatch(ctx, playtestRequest(a, 234, map[string]any{"activity_id": wavee1a.FirstRechargeActivityID}))
	if lookup.HTTPStatus != http.StatusOK {
		t.Fatalf("MID 234 1001: %d %#v", lookup.HTTPStatus, lookup.Body)
	}
	if lookupDetails, ok := lookup.Body["details"].(map[string]any); !ok || lookupDetails["charge"] != int64(0) || lookupDetails["award_id"] != int64(90001001) {
		t.Fatalf("MID 234 1001 details = %#v", lookup.Body)
	}

	// Refusals: no recharge, below level, below the gear threshold, malformed.
	if status, body := waveE1AClaim(t, reward, a, op(), map[string]any{"activity_id": wavee1a.FirstRechargeActivityID}); status != http.StatusConflict {
		t.Fatalf("1001 without charge: %d %#v, want 409", status, body)
	}
	if status, body := waveE1AClaim(t, reward, a, op(), map[string]any{"activity_id": wavee1a.FirstRechargeActivityID, "award_id": 1}); status != http.StatusConflict {
		t.Fatalf("1001 award before recharge: %d %#v, want 409", status, body)
	}
	if status, body := waveE1AClaim(t, reward, a, op(), map[string]any{"activity_id": wavee1a.BeginnerAssistActivityID}); status != http.StatusBadRequest {
		t.Fatalf("1099 without award_id: %d %#v, want 400", status, body)
	}
	if status, body := waveE1AClaim(t, reward, a, op(), map[string]any{"activity_id": wavee1a.BeginnerAssistActivityID, "award_id": 1}); status != http.StatusConflict {
		t.Fatalf("1099 below gear: %d %#v, want 409", status, body)
	}
	if status, body := waveE1AClaim(t, reward, a, op(), map[string]any{"activity_id": wavee1a.BeginnerAssistActivityID, "award_id": 4}); status != http.StatusConflict {
		t.Fatalf("1099 unknown tier: %d %#v, want 409", status, body)
	}
	weak := bornActor(t, p)
	if _, err := service.ClaimDaily(ctx, weak, op(), wavee1a.SevenDayGoalActivityID); err == nil {
		t.Fatal("1020 claim below level 37 succeeded")
	}
	if _, err := service.ClaimDaily(ctx, weak, op(), wavee1a.MondayPackActivityID); err == nil {
		t.Fatal("1096 claim below level 10 succeeded")
	}

	// The paid tap unlocks 1001 and 1099.
	tapRecharge(t, p, revision, a, 80001002, uuid().String())
	firstRecharge = waveE1ADetails(t, activity, a, wavee1a.FirstRechargeActivityID)
	if firstRecharge["charge"] != int64(10000) || firstRecharge["can_award"] != int64(1) || firstRecharge["is_awarded"] != int64(0) {
		t.Fatalf("1001 charged details = %#v", firstRecharge)
	}
	if details := waveE1ADetails(t, activity, a, wavee1a.BeginnerAssistActivityID); details["charge_count"] != int64(10000) || details["award_count"] != int64(0) {
		t.Fatalf("1099 charged details = %#v", details)
	}

	// 1001: gift 90001001 grants ten 50001002. The same operation replays the
	// frozen reply; a fresh duplicate answers the stored awards and grants none.
	itemBefore := stackQuantity(t, p, a.PlayerID, 50001002)
	firstOp := op()
	firstParams := map[string]any{"activity_id": wavee1a.FirstRechargeActivityID}
	_, firstRaw := requireWaveE1AClaimOK(t, reward, a, firstParams, "1001 claim")
	if got := stackQuantity(t, p, a.PlayerID, 50001002) - itemBefore; got != 10 {
		t.Fatalf("1001 granted %d of 50001002, want 10", got)
	}
	itemAfter := stackQuantity(t, p, a.PlayerID, 50001002)
	status, replay := waveE1AClaim(t, reward, a, firstOp, map[string]any{"activity_id": wavee1a.FirstRechargeActivityID})
	if status != http.StatusOK {
		t.Fatalf("1001 replay: %d %#v", status, replay)
	}
	replayRaw, _ := json.Marshal(replay)
	if !bytes.Equal(firstRaw, replayRaw) || stackQuantity(t, p, a.PlayerID, 50001002) != itemAfter {
		t.Fatal("1001 exact replay answered another body or granted again")
	}
	requireWaveE1AClaimOK(t, reward, a, map[string]any{"activity_id": wavee1a.FirstRechargeActivityID}, "1001 duplicate")
	if stackQuantity(t, p, a.PlayerID, 50001002) != itemAfter {
		t.Fatal("1001 fresh duplicate granted again")
	}
	if details := waveE1ADetails(t, activity, a, wavee1a.FirstRechargeActivityID); details["is_awarded"] != int64(1) || details["can_award"] != int64(1) {
		t.Fatalf("1001 claimed details = %#v", details)
	}

	// 1020 at level 43 selects the highest activity_levelup row (90001021).
	itemBefore = stackQuantity(t, p, a.PlayerID, 50001004)
	requireWaveE1AClaimOK(t, reward, a, map[string]any{"activity_id": wavee1a.SevenDayGoalActivityID}, "1020 claim")
	if got := stackQuantity(t, p, a.PlayerID, 50001004) - itemBefore; got != 10 {
		t.Fatalf("1020 granted %d of 50001004, want 10", got)
	}
	if details := waveE1ADetails(t, activity, a, wavee1a.SevenDayGoalActivityID); details["is_awarded"] != int64(1) {
		t.Fatalf("1020 claimed details = %#v", details)
	}
	requireWaveE1AClaimOK(t, reward, a, map[string]any{"activity_id": wavee1a.SevenDayGoalActivityID}, "1020 duplicate")

	// 1096 grants the Monday pack: ten 50001006 and 10000 mana.
	itemBefore = stackQuantity(t, p, a.PlayerID, 50001006)
	manaBefore := scalarAmount(t, p, a, "mana")
	requireWaveE1AClaimOK(t, reward, a, map[string]any{"activity_id": wavee1a.MondayPackActivityID}, "1096 claim")
	if got := stackQuantity(t, p, a.PlayerID, 50001006) - itemBefore; got != 10 {
		t.Fatalf("1096 granted %d of 50001006, want 10", got)
	}
	if got := scalarAmount(t, p, a, "mana") - manaBefore; got != 10000 {
		t.Fatalf("1096 granted %d mana, want 10000", got)
	}
	if details := waveE1ADetails(t, activity, a, wavee1a.MondayPackActivityID); details["is_awarded"] != int64(1) {
		t.Fatalf("1096 claimed details = %#v", details)
	}
	requireWaveE1AClaimOK(t, reward, a, map[string]any{"activity_id": wavee1a.MondayPackActivityID}, "1096 duplicate")
	if got := scalarAmount(t, p, a, "mana") - manaBefore; got != 10000 {
		t.Fatalf("1096 fresh duplicate granted %d mana, want 10000", got)
	}

	// 1099: one award per tier, each below the charge tap's 10000.
	for tier, want := range map[int64]struct {
		item   int64
		amount int64
	}{
		1: {item: 50001002, amount: 60},
		2: {item: 50001015, amount: 30},
		3: {item: 50001174, amount: 2},
	} {
		before := stackQuantity(t, p, a.PlayerID, want.item)
		requireWaveE1AClaimOK(t, reward, a, map[string]any{"activity_id": wavee1a.BeginnerAssistActivityID, "award_id": tier}, "1099 tier")
		if got := stackQuantity(t, p, a.PlayerID, want.item) - before; got != want.amount {
			t.Fatalf("1099 tier %d granted %d of %d, want %d", tier, got, want.item, want.amount)
		}
	}
	details := waveE1ADetails(t, activity, a, wavee1a.BeginnerAssistActivityID)
	if details["charge_count"] != int64(10000) || details["award_count"] != int64(3) {
		t.Fatalf("1099 claimed details = %#v", details)
	}
	// The activity directory normalises a typed slice through JSON with
	// UseNumber, so the wire vector is json.Number, not []int64.
	vector, ok := details["is_awarded"].([]any)
	if !ok || len(vector) != 3 {
		t.Fatalf("1099 is_awarded = %#v", details["is_awarded"])
	}
	for index, want := range []string{"1", "2", "3"} {
		if got := fmt.Sprint(vector[index]); got != want {
			t.Fatalf("1099 is_awarded[%d] = %s, want %s", index, got, want)
		}
	}
	itemBefore = stackQuantity(t, p, a.PlayerID, 50001174)
	requireWaveE1AClaimOK(t, reward, a, map[string]any{"activity_id": wavee1a.BeginnerAssistActivityID, "award_id": 3}, "1099 duplicate")
	if stackQuantity(t, p, a.PlayerID, 50001174) != itemBefore {
		t.Fatal("1099 fresh duplicate granted again")
	}
}
