//go:build postgres

package playerdisplay_test

import (
	"net/http"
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
	appwavee11e "gxb.local/backend/v2/internal/application/events/wavee11e"
	appgen "gxb.local/backend/v2/internal/application/generation"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	domainevents "gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/wavee11e"
	"gxb.local/backend/v2/internal/domain/grant"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
	"gxb.local/backend/v2/internal/protocol/replyconformance"
)

var waveE11EActivityIDs = []int64{d.ActivityStarTreasureID, d.ActivityStickBlessID}

type waveE11EFixture struct {
	modules    appevents.Modules
	stick      *appwavee11e.StickBless
	activity   stockruntime.ActivityDispatcher
	reward     stockruntime.ActivityRewardDispatcher
	dispatcher stockruntime.WaveE11EDispatcher
}

func waveE11EServices(t *testing.T, p *pg.Pool) waveE11EFixture {
	t.Helper()
	content := contentstore.Store{Queryer: p}
	entitlements := extensionEntitlements(p)
	costs := appi5.MaterialCostDebiter{Store: i5store.Store{Queryer: p}, Content: content}
	star := &appwavee11e.StarTreasure{
		ActivityID: d.ActivityStarTreasureID, Claims: eventstore.Store{}, Records: eventstore.Store{},
		Rewards: eventstore.ContentCatalogue{}, Profiles: i4store.PlayerDirectoryReader{},
		Events: eventstore.Store{}, Clock: pg.AuthoritativeTime{Queryer: p}, Reads: tx.Runner{DB: p},
		Costs: costs, Entitlements: entitlements,
	}
	stick := &appwavee11e.StickBless{
		ActivityID: d.ActivityStickBlessID, Claims: eventstore.Store{}, Ranks: eventstore.Store{},
		Rewards: eventstore.ContentCatalogue{}, Profiles: i4store.PlayerDirectoryReader{},
		Events: eventstore.Store{}, Clock: pg.AuthoritativeTime{Queryer: p}, Reads: tx.Runner{DB: p},
		Costs: costs, Mail: appi5.SettlementMail{Store: i5store.Store{Queryer: p}}, Entitlements: entitlements,
	}
	modules, err := appevents.NewModules(appwavee11e.StarModule(star), appwavee11e.StickModule(stick))
	if err != nil {
		t.Fatal(err)
	}
	mutations := appevents.MutationRunner{
		Timed:  appgen.TimedRunner{Binder: appgen.Binder{Time: pg.AuthoritativeTime{Queryer: p}}, Runner: tx.Runner{DB: p}},
		Events: eventstore.Store{}, Fence: i5store.Store{Queryer: p}, Players: i4store.PlayerRootLocker{},
		Receipts: kernelstore.Store{}, ReceiptRead: kernelstore.Reader{Queryer: p}, Modules: modules,
	}
	star.Mutations = &mutations
	stick.Mutations = &mutations
	claims := appevents.ClaimService{
		Runner: tx.Runner{DB: p}, Store: eventstore.Store{}, Fence: i5store.Store{Queryer: p},
		Players: i4store.PlayerRootLocker{}, Levels: i4store.PlayerDirectoryReader{},
		Content: content, Modules: modules, Mutations: mutations, ChoiceGrant: entitlements.Grant,
	}
	registrations := appevents.ActivityRegistrations(eventstore.Store{}, p, nil, modules, waveE11EActivityIDs)
	registry, err := activitydirectory.NewRegistry(registrations, nil)
	if err != nil {
		t.Fatal(err)
	}
	runtime := activitydirectory.Runtime{Directory: activitydirectory.Directory{Registry: registry}, Time: pg.AuthoritativeTime{Queryer: p}}
	return waveE11EFixture{
		modules:    modules,
		stick:      stick,
		activity:   stockruntime.ActivityDispatcher{Service: runtime, Reads: tx.Runner{DB: p}, Levels: i4store.PlayerDirectoryReader{}},
		reward:     stockruntime.ActivityRewardDispatcher{Service: claims},
		dispatcher: stockruntime.WaveE11EDispatcher{Star: star, Stick: stick},
	}
}

func (f waveE11EFixture) forActor(a identity.ActorContext) waveE11EFixture {
	authority := playtestAuthority{a}
	f.activity.Authority = authority
	f.reward.Authority = authority
	f.dispatcher.Authority = authority
	return f
}

func waveE11EDispatch(t *testing.T, f waveE11EFixture, a identity.ActorContext, mid uint16, params map[string]any, op operation.Context) map[string]any {
	t.Helper()
	return waveE1BReply(t, f.dispatcher.Dispatch(ctx, playtestRequestOp(a, mid, params, op)))
}

func waveE11EReward(t *testing.T, f waveE11EFixture, a identity.ActorContext, op operation.Context, params map[string]any) map[string]any {
	t.Helper()
	return waveE1BReply(t, f.reward.Dispatch(ctx, playtestRequestOp(a, 231, params, op)))
}

func waveE11EDetails(t *testing.T, f waveE11EFixture, a identity.ActorContext, activityID int64) map[string]any {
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

func waveE11EList(t *testing.T, value any) []any {
	t.Helper()
	switch list := value.(type) {
	case []any:
		return list
	case []int64:
		out := make([]any, len(list))
		for index, entry := range list {
			out[index] = entry
		}
		return out
	default:
		t.Fatalf("list = %#v", value)
		return nil
	}
}

func waveE11EProfile(t *testing.T, p *pg.Pool, playerID identity.PlayerID, name string) {
	t.Helper()
	exec(t, p, "INSERT INTO player_directory_profiles(player_id,name,lev,avatar_id,avatar_frame_id,vip,conquer_lev,state_version,created_at,updated_at)VALUES($1,$2,1,110001001,0,0,0,1,clock_timestamp(),clock_timestamp()) ON CONFLICT(player_id) DO UPDATE SET name=excluded.name,state_version=player_directory_profiles.state_version+1,updated_at=clock_timestamp()", int64(playerID), name)
}

// TestEventWaveE11ENative deploys 1070 Star Treasure Hunt and 1138 Stick Bless
// through the operator commands production uses, then drives their ten MIDs and
// both MID 231 arms: the crystal shop and the tool dig, the floor advance and
// restart, the record and rank projections, the pasted and banned board, the
// paste-item buy, the reset, the same-operation replay and the insufficient
// balance rollback.
func TestEventWaveE11ENative(t *testing.T) {
	p := pool(t)
	revision := installed(t, p)
	for _, activityID := range waveE11EActivityIDs {
		extensionReset(t, p, activityID)
	}
	a := bornActor(t, p)
	waveE11EProfile(t, p, a.PlayerID, "E11E")
	f := waveE11EServices(t, p).forActor(a)
	start := time.Now().UTC().Add(-time.Hour)
	waveE8D1DeployAndSchedule(t, p, f.modules, d.ActivityStarTreasureID, "7d", start)
	waveE8D1DeployAndSchedule(t, p, f.modules, d.ActivityStickBlessID, "7d", start)
	starOccurrence := waveE10HOccurrence(t, p, d.ActivityStarTreasureID)
	stickOccurrence := waveE10HOccurrence(t, p, d.ActivityStickBlessID)

	// A fresh 1070 board is thirty hidden cells on floor one with the three
	// floor-one special flags unset.
	initial := waveE11EDetails(t, f, a, d.ActivityStarTreasureID)
	if shadow := waveE11EList(t, initial["shadow_map"]); len(shadow) != int(d.StarTreasureCells) {
		t.Fatalf("1070 initial shadow_map = %#v", initial["shadow_map"])
	}
	if waveE10CNumber(t, initial["current_floor"]) != 1 || waveE10CNumber(t, initial["max_floor"]) != 1 ||
		len(waveE11EList(t, initial["award_status"])) != 3 {
		t.Fatalf("1070 initial details = %#v", initial)
	}

	// The shop sells ten Magnifiers for 400 crystal through MID 1298.
	grantGenuine(t, p, a, revision, "e11e crystal", []grant.Line{{Kind: grant.ScalarCurrency, ResourceKey: "crystal", Amount: 4000}})
	crystal := scalarBalance(t, p, a.PlayerID, "crystal")
	bought := waveE11EDispatch(t, f, a, stockruntime.StarTreasureBuyMID, map[string]any{"id": int64(1)}, op())
	if awards := waveE1BAwards(t, bought["awards"]); len(awards) != 1 ||
		waveE10CNumber(t, awards[0]["table_id"]) != 50001155 || waveE10CNumber(t, awards[0]["item_num"]) != 10 {
		t.Fatalf("1298 awards = %#v", bought["awards"])
	}
	if got := waveE10HItem(t, p, int64(a.PlayerID), 50001155); got != 10 {
		t.Fatalf("magnifiers after buy = %d, want 10", got)
	}
	if got := scalarBalance(t, p, a.PlayerID, "crystal"); got != crystal-400 {
		t.Fatalf("crystal after buy = %d, want %d", got, crystal-400)
	}

	// MID 231 digs cell eight with one Magnifier: the cell is revealed, the tool
	// leaves the stack, and the exact replay answers the same board.
	digOp := op()
	dug := waveE11EReward(t, f, a, digOp, map[string]any{"activity_id": d.ActivityStarTreasureID, "award_id": int64(1), "sub_award_id": int64(8)})
	if violations := (replyconformance.Checker{}).Check(231, dug); len(violations) != 0 {
		t.Fatalf("MID 231 dig reply conformance: %v", violations)
	}
	shadow := waveE11EList(t, dug["shadow_map"])
	if len(shadow) != int(d.StarTreasureCells) || waveE10CNumber(t, shadow[7]) == 0 {
		t.Fatalf("1070 dig shadow_map = %#v", dug["shadow_map"])
	}
	if len(waveE11EList(t, dug["award_status"])) != 3 {
		t.Fatalf("1070 dig award_status = %#v", dug["award_status"])
	}
	if got := waveE10HItem(t, p, int64(a.PlayerID), 50001155); got != 9 {
		t.Fatalf("magnifiers after dig = %d, want 9", got)
	}
	replay := waveE11EReward(t, f, a, digOp, map[string]any{"activity_id": d.ActivityStarTreasureID, "award_id": int64(1), "sub_award_id": int64(8)})
	if !sameWaveE10HReply(t, dug, replay) {
		t.Fatalf("1070 dig replay = %#v, want the first reply", replay)
	}
	if got := waveE10HItem(t, p, int64(a.PlayerID), 50001155); got != 9 {
		t.Fatalf("magnifiers after dig replay = %d, want 9", got)
	}
	if again := f.reward.Dispatch(ctx, playtestRequestOp(a, 231, map[string]any{"activity_id": d.ActivityStarTreasureID, "award_id": int64(1), "sub_award_id": int64(8)}, op())); again.HTTPStatus == http.StatusOK {
		t.Fatalf("digging a revealed cell = %#v, want a refusal", again.Body)
	}

	// A player without crystal or tools is refused by both arms and leaves no
	// debit or claim row behind.
	b := bornActor(t, p)
	waveE11EProfile(t, p, b.PlayerID, "E11E-B")
	bFixture := f.forActor(b)
	exec(t, p, "INSERT INTO player_currency_balances(player_id,resource_key,amount,updated_at)VALUES($1,'crystal',0,clock_timestamp()) ON CONFLICT(player_id,resource_key) DO UPDATE SET amount=0,state_version=player_currency_balances.state_version+1,updated_at=clock_timestamp()", int64(b.PlayerID))
	if refusedBuy := bFixture.dispatcher.Dispatch(ctx, playtestRequestOp(b, stockruntime.StarTreasureBuyMID, map[string]any{"id": int64(1)}, op())); refusedBuy.HTTPStatus == http.StatusOK {
		t.Fatalf("1298 without crystal = %#v, want a refusal", refusedBuy.Body)
	}
	if refusedDig := bFixture.reward.Dispatch(ctx, playtestRequestOp(b, 231, map[string]any{"activity_id": d.ActivityStarTreasureID, "award_id": int64(1), "sub_award_id": int64(8)}, op())); refusedDig.HTTPStatus == http.StatusOK {
		t.Fatalf("231 without a tool = %#v, want a refusal", refusedDig.Body)
	}
	if got := waveE10HClaimCount(t, p, int64(b.PlayerID), starOccurrence, "state"); got != 0 {
		t.Fatalf("B 1070 state rows after refusals = %d, want 0", got)
	}
	if got := waveE10HItem(t, p, int64(b.PlayerID), 50001155); got != 0 {
		t.Fatalf("B magnifiers after refusals = %d, want 0", got)
	}

	// The exit cell advances one floor and keeps the historical maximum; the
	// restart returns to floor one and keeps the maximum.
	exec(t, p, "INSERT INTO player_event_claims(player_id,occurrence_id,tier,period,choice,claimed_at,grant_receipt,award_body,payload_version)VALUES($1,$2,1,'state',1,clock_timestamp(),'e11e-seed-state',$3::jsonb,1) ON CONFLICT(player_id,occurrence_id,tier,period) DO UPDATE SET award_body=excluded.award_body",
		int64(a.PlayerID), starOccurrence, `{"current_floor":3,"max_floor":3,"shadow_map":[0,0,0,0,-1,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0],"award_status":[0,0,0],"pity":0,"record_tier":0,"dig_tier":9}`)
	advanced := waveE11EDispatch(t, f, a, stockruntime.StarTreasureNextMID, map[string]any{"location": int64(5)}, op())
	if waveE10CNumber(t, advanced["current_floor"]) != 4 || waveE10CNumber(t, advanced["max_floor"]) != 4 {
		t.Fatalf("1297 floors = %#v", advanced)
	}
	if shadow := waveE11EList(t, advanced["shadow_map"]); len(shadow) != int(d.StarTreasureCells) || waveE10CNumber(t, shadow[4]) != 0 {
		t.Fatalf("1297 shadow_map = %#v", advanced["shadow_map"])
	}
	restarted := waveE11EDispatch(t, f, a, stockruntime.StarTreasureRestartMID, map[string]any{}, op())
	if waveE10CNumber(t, restarted["current_floor"]) != 1 || waveE10CNumber(t, restarted["max_floor"]) != 4 {
		t.Fatalf("1299 floors = %#v", restarted)
	}

	// The record window reads the stored find rows of every player.
	exec(t, p, "INSERT INTO player_event_claims(player_id,occurrence_id,tier,period,choice,claimed_at,grant_receipt,award_body,payload_version)VALUES($1,$2,7,'record',2,clock_timestamp(),'e11e-record-a',$3::jsonb,1)",
		int64(a.PlayerID), starOccurrence, `{"floor":2,"show_log":true,"awards":[{"table_id":50001012,"item_num":1}]}`)
	exec(t, p, "INSERT INTO player_event_claims(player_id,occurrence_id,tier,period,choice,claimed_at,grant_receipt,award_body,payload_version)VALUES($1,$2,8,'record',3,clock_timestamp(),'e11e-record-b',$3::jsonb,1)",
		int64(b.PlayerID), starOccurrence, `{"floor":2,"show_log":true,"awards":[{"table_id":50001015,"item_num":2}]}`)
	record := waveE11EDispatch(t, f, a, stockruntime.StarTreasureRecordMID, map[string]any{}, op())
	if violations := (replyconformance.Checker{}).Check(1300, record); len(violations) != 0 {
		t.Fatalf("MID 1300 reply conformance: %v", violations)
	}
	selfRecord := waveE11EList(t, record["self_record"])
	wantSelf := 1
	if len(waveE1BAwards(t, dug["awards"])) > 0 {
		wantSelf = 2
	}
	if len(selfRecord) != wantSelf {
		t.Fatalf("1300 self_record = %#v (want %d rows)", record["self_record"], wantSelf)
	}
	// The dig wrote the floor-one find and the seeded row carries floor two.
	var seeded map[string]any
	for _, entry := range selfRecord {
		row, _ := entry.(map[string]any)
		if waveE10CNumber(t, row["floor"]) == 2 {
			seeded = row
		}
		if len(waveE1BAwards(t, row["awards"])) == 0 {
			t.Fatalf("1300 self row without awards = %#v", row)
		}
	}
	if seeded == nil {
		t.Fatalf("1300 self_record = %#v, want the floor-two row", selfRecord)
	}
	seededAwards := waveE1BAwards(t, seeded["awards"])
	if len(seededAwards) != 1 || waveE10CNumber(t, seededAwards[0]["table_id"]) != 50001012 ||
		waveE10CNumber(t, seededAwards[0]["item_num"]) != 1 {
		t.Fatalf("1300 seeded row = %#v", seeded)
	}
	worldRecord := waveE11EList(t, record["world_record"])
	if len(worldRecord) != 2 {
		t.Fatalf("1300 world_record = %#v", record["world_record"])
	}
	names := map[string]bool{}
	for _, entry := range worldRecord {
		row, _ := entry.(map[string]any)
		playerInfo, _ := row["player_info"].(map[string]any)
		names[playerInfo["player_name"].(string)] = true
		if len(waveE1BAwards(t, row["awards"])) != 1 {
			t.Fatalf("1300 world awards = %#v", row["awards"])
		}
	}
	if !names["E11E"] || !names["E11E-B"] {
		t.Fatalf("1300 world names = %v", names)
	}

	// 1138 starts with an untouched hundred-cell board and no points.
	stickInitial := waveE11EDetails(t, f, a, d.ActivityStickBlessID)
	baseInfo, _ := stickInitial["base_info"].(map[string]any)
	if waveE10CNumber(t, baseInfo["point"]) != 0 || waveE10CNumber(t, baseInfo["score"]) != 0 ||
		waveE10CNumber(t, baseInfo["forbit_num"]) != 0 {
		t.Fatalf("1138 initial base_info = %#v", baseInfo)
	}
	if stickers := waveE11EList(t, stickInitial["sticker_list"]); len(stickers) != int(d.StickCells) {
		t.Fatalf("1138 initial sticker_list = %#v", stickInitial["sticker_list"])
	}
	buyTimes, _ := stickInitial["buy_times"].(map[string]any)
	if len(buyTimes) != len(d.StickerShops) {
		t.Fatalf("1138 initial buy_times = %#v", stickInitial["buy_times"])
	}

	// Five sticks paste five distinct cells, earn five points, one ban talisman
	// and their item gifts, and the exact replay grants nothing twice.
	grantGenuine(t, p, a, revision, "e11e sticks", []grant.Line{{Kind: grant.StackItem, ItemID: d.StickItemID, Amount: 10}})
	wordOp := op()
	word := waveE11EDispatch(t, f, a, stockruntime.StickBlessWordMID, map[string]any{"times": int64(5)}, wordOp)
	if violations := (replyconformance.Checker{}).Check(2545, word); len(violations) != 0 {
		t.Fatalf("MID 2545 reply conformance: %v", violations)
	}
	if awards := waveE1BAwards(t, word["awards"]); len(awards) != 5 {
		t.Fatalf("2545 awards = %#v", word["awards"])
	}
	picked := waveE11EList(t, word["sticker_idx"])
	if len(picked) != 5 {
		t.Fatalf("2545 sticker_idx = %#v", word["sticker_idx"])
	}
	wordBase, _ := word["base_info"].(map[string]any)
	if waveE10CNumber(t, wordBase["fu_count"]) != 0 || waveE10CNumber(t, wordBase["forbit_num"]) != 1 ||
		waveE10CNumber(t, wordBase["point"]) != 5 || waveE10CNumber(t, wordBase["score"]) != 5 {
		t.Fatalf("1138 word base_info = %#v", wordBase)
	}
	if got := waveE10HItem(t, p, int64(a.PlayerID), d.StickItemID); got != 5 {
		t.Fatalf("stick items after word = %d, want 5", got)
	}
	if replay := waveE11EDispatch(t, f, a, stockruntime.StickBlessWordMID, map[string]any{"times": int64(5)}, wordOp); !sameWaveE10HReply(t, word, replay) {
		t.Fatalf("word replay = %#v, want the first reply", replay)
	}
	if got := waveE10HItem(t, p, int64(a.PlayerID), d.StickItemID); got != 5 {
		t.Fatalf("stick items after word replay = %d, want 5", got)
	}
	if refused := f.dispatcher.Dispatch(ctx, playtestRequestOp(a, stockruntime.StickBlessWordMID, map[string]any{"times": int64(10)}, op())); refused.HTTPStatus == http.StatusOK {
		t.Fatalf("word ten with five items = %#v, want a refusal", refused.Body)
	}
	if got := waveE10HItem(t, p, int64(a.PlayerID), d.StickItemID); got != 5 {
		t.Fatalf("stick items after refused word = %d, want 5", got)
	}

	// The first reset of the game day is free, clears the evade chance and hands
	// back a fresh board; a ban then has no talisman left.
	pickedSet := map[int64]bool{}
	for _, id := range picked {
		pickedSet[waveE10CNumber(t, id)] = true
	}
	banned := int64(0)
	for id := int64(1); id <= d.StickCells; id++ {
		if !pickedSet[id] {
			banned = id
			break
		}
	}
	crystalBeforeReset := scalarBalance(t, p, a.PlayerID, "crystal")
	freeReset := waveE11EDispatch(t, f, a, stockruntime.StickBlessResetMID, map[string]any{}, op())
	freeBase, _ := freeReset["base_info"].(map[string]any)
	if waveE10CNumber(t, freeBase["free_times"]) != 0 || waveE10CNumber(t, freeBase["forbit_num"]) != 0 ||
		waveE10CNumber(t, freeBase["score"]) != 5 {
		t.Fatalf("2547 free reset base_info = %#v", freeBase)
	}
	if stickers := waveE11EList(t, freeReset["sticker_list"]); len(stickers) != int(d.StickCells) {
		t.Fatalf("2547 sticker_list = %#v", freeReset["sticker_list"])
	}
	for _, entry := range waveE11EList(t, freeReset["sticker_list"]) {
		row, _ := entry.(map[string]any)
		if waveE10CNumber(t, row["status"]) != 0 {
			t.Fatalf("2547 reset left a cell set: %#v", row)
		}
	}
	if got := scalarBalance(t, p, a.PlayerID, "crystal"); got != crystalBeforeReset {
		t.Fatalf("crystal after the free reset = %d, want %d", got, crystalBeforeReset)
	}
	if refused := f.dispatcher.Dispatch(ctx, playtestRequestOp(a, stockruntime.StickBlessBanMID, map[string]any{"idx": banned}, op())); refused.HTTPStatus == http.StatusOK {
		t.Fatalf("ban after the reset cleared the talisman = %#v, want a refusal", refused.Body)
	}

	// Five more sticks on the fresh board earn a second talisman and five more
	// points, and the ban now succeeds.
	word = waveE11EDispatch(t, f, a, stockruntime.StickBlessWordMID, map[string]any{"times": int64(5)}, op())
	wordBase, _ = word["base_info"].(map[string]any)
	if waveE10CNumber(t, wordBase["forbit_num"]) != 1 || waveE10CNumber(t, wordBase["score"]) != 10 {
		t.Fatalf("1138 second word base_info = %#v", wordBase)
	}
	picked = waveE11EList(t, word["sticker_idx"])
	pickedSet = map[int64]bool{}
	for _, id := range picked {
		pickedSet[waveE10CNumber(t, id)] = true
	}
	banned = 0
	for id := int64(1); id <= d.StickCells; id++ {
		if !pickedSet[id] {
			banned = id
			break
		}
	}
	banReply := waveE11EDispatch(t, f, a, stockruntime.StickBlessBanMID, map[string]any{"idx": banned}, op())
	banBase, _ := banReply["base_info"].(map[string]any)
	if waveE10CNumber(t, banBase["forbit_num"]) != 0 {
		t.Fatalf("2546 base_info = %#v", banBase)
	}
	if refused := f.dispatcher.Dispatch(ctx, playtestRequestOp(a, stockruntime.StickBlessBanMID, map[string]any{"idx": int64(banned + 1)}, op())); refused.HTTPStatus == http.StatusOK {
		t.Fatalf("ban without a talisman = %#v, want a refusal", refused.Body)
	}

	// The shop sells five paste items for 950 crystal; the second reset of the
	// day then charges its 200 crystal.
	beforeBuy := scalarBalance(t, p, a.PlayerID, "crystal")
	boughtSticks := waveE11EDispatch(t, f, a, stockruntime.StickBlessBuyMID, map[string]any{}, op())
	if awards := waveE1BAwards(t, boughtSticks["awards"]); len(awards) != 1 ||
		waveE10CNumber(t, awards[0]["table_id"]) != d.StickItemID || waveE10CNumber(t, awards[0]["item_num"]) != 5 {
		t.Fatalf("2542 awards = %#v", boughtSticks["awards"])
	}
	if got := waveE10HItem(t, p, int64(a.PlayerID), d.StickItemID); got != 5 {
		t.Fatalf("stick items after buy = %d, want 5", got)
	}
	if got := scalarBalance(t, p, a.PlayerID, "crystal"); got != beforeBuy-d.StickBuyCost {
		t.Fatalf("crystal after stick buy = %d, want %d", got, beforeBuy-d.StickBuyCost)
	}
	paidReset := waveE11EDispatch(t, f, a, stockruntime.StickBlessResetMID, map[string]any{}, op())
	if stickers := waveE11EList(t, paidReset["sticker_list"]); len(stickers) != int(d.StickCells) {
		t.Fatalf("2547 paid sticker_list = %#v", paidReset["sticker_list"])
	}
	if got := scalarBalance(t, p, a.PlayerID, "crystal"); got != beforeBuy-d.StickBuyCost-d.StickResetCost {
		t.Fatalf("crystal after paid reset = %d, want %d", got, beforeBuy-d.StickBuyCost-d.StickResetCost)
	}

	// The rank board lists the ten points, and an equal score ties by player id
	// ascending exactly as the client list order.
	exec(t, p, "INSERT INTO player_event_claims(player_id,occurrence_id,tier,period,choice,claimed_at,grant_receipt,award_body,payload_version)VALUES($1,$2,11,'rank',1,clock_timestamp(),'e11e-rank-b','{}'::jsonb,1) ON CONFLICT(player_id,occurrence_id,tier,period) DO NOTHING",
		int64(b.PlayerID), stickOccurrence)
	rank := waveE11EDispatch(t, f, a, stockruntime.StickBlessRankMID, map[string]any{}, op())
	if violations := (replyconformance.Checker{}).Check(2553, rank); len(violations) != 0 {
		t.Fatalf("MID 2553 reply conformance: %v", violations)
	}
	rankList := waveE11EList(t, rank["rank_list"])
	if len(rankList) != 2 {
		t.Fatalf("2553 rank_list = %#v", rank["rank_list"])
	}
	firstRank, _ := rankList[0].(map[string]any)
	secondRank, _ := rankList[1].(map[string]any)
	firstPlayer, _ := firstRank["player_id"].(map[string]any)
	secondPlayer, _ := secondRank["player_id"].(map[string]any)
	if waveE10CNumber(t, firstRank["point"]) != 10 || waveE10CNumber(t, secondRank["point"]) != 10 {
		t.Fatalf("2553 rank points = %#v", rankList)
	}
	if waveE10CNumber(t, firstPlayer["player_id"]) != int64(a.PlayerID) || waveE10CNumber(t, secondPlayer["player_id"]) != int64(b.PlayerID) {
		t.Fatalf("2553 tie order = %#v then %#v, want %d then %d", firstPlayer, secondPlayer, a.PlayerID, b.PlayerID)
	}
	myRank, _ := rank["my_rank"].(map[string]any)
	if waveE10CNumber(t, myRank["rank"]) != 0 || waveE10CNumber(t, myRank["point"]) != 10 {
		t.Fatalf("2553 my_rank = %#v", myRank)
	}

	// Ranked settlement mails activity_sticker_rank.lua rewards (ranks 1..3 ->
	// 50035018 x1 + 50005165 x1) and is idempotent on rerun.
	occ := domainevents.Occurrence{ID: stickOccurrence, ActivityID: d.ActivityStickBlessID, LogicalServerID: int64(a.LogicalServerID)}
	settleAt := time.Now().UTC()
	page, err := f.stick.RankedPageTx(ctx, p, occ, 0, 50)
	if err != nil {
		t.Fatalf("stick RankedPageTx: %v", err)
	}
	if len(page) != 2 || page[0].PlayerID != a.PlayerID || page[0].Rank != 1 || page[1].PlayerID != b.PlayerID || page[1].Rank != 2 {
		t.Fatalf("stick RankedPageTx = %+v, want [a#1, b#2]", page)
	}
	for _, entry := range page {
		for pass := 0; pass < 2; pass++ {
			tTx, err := p.Begin(ctx, tx.Options{})
			if err != nil {
				t.Fatal(err)
			}
			if err := f.stick.SettleRankedRecipientTx(ctx, tTx, occ, entry, settleAt); err != nil {
				_ = tTx.Rollback(ctx)
				t.Fatalf("stick SettleRankedRecipientTx rank=%d pass=%d: %v", entry.Rank, pass, err)
			}
			if err := tTx.Commit(ctx); err != nil {
				t.Fatal(err)
			}
		}
	}
	var mailCount int
	if err := p.QueryRow(ctx, "SELECT count(*) FROM mail_records WHERE recipient_player_id=$1 AND source_kind=$2", int64(a.PlayerID), appevents.RankedSettlementMailSourceKind).Scan(&mailCount); err != nil {
		t.Fatal(err)
	}
	if mailCount != 1 {
		t.Fatalf("rank settlement mail count for player A = %d, want 1", mailCount)
	}
}
