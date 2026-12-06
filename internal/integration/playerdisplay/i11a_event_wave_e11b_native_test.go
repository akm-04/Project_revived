//go:build postgres

package playerdisplay_test

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"math"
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
	appwavee11b "gxb.local/backend/v2/internal/application/events/wavee11b"
	appgen "gxb.local/backend/v2/internal/application/generation"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	d "gxb.local/backend/v2/internal/domain/events/wavee11b"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
	"gxb.local/backend/v2/internal/protocol/httpedge"
	"gxb.local/backend/v2/internal/protocol/replyconformance"
)

var waveE11BActivityIDs = []int64{d.Activity1142ID, d.Activity1153ID}

type waveE11BFixture struct {
	modules  appevents.Modules
	activity stockruntime.ActivityDispatcher
	gift     stockruntime.WaveE11BGiftDispatcher
	rank     stockruntime.WaveE11BRankDispatcher
}

func waveE11BServices(t *testing.T, p *pg.Pool) waveE11BFixture {
	t.Helper()
	content := contentstore.Store{Queryer: p}
	child := func(activityID int64) *appwavee11b.Child {
		return &appwavee11b.Child{
			ActivityID:  activityID,
			Claims:      eventstore.Store{},
			Costs:       appi5.MaterialCostDebiter{Store: i5store.Store{Queryer: p}, Content: content},
			Catalogue:   eventstore.ContentCatalogue{},
			Directory:   i4store.PlayerDirectoryReader{},
			Ledger:      eventstore.Store{},
			Mail:        appi5.SettlementMail{Store: i5store.Store{Queryer: p}},
			Occurrences: eventstore.Store{},
			Clock:       pg.AuthoritativeTime{Queryer: p},
			Reads:       tx.Runner{DB: p},
		}
	}
	valentine := child(d.Activity1142ID)
	whiteDay := child(d.Activity1153ID)
	modules, err := appevents.NewModules(appwavee11b.Module(valentine), appwavee11b.Module(whiteDay))
	if err != nil {
		t.Fatal(err)
	}
	mutations := appevents.MutationRunner{
		Timed:  appgen.TimedRunner{Binder: appgen.Binder{Time: pg.AuthoritativeTime{Queryer: p}}, Runner: tx.Runner{DB: p}},
		Events: eventstore.Store{}, Fence: i5store.Store{Queryer: p}, Players: i4store.PlayerRootLocker{},
		Receipts: kernelstore.Store{}, ReceiptRead: kernelstore.Reader{Queryer: p}, Modules: modules,
	}
	valentine.Mutations = &mutations
	whiteDay.Mutations = &mutations
	registrations := appevents.ActivityRegistrations(eventstore.Store{}, p, nil, modules, waveE11BActivityIDs)
	registry, err := activitydirectory.NewRegistry(registrations, nil)
	if err != nil {
		t.Fatal(err)
	}
	runtime := activitydirectory.Runtime{Directory: activitydirectory.Directory{Registry: registry}, Time: pg.AuthoritativeTime{Queryer: p}}
	return waveE11BFixture{
		modules:  modules,
		activity: stockruntime.ActivityDispatcher{Service: runtime, Reads: tx.Runner{DB: p}, Levels: i4store.PlayerDirectoryReader{}},
		gift:     stockruntime.WaveE11BGiftDispatcher{Valentine: valentine, WhiteDay: whiteDay},
		rank:     stockruntime.WaveE11BRankDispatcher{Valentine: valentine, WhiteDay: whiteDay},
	}
}

func (f waveE11BFixture) forActor(a identity.ActorContext) waveE11BFixture {
	f.activity.Authority = playtestAuthority{a}
	f.gift.Authority = playtestAuthority{a}
	f.rank.Authority = playtestAuthority{a}
	return f
}

func (f waveE11BFixture) send(t *testing.T, a identity.ActorContext, mid uint16, params map[string]any, at operation.Context) httpedge.Response {
	t.Helper()
	if params == nil {
		params = map[string]any{}
	}
	request := playtestRequestOp(a, mid, params, at)
	switch mid {
	case stockruntime.ValentineGiveGiftMID, stockruntime.NewWhiteDayGiftMID:
		return f.gift.Dispatch(ctx, request)
	default:
		return f.rank.Dispatch(ctx, request)
	}
}

func waveE11BListed(t *testing.T, f waveE11BFixture, a identity.ActorContext, activityID int64) {
	t.Helper()
	body := waveE1BReply(t, f.activity.Dispatch(ctx, playtestRequestOp(a, 229, map[string]any{}, op())))
	rows, ok := body["list"].([]any)
	if !ok {
		t.Fatalf("229 list = %#v", body)
	}
	for _, row := range rows {
		entry, ok := row.(map[string]any)
		if ok && waveE11BNumber(t, entry["table_id"]) == activityID {
			if waveE11BNumber(t, entry["is_open"]) != 1 {
				t.Fatalf("229 activity %d is_open = %#v", activityID, entry["is_open"])
			}
			return
		}
	}
	t.Fatalf("229 does not list activity %d: %#v", activityID, body)
}

func waveE11BDetails(t *testing.T, f waveE11BFixture, a identity.ActorContext, activityID int64) map[string]any {
	t.Helper()
	body := waveE1BReply(t, f.activity.Dispatch(ctx, playtestRequestOp(a, 234, map[string]any{"activity_id": activityID}, op())))
	if violations := (replyconformance.Checker{}).Check(234, body); len(violations) != 0 {
		t.Fatalf("MID 234 reply conformance for %d: %v", activityID, violations)
	}
	if waveE11BNumber(t, body["table_id"]) != activityID || waveE11BNumber(t, body["is_open"]) != 1 {
		t.Fatalf("MID 234 activity %d = %#v", activityID, body)
	}
	details, ok := body["details"].(map[string]any)
	if !ok {
		t.Fatalf("MID 234 details for %d = %#v", activityID, body["details"])
	}
	return details
}

func waveE11BNumber(t *testing.T, value any) int64 {
	t.Helper()
	switch number := value.(type) {
	case int64:
		return number
	case int:
		return int64(number)
	case json.Number:
		parsed, err := number.Int64()
		if err != nil {
			t.Fatalf("number %#v: %v", value, err)
		}
		return parsed
	case float64:
		return int64(number)
	default:
		t.Fatalf("not a number: %#v", value)
		return 0
	}
}

func waveE11BRanks(t *testing.T, body map[string]any) ([]any, []any) {
	t.Helper()
	boards, ok := body["all_rank_list"].([]any)
	if !ok || len(boards) != 2 {
		t.Fatalf("all_rank_list = %#v", body["all_rank_list"])
	}
	give, giveOK := boards[0].([]any)
	receive, receiveOK := boards[1].([]any)
	if !giveOK || !receiveOK {
		t.Fatalf("rank boards = %#v", boards)
	}
	return give, receive
}

func waveE11BRankCount(t *testing.T, board []any, player identity.PlayerID) (int64, bool) {
	t.Helper()
	for _, row := range board {
		entry, ok := row.(map[string]any)
		if !ok {
			t.Fatalf("rank row = %#v", row)
		}
		info, ok := entry["player_info"].(map[string]any)
		if !ok {
			t.Fatalf("rank player_info = %#v", entry)
		}
		if waveE11BNumber(t, info["player_id"]) == int64(player) {
			if waveE11BNumber(t, info["region"]) != 1 || info["player_name"] == "" {
				t.Fatalf("rank player_info = %#v", info)
			}
			return waveE11BNumber(t, entry["num"]), true
		}
	}
	return 0, false
}

func waveE11BSeed(t *testing.T, p *pg.Pool, a identity.ActorContext, name string, items map[int64]int64) {
	t.Helper()
	exec(t, p, `INSERT INTO player_directory_profiles(player_id,name,lev,vip,avatar_id,avatar_frame_id,conquer_lev,conquer_loop_id,state_version,created_at,updated_at)
		VALUES($1,$2,10,0,110001001,0,3,2,1,clock_timestamp(),clock_timestamp())
		ON CONFLICT(player_id) DO UPDATE SET name=excluded.name,lev=excluded.lev,conquer_lev=excluded.conquer_lev,conquer_loop_id=excluded.conquer_loop_id,state_version=player_directory_profiles.state_version+1,updated_at=clock_timestamp()`, int64(a.PlayerID), name)
	for itemID, quantity := range items {
		exec(t, p, `INSERT INTO player_item_stacks(player_id,item_id,quantity,state_version,acquired_at,updated_at)
			VALUES($1,$2,$3,1,clock_timestamp(),clock_timestamp())
			ON CONFLICT(player_id,item_id) DO UPDATE SET quantity=$3,state_version=player_item_stacks.state_version+1,updated_at=clock_timestamp()`, int64(a.PlayerID), itemID, quantity)
	}
}

func waveE11BClaims(t *testing.T, p *pg.Pool, player identity.PlayerID, occurrenceID int64, period string) int64 {
	t.Helper()
	return scalar(t, p, "SELECT count(*) FROM player_event_claims WHERE player_id=$1 AND occurrence_id=$2 AND period=$3", int64(player), occurrenceID, period)
}

// TestEventWaveE11BNative deploys and schedules 1142 and 1153 through the same
// operator commands production uses, then drives MIDs 229/234, 2549/2550 and
// 2551/2552: a gift debits one table item, credits a give row to the sender and
// a receive row to the receiver, replays one operation exactly, rolls back an
// empty wallet, and answers both rank boards for two players.
func TestEventWaveE11BNative(t *testing.T) {
	p := pool(t)
	installed(t, p)
	for _, activityID := range waveE11BActivityIDs {
		extensionReset(t, p, activityID)
	}
	a := bornActor(t, p)
	b := bornActor(t, p)
	waveE11BSeed(t, p, a, "Valentine A", map[int64]int64{50001519: 5, 50001520: 5, 50001560: 5})
	waveE11BSeed(t, p, b, "Valentine B", map[int64]int64{50001519: 5, 50001520: 5, 50001560: 5})
	f := waveE11BServices(t, p).forActor(a)
	start := time.Now().UTC().Add(-time.Hour)
	for _, activityID := range waveE11BActivityIDs {
		waveE8D1DeployAndSchedule(t, p, f.modules, activityID, "48h", start)
	}
	waveE11BListed(t, f, a, d.Activity1142ID)
	waveE11BListed(t, f, a, d.Activity1153ID)
	if details := waveE11BDetails(t, f, a, d.Activity1142ID); len(details) != 0 {
		t.Fatalf("1142 details = %#v, want the generic empty object", details)
	}
	if details := waveE11BDetails(t, f, a, d.Activity1153ID); len(details) != 0 {
		t.Fatalf("1153 details = %#v, want the generic empty object", details)
	}

	for _, wave := range []struct {
		name            string
		activity        int64
		giveMID         uint16
		rankMID         uint16
		firstItem       int64
		secondIndex     int64
		secondItem      int64
		secondRemaining int64
	}{
		{name: "1142", activity: d.Activity1142ID, giveMID: stockruntime.ValentineGiveGiftMID, rankMID: stockruntime.ValentineGiftRankMID, firstItem: 50001519, secondIndex: 2, secondItem: 50001520, secondRemaining: 4},
		{name: "1153", activity: d.Activity1153ID, giveMID: stockruntime.NewWhiteDayGiftMID, rankMID: stockruntime.NewWhiteDayRankMID, firstItem: 50001560, secondIndex: 1, secondItem: 50001560, secondRemaining: 3},
	} {
		t.Run(wave.name+"-gift-and-rank", func(t *testing.T) {
			occurrenceID := waveE1BOccurrence(t, p, a.LogicalServerID, wave.activity)
			sender := f.forActor(a)
			firstOp := op()
			first := sender.send(t, a, wave.giveMID, map[string]any{"player_id": int64(b.PlayerID), "gift_index": int64(1), "msg": "for you"}, firstOp)
			firstBody := waveE1BReply(t, first)
			replyconformance.Check(t, wave.giveMID, firstBody)
			if got := waveE11BNumber(t, firstBody["give_num"]); got != 1 {
				t.Fatalf("%s first give_num = %d", wave.name, got)
			}
			if got := waveE8AStackQuantity(t, p, a.PlayerID, wave.firstItem); got != 4 {
				t.Fatalf("%s sender item = %d, want 4", wave.name, got)
			}
			firstRaw, _ := json.Marshal(first.Body)
			replay := sender.send(t, a, wave.giveMID, map[string]any{"player_id": int64(b.PlayerID), "gift_index": int64(1), "msg": "for you"}, firstOp)
			replayBody := waveE1BReply(t, replay)
			replayRaw, _ := json.Marshal(replayBody)
			if !bytes.Equal(firstRaw, replayRaw) {
				t.Fatalf("%s exact replay = %#v, want %#v", wave.name, replayBody, firstBody)
			}
			if got := waveE8AStackQuantity(t, p, a.PlayerID, wave.firstItem); got != 4 {
				t.Fatalf("%s replay item = %d, want 4", wave.name, got)
			}
			if got := waveE11BClaims(t, p, a.PlayerID, occurrenceID, d.GivePeriod); got != 1 {
				t.Fatalf("%s sender give rows = %d, want 1", wave.name, got)
			}
			if got := waveE11BClaims(t, p, b.PlayerID, occurrenceID, d.ReceivePeriod); got != 1 {
				t.Fatalf("%s receiver rows = %d, want 1", wave.name, got)
			}

			second := waveE1BReply(t, sender.send(t, a, wave.giveMID, map[string]any{"player_id": int64(b.PlayerID), "gift_index": wave.secondIndex, "msg": ""}, op()))
			if got := waveE11BNumber(t, second["give_num"]); got != 2 {
				t.Fatalf("%s second give_num = %d", wave.name, got)
			}
			if got := waveE8AStackQuantity(t, p, a.PlayerID, wave.secondItem); got != wave.secondRemaining {
				t.Fatalf("%s second sender item = %d, want %d", wave.name, got, wave.secondRemaining)
			}
			giver := f.forActor(b)
			if got := waveE8AStackQuantity(t, p, b.PlayerID, wave.firstItem); got != 5 {
				t.Fatalf("%s receiver gave from its own stack: %d", wave.name, got)
			}
			reverse := waveE1BReply(t, giver.send(t, b, wave.giveMID, map[string]any{"player_id": int64(a.PlayerID), "gift_index": int64(1), "msg": "back"}, op()))
			if got := waveE11BNumber(t, reverse["give_num"]); got != 1 {
				t.Fatalf("%s reverse give_num = %d", wave.name, got)
			}
			if got := waveE8AStackQuantity(t, p, b.PlayerID, wave.firstItem); got != 4 {
				t.Fatalf("%s reverse sender item = %d, want 4", wave.name, got)
			}

			rankBody := waveE1BReply(t, sender.send(t, a, wave.rankMID, nil, op()))
			replyconformance.Check(t, wave.rankMID, rankBody)
			give, receive := waveE11BRanks(t, rankBody)
			if got, found := waveE11BRankCount(t, give, a.PlayerID); !found || got != 2 {
				t.Fatalf("%s give[%d] = %d/%v, want 2", wave.name, a.PlayerID, got, found)
			}
			if got, found := waveE11BRankCount(t, give, b.PlayerID); !found || got != 1 {
				t.Fatalf("%s give[%d] = %d/%v, want 1", wave.name, b.PlayerID, got, found)
			}
			if got, found := waveE11BRankCount(t, receive, b.PlayerID); !found || got != 2 {
				t.Fatalf("%s receive[%d] = %d/%v, want 2", wave.name, b.PlayerID, got, found)
			}
			if got, found := waveE11BRankCount(t, receive, a.PlayerID); !found || got != 1 {
				t.Fatalf("%s receive[%d] = %d/%v, want 1", wave.name, a.PlayerID, got, found)
			}

			empty := bornActor(t, p)
			emptyFixture := f.forActor(empty)
			refused := emptyFixture.send(t, empty, wave.giveMID, map[string]any{"player_id": int64(b.PlayerID), "gift_index": int64(1), "msg": ""}, op())
			if refused.HTTPStatus != http.StatusConflict {
				t.Fatalf("%s empty wallet = %d %#v, want 409", wave.name, refused.HTTPStatus, refused.Body)
			}
			if got := waveE11BClaims(t, p, empty.PlayerID, occurrenceID, d.GivePeriod); got != 0 {
				t.Fatalf("%s empty wallet left %d give rows", wave.name, got)
			}

			// The receiver claim is inserted after the sender debit, so a receiver
			// key collision must still roll the debit and the give row back. The
			// tier mirrors receiveTier (wavee11b/service.go:224-232) from the same
			// operation entropy, so the pre-inserted row owns the exact claim key
			// the receiver claim insert (wavee11b/service.go:197-205) will use.
			collisionOp := op()
			derived := collisionOp.Derive("events.wavee11b.receive/v1", uint64(b.PlayerID))
			collisionTier := int64(binary.BigEndian.Uint64(derived[:8]) & uint64(math.MaxInt64))
			if collisionTier == 0 {
				collisionTier = 1
			}
			exec(t, p, `INSERT INTO player_event_claims(player_id,occurrence_id,tier,period,choice,claimed_at,grant_receipt)
				VALUES($1,$2,$3,$4,$5,clock_timestamp(),$6)`,
				int64(b.PlayerID), occurrenceID, collisionTier, d.ReceivePeriod, 1, "collision-"+wave.name)
			itemBefore := waveE8AStackQuantity(t, p, a.PlayerID, wave.firstItem)
			giveBefore := waveE11BClaims(t, p, a.PlayerID, occurrenceID, d.GivePeriod)
			collision := sender.send(t, a, wave.giveMID, map[string]any{"player_id": int64(b.PlayerID), "gift_index": int64(1), "msg": ""}, collisionOp)
			if collision.HTTPStatus != http.StatusConflict {
				t.Fatalf("%s receiver collision = %d %#v, want 409", wave.name, collision.HTTPStatus, collision.Body)
			}
			if got := waveE8AStackQuantity(t, p, a.PlayerID, wave.firstItem); got != itemBefore {
				t.Fatalf("%s receiver collision left sender item = %d, want %d", wave.name, got, itemBefore)
			}
			if got := waveE11BClaims(t, p, a.PlayerID, occurrenceID, d.GivePeriod); got != giveBefore {
				t.Fatalf("%s receiver collision left %d give rows, want %d", wave.name, got, giveBefore)
			}
			if got := scalar(t, p, `SELECT count(*) FROM gxb_operation_receipts WHERE operation_id=$1::uuid`, collisionOp.ID.String()); got != 0 {
				t.Fatalf("%s receiver collision left %d operation receipts", wave.name, got)
			}
		})
	}

	t.Run("parameters", func(t *testing.T) {
		sender := f.forActor(a)
		for _, testCase := range []struct {
			name   string
			mid    uint16
			params map[string]any
			status int
		}{
			{name: "1142 index", mid: stockruntime.ValentineGiveGiftMID, params: map[string]any{"player_id": int64(b.PlayerID), "gift_index": int64(3), "msg": ""}, status: http.StatusBadRequest},
			{name: "1153 index", mid: stockruntime.NewWhiteDayGiftMID, params: map[string]any{"player_id": int64(b.PlayerID), "gift_index": int64(2), "msg": ""}, status: http.StatusBadRequest},
			{name: "self", mid: stockruntime.ValentineGiveGiftMID, params: map[string]any{"player_id": int64(a.PlayerID), "gift_index": int64(1), "msg": ""}, status: http.StatusConflict},
			{name: "missing target", mid: stockruntime.NewWhiteDayGiftMID, params: map[string]any{"player_id": int64(999999999), "gift_index": int64(1), "msg": ""}, status: http.StatusConflict},
			{name: "unexpected", mid: stockruntime.ValentineGiveGiftMID, params: map[string]any{"player_id": int64(b.PlayerID), "gift_index": int64(1), "msg": "", "extra": int64(1)}, status: http.StatusBadRequest},
			{name: "rank body", mid: stockruntime.ValentineGiftRankMID, params: map[string]any{"extra": int64(1)}, status: http.StatusBadRequest},
		} {
			response := sender.send(t, a, testCase.mid, testCase.params, op())
			if response.HTTPStatus != testCase.status {
				t.Fatalf("%s = %d %#v, want %d", testCase.name, response.HTTPStatus, response.Body, testCase.status)
			}
		}
	})
}
