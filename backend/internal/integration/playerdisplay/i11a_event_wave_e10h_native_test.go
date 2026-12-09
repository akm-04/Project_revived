//go:build postgres

package playerdisplay_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	pg "gxb.local/backend/v2/internal/adapters/postgres"
	"gxb.local/backend/v2/internal/adapters/postgres/contentstore"
	"gxb.local/backend/v2/internal/adapters/postgres/eventstore"
	"gxb.local/backend/v2/internal/adapters/postgres/i4store"
	"gxb.local/backend/v2/internal/adapters/postgres/i5store"
	"gxb.local/backend/v2/internal/adapters/postgres/kernelstore"
	"gxb.local/backend/v2/internal/adapters/stockruntime"
	"gxb.local/backend/v2/internal/application/activitydirectory"
	appevents "gxb.local/backend/v2/internal/application/events"
	appwavee10h "gxb.local/backend/v2/internal/application/events/wavee10h"
	appgen "gxb.local/backend/v2/internal/application/generation"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	d "gxb.local/backend/v2/internal/domain/events/wavee10h"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/tx"
	"gxb.local/backend/v2/internal/protocol/replyconformance"
)

var waveE10HActivityIDs = []int64{d.ActivityFireworkID, d.ActivityYuanxiaoID}

type waveE10HFixture struct {
	modules  appevents.Modules
	activity stockruntime.ActivityDispatcher
	reward   stockruntime.ActivityRewardDispatcher
	firework stockruntime.WaveE10HFireworkDispatcher
	yuanxiao stockruntime.WaveE10HYuanxiaoDispatcher
}

func waveE10HServices(t *testing.T, p *pg.Pool) waveE10HFixture {
	t.Helper()
	content := contentstore.Store{Queryer: p}
	child := func(activityID int64) *appwavee10h.Child {
		return &appwavee10h.Child{
			ActivityID: activityID, Claims: eventstore.Store{}, Gifts: eventstore.ContentGifts{},
			Names:        i4store.PlayerDirectoryReader{},
			Costs:        appi5.MaterialCostDebiter{Store: i5store.Store{Queryer: p}, Content: content},
			Entitlements: extensionEntitlements(p),
		}
	}
	firework := child(d.ActivityFireworkID)
	yuanxiao := child(d.ActivityYuanxiaoID)
	modules, err := appevents.NewModules(appwavee10h.Module(firework), appwavee10h.Module(yuanxiao))
	if err != nil {
		t.Fatal(err)
	}
	mutations := appevents.MutationRunner{
		Timed:  appgen.TimedRunner{Binder: appgen.Binder{Time: pg.AuthoritativeTime{Queryer: p}}, Runner: tx.Runner{DB: p}},
		Events: eventstore.Store{}, Fence: i5store.Store{Queryer: p}, Players: i4store.PlayerRootLocker{},
		Receipts: kernelstore.Store{}, ReceiptRead: kernelstore.Reader{Queryer: p}, Modules: modules,
	}
	firework.Mutations = &mutations
	yuanxiao.Mutations = &mutations
	claims := appevents.ClaimService{
		Runner: tx.Runner{DB: p}, Store: eventstore.Store{}, Fence: i5store.Store{Queryer: p},
		Players: i4store.PlayerRootLocker{}, Levels: i4store.PlayerDirectoryReader{},
		Content: content, Modules: modules, Mutations: mutations, ChoiceGrant: firework.Entitlements.Grant,
	}
	registrations := appevents.ActivityRegistrations(eventstore.Store{}, p, nil, modules, waveE10HActivityIDs)
	registry, err := activitydirectory.NewRegistry(registrations, nil)
	if err != nil {
		t.Fatal(err)
	}
	runtime := activitydirectory.Runtime{Directory: activitydirectory.Directory{Registry: registry}, Time: pg.AuthoritativeTime{Queryer: p}}
	return waveE10HFixture{
		modules:  modules,
		activity: stockruntime.ActivityDispatcher{Service: runtime, Reads: tx.Runner{DB: p}, Levels: i4store.PlayerDirectoryReader{}},
		reward:   stockruntime.ActivityRewardDispatcher{Service: claims},
		firework: stockruntime.WaveE10HFireworkDispatcher{Service: firework},
		yuanxiao: stockruntime.WaveE10HYuanxiaoDispatcher{Service: yuanxiao},
	}
}

func (f waveE10HFixture) forActor(a identity.ActorContext) waveE10HFixture {
	authority := playtestAuthority{a}
	f.activity.Authority = authority
	f.reward.Authority = authority
	f.firework.Authority = authority
	f.yuanxiao.Authority = authority
	return f
}

func waveE10HDetails(t *testing.T, f waveE10HFixture, a identity.ActorContext, activityID int64) map[string]any {
	t.Helper()
	body := waveE1BReply(t, f.activity.Dispatch(ctx, playtestRequestOp(a, 234, map[string]any{"activity_id": activityID}, op())))
	if violations := (replyconformance.Checker{}).Check(234, body); len(violations) != 0 {
		t.Fatalf("MID 234 reply conformance for %d: %v", activityID, violations)
	}
	details, ok := body["details"].(map[string]any)
	if !ok {
		t.Fatalf("MID 234 details for %d = %#v", activityID, body["details"])
	}
	return details
}

func waveE10HListDetails(t *testing.T, f waveE10HFixture, a identity.ActorContext, activityID int64) map[string]any {
	t.Helper()
	body := waveE1BReply(t, f.activity.Dispatch(ctx, playtestRequestOp(a, 229, map[string]any{}, op())))
	if violations := (replyconformance.Checker{}).Check(229, body); len(violations) != 0 {
		t.Fatalf("MID 229 reply conformance for %d: %v", activityID, violations)
	}
	rows, ok := body["list"].([]any)
	if !ok {
		t.Fatalf("MID 229 list = %#v", body["list"])
	}
	for _, entry := range rows {
		row, _ := entry.(map[string]any)
		if waveE10CNumber(t, row["table_id"]) != activityID {
			continue
		}
		details, ok := row["details"].(map[string]any)
		if !ok {
			t.Fatalf("MID 229 details for %d = %#v", activityID, row["details"])
		}
		return details
	}
	t.Fatalf("MID 229 did not list activity %d: %#v", activityID, body["list"])
	return nil
}

func waveE10HItem(t *testing.T, p *pg.Pool, playerID, itemID int64) int64 {
	t.Helper()
	var quantity int64
	if err := p.Raw().QueryRow(ctx, "SELECT COALESCE((SELECT quantity FROM player_item_stacks WHERE player_id=$1 AND item_id=$2),0)", playerID, itemID).Scan(&quantity); err != nil {
		t.Fatal(err)
	}
	return quantity
}

func waveE10HSetItem(t *testing.T, p *pg.Pool, playerID, itemID, quantity int64) {
	t.Helper()
	exec(t, p, "INSERT INTO player_item_stacks(player_id,item_id,quantity,state_version,acquired_at,updated_at)VALUES($1,$2,$3,1,clock_timestamp(),clock_timestamp()) ON CONFLICT(player_id,item_id) DO UPDATE SET quantity=excluded.quantity,state_version=player_item_stacks.state_version+1,updated_at=clock_timestamp()", playerID, itemID, quantity)
}

func waveE10HClaimCount(t *testing.T, p *pg.Pool, playerID, occurrenceID int64, period string) int64 {
	t.Helper()
	var count int64
	if err := p.Raw().QueryRow(ctx, "SELECT COUNT(*) FROM player_event_claims WHERE player_id=$1 AND occurrence_id=$2 AND period=$3", playerID, occurrenceID, period).Scan(&count); err != nil {
		t.Fatal(err)
	}
	return count
}

func waveE10HOccurrence(t *testing.T, p *pg.Pool, activityID int64) int64 {
	t.Helper()
	var occurrenceID int64
	if err := p.Raw().QueryRow(ctx, "SELECT MAX(id) FROM event_occurrences WHERE activity_id=$1", activityID).Scan(&occurrenceID); err != nil || occurrenceID == 0 {
		t.Fatalf("occurrence %d: %v %d", activityID, err, occurrenceID)
	}
	return occurrenceID
}

func waveE10HExchangeTimes(t *testing.T, value any) []string {
	t.Helper()
	text, ok := value.(string)
	if !ok {
		t.Fatalf("exchange_times = %#v", value)
	}
	return strings.Split(text, "|")
}

// TestEventWaveE10HNative deploys and schedules 1075 Firework Display and 1089
// Yuanxiao Cooking through the same operator commands production uses, then
// drives the dedicated MIDs 1328/1329/1552/1553 and the MID 231 reward paths:
// the debt of the firework items, the heat, level and ticket projection, the
// photo bloom window, the shop tickets and limits, the six cook pots with their
// ten-minute timer, the cooked-yuanxiao debit and the random feeding gifts, and
// an exact replay of every mutation.
func TestEventWaveE10HNative(t *testing.T) {
	p := pool(t)
	installed(t, p)
	for _, activityID := range waveE10HActivityIDs {
		extensionReset(t, p, activityID)
	}
	a := bornActor(t, p)
	f := waveE10HServices(t, p).forActor(a)
	start := time.Now().UTC().Add(-time.Hour)
	waveE8D1DeployAndSchedule(t, p, f.modules, d.ActivityFireworkID, "7d", start)
	waveE8D1DeployAndSchedule(t, p, f.modules, d.ActivityYuanxiaoID, "7d", start)
	fireworkOccurrence := waveE10HOccurrence(t, p, d.ActivityFireworkID)

	initial := waveE10HListDetails(t, f, a, d.ActivityFireworkID)
	if waveE10CNumber(t, initial["exchange_ticket"]) != 0 || waveE10CNumber(t, initial["photo_times"]) != 5 ||
		waveE10CNumber(t, initial["lev"]) != 1 || waveE10CNumber(t, initial["fever"]) != 0 {
		t.Fatalf("1075 initial details = %#v", initial)
	}
	if times := waveE10HExchangeTimes(t, initial["exchange_times"]); len(times) != 18 || times[0] != "0" || times[17] != "0" {
		t.Fatalf("1075 initial exchange_times = %v", times)
	}
	if fires, ok := initial["fires"].([]any); !ok || len(fires) != 0 {
		t.Fatalf("1075 initial fires = %#v", initial["fires"])
	}

	// Send two of the twenty-ticket fireworks: 40 tickets, heat 2, still level
	// one, and the two units leave the stack.
	waveE10HSetItem(t, p, int64(a.PlayerID), 50001165, 10)
	exec(t, p, "INSERT INTO player_directory_profiles(player_id,name,lev,avatar_id,avatar_frame_id,vip,conquer_lev,state_version,created_at,updated_at)VALUES($1,'E10H',1,110001001,0,0,0,1,clock_timestamp(),clock_timestamp()) ON CONFLICT(player_id) DO UPDATE SET name=excluded.name,state_version=player_directory_profiles.state_version+1,updated_at=clock_timestamp()", int64(a.PlayerID))
	sendOp := op()
	sent := waveE1BReply(t, f.firework.Dispatch(ctx, playtestRequestOp(a, stockruntime.FireworkSendMID, map[string]any{"fire_type": int64(1), "fire_num": int64(2)}, sendOp)))
	if reply, ok := sent["is_succ"]; ok {
		t.Fatalf("send reply carries is_succ: %#v", reply)
	}
	sentDetails, ok := sent["details"].(map[string]any)
	if !ok {
		t.Fatalf("send details = %#v", sent["details"])
	}
	if waveE10CNumber(t, sentDetails["exchange_ticket"]) != 40 || waveE10CNumber(t, sentDetails["fever"]) != 2 ||
		waveE10CNumber(t, sentDetails["photo_times"]) != 3 || waveE10CNumber(t, sentDetails["lev"]) != 1 {
		t.Fatalf("1075 sent details = %#v", sentDetails)
	}
	fires, _ := sentDetails["fires"].([]any)
	if len(fires) != 2 {
		t.Fatalf("1075 fires after send = %#v", sentDetails["fires"])
	}
	firstFire, _ := fires[0].(map[string]any)
	secondFire, _ := fires[1].(map[string]any)
	if waveE10CNumber(t, firstFire["fire_type"]) != 1 || waveE10CNumber(t, secondFire["fire_type"]) != 1 ||
		firstFire["player_name"] != "E10H" {
		t.Fatalf("1075 fires = %#v", fires)
	}
	if got := waveE10HItem(t, p, int64(a.PlayerID), 50001165); got != 8 {
		t.Fatalf("firework item after send = %d, want 8", got)
	}
	if replay := waveE1BReply(t, f.firework.Dispatch(ctx, playtestRequestOp(a, stockruntime.FireworkSendMID, map[string]any{"fire_type": int64(1), "fire_num": int64(2)}, sendOp))); !sameWaveE10HReply(t, sent, replay) {
		t.Fatalf("send replay = %#v, want the first reply", replay)
	}
	if got := waveE10HItem(t, p, int64(a.PlayerID), 50001165); got != 8 {
		t.Fatalf("firework item after send replay = %d, want 8", got)
	}
	if got := waveE10HClaimCount(t, p, int64(a.PlayerID), fireworkOccurrence, d.FireworkSendPeriod); got != 2 {
		t.Fatalf("send claim rows = %d, want 2", got)
	}

	// Player B on the same logical server sees A's launches in the shared sky
	// through MID 229 and MID 234, photographs one, and a refused send leaves
	// no item debit, heat grant or launch behind.
	b := bornActor(t, p)
	exec(t, p, "INSERT INTO player_directory_profiles(player_id,name,lev,avatar_id,avatar_frame_id,vip,conquer_lev,state_version,created_at,updated_at)VALUES($1,'E10H-B',1,110001001,0,0,0,1,clock_timestamp(),clock_timestamp()) ON CONFLICT(player_id) DO UPDATE SET name=excluded.name,state_version=player_directory_profiles.state_version+1,updated_at=clock_timestamp()", int64(b.PlayerID))
	bFixture := f.forActor(b)
	bInitial := waveE10HListDetails(t, bFixture, b, d.ActivityFireworkID)
	bFires, _ := bInitial["fires"].([]any)
	if len(bFires) != 2 {
		t.Fatalf("B fires from MID 229 = %#v, want A's two", bInitial["fires"])
	}
	for _, entry := range bFires {
		fire, _ := entry.(map[string]any)
		if fire["player_name"] != "E10H" {
			t.Fatalf("B shared fire = %#v, want A's launch", fire)
		}
	}
	bFocus, _ := bFires[0].(map[string]any)
	bPhotoed := waveE1BReply(t, bFixture.firework.Dispatch(ctx, playtestRequestOp(b, stockruntime.FireworkTakePhotoMID, map[string]any{"fire_id": waveE10CNumber(t, bFocus["fire_id"]), "fire_times": []any{0.1, 0.9}}, op())))
	if success, _ := bPhotoed["is_succ"].(bool); !success {
		t.Fatalf("B photo of A's fire = %#v, want success", bPhotoed)
	}
	bPhotoDetails, _ := bPhotoed["details"].(map[string]any)
	if waveE10CNumber(t, bPhotoDetails["exchange_ticket"]) != 2 {
		t.Fatalf("B tickets after photographing A's fire = %#v", bPhotoDetails)
	}
	failedSend := bFixture.firework.Dispatch(ctx, playtestRequestOp(b, stockruntime.FireworkSendMID, map[string]any{"fire_type": int64(1), "fire_num": int64(1)}, op()))
	if failedSend.HTTPStatus == http.StatusOK {
		t.Fatalf("B send without firework items = %#v, want a refusal", failedSend.Body)
	}
	if got := waveE10HItem(t, p, int64(b.PlayerID), 50001165); got != 0 {
		t.Fatalf("B firework item after refused send = %d, want 0", got)
	}
	if got := waveE10HClaimCount(t, p, int64(b.PlayerID), fireworkOccurrence, d.FireworkSendPeriod); got != 0 {
		t.Fatalf("B send claims after refused send = %d, want 0", got)
	}
	bAfter := waveE10HDetails(t, bFixture, b, d.ActivityFireworkID)
	if waveE10CNumber(t, bAfter["fever"]) != 2 || waveE10CNumber(t, bAfter["lev"]) != 1 {
		t.Fatalf("B server heat after refused send = %#v", bAfter)
	}
	afterFires, _ := bAfter["fires"].([]any)
	if len(afterFires) != 2 {
		t.Fatalf("B fires after refused send = %#v", bAfter["fires"])
	}
	for _, entry := range afterFires {
		fire, _ := entry.(map[string]any)
		if fire["player_name"] != "E10H" {
			t.Fatalf("B fire after refused send = %#v, want only A's launches", fire)
		}
	}

	// B joins the launch list so a later level-up pays every participant, not
	// only the player whose send crosses it.
	waveE10HSetItem(t, p, int64(b.PlayerID), 50001165, 1)
	waveE1BReply(t, bFixture.firework.Dispatch(ctx, playtestRequestOp(b, stockruntime.FireworkSendMID, map[string]any{"fire_type": int64(1), "fire_num": int64(1)}, op())))

	// The first firework blooms in [0.9, 1.1): the photo pays two tickets and
	// consumes one of the five free chances.
	photoOp := op()
	photoed := waveE1BReply(t, f.firework.Dispatch(ctx, playtestRequestOp(a, stockruntime.FireworkTakePhotoMID, map[string]any{"fire_id": waveE10CNumber(t, firstFire["fire_id"]), "fire_times": []any{0.1, 0.9}}, photoOp)))
	if success, _ := photoed["is_succ"].(bool); !success {
		t.Fatalf("first photo = %#v, want success", photoed)
	}
	photoDetails, _ := photoed["details"].(map[string]any)
	if waveE10CNumber(t, photoDetails["exchange_ticket"]) != 42 || waveE10CNumber(t, photoDetails["photo_times"]) != 4 {
		t.Fatalf("1075 photo details = %#v", photoDetails)
	}
	if replay := waveE1BReply(t, f.firework.Dispatch(ctx, playtestRequestOp(a, stockruntime.FireworkTakePhotoMID, map[string]any{"fire_id": waveE10CNumber(t, firstFire["fire_id"]), "fire_times": []any{0.1, 0.9}}, photoOp))); !sameWaveE10HReply(t, photoed, replay) {
		t.Fatalf("photo replay = %#v, want the first reply", replay)
	}
	if got := waveE10HClaimCount(t, p, int64(a.PlayerID), fireworkOccurrence, d.FireworkPhotoPeriod); got != 1 {
		t.Fatalf("photo success rows = %d, want 1", got)
	}

	// A photo that misses the bloom pays nothing but still uses a chance.
	missed := waveE1BReply(t, f.firework.Dispatch(ctx, playtestRequestOp(a, stockruntime.FireworkTakePhotoMID, map[string]any{"fire_id": waveE10CNumber(t, secondFire["fire_id"]), "fire_times": []any{0.1, 0.2}}, op())))
	if success, _ := missed["is_succ"].(bool); success {
		t.Fatalf("second photo = %#v, want a miss", missed)
	}
	missedDetails, _ := missed["details"].(map[string]any)
	if waveE10CNumber(t, missedDetails["exchange_ticket"]) != 42 || waveE10CNumber(t, missedDetails["photo_times"]) != 5 {
		t.Fatalf("1075 miss details = %#v", missedDetails)
	}

	// Redeem shop row 12 twice with the forty-two tickets (twenty each): each
	// redemption pays its gift, and the eighteen-slot count string advances.
	buyOp := op()
	bought := waveE1BReply(t, f.reward.Dispatch(ctx, playtestRequestOp(a, 231, map[string]any{"activity_id": d.ActivityFireworkID, "award_id": int64(12)}, buyOp)))
	if violations := (replyconformance.Checker{}).Check(231, bought); len(violations) != 0 {
		t.Fatalf("MID 231 shop reply conformance: %v", violations)
	}
	awards := waveE1BAwards(t, bought["awards"])
	if len(awards) == 0 || waveE10CNumber(t, awards[0]["table_id"]) != 50001016 || waveE10CNumber(t, awards[0]["item_num"]) != 1 {
		t.Fatalf("shop row 12 awards = %#v", bought["awards"])
	}
	afterBuy := waveE10HDetails(t, f, a, d.ActivityFireworkID)
	if waveE10CNumber(t, afterBuy["exchange_ticket"]) != 22 || waveE10HExchangeTimes(t, afterBuy["exchange_times"])[11] != "1" {
		t.Fatalf("1075 after one redemption = %#v", afterBuy)
	}
	if got := waveE10HItem(t, p, int64(a.PlayerID), 50001016); got != 1 {
		t.Fatalf("shop row 12 item = %d, want 1", got)
	}
	if replay := waveE1BReply(t, f.reward.Dispatch(ctx, playtestRequestOp(a, 231, map[string]any{"activity_id": d.ActivityFireworkID, "award_id": int64(12)}, buyOp))); !sameWaveE10HReply(t, bought, replay) {
		t.Fatalf("shop replay = %#v, want the first reply", replay)
	}
	if got := waveE10HItem(t, p, int64(a.PlayerID), 50001016); got != 1 {
		t.Fatalf("shop row 12 item after replay = %d, want 1", got)
	}
	waveE1BReply(t, f.reward.Dispatch(ctx, playtestRequestOp(a, 231, map[string]any{"activity_id": d.ActivityFireworkID, "award_id": int64(12)}, op())))
	afterSecond := waveE10HDetails(t, f, a, d.ActivityFireworkID)
	if waveE10CNumber(t, afterSecond["exchange_ticket"]) != 2 || waveE10HExchangeTimes(t, afterSecond["exchange_times"])[11] != "2" {
		t.Fatalf("1075 after two redemptions = %#v", afterSecond)
	}
	if refused := f.reward.Dispatch(ctx, playtestRequestOp(a, 231, map[string]any{"activity_id": d.ActivityFireworkID, "award_id": int64(1)}, op())); refused.HTTPStatus == http.StatusOK {
		t.Fatalf("shop row 1 with 2 tickets = %#v, want a refusal", refused.Body)
	}
	if refused := f.reward.Dispatch(ctx, playtestRequestOp(a, 231, map[string]any{"activity_id": d.ActivityFireworkID, "award_id": int64(19)}, op())); refused.HTTPStatus == http.StatusOK {
		t.Fatalf("shop row 19 = %#v, want a refusal", refused.Body)
	}

	// 143 grand fireworks add 1001 heat and cross level two, whose pack is
	// granted once to every launcher; further heat stays in level two and an
	// exact replay pays nothing again.
	waveE10HSetItem(t, p, int64(a.PlayerID), 50001167, 200)
	feverOp := op()
	feverSent := waveE1BReply(t, f.firework.Dispatch(ctx, playtestRequestOp(a, stockruntime.FireworkSendMID, map[string]any{"fire_type": int64(3), "fire_num": int64(143)}, feverOp)))
	feverDetails, _ := feverSent["details"].(map[string]any)
	if waveE10CNumber(t, feverDetails["fever"]) != 3+143*7 || waveE10CNumber(t, feverDetails["lev"]) != 2 {
		t.Fatalf("1075 heat details = %#v", feverDetails)
	}
	if got := waveE10HItem(t, p, int64(a.PlayerID), 50001002); got != 5 {
		t.Fatalf("level two pack item = %d, want 5", got)
	}
	if got := waveE10HItem(t, p, int64(b.PlayerID), 50001002); got != 5 {
		t.Fatalf("participant level two pack item = %d, want 5", got)
	}
	waveE1BReply(t, f.firework.Dispatch(ctx, playtestRequestOp(a, stockruntime.FireworkSendMID, map[string]any{"fire_type": int64(3), "fire_num": int64(1)}, op())))
	if got := waveE10HItem(t, p, int64(a.PlayerID), 50001002); got != 5 {
		t.Fatalf("level two pack item after more heat = %d, want 5", got)
	}
	waveE1BReply(t, f.firework.Dispatch(ctx, playtestRequestOp(a, stockruntime.FireworkSendMID, map[string]any{"fire_type": int64(3), "fire_num": int64(143)}, feverOp)))
	if got := waveE10HItem(t, p, int64(a.PlayerID), 50001002); got != 5 {
		t.Fatalf("level two pack item after replay = %d, want 5", got)
	}

	// 1089 starts with the ten raw yuanxiao and six empty pots.
	yuanxiao := waveE10HDetails(t, f, a, d.ActivityYuanxiaoID)
	if waveE10CNumber(t, yuanxiao["times"]) != 10 || yuanxiao["pots"] != "0|0|0|0|0|0" {
		t.Fatalf("1089 initial details = %#v", yuanxiao)
	}
	startOp := op()
	started := waveE1BReply(t, f.yuanxiao.Dispatch(ctx, playtestRequestOp(a, stockruntime.YuanxiaoStartCookMID, map[string]any{"index": int64(3)}, startOp)))
	if waveE10CNumber(t, started["times"]) != 9 {
		t.Fatalf("1089 start times = %#v", started)
	}
	pots := strings.Split(started["pots"].(string), "|")
	if pots[2] == "0" || pots[0] != "0" {
		t.Fatalf("1089 pots after start = %v", pots)
	}
	if replay := waveE1BReply(t, f.yuanxiao.Dispatch(ctx, playtestRequestOp(a, stockruntime.YuanxiaoStartCookMID, map[string]any{"index": int64(3)}, startOp))); !sameWaveE10HReply(t, started, replay) {
		t.Fatalf("start replay = %#v, want the first reply", replay)
	}
	if again := f.yuanxiao.Dispatch(ctx, playtestRequestOp(a, stockruntime.YuanxiaoStartCookMID, map[string]any{"index": int64(3)}, op())); again.HTTPStatus == http.StatusOK {
		t.Fatalf("second cook in the same pot = %#v, want a refusal", again.Body)
	}
	if malformed := f.yuanxiao.Dispatch(ctx, playtestRequestOp(a, stockruntime.YuanxiaoStartCookMID, map[string]any{"index": int64(7)}, op())); malformed.HTTPStatus != http.StatusBadRequest {
		t.Fatalf("pot 7 = %d %#v, want 400", malformed.HTTPStatus, malformed.Body)
	}
	if early := f.yuanxiao.Dispatch(ctx, playtestRequestOp(a, stockruntime.YuanxiaoFinishCookMID, map[string]any{"index": int64(3)}, op())); early.HTTPStatus == http.StatusOK {
		t.Fatalf("finish before the ten minutes = %#v, want a refusal", early.Body)
	}

	// Rewind the stored start past the ten-minute timer, finish the pot and
	// receive the cooked yuanxiao; an exact replay never grants a second one.
	occurrence := waveE10HOccurrence(t, p, d.ActivityYuanxiaoID)
	exec(t, p, "UPDATE player_event_claims SET award_body=jsonb_set(award_body,'{start}',to_jsonb($3::bigint)) WHERE player_id=$1 AND occurrence_id=$2 AND tier=3 AND period=$4",
		int64(a.PlayerID), occurrence, time.Now().UTC().Unix()-d.YuanxiaoCookSeconds-1, d.YuanxiaoPotPeriod)
	finishOp := op()
	finished := waveE1BReply(t, f.yuanxiao.Dispatch(ctx, playtestRequestOp(a, stockruntime.YuanxiaoFinishCookMID, map[string]any{"index": int64(3)}, finishOp)))
	if pots := strings.Split(finished["pots"].(string), "|"); pots[2] != "0" {
		t.Fatalf("1089 pots after finish = %v", pots)
	}
	if got := waveE10HItem(t, p, int64(a.PlayerID), d.YuanxiaoItemID); got != 1 {
		t.Fatalf("cooked yuanxiao = %d, want 1", got)
	}
	if replay := waveE1BReply(t, f.yuanxiao.Dispatch(ctx, playtestRequestOp(a, stockruntime.YuanxiaoFinishCookMID, map[string]any{"index": int64(3)}, finishOp))); !sameWaveE10HReply(t, finished, replay) {
		t.Fatalf("finish replay = %#v, want the first reply", replay)
	}
	if got := waveE10HItem(t, p, int64(a.PlayerID), d.YuanxiaoItemID); got != 1 {
		t.Fatalf("cooked yuanxiao after replay = %d, want 1", got)
	}

	// Feed the first girl: one cooked yuanxiao is debited and her random gift
	// is granted; an exact replay answers the same awards without a second
	// debit.
	feedOp := op()
	fed := waveE1BReply(t, f.reward.Dispatch(ctx, playtestRequestOp(a, 231, map[string]any{"activity_id": d.ActivityYuanxiaoID, "award_id": int64(1)}, feedOp)))
	if awards, _ := fed["awards"].([]map[string]any); len(awards) == 0 {
		t.Fatalf("1089 feed awards = %#v", fed["awards"])
	}
	if got := waveE10HItem(t, p, int64(a.PlayerID), d.YuanxiaoItemID); got != 0 {
		t.Fatalf("cooked yuanxiao after feed = %d, want 0", got)
	}
	if replay := waveE1BReply(t, f.reward.Dispatch(ctx, playtestRequestOp(a, 231, map[string]any{"activity_id": d.ActivityYuanxiaoID, "award_id": int64(1)}, feedOp))); !sameWaveE10HReply(t, fed, replay) {
		t.Fatalf("feed replay = %#v, want the first reply", replay)
	}
	if got := waveE10HItem(t, p, int64(a.PlayerID), d.YuanxiaoItemID); got != 0 {
		t.Fatalf("cooked yuanxiao after feed replay = %d, want 0", got)
	}
	if empty := f.reward.Dispatch(ctx, playtestRequestOp(a, 231, map[string]any{"activity_id": d.ActivityYuanxiaoID, "award_id": int64(2)}, op())); empty.HTTPStatus == http.StatusOK {
		t.Fatalf("feeding without a cooked yuanxiao = %#v, want a refusal", empty.Body)
	}
	if unknown := f.reward.Dispatch(ctx, playtestRequestOp(a, 231, map[string]any{"activity_id": d.ActivityYuanxiaoID, "award_id": int64(3)}, op())); unknown.HTTPStatus == http.StatusOK {
		t.Fatalf("feeding award 3 = %#v, want a refusal", unknown.Body)
	}
}

// sameWaveE10HReply compares two replies by their canonical JSON, the shape a
// stored operation receipt answers a replay with.
func sameWaveE10HReply(t *testing.T, first, second map[string]any) bool {
	t.Helper()
	left, err := json.Marshal(first)
	if err != nil {
		t.Fatal(err)
	}
	right, err := json.Marshal(second)
	if err != nil {
		t.Fatal(err)
	}
	return string(left) == string(right)
}
