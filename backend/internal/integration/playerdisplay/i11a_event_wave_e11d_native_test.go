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
	appwavee11d "gxb.local/backend/v2/internal/application/events/wavee11d"
	appgen "gxb.local/backend/v2/internal/application/generation"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	d "gxb.local/backend/v2/internal/domain/events/wavee11d"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
	"gxb.local/backend/v2/internal/protocol/httpedge"
	"gxb.local/backend/v2/internal/protocol/replyconformance"
)

var waveE11DActivityIDs = []int64{d.Activity1171ID, d.Activity1055ID}

type waveE11DFixture struct {
	modules  appevents.Modules
	activity stockruntime.ActivityDispatcher
	reward   stockruntime.ActivityRewardDispatcher
	wave     stockruntime.WaveE11DDispatcher
}

func waveE11DServices(t *testing.T, p *pg.Pool) waveE11DFixture {
	t.Helper()
	content := contentstore.Store{Queryer: p}
	child := func(activityID int64) *appwavee11d.Child {
		return &appwavee11d.Child{
			ActivityID: activityID, Claims: eventstore.Store{}, Gifts: eventstore.ContentGifts{},
			Stacks: i5store.Store{Queryer: p}, Facts: eventstore.Store{},
			Spends: i5store.Store{Queryer: p}, Gains: i5store.Store{Queryer: p}, Content: content,
			Levels:       i4store.PlayerDirectoryReader{},
			Costs:        appi5.MaterialCostDebiter{Store: i5store.Store{Queryer: p}, Content: content},
			Entitlements: extensionEntitlements(p),
		}
	}
	children := make([]*appwavee11d.Child, 0, len(waveE11DActivityIDs))
	modulesInput := make([]appevents.Module, 0, len(waveE11DActivityIDs))
	for _, activityID := range waveE11DActivityIDs {
		service := child(activityID)
		children = append(children, service)
		modulesInput = append(modulesInput, appwavee11d.Module(service))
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
	registrations := appevents.ActivityRegistrations(eventstore.Store{}, p, nil, modules, waveE11DActivityIDs)
	registry, err := activitydirectory.NewRegistry(registrations, nil)
	if err != nil {
		t.Fatal(err)
	}
	runtime := activitydirectory.Runtime{Directory: activitydirectory.Directory{Registry: registry}, Time: pg.AuthoritativeTime{Queryer: p}}
	service, err := appevents.NewClaimService(appevents.ClaimService{
		Runner: tx.Runner{DB: p}, Store: eventstore.Store{}, Fence: i5store.Store{Queryer: p}, Players: i4store.PlayerRootLocker{},
		Levels: i4store.PlayerDirectoryReader{}, Content: contentstore.Store{Queryer: p}, Modules: modules,
		Mutations: mutations, ChoiceGrant: extensionEntitlements(p).Grant,
	})
	if err != nil {
		t.Fatal(err)
	}
	return waveE11DFixture{
		modules:  modules,
		activity: stockruntime.ActivityDispatcher{Service: runtime, Reads: tx.Runner{DB: p}, Levels: i4store.PlayerDirectoryReader{}},
		reward:   stockruntime.ActivityRewardDispatcher{Service: service},
		wave:     stockruntime.WaveE11DDispatcher{Decode: children[0], Scratch: children[1]},
	}
}

func (f waveE11DFixture) forActor(a identity.ActorContext) waveE11DFixture {
	f.activity.Authority = playtestAuthority{a}
	f.reward.Authority = playtestAuthority{a}
	f.wave.Authority = playtestAuthority{a}
	return f
}

func (f waveE11DFixture) claim(t *testing.T, a identity.ActorContext, activityID, awardID int64, at operation.Context) httpedge.Response {
	t.Helper()
	params := map[string]any{"activity_id": activityID}
	if awardID > 0 {
		params["award_id"] = awardID
	}
	return f.reward.Dispatch(ctx, playtestRequestOp(a, 231, params, at))
}

func (f waveE11DFixture) send(t *testing.T, a identity.ActorContext, mid uint16, params map[string]any, at operation.Context) httpedge.Response {
	t.Helper()
	if params == nil {
		params = map[string]any{}
	}
	return f.wave.Dispatch(ctx, playtestRequestOp(a, mid, params, at))
}

func waveE11DDetails(t *testing.T, f waveE11DFixture, a identity.ActorContext, activityID int64) map[string]any {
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

func waveE11DReply(t *testing.T, response httpedge.Response, mid uint16) map[string]any {
	t.Helper()
	if response.HTTPStatus != http.StatusOK {
		t.Fatalf("MID %d = %d %#v", mid, response.HTTPStatus, response.Body)
	}
	replyconformance.Check(t, mid, response.Body)
	return response.Body
}

func waveE11DNumbers(t *testing.T, value any) []int64 {
	t.Helper()
	switch values := value.(type) {
	case []int64:
		return values
	case []any:
		out := make([]int64, 0, len(values))
		for _, item := range values {
			out = append(out, waveE10DNumber(t, item))
		}
		return out
	default:
		t.Fatalf("number list = %#v", value)
		return nil
	}
}

// TestEventWaveE11DNative deploys and schedules 1171 and 1055 through the same
// operator commands production uses, then drives the seven dedicated MIDs and
// the shared MID 231 claim: the decode point purchase and pick, the bingo
// reward, the scratch shuffle/scratch/group/coin/auto flow, exact replays and
// insufficient-funds rollbacks.
func TestEventWaveE11DNative(t *testing.T) {
	p := pool(t)
	revision := installed(t, p)
	// The deployed template's activation may predate the 1055 catalogue, so the
	// test activates the bundle it just installed (as the zhuge native does).
	exec(t, p, `UPDATE gxb_content_activation SET revision_id=$1, activation_version=activation_version+1, activated_at=clock_timestamp() WHERE slot='content'`, revision)
	for _, activityID := range waveE11DActivityIDs {
		extensionReset(t, p, activityID)
	}
	a := bornActor(t, p)
	f := waveE11DServices(t, p).forActor(a)
	start := time.Now().UTC().Add(-time.Hour)
	waveE8D1DeployAndSchedule(t, p, f.modules, d.Activity1171ID, "120h", start)
	waveE8D1DeployAndSchedule(t, p, f.modules, d.Activity1055ID, "7d", start)

	decode := waveE11DDetails(t, f, a, d.Activity1171ID)
	if got := len(waveE11DNumbers(t, decode["num_map"])); got != d.DecodeCells {
		t.Fatalf("1171 num_map length = %d", got)
	}
	if waveE10DNumber(t, decode["score"]) != 0 || waveE10DNumber(t, decode["energy"]) != 0 {
		t.Fatalf("1171 initial details = %#v", decode)
	}
	scratch := waveE11DDetails(t, f, a, d.Activity1055ID)
	if waveE10DNumber(t, scratch["is_wash"]) != 0 || len(waveE11DNumbers(t, scratch["card_group"])) != d.ScratchPositions {
		t.Fatalf("1055 initial details = %#v", scratch)
	}

	t.Run("1171-points-and-bingo", func(t *testing.T) {
		exec(t, p, "INSERT INTO player_currency_balances(player_id,resource_key,amount,state_version,updated_at)VALUES($1,'crystal',2000,1,clock_timestamp()) ON CONFLICT(player_id,resource_key) DO UPDATE SET amount=2000,state_version=player_currency_balances.state_version+1,updated_at=clock_timestamp()", int64(a.PlayerID))
		buyOp := op()
		buy := waveE11DReply(t, f.send(t, a, stockruntime.DecodeBuyScoreMID, nil, buyOp), stockruntime.DecodeBuyScoreMID)
		if got := waveE10DNumber(t, buy["score"]); got != 1 {
			t.Fatalf("2690 score = %d", got)
		}
		if got := crystalBalance(t, p, a); got != 2000-d.DecodeBuyPrice {
			t.Fatalf("2690 crystal = %d", got)
		}
		buyRaw, _ := json.Marshal(buy)
		replayRaw, _ := json.Marshal(waveE11DReply(t, f.send(t, a, stockruntime.DecodeBuyScoreMID, nil, buyOp), stockruntime.DecodeBuyScoreMID))
		if !bytes.Equal(buyRaw, replayRaw) {
			t.Fatalf("2690 exact replay = %s", replayRaw)
		}
		for index := 0; index < int(d.DecodePickCost)-1; index++ {
			waveE11DReply(t, f.send(t, a, stockruntime.DecodeBuyScoreMID, nil, op()), stockruntime.DecodeBuyScoreMID)
		}
		pick := waveE11DReply(t, f.send(t, a, stockruntime.DecodePickMID, map[string]any{"num": int64(2)}, op()), stockruntime.DecodePickMID)
		if got := waveE10DNumber(t, pick["score"]); got != 0 {
			t.Fatalf("2688 score = %d", got)
		}
		if waveE11DNumbers(t, pick["num_map"])[1] != 1 {
			t.Fatalf("2688 num_map = %v", pick["num_map"])
		}
		if response := f.send(t, a, stockruntime.DecodePickMID, map[string]any{"num": int64(2)}, op()); response.HTTPStatus != http.StatusConflict {
			t.Fatalf("2688 duplicate pick = %d %#v, want 409", response.HTTPStatus, response.Body)
		}

		// Complete row 1 by seeding the board and giving three distinct pendants;
		// then the MID 231 claim grants the row.
		for _, itemID := range d.DecodePendantIDs[:3] {
			exec(t, p, "INSERT INTO player_item_stacks(player_id,item_id,quantity,state_version,acquired_at,updated_at)VALUES($1,$2,1,1,clock_timestamp(),clock_timestamp()) ON CONFLICT(player_id,item_id) DO UPDATE SET quantity=1,state_version=player_item_stacks.state_version+1,updated_at=clock_timestamp()", int64(a.PlayerID), itemID)
		}
		numbers := make([]int64, d.DecodeCells)
		for cell := 2; cell <= 6; cell++ {
			numbers[cell-1] = 1
		}
		encoded, _ := json.Marshal(numbers)
		occurrence := waveE1BOccurrence(t, p, a.LogicalServerID, d.Activity1171ID)
		exec(t, p, "UPDATE player_event_claims SET award_body=jsonb_build_object('score',0,'spent_energy',0,'numbers',$3::jsonb) WHERE player_id=$1 AND occurrence_id=$2 AND period='state'", int64(a.PlayerID), occurrence, string(encoded))
		claim := waveE11DReply(t, f.claim(t, a, d.Activity1171ID, 1, op()), 231)
		if waveE11DNumbers(t, claim["is_awarded"])[0] != 1 {
			t.Fatalf("1171 is_awarded = %v", claim["is_awarded"])
		}
		if awards := waveE8AAwards(t, claim["awards"]); len(awards) != 2 {
			t.Fatalf("1171 bingo awards = %#v", claim["awards"])
		}
		if response := f.claim(t, a, d.Activity1171ID, 1, op()); response.HTTPStatus != http.StatusConflict {
			t.Fatalf("1171 second bingo claim = %d %#v, want 409", response.HTTPStatus, response.Body)
		}
	})

	t.Run("1171-decode-missions", func(t *testing.T) {
		missionActor := bornActor(t, p)
		mf := waveE11DServices(t, p).forActor(missionActor)
		exec(t, p, "INSERT INTO player_gain_events(player_id,resource,at,amount,state_version)VALUES($1,'scalar:mana',clock_timestamp(),500000,1)", int64(missionActor.PlayerID))
		details := waveE11DDetails(t, mf, missionActor, d.Activity1171ID)
		missions, ok := details["mission_list"].([]any)
		if !ok || len(missions) != d.DecodeMissionRows {
			t.Fatalf("1171 mission_list = %#v", details["mission_list"])
		}
		third, ok := missions[2].(map[string]any)
		if !ok || waveE10DNumber(t, third["mission_id"]) != 3 || waveE10DNumber(t, third["count"]) != 500000 || waveE10DNumber(t, third["is_award"]) != 1 {
			t.Fatalf("1171 mission 3 = %#v", missions[2])
		}
		if earned := waveE10DNumber(t, details["energy"]); earned != 2 {
			t.Fatalf("1171 mission energy = %d, want 2", earned)
		}

		list := waveE1BReply(t, mf.activity.Dispatch(ctx, playtestRequest(missionActor, 229, map[string]any{})))
		var listed1171 map[string]any
		for _, element := range list["list"].([]any) {
			row := element.(map[string]any)
			if waveE10DNumber(t, row["table_id"]) == d.Activity1171ID {
				listed1171 = row
			}
		}
		if listed1171 == nil {
			t.Fatalf("MID 229 does not list 1171: %#v", list["list"])
		}
		listedDetails, ok := listed1171["details"].(map[string]any)
		if !ok {
			t.Fatalf("MID 229 1171 details = %#v", listed1171["details"])
		}
		listedMissions, ok := listedDetails["mission_list"].([]any)
		if !ok || len(listedMissions) != d.DecodeMissionRows {
			t.Fatalf("MID 229 1171 mission_list = %#v", listedDetails["mission_list"])
		}
		if waveE10DNumber(t, listedDetails["energy"]) < 2 {
			t.Fatalf("MID 229 1171 energy = %v, want at least 2", listedDetails["energy"])
		}
		drawOp := op()
		draw := waveE11DReply(t, mf.send(t, missionActor, stockruntime.DecodeRandomMID, nil, drawOp), stockruntime.DecodeRandomMID)
		drawEnergy := waveE10DNumber(t, draw["energy"])
		if drawEnergy != 1 {
			t.Fatalf("2689 energy = %d, want 1 after one earned draw", drawEnergy)
		}
		drawRaw, _ := json.Marshal(draw)
		replayRaw, _ := json.Marshal(waveE11DReply(t, mf.send(t, missionActor, stockruntime.DecodeRandomMID, nil, drawOp), stockruntime.DecodeRandomMID))
		if !bytes.Equal(drawRaw, replayRaw) {
			t.Fatalf("2689 exact replay = %s", replayRaw)
		}
		afterReplay := waveE11DDetails(t, mf, missionActor, d.Activity1171ID)
		if got := waveE10DNumber(t, afterReplay["energy"]); got != 1 {
			t.Fatalf("1171 energy after replay = %d, want the replay to spend nothing", got)
		}
		waveE11DReply(t, mf.send(t, missionActor, stockruntime.DecodeRandomMID, nil, op()), stockruntime.DecodeRandomMID)
		if response := mf.send(t, missionActor, stockruntime.DecodeRandomMID, nil, op()); response.HTTPStatus != http.StatusConflict {
			t.Fatalf("2689 without earned energy = %d %#v, want 409", response.HTTPStatus, response.Body)
		}
	})

	t.Run("1055-scratch-flow", func(t *testing.T) {
		waveE11DReply(t, f.send(t, a, stockruntime.ScratchShuffleMID, nil, op()), stockruntime.ScratchShuffleMID)
		details := waveE11DDetails(t, f, a, d.Activity1055ID)
		if waveE10DNumber(t, details["is_wash"]) != 1 {
			t.Fatalf("1055 post-shuffle details = %#v", details)
		}
		firstOp := op()
		first := waveE11DReply(t, f.claim(t, a, d.Activity1055ID, 1, firstOp), 231)
		if waveE10DNumber(t, first["scratch_times"]) != 1 || waveE11DNumbers(t, first["card_pos"])[0] != 1 {
			t.Fatalf("1055 first scratch = %#v", first)
		}
		firstRaw, _ := json.Marshal(first)
		replayRaw, _ := json.Marshal(waveE11DReply(t, f.claim(t, a, d.Activity1055ID, 1, firstOp), 231))
		if !bytes.Equal(firstRaw, replayRaw) {
			t.Fatalf("1055 scratch replay = %s", replayRaw)
		}

		waveE1BReply(t, f.send(t, a, stockruntime.ScratchBuyCoinsMID, map[string]any{"id": int64(1)}, op()))
		if got := scalar(t, p, "SELECT amount FROM player_currency_balances WHERE player_id=$1 AND resource_key='lucky_coin'", int64(a.PlayerID)); got != 1 {
			t.Fatalf("1042 lucky coin balance = %d", got)
		}
		if response := f.send(t, a, stockruntime.ScratchBuyCoinsMID, map[string]any{"id": int64(1)}, op()); response.HTTPStatus != http.StatusConflict {
			t.Fatalf("1042 second free coin = %d %#v, want 409", response.HTTPStatus, response.Body)
		}
		second := waveE11DReply(t, f.claim(t, a, d.Activity1055ID, 2, op()), 231)
		if waveE10DNumber(t, second["scratch_times"]) != 2 {
			t.Fatalf("1055 second scratch = %#v", second)
		}

		auto := waveE11DReply(t, f.send(t, a, stockruntime.ScratchAutoMID, nil, op()), stockruntime.ScratchAutoMID)
		if waveE10DNumber(t, auto["auto_switch"]) != 1 {
			t.Fatalf("1043 on = %#v", auto)
		}
		auto = waveE11DReply(t, f.send(t, a, stockruntime.ScratchAutoMID, nil, op()), stockruntime.ScratchAutoMID)
		if waveE10DNumber(t, auto["auto_switch"]) != 0 {
			t.Fatalf("1043 off = %#v", auto)
		}

		exec(t, p, "INSERT INTO player_currency_balances(player_id,resource_key,amount,state_version,updated_at)VALUES($1,'crystal',100,1,clock_timestamp()) ON CONFLICT(player_id,resource_key) DO UPDATE SET amount=100,state_version=player_currency_balances.state_version+1,updated_at=clock_timestamp()", int64(a.PlayerID))
		changed := waveE11DReply(t, f.send(t, a, stockruntime.ScratchChangeGroupMID, nil, op()), stockruntime.ScratchChangeGroupMID)
		if waveE10DNumber(t, changed["scratch_times"]) != 0 || waveE10DNumber(t, changed["is_wash"]) != 1 {
			t.Fatalf("1041 details = %#v", changed)
		}
		if got := crystalBalance(t, p, a); got != 100-d.ScratchGroupPrice {
			t.Fatalf("1041 crystal = %d", got)
		}
	})

	t.Run("insufficient-funds-rollback", func(t *testing.T) {
		refusedActor := bornActor(t, p)
		refused := f.forActor(refusedActor)
		exec(t, p, "UPDATE player_currency_balances SET amount=0,state_version=state_version+1,updated_at=clock_timestamp() WHERE player_id=$1 AND resource_key='crystal'", int64(refusedActor.PlayerID))
		for _, request := range []struct {
			name string
			mid  uint16
		}{
			{name: "decode point", mid: stockruntime.DecodeBuyScoreMID},
			{name: "scratch group", mid: stockruntime.ScratchChangeGroupMID},
		} {
			if response := refused.send(t, refusedActor, request.mid, nil, op()); response.HTTPStatus != http.StatusConflict {
				t.Fatalf("%s = %d %#v, want 409", request.name, response.HTTPStatus, response.Body)
			}
		}
		// The scrub of the second scratch: the first scratch is free, the next
		// costs one lucky coin the player does not own, so it rolls back and the
		// group stays at one revealed card.
		waveE1BReply(t, refused.send(t, refusedActor, stockruntime.ScratchShuffleMID, nil, op()))
		waveE11DReply(t, refused.claim(t, refusedActor, d.Activity1055ID, 1, op()), 231)
		if response := refused.claim(t, refusedActor, d.Activity1055ID, 2, op()); response.HTTPStatus != http.StatusConflict {
			t.Fatalf("scratch cost = %d %#v, want 409", response.HTTPStatus, response.Body)
		}
		scratch := waveE11DDetails(t, refused, refusedActor, d.Activity1055ID)
		if waveE10DNumber(t, scratch["scratch_times"]) != 1 {
			t.Fatalf("1055 scratch after refusal = %#v", scratch)
		}
		occurrence := waveE1BOccurrence(t, p, refusedActor.LogicalServerID, d.Activity1055ID)
		if claims := scalar(t, p, "SELECT count(*) FROM player_event_claims WHERE player_id=$1 AND occurrence_id=$2", int64(refusedActor.PlayerID), occurrence); claims != 2 {
			t.Fatalf("scratch claims = %d after refusal, want state+first scratch", claims)
		}
		for _, activityID := range []int64{d.Activity1171ID} {
			occurrence := waveE1BOccurrence(t, p, refusedActor.LogicalServerID, activityID)
			if claims := scalar(t, p, "SELECT count(*) FROM player_event_claims WHERE player_id=$1 AND occurrence_id=$2", int64(refusedActor.PlayerID), occurrence); claims != 0 {
				t.Fatalf("activity %d claims = %d after refusals", activityID, claims)
			}
		}
	})

	t.Run("parameters", func(t *testing.T) {
		for _, testCase := range []struct {
			mid    uint16
			params map[string]any
		}{
			{mid: stockruntime.DecodePickMID, params: map[string]any{"num": int64(1)}},
			{mid: stockruntime.DecodePickMID, params: map[string]any{"num": int64(36)}},
			{mid: stockruntime.ScratchBuyCoinsMID, params: map[string]any{"id": int64(0)}},
			{mid: stockruntime.ScratchBuyCoinsMID, params: map[string]any{"id": int64(7)}},
			{mid: stockruntime.ScratchShuffleMID, params: map[string]any{"unexpected": int64(1)}},
		} {
			if response := f.send(t, a, testCase.mid, testCase.params, op()); response.HTTPStatus != http.StatusBadRequest {
				t.Fatalf("MID %d params %#v = %d %#v, want 400", testCase.mid, testCase.params, response.HTTPStatus, response.Body)
			}
		}
	})
}
