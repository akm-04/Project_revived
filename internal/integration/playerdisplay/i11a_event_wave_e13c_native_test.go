//go:build postgres

package playerdisplay_test

import (
	"context"
	"net/http"
	"testing"
	"time"

	pg "gxb.local/backend/v2/internal/adapters/postgres"
	"gxb.local/backend/v2/internal/adapters/postgres/commerceprivilegestore"
	"gxb.local/backend/v2/internal/adapters/postgres/contentstore"
	"gxb.local/backend/v2/internal/adapters/postgres/eventstore"
	"gxb.local/backend/v2/internal/adapters/postgres/i4store"
	"gxb.local/backend/v2/internal/adapters/postgres/i5store"
	"gxb.local/backend/v2/internal/adapters/postgres/kernelstore"
	"gxb.local/backend/v2/internal/adapters/stockruntime"
	"gxb.local/backend/v2/internal/application/activitydirectory"
	appevents "gxb.local/backend/v2/internal/application/events"
	appwavee13c "gxb.local/backend/v2/internal/application/events/wavee13c"
	appgen "gxb.local/backend/v2/internal/application/generation"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	d "gxb.local/backend/v2/internal/domain/events/wavee13c"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/tx"
	"gxb.local/backend/v2/internal/protocol/httpedge"
	"gxb.local/backend/v2/internal/protocol/replyconformance"
)

type waveE13CFixture struct {
	modules  appevents.Modules
	happy    *appwavee13c.Child
	activity stockruntime.ActivityDispatcher
	write    stockruntime.WaveE13CWriteDispatcher
	read     stockruntime.WaveE13CReadDispatcher
	reward   stockruntime.ActivityRewardDispatcher
}

func waveE13CServices(t *testing.T, p *pg.Pool) waveE13CFixture {
	t.Helper()
	content := contentstore.Store{Queryer: p}
	child := func(activityID int64) *appwavee13c.Child {
		return &appwavee13c.Child{
			ActivityID:   activityID,
			Claims:       eventstore.Store{},
			Stacks:       i5store.Store{Queryer: p},
			Charges:      commerceprivilegestore.Store{},
			Directory:    i4store.PlayerDirectoryReader{},
			Occurrences:  eventstore.Store{},
			Clock:        pg.AuthoritativeTime{Queryer: p},
			Catalogue:    eventstore.ContentCatalogue{},
			Costs:        appi5.MaterialCostDebiter{Store: i5store.Store{Queryer: p}, Content: content},
			Mail:         appi5.SettlementMail{Store: i5store.Store{Queryer: p}},
			Entitlements: appevents.Entitlements{Claims: eventstore.Store{}, Grant: extensionEntitlements(p).Grant},
			Reads:        tx.Runner{DB: p},
		}
	}
	happy := child(d.ActivityHappyID)
	consume := child(d.ActivityConsumeID)
	modules, err := appevents.NewModules(appwavee13c.HappyModule(happy), appwavee13c.ConsumeModule(consume))
	if err != nil {
		t.Fatal(err)
	}
	runner := tx.Runner{DB: p}
	mutations := appevents.MutationRunner{
		Timed:  appgen.TimedRunner{Binder: appgen.Binder{Time: pg.AuthoritativeTime{Queryer: p}}, Runner: runner},
		Events: eventstore.Store{}, Fence: i5store.Store{Queryer: p}, Players: i4store.PlayerRootLocker{},
		Receipts: kernelstore.Store{}, ReceiptRead: kernelstore.Reader{Queryer: p}, Modules: modules,
	}
	happy.Mutations = &mutations
	consume.Mutations = &mutations
	registrations := appevents.ActivityRegistrations(eventstore.Store{}, p, nil, modules, []int64{d.ActivityHappyID, d.ActivityConsumeID})
	registry, err := activitydirectory.NewRegistry(registrations, nil)
	if err != nil {
		t.Fatal(err)
	}
	runtime := activitydirectory.Runtime{Directory: activitydirectory.Directory{Registry: registry}, Time: pg.AuthoritativeTime{Queryer: p}}
	return waveE13CFixture{
		modules:  modules,
		happy:    happy,
		activity: stockruntime.ActivityDispatcher{Service: runtime, Reads: runner, Levels: i4store.PlayerDirectoryReader{}},
		write:    stockruntime.WaveE13CWriteDispatcher{Happy: happy, Consume: consume, Buy: consume},
		read:     stockruntime.WaveE13CReadDispatcher{Happy: happy, Consume: consume},
		reward:   stockruntime.ActivityRewardDispatcher{Service: extensionClaims(t, p, modules)},
	}
}

func (f waveE13CFixture) forActor(a identity.ActorContext) waveE13CFixture {
	f.activity.Authority = playtestAuthority{a}
	f.write.Authority = playtestAuthority{a}
	f.read.Authority = playtestAuthority{a}
	f.reward.Authority = playtestAuthority{a}
	return f
}

func waveE13CSeed(t *testing.T, p *pg.Pool, a identity.ActorContext, name string, items map[int64]int64) {
	t.Helper()
	exec(t, p, `INSERT INTO player_directory_profiles(player_id,name,lev,vip,avatar_id,avatar_frame_id,conquer_lev,conquer_loop_id,state_version,created_at,updated_at)
		VALUES($1,$2,10,0,110001001,0,3,2,1,clock_timestamp(),clock_timestamp())
		ON CONFLICT(player_id) DO UPDATE SET name=excluded.name,state_version=player_directory_profiles.state_version+1,updated_at=clock_timestamp()`, int64(a.PlayerID), name)
	exec(t, p, `UPDATE player_currency_balances SET amount=1000,state_version=state_version+1,updated_at=clock_timestamp() WHERE player_id=$1 AND resource_key='crystal'`, int64(a.PlayerID))
	for itemID, quantity := range items {
		exec(t, p, `INSERT INTO player_item_stacks(player_id,item_id,quantity,state_version,acquired_at,updated_at)
			VALUES($1,$2,$3,1,clock_timestamp(),clock_timestamp())
			ON CONFLICT(player_id,item_id) DO UPDATE SET quantity=$3,state_version=player_item_stacks.state_version+1,updated_at=clock_timestamp()`, int64(a.PlayerID), itemID, quantity)
	}
}

func waveE13CStack(t *testing.T, p *pg.Pool, a identity.ActorContext, itemID int64) int64 {
	t.Helper()
	return scalar(t, p, "SELECT COALESCE((SELECT quantity FROM player_item_stacks WHERE player_id=$1 AND item_id=$2),0)", int64(a.PlayerID), itemID)
}

func waveE13CCall(t *testing.T, mid uint16, response httpedge.Response) map[string]any {
	t.Helper()
	if response.HTTPStatus != http.StatusOK {
		t.Fatalf("mid %d dispatch: %d %#v cause=%v", mid, response.HTTPStatus, response.Body, response.Cause)
	}
	body := response.Body
	if body == nil {
		body, _ = response.JSON.(map[string]any)
	}
	if body == nil {
		t.Fatalf("mid %d reply = %#v, want an object", mid, response.JSON)
	}
	if violations := (replyconformance.Checker{}).Check(mid, body); len(violations) != 0 {
		t.Fatalf("mid %d reply conformance: %v", mid, violations)
	}
	return body
}

func waveE13CList(t *testing.T, mid uint16, response httpedge.Response) []map[string]any {
	t.Helper()
	if response.HTTPStatus != http.StatusOK {
		t.Fatalf("mid %d dispatch: %d %#v cause=%v", mid, response.HTTPStatus, response.Body, response.Cause)
	}
	rows, ok := response.JSON.([]map[string]any)
	if !ok {
		t.Fatalf("mid %d reply = %#v, want an array", mid, response.JSON)
	}
	return rows
}

func waveE13CDetails(t *testing.T, f waveE13CFixture, a identity.ActorContext, activityID int64) map[string]any {
	t.Helper()
	response := f.activity.Dispatch(ctx, playtestRequestOp(a, 234, map[string]any{"activity_id": activityID}, op()))
	body := waveE13CCall(t, 234, response)
	details, ok := body["details"].(map[string]any)
	if !ok {
		t.Fatalf("234 %d details = %#v", activityID, body["details"])
	}
	return details
}

func waveE13CBase(t *testing.T, details map[string]any) map[string]any {
	t.Helper()
	base, ok := details["base_info"].(map[string]any)
	if !ok {
		t.Fatalf("details = %#v", details)
	}
	return base
}

func waveE13CNums(t *testing.T, body map[string]any, key string) []int64 {
	t.Helper()
	if direct, ok := body[key].([]int64); ok {
		return direct
	}
	raw, ok := body[key].([]any)
	if !ok {
		t.Fatalf("%s = %#v, want a number list", key, body[key])
	}
	out := make([]int64, 0, len(raw))
	for _, element := range raw {
		out = append(out, waveE11BNumber(t, element))
	}
	return out
}

// TestEventWaveE13CNative deploys and schedules 1116 and 1148 through the
// production operator commands, then drives all nine MIDs plus MID 231: picks
// consume tickets, auto-select fills the rest, the day-2 write settles the
// acting player's day-1 win by mail, and the consume shop sells for points.
func TestEventWaveE13CNative(t *testing.T) {
	p := pool(t)
	installed(t, p)
	extensionReset(t, p, d.ActivityHappyID)
	extensionReset(t, p, d.ActivityConsumeID)
	a := bornActorOn(t, p, 1)
	waveE13CSeed(t, p, a, "Lottery A", map[int64]int64{d.HappyTicketItem: 2, d.ConsumeTicketItem: 1})
	base := waveE13CServices(t, p)
	f := base.forActor(a)
	start := time.Now().UTC().Add(-25 * time.Hour)
	waveE8D1DeployAndSchedule(t, p, base.modules, d.ActivityHappyID, "7d", start)
	waveE8D1DeployAndSchedule(t, p, base.modules, d.ActivityConsumeID, "7d", start)
	happyOccurrence := waveE1BOccurrence(t, p, a.LogicalServerID, d.ActivityHappyID)

	// A day-1 pick of the (deterministic) major number is settled by the first
	// day-2 write.
	roundOne, _ := d.RoundFor(d.ActivityHappyID, 1)
	winning := d.WinningNumbers(d.ActivityHappyID, happyOccurrence, 1, roundOne.TicketNum, roundOne.LuckyNum)
	major := d.MajorNumber(winning)
	exec(t, p, `INSERT INTO player_event_claims(player_id,occurrence_id,tier,period,choice,claimed_at,grant_receipt,award_body,payload_version)
		VALUES($1,$2,$3,'pick:1',1,clock_timestamp()-interval '25 hours',$4,NULL,1) ON CONFLICT DO NOTHING`,
		int64(a.PlayerID), happyOccurrence, major, "seed:lottery:pick:1")

	details := waveE13CDetails(t, f, a, d.ActivityHappyID)
	if got := waveE11BNumber(t, waveE13CBase(t, details)["day_count"]); got != 2 {
		t.Fatalf("1116 day_count = %d, want 2", got)
	}
	if got := waveE11BNumber(t, waveE13CBase(t, details)["can_select_times"]); got != 2 {
		t.Fatalf("1116 can_select_times = %d, want the two ticket stacks", got)
	}

	selectOp := op()
	waveE13CCall(t, stockruntime.LotterySelectNumMID, f.write.Dispatch(ctx,
		playtestRequestOp(a, stockruntime.LotterySelectNumMID, map[string]any{"num": int64(5)}, selectOp)))
	if got := waveE13CStack(t, p, a, d.HappyTicketItem); got != 1 {
		t.Fatalf("happy ticket stack after select = %d, want 1", got)
	}
	if got := scalar(t, p, "SELECT count(*) FROM player_event_claims WHERE player_id=$1 AND occurrence_id=$2 AND period='pick:2'",
		int64(a.PlayerID), happyOccurrence); got != 1 {
		t.Fatalf("day-2 pick rows = %d, want 1", got)
	}
	if got := scalar(t, p, "SELECT count(*) FROM mail_attachments attachment JOIN mail_records record USING(mail_uuid) WHERE record.recipient_player_id=$1 AND record.source_kind='EVENT_LOTTERY' AND attachment.item_id=$2 AND attachment.amount=1",
		int64(a.PlayerID), int64(50001691)); got != 1 {
		t.Fatalf("round-1 settlement attachments = %d, want 1", got)
	}
	if got := scalar(t, p, "SELECT count(*) FROM player_event_claims WHERE player_id=$1 AND occurrence_id=$2 AND period='settled:1'",
		int64(a.PlayerID), happyOccurrence); got != 1 {
		t.Fatalf("settlement markers = %d, want 1", got)
	}

	// The same operation replays its snapshot without a second pick or mail.
	waveE13CCall(t, stockruntime.LotterySelectNumMID, f.write.Dispatch(ctx,
		playtestRequestOp(a, stockruntime.LotterySelectNumMID, map[string]any{"num": int64(5)}, selectOp)))
	if got := waveE13CStack(t, p, a, d.HappyTicketItem); got != 1 {
		t.Fatalf("replayed happy ticket stack = %d, want 1", got)
	}
	if got := scalar(t, p, "SELECT count(*) FROM mail_records WHERE recipient_player_id=$1 AND source_kind='EVENT_LOTTERY'", int64(a.PlayerID)); got != 1 {
		t.Fatalf("replayed settlement mail rows = %d, want 1", got)
	}

	autoBody := waveE13CCall(t, stockruntime.LotteryAutoSelectNumsMID, f.write.Dispatch(ctx,
		playtestRequestOp(a, stockruntime.LotteryAutoSelectNumsMID, map[string]any{}, op())))
	if nums := waveE13CNums(t, autoBody, "nums"); len(nums) != 1 {
		t.Fatalf("2209 nums = %v, want the one remaining ticket", nums)
	}
	if got := waveE13CStack(t, p, a, d.HappyTicketItem); got != 0 {
		t.Fatalf("happy ticket stack after auto-select = %d, want 0", got)
	}

	infoBody := waveE13CCall(t, stockruntime.LotteryGetPlayerInfoByNumMID, f.read.Dispatch(ctx,
		playtestRequestOp(a, stockruntime.LotteryGetPlayerInfoByNumMID, map[string]any{"num": int64(5)}, op())))
	info, _ := infoBody["player_info"].(map[string]any)
	if info["player_name"] != "Lottery A" {
		t.Fatalf("2211 player_info = %#v", infoBody)
	}

	awards := waveE13CList(t, stockruntime.LotteryGetAwardInfosMID, f.read.Dispatch(ctx,
		playtestRequestOp(a, stockruntime.LotteryGetAwardInfosMID, map[string]any{}, op())))
	if len(awards) != 1 || waveE11BNumber(t, awards[0]["major_num"]) != major {
		t.Fatalf("2210 awards = %#v", awards)
	}
	majorAward, _ := awards[0]["major_award_info"].(map[string]any)
	if majorAward["player_name"] != "Lottery A" {
		t.Fatalf("2210 major_award_info = %#v", awards[0])
	}

	// Consume lottery: 2228 buys two tickets for 188 diamonds each and ten
	// points each; the reply is the base_info object itself.
	buyBody := waveE13CCall(t, stockruntime.LotteryConsumeBuyItemMID, f.write.Dispatch(ctx,
		playtestRequestOp(a, stockruntime.LotteryConsumeBuyItemMID, map[string]any{"num": int64(2)}, op())))
	if got := waveE11BNumber(t, buyBody["point"]); got != 20 {
		t.Fatalf("2228 point = %d, want 20", got)
	}
	if got := waveE11BNumber(t, buyBody["extra_times"]); got != 2 {
		t.Fatalf("2228 extra_times = %d, want 2", got)
	}
	if got := scalar(t, p, "SELECT amount FROM player_currency_balances WHERE player_id=$1 AND resource_key='crystal'", int64(a.PlayerID)); got != 1000-2*d.ConsumePrice {
		t.Fatalf("crystal after buy = %d, want %d", got, 1000-2*d.ConsumePrice)
	}

	autoOp := op()
	consumeAuto := waveE13CCall(t, stockruntime.LotteryConsumeAutoSelectNumsMID, f.write.Dispatch(ctx,
		playtestRequestOp(a, stockruntime.LotteryConsumeAutoSelectNumsMID, map[string]any{"num": int64(1)}, autoOp)))
	consumeNums := waveE13CNums(t, consumeAuto, "nums")
	if len(consumeNums) != 1 {
		t.Fatalf("2225 nums = %v, want 1", consumeNums)
	}
	waveE13CCall(t, stockruntime.LotteryConsumeAutoSelectNumsMID, f.write.Dispatch(ctx,
		playtestRequestOp(a, stockruntime.LotteryConsumeAutoSelectNumsMID, map[string]any{"num": int64(1)}, autoOp)))

	consumeDetails := waveE13CDetails(t, f, a, d.ActivityConsumeID)
	consumeBase := waveE13CBase(t, consumeDetails)
	if got := waveE11BNumber(t, consumeBase["extra_times"]); got != 1 {
		t.Fatalf("1148 extra_times after replay = %d, want 1", got)
	}
	if got := waveE11BNumber(t, consumeBase["point"]); got != 20 {
		t.Fatalf("1148 point = %d, want 20", got)
	}

	consumeInfo := waveE13CCall(t, stockruntime.LotteryConsumeGetPlayerInfoByNumMID, f.read.Dispatch(ctx,
		playtestRequestOp(a, stockruntime.LotteryConsumeGetPlayerInfoByNumMID, map[string]any{"num": consumeNums[0]}, op())))
	consumePlayer, _ := consumeInfo["player_info"].(map[string]any)
	if consumePlayer["player_name"] != "Lottery A" {
		t.Fatalf("2227 player_info = %#v", consumeInfo)
	}
	if len(waveE13CList(t, stockruntime.LotteryConsumeGetAwardInfosMID, f.read.Dispatch(ctx,
		playtestRequestOp(a, stockruntime.LotteryConsumeGetAwardInfosMID, map[string]any{}, op())))) != 1 {
		t.Fatalf("2226 must list the one completed round")
	}

	// MID 231 sells shop row 7 for 12 points and one item.
	claimOp := op()
	claimBody := waveE13CCall(t, 231, f.reward.Dispatch(ctx,
		playtestRequestOp(a, 231, map[string]any{"activity_id": int64(d.ActivityConsumeID), "award_id": int64(7)}, claimOp)))
	claimBase, _ := claimBody["base_info"].(map[string]any)
	if got := waveE11BNumber(t, claimBase["point"]); got != 8 {
		t.Fatalf("231 point = %d, want 8", got)
	}
	buyTimes, _ := claimBase["buy_times"].([]any)
	if len(buyTimes) != len(d.ConsumeShop) || waveE11BNumber(t, buyTimes[6]) != 1 {
		t.Fatalf("231 buy_times = %#v", claimBase["buy_times"])
	}
	if got := waveE13CStack(t, p, a, 50001174); got != 1 {
		t.Fatalf("231 shop item stack = %d, want 1", got)
	}
	waveE13CCall(t, 231, f.reward.Dispatch(ctx,
		playtestRequestOp(a, 231, map[string]any{"activity_id": int64(d.ActivityConsumeID), "award_id": int64(7)}, claimOp)))
	if got := waveE13CStack(t, p, a, 50001174); got != 1 {
		t.Fatalf("replayed 231 shop item stack = %d, want 1", got)
	}

	// Malformed numbers and counts are family-level 400s.
	if response := f.write.Dispatch(ctx, playtestRequestOp(a, stockruntime.LotterySelectNumMID, map[string]any{"num": int64(0)}, op())); response.HTTPStatus != http.StatusBadRequest {
		t.Fatalf("2208 num 0 = %d %#v", response.HTTPStatus, response.Body)
	}
	if response := f.write.Dispatch(ctx, playtestRequestOp(a, stockruntime.LotteryConsumeSelectNumMID, map[string]any{"num": int64(1001)}, op())); response.HTTPStatus != http.StatusBadRequest {
		t.Fatalf("2224 num 1001 = %d %#v", response.HTTPStatus, response.Body)
	}
	if response := f.write.Dispatch(ctx, playtestRequestOp(a, stockruntime.LotteryConsumeBuyItemMID, map[string]any{"num": int64(0)}, op())); response.HTTPStatus != http.StatusBadRequest {
		t.Fatalf("2228 num 0 = %d %#v", response.HTTPStatus, response.Body)
	}

	// SettleMinigameTx pays a silent winner who never writes again (including
	// the final round) and is idempotent on replay.
	b := bornActorOn(t, p, 1)
	roundSeven, _ := d.RoundFor(d.ActivityHappyID, 7)
	majorSeven := d.MajorNumber(d.WinningNumbers(d.ActivityHappyID, happyOccurrence, 7, roundSeven.TicketNum, roundSeven.LuckyNum))
	exec(t, p, `INSERT INTO player_event_claims(player_id,occurrence_id,tier,period,choice,claimed_at,grant_receipt,award_body,payload_version)
		VALUES($1,$2,$3,'pick:7',1,clock_timestamp(),$4,NULL,1) ON CONFLICT DO NOTHING`,
		int64(b.PlayerID), happyOccurrence, majorSeven, "seed:lottery:pick:7")
	settleAt := start.Add(7*24*time.Hour + time.Minute)
	happyOcc, err := (eventstore.Store{}).OccurrenceTx(ctx, p, happyOccurrence)
	if err != nil {
		t.Fatalf("load happy occurrence: %v", err)
	}
	runner := tx.Runner{DB: p}
	for pass := 0; pass < 2; pass++ {
		if _, err := runner.Run(ctx, op(), appi5.DefaultProfile(), tx.Options{Isolation: tx.ReadCommitted}, tx.RetryPolicy{MaxAttempts: 1}, nil,
			func(ctx context.Context, scope tx.Scope) error {
				return base.happy.SettleMinigameTx(ctx, scope.Tx, *happyOcc, settleAt)
			}); err != nil {
			t.Fatalf("SettleMinigameTx pass %d: %v", pass, err)
		}
	}
	if got := scalar(t, p, "SELECT count(*) FROM mail_records WHERE recipient_player_id=$1 AND source_kind='EVENT_LOTTERY'", int64(b.PlayerID)); got != 1 {
		t.Fatalf("silent final-round winner mail count = %d, want 1", got)
	}
	if got := scalar(t, p, "SELECT count(*) FROM player_event_claims WHERE player_id=$1 AND occurrence_id=$2 AND period='settled:7'", int64(b.PlayerID), happyOccurrence); got != 1 {
		t.Fatalf("silent final-round winner settled:7 marker = %d, want 1", got)
	}

	// Mutations are refused during CLAIM_WINDOW (after ends_at).
	exec(t, p, `UPDATE event_occurrences SET ends_at=clock_timestamp()-interval '1 minute', claim_until=clock_timestamp()+interval '1 hour' WHERE id=$1`, happyOccurrence)
	if response := f.write.Dispatch(ctx, playtestRequestOp(a, stockruntime.LotterySelectNumMID, map[string]any{"num": int64(6)}, op())); response.HTTPStatus == http.StatusOK {
		t.Fatalf("2208 during CLAIM_WINDOW = 200 %#v, want refusal", response.Body)
	}
}
