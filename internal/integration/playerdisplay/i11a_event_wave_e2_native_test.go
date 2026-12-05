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
	"gxb.local/backend/v2/internal/adapters/postgres/i5store"
	"gxb.local/backend/v2/internal/adapters/stockruntime"
	"gxb.local/backend/v2/internal/application/activitydirectory"
	appevents "gxb.local/backend/v2/internal/application/events"
	"gxb.local/backend/v2/internal/application/events/wavee2"
	"gxb.local/backend/v2/internal/application/operator"
	eventscontent "gxb.local/backend/v2/internal/content/events"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

var waveE2ActivityIDs = []int64{
	wavee2.Recharge1022ActivityID,
	wavee2.Recharge1208ActivityID,
	wavee2.Spend1023ActivityID,
	wavee2.Spend1131ActivityID,
	wavee2.Spend1209ActivityID,
	wavee2.SpendItem1224ActivityID,
	wavee2.Spend1074ActivityID,
	wavee2.CumulativeActivityID,
}

func waveE2Modules(t *testing.T, p *postgres.Pool) appevents.Modules {
	t.Helper()
	child := func(activityID int64) wavee2.Child {
		return wavee2.Child{
			ActivityID:   activityID,
			Entitlements: extensionEntitlements(p),
			Claims:       eventstore.Store{},
			Charges:      commerceprivilegestore.Store{},
			Spends:       i5store.Store{Queryer: p},
			Gifts:        eventstore.ContentGifts{},
		}
	}
	modules, err := appevents.NewModules(append(appevents.CoreModules(),
		wavee2.Module(child(wavee2.Recharge1022ActivityID)),
		wavee2.Module(child(wavee2.Recharge1208ActivityID)),
		wavee2.Module(child(wavee2.Spend1023ActivityID)),
		wavee2.Module(child(wavee2.Spend1131ActivityID)),
		wavee2.Module(child(wavee2.Spend1209ActivityID)),
		wavee2.Module(child(wavee2.SpendItem1224ActivityID)),
		wavee2.Module(child(wavee2.Spend1074ActivityID)),
		wavee2.Module(child(wavee2.CumulativeActivityID)))...)
	if err != nil {
		t.Fatal(err)
	}
	return modules
}

// waveE2DeployAndSchedule deploys the shipped definition itself, so the
// pinned-catalogue gate expands every gift row the activity can grant.
func waveE2DeployAndSchedule(t *testing.T, p *postgres.Pool, modules appevents.Modules, activityID int64, duration string) {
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
	command, err := operator.NewCommand("events.definition.deploy", operator.Envelope{Principal: "root", Role: operator.RoleRoot, Scope: "global", Reason: "T0068-A native", SemanticKey: key.String()}, body)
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
	command, err = operator.NewCommand("events.schedule", operator.Envelope{Principal: "root", Role: operator.RoleRoot, Scope: "global", Reason: "T0068-A native", SemanticKey: key.String()}, payload)
	if err != nil {
		t.Fatal(err)
	}
	outcome, err = extensionBus(t, p, modules).Execute(ctx, command)
	if err != nil || outcome.State != operator.StateApplied {
		t.Fatalf("schedule %d: %v %s %s", activityID, err, outcome.State, outcome.Result)
	}
}

func waveE2Activity(t *testing.T, p *postgres.Pool, a identity.ActorContext, modules appevents.Modules) stockruntime.ActivityDispatcher {
	t.Helper()
	registrations := appevents.ActivityRegistrations(eventstore.Store{}, p, nil, modules, waveE2ActivityIDs)
	registry, err := activitydirectory.NewRegistry(registrations, nil)
	if err != nil {
		t.Fatal(err)
	}
	runtime := activitydirectory.Runtime{Directory: activitydirectory.Directory{Registry: registry}, Time: postgres.AuthoritativeTime{Queryer: p}}
	return stockruntime.ActivityDispatcher{Authority: playtestAuthority{a}, Service: runtime, Reads: tx.Runner{DB: p}, Levels: i4store.PlayerDirectoryReader{}}
}

func waveE2Details(t *testing.T, dispatcher stockruntime.ActivityDispatcher, a identity.ActorContext, activityID int64) map[string]any {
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

func waveE2Claim(t *testing.T, reward stockruntime.ActivityRewardDispatcher, a identity.ActorContext, op operation.Context, params map[string]any) (int, map[string]any) {
	t.Helper()
	response := reward.Dispatch(ctx, playtestRequestOp(a, 231, params, op))
	return response.HTTPStatus, response.Body
}

func requireWaveE2ClaimOK(t *testing.T, reward stockruntime.ActivityRewardDispatcher, a identity.ActorContext, params map[string]any, label string) (map[string]any, []byte) {
	t.Helper()
	status, body := waveE2Claim(t, reward, a, op(), params)
	if status != http.StatusOK {
		t.Fatalf("%s: %d %#v", label, status, body)
	}
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	return body, raw
}

// waveE2Spend writes the i5 spend ledger row the typed-economy owner writes on
// a balance or stack decrease.
func waveE2Spend(t *testing.T, p *postgres.Pool, a identity.ActorContext, resource string, amount, version int64) {
	t.Helper()
	exec(t, p, `INSERT INTO player_spend_events(player_id,resource,at,amount,state_version)VALUES($1,$2,$3,$4,$5)`,
		int64(a.PlayerID), resource, time.Now().UTC().Add(-time.Minute), amount, version)
}

func TestEventWaveE2Native(t *testing.T) {
	p := pool(t)
	revision := installed(t, p)
	for _, activityID := range waveE2ActivityIDs {
		extensionReset(t, p, activityID)
	}
	a := bornActor(t, p)
	modules := waveE2Modules(t, p)
	for _, activityID := range waveE2ActivityIDs {
		duration := "permanent"
		switch activityID {
		case wavee2.Recharge1022ActivityID, wavee2.Spend1023ActivityID, wavee2.Spend1131ActivityID, wavee2.SpendItem1224ActivityID:
			duration = "3d"
		case wavee2.Recharge1208ActivityID, wavee2.Spend1209ActivityID, wavee2.Spend1074ActivityID:
			duration = "7d"
		}
		waveE2DeployAndSchedule(t, p, modules, activityID, duration)
	}
	activity := waveE2Activity(t, p, a, modules)
	service := extensionClaims(t, p, modules)
	reward := stockruntime.ActivityRewardDispatcher{Authority: playtestAuthority{a}, Service: service}
	for _, activityID := range waveE2ActivityIDs {
		if service.DailyClaimAvailable(activityID) {
			t.Fatalf("%d must require its award_id", activityID)
		}
	}

	// Fresh details come from indexed reads only.
	if details := waveE2Details(t, activity, a, wavee2.Recharge1022ActivityID); details["charge_count"] != int64(0) || details["is_awards"] != "0|0|0|0|0" || details["is_awarded"] != int64(0) {
		t.Fatalf("1022 fresh details = %#v", details)
	}
	if details := waveE2Details(t, activity, a, wavee2.Recharge1208ActivityID); details["charge_count"] != int64(0) || details["is_awards"] != "0|0|0|0|0|0|0|0|0|0" {
		t.Fatalf("1208 fresh details = %#v", details)
	}
	if details := waveE2Details(t, activity, a, wavee2.SpendItem1224ActivityID); details["consume_count"] != int64(0) || details["is_awards"] != "0|0|0|0|0|0|0" {
		t.Fatalf("1224 fresh details = %#v", details)
	}
	if details := waveE2Details(t, activity, a, wavee2.CumulativeActivityID); details["charge"] != int64(0) || details["is_awarded"] != int64(0) || details["award_id"] != int64(1) {
		t.Fatalf("1035 fresh details = %#v", details)
	}

	// MID 234 carries the same flattened details for the refresh-on-show window.
	lookup := activity.Dispatch(ctx, playtestRequest(a, 234, map[string]any{"activity_id": wavee2.SpendItem1224ActivityID}))
	if lookup.HTTPStatus != http.StatusOK {
		t.Fatalf("MID 234 1224: %d %#v", lookup.HTTPStatus, lookup.Body)
	}
	if lookupDetails, ok := lookup.Body["details"].(map[string]any); !ok || lookupDetails["consume_count"] != int64(0) {
		t.Fatalf("MID 234 1224 details = %#v", lookup.Body)
	}

	// Refusals: no progress, missing award_id, unknown tier.
	if status, body := waveE2Claim(t, reward, a, op(), map[string]any{"activity_id": wavee2.Recharge1022ActivityID, "award_id": 1}); status != http.StatusConflict {
		t.Fatalf("1022 without charge: %d %#v, want 409", status, body)
	}
	if status, body := waveE2Claim(t, reward, a, op(), map[string]any{"activity_id": wavee2.Recharge1022ActivityID}); status != http.StatusBadRequest {
		t.Fatalf("1022 without award_id: %d %#v, want 400", status, body)
	}
	if status, body := waveE2Claim(t, reward, a, op(), map[string]any{"activity_id": wavee2.Recharge1022ActivityID, "award_id": 6}); status != http.StatusConflict {
		t.Fatalf("1022 unknown tier: %d %#v, want 409", status, body)
	}

	// The paid tap unlocks 1022 tier 1 (6980) and 1035 (980).
	tapRecharge(t, p, revision, a, 80001002, uuid().String())
	if details := waveE2Details(t, activity, a, wavee2.Recharge1022ActivityID); details["charge_count"] != int64(10000) || details["is_awards"] != "0|0|0|0|0" {
		t.Fatalf("1022 charged details = %#v", details)
	}
	if details := waveE2Details(t, activity, a, wavee2.CumulativeActivityID); details["charge"] != int64(10000) || details["is_awarded"] != int64(0) {
		t.Fatalf("1035 charged details = %#v", details)
	}

	// 1022 tier 1 grants five 50002164. The same operation replays the frozen
	// reply; a fresh duplicate answers the stored awards and grants none.
	itemBefore := stackQuantity(t, p, a.PlayerID, 50002164)
	firstParams := map[string]any{"activity_id": wavee2.Recharge1022ActivityID, "award_id": 1}
	_, firstRaw := requireWaveE2ClaimOK(t, reward, a, firstParams, "1022 tier 1")
	if got := stackQuantity(t, p, a.PlayerID, 50002164) - itemBefore; got != 5 {
		t.Fatalf("1022 granted %d of 50002164, want 5", got)
	}
	itemAfter := stackQuantity(t, p, a.PlayerID, 50002164)
	status, replay := waveE2Claim(t, reward, a, op(), firstParams)
	if status != http.StatusOK {
		t.Fatalf("1022 replay: %d %#v", status, replay)
	}
	replayRaw, _ := json.Marshal(replay)
	if !bytes.Equal(firstRaw, replayRaw) || stackQuantity(t, p, a.PlayerID, 50002164) != itemAfter {
		t.Fatal("1022 exact replay answered another body or granted again")
	}
	requireWaveE2ClaimOK(t, reward, a, firstParams, "1022 duplicate")
	if stackQuantity(t, p, a.PlayerID, 50002164) != itemAfter {
		t.Fatal("1022 fresh duplicate granted again")
	}
	if details := waveE2Details(t, activity, a, wavee2.Recharge1022ActivityID); details["is_awards"] != "1|0|0|0|0" || details["is_awarded"] != int64(1) {
		t.Fatalf("1022 claimed details = %#v", details)
	}

	// 1035 grants its single cumulative gift once.
	itemBefore = stackQuantity(t, p, a.PlayerID, 50001012)
	requireWaveE2ClaimOK(t, reward, a, map[string]any{"activity_id": wavee2.CumulativeActivityID, "award_id": 1}, "1035 claim")
	if got := stackQuantity(t, p, a.PlayerID, 50001012) - itemBefore; got != 10 {
		t.Fatalf("1035 granted %d of 50001012, want 10", got)
	}
	if details := waveE2Details(t, activity, a, wavee2.CumulativeActivityID); details["is_awarded"] != int64(1) || details["charge"] != int64(10000) {
		t.Fatalf("1035 claimed details = %#v", details)
	}

	// Diamond spend reads the typed-economy ledger's scalar:crystal key.
	waveE2Spend(t, p, a, "scalar:crystal", 2000, 1)
	waveE2Spend(t, p, a, "item:50001317", 10, 1)
	if details := waveE2Details(t, activity, a, wavee2.Spend1023ActivityID); details["consume_count"] != int64(2000) || details["is_awards"] != "0|0|0|0|0" {
		t.Fatalf("1023 spend details = %#v", details)
	}
	itemBefore = stackQuantity(t, p, a.PlayerID, 50001005)
	requireWaveE2ClaimOK(t, reward, a, map[string]any{"activity_id": wavee2.Spend1023ActivityID, "award_id": 1}, "1023 tier 1")
	if got := stackQuantity(t, p, a.PlayerID, 50001005) - itemBefore; got != 10 {
		t.Fatalf("1023 granted %d of 50001005, want 10", got)
	}

	// Item spend reads item:50001317, not the diamond scalar.
	if details := waveE2Details(t, activity, a, wavee2.SpendItem1224ActivityID); details["consume_count"] != int64(10) || details["is_awards"] != "0|0|0|0|0|0|0" {
		t.Fatalf("1224 item spend details = %#v", details)
	}
	itemBefore = stackQuantity(t, p, a.PlayerID, 50001317)
	requireWaveE2ClaimOK(t, reward, a, map[string]any{"activity_id": wavee2.SpendItem1224ActivityID, "award_id": 1}, "1224 tier 1")
	if got := stackQuantity(t, p, a.PlayerID, 50001317) - itemBefore; got != 1 {
		t.Fatalf("1224 granted %d of 50001317, want 1", got)
	}

	// 1074 and the 10-tier spend boards read the same diamond ledger.
	if details := waveE2Details(t, activity, a, wavee2.Spend1074ActivityID); details["consume_count"] != int64(2000) {
		t.Fatalf("1074 spend details = %#v", details)
	}
	itemBefore = stackQuantity(t, p, a.PlayerID, 50001046)
	requireWaveE2ClaimOK(t, reward, a, map[string]any{"activity_id": wavee2.Spend1074ActivityID, "award_id": 1}, "1074 tier 1")
	if got := stackQuantity(t, p, a.PlayerID, 50001046) - itemBefore; got != 2 {
		t.Fatalf("1074 granted %d of 50001046, want 2", got)
	}
	requireWaveE2ClaimOK(t, reward, a, map[string]any{"activity_id": wavee2.Recharge1208ActivityID, "award_id": 1}, "1208 tier 1")
	requireWaveE2ClaimOK(t, reward, a, map[string]any{"activity_id": wavee2.Spend1131ActivityID, "award_id": 1}, "1131 tier 1")
	requireWaveE2ClaimOK(t, reward, a, map[string]any{"activity_id": wavee2.Spend1209ActivityID, "award_id": 1}, "1209 tier 1")
}
