//go:build postgres

package playerdisplay_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
	"time"

	"gxb.local/backend/v2/internal/adapters/postgres"
	"gxb.local/backend/v2/internal/adapters/postgres/contentstore"
	"gxb.local/backend/v2/internal/adapters/postgres/eventstore"
	"gxb.local/backend/v2/internal/adapters/postgres/i4store"
	"gxb.local/backend/v2/internal/adapters/postgres/i5store"
	"gxb.local/backend/v2/internal/adapters/postgres/kernelstore"
	"gxb.local/backend/v2/internal/adapters/stockruntime"
	"gxb.local/backend/v2/internal/application/activitydirectory"
	appevents "gxb.local/backend/v2/internal/application/events"
	appwavee11h "gxb.local/backend/v2/internal/application/events/wavee11h"
	appgen "gxb.local/backend/v2/internal/application/generation"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	d "gxb.local/backend/v2/internal/domain/events/wavee11h"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

var waveE11HActivityIDs = []int64{d.Activity1151ID, d.Activity1198ID}

type waveE11HFixture struct {
	modules  appevents.Modules
	activity stockruntime.ActivityDispatcher
	events   stockruntime.WaveE11HDispatcher
}

func waveE11HServices(t *testing.T, p *postgres.Pool) waveE11HFixture {
	t.Helper()
	child := func(activityID int64) *appwavee11h.Child {
		return &appwavee11h.Child{
			ActivityID: activityID, Claims: eventstore.Store{}, Privileges: privilegeProvider(p),
			Costs:        appi5.MaterialCostDebiter{Store: i5store.Store{Queryer: p}, Content: contentstore.Store{Queryer: p}},
			Entitlements: extensionEntitlements(p),
		}
	}
	sakura := child(d.Activity1151ID)
	sakura2 := child(d.Activity1198ID)
	modules, err := appevents.NewModules(appwavee11h.Module(sakura), appwavee11h.Module(sakura2))
	if err != nil {
		t.Fatal(err)
	}
	runner := tx.Runner{DB: p}
	mutations := appevents.MutationRunner{
		Timed:  appgen.TimedRunner{Binder: appgen.Binder{Time: postgres.AuthoritativeTime{Queryer: p}}, Runner: runner},
		Events: eventstore.Store{}, Fence: i5store.Store{Queryer: p}, Players: i4store.PlayerRootLocker{},
		Receipts: kernelstore.Store{}, ReceiptRead: kernelstore.Reader{Queryer: p}, Modules: modules,
	}
	sakura.Mutations = &mutations
	sakura2.Mutations = &mutations
	registrations := appevents.ActivityRegistrations(eventstore.Store{}, p, nil, modules, waveE11HActivityIDs)
	registry, err := activitydirectory.NewRegistry(registrations, nil)
	if err != nil {
		t.Fatal(err)
	}
	runtime := activitydirectory.Runtime{Directory: activitydirectory.Directory{Registry: registry}, Time: postgres.AuthoritativeTime{Queryer: p}}
	return waveE11HFixture{
		modules:  modules,
		activity: stockruntime.ActivityDispatcher{Service: runtime, Reads: runner, Levels: i4store.PlayerDirectoryReader{}},
		events:   stockruntime.WaveE11HDispatcher{Sakura: sakura, Sakura2: sakura2},
	}
}

func (f waveE11HFixture) forActor(a identity.ActorContext) waveE11HFixture {
	f.activity.Authority = playtestAuthority{a}
	f.events.Authority = playtestAuthority{a}
	return f
}

func waveE11HCall(t *testing.T, dispatcher stockruntime.WaveE11HDispatcher, a identity.ActorContext, mid uint16, params map[string]any, op operation.Context) (int, map[string]any) {
	t.Helper()
	response := dispatcher.Dispatch(ctx, playtestRequestOp(a, mid, params, op))
	return response.HTTPStatus, response.Body
}

func waveE11HDetails234(t *testing.T, dispatcher stockruntime.ActivityDispatcher, a identity.ActorContext, activityID int64) map[string]any {
	t.Helper()
	response := dispatcher.Dispatch(ctx, playtestRequest(a, 234, map[string]any{"activity_id": activityID}))
	if response.HTTPStatus != http.StatusOK {
		t.Fatalf("234 %d: %d %#v", activityID, response.HTTPStatus, response.Body)
	}
	details, ok := response.Body["details"].(map[string]any)
	if !ok {
		t.Fatalf("234 %d details = %#v", activityID, response.Body)
	}
	return details
}

func waveE11HSetCrystal(t *testing.T, p *postgres.Pool, a identity.ActorContext, amount int64) {
	t.Helper()
	exec(t, p, `INSERT INTO player_currency_balances(player_id,resource_key,amount,state_version,updated_at)
		VALUES($1,'crystal',$2,1,clock_timestamp())
		ON CONFLICT(player_id,resource_key) DO UPDATE SET amount=excluded.amount,state_version=player_currency_balances.state_version+1,updated_at=clock_timestamp()`,
		int64(a.PlayerID), amount)
}

func waveE11HSeedDraws(t *testing.T, p *postgres.Pool, a identity.ActorContext, occurrenceID, fromTier, toTier int64) {
	t.Helper()
	for tier := fromTier; tier <= toTier; tier++ {
		exec(t, p, `INSERT INTO player_event_claims(player_id,occurrence_id,tier,period,choice,claimed_at,grant_receipt)
			VALUES($1,$2,$3,$4,1,$5,$6) ON CONFLICT DO NOTHING`,
			int64(a.PlayerID), occurrenceID, tier, d.DrawPeriod, time.Now().UTC(),
			fmt.Sprintf("wave-e11h-seed-%d-%d", occurrenceID, tier))
	}
}

func TestEventWaveE11HNative(t *testing.T) {
	p := pool(t)
	installedRevision := installed(t, p)
	for _, activityID := range waveE11HActivityIDs {
		extensionReset(t, p, activityID)
	}
	a := bornActorOn(t, p, 1)
	b := bornActorOn(t, p, 1)
	base := waveE11HServices(t, p)
	f := base.forActor(a)
	fb := base.forActor(b)
	start := time.Now().UTC().Add(-time.Hour)
	for _, activityID := range waveE11HActivityIDs {
		waveE8D1DeployAndSchedule(t, p, base.modules, activityID, "7d", start)
	}

	// MID 229 and MID 234 serve details.extra, the pity counter the main window
	// renders (SakuraWishesMainWindow.lua:115, 299-311).
	for _, activityID := range waveE11HActivityIDs {
		details := waveE2Details(t, f.activity, a, activityID)
		if got := waveE1BNumber(t, details["extra"]); got != 0 {
			t.Fatalf("%d fresh extra = %d", activityID, got)
		}
		if got := waveE1BNumber(t, waveE11HDetails234(t, f.activity, a, activityID)["extra"]); got != 0 {
			t.Fatalf("%d fresh 234 extra = %d", activityID, got)
		}
	}

	// 3035 one crystal draw: one award, price 350, pity +1. The same operation
	// replays the stored body without a second debit or claim row.
	waveE11HSetCrystal(t, p, a, 2000)
	op1151 := op()
	status, body := waveE11HCall(t, f.events, a, stockruntime.SakuraWishesAwardMID, map[string]any{"award_id": int64(1)}, op1151)
	if status != http.StatusOK {
		t.Fatalf("1151 summon: %d %#v", status, body)
	}
	if awards := waveE1BAwards(t, body["awards"]); len(awards) != 1 || awards[0]["table_id"] == nil {
		t.Fatalf("1151 awards = %#v", body["awards"])
	}
	if got := waveE1BNumber(t, body["extra"]); got != 1 {
		t.Fatalf("1151 extra = %d, want 1", got)
	}
	if got := crystalBalance(t, p, a); got != 2000-350 {
		t.Fatalf("1151 crystal = %d", got)
	}
	occ1151 := waveE10EOccurrence(t, p, d.Activity1151ID)
	if got := waveE10EClaimCount(t, p, a, occ1151, d.DrawPeriod); got != 1 {
		t.Fatalf("1151 draw rows = %d", got)
	}
	firstRaw, _ := json.Marshal(body)
	replayStatus, replayBody := waveE11HCall(t, f.events, a, stockruntime.SakuraWishesAwardMID, map[string]any{"award_id": int64(1)}, op1151)
	replayRaw, _ := json.Marshal(replayBody)
	if replayStatus != http.StatusOK || !bytes.Equal(firstRaw, replayRaw) {
		t.Fatalf("1151 replay = %d %#v", replayStatus, replayBody)
	}
	if got := crystalBalance(t, p, a); got != 2000-350 {
		t.Fatalf("1151 replay crystal = %d", got)
	}
	if got := waveE10EClaimCount(t, p, a, occ1151, d.DrawPeriod); got != 1 {
		t.Fatalf("1151 replay draw rows = %d", got)
	}

	// 3035 ticket draw spends one Pray Coupon (stack debit path) and adds one
	// pity step.
	waveE10ESetStack(t, p, a, d.TicketItemID, 1)
	ticketStatus, ticketBody := waveE11HCall(t, f.events, a, stockruntime.SakuraWishesAwardMID, map[string]any{"award_id": int64(3)}, op())
	if ticketStatus != http.StatusOK {
		t.Fatalf("1151 ticket: %d %#v", ticketStatus, ticketBody)
	}
	if got := waveE1BNumber(t, ticketBody["extra"]); got != 2 {
		t.Fatalf("1151 ticket extra = %d, want 2", got)
	}
	if got := waveE10EStack(t, p, a, d.TicketItemID); got != 0 {
		t.Fatalf("1151 ticket stack = %d", got)
	}

	// Insufficient funds rolls the claim inserts and the grant back.
	waveE11HSetCrystal(t, p, a, 0)
	shortStatus, shortBody := waveE11HCall(t, f.events, a, stockruntime.SakuraWishesAwardMID, map[string]any{"award_id": int64(1)}, op())
	if shortStatus != http.StatusConflict {
		t.Fatalf("1151 short = %d %#v", shortStatus, shortBody)
	}
	if got := crystalBalance(t, p, a); got != 0 {
		t.Fatalf("1151 short crystal = %d", got)
	}
	if got := waveE10EClaimCount(t, p, a, occ1151, d.DrawPeriod); got != 2 {
		t.Fatalf("1151 short draw rows = %d", got)
	}

	// 3003 one crystal draw: price 300, one award, pity advances by one or
	// resets when the draw itself is a rarity-3 partner.
	waveE11HSetCrystal(t, p, a, 2000)
	op1198 := op()
	status, body = waveE11HCall(t, f.events, a, stockruntime.ChestUS2AwardMID, map[string]any{"activity_id": d.Activity1198ID, "award_id": int64(1)}, op1198)
	if status != http.StatusOK {
		t.Fatalf("1198 summon: %d %#v", status, body)
	}
	if awards := waveE1BAwards(t, body["awards"]); len(awards) != 1 || awards[0]["table_id"] == nil {
		t.Fatalf("1198 awards = %#v", body["awards"])
	}
	if got := waveE1BNumber(t, body["extra"]); got != 0 && got != 1 {
		t.Fatalf("1198 extra = %d, want 0 or 1", got)
	}
	if got := crystalBalance(t, p, a); got != 2000-300 {
		t.Fatalf("1198 crystal = %d", got)
	}
	occ1198 := waveE10EOccurrence(t, p, d.Activity1198ID)
	if got := waveE10EClaimCount(t, p, a, occ1198, d.DrawPeriod); got != 1 {
		t.Fatalf("1198 draw rows = %d", got)
	}
	firstRaw, _ = json.Marshal(body)
	replayStatus, replayBody = waveE11HCall(t, f.events, a, stockruntime.ChestUS2AwardMID, map[string]any{"activity_id": d.Activity1198ID, "award_id": int64(1)}, op1198)
	replayRaw, _ = json.Marshal(replayBody)
	if replayStatus != http.StatusOK || !bytes.Equal(firstRaw, replayRaw) {
		t.Fatalf("1198 replay = %d %#v", replayStatus, replayBody)
	}
	if got := crystalBalance(t, p, a); got != 2000-300 {
		t.Fatalf("1198 replay crystal = %d", got)
	}

	waveE11HSetCrystal(t, p, a, 0)
	shortStatus, shortBody = waveE11HCall(t, f.events, a, stockruntime.ChestUS2AwardMID, map[string]any{"activity_id": d.Activity1198ID, "award_id": int64(1)}, op())
	if shortStatus != http.StatusConflict {
		t.Fatalf("1198 short = %d %#v", shortStatus, shortBody)
	}
	if got := waveE10EClaimCount(t, p, a, occ1198, d.DrawPeriod); got != 1 {
		t.Fatalf("1198 short draw rows = %d", got)
	}

	// 2569 super chest: a VIP9 gate, then one rarity-3 partner and a reset.
	waveE11HSeedDraws(t, p, a, occ1151, 3, 20)
	details := waveE2Details(t, f.activity, a, d.Activity1151ID)
	if got := waveE1BNumber(t, details["extra"]); got != 20 {
		t.Fatalf("1151 pity = %d, want 20", got)
	}
	vipStatus, vipBody := waveE11HCall(t, f.events, a, stockruntime.SakuraWishesSuperMID, map[string]any{}, op())
	if vipStatus != http.StatusConflict {
		t.Fatalf("1151 super without vip = %d %#v", vipStatus, vipBody)
	}
	exec(t, p, "INSERT INTO commerce_privilege_roots(player_id,logical_server_id,qualifying_charge,vip_level,monthly_state,content_revision,policy_version,origin_class,issuer,reason,state_version,created_at,updated_at)VALUES($1,$2,20000,9,'QUALIFIED_ABSENT',$3,'C4A_MANUAL_PRIVILEGE_SNAPSHOT_V1','MANUAL_PRESERVATION','e11h-native','e11h vip',1,$4,$4) ON CONFLICT(player_id) DO UPDATE SET vip_level=9,logical_server_id=excluded.logical_server_id,content_revision=excluded.content_revision,state_version=commerce_privilege_roots.state_version+1,created_at=excluded.created_at,updated_at=excluded.updated_at", int64(a.PlayerID), int64(a.LogicalServerID), installedRevision, time.Now().UTC().Add(-time.Hour))
	superOp := op()
	superStatus, superBody := waveE11HCall(t, f.events, a, stockruntime.SakuraWishesSuperMID, map[string]any{}, superOp)
	if superStatus != http.StatusOK {
		t.Fatalf("1151 super: %d %#v", superStatus, superBody)
	}
	superAwards := waveE1BAwards(t, superBody["awards"])
	if len(superAwards) != 1 || superAwards[0]["table_id"] == nil {
		t.Fatalf("1151 super awards = %#v", superBody["awards"])
	}
	if superAwards[0]["is_partner"] != true && superAwards[0]["to_stone"] != true {
		t.Fatalf("1151 super is not a partner award: %#v", superAwards[0])
	}
	if got := waveE1BNumber(t, superBody["extra"]); got != 0 {
		t.Fatalf("1151 super extra = %d, want 0", got)
	}
	if got := waveE10EClaimCount(t, p, a, occ1151, d.SuperPeriod); got != 1 {
		t.Fatalf("1151 super rows = %d", got)
	}
	superRaw, _ := json.Marshal(superBody)
	replayStatus, replayBody = waveE11HCall(t, f.events, a, stockruntime.SakuraWishesSuperMID, map[string]any{}, superOp)
	replayRaw, _ = json.Marshal(replayBody)
	if replayStatus != http.StatusOK || !bytes.Equal(superRaw, replayRaw) {
		t.Fatalf("1151 super replay = %d %#v", replayStatus, replayBody)
	}
	if got := waveE10EClaimCount(t, p, a, occ1151, d.SuperPeriod); got != 1 {
		t.Fatalf("1151 super replay rows = %d", got)
	}

	// 2848 super chest: 1198 has no VIP-limited row, so a fresh player reaches
	// the same pity and claims without a privilege root.
	waveE11HSeedDraws(t, p, b, occ1198, 1, 20)
	details = waveE2Details(t, fb.activity, b, d.Activity1198ID)
	if got := waveE1BNumber(t, details["extra"]); got != 20 {
		t.Fatalf("1198 pity = %d, want 20", got)
	}
	superStatus, superBody = waveE11HCall(t, fb.events, b, stockruntime.SakuraWishes2SuperMID, map[string]any{}, op())
	if superStatus != http.StatusOK {
		t.Fatalf("1198 super: %d %#v", superStatus, superBody)
	}
	superAwards = waveE1BAwards(t, superBody["awards"])
	if len(superAwards) != 1 || superAwards[0]["table_id"] == nil {
		t.Fatalf("1198 super awards = %#v", superBody["awards"])
	}
	if superAwards[0]["is_partner"] != true && superAwards[0]["to_stone"] != true {
		t.Fatalf("1198 super is not a partner award: %#v", superAwards[0])
	}
	if got := waveE1BNumber(t, superBody["extra"]); got != 0 {
		t.Fatalf("1198 super extra = %d, want 0", got)
	}
	if got := waveE10EClaimCount(t, p, b, occ1198, d.SuperPeriod); got != 1 {
		t.Fatalf("1198 super rows = %d", got)
	}

	// Unflagged rarity-3 draw (choice 3) must NOT reset pity; only is_rarest
	// (choice RarestChoice=4) resets pity back to 0.
	exec(t, p, `INSERT INTO player_event_claims(player_id,occurrence_id,tier,period,choice,claimed_at,grant_receipt)
		VALUES($1,$2,21,$3,3,$4,'wave-e11h-unflagged-r3')`,
		int64(b.PlayerID), occ1198, d.DrawPeriod, time.Now().UTC())
	details = waveE2Details(t, fb.activity, b, d.Activity1198ID)
	if got := waveE1BNumber(t, details["extra"]); got != 1 {
		t.Fatalf("1198 pity after unflagged rarity-3 = %d, want 1", got)
	}
	exec(t, p, `INSERT INTO player_event_claims(player_id,occurrence_id,tier,period,choice,claimed_at,grant_receipt)
		VALUES($1,$2,22,$3,$4,$5,'wave-e11h-flagged-rarest')`,
		int64(b.PlayerID), occ1198, d.DrawPeriod, d.RarestChoice, time.Now().UTC())
	details = waveE2Details(t, fb.activity, b, d.Activity1198ID)
	if got := waveE1BNumber(t, details["extra"]); got != 0 {
		t.Fatalf("1198 pity after is_rarest = %d, want 0", got)
	}
}
