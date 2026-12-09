//go:build postgres

package playerdisplay_test

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"gxb.local/backend/v2/internal/adapters/postgres"
	"gxb.local/backend/v2/internal/adapters/postgres/commerceprivilegestore"
	"gxb.local/backend/v2/internal/adapters/postgres/contentstore"
	"gxb.local/backend/v2/internal/adapters/postgres/eventstore"
	"gxb.local/backend/v2/internal/adapters/postgres/i4store"
	"gxb.local/backend/v2/internal/adapters/postgres/i5store"
	"gxb.local/backend/v2/internal/adapters/postgres/kernelstore"
	"gxb.local/backend/v2/internal/adapters/postgres/summonstore"
	"gxb.local/backend/v2/internal/adapters/stockruntime"
	"gxb.local/backend/v2/internal/application/activitydirectory"
	appevents "gxb.local/backend/v2/internal/application/events"
	appeventssevenlogin "gxb.local/backend/v2/internal/application/events/sevenlogin"
	appwavee10a "gxb.local/backend/v2/internal/application/events/wavee10a"
	appgen "gxb.local/backend/v2/internal/application/generation"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	d "gxb.local/backend/v2/internal/domain/events/wavee10a"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/domain/modes"
	"gxb.local/backend/v2/internal/foundation/clock"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/policy"
	"gxb.local/backend/v2/internal/foundation/tx"
)

var waveE10AActivityIDs = []int64{
	d.SpringDialActivityID, d.GashaponActivityID, d.VIPBoxDrawActivityID,
	d.PetGrowUpActivityID, d.MagicVendingActivityID, d.AliceBox2ActivityID,
}

type waveE10AFixture struct {
	modules  appevents.Modules
	activity stockruntime.ActivityDispatcher
	reward   stockruntime.ActivityRewardDispatcher
}

func waveE10AServices(t *testing.T, p *postgres.Pool) waveE10AFixture {
	t.Helper()
	child := func(activityID int64) *appwavee10a.Child {
		entitlements := extensionEntitlements(p)
		return &appwavee10a.Child{
			ActivityID: activityID, Claims: eventstore.Store{}, ClaimCounts: eventstore.Store{},
			Gifts: eventstore.ContentGifts{}, Logins: eventstore.Store{}, Facts: eventstore.Store{},
			ChargeCoins: commerceprivilegestore.Store{}, Spends: i5store.Store{Queryer: p}, Privileges: privilegeProvider(p),
			MagicTarget: summonstore.Store{}, Costs: appi5.MaterialCostDebiter{Store: i5store.Store{Queryer: p}, Content: contentstore.Store{Queryer: p}},
			TradingCards: summonMode(p), Entitlements: entitlements,
		}
	}
	children := make([]*appwavee10a.Child, 0, len(waveE10AActivityIDs))
	modulesInput := make([]appevents.Module, 0, len(waveE10AActivityIDs))
	for _, activityID := range waveE10AActivityIDs {
		childService := child(activityID)
		children = append(children, childService)
		modulesInput = append(modulesInput, appwavee10a.Module(childService))
	}
	modules, err := appevents.NewModules(modulesInput...)
	if err != nil {
		t.Fatal(err)
	}
	runner := tx.Runner{DB: p}
	mutations := appevents.MutationRunner{
		Timed:  appgen.TimedRunner{Binder: appgen.Binder{Time: postgres.AuthoritativeTime{Queryer: p}}, Runner: runner},
		Events: eventstore.Store{}, Fence: i5store.Store{Queryer: p}, Players: i4store.PlayerRootLocker{},
		Receipts: kernelstore.Store{}, ReceiptRead: kernelstore.Reader{Queryer: p}, Modules: modules,
	}
	for _, childService := range children {
		if childService.ActivityID != d.MagicVendingActivityID {
			childService.Mutations = &mutations
		}
	}
	service, err := appevents.NewClaimService(appevents.ClaimService{
		Runner: runner, Store: eventstore.Store{}, Fence: i5store.Store{Queryer: p}, Players: i4store.PlayerRootLocker{},
		Levels: i4store.PlayerDirectoryReader{}, Content: contentstore.Store{Queryer: p}, Modules: modules,
		Mutations: mutations, ChoiceGrant: extensionEntitlements(p).Grant,
	})
	if err != nil {
		t.Fatal(err)
	}
	registrations := appevents.ActivityRegistrations(eventstore.Store{}, p, nil, modules, waveE10AActivityIDs)
	registry, err := activitydirectory.NewRegistry(registrations, nil)
	if err != nil {
		t.Fatal(err)
	}
	runtime := activitydirectory.Runtime{Directory: activitydirectory.Directory{Registry: registry}, Time: postgres.AuthoritativeTime{Queryer: p}}
	return waveE10AFixture{
		modules:  modules,
		activity: stockruntime.ActivityDispatcher{Service: runtime, Reads: runner, Levels: i4store.PlayerDirectoryReader{}},
		reward:   stockruntime.ActivityRewardDispatcher{Service: service},
	}
}

func (f waveE10AFixture) forActor(a identity.ActorContext) waveE10AFixture {
	f.activity.Authority = playtestAuthority{a}
	f.reward.Authority = playtestAuthority{a}
	return f
}

func waveE10ADetails(t *testing.T, dispatcher stockruntime.ActivityDispatcher, a identity.ActorContext, activityID int64) map[string]any {
	t.Helper()
	return waveE2Details(t, dispatcher, a, activityID)
}

func waveE10AClaim(t *testing.T, reward stockruntime.ActivityRewardDispatcher, a identity.ActorContext, params map[string]any, op operation.Context) (int, map[string]any) {
	t.Helper()
	response := reward.Dispatch(ctx, playtestRequestOp(a, 231, params, op))
	return response.HTTPStatus, response.Body
}

func waveE10AFlags(t *testing.T, value any) []int64 {
	t.Helper()
	flags, ok := value.([]any)
	if !ok {
		t.Fatalf("flags = %#v", value)
	}
	out := make([]int64, 0, len(flags))
	for _, flag := range flags {
		out = append(out, waveE10ANumber(t, flag))
	}
	return out
}

func waveE10ANumber(t *testing.T, value any) int64 {
	t.Helper()
	number, ok := value.(json.Number)
	if !ok {
		t.Fatalf("reply number = %#v", value)
	}
	parsed, err := number.Int64()
	if err != nil {
		t.Fatalf("reply number = %#v: %v", value, err)
	}
	return parsed
}

func requireWaveE10AClaimOK(t *testing.T, reward stockruntime.ActivityRewardDispatcher, a identity.ActorContext, params map[string]any, claimOp operation.Context, label string) (map[string]any, []byte) {
	t.Helper()
	status, body := waveE10AClaim(t, reward, a, params, claimOp)
	if status != http.StatusOK {
		t.Fatalf("%s: %d %#v", label, status, body)
	}
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	return body, raw
}

// waveE10ASpinOperation finds an operation whose spring-dial pick is an
// ordinary row, so the free spin is spent rather than re-granted by row 7.
func waveE10ASpinOperation(t *testing.T) operation.Context {
	t.Helper()
	factory := operation.Factory{Clock: clock.System{}}
	for attempt := 0; attempt < 2000; attempt++ {
		policies, err := policy.NewSet()
		if err != nil {
			t.Fatal(err)
		}
		spinOp, err := factory.New(policies)
		if err != nil {
			t.Fatal(err)
		}
		derived := spinOp.Derive("events.wavee10a.springdial/v1", 0)
		row, err := d.SpringDialPick(binary.BigEndian.Uint64(derived[:8]))
		if err != nil {
			t.Fatal(err)
		}
		if row.Index != 7 {
			return spinOp
		}
	}
	t.Fatal("no ordinary spring-dial operation found")
	return operation.Context{}
}

// waveE10ACardZeroOperation finds an operation whose magic-card roll is zero,
// so 1086's card-0 branch is exercised deterministically.
func waveE10ACardZeroOperation(t *testing.T) operation.Context {
	t.Helper()
	factory := operation.Factory{Clock: clock.System{}}
	for attempt := 0; attempt < 2000; attempt++ {
		policies, err := policy.NewSet()
		if err != nil {
			t.Fatal(err)
		}
		op, err := factory.New(policies)
		if err != nil {
			t.Fatal(err)
		}
		derived := op.Derive("events.wavee10a.vipbox/card/v1", 0)
		if binary.BigEndian.Uint64(derived[:8])%uint64(d.VIPBoxMagicCardSides) == 0 {
			return op
		}
	}
	t.Fatal("no card-zero operation found")
	return operation.Context{}
}

func TestEventWaveE10ANative(t *testing.T) {
	p := pool(t)
	revision := installed(t, p)
	for _, activityID := range waveE10AActivityIDs {
		exec(t, p, "DELETE FROM event_sevenlogin_state WHERE occurrence_id IN (SELECT id FROM event_occurrences WHERE activity_id=$1)", activityID)
		extensionReset(t, p, activityID)
	}
	a := bornActor(t, p)
	f := waveE10AServices(t, p).forActor(a)
	start := time.Now().UTC().Add(-time.Hour)
	aliceBoxStart := time.Now().UTC().Add(-48 * time.Hour)
	for _, activityID := range waveE10AActivityIDs {
		activityStart := start
		if activityID == d.AliceBox2ActivityID {
			activityStart = aliceBoxStart
		}
		waveE8D1DeployAndSchedule(t, p, f.modules, activityID, "7d", activityStart)
	}
	reconciler := appeventssevenlogin.LoginReconciler{
		Store: eventstore.Store{}, Events: eventstore.Store{}, Players: i4store.PlayerRootLocker{},
		ExtraActivityIDs: []int64{d.SpringDialActivityID, d.GashaponActivityID},
	}
	loginTransaction, err := p.Begin(ctx, tx.Options{Isolation: tx.Serializable})
	if err != nil {
		t.Fatalf("login tx: %v", err)
	}
	if err := reconciler.ReconcileCharacterLogin(ctx, loginTransaction, a, op(), time.Now().UTC()); err != nil {
		_ = loginTransaction.Rollback(ctx)
		t.Fatalf("login reconciler: %v", err)
	}
	if err := loginTransaction.Commit(ctx); err != nil {
		t.Fatalf("login commit: %v", err)
	}
	// A prior-game-day crystal spend after the 1227 occurrence start must not
	// earn points in today's window (05:00 GMT+8 reset).
	priorDaySpend := modes.DayBegins(modes.Day(time.Now().UTC()) - 1).Add(12 * time.Hour)
	exec(t, p, "INSERT INTO player_spend_events(player_id,resource,at,amount,state_version)VALUES($1,'scalar:crystal',$2,100000,100)", int64(a.PlayerID), priorDaySpend)

	// Every window projects at once: 1037 one free spin, 1068 one login coin,
	// 1086 no detail field, 1160 five unclaimed bags, 1175 no Magic target yet
	// and 1227 zero points.
	if details := waveE10ADetails(t, f.activity, a, d.SpringDialActivityID); details["times"] != int64(1) || details["lucky_star"] != int64(0) {
		t.Fatalf("1037 details = %#v", details)
	}
	if details := waveE10ADetails(t, f.activity, a, d.GashaponActivityID); details["times"] != int64(1) {
		t.Fatalf("1068 details = %#v", details)
	} else if record, ok := details["record_info"].(map[string]any); !ok || record["cur_num"] != int64(0) || record["record"] != int64(0) {
		t.Fatalf("1068 record_info = %#v", details["record_info"])
	}
	if details := waveE10ADetails(t, f.activity, a, d.VIPBoxDrawActivityID); len(details) != 0 {
		t.Fatalf("1086 details = %#v, want empty", details)
	}
	if details := waveE10ADetails(t, f.activity, a, d.PetGrowUpActivityID); details["base_info"].(map[string]any)["is_awards"] == nil {
		t.Fatalf("1160 details = %#v", details)
	}
	if details := waveE10ADetails(t, f.activity, a, d.MagicVendingActivityID); details["show_partner_id"] != int64(0) {
		t.Fatalf("1175 details = %#v", details)
	}
	if details := waveE10ADetails(t, f.activity, a, d.AliceBox2ActivityID); details["base_info"].(map[string]any)["point"] != int64(0) {
		t.Fatalf("1227 details = %#v", details)
	}

	// 1037: one no-award spin, its counter drops to zero, and the exact
	// operation replays the same body.
	spinOp := waveE10ASpinOperation(t)
	spinBody, spinRaw := requireWaveE10AClaimOK(t, f.reward, a, map[string]any{"activity_id": d.SpringDialActivityID}, spinOp, "1037 spin")
	if waveE1BNumber(t, spinBody["times"]) != 0 {
		t.Fatalf("1037 times = %#v", spinBody["times"])
	}
	index := waveE1BNumber(t, spinBody["gift_index"])
	if index < 1 || index > 10 {
		t.Fatalf("1037 gift_index = %#v", spinBody["gift_index"])
	}
	replayStatus, replayBody := waveE10AClaim(t, f.reward, a, map[string]any{"activity_id": d.SpringDialActivityID}, spinOp)
	replayRaw, _ := json.Marshal(replayBody)
	if replayStatus != http.StatusOK || !bytes.Equal(spinRaw, replayRaw) {
		t.Fatalf("1037 exact replay = %d %#v", replayStatus, replayBody)
	}
	if status, body := waveE10AClaim(t, f.reward, a, map[string]any{"activity_id": d.SpringDialActivityID}, waveE10ASpinOperation(t)); status != http.StatusConflict {
		t.Fatalf("1037 second fresh spin = %d %#v, want 409", status, body)
	}

	// 1068: one login coin buys one normal-pool drop; the next fresh draw has
	// no coin left.
	drawOp := op()
	drawBody, drawRaw := requireWaveE10AClaimOK(t, f.reward, a, map[string]any{"activity_id": d.GashaponActivityID, "sub_award_id": 1}, drawOp, "1068 draw")
	if record, ok := drawBody["record_info"].(map[string]any); !ok || waveE1BNumber(t, record["cur_num"]) != 1 {
		t.Fatalf("1068 draw record_info = %#v", drawBody["record_info"])
	}
	if awards := waveE1BAwards(t, drawBody["awards"]); len(awards) != 2 || waveE1BNumber(t, awards[1]["item_num"]) != 1 || awards[1]["type"] != "summon_coin" || waveE1BNumber(t, awards[1]["table_id"]) != -1 {
		t.Fatalf("1068 draw awards = %#v", drawBody["awards"])
	}
	replayDrawStatus, replayDrawBody := waveE10AClaim(t, f.reward, a, map[string]any{"activity_id": d.GashaponActivityID, "sub_award_id": 1}, drawOp)
	replayDrawRaw, _ := json.Marshal(replayDrawBody)
	if replayDrawStatus != http.StatusOK || !bytes.Equal(drawRaw, replayDrawRaw) {
		t.Fatalf("1068 exact replay = %d %#v", replayDrawStatus, replayDrawBody)
	}
	if status, body := waveE10AClaim(t, f.reward, a, map[string]any{"activity_id": d.GashaponActivityID, "sub_award_id": 1}, op()); status != http.StatusConflict {
		t.Fatalf("1068 second fresh draw = %d %#v, want 409", status, body)
	}

	// 1068: nine more charge coins exercise the multi-row draw loop; the 10x
	// request pulls every remaining coin in one operation.
	for index := 0; index < 9; index++ {
		exec(t, p, "INSERT INTO commerce_charge_events(event_id,player_id,logical_server_id,charge_id,qualifying_diamonds,at,operation_id)VALUES($1,$2,$3,1,300,$4,$5)", uuid().String(), int64(a.PlayerID), int64(a.LogicalServerID), time.Now().UTC(), uuid().String())
	}
	tenOp := op()
	tenBody, tenRaw := requireWaveE10AClaimOK(t, f.reward, a, map[string]any{"activity_id": d.GashaponActivityID, "sub_award_id": 2}, tenOp, "1068 ten draw")
	if awards := waveE1BAwards(t, tenBody["awards"]); len(awards) != 10 || waveE1BNumber(t, awards[1]["item_num"]) != 9 || awards[1]["type"] != "summon_coin" {
		t.Fatalf("1068 ten draw awards = %d, want 10 with nine tokens", len(awards))
	}
	if record, ok := tenBody["record_info"].(map[string]any); !ok || waveE1BNumber(t, record["cur_num"]) != 10 {
		t.Fatalf("1068 ten draw record_info = %#v", tenBody["record_info"])
	}
	replayTenStatus, replayTenBody := waveE10AClaim(t, f.reward, a, map[string]any{"activity_id": d.GashaponActivityID, "sub_award_id": 2}, tenOp)
	replayTenRaw, _ := json.Marshal(replayTenBody)
	if replayTenStatus != http.StatusOK || !bytes.Equal(tenRaw, replayTenRaw) {
		t.Fatalf("1068 ten draw replay = %d %#v", replayTenStatus, replayTenBody)
	}
	if status, body := waveE10AClaim(t, f.reward, a, map[string]any{"activity_id": d.GashaponActivityID, "sub_award_id": 2}, op()); status != http.StatusConflict {
		t.Fatalf("1068 ten draw after coins = %d %#v, want 409", status, body)
	}

	// 1086: seed VIP9 and crystal, then draw box 2 with a card-zero operation.
	// The new hero is granted, the 4888 crystal is debited, and multiple is 0.
	exec(t, p, "INSERT INTO commerce_privilege_roots(player_id,logical_server_id,qualifying_charge,vip_level,monthly_state,content_revision,policy_version,origin_class,issuer,reason,state_version,created_at,updated_at)VALUES($1,$2,20000,9,'QUALIFIED_ABSENT',$3,'C4A_MANUAL_PRIVILEGE_SNAPSHOT_V1','MANUAL_PRESERVATION','e10a-native','e10a vip',1,$4,$4) ON CONFLICT(player_id) DO UPDATE SET vip_level=9,logical_server_id=excluded.logical_server_id,content_revision=excluded.content_revision,state_version=commerce_privilege_roots.state_version+1,created_at=excluded.created_at,updated_at=excluded.updated_at", int64(a.PlayerID), int64(a.LogicalServerID), revision, time.Now().UTC().Add(-time.Hour))
	exec(t, p, "INSERT INTO player_currency_balances(player_id,resource_key,amount,state_version,updated_at)VALUES($1,'crystal',6000,1,clock_timestamp()) ON CONFLICT(player_id,resource_key) DO UPDATE SET amount=6000,state_version=player_currency_balances.state_version+1,updated_at=clock_timestamp()", int64(a.PlayerID))
	boxBody, _ := requireWaveE10AClaimOK(t, f.reward, a, map[string]any{"activity_id": d.VIPBoxDrawActivityID, "award_id": 2}, waveE10ACardZeroOperation(t), "1086 card zero")
	if waveE1BNumber(t, boxBody["multiple"]) != 0 {
		t.Fatalf("1086 multiple = %#v, want 0", boxBody["multiple"])
	}
	boxAwards := waveE1BAwards(t, boxBody["awards"])
	if len(boxAwards) != 1 {
		t.Fatalf("1086 card-zero awards = %#v", boxBody["awards"])
	}
	if boxAwards[0]["table_id"] == nil {
		t.Fatalf("1086 hero award = %#v", boxAwards[0])
	}
	if crystalBalance(t, p, a) != 6000-d.VIPBoxCrystalCost {
		t.Fatalf("1086 crystal = %d", crystalBalance(t, p, a))
	}

	// 1160: bag 2 refuses before bag 1; bag 1 then bag 2 grants the chosen gift.
	exec(t, p, "INSERT INTO player_currency_balances(player_id,resource_key,amount,state_version,updated_at)VALUES($1,'crystal',12000,1,clock_timestamp()) ON CONFLICT(player_id,resource_key) DO UPDATE SET amount=12000,state_version=player_currency_balances.state_version+1,updated_at=clock_timestamp()", int64(a.PlayerID))
	requireWaveE8D1Conflict(t, f.reward, a, map[string]any{"activity_id": d.PetGrowUpActivityID, "award_id": 2, "sub_award_id": 90001873}, "1160 bag 2 before bag 1")
	firstBag, _ := requireWaveE8D1ClaimOK(t, f.reward, a, map[string]any{"activity_id": d.PetGrowUpActivityID, "award_id": 1, "sub_award_id": 90001870}, "1160 bag 1")
	firstBase, ok := firstBag["base_info"].(map[string]any)
	if !ok {
		t.Fatalf("1160 bag 1 reply = %#v", firstBag)
	}
	firstFlags := waveE10AFlags(t, firstBase["is_awards"])
	if len(firstFlags) != 5 || firstFlags[0] != 1 || firstFlags[1] != 0 {
		t.Fatalf("1160 bag 1 base_info = %#v", firstBag["base_info"])
	}
	secondBag, _ := requireWaveE8D1ClaimOK(t, f.reward, a, map[string]any{"activity_id": d.PetGrowUpActivityID, "award_id": 2, "sub_award_id": 90001873}, "1160 bag 2")
	secondFlags := waveE10AFlags(t, secondBag["base_info"].(map[string]any)["is_awards"])
	if secondFlags[1] != 1 || secondFlags[2] != 0 {
		t.Fatalf("1160 bag 2 base_info = %#v", secondBag["base_info"])
	}

	// 1175: the summon owner's stored Magic target is the detail projection.
	exec(t, p, "INSERT INTO summon_players(player_id,mana_free_time,mana_free_num,mana_free_day,crystal_free_time,counters,featured_target,featured_pity,sx_target,sx_pity,magic_target,state_version,updated_at)VALUES($1,0,0,$2,0,'{}'::jsonb,0,0,0,0,10001092,1,clock_timestamp()) ON CONFLICT(player_id) DO UPDATE SET magic_target=10001092,state_version=summon_players.state_version+1,updated_at=clock_timestamp()", int64(a.PlayerID), modes.Day(time.Now().UTC()))
	if details := waveE10ADetails(t, f.activity, a, d.MagicVendingActivityID); details["show_partner_id"] != int64(10001092) {
		t.Fatalf("1175 details = %#v", details)
	}

	// 1227: tier 1 costs 250 of the window's spend points and records one
	// redemption for the game day.
	exec(t, p, "INSERT INTO player_spend_events(player_id,resource,at,amount,state_version)SELECT $1,'scalar:crystal',$2,3000,COALESCE(MAX(state_version),0)+1 FROM player_spend_events WHERE player_id=$1 AND resource='scalar:crystal'", int64(a.PlayerID), time.Now().UTC())
	before := waveE10ADetails(t, f.activity, a, d.AliceBox2ActivityID)
	beforePoint, ok := before["base_info"].(map[string]any)["point"].(int64)
	if !ok || beforePoint < 250 {
		t.Fatalf("1227 points before claim = %#v", before["base_info"])
	}
	box, _ := requireWaveE8D1ClaimOK(t, f.reward, a, map[string]any{"activity_id": d.AliceBox2ActivityID, "award_id": 1}, "1227 tier 1")
	boxBase, ok := box["base_info"].(map[string]any)
	if !ok || waveE10ANumber(t, boxBase["point"]) != beforePoint-250 {
		t.Fatalf("1227 base_info = %#v", box["base_info"])
	}
	awarded := waveE10AFlags(t, boxBase["is_awarded"])
	if awarded[0] != 1 || awarded[1] != 0 {
		t.Fatalf("1227 is_awarded = %#v", boxBase["is_awarded"])
	}
	requireWaveE8D1Conflict(t, f.reward, a, map[string]any{"activity_id": d.AliceBox2ActivityID, "award_id": 3}, "1227 tier 3 above the remaining points")
}
