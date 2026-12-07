//go:build postgres

package playerdisplay_test

import (
	"context"
	"encoding/binary"
	"testing"
	"time"

	pg "gxb.local/backend/v2/internal/adapters/postgres"
	"gxb.local/backend/v2/internal/adapters/postgres/i5store"
	"gxb.local/backend/v2/internal/adapters/stockruntime"
	appcampaign "gxb.local/backend/v2/internal/application/campaign"
	appwavee11e "gxb.local/backend/v2/internal/application/events/wavee11e"
	appwavee11g "gxb.local/backend/v2/internal/application/events/wavee11g"
	appsummon "gxb.local/backend/v2/internal/application/summon"
	dc "gxb.local/backend/v2/internal/domain/campaign"
	cd "gxb.local/backend/v2/internal/domain/combat"
	de "gxb.local/backend/v2/internal/domain/events/wavee11e"
	dg "gxb.local/backend/v2/internal/domain/events/wavee11g"
	"gxb.local/backend/v2/internal/domain/grant"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
	"gxb.local/backend/v2/internal/protocol/replyconformance"
)

func waveE12DSeededOp(t *testing.T, label string, ordinal uint64, rolls int, rate int64) (operation.Context, int64) {
	t.Helper()
	for attempt := uint64(1); attempt < 1<<16; attempt++ {
		seed := [32]byte{}
		binary.BigEndian.PutUint64(seed[:], attempt)
		op := operation.Context{ID: uuid(), StartedAt: time.Now().UTC(), EntropySeed: seed}
		stream := cd.NewStream(op.Derive(label, ordinal))
		hits := int64(0)
		for index := 0; index < rolls; index++ {
			if de.StickDropHits(rate, stream.Uniform(uint64(de.StickDropScale))) {
				hits++
			}
		}
		if hits > 0 {
			return op, hits
		}
	}
	t.Fatal("no operation seed lands the 1138 drop")
	return operation.Context{}, 0
}

// waveE12DRealDrops drives the real 1138 hook with a fixed entropy operation.
// The campaign and summon requests keep their own operations for combat and
// draws; only the drop roll is pinned, so the fixture is deterministic.
type waveE12DRealDrops struct {
	stick *appwavee11e.StickBless
	op    operation.Context
}

func (d *waveE12DRealDrops) CampaignStickDropTx(c context.Context, t tx.Tx, actor identity.ActorContext, boxID, rolls int64, _ operation.Context, at time.Time) (int64, int64, error) {
	return d.stick.CampaignStickDropTx(c, t, actor, boxID, rolls, d.op, at)
}

func (d *waveE12DRealDrops) SummonStickDropTx(c context.Context, t tx.Tx, actor identity.ActorContext, boxID, rolls int64, _ operation.Context, at time.Time) (int64, int64, error) {
	return d.stick.SummonStickDropTx(c, t, actor, boxID, rolls, d.op, at)
}

func waveE12DSelfInfo(t *testing.T, f waveE11GFixture, a identity.ActorContext, mid uint16) []any {
	t.Helper()
	body := waveE11GReply(t, f.read.Dispatch(ctx, playtestRequestOp(a, mid, map[string]any{}, op())), mid)
	return waveE11GArray(t, body, "self_info")
}

func waveE12DSeedCharge(t *testing.T, p *pg.Pool, a identity.ActorContext, diamonds int64, at time.Time) {
	t.Helper()
	exec(t, p, `INSERT INTO commerce_charge_events(event_id,player_id,logical_server_id,charge_id,qualifying_diamonds,at,operation_id)
		VALUES(gen_random_uuid(),$1,$2,80001002,$3,$4,gen_random_uuid())`, int64(a.PlayerID), int64(a.LogicalServerID), diamonds, at.UTC())
}

// TestEventWaveE12DNative proves the Batch 8 follow-ups on real PostgreSQL: the
// 1138 campaign and summon drop hooks against a running occurrence, the 1036 and
// 1051 recharge-tier stock and its envelope send with an exact replay, and the
// 150-point daily activity chest packet once per game day.
func TestEventWaveE12DNative(t *testing.T) {
	p := pool(t)
	revision := installed(t, p)
	for _, activityID := range []int64{de.ActivityStickBlessID, dg.ActivityRedEnvelopeID, dg.ActivitySakuraPacketID} {
		extensionReset(t, p, activityID)
	}
	start := time.Now().UTC().Add(-time.Hour)
	campaignPlayer := bornActor(t, p)
	waveE11EProfile(t, p, campaignPlayer.PlayerID, "E12D-CAMPAIGN")
	stickFixture := waveE11EServices(t, p).forActor(campaignPlayer)
	waveE8D1DeployAndSchedule(t, p, stickFixture.modules, de.ActivityStickBlessID, "7d", start)

	// A campaign win rolls the Normal box; the chosen operation seed lands the
	// roll, the campaign owner adds 50001678 to its grant plan, and the access
	// window then counts one campaign drop.
	bornHero(t, p, campaignPlayer, revision, 10001001, 1)
	bornHero(t, p, campaignPlayer, revision, 10001002, 2)
	team := []int64{0, 1, 2, 0, 0}
	exec(t, p, `UPDATE player_progression SET level=1,exp=0 WHERE player_id=$1`, int64(campaignPlayer.PlayerID))
	normalRate, _ := de.StickDropRate(de.DropCampaignNormalBox)
	winOp, normalHits := waveE12DSeededOp(t, appwavee11e.CampaignDropLabel, uint64(de.DropCampaignNormalBox), 1, normalRate)
	drops := &waveE12DRealDrops{stick: stickFixture.stick, op: winOp}
	campaign := campaignMode(t, p)
	campaign.StickDrops = drops
	if _, err := campaign.Fight(ctx, campaignPlayer, appcampaign.Fight{CampaignID: 100001, Type: dc.Normal, Formation: team[:4]}, op()); err != nil {
		t.Fatal(err)
	}
	resultOp := op()
	win, err := campaign.Result(ctx, campaignPlayer, appcampaign.Result{CampaignID: 100001, Type: dc.Normal, Star: 3, Formation: team[:4]}, resultOp)
	if err != nil || win.Body["is_win"] != 1 {
		t.Fatalf("campaign win %+v %v", win, err)
	}
	if items, _ := win.Body["items"].([]any); len(items) == 0 {
		t.Fatalf("campaign win items reply empty, want stick drop %d: %#v", de.StickItemID, win.Body["items"])
	} else {
		row, _ := items[0].(map[string]any)
		if waveE10CNumber(t, row["item_id"]) != de.StickItemID || waveE10CNumber(t, row["item_num"]) != normalHits {
			t.Fatalf("campaign win items[0] = %#v, want item_id=%d item_num=%d", row, de.StickItemID, normalHits)
		}
	}
	if got := waveE10HItem(t, p, int64(campaignPlayer.PlayerID), de.StickItemID); got != normalHits {
		t.Fatalf("stick items after the campaign win = %d, want %d", got, normalHits)
	}
	baseInfo, _ := waveE11EDetails(t, stickFixture, campaignPlayer, de.ActivityStickBlessID)["base_info"].(map[string]any)
	if got := waveE10CNumber(t, baseInfo["campaign_drop_count"]); got != normalHits {
		t.Fatalf("campaign_drop_count = %d, want %d", got, normalHits)
	}
	replayed, err := campaign.Result(ctx, campaignPlayer, appcampaign.Result{CampaignID: 100001, Type: dc.Normal, Star: 3, Formation: team[:4]}, resultOp)
	if err != nil || !replayed.Duplicate {
		t.Fatalf("campaign replay %+v %v", replayed, err)
	}
	if got := waveE10HItem(t, p, int64(campaignPlayer.PlayerID), de.StickItemID); got != normalHits {
		t.Fatalf("stick items after the campaign replay = %d, want %d", got, normalHits)
	}

	// Outside the occurrence window the same hook grants nothing and stores no
	// counter, so the inactive arm cannot leak a drop into a later occurrence.
	for _, at := range []time.Time{start.Add(-time.Minute), start.Add(8 * 24 * time.Hour)} {
		tr, err := p.Begin(ctx, tx.Options{})
		if err != nil {
			t.Fatal(err)
		}
		item, count, err := stickFixture.stick.CampaignStickDropTx(ctx, tr, campaignPlayer, de.DropCampaignNormalBox, 1, op(), at)
		_ = tr.Rollback(ctx)
		if err != nil || item != 0 || count != 0 {
			t.Fatalf("inactive campaign drop at %s = %d x%d %v, want nothing", at, item, count, err)
		}
	}

	// One paid Medium pull rolls the 2000 vending box: the summon owner settles
	// the same item, the weekly counter records it, and a receipt replay adds
	// nothing.
	summonPlayer := companionActor(t, p)
	waveE11EProfile(t, p, summonPlayer.PlayerID, "E12D-SUMMON")
	grantGenuine(t, p, summonPlayer, revision, "e12d summon crystal", []grant.Line{{Kind: grant.ScalarCurrency, ResourceKey: "crystal", Amount: 5000}})
	summonRate, _ := de.StickDropRate(de.DropVendingDiamondBox)
	summonDropOp, summonHits := waveE12DSeededOp(t, appwavee11e.SummonDropLabel, uint64(de.DropVendingDiamondBox), 1, summonRate)
	summonDrops := &waveE12DRealDrops{stick: stickFixture.stick, op: summonDropOp}
	summon := summonMode(p)
	summon.StickDrops = summonDrops
	pullOp := op()
	reply, err := summon.Summon(ctx, summonPlayer, appsummon.Pull{Type: 2, Index: 1}, pullOp)
	if err != nil {
		t.Fatal(err)
	}
	replyconformance.Check(t, 50, reply)
	if got := waveE10HItem(t, p, int64(summonPlayer.PlayerID), de.StickItemID); got != summonHits {
		t.Fatalf("stick items after the summon = %d, want %d", got, summonHits)
	}
	summonInfo, _ := waveE11EDetails(t, stickFixture.forActor(summonPlayer), summonPlayer, de.ActivityStickBlessID)["base_info"].(map[string]any)
	if got := waveE10CNumber(t, summonInfo["summon_drop_count"]); got != summonHits {
		t.Fatalf("summon_drop_count = %d, want %d", got, summonHits)
	}
	replayedSummon := summonMode(p)
	replayedSummon.StickDrops = summonDrops
	if _, err := replayedSummon.Summon(ctx, summonPlayer, appsummon.Pull{Type: 2, Index: 1}, pullOp); err != nil {
		t.Fatal(err)
	}
	if got := waveE10HItem(t, p, int64(summonPlayer.PlayerID), de.StickItemID); got != summonHits {
		t.Fatalf("stick items after the summon replay = %d, want %d", got, summonHits)
	}

	// 1036 and 1051 read the occurrence-window recharge and decompose it tiers
	// highest first: 10000 earns 6000+3000+600+300. Sending the 6000 envelope
	// consumes exactly that tier, and the same operation replays byte for byte.
	packetFixture := waveE11GServices(t, p)
	waveE8D1DeployAndSchedule(t, p, packetFixture.modules, dg.ActivityRedEnvelopeID, "7d", start)
	waveE8D1DeployAndSchedule(t, p, packetFixture.modules, dg.ActivitySakuraPacketID, "7d", start)
	charged := bornActor(t, p)
	waveE11GProfile(t, p, charged.PlayerID, "E12D-RECHARGE")
	waveE12DSeedCharge(t, p, charged, 10000, start.Add(30*time.Minute))
	chargedFixture := packetFixture.forActor(charged)
	redInfo := waveE12DSelfInfo(t, chargedFixture, charged, stockruntime.LoadRedEnvelopeInfoMID)
	sakuraInfo := waveE12DSelfInfo(t, chargedFixture, charged, stockruntime.LoadGiftPacketsInfoMID)
	for name, info := range map[string][]any{"1036": redInfo, "1051": sakuraInfo} {
		want := map[int]int64{0: 1, 1: 1, 3: 1, 4: 1}
		for index := range dg.Tiers {
			if got := waveE10CNumber(t, info[index]); got != want[index] {
				t.Fatalf("%s tier %d stock = %d, want %d (%#v)", name, index+1, got, want[index], info)
			}
		}
	}
	sendOp := op()
	sent := waveE11GReply(t, chargedFixture.write.Dispatch(ctx, playtestRequestOp(charged, stockruntime.SendRedEnvelopeMID,
		map[string]any{"id": int64(5), "num": int64(1), "content": "recharge packet"}, sendOp)), stockruntime.SendRedEnvelopeMID)
	if _, present := sent["packet_id"]; !present {
		t.Fatalf("recharge envelope send = %#v", sent)
	}
	afterSend := waveE12DSelfInfo(t, chargedFixture, charged, stockruntime.LoadRedEnvelopeInfoMID)
	if got := waveE10CNumber(t, afterSend[4]); got != 0 {
		t.Fatalf("tier 5 stock after the send = %d, want 0", got)
	}
	replayedSend := waveE11GReply(t, chargedFixture.write.Dispatch(ctx, playtestRequestOp(charged, stockruntime.SendRedEnvelopeMID,
		map[string]any{"id": int64(5), "num": int64(1), "content": "recharge packet"}, sendOp)), stockruntime.SendRedEnvelopeMID)
	if !sameWaveE10HReply(t, sent, replayedSend) {
		t.Fatalf("recharge envelope replay = %#v, want the first reply", replayedSend)
	}
	afterReplay := waveE12DSelfInfo(t, chargedFixture, charged, stockruntime.LoadRedEnvelopeInfoMID)
	if got := waveE10CNumber(t, afterReplay[4]); got != 0 {
		t.Fatalf("tier 5 stock after the send replay = %d, want 0", got)
	}

	// The 150-point daily activity chest credits one sendable packet to both
	// packet activities, once per game day even when the claim is replayed and
	// the emitter is called again directly.
	chestPlayer := bornActor(t, p)
	waveE11GProfile(t, p, chestPlayer.PlayerID, "E12D-CHEST")
	chestAt := time.Now().UTC()
	exec(t, p, `UPDATE player_progression SET level=1,exp=0 WHERE player_id=$1`, int64(chestPlayer.PlayerID))
	chestService := mealMissionService(p, &mealTestClock{At: chestAt}, nil)
	chestService.ActivityPackets = appwavee11g.DailyEmitter{Red: packetFixture.red, Sakura: packetFixture.sakura}
	tr, err := p.Begin(ctx, tx.Options{})
	if err != nil {
		t.Fatal(err)
	}
	root, err := (i5store.Store{}).LockMissionRootTx(ctx, tr, chestPlayer.PlayerID, chestAt)
	if err != nil {
		_ = tr.Rollback(ctx)
		t.Fatal(err)
	}
	version := root.StateVersion
	root.DayHuoyue = 150
	root.StateVersion++
	if err := (i5store.Store{}).SaveMissionRootTx(ctx, tr, root, version); err != nil {
		_ = tr.Rollback(ctx)
		t.Fatal(err)
	}
	if err := tr.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	// Claiming a lower daily chest (index 1, medal 20) even when DayHuoyue is
	// already 150 must not emit the daily red envelope packet.
	if _, err := chestService.ClaimActivityChest(ctx, chestPlayer, "DAY", 1, op()); err != nil {
		t.Fatal(err)
	}
	for _, activityID := range []int64{dg.ActivityRedEnvelopeID, dg.ActivitySakuraPacketID} {
		if got := waveE11GStock(t, p, int64(chestPlayer.PlayerID), activityID, appwavee11g.DailyPacketTier); got != 0 {
			t.Fatalf("activity %d daily packet stock after chest 1 = %d, want 0", activityID, got)
		}
	}
	claimOp := op()
	if _, err := chestService.ClaimActivityChest(ctx, chestPlayer, "DAY", 5, claimOp); err != nil {
		t.Fatal(err)
	}
	for _, activityID := range []int64{dg.ActivityRedEnvelopeID, dg.ActivitySakuraPacketID} {
		if got := waveE11GStock(t, p, int64(chestPlayer.PlayerID), activityID, appwavee11g.DailyPacketTier); got != 1 {
			t.Fatalf("activity %d daily packet stock = %d, want 1", activityID, got)
		}
	}
	if _, err := chestService.ClaimActivityChest(ctx, chestPlayer, "DAY", 5, claimOp); err != nil {
		t.Fatalf("daily chest replay: %v", err)
	}
	tr, err = p.Begin(ctx, tx.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if err := (appwavee11g.DailyEmitter{Red: packetFixture.red, Sakura: packetFixture.sakura}).DailyActivityPacketTx(ctx, tr, chestPlayer, chestAt); err != nil {
		t.Fatal(err)
	}
	if err := tr.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	for _, activityID := range []int64{dg.ActivityRedEnvelopeID, dg.ActivitySakuraPacketID} {
		if got := waveE11GStock(t, p, int64(chestPlayer.PlayerID), activityID, appwavee11g.DailyPacketTier); got != 1 {
			t.Fatalf("activity %d daily packet stock after replay = %d, want 1", activityID, got)
		}
	}
}
