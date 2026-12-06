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
	"gxb.local/backend/v2/internal/adapters/postgres/i5store"
	"gxb.local/backend/v2/internal/adapters/stockruntime"
	"gxb.local/backend/v2/internal/application/activitydirectory"
	appevents "gxb.local/backend/v2/internal/application/events"
	appwavee10b "gxb.local/backend/v2/internal/application/events/wavee10b"
	dsevenlogin "gxb.local/backend/v2/internal/domain/events/sevenlogin"
	"gxb.local/backend/v2/internal/domain/events/wavee10b"
	"gxb.local/backend/v2/internal/domain/grant"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/domain/modes"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
	"gxb.local/backend/v2/internal/protocol/replyconformance"
)

var waveE10BActivityIDs = []int64{
	wavee10b.SakuraOutingActivityID,
	wavee10b.JuniorDateActivityID,
	wavee10b.ProposalBattleActivityID,
	wavee10b.NewServerLoginActivityID,
	wavee10b.NewFirstChargeActivityID,
	wavee10b.WufuActivityID,
	wavee10b.HeavenlyBlessingActivityID,
}

func waveE10BModules(t *testing.T, p *postgres.Pool) appevents.Modules {
	t.Helper()
	child := func(activityID int64) *appwavee10b.Child {
		return &appwavee10b.Child{
			ActivityID: activityID,
			Claims:     eventstore.Store{}, Gifts: eventstore.ContentGifts{},
			Charges: commerceprivilegestore.Store{}, Logins: eventstore.Store{},
			Stacks: i5store.Store{Queryer: p}, Facts: eventstore.Store{},
			Spends: i5store.Store{Queryer: p}, Gains: i5store.Store{Queryer: p},
			Rewards: eventstore.ContentCatalogue{},
			Entitlements: appevents.Entitlements{
				Claims: eventstore.Store{},
				Grant:  extensionEntitlements(p).Grant,
			},
		}
	}
	modules, err := appevents.NewModules(append(appevents.CoreModules(),
		appwavee10b.Module(child(wavee10b.SakuraOutingActivityID)),
		appwavee10b.Module(child(wavee10b.JuniorDateActivityID)),
		appwavee10b.Module(child(wavee10b.NewServerLoginActivityID)),
		appwavee10b.Module(child(wavee10b.NewFirstChargeActivityID)),
		appwavee10b.Module(child(wavee10b.WufuActivityID)))...)
	if err != nil {
		t.Fatal(err)
	}
	return modules
}

// waveE10BReset drops the shared occurrence login rows before the shared
// occurrence reset; 1050, 1182 and 1214 key event_sevenlogin_state, whose
// occurrence foreign key would otherwise block the delete.
func waveE10BReset(t *testing.T, p *postgres.Pool, activityID int64) {
	t.Helper()
	exec(t, p, `DELETE FROM event_sevenlogin_state WHERE occurrence_id IN (SELECT id FROM event_occurrences WHERE activity_id=$1)`, activityID)
	extensionReset(t, p, activityID)
}

func waveE10BActivity(t *testing.T, p *postgres.Pool, a identity.ActorContext, modules appevents.Modules) stockruntime.ActivityDispatcher {
	t.Helper()
	registrations := appevents.ActivityRegistrations(eventstore.Store{}, p, nil, modules, waveE10BActivityIDs)
	registry, err := activitydirectory.NewRegistry(registrations, nil)
	if err != nil {
		t.Fatal(err)
	}
	runtime := activitydirectory.Runtime{Directory: activitydirectory.Directory{Registry: registry}, Time: postgres.AuthoritativeTime{Queryer: p}}
	return stockruntime.ActivityDispatcher{Authority: playtestAuthority{a}, Service: runtime, Reads: tx.Runner{DB: p}, Levels: i4store.PlayerDirectoryReader{}}
}

// waveE10BSeedLogin writes the shared occurrence login-day row the production
// login reconciler advances.
func waveE10BSeedLogin(t *testing.T, p *postgres.Pool, a identity.ActorContext, activityID, loginDays int64) {
	t.Helper()
	now := time.Now().UTC()
	occurrence, err := (eventstore.Store{}).ActiveOccurrenceTx(ctx, p, int64(a.LogicalServerID), activityID, now)
	if err != nil || occurrence == nil {
		t.Fatalf("active occurrence %d: %v", activityID, err)
	}
	transaction, err := p.Begin(ctx, tx.Options{})
	if err != nil {
		t.Fatal(err)
	}
	state := dsevenlogin.State{LoginDays: loginDays, LastLoginDay: modes.Day(now)}
	if _, err := (eventstore.Store{}).LockSevenLoginStateTx(ctx, transaction, a.PlayerID, occurrence.ID, state, now); err != nil {
		_ = transaction.Rollback(ctx)
		t.Fatalf("seed login state %d: %v", activityID, err)
	}
	if err := transaction.Commit(ctx); err != nil {
		t.Fatal(err)
	}
}

// waveE10BSeedFacts appends two daily-medal facts at the given instants.
func waveE10BSeedFacts(t *testing.T, p *postgres.Pool, a identity.ActorContext, at []time.Time, amount int64) {
	t.Helper()
	transaction, err := p.Begin(ctx, tx.Options{})
	if err != nil {
		t.Fatal(err)
	}
	for index, instant := range at {
		row := appevents.PlayerFactRow{
			PlayerID: a.PlayerID, FactKey: "wavee10b:" + uuid().String(), Kind: "DAILY_QUEST_MEDAL",
			SourceDomain: "i5.daily_mission", SourceBusinessKey: "wavee10b-native", Delta: amount, OccurredAt: instant.UTC(),
		}
		row.Value = amount
		if _, err := (eventstore.Store{}).InsertPlayerFactTx(ctx, transaction, row); err != nil {
			_ = transaction.Rollback(ctx)
			t.Fatalf("fact %d: %v", index, err)
		}
	}
	if err := transaction.Commit(ctx); err != nil {
		t.Fatal(err)
	}
}

func waveE10BClaimReplay(t *testing.T, reward stockruntime.ActivityRewardDispatcher, a identity.ActorContext, claimOp operation.Context, params map[string]any, label string) (map[string]any, []byte) {
	t.Helper()
	status, body := waveE2Claim(t, reward, a, claimOp, params)
	if status != http.StatusOK {
		t.Fatalf("%s: %d %#v", label, status, body)
	}
	replyconformance.Check(t, 231, body)
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	replayStatus, replay := waveE2Claim(t, reward, a, claimOp, params)
	replayRaw, _ := json.Marshal(replay)
	if replayStatus != http.StatusOK || !bytes.Equal(raw, replayRaw) {
		t.Fatalf("%s replay: %d %#v", label, replayStatus, replay)
	}
	return body, raw
}

func waveE10BNumber(t *testing.T, value any) int64 {
	t.Helper()
	switch number := value.(type) {
	case int64:
		return number
	case int:
		return int64(number)
	case float64:
		return int64(number)
	case json.Number:
		parsed, err := number.Int64()
		if err != nil {
			t.Fatalf("bad json.Number %q: %v", number, err)
		}
		return parsed
	default:
		t.Fatalf("not a number: %#v", value)
		return 0
	}
}

// TestEventWaveE10BNative drives all seven Wave E10B activities through the
// real operator deploy, the real content revision, the real charge/spend/gain/
// fact ledgers and the shared claim ledger.
func TestEventWaveE10BNative(t *testing.T) {
	p := pool(t)
	revision := installed(t, p)
	for _, activityID := range waveE10BActivityIDs {
		waveE10BReset(t, p, activityID)
	}
	a := bornActor(t, p)
	modules := waveE10BModules(t, p)
	now := time.Now().UTC()
	for _, spec := range []struct {
		activityID int64
		duration   string
		start      time.Time
	}{
		{wavee10b.SakuraOutingActivityID, "7d", now.Add(-time.Hour)},
		{wavee10b.JuniorDateActivityID, "120h", now.Add(-time.Hour)},
		{wavee10b.ProposalBattleActivityID, "7d", now.Add(-time.Hour)},
		{wavee10b.NewServerLoginActivityID, "permanent", now.Add(-time.Hour)},
		{wavee10b.NewFirstChargeActivityID, "permanent", now.Add(-time.Hour)},
		{wavee10b.WufuActivityID, "14d", now.Add(-72 * time.Hour)},
		{wavee10b.HeavenlyBlessingActivityID, "7d", now.Add(-time.Hour)},
	} {
		waveE8D1DeployAndSchedule(t, p, modules, spec.activityID, spec.duration, spec.start)
	}
	activity := waveE10BActivity(t, p, a, modules)
	service := extensionClaims(t, p, modules)
	reward := stockruntime.ActivityRewardDispatcher{Authority: playtestAuthority{a}, Service: service}

	if !service.DailyClaimAvailable(wavee10b.SakuraOutingActivityID) {
		t.Fatal("1050 must accept a no-award MID 231 request")
	}
	for _, activityID := range waveE10BActivityIDs {
		if activityID != wavee10b.SakuraOutingActivityID && service.DailyClaimAvailable(activityID) {
			t.Fatalf("%d must require its award_id", activityID)
		}
	}

	// --- 1050 Sakura Outing ------------------------------------------------
	waveE10BSeedLogin(t, p, a, wavee10b.SakuraOutingActivityID, 1)
	sakura := waveE2Details(t, activity, a, wavee10b.SakuraOutingActivityID)
	if waveE10BNumber(t, sakura["times"]) != 1 || waveE10BNumber(t, sakura["current_index"]) != 1 ||
		waveE10BNumber(t, sakura["rounds"]) != 0 {
		t.Fatalf("1050 fresh details = %#v", sakura)
	}
	totalSteps, extraRolls, used := int64(0), int64(0), int64(0)
	for waveE10BNumber(t, sakura["times"]) > 0 && used < 8 {
		used++
		body, _ := waveE10BClaimReplay(t, reward, a, op(), map[string]any{"activity_id": int64(1050)}, "1050 roll")
		offset := waveE10BNumber(t, body["offset_index"])
		totalSteps += offset
		if current := waveE10BNumber(t, body["current_index"]); current != totalSteps%wavee10b.SakuraBoardSize+1 {
			t.Fatalf("1050 current_index = %d after %d steps", current, totalSteps)
		}
		if rounds := waveE10BNumber(t, body["rounds"]); rounds != totalSteps/wavee10b.SakuraBoardSize {
			t.Fatalf("1050 rounds = %d after %d steps", rounds, totalSteps)
		}
		if cell, found := wavee10b.SakuraCellOf(waveE10BNumber(t, body["current_index"])); found && cell.ExtraTime {
			extraRolls++
		}
		if times := waveE10BNumber(t, body["times"]); times != 1+extraRolls-used {
			t.Fatalf("1050 times = %d after %d rolls and %d extra cells", times, used, extraRolls)
		}
		sakura = waveE2Details(t, activity, a, wavee10b.SakuraOutingActivityID)
	}
	requireWaveE8D1Conflict(t, reward, a, map[string]any{"activity_id": int64(1050)}, "1050 without a roll")

	// --- 1069 Junior Date --------------------------------------------------
	waveE9BSeed(t, p, a, revision, "e10b-crystal", []grant.Line{{Kind: grant.ScalarCurrency, ResourceKey: "crystal", Amount: 20000}})
	if step := waveE10BNumber(t, waveE2Details(t, activity, a, wavee10b.JuniorDateActivityID)["step"]); step != 1 {
		t.Fatalf("1069 fresh step = %d", step)
	}
	requireWaveE8D1Conflict(t, reward, a, map[string]any{"activity_id": int64(1069), "award_id": int64(3)}, "1069 out of order")
	crystalBefore := scalarBalance(t, p, a.PlayerID, "crystal")
	itemBefore := stackQuantity(t, p, a.PlayerID, 50001086)
	dateFirst, _ := waveE10BClaimReplay(t, reward, a, op(), map[string]any{"activity_id": int64(1069), "award_id": int64(1)}, "1069 step 1")
	if waveE10BNumber(t, dateFirst["step"]) != 2 {
		t.Fatalf("1069 reply = %#v, want step 2", dateFirst)
	}
	if got := crystalBefore - scalarBalance(t, p, a.PlayerID, "crystal"); got != 400 {
		t.Fatalf("1069 step 1 cost %d crystals, want 400", got)
	}
	if got := stackQuantity(t, p, a.PlayerID, 50001086) - itemBefore; got != 5 {
		t.Fatalf("1069 step 1 granted %d of 50001086, want 5", got)
	}
	for step := int64(2); step <= 6; step++ {
		body, _ := requireWaveE8D1ClaimOK(t, reward, a, map[string]any{"activity_id": int64(1069), "award_id": step}, "1069 step")
		want := step + 1
		if step == 6 {
			want = 0
		}
		if waveE10BNumber(t, body["step"]) != want {
			t.Fatalf("1069 step %d reply = %#v, want step %d", step, body, want)
		}
	}
	requireWaveE8D1Conflict(t, reward, a, map[string]any{"activity_id": int64(1069), "award_id": int64(6)}, "1069 after completion")

	// --- 1182 New Server Seven-Day Login ----------------------------------
	waveE10BSeedLogin(t, p, a, wavee10b.NewServerLoginActivityID, 2)
	login := waveE2Details(t, activity, a, wavee10b.NewServerLoginActivityID)
	if waveE10BNumber(t, login["login_day"]) != 2 || waveE10BNumber(t, login["award_id"]) != 0 {
		t.Fatalf("1182 fresh details = %#v", login)
	}
	requireWaveE8D1Conflict(t, reward, a, map[string]any{"activity_id": int64(1182), "award_id": int64(3)}, "1182 uncounted day")
	dayOne := stackQuantity(t, p, a.PlayerID, 50001011)
	requireWaveE8D1ClaimOK(t, reward, a, map[string]any{"activity_id": int64(1182), "award_id": int64(1)}, "1182 day 1")
	if got := stackQuantity(t, p, a.PlayerID, 50001011) - dayOne; got != 1 {
		t.Fatalf("1182 day 1 granted %d of 50001011, want 1", got)
	}
	requireWaveE8D1ClaimOK(t, reward, a, map[string]any{"activity_id": int64(1182), "award_id": int64(2)}, "1182 day 2")
	login = waveE2Details(t, activity, a, wavee10b.NewServerLoginActivityID)
	if waveE10BNumber(t, login["award_id"]) != 2 {
		t.Fatalf("1182 claimed details = %#v", login)
	}
	requireWaveE8D1Conflict(t, reward, a, map[string]any{"activity_id": int64(1182), "award_id": int64(1)}, "1182 duplicate day")

	// --- 1201 New First Charge --------------------------------------------
	first := waveE2Details(t, activity, a, wavee10b.NewFirstChargeActivityID)
	if waveE10BNumber(t, first["can_award"]) != 0 || waveE10BNumber(t, first["is_awarded"]) != 0 {
		t.Fatalf("1201 fresh details = %#v", first)
	}
	requireWaveE8D1Conflict(t, reward, a, map[string]any{"activity_id": int64(1201), "award_id": int64(1)}, "1201 before charge")
	tapRecharge(t, p, revision, a, 80001024, uuid().String())
	first = waveE2Details(t, activity, a, wavee10b.NewFirstChargeActivityID)
	if waveE10BNumber(t, first["can_award"]) != 1 {
		t.Fatalf("1201 charged details = %#v", first)
	}
	waveE10BClaimReplay(t, reward, a, op(), map[string]any{"activity_id": int64(1201), "award_id": int64(1)}, "1201 claim")
	if !waveE9BHeroOwned(t, p, a, 10001180) {
		t.Fatal("1201 did not grant hero 10001180")
	}
	first = waveE2Details(t, activity, a, wavee10b.NewFirstChargeActivityID)
	if waveE10BNumber(t, first["is_awarded"]) != 1 {
		t.Fatalf("1201 claimed details = %#v", first)
	}
	requireWaveE8D1Conflict(t, reward, a, map[string]any{"activity_id": int64(1201), "award_id": int64(1)}, "1201 already claimed")

	// --- 1214 Five Blessings ----------------------------------------------
	waveE10BSeedLogin(t, p, a, wavee10b.WufuActivityID, 5)
	waveE10BSeedFacts(t, p, a, []time.Time{now.Add(-24 * time.Hour), now.Add(-48 * time.Hour)}, 150)
	waveE9BSeed(t, p, a, revision, "e10b-bags", []grant.Line{{Kind: grant.StackItem, ItemID: 50001993, Amount: 88}})
	waveE9BSeed(t, p, a, revision, "e10b-special", []grant.Line{{Kind: grant.StackItem, ItemID: 50001994, Amount: 2}})
	wufu := waveE2Details(t, activity, a, wavee10b.WufuActivityID)
	counts, ok := wufu["mission_count"].([]any)
	if !ok || len(counts) != 5 {
		t.Fatalf("1214 details = %#v", wufu)
	}
	// row 4 counts the crystals already spent by the six 1069 dates (5900).
	wantCounts := []int64{5, 2, 88, 5900, 5}
	for index, want := range wantCounts {
		if got := waveE10BNumber(t, counts[index]); got != want {
			t.Fatalf("1214 mission %d count = %d, want %d", index+1, got, want)
		}
	}
	if waveE10BNumber(t, wufu["state"]) != 5 || waveE10BNumber(t, wufu["special_fu"]) != 2 {
		t.Fatalf("1214 details = %#v", wufu)
	}
	flags := waveE9BVector(t, wufu["is_award"])
	if len(flags) != 6 || flags[0] != 0 || flags[5] != 0 {
		t.Fatalf("1214 fresh flags = %v", flags)
	}
	finalBefore := stackQuantity(t, p, a.PlayerID, 50002002)
	waveE10BClaimReplay(t, reward, a, op(), map[string]any{"activity_id": int64(1214), "award_id": int64(6)}, "1214 final")
	if got := stackQuantity(t, p, a.PlayerID, 50002002) - finalBefore; got != 1 {
		t.Fatalf("1214 final granted %d of 50002002, want 1", got)
	}
	for mission := int64(1); mission <= 5; mission++ {
		requireWaveE8D1ClaimOK(t, reward, a, map[string]any{"activity_id": int64(1214), "award_id": mission}, "1214 mission")
	}
	wufu = waveE2Details(t, activity, a, wavee10b.WufuActivityID)
	flags = waveE9BVector(t, wufu["is_award"])
	for index, flag := range flags {
		if flag != 1 {
			t.Fatalf("1214 flags after claims = %v at %d", flags, index)
		}
	}
	requireWaveE8D1Conflict(t, reward, a, map[string]any{"activity_id": int64(1214), "award_id": int64(6)}, "1214 final twice")

	// --- 1110 Proposal Battle and 1215 Heavenly Blessings (DISPLAY) -------
	for _, activityID := range []int64{wavee10b.ProposalBattleActivityID, wavee10b.HeavenlyBlessingActivityID} {
		details := waveE2Details(t, activity, a, activityID)
		if len(details) != 0 {
			t.Fatalf("%d display details = %#v", activityID, details)
		}
		if status, body := waveE8D1Claim(t, reward, a, map[string]any{"activity_id": activityID, "award_id": int64(1)}); status == http.StatusOK {
			t.Fatalf("%d DISPLAY claim = %#v", activityID, body)
		}
	}
}
