//go:build postgres

package playerdisplay_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"testing"
	"time"

	"gxb.local/backend/v2/internal/adapters/postgres"
	"gxb.local/backend/v2/internal/adapters/postgres/commerceprivilegestore"
	"gxb.local/backend/v2/internal/adapters/postgres/contentstore"
	"gxb.local/backend/v2/internal/adapters/postgres/eventstore"
	"gxb.local/backend/v2/internal/adapters/postgres/i4store"
	"gxb.local/backend/v2/internal/adapters/postgres/i5store"
	"gxb.local/backend/v2/internal/adapters/postgres/kernelstore"
	"gxb.local/backend/v2/internal/adapters/stockruntime"
	"gxb.local/backend/v2/internal/application/activitydirectory"
	"gxb.local/backend/v2/internal/application/commerceprivilege"
	appevents "gxb.local/backend/v2/internal/application/events"
	appwavee8d2 "gxb.local/backend/v2/internal/application/events/wavee8d2"
	appgen "gxb.local/backend/v2/internal/application/generation"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/application/operator"
	eventscontent "gxb.local/backend/v2/internal/content/events"
	"gxb.local/backend/v2/internal/domain/events/wavee8d2"
	"gxb.local/backend/v2/internal/domain/grant"
	"gxb.local/backend/v2/internal/domain/identity"
	dp "gxb.local/backend/v2/internal/domain/privilege"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
	"gxb.local/backend/v2/internal/protocol/replyconformance"
)

var waveE8D2ActivityIDs = []int64{
	wavee8d2.PetGrowthActivityID,
	wavee8d2.BarleyBankActivityID,
	wavee8d2.MizhuVaultActivityID,
	wavee8d2.SupplyBoxActivityID,
}

type waveE8D2Fixture struct {
	modules  appevents.Modules
	activity stockruntime.ActivityDispatcher
	reward   stockruntime.ActivityRewardDispatcher
	charge   commerceprivilege.Charge
}

// waveE8D2RefusePacks is the composition's real Wave E7 router in production;
// the native test only exercises the 1213 ids, so everything else refuses.
type waveE8D2RefusePacks struct{}

func (waveE8D2RefusePacks) ResolveEventPackTx(context.Context, tx.Tx, identity.ActorContext, int64, string, time.Time, operation.Context) (dp.ChargeProduct, []grant.Line, error) {
	return dp.ChargeProduct{}, nil, dp.ErrChargeRefused
}

func waveE8D2Services(t *testing.T, p *postgres.Pool) waveE8D2Fixture {
	t.Helper()
	entitlements := extensionEntitlements(p)
	child := func(activityID int64) appwavee8d2.Child {
		return appwavee8d2.Child{
			ActivityID:   activityID,
			Entitlements: entitlements,
			Claims:       eventstore.Store{},
			Charges:      commerceprivilegestore.Store{},
			Levels:       i4store.PlayerDirectoryReader{},
			Gifts:        eventstore.ContentGifts{},
			Occurrences:  eventstore.Store{},
			Purchases:    commerceprivilegestore.Store{},
		}
	}
	supplyBox := child(wavee8d2.SupplyBoxActivityID)
	modules, err := appevents.NewModules(append(appevents.CoreModules(),
		appwavee8d2.Module(child(wavee8d2.PetGrowthActivityID)),
		appwavee8d2.Module(child(wavee8d2.BarleyBankActivityID)),
		appwavee8d2.Module(child(wavee8d2.MizhuVaultActivityID)),
		appwavee8d2.Module(supplyBox))...)
	if err != nil {
		t.Fatal(err)
	}
	registrations := appevents.ActivityRegistrations(eventstore.Store{}, p, nil, modules, waveE8D2ActivityIDs)
	registry, err := activitydirectory.NewRegistry(registrations, nil)
	if err != nil {
		t.Fatal(err)
	}
	runtime := activitydirectory.Runtime{Directory: activitydirectory.Directory{Registry: registry}, Time: postgres.AuthoritativeTime{Queryer: p}}

	content := contentstore.Store{Queryer: p}
	values := i5store.Store{Queryer: p}
	runner := tx.Runner{DB: p}
	receipts := kernelstore.Store{}
	i5svc := compositeI5(p)
	router := appwavee8d2.Router{Resolvers: []appwavee8d2.PackResolver{supplyBox}, Fallback: waveE8D2RefusePacks{}}
	charge := commerceprivilege.Charge{
		Timed:       appgen.TimedRunner{Binder: appgen.Binder{Time: postgres.AuthoritativeTime{Queryer: p}}, Runner: runner},
		Fresh:       p,
		Fence:       values,
		Facts:       appi5.ObjectiveFacts{Owner: i5svc, Open: values},
		Store:       commerceprivilegestore.Store{},
		Content:     content,
		EventPacks:  router,
		Grants:      i5svc,
		Effects:     appi5.PrivilegeTransitionOwner{Store: values, Content: content},
		Directory:   i4store.DirectoryLevelProjection{},
		Receipts:    receipts,
		ReceiptRead: kernelstore.Reader{Queryer: p},
	}

	return waveE8D2Fixture{
		modules:  modules,
		activity: stockruntime.ActivityDispatcher{Service: runtime, Reads: runner, Levels: i4store.PlayerDirectoryReader{}},
		reward:   stockruntime.ActivityRewardDispatcher{Service: extensionClaims(t, p, modules)},
		charge:   charge,
	}
}

func (f waveE8D2Fixture) forActor(a identity.ActorContext) waveE8D2Fixture {
	f.activity.Authority = playtestAuthority{a}
	f.reward.Authority = playtestAuthority{a}
	return f
}

// waveE8D2DeployAndSchedule deploys the shipped definition and starts the
// occurrence at a chosen instant, so 1098's two bank phases and 1213's open
// time can be placed in real time.
func waveE8D2DeployAndSchedule(t *testing.T, p *postgres.Pool, modules appevents.Modules, activityID int64, duration string, start time.Time) {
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
	command, err := operator.NewCommand("events.definition.deploy", operator.Envelope{Principal: "root", Role: operator.RoleRoot, Scope: "global", Reason: "T0076-E8D2 native", SemanticKey: key.String()}, body)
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
	command, err = operator.NewCommand("events.schedule", operator.Envelope{Principal: "root", Role: operator.RoleRoot, Scope: "global", Reason: "T0076-E8D2 native", SemanticKey: key.String()}, payload)
	if err != nil {
		t.Fatal(err)
	}
	outcome, err = extensionBus(t, p, modules).Execute(ctx, command)
	if err != nil || outcome.State != operator.StateApplied {
		t.Fatalf("schedule %d: %v %s %s", activityID, err, outcome.State, outcome.Result)
	}
}

func waveE8D2Claim(t *testing.T, reward stockruntime.ActivityRewardDispatcher, a identity.ActorContext, params map[string]any) (int, map[string]any) {
	t.Helper()
	response := reward.Dispatch(ctx, playtestRequestOp(a, 231, params, op()))
	return response.HTTPStatus, response.Body
}

func requireWaveE8D2ClaimOK(t *testing.T, reward stockruntime.ActivityRewardDispatcher, a identity.ActorContext, params map[string]any, label string) []byte {
	t.Helper()
	status, body := waveE8D2Claim(t, reward, a, params)
	if status != http.StatusOK {
		t.Fatalf("%s: %d %#v", label, status, body)
	}
	replyconformance.Check(t, 231, body)
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func requireWaveE8D2Conflict(t *testing.T, reward stockruntime.ActivityRewardDispatcher, a identity.ActorContext, params map[string]any, label string) {
	t.Helper()
	if status, body := waveE8D2Claim(t, reward, a, params); status != http.StatusConflict {
		t.Fatalf("%s: %d %#v, want 409", label, status, body)
	}
}

func waveE8D2Ints(t *testing.T, value any, label string) []int64 {
	t.Helper()
	if typed, ok := value.([]int64); ok {
		return typed
	}
	items, ok := value.([]any)
	if !ok {
		t.Fatalf("%s = %#v, want a number array", label, value)
	}
	out := make([]int64, 0, len(items))
	for _, item := range items {
		switch typed := item.(type) {
		case int64:
			out = append(out, typed)
		case int:
			out = append(out, int64(typed))
		case float64:
			out = append(out, int64(typed))
		case json.Number:
			number, err := typed.Int64()
			if err != nil {
				t.Fatalf("%s = %#v, bad number", label, value)
			}
			out = append(out, number)
		default:
			t.Fatalf("%s = %#v, unexpected element %T", label, value, item)
		}
	}
	return out
}

func waveE8D2OccurrenceStart(t *testing.T, p *postgres.Pool, activityID int64) time.Time {
	t.Helper()
	var start time.Time
	if err := p.Raw().QueryRow(ctx, `SELECT starts_at FROM event_occurrences WHERE activity_id=$1 AND logical_server_id=1 ORDER BY id DESC LIMIT 1`, activityID).Scan(&start); err != nil {
		t.Fatalf("occurrence start %d: %v", activityID, err)
	}
	return start
}

// TestEventWaveE8D2Native drives the four Wave E8D2 charge activities through
// the real operator deploy, the real charge ledger, the shared claim ledger and
// the real commerceprivilege tap: 1063 picks one of three pets per day's charge
// threshold, 1098 pays the closed bank phase's rebate in crystals, 1205 opens
// one chest position per threshold row, and 1213 buys one item-only supply box
// per level row through either charge id.
func TestEventWaveE8D2Native(t *testing.T) {
	p := pool(t)
	revision := installed(t, p)
	for _, activityID := range waveE8D2ActivityIDs {
		extensionReset(t, p, activityID)
	}
	a := bornActor(t, p)
	modules := waveE8D2Services(t, p).modules
	now := time.Now().UTC()
	bankStart := now.Add(-8 * 24 * time.Hour)
	for _, spec := range []struct {
		activityID int64
		duration   string
		start      time.Time
	}{
		{wavee8d2.PetGrowthActivityID, "3d", now.Add(-time.Hour)},
		{wavee8d2.BarleyBankActivityID, "30d", bankStart},
		{wavee8d2.MizhuVaultActivityID, "7d", now.Add(-time.Hour)},
		{wavee8d2.SupplyBoxActivityID, "30d", now.Add(-time.Hour)},
	} {
		waveE8D2DeployAndSchedule(t, p, modules, spec.activityID, spec.duration, spec.start)
	}
	f := waveE8D2Services(t, p).forActor(a)
	activity := f.activity
	reward := f.reward
	service := extensionClaims(t, p, modules)

	for _, activityID := range waveE8D2ActivityIDs {
		if service.DailyClaimAvailable(activityID) {
			t.Fatalf("%d must require its award_id", activityID)
		}
	}

	// Fresh details are indexed reads only.
	details := waveE2Details(t, activity, a, wavee8d2.PetGrowthActivityID)
	if details["charge_count"] != int64(0) || len(waveE8D2Ints(t, details["is_awards"], "1063 is_awards")) != 5 {
		t.Fatalf("1063 fresh details = %#v", details)
	}
	details = waveE2Details(t, activity, a, wavee8d2.BarleyBankActivityID)
	if details["begin_time"] != bankStart.Unix() {
		t.Fatalf("1098 begin_time = %#v, want %d", details["begin_time"], bankStart.Unix())
	}
	bankCharges := waveE8D2Ints(t, details["charge_count"], "1098 charge_count")
	if len(bankCharges) != 2 || bankCharges[0] != 0 || bankCharges[1] != 0 {
		t.Fatalf("1098 fresh details = %#v", details)
	}
	details = waveE2Details(t, activity, a, wavee8d2.MizhuVaultActivityID)
	if details["charge_count"] != int64(0) || len(waveE8D2Ints(t, details["is_award"], "1205 is_award")) != 7 {
		t.Fatalf("1205 fresh details = %#v", details)
	}
	details = waveE2Details(t, activity, a, wavee8d2.SupplyBoxActivityID)
	infos := details["award_infos"].(map[string]any)
	if infos["1"].(map[string]any)["open_time"] != int64(0) || infos["5"].(map[string]any)["is_awarded"] != int64(0) {
		t.Fatalf("1213 fresh details = %#v", details)
	}

	// No charge, no claim.
	requireWaveE8D2Conflict(t, reward, a, map[string]any{"activity_id": wavee8d2.PetGrowthActivityID, "award_id": 1, "sub_award_id": 90001357}, "1063 without charge")
	requireWaveE8D2Conflict(t, reward, a, map[string]any{"activity_id": wavee8d2.BarleyBankActivityID, "award_id": 1}, "1098 without charge")
	requireWaveE8D2Conflict(t, reward, a, map[string]any{"activity_id": wavee8d2.MizhuVaultActivityID, "award_id": 1, "sub_award_id": 1}, "1205 without charge")

	// Four 10000-diamond taps reach every threshold row of 1063 and 1205.
	for index := 0; index < 4; index++ {
		tapRecharge(t, p, revision, a, 80001002, uuid().String())
	}
	details = waveE2Details(t, activity, a, wavee8d2.PetGrowthActivityID)
	if details["charge_count"] != int64(40000) {
		t.Fatalf("1063 charged details = %#v", details)
	}
	canAward := waveE8D2Ints(t, details["can_award"], "1063 can_award")
	if canAward[0] != 1 || canAward[1] != 1 || canAward[2] != 1 || canAward[3] != 1 || canAward[4] != 1 {
		t.Fatalf("1063 can_award = %v, want every row open at 40000", canAward)
	}
	details = waveE2Details(t, activity, a, wavee8d2.MizhuVaultActivityID)
	if details["charge_count"] != int64(40000) {
		t.Fatalf("1205 charged details = %#v", details)
	}

	// 1063: row 2 picks gift 90001361; the same choice replays, another gift
	// for an already-claimed row conflicts.
	itemBefore := stackQuantity(t, p, a.PlayerID, 50001088)
	first1063 := requireWaveE8D2ClaimOK(t, reward, a, map[string]any{"activity_id": wavee8d2.PetGrowthActivityID, "award_id": 2, "sub_award_id": 90001361}, "1063 row 2")
	if got := stackQuantity(t, p, a.PlayerID, 50001088) - itemBefore; got != 10 {
		t.Fatalf("1063 row 2 granted %d of 50001088, want 10", got)
	}
	details = waveE2Details(t, activity, a, wavee8d2.PetGrowthActivityID)
	if waveE8D2Ints(t, details["is_awards"], "1063 is_awards")[1] != 1 {
		t.Fatalf("1063 claimed details = %#v", details)
	}
	held := stackQuantity(t, p, a.PlayerID, 50001088)
	status, replay := waveE8D2Claim(t, reward, a, map[string]any{"activity_id": wavee8d2.PetGrowthActivityID, "award_id": 2, "sub_award_id": 90001361})
	replayRaw, _ := json.Marshal(replay)
	if status != http.StatusOK || !bytes.Equal(first1063, replayRaw) || stackQuantity(t, p, a.PlayerID, 50001088) != held {
		t.Fatalf("1063 exact replay answered another body or granted again: %d %#v", status, replay)
	}
	requireWaveE8D2Conflict(t, reward, a, map[string]any{"activity_id": wavee8d2.PetGrowthActivityID, "award_id": 2, "sub_award_id": 90001360}, "1063 row 2 another gift")

	// 1098: one charge inside each bank phase, claimed only after the phase
	// closed, paying floor(charge * ratio) crystals.
	exec(t, p, `INSERT INTO commerce_charge_events(event_id,player_id,logical_server_id,charge_id,qualifying_diamonds,at,operation_id)VALUES(gen_random_uuid(),$1,$2,80001002,$3,$4,gen_random_uuid())`,
		int64(a.PlayerID), int64(a.LogicalServerID), int64(5000), bankStart.Add(24*time.Hour))
	exec(t, p, `INSERT INTO commerce_charge_events(event_id,player_id,logical_server_id,charge_id,qualifying_diamonds,at,operation_id)VALUES(gen_random_uuid(),$1,$2,80001002,$3,$4,gen_random_uuid())`,
		int64(a.PlayerID), int64(a.LogicalServerID), int64(2000), bankStart.Add(4*24*time.Hour))
	details = waveE2Details(t, activity, a, wavee8d2.BarleyBankActivityID)
	bankCharges = waveE8D2Ints(t, details["charge_count"], "1098 charge_count")
	if bankCharges[0] != 5000 || bankCharges[1] != 2000 {
		t.Fatalf("1098 charged details = %#v", details)
	}
	crystalBefore := i911bScalarBalance(t, p, a, "crystal")
	requireWaveE8D2ClaimOK(t, reward, a, map[string]any{"activity_id": wavee8d2.BarleyBankActivityID, "award_id": 1}, "1098 phase 1")
	requireWaveE8D2ClaimOK(t, reward, a, map[string]any{"activity_id": wavee8d2.BarleyBankActivityID, "award_id": 2}, "1098 phase 2")
	if got := i911bScalarBalance(t, p, a, "crystal") - crystalBefore; got != 1200 {
		t.Fatalf("1098 paid %d crystals, want 1000+200", got)
	}
	requireWaveE8D2ClaimOK(t, reward, a, map[string]any{"activity_id": wavee8d2.BarleyBankActivityID, "award_id": 1}, "1098 phase 1 replay")
	if got := i911bScalarBalance(t, p, a, "crystal") - crystalBefore; got != 1200 {
		t.Fatalf("1098 replay paid again: %d crystals", got)
	}
	details = waveE2Details(t, activity, a, wavee8d2.BarleyBankActivityID)
	awarded := waveE8D2Ints(t, details["is_awarded"], "1098 is_awarded")
	if awarded[0] != 1 || awarded[1] != 1 {
		t.Fatalf("1098 claimed details = %#v", details)
	}

	// 1205: row 2 opens chest position 3; the row then refuses another chest.
	vaultBefore := stackQuantity(t, p, a.PlayerID, 50005182)
	requireWaveE8D2ClaimOK(t, reward, a, map[string]any{"activity_id": wavee8d2.MizhuVaultActivityID, "award_id": 2, "sub_award_id": 3}, "1205 row 2 chest 3")
	if got := stackQuantity(t, p, a.PlayerID, 50005182) - vaultBefore; got != 24 {
		t.Fatalf("1205 row 2 chest 3 granted %d of 50005182, want 24", got)
	}
	requireWaveE8D2ClaimOK(t, reward, a, map[string]any{"activity_id": wavee8d2.MizhuVaultActivityID, "award_id": 1, "sub_award_id": 1}, "1205 row 1 chest 1")
	requireWaveE8D2Conflict(t, reward, a, map[string]any{"activity_id": wavee8d2.MizhuVaultActivityID, "award_id": 2, "sub_award_id": 1}, "1205 row 2 another chest")
	details = waveE2Details(t, activity, a, wavee8d2.MizhuVaultActivityID)
	isAward := waveE8D2Ints(t, details["is_award"], "1205 is_award")
	if isAward[0] != 1 || isAward[1] != 3 {
		t.Fatalf("1205 claimed details = %#v", details)
	}

	// 1213: at level 50 every row is open from the occurrence start; row 2 buys
	// once through the discounted id and row 1 through the normal id.
	exec(t, p, `UPDATE player_progression SET level=50 WHERE player_id=$1`, int64(a.PlayerID))
	exec(t, p, `UPDATE player_directory_profiles SET lev=50,state_version=state_version+1 WHERE player_id=$1`, int64(a.PlayerID))
	details = waveE2Details(t, activity, a, wavee8d2.SupplyBoxActivityID)
	infos = details["award_infos"].(map[string]any)
	openTime := waveE8D2OccurrenceStart(t, p, wavee8d2.SupplyBoxActivityID)
	if infos["1"].(map[string]any)["open_time"] != openTime.Unix() {
		t.Fatalf("1213 row 1 open_time = %#v, want %d", infos["1"], openTime.Unix())
	}
	if infos["5"].(map[string]any)["open_time"] == int64(0) {
		t.Fatalf("1213 row 5 must be open at level 50: %#v", infos["5"])
	}
	boxBefore := stackQuantity(t, p, a.PlayerID, 50005145)
	if _, err := f.charge.Tap(ctx, a, commerceprivilege.TapRequest{ChargeID: 80004027, IntentID: "e8d2-1213-2"}, opPinned(revision)); err != nil {
		t.Fatalf("tap 80004027: %v", err)
	}
	if _, err := f.charge.Tap(ctx, a, commerceprivilege.TapRequest{ChargeID: 80004021, IntentID: "e8d2-1213-1"}, opPinned(revision)); err != nil {
		t.Fatalf("tap 80004021: %v", err)
	}
	if _, err := f.charge.Tap(ctx, a, commerceprivilege.TapRequest{ChargeID: 80004022, IntentID: "e8d2-1213-2b"}, opPinned(revision)); err == nil {
		t.Fatal("1213 row 2 second buy should be refused")
	}
	if got := stackQuantity(t, p, a.PlayerID, 50005145) - boxBefore; got != 2 {
		t.Fatalf("1213 bought %d boxes, want 2", got)
	}
	details = waveE2Details(t, activity, a, wavee8d2.SupplyBoxActivityID)
	infos = details["award_infos"].(map[string]any)
	if infos["1"].(map[string]any)["is_awarded"] != int64(1) || infos["2"].(map[string]any)["is_awarded"] != int64(1) || infos["3"].(map[string]any)["is_awarded"] != int64(0) {
		t.Fatalf("1213 bought details = %#v", infos)
	}
}
