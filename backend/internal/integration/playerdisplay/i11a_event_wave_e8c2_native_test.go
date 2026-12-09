//go:build postgres

package playerdisplay_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"gxb.local/backend/v2/internal/adapters/postgres"
	"gxb.local/backend/v2/internal/adapters/postgres/commerceprivilegestore"
	"gxb.local/backend/v2/internal/adapters/postgres/eventstore"
	"gxb.local/backend/v2/internal/adapters/postgres/i4store"
	"gxb.local/backend/v2/internal/adapters/stockruntime"
	"gxb.local/backend/v2/internal/application/activitydirectory"
	appevents "gxb.local/backend/v2/internal/application/events"
	appwavee8c2 "gxb.local/backend/v2/internal/application/events/wavee8c2"
	"gxb.local/backend/v2/internal/domain/events/wavee8c2"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/domain/modes"
	"gxb.local/backend/v2/internal/foundation/tx"
)

var waveE8C2ActivityIDs = []int64{
	wavee8c2.ZongziActivityID,
	wavee8c2.SingleDogActivityID,
	wavee8c2.ScholarshipActivityID,
	wavee8c2.WipeRebateActivityID,
}

func waveE8C2Modules(t *testing.T, p *postgres.Pool) appevents.Modules {
	t.Helper()
	entitlements := extensionEntitlements(p)
	child := func(activityID int64) appwavee8c2.Child {
		return appwavee8c2.Child{
			ActivityID:   activityID,
			Entitlements: entitlements,
			Claims:       eventstore.Store{},
			Charges:      commerceprivilegestore.Store{},
			Privileges:   privilegeProvider(p),
			Gifts:        eventstore.ContentGifts{},
		}
	}
	modules, err := appevents.NewModules(append(appevents.CoreModules(),
		appwavee8c2.Module(child(wavee8c2.ZongziActivityID)),
		appwavee8c2.Module(child(wavee8c2.SingleDogActivityID)),
		appwavee8c2.Module(child(wavee8c2.ScholarshipActivityID)),
		appwavee8c2.Module(child(wavee8c2.WipeRebateActivityID)))...)
	if err != nil {
		t.Fatal(err)
	}
	return modules
}

func waveE8C2Wire(t *testing.T, raw []byte) map[string]any {
	t.Helper()
	var body map[string]any
	if err := json.Unmarshal(raw, &body); err != nil {
		t.Fatal(err)
	}
	return body
}

func waveE8C2Activity(t *testing.T, p *postgres.Pool, a identity.ActorContext, modules appevents.Modules) stockruntime.ActivityDispatcher {
	t.Helper()
	registrations := appevents.ActivityRegistrations(eventstore.Store{}, p, nil, modules, waveE8C2ActivityIDs)
	registry, err := activitydirectory.NewRegistry(registrations, nil)
	if err != nil {
		t.Fatal(err)
	}
	runtime := activitydirectory.Runtime{Directory: activitydirectory.Directory{Registry: registry}, Time: postgres.AuthoritativeTime{Queryer: p}}
	return stockruntime.ActivityDispatcher{Authority: playtestAuthority{a}, Service: runtime, Reads: tx.Runner{DB: p}, Levels: i4store.PlayerDirectoryReader{}}
}

// TestEventWaveE8C2Native drives the four windows through the real operator
// deploy, the shared claim ledger and the commerce reads: 1061 eats one zongzi
// per wait window and answers award/zongzi_id/activity_info, 1081 claims its
// one no-award box, 1101 projects the occurrence start as begin_time and 1192
// projects lifetime charge plus the month-card flag.
func TestEventWaveE8C2Native(t *testing.T) {
	p := pool(t)
	revision := installed(t, p)
	for _, activityID := range waveE8C2ActivityIDs {
		extensionReset(t, p, activityID)
	}
	a := bornActor(t, p)
	modules := waveE8C2Modules(t, p)
	// Starting at the 05:00 GMT+8 day boundary keeps 1061 on game day one for
	// the whole test, whatever wall-clock second the run starts in.
	start := modes.DayBegins(modes.Day(time.Now().UTC()))
	for _, spec := range []struct {
		activityID int64
		duration   string
	}{
		{wavee8c2.ZongziActivityID, "120h"},
		{wavee8c2.SingleDogActivityID, "7d"},
		{wavee8c2.ScholarshipActivityID, "7d"},
		{wavee8c2.WipeRebateActivityID, "7d"},
	} {
		waveE8D1DeployAndSchedule(t, p, modules, spec.activityID, spec.duration, start)
	}
	activity := waveE8C2Activity(t, p, a, modules)
	service := extensionClaims(t, p, modules)
	reward := stockruntime.ActivityRewardDispatcher{Authority: playtestAuthority{a}, Service: service}

	if !service.DailyClaimAvailable(wavee8c2.SingleDogActivityID) {
		t.Fatal("1081 must accept a no-award MID 231 request")
	}
	if service.DailyClaimAvailable(wavee8c2.ZongziActivityID) {
		t.Fatal("1061 must require its award_id")
	}

	if details := waveE2Details(t, activity, a, wavee8c2.ZongziActivityID); details["day_count"] != int64(1) ||
		details["gift_count"] != int64(1) || details["award_time"] != int64(0) {
		t.Fatalf("1061 fresh details = %#v", details)
	}
	if details := waveE2Details(t, activity, a, wavee8c2.SingleDogActivityID); details["is_reward"] != int64(0) {
		t.Fatalf("1081 fresh details = %#v", details)
	}
	if details := waveE2Details(t, activity, a, wavee8c2.ScholarshipActivityID); details["begin_time"] != start.Unix() {
		t.Fatalf("1101 details = %#v, want begin_time %d", details, start.Unix())
	}
	if details := waveE2Details(t, activity, a, wavee8c2.WipeRebateActivityID); details["base_info"].(map[string]any)["charge"] != int64(0) ||
		details["base_info"].(map[string]any)["has_month_card"] != int64(0) {
		t.Fatalf("1192 fresh details = %#v", details)
	}

	// 1061: position three is the first eat and grants 90001303 (item 50001001).
	itemBefore := stackQuantity(t, p, a.PlayerID, 50001001)
	_, firstRaw := requireWaveE8D1ClaimOK(t, reward, a, map[string]any{
		"activity_id": wavee8c2.ZongziActivityID, "award_id": 3,
	}, "1061 position 3")
	first := waveE8C2Wire(t, firstRaw)
	award, ok := first["award"].(map[string]any)
	if !ok || award["awards"] == nil || first["zongzi_id"] != float64(3) {
		t.Fatalf("1061 reply = %#v", first)
	}
	info, ok := first["activity_info"].(map[string]any)
	if !ok || info["day_count"] != float64(1) || info["gift_count"] != float64(2) || info["award_time"] == float64(0) {
		t.Fatalf("1061 activity_info = %#v", info)
	}
	if rewarded := info["rewarded_pos"].([]any); len(rewarded) != 5 || rewarded[2] != float64(1) || rewarded[0] != float64(0) {
		t.Fatalf("1061 rewarded_pos = %#v", rewarded)
	}
	if got := stackQuantity(t, p, a.PlayerID, 50001001) - itemBefore; got != 3 {
		t.Fatalf("1061 granted %d of 50001001, want 3", got)
	}
	itemAfter := stackQuantity(t, p, a.PlayerID, 50001001)
	replayStatus, replayBody := waveE8D1Claim(t, reward, a, map[string]any{
		"activity_id": wavee8c2.ZongziActivityID, "award_id": 3,
	})
	replayRaw, _ := json.Marshal(replayBody)
	if replayStatus != http.StatusOK || !bytes.Equal(firstRaw, replayRaw) || stackQuantity(t, p, a.PlayerID, 50001001) != itemAfter {
		t.Fatalf("1061 exact replay: %d %#v", replayStatus, replayBody)
	}
	requireWaveE8D1Conflict(t, reward, a, map[string]any{
		"activity_id": wavee8c2.ZongziActivityID, "award_id": 1,
	}, "1061 before the 300s wait")

	// Backdate the first eat by ten minutes so a second position opens without
	// sleeping; the shared ledger stays the only progress source.
	exec(t, p, `UPDATE player_event_claims SET claimed_at = claimed_at - interval '10 minutes' WHERE player_id=$1 AND tier=$2`,
		int64(a.PlayerID), wavee8c2.ZongziTier(1, 3))
	_, secondRaw := requireWaveE8D1ClaimOK(t, reward, a, map[string]any{
		"activity_id": wavee8c2.ZongziActivityID, "award_id": 1,
	}, "1061 position 1")
	second := waveE8C2Wire(t, secondRaw)
	secondInfo := second["activity_info"].(map[string]any)
	if secondInfo["gift_count"] != float64(3) || second["zongzi_id"] != float64(1) {
		t.Fatalf("1061 second reply = %#v", second)
	}
	if rewarded := secondInfo["rewarded_pos"].([]any); rewarded[0] != float64(1) || rewarded[2] != float64(1) {
		t.Fatalf("1061 second rewarded_pos = %#v", rewarded)
	}

	// Position 5 expands gift 90001305 (drop group 190013) via the deterministic
	// stream; exact replay must return the identical rolled drop-group award.
	exec(t, p, `UPDATE player_event_claims SET claimed_at = claimed_at - interval '20 minutes' WHERE player_id=$1`,
		int64(a.PlayerID))
	_, fifthRaw := requireWaveE8D1ClaimOK(t, reward, a, map[string]any{
		"activity_id": wavee8c2.ZongziActivityID, "award_id": 5,
	}, "1061 position 5 drop group")
	fifth := waveE8C2Wire(t, fifthRaw)
	if fifth["zongzi_id"] != float64(5) {
		t.Fatalf("1061 position 5 reply = %#v", fifth)
	}
	if fifthAward, ok := fifth["award"].(map[string]any); !ok || len(fifthAward["awards"].([]any)) == 0 {
		t.Fatalf("1061 position 5 awards = %#v", fifth["award"])
	}
	fifthReplayStatus, fifthReplayBody := waveE8D1Claim(t, reward, a, map[string]any{
		"activity_id": wavee8c2.ZongziActivityID, "award_id": 5,
	})
	fifthReplayRaw, _ := json.Marshal(fifthReplayBody)
	if fifthReplayStatus != http.StatusOK || !bytes.Equal(fifthRaw, fifthReplayRaw) {
		t.Fatalf("1061 position 5 exact replay: %d %#v", fifthReplayStatus, fifthReplayBody)
	}

	// 1081: one no-award box grants the offline gift 90001567 (item 50001005).
	offlineBefore := stackQuantity(t, p, a.PlayerID, 50001005)
	if _, body := requireWaveE8D1ClaimOK(t, reward, a, map[string]any{"activity_id": wavee8c2.SingleDogActivityID}, "1081 claim"); body == nil {
		t.Fatal("1081 reply lost awards")
	}
	if got := stackQuantity(t, p, a.PlayerID, 50001005) - offlineBefore; got != 2 {
		t.Fatalf("1081 granted %d of 50001005, want 2", got)
	}
	if details := waveE2Details(t, activity, a, wavee8c2.SingleDogActivityID); details["is_reward"] != int64(1) {
		t.Fatalf("1081 claimed details = %#v", details)
	}
	offlineAfter := stackQuantity(t, p, a.PlayerID, 50001005)
	requireWaveE8D1ClaimOK(t, reward, a, map[string]any{"activity_id": wavee8c2.SingleDogActivityID}, "1081 replay")
	if stackQuantity(t, p, a.PlayerID, 50001005) != offlineAfter {
		t.Fatal("1081 replay granted again")
	}

	// 1101 and 1192 are display windows: MID 231 has no claim for them.
	requireWaveE8D1Conflict(t, reward, a, map[string]any{
		"activity_id": wavee8c2.ScholarshipActivityID, "award_id": 1,
	}, "1101 claim")
	requireWaveE8D1Conflict(t, reward, a, map[string]any{
		"activity_id": wavee8c2.WipeRebateActivityID, "award_id": 1,
	}, "1192 claim")

	// 1192's charge is the commerceprivilege lifetime qualifying charge.
	tapRecharge(t, p, revision, a, 80001002, uuid().String())
	details := waveE2Details(t, activity, a, wavee8c2.WipeRebateActivityID)
	base := details["base_info"].(map[string]any)
	if base["charge"] != int64(10000) || base["has_month_card"] != int64(0) {
		t.Fatalf("1192 charged details = %#v", details)
	}
}
