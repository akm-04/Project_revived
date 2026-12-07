//go:build postgres

package playerdisplay_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
	"time"

	pg "gxb.local/backend/v2/internal/adapters/postgres"
	"gxb.local/backend/v2/internal/adapters/postgres/commerceprivilegestore"
	"gxb.local/backend/v2/internal/adapters/postgres/eventstore"
	"gxb.local/backend/v2/internal/adapters/postgres/i4store"
	"gxb.local/backend/v2/internal/adapters/postgres/i5store"
	"gxb.local/backend/v2/internal/adapters/postgres/kernelstore"
	"gxb.local/backend/v2/internal/adapters/stockruntime"
	"gxb.local/backend/v2/internal/application/activitydirectory"
	appevents "gxb.local/backend/v2/internal/application/events"
	appwavee11g "gxb.local/backend/v2/internal/application/events/wavee11g"
	appgen "gxb.local/backend/v2/internal/application/generation"
	d "gxb.local/backend/v2/internal/domain/events/wavee11g"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/tx"
	"gxb.local/backend/v2/internal/protocol/httpedge"
	"gxb.local/backend/v2/internal/protocol/replyconformance"
)

var waveE11GActivityIDs = []int64{d.ActivityRedEnvelopeID, d.ActivitySakuraPacketID}

type waveE11GFixture struct {
	modules  appevents.Modules
	red      *appwavee11g.Child
	sakura   *appwavee11g.Child
	activity stockruntime.ActivityDispatcher
	write    stockruntime.WaveE11GWriteDispatcher
	read     stockruntime.WaveE11GReadDispatcher
	rank     stockruntime.WaveE11GRankDispatcher
}

func waveE11GServices(t *testing.T, p *pg.Pool) waveE11GFixture {
	t.Helper()
	child := func(activityID int64) *appwavee11g.Child {
		return &appwavee11g.Child{
			ActivityID: activityID, Claims: eventstore.Store{}, Facts: eventstore.Store{},
			Directory: i4store.PlayerDirectoryReader{}, Occurrences: eventstore.Store{},
			Charges:      commerceprivilegestore.Store{},
			Clock:        pg.AuthoritativeTime{Queryer: p},
			Reads:        tx.Runner{DB: p},
			Entitlements: extensionEntitlements(p),
		}
	}
	red := child(d.ActivityRedEnvelopeID)
	sakura := child(d.ActivitySakuraPacketID)
	modules, err := appevents.NewModules(appwavee11g.Module(red), appwavee11g.Module(sakura))
	if err != nil {
		t.Fatal(err)
	}
	mutations := appevents.MutationRunner{
		Timed:  appgen.TimedRunner{Binder: appgen.Binder{Time: pg.AuthoritativeTime{Queryer: p}}, Runner: tx.Runner{DB: p}},
		Events: eventstore.Store{}, Fence: i5store.Store{Queryer: p}, Players: i4store.PlayerRootLocker{},
		Receipts: kernelstore.Store{}, ReceiptRead: kernelstore.Reader{Queryer: p}, Modules: modules,
	}
	red.Mutations = &mutations
	sakura.Mutations = &mutations
	registrations := appevents.ActivityRegistrations(eventstore.Store{}, p, nil, modules, waveE11GActivityIDs)
	registry, err := activitydirectory.NewRegistry(registrations, nil)
	if err != nil {
		t.Fatal(err)
	}
	runtime := activitydirectory.Runtime{Directory: activitydirectory.Directory{Registry: registry}, Time: pg.AuthoritativeTime{Queryer: p}}
	return waveE11GFixture{
		modules:  modules,
		red:      red,
		sakura:   sakura,
		activity: stockruntime.ActivityDispatcher{Service: runtime, Reads: tx.Runner{DB: p}, Levels: i4store.PlayerDirectoryReader{}},
		write:    stockruntime.WaveE11GWriteDispatcher{Red: red, Sakura: sakura},
		read:     stockruntime.WaveE11GReadDispatcher{Red: red, Sakura: sakura},
		rank:     stockruntime.WaveE11GRankDispatcher{Service: red},
	}
}

func (f waveE11GFixture) forActor(a identity.ActorContext) waveE11GFixture {
	authority := playtestAuthority{a}
	f.activity.Authority = authority
	f.write.Authority = authority
	f.read.Authority = authority
	f.rank.Authority = authority
	return f
}

func waveE11GReply(t *testing.T, response httpedge.Response, mid uint16) map[string]any {
	t.Helper()
	body := waveE1BReply(t, response)
	replyconformance.Check(t, mid, body)
	return body
}

func waveE11GSeedStock(t *testing.T, p *pg.Pool, playerID, activityID, tier, amount int64, at time.Time) {
	t.Helper()
	exec(t, p, `INSERT INTO event_player_facts(player_id,fact_key,kind,source_domain,source_business_key,delta,value,occurred_at)
		VALUES($1,$2,$3,'fixture',$4,$5,$5,$6)`,
		playerID, fmt.Sprintf("fixture:e11g:%d:%d:%d", activityID, tier, at.UnixNano()),
		d.StockKind(activityID, tier), fmt.Sprintf("fixture-e11g:%d:%d", activityID, tier), amount, at)
}

func waveE11GStock(t *testing.T, p *pg.Pool, playerID, activityID, tier int64) int64 {
	t.Helper()
	var total int64
	if err := p.Raw().QueryRow(ctx, `SELECT COALESCE(SUM(delta),0) FROM event_player_facts WHERE player_id=$1 AND kind=$2`,
		playerID, d.StockKind(activityID, tier)).Scan(&total); err != nil {
		t.Fatal(err)
	}
	return total
}

func waveE11GProfile(t *testing.T, p *pg.Pool, playerID identity.PlayerID, name string) {
	t.Helper()
	exec(t, p, `INSERT INTO player_directory_profiles(player_id,name,lev,avatar_id,avatar_frame_id,vip,conquer_lev,state_version,created_at,updated_at)
		VALUES($1,$2,1,110001001,0,0,0,1,clock_timestamp(),clock_timestamp())
		ON CONFLICT(player_id) DO UPDATE SET name=excluded.name,state_version=player_directory_profiles.state_version+1,updated_at=clock_timestamp()`,
		int64(playerID), name)
}

func waveE11GArray(t *testing.T, body map[string]any, key string) []any {
	t.Helper()
	rows, ok := body[key].([]any)
	if !ok {
		t.Fatalf("%s = %#v", key, body[key])
	}
	return rows
}

func waveE11GObject(t *testing.T, body map[string]any, key string) map[string]any {
	t.Helper()
	row, ok := body[key].(map[string]any)
	if !ok {
		t.Fatalf("%s = %#v", key, body[key])
	}
	return row
}

func waveE11GHasAward(t *testing.T, body map[string]any) bool {
	t.Helper()
	_, ok := body["award_money"]
	return ok
}

// waveE11GGrabAwards checks the crystal share award and, when the configured
// sticker roll drops, its one-sticker award. The roll is entropy-driven, so the
// sticker row is optional; the crystal row never is.
func waveE11GGrabAwards(t *testing.T, awards []map[string]any, money int64) {
	t.Helper()
	if len(awards) < 1 || len(awards) > 2 {
		t.Fatalf("grab awards = %#v", awards)
	}
	if waveE10CNumber(t, awards[0]["table_id"]) != int64(-1) || waveE10CNumber(t, awards[0]["item_num"]) != money {
		t.Fatalf("grab crystal award = %#v", awards[0])
	}
	if len(awards) == 2 && (waveE10CNumber(t, awards[1]["table_id"]) != d.StickerItemID || waveE10CNumber(t, awards[1]["item_num"]) != 1) {
		t.Fatalf("grab sticker award = %#v", awards[1])
	}
}

// TestEventWaveE11GNative deploys and schedules 1036 New Year Red Envelope and
// 1051 Sakura Lucky Packet through the operator commands production uses, then
// drives MIDs 235/236/237/238/249/250/251/252/1795 and MID 229. It proves the
// packet id, the deterministic share and its crystal grant, the one-grab rule,
// the insufficient-stock rollback, both read windows, the grab log and the
// 1795 board, and an exact replay of every mutation.
func TestEventWaveE11GNative(t *testing.T) {
	p := pool(t)
	installed(t, p)
	for _, activityID := range waveE11GActivityIDs {
		extensionReset(t, p, activityID)
	}
	a := bornActor(t, p)
	b := bornActor(t, p)
	waveE11GProfile(t, p, a.PlayerID, "E11G-A")
	waveE11GProfile(t, p, b.PlayerID, "E11G-B")
	f := waveE11GServices(t, p)
	start := time.Now().UTC().Add(-time.Hour)
	waveE8D1DeployAndSchedule(t, p, f.modules, d.ActivityRedEnvelopeID, "7d", start)
	waveE8D1DeployAndSchedule(t, p, f.modules, d.ActivitySakuraPacketID, "7d", start)
	redOccurrence := waveE1BOccurrence(t, p, a.LogicalServerID, d.ActivityRedEnvelopeID)
	sakuraOccurrence := waveE1BOccurrence(t, p, a.LogicalServerID, d.ActivitySakuraPacketID)
	seededAt := time.Now().UTC().Add(-time.Minute)
	waveE11GSeedStock(t, p, int64(a.PlayerID), d.ActivityRedEnvelopeID, 4, 3, seededAt)
	waveE11GSeedStock(t, p, int64(a.PlayerID), d.ActivitySakuraPacketID, 1, 2, seededAt)
	fa := f.forActor(a)
	fb := f.forActor(b)

	// A sends one tier-4 red envelope. The packet pays 800 crystal over 15
	// slots, so the first grab takes 54; A's stock drops by the one envelope.
	sendOp := op()
	sent := waveE11GReply(t, fa.write.Dispatch(ctx, playtestRequestOp(a, stockruntime.SendRedEnvelopeMID,
		map[string]any{"id": int64(4), "num": int64(1), "content": "happy new year"}, sendOp)), stockruntime.SendRedEnvelopeMID)
	packetID := waveE10CNumber(t, sent["packet_id"])
	if want := d.PacketID(int64(a.PlayerID), 1); packetID != want {
		t.Fatalf("red packet id = %d, want %d", packetID, want)
	}
	if stock := waveE11GStock(t, p, int64(a.PlayerID), d.ActivityRedEnvelopeID, 4); stock != 2 {
		t.Fatalf("red stock after send = %d, want 2", stock)
	}
	if claims := waveE10HClaimCount(t, p, int64(a.PlayerID), redOccurrence, d.PacketPeriod); claims != 1 {
		t.Fatalf("red packet rows after send = %d, want 1", claims)
	}
	// reward_sticker of the tier (30 for tier 4) is granted for the sent
	// envelope (activity_redpackets.lua:8-49; RED_ENVELOPE_RULE_TEXT notice 3).
	if sticker := waveE10HItem(t, p, int64(a.PlayerID), d.StickerItemID); sticker != 30 {
		t.Fatalf("red send sticker = %d, want 30", sticker)
	}
	if awards := waveE1BAwards(t, sent["awards"]); len(awards) != 1 || waveE10CNumber(t, awards[0]["table_id"]) != d.StickerItemID || waveE10CNumber(t, awards[0]["item_num"]) != 30 {
		t.Fatalf("red send awards = %#v", sent["awards"])
	}
	if replay := waveE11GReply(t, fa.write.Dispatch(ctx, playtestRequestOp(a, stockruntime.SendRedEnvelopeMID,
		map[string]any{"id": int64(4), "num": int64(1), "content": "happy new year"}, sendOp)), stockruntime.SendRedEnvelopeMID); !sameWaveE10HReply(t, sent, replay) {
		t.Fatalf("red send replay = %#v, want the first reply", replay)
	}
	if stock := waveE11GStock(t, p, int64(a.PlayerID), d.ActivityRedEnvelopeID, 4); stock != 2 {
		t.Fatalf("red stock after send replay = %d, want 2", stock)
	}
	if claims := waveE10HClaimCount(t, p, int64(a.PlayerID), redOccurrence, d.PacketPeriod); claims != 1 {
		t.Fatalf("red packet rows after send replay = %d, want 1", claims)
	}

	// B grabs A's packet: one share of 54 crystal and a full packet_info.
	grabOp := op()
	grabbed := waveE11GReply(t, fb.write.Dispatch(ctx, playtestRequestOp(b, stockruntime.GrabRedEnvelopeMID,
		map[string]any{"packet_id": packetID}, grabOp)), stockruntime.GrabRedEnvelopeMID)
	if money := waveE10CNumber(t, grabbed["award_money"]); money != 54 {
		t.Fatalf("red grab money = %d, want 54", money)
	}
	waveE11GGrabAwards(t, waveE1BAwards(t, grabbed["awards"]), 54)
	info := waveE11GObject(t, grabbed, "packet_info")
	if id := waveE10CNumber(t, info["packet_id"]); id != packetID {
		t.Fatalf("red grab packet_info.packet_id = %d, want %d", id, packetID)
	}
	if players := waveE11GArray(t, info, "grab_players"); len(players) != 1 || waveE10CNumber(t, players[0]) != int64(b.PlayerID) {
		t.Fatalf("red grab players = %#v", players)
	}
	if balance := libraryAmount(t, p, b, d.RewardResourceCrystal); balance != 1054 {
		t.Fatalf("B crystal after grab = %d, want 1054", balance)
	}
	if replay := waveE11GReply(t, fb.write.Dispatch(ctx, playtestRequestOp(b, stockruntime.GrabRedEnvelopeMID,
		map[string]any{"packet_id": packetID}, grabOp)), stockruntime.GrabRedEnvelopeMID); !sameWaveE10HReply(t, grabbed, replay) {
		t.Fatalf("red grab replay = %#v, want the first reply", replay)
	}
	if balance := libraryAmount(t, p, b, d.RewardResourceCrystal); balance != 1054 {
		t.Fatalf("B crystal after grab replay = %d, want 1054", balance)
	}

	// A second grab is answered on OK with the packet and no award, because the
	// client only reads the reply of a successful socket answer.
	second := waveE11GReply(t, fb.write.Dispatch(ctx, playtestRequestOp(b, stockruntime.GrabRedEnvelopeMID,
		map[string]any{"packet_id": packetID}, op())), stockruntime.GrabRedEnvelopeMID)
	if waveE11GHasAward(t, second) {
		t.Fatalf("second grab carries an award: %#v", second)
	}
	if awards := waveE11GArray(t, second, "awards"); len(awards) != 0 {
		t.Fatalf("second grab awards = %#v, want empty", awards)
	}
	if balance := libraryAmount(t, p, b, d.RewardResourceCrystal); balance != 1054 {
		t.Fatalf("B crystal after refused grab = %d, want 1054", balance)
	}
	if claims := waveE10HClaimCount(t, p, int64(b.PlayerID), redOccurrence, d.GrabPeriod); claims != 1 {
		t.Fatalf("B grab rows = %d, want 1", claims)
	}

	// A send with no stock is refused and leaves neither a packet row nor a
	// stock movement behind.
	failed := fb.write.Dispatch(ctx, playtestRequestOp(b, stockruntime.SendRedEnvelopeMID,
		map[string]any{"id": int64(1), "num": int64(1), "content": "no stock"}, op()))
	if failed.HTTPStatus == http.StatusOK {
		t.Fatalf("send without stock = %#v, want a refusal", failed.Body)
	}
	if stock := waveE11GStock(t, p, int64(b.PlayerID), d.ActivityRedEnvelopeID, 1); stock != 0 {
		t.Fatalf("B stock after refused send = %d, want 0", stock)
	}
	if claims := waveE10HClaimCount(t, p, int64(b.PlayerID), redOccurrence, d.PacketPeriod); claims != 0 {
		t.Fatalf("B packet rows after refused send = %d, want 0", claims)
	}

	// The info window lists A's packet, its stock left and the remaining daily
	// grabs; the log window lists B's grab with the sender's send count.
	details := waveE11GReply(t, fa.read.Dispatch(ctx, playtestRequestOp(a, stockruntime.LoadRedEnvelopeInfoMID,
		map[string]any{}, op())), stockruntime.LoadRedEnvelopeInfoMID)
	selfInfo := waveE11GArray(t, details, "self_info")
	if len(selfInfo) != d.TierCount || waveE10CNumber(t, selfInfo[3]) != 2 {
		t.Fatalf("red self_info = %#v", selfInfo)
	}
	lastPackets := waveE11GArray(t, details, "last_packets")
	if len(lastPackets) != d.TierCount || waveE10CNumber(t, lastPackets[3]) != packetID {
		t.Fatalf("red last_packets = %#v", lastPackets)
	}
	if grabs := waveE10CNumber(t, details["grab_times"]); grabs != d.DailyGrabLimit {
		t.Fatalf("red grab_times = %d, want %d", grabs, d.DailyGrabLimit)
	}
	packets := waveE11GArray(t, details, "red_packets")
	if len(packets) != 1 {
		t.Fatalf("red packets = %#v, want one", packets)
	}
	if id := waveE10CNumber(t, packets[0].(map[string]any)["packet_id"]); id != packetID {
		t.Fatalf("red listed packet id = %d, want %d", id, packetID)
	}
	logged := waveE11GReply(t, fa.read.Dispatch(ctx, playtestRequestOp(a, stockruntime.LoadRedEnvelopeLogMID,
		map[string]any{"packet_id": packetID}, op())), stockruntime.LoadRedEnvelopeLogMID)
	logList := waveE11GArray(t, logged, "log_list")
	if len(logList) != 1 {
		t.Fatalf("red log = %#v, want one row", logList)
	}
	row := logList[0].(map[string]any)
	if waveE10CNumber(t, row["grab_money"]) != 54 || waveE10CNumber(t, row["player_id"]) != int64(b.PlayerID) ||
		row["player_name"] != "E11G-B" {
		t.Fatalf("red log row = %#v", row)
	}
	if num := waveE10CNumber(t, logged["num"]); num != 1 {
		t.Fatalf("red log num = %d, want 1", num)
	}

	// MID 229 lists both packet activities while their occurrences run.
	listed := waveE11GReply(t, fa.activity.Dispatch(ctx, playtestRequestOp(a, 229, map[string]any{}, op())), 229)
	seen := map[int64]bool{}
	for _, entry := range waveE11GArray(t, listed, "list") {
		listedRow := entry.(map[string]any)
		seen[waveE10CNumber(t, listedRow["table_id"])] = true
	}
	for _, activityID := range waveE11GActivityIDs {
		if !seen[activityID] {
			t.Fatalf("MID 229 did not list activity %d: %#v", activityID, listed["list"])
		}
	}

	// 1051 sends exactly one envelope; B grabs it for 12 crystal of the 60 pool.
	if balance := waveE10HItem(t, p, int64(a.PlayerID), d.StickerItemID); balance != 30 {
		t.Fatalf("red send replay sticker = %d, want 30", balance)
	}
	sakuraSent := waveE11GReply(t, fa.write.Dispatch(ctx, playtestRequestOp(a, stockruntime.SendGiftPacketsMID,
		map[string]any{"id": int64(1), "content": "sakura"}, op())), stockruntime.SendGiftPacketsMID)
	sakuraPacketID := waveE10CNumber(t, sakuraSent["packet_id"])
	if want := d.PacketID(int64(a.PlayerID), 1); sakuraPacketID != want {
		t.Fatalf("sakura packet id = %d, want %d", sakuraPacketID, want)
	}
	if claims := waveE10HClaimCount(t, p, int64(a.PlayerID), sakuraOccurrence, d.PacketPeriod); claims != 1 {
		t.Fatalf("sakura packet rows = %d, want 1", claims)
	}
	// 1051 allows one send per tier: a second send of the same tier is refused
	// even though a second packet of stock is left.
	if response := fa.write.Dispatch(ctx, playtestRequestOp(a, stockruntime.SendGiftPacketsMID,
		map[string]any{"id": int64(1), "content": "sakura again"}, op())); response.HTTPStatus != http.StatusConflict {
		t.Fatalf("second sakura send = %d %#v, want 409", response.HTTPStatus, response.Body)
	}
	if stock := waveE11GStock(t, p, int64(a.PlayerID), d.ActivitySakuraPacketID, 1); stock != 1 {
		t.Fatalf("sakura stock after refused resend = %d, want 1", stock)
	}
	sakuraGrabbed := waveE11GReply(t, fb.write.Dispatch(ctx, playtestRequestOp(b, stockruntime.GrabGiftPacketsMID,
		map[string]any{"packet_id": sakuraPacketID}, op())), stockruntime.GrabGiftPacketsMID)
	if money := waveE10CNumber(t, sakuraGrabbed["award_money"]); money != 12 {
		t.Fatalf("sakura grab money = %d, want 12", money)
	}
	if balance := libraryAmount(t, p, b, d.RewardResourceCrystal); balance != 1066 {
		t.Fatalf("B crystal after sakura grab = %d, want 1066", balance)
	}
	sakuraDetails := waveE11GReply(t, fa.read.Dispatch(ctx, playtestRequestOp(a, stockruntime.LoadGiftPacketsInfoMID,
		map[string]any{}, op())), stockruntime.LoadGiftPacketsInfoMID)
	sakuraSelf := waveE11GArray(t, sakuraDetails, "self_info")
	if len(sakuraSelf) != d.TierCount || waveE10CNumber(t, sakuraSelf[0]) != 2 {
		t.Fatalf("sakura self_info = %#v", sakuraSelf)
	}
	sakuraLast := waveE11GArray(t, sakuraDetails, "last_packets")
	if len(sakuraLast) != d.TierCount || waveE10CNumber(t, sakuraLast[0]) != sakuraPacketID {
		t.Fatalf("sakura last_packets = %#v", sakuraLast)
	}
	if _, ok := sakuraDetails["grab_times"]; ok {
		t.Fatalf("sakura info carries grab_times: %#v", sakuraDetails)
	}
	sakuraLog := waveE11GReply(t, fa.read.Dispatch(ctx, playtestRequestOp(a, stockruntime.LoadGiftPacketsLogMID,
		map[string]any{"packet_id": sakuraPacketID}, op())), stockruntime.LoadGiftPacketsLogMID)
	sakuraRows := waveE11GArray(t, sakuraLog, "log_list")
	if len(sakuraRows) != 1 || waveE10CNumber(t, sakuraRows[0].(map[string]any)["grab_money"]) != 12 {
		t.Fatalf("sakura log = %#v", sakuraRows)
	}
	if _, ok := sakuraLog["num"]; ok {
		t.Fatalf("sakura log carries num: %#v", sakuraLog)
	}

	// The 1795 board ranks A's 800 crystal giveaway first; B, who only grabbed,
	// has no place.
	board := waveE11GReply(t, fa.rank.Dispatch(ctx, playtestRequestOp(a, stockruntime.RedPacketsRankMID,
		map[string]any{}, op())), stockruntime.RedPacketsRankMID)
	rankList := waveE11GArray(t, board, "rank_list")
	if len(rankList) != 1 {
		t.Fatalf("rank list = %#v, want one", rankList)
	}
	top := rankList[0].(map[string]any)
	if waveE10CNumber(t, top["player_id"]) != int64(a.PlayerID) || waveE10CNumber(t, top["point"]) != 800 ||
		top["player_name"] != "E11G-A" {
		t.Fatalf("rank top = %#v", top)
	}
	mine := waveE11GObject(t, board, "my_rank")
	if waveE10CNumber(t, mine["score"]) != 800 || waveE10CNumber(t, mine["rank"]) != 1 {
		t.Fatalf("A my_rank = %#v", mine)
	}
	bBoard := waveE11GReply(t, fb.rank.Dispatch(ctx, playtestRequestOp(b, stockruntime.RedPacketsRankMID,
		map[string]any{}, op())), stockruntime.RedPacketsRankMID)
	bMine := waveE11GObject(t, bBoard, "my_rank")
	if waveE10CNumber(t, bMine["score"]) != 0 || waveE10CNumber(t, bMine["rank"]) != 0 {
		t.Fatalf("B my_rank = %#v, want zeros", bMine)
	}

	// The stored bodies survive a JSON round trip, so the same replies serve
	// again after a fresh read.
	again := waveE11GReply(t, fa.read.Dispatch(ctx, playtestRequestOp(a, stockruntime.LoadRedEnvelopeInfoMID,
		map[string]any{}, op())), stockruntime.LoadRedEnvelopeInfoMID)
	if !sameWaveE10HReply(t, details, again) {
		t.Fatalf("red info changed between reads:\n%#v\n%#v", details, again)
	}
	if raw, err := json.Marshal(again); err != nil {
		t.Fatal(err)
	} else if len(raw) == 0 {
		t.Fatal("red info encoded to nothing")
	}
}
