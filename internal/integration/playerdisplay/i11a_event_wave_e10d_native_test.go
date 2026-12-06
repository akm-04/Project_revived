//go:build postgres

package playerdisplay_test

import (
	"bytes"
	"encoding/json"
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
	appwavee10d "gxb.local/backend/v2/internal/application/events/wavee10d"
	appgen "gxb.local/backend/v2/internal/application/generation"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	d "gxb.local/backend/v2/internal/domain/events/wavee10d"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
	"gxb.local/backend/v2/internal/protocol/httpedge"
	"gxb.local/backend/v2/internal/protocol/replyconformance"
)

var waveE10DActivityIDs = []int64{d.Activity1207ID, d.Activity1220ID, d.Activity1223ID}

type waveE10DFixture struct {
	modules  appevents.Modules
	activity stockruntime.ActivityDispatcher
	wave     stockruntime.WaveE10DDispatcher
}

func waveE10DServices(t *testing.T, p *pg.Pool) waveE10DFixture {
	t.Helper()
	content := contentstore.Store{Queryer: p}
	child := func(activityID int64) *appwavee10d.Child {
		return &appwavee10d.Child{
			ActivityID: activityID, Claims: eventstore.Store{}, Gifts: eventstore.ContentGifts{},
			Costs:        appi5.MaterialCostDebiter{Store: i5store.Store{Queryer: p}, Content: content},
			Entitlements: extensionEntitlements(p),
		}
	}
	children := make([]*appwavee10d.Child, 0, len(waveE10DActivityIDs))
	modulesInput := make([]appevents.Module, 0, len(waveE10DActivityIDs))
	for _, activityID := range waveE10DActivityIDs {
		service := child(activityID)
		children = append(children, service)
		modulesInput = append(modulesInput, appwavee10d.Module(service))
	}
	modules, err := appevents.NewModules(modulesInput...)
	if err != nil {
		t.Fatal(err)
	}
	mutations := appevents.MutationRunner{
		Timed:  appgen.TimedRunner{Binder: appgen.Binder{Time: pg.AuthoritativeTime{Queryer: p}}, Runner: tx.Runner{DB: p}},
		Events: eventstore.Store{}, Fence: i5store.Store{Queryer: p}, Players: i4store.PlayerRootLocker{},
		Receipts: kernelstore.Store{}, ReceiptRead: kernelstore.Reader{Queryer: p}, Modules: modules,
	}
	for _, service := range children {
		service.Mutations = &mutations
	}
	registrations := appevents.ActivityRegistrations(eventstore.Store{}, p, nil, modules, waveE10DActivityIDs)
	registry, err := activitydirectory.NewRegistry(registrations, nil)
	if err != nil {
		t.Fatal(err)
	}
	runtime := activitydirectory.Runtime{Directory: activitydirectory.Directory{Registry: registry}, Time: pg.AuthoritativeTime{Queryer: p}}
	return waveE10DFixture{
		modules:  modules,
		activity: stockruntime.ActivityDispatcher{Service: runtime, Reads: tx.Runner{DB: p}, Levels: i4store.PlayerDirectoryReader{}},
		wave:     stockruntime.WaveE10DDispatcher{Lukang: children[0], Treasure: children[1], Contract: children[2]},
	}
}

func (f waveE10DFixture) forActor(a identity.ActorContext) waveE10DFixture {
	f.activity.Authority = playtestAuthority{a}
	f.wave.Authority = playtestAuthority{a}
	return f
}

func (f waveE10DFixture) send(t *testing.T, a identity.ActorContext, mid uint16, params map[string]any, at operation.Context) httpedge.Response {
	t.Helper()
	if params == nil {
		params = map[string]any{}
	}
	return f.wave.Dispatch(ctx, playtestRequestOp(a, mid, params, at))
}

func waveE10DDetails(t *testing.T, f waveE10DFixture, a identity.ActorContext, activityID int64) map[string]any {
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

func waveE10DNumber(t *testing.T, value any) int64 {
	t.Helper()
	switch number := value.(type) {
	case int64:
		return number
	case json.Number:
		parsed, err := number.Int64()
		if err != nil {
			t.Fatalf("reply number = %#v: %v", value, err)
		}
		return parsed
	case float64:
		return int64(number)
	default:
		t.Fatalf("reply number = %#v", value)
		return 0
	}
}

func waveE10DFlags(t *testing.T, value any) []int64 {
	t.Helper()
	switch flags := value.(type) {
	case []int64:
		return flags
	case []any:
		out := make([]int64, 0, len(flags))
		for _, flag := range flags {
			out = append(out, waveE10DNumber(t, flag))
		}
		return out
	default:
		t.Fatalf("flags = %#v", value)
		return nil
	}
}

func waveE10DNestedAwards(t *testing.T, value any) []map[string]any {
	t.Helper()
	outer, ok := value.([]any)
	if !ok || len(outer) != 1 {
		t.Fatalf("nested awards = %#v", value)
	}
	return waveE8AAwards(t, outer[0])
}

func waveE10DRecord(t *testing.T, value any) []map[string]any {
	t.Helper()
	rows, ok := value.([]any)
	if !ok {
		t.Fatalf("record = %#v", value)
	}
	out := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		entry, ok := row.(map[string]any)
		if !ok {
			t.Fatalf("record entry = %#v", row)
		}
		out = append(out, entry)
	}
	return out
}

func waveE10DAwardStack(t *testing.T, p *pg.Pool, awards []map[string]any, player identity.PlayerID) int64 {
	t.Helper()
	stack := int64(0)
	for _, award := range awards {
		stack += waveE8AStackQuantity(t, p, player, waveE10DNumber(t, award["table_id"]))
	}
	return stack
}

// TestEventWaveE10DNative deploys and schedules 1207, 1220 and 1223 through
// the same operator commands production uses, then drives the dedicated MIDs
// 2976, 2977, 2992 and 3004: the ten priced draws and four progress gifts,
// the crystal/card bundle with its SX pity and record, the twenty-ticket
// purchase limit, and an exact replay of every mutation.
func TestEventWaveE10DNative(t *testing.T) {
	p := pool(t)
	installed(t, p)
	for _, activityID := range waveE10DActivityIDs {
		extensionReset(t, p, activityID)
	}
	a := bornActor(t, p)
	f := waveE10DServices(t, p).forActor(a)
	start := time.Now().UTC().Add(-time.Hour)
	for _, activityID := range waveE10DActivityIDs {
		waveE8D1DeployAndSchedule(t, p, f.modules, activityID, "7d", start)
	}
	if details := waveE10DDetails(t, f, a, d.Activity1207ID); waveE10DNumber(t, details["progress"]) != 0 {
		t.Fatalf("1207 initial details = %#v", details)
	}
	if details := waveE10DDetails(t, f, a, d.Activity1220ID); waveE10DNumber(t, details["sx_count"]) != 0 || len(waveE10DRecord(t, details["record"])) != 0 {
		t.Fatalf("1220 initial details = %#v", details)
	}
	if details := waveE10DDetails(t, f, a, d.Activity1223ID); waveE10DNumber(t, details["buy_times"]) != 0 {
		t.Fatalf("1223 initial details = %#v", details)
	}

	t.Run("1207-draws-and-gifts", func(t *testing.T) {
		exec(t, p, "INSERT INTO player_currency_balances(player_id,resource_key,amount,state_version,updated_at)VALUES($1,'crystal',5000,1,clock_timestamp()) ON CONFLICT(player_id,resource_key) DO UPDATE SET amount=5000,state_version=player_currency_balances.state_version+1,updated_at=clock_timestamp()", int64(a.PlayerID))
		firstOp := op()
		first := f.send(t, a, stockruntime.LukangSummonMID, nil, firstOp)
		body := waveE1BReply(t, first)
		replyconformance.Check(t, stockruntime.LukangSummonMID, body)
		if got := waveE10DNumber(t, body["progress"]); got != 1 {
			t.Fatalf("1207 first progress = %d", got)
		}
		awards := waveE10DNestedAwards(t, body["awards"])
		if len(awards) == 0 || waveE10DNumber(t, awards[0]["table_id"]) <= 0 {
			t.Fatalf("1207 first awards = %#v", body["awards"])
		}
		if got := crystalBalance(t, p, a); got != 5000 {
			t.Fatalf("1207 free draw crystal = %d, want 5000", got)
		}
		firstRaw, _ := json.Marshal(first.Body)
		replay := f.send(t, a, stockruntime.LukangSummonMID, nil, firstOp)
		replayBody := waveE1BReply(t, replay)
		replayRaw, _ := json.Marshal(replayBody)
		if !bytes.Equal(firstRaw, replayRaw) {
			t.Fatalf("1207 exact replay = %#v", replayBody)
		}
		if got := crystalBalance(t, p, a); got != 5000 {
			t.Fatalf("1207 replay crystal = %d", got)
		}

		second := waveE1BReply(t, f.send(t, a, stockruntime.LukangSummonMID, nil, op()))
		if got := waveE10DNumber(t, second["progress"]); got != 2 {
			t.Fatalf("1207 second progress = %d", got)
		}
		if got := crystalBalance(t, p, a); got != 5000-150 {
			t.Fatalf("1207 second crystal = %d, want 4850", got)
		}
		third := waveE1BReply(t, f.send(t, a, stockruntime.LukangSummonMID, nil, op()))
		if got := waveE10DNumber(t, third["progress"]); got != 3 {
			t.Fatalf("1207 third progress = %d", got)
		}
		if got := crystalBalance(t, p, a); got != 4850-350 {
			t.Fatalf("1207 third crystal = %d, want 4500", got)
		}

		extraOp := op()
		gift := f.send(t, a, stockruntime.LukangExtraMID, map[string]any{"id": int64(1)}, extraOp)
		giftBody := waveE1BReply(t, gift)
		replyconformance.Check(t, stockruntime.LukangExtraMID, giftBody)
		flags := waveE10DFlags(t, giftBody["extra_awarded"])
		if len(flags) != 4 || flags[0] != 1 || flags[1] != 0 {
			t.Fatalf("1207 extra_awarded = %v", flags)
		}
		giftAwards := waveE10DNestedAwards(t, giftBody["awards"])
		if len(giftAwards) == 0 {
			t.Fatalf("1207 gift awards = %#v", giftBody["awards"])
		}
		giftRaw, _ := json.Marshal(gift.Body)
		giftReplay := f.send(t, a, stockruntime.LukangExtraMID, map[string]any{"id": int64(1)}, extraOp)
		giftReplayBody := waveE1BReply(t, giftReplay)
		giftReplayRaw, _ := json.Marshal(giftReplayBody)
		if !bytes.Equal(giftRaw, giftReplayRaw) {
			t.Fatalf("1207 gift exact replay = %#v", giftReplayBody)
		}
		if response := f.send(t, a, stockruntime.LukangExtraMID, map[string]any{"id": int64(1)}, op()); response.HTTPStatus != http.StatusConflict {
			t.Fatalf("1207 second gift = %d %#v, want 409", response.HTTPStatus, response.Body)
		}
		if response := f.send(t, a, stockruntime.LukangExtraMID, map[string]any{"id": int64(2)}, op()); response.HTTPStatus != http.StatusConflict {
			t.Fatalf("1207 early gift = %d %#v, want 409", response.HTTPStatus, response.Body)
		}

		// Spend the remaining seven draws, then refuse the eleventh and open the
		// remaining progress gifts.
		exec(t, p, "UPDATE player_currency_balances SET amount=20000,state_version=state_version+1,updated_at=clock_timestamp() WHERE player_id=$1 AND resource_key='crystal'", int64(a.PlayerID))
		for progress := int64(4); progress <= d.LukangDrawCount; progress++ {
			body := waveE1BReply(t, f.send(t, a, stockruntime.LukangSummonMID, nil, op()))
			if got := waveE10DNumber(t, body["progress"]); got != progress {
				t.Fatalf("1207 draw progress = %d, want %d", got, progress)
			}
			if got := len(waveE10DFlags(t, body["is_awarded"])); got != 10 {
				t.Fatalf("1207 is_awarded length = %d", got)
			}
		}
		if response := f.send(t, a, stockruntime.LukangSummonMID, nil, op()); response.HTTPStatus != http.StatusConflict {
			t.Fatalf("1207 eleventh draw = %d %#v, want 409", response.HTTPStatus, response.Body)
		}
		for id := int64(2); id <= d.LukangExtraCount; id++ {
			body := waveE1BReply(t, f.send(t, a, stockruntime.LukangExtraMID, map[string]any{"id": id}, op()))
			replyconformance.Check(t, stockruntime.LukangExtraMID, body)
			if got := waveE10DFlags(t, body["extra_awarded"])[id-1]; got != 1 {
				t.Fatalf("1207 gift %d flag = %d", id, got)
			}
		}
		details := waveE10DDetails(t, f, a, d.Activity1207ID)
		if waveE10DNumber(t, details["progress"]) != 10 {
			t.Fatalf("1207 final details = %#v", details)
		}
		finalFlags := waveE10DFlags(t, details["extra_awarded"])
		for index, flag := range finalFlags {
			if flag != 1 {
				t.Fatalf("1207 final extra_awarded[%d] = %d", index, flag)
			}
		}
	})

	t.Run("1220-bundles-record-and-pity", func(t *testing.T) {
		exec(t, p, "INSERT INTO player_currency_balances(player_id,resource_key,amount,state_version,updated_at)VALUES($1,'crystal',20000,1,clock_timestamp()) ON CONFLICT(player_id,resource_key) DO UPDATE SET amount=20000,state_version=player_currency_balances.state_version+1,updated_at=clock_timestamp()", int64(a.PlayerID))
		before := crystalBalance(t, p, a)
		drawOp := op()
		draw := f.send(t, a, stockruntime.Activity1220SummonMID, map[string]any{"times": int64(1), "sub_type": int64(1)}, drawOp)
		drawBody := waveE1BReply(t, draw)
		replyconformance.Check(t, stockruntime.Activity1220SummonMID, drawBody)
		if awards := waveE8AAwards(t, drawBody["awards"]); len(awards) != 1 {
			t.Fatalf("1220 single awards = %#v", drawBody["awards"])
		}
		if drawBody["items"] == nil {
			t.Fatalf("1220 items missing: %#v", drawBody)
		}
		if record := waveE10DRecord(t, drawBody["record"]); len(record) != 1 {
			t.Fatalf("1220 single record = %#v", drawBody["record"])
		}
		if got := crystalBalance(t, p, a); got != before-d.TreasureOncePrice {
			t.Fatalf("1220 single crystal = %d, want %d", got, before-d.TreasureOncePrice)
		}
		drawRaw, _ := json.Marshal(draw.Body)
		replay := f.send(t, a, stockruntime.Activity1220SummonMID, map[string]any{"times": int64(1), "sub_type": int64(1)}, drawOp)
		replayBody := waveE1BReply(t, replay)
		replayRaw, _ := json.Marshal(replayBody)
		if !bytes.Equal(drawRaw, replayRaw) {
			t.Fatalf("1220 exact replay = %#v", replayBody)
		}
		if got := crystalBalance(t, p, a); got != before-d.TreasureOncePrice {
			t.Fatalf("1220 replay crystal = %d", got)
		}

		exec(t, p, "INSERT INTO player_item_stacks(player_id,item_id,quantity,state_version,acquired_at,updated_at)VALUES($1,$2,10,1,clock_timestamp(),clock_timestamp()) ON CONFLICT(player_id,item_id) DO UPDATE SET quantity=10,state_version=player_item_stacks.state_version+1,updated_at=clock_timestamp()", int64(a.PlayerID), d.TreasureTicketItemID)
		before = crystalBalance(t, p, a)
		ten := waveE1BReply(t, f.send(t, a, stockruntime.Activity1220SummonMID, map[string]any{"times": int64(10), "sub_type": int64(2)}, op()))
		replyconformance.Check(t, stockruntime.Activity1220SummonMID, ten)
		if awards := waveE8AAwards(t, ten["awards"]); len(awards) != 10 {
			t.Fatalf("1220 ten awards = %d", len(awards))
		}
		if got := waveE8AStackQuantity(t, p, a.PlayerID, d.TreasureTicketItemID); got != 0 {
			t.Fatalf("1220 tickets = %d, want 0", got)
		}
		girlPools := map[int64]bool{}
		for _, groupID := range []int64{d.TreasureSXGroup, d.TreasureNormalGroup} {
			group, found := d.TreasureGroupOf(groupID)
			if !found {
				t.Fatalf("girl pool %d missing", groupID)
			}
			for _, drop := range group.Drops {
				girlPools[drop.ItemID] = true
			}
		}
		girls := 0
		for _, award := range waveE8AAwards(t, ten["awards"]) {
			if girlPools[waveE10DNumber(t, award["table_id"])] {
				girls++
			}
		}
		if girls == 0 {
			t.Fatalf("1220 ten draws awarded no girl: %#v", ten["awards"])
		}
		if record := waveE10DRecord(t, ten["record"]); len(record) != 10 {
			t.Fatalf("1220 record = %d rows, want the last 10", len(record))
		}
		if got := crystalBalance(t, p, a); got != before {
			t.Fatalf("1220 card draw crystal = %d, want %d", got, before)
		}
		if response := f.send(t, a, stockruntime.Activity1220SummonMID, map[string]any{"times": int64(1), "sub_type": int64(2)}, op()); response.HTTPStatus != http.StatusConflict {
			t.Fatalf("1220 empty card draw = %d %#v, want 409", response.HTTPStatus, response.Body)
		}

		pityActor := bornActor(t, p)
		pity := f.forActor(pityActor)
		pityDetails := waveE10DDetails(t, pity, pityActor, d.Activity1220ID)
		if waveE10DNumber(t, pityDetails["sx_count"]) != 0 {
			t.Fatalf("1220 pity actor details = %#v", pityDetails)
		}
		occurrenceID := waveE1BOccurrence(t, p, pityActor.LogicalServerID, d.Activity1220ID)
		exec(t, p, `INSERT INTO player_event_claims(player_id,occurrence_id,tier,period,choice,claimed_at,grant_receipt,payload_version)
			SELECT $1,$2,series,'draw',2,clock_timestamp(),'pity-'||series,0 FROM generate_series(1,49) AS series`, int64(pityActor.PlayerID), occurrenceID)
		if got := waveE10DNumber(t, waveE10DDetails(t, pity, pityActor, d.Activity1220ID)["sx_count"]); got != 49 {
			t.Fatalf("1220 pity count = %d, want 49", got)
		}
		forced := waveE1BReply(t, pity.send(t, pityActor, stockruntime.Activity1220SummonMID, map[string]any{"times": int64(1), "sub_type": int64(1)}, op()))
		replyconformance.Check(t, stockruntime.Activity1220SummonMID, forced)
		sxGroup, _ := d.TreasureGroupOf(d.TreasureSXGroup)
		forcedAward := waveE8AAwards(t, forced["awards"])[0]
		sxHero := false
		for _, drop := range sxGroup.Drops {
			if waveE10DNumber(t, forcedAward["table_id"]) == drop.ItemID {
				sxHero = true
			}
		}
		if !sxHero {
			t.Fatalf("1220 forced draw award = %#v, not an SX hero", forcedAward)
		}
		if got := waveE10DNumber(t, forced["sx_count"]); got != 0 {
			t.Fatalf("1220 forced sx_count = %d, want 0", got)
		}
		if record := waveE10DRecord(t, forced["record"]); len(record) != 1 {
			t.Fatalf("1220 forced record = %#v", forced["record"])
		}
	})

	t.Run("1223-ticket-limit", func(t *testing.T) {
		exec(t, p, "INSERT INTO player_currency_balances(player_id,resource_key,amount,state_version,updated_at)VALUES($1,'crystal',6000,1,clock_timestamp()) ON CONFLICT(player_id,resource_key) DO UPDATE SET amount=6000,state_version=player_currency_balances.state_version+1,updated_at=clock_timestamp()", int64(a.PlayerID))
		before := crystalBalance(t, p, a)
		buyOp := op()
		buy := f.send(t, a, stockruntime.ActivityContractTicketMID, map[string]any{"num": int64(2)}, buyOp)
		buyBody := waveE1BReply(t, buy)
		replyconformance.Check(t, stockruntime.ActivityContractTicketMID, buyBody)
		if got := waveE10DNumber(t, buyBody["buy_times"]); got != 2 {
			t.Fatalf("1223 buy_times = %d", got)
		}
		buyAwards := waveE8AAwards(t, buyBody["awards"])
		if _, amount := waveE8AAwardItem(t, buyAwards, d.ContractTicketItemID); amount != 2 {
			t.Fatalf("1223 ticket award = %#v", buyAwards)
		}
		if got := crystalBalance(t, p, a); got != before-2*d.ContractTicketPrice {
			t.Fatalf("1223 crystal = %d, want %d", got, before-2*d.ContractTicketPrice)
		}
		if got := waveE8AStackQuantity(t, p, a.PlayerID, d.ContractTicketItemID); got != 2 {
			t.Fatalf("1223 tickets = %d, want 2", got)
		}
		buyRaw, _ := json.Marshal(buy.Body)
		replay := f.send(t, a, stockruntime.ActivityContractTicketMID, map[string]any{"num": int64(2)}, buyOp)
		replayBody := waveE1BReply(t, replay)
		replayRaw, _ := json.Marshal(replayBody)
		if !bytes.Equal(buyRaw, replayRaw) {
			t.Fatalf("1223 exact replay = %#v", replayBody)
		}
		if got := crystalBalance(t, p, a); got != before-2*d.ContractTicketPrice {
			t.Fatalf("1223 replay crystal = %d", got)
		}

		rest := waveE1BReply(t, f.send(t, a, stockruntime.ActivityContractTicketMID, map[string]any{"num": int64(18)}, op()))
		if got := waveE10DNumber(t, rest["buy_times"]); got != d.ContractTicketLimit {
			t.Fatalf("1223 limit buy_times = %d", got)
		}
		if response := f.send(t, a, stockruntime.ActivityContractTicketMID, map[string]any{"num": int64(1)}, op()); response.HTTPStatus != http.StatusConflict {
			t.Fatalf("1223 past the limit = %d %#v, want 409", response.HTTPStatus, response.Body)
		}
		details := waveE10DDetails(t, f, a, d.Activity1223ID)
		if got := waveE10DNumber(t, details["buy_times"]); got != d.ContractTicketLimit {
			t.Fatalf("1223 final details = %#v", details)
		}
	})

	t.Run("insufficient-funds-rollback", func(t *testing.T) {
		refusedActor := bornActor(t, p)
		refused := f.forActor(refusedActor)
		exec(t, p, "UPDATE player_currency_balances SET amount=0,state_version=state_version+1,updated_at=clock_timestamp() WHERE player_id=$1 AND resource_key='crystal'", int64(refusedActor.PlayerID))
		occurrence1220 := waveE1BOccurrence(t, p, refusedActor.LogicalServerID, d.Activity1220ID)
		occurrence1223 := waveE1BOccurrence(t, p, refusedActor.LogicalServerID, d.Activity1223ID)
		for _, request := range []struct {
			name   string
			mid    uint16
			params map[string]any
		}{
			{name: "1220 crystal bundle", mid: stockruntime.Activity1220SummonMID, params: map[string]any{"times": int64(10), "sub_type": int64(1)}},
			{name: "1220 card bundle", mid: stockruntime.Activity1220SummonMID, params: map[string]any{"times": int64(10), "sub_type": int64(2)}},
			{name: "1223 ticket", mid: stockruntime.ActivityContractTicketMID, params: map[string]any{"num": int64(1)}},
		} {
			response := refused.send(t, refusedActor, request.mid, request.params, op())
			if response.HTTPStatus != http.StatusConflict {
				t.Fatalf("%s = %d %#v, want 409", request.name, response.HTTPStatus, response.Body)
			}
		}
		for _, occurrenceID := range []int64{occurrence1220, occurrence1223} {
			if claims := scalar(t, p, "SELECT count(*) FROM player_event_claims WHERE player_id=$1 AND occurrence_id=$2", int64(refusedActor.PlayerID), occurrenceID); claims != 0 {
				t.Fatalf("occurrence %d claims = %d after refusals", occurrenceID, claims)
			}
		}
		if crystal := crystalBalance(t, p, refusedActor); crystal != 0 {
			t.Fatalf("crystal = %d after refusals", crystal)
		}
		if tickets := waveE8AStackQuantity(t, p, refusedActor.PlayerID, d.TreasureTicketItemID); tickets != 0 {
			t.Fatalf("1220 tickets = %d after refusals", tickets)
		}
		if tickets := waveE8AStackQuantity(t, p, refusedActor.PlayerID, d.ContractTicketItemID); tickets != 0 {
			t.Fatalf("1223 tickets = %d after refusals", tickets)
		}
		if heroes := scalar(t, p, "SELECT count(*) FROM player_heroes WHERE player_id=$1", int64(refusedActor.PlayerID)); heroes != 0 {
			t.Fatalf("heroes = %d after refusals", heroes)
		}
	})

	t.Run("parameters", func(t *testing.T) {
		for _, testCase := range []struct {
			mid    uint16
			params map[string]any
		}{
			{mid: stockruntime.LukangSummonMID, params: map[string]any{"unexpected": int64(1)}},
			{mid: stockruntime.LukangExtraMID, params: map[string]any{"id": int64(0)}},
			{mid: stockruntime.Activity1220SummonMID, params: map[string]any{"times": int64(2), "sub_type": int64(1)}},
			{mid: stockruntime.Activity1220SummonMID, params: map[string]any{"times": int64(1), "sub_type": int64(3)}},
			{mid: stockruntime.ActivityContractTicketMID, params: map[string]any{"num": int64(0)}},
		} {
			if response := f.send(t, a, testCase.mid, testCase.params, op()); response.HTTPStatus != http.StatusBadRequest {
				t.Fatalf("MID %d params %#v = %d %#v, want 400", testCase.mid, testCase.params, response.HTTPStatus, response.Body)
			}
		}
	})

}
