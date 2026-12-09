//go:build postgres

package playerdisplay_test

import (
	"net/http"
	"strconv"
	"testing"
	"time"

	pg "gxb.local/backend/v2/internal/adapters/postgres"
	"gxb.local/backend/v2/internal/adapters/postgres/contentstore"
	"gxb.local/backend/v2/internal/adapters/postgres/eventstore"
	"gxb.local/backend/v2/internal/adapters/postgres/i4store"
	"gxb.local/backend/v2/internal/adapters/postgres/i5store"
	"gxb.local/backend/v2/internal/adapters/postgres/kernelstore"
	"gxb.local/backend/v2/internal/adapters/stockruntime"
	appevents "gxb.local/backend/v2/internal/application/events"
	appwavee14c "gxb.local/backend/v2/internal/application/events/wavee14c"
	appgen "gxb.local/backend/v2/internal/application/generation"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	d "gxb.local/backend/v2/internal/domain/events/wavee14c"
	"gxb.local/backend/v2/internal/domain/grant"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

type waveE14CFixture struct {
	modules    appevents.Modules
	child      *appwavee14c.Child
	dispatcher stockruntime.WaveE14CDispatcher
}

func waveE14CServices(t *testing.T, p *pg.Pool) waveE14CFixture {
	t.Helper()
	content := contentstore.Store{Queryer: p}
	child := &appwavee14c.Child{
		Claims: eventstore.Store{}, Board: eventstore.Store{}, Occurrences: eventstore.Store{},
		Profiles: i4store.PlayerDirectoryReader{}, Stacks: i5store.Store{Queryer: p},
		Costs:     appi5.MaterialCostDebiter{Store: i5store.Store{Queryer: p}, Content: content},
		Catalogue: eventstore.ContentCatalogue{}, Entitlements: extensionEntitlements(p),
		Clock: pg.AuthoritativeTime{Queryer: p}, Reads: tx.Runner{DB: p},
	}
	modules, err := appevents.NewModules(appwavee14c.Module(child))
	if err != nil {
		t.Fatal(err)
	}
	mutations := appevents.MutationRunner{
		Timed:  appgen.TimedRunner{Binder: appgen.Binder{Time: pg.AuthoritativeTime{Queryer: p}}, Runner: tx.Runner{DB: p}},
		Events: eventstore.Store{}, Fence: i5store.Store{Queryer: p}, Players: i4store.PlayerRootLocker{},
		Receipts: kernelstore.Store{}, ReceiptRead: kernelstore.Reader{Queryer: p}, Modules: modules,
	}
	child.Mutations = &mutations
	return waveE14CFixture{modules: modules, child: child, dispatcher: stockruntime.WaveE14CDispatcher{Service: child}}
}

func (f waveE14CFixture) forActor(a identity.ActorContext) waveE14CFixture {
	f.dispatcher.Authority = playtestAuthority{a}
	return f
}

func waveE14CDispatch(t *testing.T, f waveE14CFixture, a identity.ActorContext, mid uint16, params map[string]any, op operation.Context) map[string]any {
	t.Helper()
	return waveE1BReply(t, f.dispatcher.Dispatch(ctx, playtestRequestOp(a, mid, params, op)))
}

func waveE14CObject(t *testing.T, body map[string]any, key string) map[string]any {
	t.Helper()
	object, ok := body[key].(map[string]any)
	if !ok {
		t.Fatalf("%s = %#v", key, body[key])
	}
	return object
}

func waveE14CList(t *testing.T, body map[string]any, key string) []any {
	t.Helper()
	switch list := body[key].(type) {
	case []any:
		return list
	case []int64:
		out := make([]any, len(list))
		for i, v := range list {
			out[i] = v
		}
		return out
	default:
		t.Fatalf("%s = %#v", key, body[key])
		return nil
	}
}

func waveE14CRooms(t *testing.T, f waveE14CFixture, a identity.ActorContext) []any {
	t.Helper()
	response := f.dispatcher.Dispatch(ctx, playtestRequestOp(a, stockruntime.RagnarokGetRoomListMID, map[string]any{}, op()))
	if response.HTTPStatus != http.StatusOK {
		t.Fatalf("2937 = %d %#v", response.HTTPStatus, response.Body)
	}
	rows, ok := response.JSON.([]any)
	if !ok {
		t.Fatalf("2937 JSON = %#v", response.JSON)
	}
	return rows
}

func waveE14CCampaign(t *testing.T, body map[string]any, campaignID int64) int64 {
	t.Helper()
	campaigns := waveE14CObject(t, body, "campaign_list")
	row, _ := campaigns[strconv.FormatInt(campaignID, 10)].(map[string]any)
	return waveE10CNumber(t, row["star"])
}

// TestEventWaveE14CNative deploys 1203 Dusk of the Gods through the operator
// commands production uses, then drives the campaign, mission, gacha, shops,
// single boss, rank board and the full co-op room lifecycle.
func TestEventWaveE14CNative(t *testing.T) {
	p := pool(t)
	revision := installed(t, p)
	extensionReset(t, p, d.ActivityID)
	a := bornActor(t, p)
	waveE11EProfile(t, p, a.PlayerID, "E14C")
	f := waveE14CServices(t, p).forActor(a)
	waveE8D1DeployAndSchedule(t, p, f.modules, d.ActivityID, "7d", time.Now().UTC().Add(-time.Hour))

	info := waveE14CDispatch(t, f, a, stockruntime.RagnarokInfoMID, map[string]any{}, op())
	campaignInfo := waveE14CObject(t, info, "campaign_info")
	if waveE10CNumber(t, waveE14CObject(t, campaignInfo, "base_info")["first_enter"]) != 1 {
		t.Fatalf("2928 fresh = %#v", info)
	}
	full := waveE14CDispatch(t, f, a, stockruntime.RagnarokCampInfoMID, map[string]any{}, op())
	if waveE14CCampaign(t, full, 1001) != 0 {
		t.Fatalf("2929 fresh = %#v", full)
	}
	mission := waveE14CDispatch(t, f, a, stockruntime.RagnarokMissionInfoMID, map[string]any{}, op())
	if len(waveE14CList(t, mission, "mission_ids")) != len(d.Missions) {
		t.Fatalf("2933 missions = %#v", mission)
	}
	if rooms := waveE14CRooms(t, f, a); len(rooms) != 0 {
		t.Fatalf("2937 fresh = %#v", rooms)
	}
	waveE14CDispatch(t, f, a, stockruntime.RagnarokFirstEnterMID, map[string]any{}, op())
	entered := waveE14CDispatch(t, f, a, stockruntime.RagnarokInfoMID, map[string]any{}, op())
	if waveE10CNumber(t, waveE14CObject(t, waveE14CObject(t, entered, "campaign_info"), "base_info")["first_enter"]) != 0 {
		t.Fatalf("2932 did not clear first_enter: %#v", entered)
	}

	formation := "111|222|333"
	waveE14CDispatch(t, f, a, stockruntime.RagnarokStartFightMID,
		map[string]any{"campaign_id": int64(1001), "formation": formation}, op())
	cleared := waveE14CDispatch(t, f, a, stockruntime.RagnarokFightResultMID,
		map[string]any{"campaign_id": int64(1001), "star": int64(3)}, op())
	if items := waveE14CList(t, cleared, "items"); len(items) != 1 {
		t.Fatalf("2931 first clear = %#v", cleared)
	}
	after := waveE14CDispatch(t, f, a, stockruntime.RagnarokCampInfoMID, map[string]any{}, op())
	if waveE14CCampaign(t, after, 1001) != 3 {
		t.Fatalf("2931 star = %#v", after)
	}

	grantGenuine(t, p, a, revision, "e14c gacha ticket", []grant.Line{{Kind: grant.StackItem, ItemID: d.GachaTicketItemID, Amount: 1}})
	ticketsBefore := waveE10HItem(t, p, int64(a.PlayerID), d.GachaTicketItemID)
	pulled := waveE14CDispatch(t, f, a, stockruntime.RagnarokGachaMID, map[string]any{"times": int64(1)}, op())
	if awards := waveE1BAwards(t, pulled["awards"]); len(awards) != 1 {
		t.Fatalf("2936 awards = %#v", pulled)
	}
	if got := waveE10HItem(t, p, int64(a.PlayerID), d.GachaTicketItemID); got != ticketsBefore-1 {
		t.Fatalf("gacha tickets left = %d, want %d", got, ticketsBefore-1)
	}
	shop := waveE14CDispatch(t, f, a, stockruntime.RagnarokShopInfoMID, map[string]any{}, op())
	if len(waveE14CList(t, shop, "exchange_times")) != d.MaxGachaShopRows {
		t.Fatalf("2939 counters = %#v", shop)
	}
	grantGenuine(t, p, a, revision, "e14c gacha shop coin", []grant.Line{{Kind: grant.StackItem, ItemID: d.GachaShopCoinItemID, Amount: 1}})
	exchanged := waveE14CDispatch(t, f, a, stockruntime.RagnarokExchangeMID,
		map[string]any{"id": int64(1), "num": int64(1)}, op())
	if times := waveE14CList(t, exchanged, "exchange_times"); waveE10CNumber(t, times[0]) != 1 {
		t.Fatalf("2938 = %#v", exchanged)
	}
	bossShop := waveE14CDispatch(t, f, a, stockruntime.RagnarokBossInfoMID, map[string]any{}, op())
	if len(waveE14CList(t, bossShop, "exchange_times")) != d.MaxShopRows {
		t.Fatalf("2944 counters = %#v", bossShop)
	}
	firstRow := d.ShopRows[0]
	grantGenuine(t, p, a, revision, "e14c boss shop coin", []grant.Line{{Kind: grant.StackItem, ItemID: d.ShopCoinItemID, Amount: firstRow.Price}})
	bought := waveE14CDispatch(t, f, a, stockruntime.RagnarokGetAwardMID,
		map[string]any{"idx": int64(1), "num": int64(1)}, op())
	if times := waveE14CList(t, bought, "exchange_times"); waveE10CNumber(t, times[0]) != 1 {
		t.Fatalf("2946 = %#v", bought)
	}

	// The chat mission is the one mission with a direct progress source.
	waveE14CDispatch(t, f, a, stockruntime.RagnarokMissionChatMID, map[string]any{}, op())
	progressed := waveE14CDispatch(t, f, a, stockruntime.RagnarokMissionInfoMID, map[string]any{}, op())
	if counts := waveE14CList(t, progressed, "mission_counts"); waveE10CNumber(t, counts[0]) != 1 {
		t.Fatalf("2935 mission counts = %#v", counts)
	}

	// Three killed monsters settle the single boss once and rank the score.
	grantGenuine(t, p, a, revision, "e14c single boss ticket", []grant.Line{{Kind: grant.StackItem, ItemID: d.BossTicketItemID, Amount: 1}})
	singleTicketsBefore := waveE10HItem(t, p, int64(a.PlayerID), d.BossTicketItemID)
	waveE14CDispatch(t, f, a, stockruntime.RagnarokEnterSingleFightMID, map[string]any{}, op())
	if got := waveE10HItem(t, p, int64(a.PlayerID), d.BossTicketItemID); got != singleTicketsBefore-1 {
		t.Fatalf("single boss tickets left = %d, want %d", got, singleTicketsBefore-1)
	}
	var result map[string]any
	for position := int64(1); position <= d.SingleMonsterCount; position++ {
		waveE14CDispatch(t, f, a, stockruntime.RagnarokStartSingleFightMID,
			map[string]any{"formation": formation, "pos": position}, op())
		result = waveE14CDispatch(t, f, a, stockruntime.RagnarokSingleFightResultMID,
			map[string]any{"damage": float64(d.BossKillDamage), "formation": formation, "hero_status": "", "pos": position}, op())
	}
	if waveE10CNumber(t, result["is_pass"]) != 1 || waveE10CNumber(t, result["is_finish"]) != 1 {
		t.Fatalf("2949 settlement = %#v", result)
	}
	if awards := waveE1BAwards(t, result["awards"]); len(awards) == 0 {
		t.Fatalf("2949 pass awarded nothing: %#v", result)
	}
	ended := waveE14CDispatch(t, f, a, stockruntime.RagnarokEndSingleFightMID, map[string]any{}, op())
	if waveE10CNumber(t, ended["is_finish"]) != 1 {
		t.Fatalf("2950 = %#v", ended)
	}
	rank := waveE14CDispatch(t, f, a, stockruntime.RagnarokRankListMID, map[string]any{}, op())
	if waveE10CNumber(t, rank["self_score_rank"]) != 1 || waveE10CNumber(t, rank["self_score"]) <= 0 {
		t.Fatalf("2945 rank = %#v", rank)
	}

	// The co-op room: create, list, join, kick, invite, start and settle.
	b := bornActor(t, p)
	waveE11EProfile(t, p, b.PlayerID, "E14C-B")
	c := bornActor(t, p)
	waveE11EProfile(t, p, c.PlayerID, "E14C-C")
	fb := f.forActor(b)
	fc := f.forActor(c)
	created := waveE14CDispatch(t, f, a, stockruntime.RagnarokCreateRoomMID, map[string]any{}, op())
	room := waveE14CObject(t, created, "room_info")
	roomID := waveE10CNumber(t, room["room_id"])
	if roomID <= 0 || waveE10CNumber(t, room["owner"]) != int64(a.PlayerID) {
		t.Fatalf("2951 = %#v", created)
	}
	if listed := waveE14CRooms(t, f, a); len(listed) != 1 {
		t.Fatalf("2937 after create = %#v", listed)
	}
	waveE14CDispatch(t, f, a, stockruntime.RagnarokSetRoomPublicMID, map[string]any{"public": int64(0)}, op())
	if hidden := waveE14CRooms(t, f, a); len(hidden) != 0 {
		t.Fatalf("2940 private room still listed: %#v", hidden)
	}
	waveE14CDispatch(t, f, a, stockruntime.RagnarokSetRoomPublicMID, map[string]any{"public": int64(1)}, op())
	waveE14CDispatch(t, fb, b, stockruntime.RagnarokJoinRoomMID, map[string]any{"room_id": roomID}, op())
	waveE14CDispatch(t, fc, c, stockruntime.RagnarokJoinRoomMID, map[string]any{"room_id": roomID}, op())
	joined := waveE14CDispatch(t, f, a, stockruntime.RagnarokKickMemberMID, map[string]any{"player_id": int64(c.PlayerID)}, op())
	if len(joined) != 0 {
		t.Fatalf("2954 = %#v", joined)
	}
	waveE14CDispatch(t, fc, c, stockruntime.RagnarokJoinRoomMID, map[string]any{"room_id": roomID}, op())
	waveE14CDispatch(t, f, a, stockruntime.RagnarokInviteFriendMID, map[string]any{"player_id": int64(b.PlayerID)}, op())
	waveE14CDispatch(t, fc, c, stockruntime.RagnarokExitRoomMID, map[string]any{}, op())
	waveE14CDispatch(t, fc, c, stockruntime.RagnarokJoinRoomMID, map[string]any{"room_id": roomID}, op())
	grantGenuine(t, p, a, revision, "e14c team boss ticket", []grant.Line{{Kind: grant.StackItem, ItemID: d.BossTicketItemID, Amount: 1}})
	teamTicketsBefore := waveE10HItem(t, p, int64(a.PlayerID), d.BossTicketItemID)
	waveE14CDispatch(t, f, a, stockruntime.RagnarokEnterTeamFightMID, map[string]any{}, op())
	if got := waveE10HItem(t, p, int64(a.PlayerID), d.BossTicketItemID); got != teamTicketsBefore-1 {
		t.Fatalf("team boss tickets left = %d, want %d", got, teamTicketsBefore-1)
	}
	for index, member := range []waveE14CFixture{f, fb, fc} {
		waveE14CDispatch(t, member, []identity.ActorContext{a, b, c}[index], stockruntime.RagnarokStartTeamFightMID,
			map[string]any{"formation": formation, "pos": int64(index + 1)}, op())
		settled := waveE14CDispatch(t, member, []identity.ActorContext{a, b, c}[index], stockruntime.RagnarokTeamFightResultMID,
			map[string]any{"damage": float64(d.BossKillDamage), "formation": formation, "hero_status": "", "pos": int64(index + 1)}, op())
		if waveE10CNumber(t, settled["error_code"]) != 0 {
			t.Fatalf("2958 member %d = %#v", index, settled)
		}
	}
	waveE14CDispatch(t, f, a, stockruntime.RagnarokFinishTeamFightMID, map[string]any{}, op())
	carry := waveE14CDispatch(t, f, a, stockruntime.RagnarokRankListMID, map[string]any{}, op())
	if waveE10CNumber(t, carry["self_carry"]) <= 0 || waveE10CNumber(t, carry["self_carry_rank"]) <= 0 {
		t.Fatalf("2959 carry board = %#v", carry)
	}
	if final := waveE14CRooms(t, f, a); len(final) != 0 {
		t.Fatalf("finished room still listed: %#v", final)
	}
}
