//go:build postgres

package playerdisplay_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"strconv"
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
	appevents "gxb.local/backend/v2/internal/application/events"
	appwavee11f "gxb.local/backend/v2/internal/application/events/wavee11f"
	appgen "gxb.local/backend/v2/internal/application/generation"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/wavee11f"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/domain/modes"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
	"gxb.local/backend/v2/internal/protocol/httpedge"
	"gxb.local/backend/v2/internal/protocol/replyconformance"
)

var waveE11FActivityIDs = []int64{d.ActivityGiftPushID, d.ActivityTutorID}

type waveE11FFixture struct {
	modules  appevents.Modules
	write    stockruntime.WaveE11FDispatcher
	read     stockruntime.WaveE11FReadDispatcher
	giftPush *appwavee11f.Child
	tutor    *appwavee11f.Child
}

func waveE11FServices(t *testing.T, p *pg.Pool) waveE11FFixture {
	t.Helper()
	content := contentstore.Store{Queryer: p}
	child := func(activityID int64) *appwavee11f.Child {
		return &appwavee11f.Child{
			ActivityID: activityID, Claims: eventstore.Store{},
			Costs:        appi5.MaterialCostDebiter{Store: i5store.Store{Queryer: p}, Content: content},
			Charges:      commerceprivilegestore.Store{},
			Scalars:      i5store.Store{Queryer: p},
			Occurrences:  eventstore.Store{},
			Clock:        pg.AuthoritativeTime{Queryer: p},
			Reads:        tx.Runner{DB: p},
			Entitlements: extensionEntitlements(p),
		}
	}
	giftPush := child(d.ActivityGiftPushID)
	tutor := child(d.ActivityTutorID)
	modules, err := appevents.NewModules(appwavee11f.Module(giftPush), appwavee11f.Module(tutor))
	if err != nil {
		t.Fatal(err)
	}
	mutations := appevents.MutationRunner{
		Timed:  appgen.TimedRunner{Binder: appgen.Binder{Time: pg.AuthoritativeTime{Queryer: p}}, Runner: tx.Runner{DB: p}},
		Events: eventstore.Store{}, Fence: i5store.Store{Queryer: p}, Players: i4store.PlayerRootLocker{},
		Receipts: kernelstore.Store{}, ReceiptRead: kernelstore.Reader{Queryer: p}, Modules: modules,
	}
	giftPush.Mutations = &mutations
	tutor.Mutations = &mutations
	return waveE11FFixture{
		modules:  modules,
		write:    stockruntime.WaveE11FDispatcher{GiftPush: giftPush, Tutor: tutor},
		read:     stockruntime.WaveE11FReadDispatcher{GiftPush: giftPush, Tutor: tutor},
		giftPush: giftPush,
		tutor:    tutor,
	}
}

func (f waveE11FFixture) forActor(a identity.ActorContext) waveE11FFixture {
	authority := playtestAuthority{a}
	f.write.Authority = authority
	f.read.Authority = authority
	return f
}

type waveE11FDispatcher interface {
	Dispatch(context.Context, httpedge.DispatchRequest) httpedge.Response
}

func waveE11FSend(t *testing.T, dispatcher waveE11FDispatcher, a identity.ActorContext, mid uint16, params map[string]any, op operation.Context) httpedge.Response {
	t.Helper()
	return dispatcher.Dispatch(ctx, playtestRequestOp(a, mid, params, op))
}

func waveE11FCondition(t *testing.T, value any) int64 {
	t.Helper()
	info, ok := value.(map[string]any)
	if !ok {
		t.Fatalf("condition_info = %#v", value)
	}
	return waveE10CNumber(t, info["condition_16"])
}

func waveE11FGiftInfos(t *testing.T, value any) map[int64]int64 {
	t.Helper()
	infos, ok := value.([]any)
	if !ok {
		t.Fatalf("gift_infos = %#v", value)
	}
	out := make(map[int64]int64, len(infos))
	for _, entry := range infos {
		info, ok := entry.(map[string]any)
		if !ok {
			t.Fatalf("gift info = %#v", entry)
		}
		out[waveE10CNumber(t, info["gift_id"])] = waveE10CNumber(t, info["push_time"])
	}
	return out
}

// waveE11FTutorCoin reads the canonical tutor_coin scalar; an absent row is 0.
func waveE11FTutorCoin(t *testing.T, p *pg.Pool, player identity.PlayerID) int64 {
	t.Helper()
	var amount int64
	if err := p.QueryRow(context.Background(), `SELECT COALESCE((SELECT amount FROM player_currency_balances WHERE player_id=$1 AND resource_key='tutor_coin'),0)`, int64(player)).Scan(&amount); err != nil {
		t.Fatalf("tutor_coin balance: %v", err)
	}
	return amount
}

func waveE11FCampaign(t *testing.T, body map[string]any, campaignID int64) map[string]any {
	t.Helper()
	infos, ok := body["campaign_infos"].(map[string]any)
	if !ok {
		t.Fatalf("campaign_infos = %#v", body["campaign_infos"])
	}
	info, ok := infos[strconv.FormatInt(campaignID, 10)].(map[string]any)
	if !ok {
		t.Fatalf("campaign %d = %#v", campaignID, infos[strconv.FormatInt(campaignID, 10)])
	}
	return info
}

func TestEventWaveE11FNative(t *testing.T) {
	p := pool(t)
	installed(t, p)
	for _, activityID := range waveE11FActivityIDs {
		extensionReset(t, p, activityID)
	}
	a := bornActor(t, p)
	f := waveE11FServices(t, p).forActor(a)
	start := time.Now().UTC().Add(-time.Hour)
	waveE8D1DeployAndSchedule(t, p, f.modules, d.ActivityGiftPushID, "7d", start)
	waveE8D1DeployAndSchedule(t, p, f.modules, d.ActivityTutorID, "7d", start)

	t.Run("1222-push-click-condition", func(t *testing.T) {
		occurrenceID := waveE10HOccurrence(t, p, d.ActivityGiftPushID)
		details, err := f.giftPush.DetailsTx(ctx, p, a.PlayerID, events.Occurrence{ID: occurrenceID, ActivityID: d.ActivityGiftPushID}, time.Now().UTC())
		if err != nil {
			t.Fatal(err)
		}
		if got := waveE11FCondition(t, details["condition_info"]); got != 0 {
			t.Fatalf("initial condition_16 = %d", got)
		}
		if infos := waveE11FGiftInfos(t, details["gift_infos"]); len(infos) != 0 {
			t.Fatalf("initial gift_infos = %#v", infos)
		}

		pushOp := op()
		push := waveE11FSend(t, f.write, a, stockruntime.GiftPushNewMID, map[string]any{"gift_id": int64(90003016)}, pushOp)
		waveE1BReply(t, push)
		replay := waveE11FSend(t, f.write, a, stockruntime.GiftPushNewMID, map[string]any{"gift_id": int64(90003016)}, pushOp)
		replayBody := waveE1BReply(t, replay)
		pushRaw, _ := json.Marshal(push.Body)
		replayRaw, _ := json.Marshal(replayBody)
		if !bytes.Equal(pushRaw, replayRaw) {
			t.Fatalf("2993 replay = %#v, want %#v", replayBody, push.Body)
		}
		if got := waveE10HClaimCount(t, p, int64(a.PlayerID), occurrenceID, d.GiftPushPushPeriod); got != 1 {
			t.Fatalf("push rows after replay = %d", got)
		}
		// A second push of the same offer under a new operation stays one row.
		waveE1BReply(t, waveE11FSend(t, f.write, a, stockruntime.GiftPushNewMID, map[string]any{"gift_id": int64(90003016)}, op()))
		waveE1BReply(t, waveE11FSend(t, f.write, a, stockruntime.GiftPushNewMID, map[string]any{"gift_id": int64(90003017)}, op()))
		if got := waveE10HClaimCount(t, p, int64(a.PlayerID), occurrenceID, d.GiftPushPushPeriod); got != 2 {
			t.Fatalf("push rows = %d, want 2", got)
		}
		if response := waveE11FSend(t, f.write, a, stockruntime.GiftPushNewMID, map[string]any{"gift_id": int64(90003010)}, op()); response.HTTPStatus != http.StatusBadRequest {
			t.Fatalf("unknown charge id = %d %#v, want 400", response.HTTPStatus, response.Body)
		}

		clickOp := op()
		waveE1BReply(t, waveE11FSend(t, f.write, a, stockruntime.GiftPushNewClickMID, map[string]any{"gift_id": int64(90003016)}, clickOp))
		waveE1BReply(t, waveE11FSend(t, f.write, a, stockruntime.GiftPushNewClickMID, map[string]any{"gift_id": int64(90003016)}, clickOp))
		if got := waveE10HClaimCount(t, p, int64(a.PlayerID), occurrenceID, d.GiftPushClickPeriod); got != 1 {
			t.Fatalf("click rows = %d, want 1", got)
		}

		conditionOp := op()
		waveE1BReply(t, waveE11FSend(t, f.write, a, stockruntime.GiftPushConditionCountMID, map[string]any{"condition": int64(16), "count": int64(2)}, conditionOp))
		waveE1BReply(t, waveE11FSend(t, f.write, a, stockruntime.GiftPushConditionCountMID, map[string]any{"condition": int64(16), "count": int64(2)}, conditionOp))
		if got := waveE10HClaimCount(t, p, int64(a.PlayerID), occurrenceID, d.GiftPushConditionPeriod); got != 2 {
			t.Fatalf("condition rows after replay = %d", got)
		}
		waveE1BReply(t, waveE11FSend(t, f.write, a, stockruntime.GiftPushConditionCountMID, map[string]any{"condition": int64(16), "count": int64(1)}, op()))
		if response := waveE11FSend(t, f.write, a, stockruntime.GiftPushConditionCountMID, map[string]any{"condition": int64(17), "count": int64(1)}, op()); response.HTTPStatus != http.StatusBadRequest {
			t.Fatalf("condition 17 = %d %#v, want 400", response.HTTPStatus, response.Body)
		}

		info := waveE1BReply(t, waveE11FSend(t, f.read, a, stockruntime.GiftPushInfoMID, map[string]any{}, op()))
		replyconformance.Check(t, stockruntime.GiftPushInfoMID, info)
		if got := waveE11FCondition(t, info["condition_info"]); got != 3 {
			t.Fatalf("2995 condition_16 = %d, want 3", got)
		}
		details, err = f.giftPush.DetailsTx(ctx, p, a.PlayerID, events.Occurrence{ID: occurrenceID, ActivityID: d.ActivityGiftPushID}, time.Now().UTC())
		if err != nil {
			t.Fatal(err)
		}
		if got := waveE11FCondition(t, details["condition_info"]); got != 3 {
			t.Fatalf("details condition_16 = %d, want 3", got)
		}
		infos := waveE11FGiftInfos(t, details["gift_infos"])
		if len(infos) != 2 || infos[90003016] == 0 || infos[90003017] == 0 {
			t.Fatalf("details gift_infos = %#v", infos)
		}

		// A purchase of the pushed product during the offer window removes that
		// offer from a reconnect details projection, exactly as the client's
		// recharge handler removes it locally (GiftPush.lua:311-319).
		exec(t, p, "INSERT INTO commerce_charge_events(event_id,player_id,logical_server_id,charge_id,qualifying_diamonds,at,operation_id)VALUES(gen_random_uuid(),$1,$2,90003016,1999,$3,gen_random_uuid())",
			int64(a.PlayerID), int64(a.LogicalServerID), time.Now().UTC())
		details, err = f.giftPush.DetailsTx(ctx, p, a.PlayerID, events.Occurrence{ID: occurrenceID, ActivityID: d.ActivityGiftPushID}, time.Now().UTC())
		if err != nil {
			t.Fatal(err)
		}
		infos = waveE11FGiftInfos(t, details["gift_infos"])
		if _, ok := infos[90003016]; ok {
			t.Fatalf("purchased offer reappeared in gift_infos: %#v", infos)
		}
		if _, ok := infos[90003017]; !ok {
			t.Fatalf("unpurchased offer disappeared from gift_infos: %#v", infos)
		}
	})

	t.Run("1184-attempts-and-daily-reset", func(t *testing.T) {
		occurrenceID := waveE10HOccurrence(t, p, d.ActivityTutorID)
		info := waveE1BReply(t, waveE11FSend(t, f.read, a, stockruntime.TutorInfoMID, map[string]any{}, op()))
		replyconformance.Check(t, stockruntime.TutorInfoMID, info)
		infos, ok := info["campaign_infos"].(map[string]any)
		if !ok || len(infos) != len(d.TutorCampaigns) {
			t.Fatalf("2755 campaign_infos = %#v", info["campaign_infos"])
		}
		for _, campaign := range d.TutorCampaigns {
			row := waveE11FCampaign(t, info, campaign.ID)
			if waveE10CNumber(t, row["challenge_times"]) != 0 || waveE10CNumber(t, row["star"]) != 0 ||
				waveE10CNumber(t, row["reset_hero_times"]) != 0 {
				t.Fatalf("campaign %d initial = %#v", campaign.ID, row)
			}
			if heroes, ok := row["rent_heroes"].(map[string]any); !ok || len(heroes) != 0 {
				t.Fatalf("campaign %d rent_heroes = %#v", campaign.ID, row["rent_heroes"])
			}
		}

		end := func(campaignID, star, mode int64, operationContext operation.Context) map[string]any {
			t.Helper()
			body := waveE1BReply(t, waveE11FSend(t, f.write, a, stockruntime.TutorEndCampaignMID, map[string]any{
				"campaign_id": campaignID, "star": star, "alive_num": int64(1),
				"hero_ids": []any{int64(1)}, "hero_stars": []any{int64(5)}, "mode": mode,
			}, operationContext))
			replyconformance.Check(t, stockruntime.TutorEndCampaignMID, body)
			return body
		}
		firstOp := op()
		first := end(1001, 2, d.TutorModeNormal, firstOp)
		if row, _ := first["campaign_info"].(map[string]any); waveE10CNumber(t, row["challenge_times"]) != 1 ||
			waveE10CNumber(t, row["star"]) != 2 {
			t.Fatalf("first clear campaign_info = %#v", first["campaign_info"])
		}
		awards, ok := first["awards"].([]any)
		if !ok || len(awards) != 1 {
			t.Fatalf("first clear awards = %#v", first["awards"])
		}
		if award, _ := awards[0].(map[string]any); waveE10CNumber(t, award["tutor_coin"]) != 200 {
			t.Fatalf("first clear tutor_coin = %#v, want 200", awards[0])
		}
		if got := waveE11FTutorCoin(t, p, a.PlayerID); got != 200 {
			t.Fatalf("tutor_coin balance after first clear = %d, want 200", got)
		}
		replay := end(1001, 2, d.TutorModeNormal, firstOp)
		firstRaw, _ := json.Marshal(first)
		replayRaw, _ := json.Marshal(replay)
		if !bytes.Equal(firstRaw, replayRaw) {
			t.Fatalf("2757 replay = %#v, want %#v", replay, first)
		}
		if got := waveE10HClaimCount(t, p, int64(a.PlayerID), occurrenceID, d.TutorChallengePeriod(1001)); got != 1 {
			t.Fatalf("challenge rows after replay = %d, want 1", got)
		}
		end(1001, 1, d.TutorModeNormal, op())
		end(1001, 3, d.TutorModeHard, op())
		if got := waveE10HClaimCount(t, p, int64(a.PlayerID), occurrenceID, d.TutorChallengePeriod(1001)); got != 3 {
			t.Fatalf("challenge rows = %d, want 3", got)
		}
		if got := waveE11FTutorCoin(t, p, a.PlayerID); got != 640 {
			t.Fatalf("tutor_coin after three clears = %d, want 640", got)
		}
		if response := waveE11FSend(t, f.write, a, stockruntime.TutorEndCampaignMID, map[string]any{
			"campaign_id": int64(1001), "star": int64(3), "mode": d.TutorModeNormal,
		}, op()); response.HTTPStatus != http.StatusConflict {
			t.Fatalf("fourth clear = %d %#v, want 409", response.HTTPStatus, response.Body)
		}
		if got := waveE10HClaimCount(t, p, int64(a.PlayerID), occurrenceID, d.TutorChallengePeriod(1001)); got != 3 {
			t.Fatalf("challenge rows after refusal = %d, want 3", got)
		}
		if got := waveE11FTutorCoin(t, p, a.PlayerID); got != 640 {
			t.Fatalf("tutor_coin after refusal = %d, want 640", got)
		}

		resetPeriod := d.TutorResetPeriod(1001, modes.Day(time.Now().UTC()))
		waveE8I2SetCrystal(t, p, a.PlayerID, 0)
		if response := waveE11FSend(t, f.write, a, stockruntime.TutorResetHeroMID, map[string]any{"campaign_id": int64(1001), "mode": d.TutorModeNormal}, op()); response.HTTPStatus != http.StatusConflict {
			t.Fatalf("reset without crystal = %d %#v, want 409", response.HTTPStatus, response.Body)
		}
		if got := waveE10HClaimCount(t, p, int64(a.PlayerID), occurrenceID, resetPeriod); got != 0 {
			t.Fatalf("reset rows after debit failure = %d, want 0", got)
		}
		if got := waveE1BCrystalBalance(t, p, a); got != 0 {
			t.Fatalf("crystal after failed reset = %d", got)
		}

		// 2758 fails closed without debiting crystals while rented-hero selection
		// (MID 2768) is unimplemented.
		waveE8I2SetCrystal(t, p, a.PlayerID, 1000)
		if response := waveE11FSend(t, f.write, a, stockruntime.TutorResetHeroMID, map[string]any{"campaign_id": int64(1001), "mode": d.TutorModeNormal}, op()); response.HTTPStatus != http.StatusConflict {
			t.Fatalf("reset with no rented hero = %d %#v, want 409", response.HTTPStatus, response.Body)
		}
		if got := waveE1BCrystalBalance(t, p, a); got != 1000 {
			t.Fatalf("crystal after refused reset = %d, want 1000", got)
		}
		if got := waveE10HClaimCount(t, p, int64(a.PlayerID), occurrenceID, resetPeriod); got != 0 {
			t.Fatalf("reset rows after refused reset = %d, want 0", got)
		}

		final := waveE1BReply(t, waveE11FSend(t, f.read, a, stockruntime.TutorInfoMID, map[string]any{}, op()))
		replyconformance.Check(t, stockruntime.TutorInfoMID, final)
		row := waveE11FCampaign(t, final, 1001)
		if waveE10CNumber(t, row["challenge_times"]) != 3 || waveE10CNumber(t, row["star"]) != 3 ||
			waveE10CNumber(t, row["reset_hero_times"]) != 0 {
			t.Fatalf("final campaign 1001 = %#v", row)
		}
		other := waveE11FCampaign(t, final, 1007)
		if waveE10CNumber(t, other["challenge_times"]) != 0 {
			t.Fatalf("campaign 1007 = %#v", other)
		}
	})
}
