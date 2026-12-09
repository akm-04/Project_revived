//go:build postgres

package playerdisplay_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"gxb.local/backend/v2/internal/adapters/postgres"
	"gxb.local/backend/v2/internal/adapters/postgres/characterstore"
	"gxb.local/backend/v2/internal/adapters/postgres/commerceprivilegestore"
	"gxb.local/backend/v2/internal/adapters/postgres/contentstore"
	"gxb.local/backend/v2/internal/adapters/postgres/eventstore"
	"gxb.local/backend/v2/internal/adapters/postgres/i4store"
	"gxb.local/backend/v2/internal/adapters/postgres/i5store"
	"gxb.local/backend/v2/internal/adapters/stockruntime"
	"gxb.local/backend/v2/internal/application/activitydirectory"
	appevents "gxb.local/backend/v2/internal/application/events"
	appwavee9b "gxb.local/backend/v2/internal/application/events/wavee9b"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/domain/events/wavee9b"
	"gxb.local/backend/v2/internal/domain/grant"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/tx"
)

var waveE9BActivityIDs = []int64{
	wavee9b.ZhangheDollActivityID,
	wavee9b.MultiskinActivityID,
	wavee9b.MysteryGiftActivityID,
	wavee9b.ChargeSkinActivityID,
	wavee9b.HeroExchangeActivityID,
}

func waveE9BModules(t *testing.T, p *postgres.Pool) appevents.Modules {
	t.Helper()
	child := func(activityID int64) *appwavee9b.Child {
		return &appwavee9b.Child{
			ActivityID: activityID,
			Claims:     eventstore.Store{}, Gifts: eventstore.ContentGifts{},
			Charges: commerceprivilegestore.Store{}, Heroes: contentstore.Store{Queryer: p},
			Roster:     characterstore.Store{Queryer: p},
			Stacks:     i5store.Store{Queryer: p},
			Skins:      characterstore.Store{Queryer: p},
			Appearance: contentstore.Store{Queryer: p},
			Rewards:    eventstore.ContentCatalogue{},
			Costs:      appi5.MaterialCostDebiter{Store: i5store.Store{Queryer: p}, Content: contentstore.Store{Queryer: p}},
			Entitlements: appevents.Entitlements{
				Claims: eventstore.Store{},
				Grant:  extensionEntitlements(p).Grant,
			},
		}
	}
	modules, err := appevents.NewModules(append(appevents.CoreModules(),
		appwavee9b.Module(child(wavee9b.ZhangheDollActivityID)),
		appwavee9b.Module(child(wavee9b.MultiskinActivityID)),
		appwavee9b.Module(child(wavee9b.MysteryGiftActivityID)),
		appwavee9b.Module(child(wavee9b.ChargeSkinActivityID)),
		appwavee9b.Module(child(wavee9b.HeroExchangeActivityID)))...)
	if err != nil {
		t.Fatal(err)
	}
	return modules
}

func waveE9BActivity(t *testing.T, p *postgres.Pool, a identity.ActorContext, modules appevents.Modules) stockruntime.ActivityDispatcher {
	t.Helper()
	registrations := appevents.ActivityRegistrations(eventstore.Store{}, p, nil, modules, waveE9BActivityIDs)
	registry, err := activitydirectory.NewRegistry(registrations, nil)
	if err != nil {
		t.Fatal(err)
	}
	runtime := activitydirectory.Runtime{Directory: activitydirectory.Directory{Registry: registry}, Time: postgres.AuthoritativeTime{Queryer: p}}
	return stockruntime.ActivityDispatcher{Authority: playtestAuthority{a}, Service: runtime, Reads: tx.Runner{DB: p}, Levels: i4store.PlayerDirectoryReader{}}
}

func waveE9BSeed(t *testing.T, p *postgres.Pool, a identity.ActorContext, revision, key string, lines []grant.Line) {
	t.Helper()
	transaction, err := p.Begin(ctx, tx.Options{})
	if err != nil {
		t.Fatal(err)
	}
	plan := grant.Plan{
		PlayerID: a.PlayerID,
		Source:   grant.SourceIdentity{Domain: "test", Operation: "seed", BusinessKey: key, Occurrence: key, PolicyVersion: "TEST_V1"},
		Lines:    lines,
	}
	if _, err := compositeI5(p).SettleGrantTx(ctx, transaction, a, plan, opPinned(revision), appi5.GrantTxOptions{AllowOverflowMail: true}); err != nil {
		_ = transaction.Rollback(ctx)
		t.Fatalf("seed grant %s: %v", key, err)
	}
	if err := transaction.Commit(ctx); err != nil {
		t.Fatal(err)
	}
}

func waveE9BHeroOwned(t *testing.T, p *postgres.Pool, a identity.ActorContext, heroID int64) bool {
	t.Helper()
	heroes, err := (characterstore.Store{Queryer: p}).ListHeroesTx(ctx, p, a.PlayerID)
	if err != nil {
		t.Fatal(err)
	}
	for _, hero := range heroes {
		if hero.PartnerID == heroID || hero.TableID == heroID || hero.OriginTableID == heroID {
			return true
		}
	}
	return false
}

// TestEventWaveE9BNative drives all five Wave E9B activities through the real
// operator deploy, the real content revision, the real charge ledger and the
// shared claim ledger.
func TestEventWaveE9BNative(t *testing.T) {
	p := pool(t)
	revision := installed(t, p)
	for _, activityID := range waveE9BActivityIDs {
		extensionReset(t, p, activityID)
	}
	a := bornActor(t, p)
	modules := waveE9BModules(t, p)
	now := time.Now().UTC()
	for _, spec := range []struct {
		activityID int64
		start      time.Time
	}{
		{wavee9b.ZhangheDollActivityID, now.Add(-time.Hour)},
		{wavee9b.MultiskinActivityID, now.Add(-time.Hour)},
		{wavee9b.MysteryGiftActivityID, now.Add(-25 * time.Hour)},
		{wavee9b.ChargeSkinActivityID, now.Add(-time.Hour)},
		{wavee9b.HeroExchangeActivityID, now.Add(-time.Hour)},
	} {
		waveE8D1DeployAndSchedule(t, p, modules, spec.activityID, "7d", spec.start)
	}
	activity := waveE9BActivity(t, p, a, modules)
	service := extensionClaims(t, p, modules)
	reward := stockruntime.ActivityRewardDispatcher{Authority: playtestAuthority{a}, Service: service}

	if !service.DailyClaimAvailable(wavee9b.MysteryGiftActivityID) {
		t.Fatal("1212 must accept a no-award MID 231 request")
	}
	for _, activityID := range waveE9BActivityIDs {
		if activityID != wavee9b.MysteryGiftActivityID && service.DailyClaimAvailable(activityID) {
			t.Fatalf("%d must require its award_id", activityID)
		}
	}

	// --- 1135 Find Gambler Doll -------------------------------------------
	dollDetails := waveE2Details(t, activity, a, wavee9b.ZhangheDollActivityID)
	dollVector := waveE9BVector(t, dollDetails["is_awarded"])
	if len(dollVector) != 22 || dollVector[0] != 0 || dollVector[10] != 0 {
		t.Fatalf("1135 fresh details = %#v", dollDetails)
	}
	waveE9BSeed(t, p, a, revision, "e9b-dolls", []grant.Line{{Kind: grant.StackItem, ItemID: wavee9b.DollItemID, Amount: 1000}})
	itemBefore := stackQuantity(t, p, a.PlayerID, 20001492)
	requireWaveE8D1ClaimOK(t, reward, a, map[string]any{"activity_id": int64(1135), "award_id": int64(8), "sub_award_id": int64(1)}, "1135 row 8")
	if got := stackQuantity(t, p, a.PlayerID, 20001492) - itemBefore; got != 1 {
		t.Fatalf("1135 row 8 granted %d of 20001492", got)
	}
	stackBefore := stackQuantity(t, p, a.PlayerID, 50001375)
	for _, quantity := range []int64{3, 2} {
		requireWaveE8D1ClaimOK(t, reward, a, map[string]any{"activity_id": int64(1135), "award_id": int64(11), "sub_award_id": quantity}, "1135 row 11")
	}
	if got := stackQuantity(t, p, a.PlayerID, 50001375) - stackBefore; got != 5 {
		t.Fatalf("1135 row 11 granted %d of 50001375, want 5", got)
	}
	requireWaveE8D1Conflict(t, reward, a, map[string]any{"activity_id": int64(1135), "award_id": int64(11), "sub_award_id": int64(1)}, "1135 row 11 limit")
	if waveE9BHeroOwned(t, p, a, 10001271) {
		t.Fatal("1135 row 1 hero already owned before the purchase")
	}
	heroParams := map[string]any{"activity_id": int64(1135), "award_id": int64(1), "sub_award_id": int64(1)}
	heroOp := op()
	heroStatus, heroReply := waveE2Claim(t, reward, a, heroOp, heroParams)
	heroRaw, _ := json.Marshal(heroReply)
	if heroStatus != http.StatusOK {
		t.Fatalf("1135 hero purchase: %d %#v", heroStatus, heroReply)
	}
	if !waveE9BHeroOwned(t, p, a, 10001271) {
		t.Fatal("1135 hero purchase did not grant hero 10001271")
	}
	if body, _ := requireWaveE8D1ClaimOK(t, reward, a, map[string]any{"activity_id": int64(1135), "award_id": int64(13), "sub_award_id": int64(1)}, "1135 unlimited row"); body["base_info"] == nil {
		t.Fatalf("1135 unlimited reply = %#v, want base_info", body)
	}
	replayStatus, replayReply := waveE2Claim(t, reward, a, heroOp, heroParams)
	replayRaw, _ := json.Marshal(replayReply)
	if replayStatus != http.StatusOK || !bytes.Equal(heroRaw, replayRaw) {
		t.Fatalf("1135 exact replay: %d %#v", replayStatus, replayReply)
	}
	dollDetails = waveE2Details(t, activity, a, wavee9b.ZhangheDollActivityID)
	dollVector = waveE9BVector(t, dollDetails["is_awarded"])
	if dollVector[0] != 1 || dollVector[7] != 1 || dollVector[10] != 5 {
		t.Fatalf("1135 claimed details = %#v", dollDetails)
	}

	// --- 1139 Multi-Skin Discount -----------------------------------------
	requireWaveE8D1Conflict(t, reward, a, map[string]any{"activity_id": int64(1139), "award_id": int64(1)}, "1139 without points")
	tapRecharge(t, p, revision, a, 80001024, uuid().String())
	waveE9BSeed(t, p, a, revision, "e9b-coupon", []grant.Line{{Kind: grant.StackItem, ItemID: wavee9b.NormalDiscountItemID, Amount: 1}})
	skinBefore := stackQuantity(t, p, a.PlayerID, 50005134)
	skinParams := map[string]any{"activity_id": int64(1139), "award_id": int64(1), "sub_award_id": wavee9b.NormalDiscountItemID}
	skinOp := op()
	skinStatus, skinReply := waveE2Claim(t, reward, a, skinOp, skinParams)
	skinRaw, _ := json.Marshal(skinReply)
	if skinStatus != http.StatusOK {
		t.Fatalf("1139 discounted purchase: %d %#v", skinStatus, skinReply)
	}
	if got := stackQuantity(t, p, a.PlayerID, 50005134) - skinBefore; got != 1 {
		t.Fatalf("1139 granted %d of 50005134", got)
	}
	if got := stackQuantity(t, p, a.PlayerID, wavee9b.NormalDiscountItemID); got != 0 {
		t.Fatalf("1139 coupon left %d", got)
	}
	base, _ := skinReply["base_info"].(map[string]any)
	if waveE9BNumber(t, base["point"]) != 13000-2022 {
		t.Fatalf("1139 base_info = %#v, want point %d", base, 13000-2022)
	}
	skinStatus, skinReplay := waveE2Claim(t, reward, a, skinOp, skinParams)
	skinReplayRaw, _ := json.Marshal(skinReplay)
	if skinStatus != http.StatusOK || !bytes.Equal(skinRaw, skinReplayRaw) {
		t.Fatalf("1139 exact replay: %d %#v", skinStatus, skinReplay)
	}
	skinDetails := waveE2Details(t, activity, a, wavee9b.MultiskinActivityID)
	skinBase, _ := skinDetails["base_info"].(map[string]any)
	if waveE9BNumber(t, skinBase["point"]) != 13000-2022 {
		t.Fatalf("1139 claimed details = %#v", skinDetails)
	}
	// A fresh full-price purchase of the same skin is refused: the item is
	// already in the backpack and its entitlement active (Activity1139.lua:341-351).
	requireWaveE8D1Conflict(t, reward, a, map[string]any{"activity_id": int64(1139), "award_id": int64(1)}, "1139 owned skin")

	// --- 1212 Mystery Gift ------------------------------------------------
	mysteryDetails := waveE2Details(t, activity, a, wavee9b.MysteryGiftActivityID)
	if mysteryDetails["create_time"] == nil || waveE9BNumber(t, mysteryDetails["is_award"]) != 0 {
		t.Fatalf("1212 fresh details = %#v", mysteryDetails)
	}
	giftStackBefore := stackQuantity(t, p, a.PlayerID, 50001538)
	mysteryOp := op()
	mysteryStatus, mysteryReply := waveE2Claim(t, reward, a, mysteryOp, map[string]any{"activity_id": int64(1212)})
	mysteryRaw, _ := json.Marshal(mysteryReply)
	if mysteryStatus != http.StatusOK {
		t.Fatalf("1212 claim: %d %#v", mysteryStatus, mysteryReply)
	}
	if got := stackQuantity(t, p, a.PlayerID, 50001538) - giftStackBefore; got != 10 {
		t.Fatalf("1212 granted %d of 50001538, want 10", got)
	}
	if !waveE9BHeroOwned(t, p, a, 10001160) {
		t.Fatal("1212 did not grant hero 10001160")
	}
	mysteryStatus, mysteryReplay := waveE2Claim(t, reward, a, mysteryOp, map[string]any{"activity_id": int64(1212)})
	mysteryReplayRaw, _ := json.Marshal(mysteryReplay)
	if mysteryStatus != http.StatusOK || !bytes.Equal(mysteryRaw, mysteryReplayRaw) {
		t.Fatalf("1212 exact replay: %d %#v", mysteryStatus, mysteryReplay)
	}
	mysteryDetails = waveE2Details(t, activity, a, wavee9b.MysteryGiftActivityID)
	if waveE9BNumber(t, mysteryDetails["is_award"]) != 1 || waveE9BNumber(t, mysteryDetails["is_awarded"]) != 1 {
		t.Fatalf("1212 claimed details = %#v", mysteryDetails)
	}

	// --- 1230 Charge Skin Rerun -------------------------------------------
	tapRecharge(t, p, revision, a, 80001024, uuid().String())
	chargeDetails := waveE2Details(t, activity, a, wavee9b.ChargeSkinActivityID)
	if waveE9BNumber(t, chargeDetails["charge"]) < wavee9b.ChargeSkinThreshold || waveE9BNumber(t, chargeDetails["is_awarded"]) != 0 {
		t.Fatalf("1230 charged details = %#v", chargeDetails)
	}
	chargeSkinBefore := stackQuantity(t, p, a.PlayerID, 50001887)
	chargeOp := op()
	chargeStatus, chargeReply := waveE2Claim(t, reward, a, chargeOp, map[string]any{"activity_id": int64(1230), "award_id": int64(1)})
	chargeRaw, _ := json.Marshal(chargeReply)
	if chargeStatus != http.StatusOK {
		t.Fatalf("1230 claim: %d %#v", chargeStatus, chargeReply)
	}
	if got := stackQuantity(t, p, a.PlayerID, 50001887) - chargeSkinBefore; got != 1 {
		t.Fatalf("1230 granted %d of 50001887", got)
	}
	if !waveE9BHeroOwned(t, p, a, 10001095) {
		t.Fatal("1230 did not grant hero 10001095")
	}
	chargeStatus, chargeReplay := waveE2Claim(t, reward, a, chargeOp, map[string]any{"activity_id": int64(1230), "award_id": int64(1)})
	chargeReplayRaw, _ := json.Marshal(chargeReplay)
	if chargeStatus != http.StatusOK || !bytes.Equal(chargeRaw, chargeReplayRaw) {
		t.Fatalf("1230 exact replay: %d %#v", chargeStatus, chargeReplay)
	}
	chargeDetails = waveE2Details(t, activity, a, wavee9b.ChargeSkinActivityID)
	if waveE9BNumber(t, chargeDetails["is_awarded"]) != 1 {
		t.Fatalf("1230 claimed details = %#v", chargeDetails)
	}

	// --- 1087 EN SX Hero Exchange -----------------------------------------
	waveE9BSeed(t, p, a, revision, "e9b-source-stone", []grant.Line{{Kind: grant.StackItem, ItemID: 40001092, Amount: 4}})
	exchangeParams := map[string]any{
		"activity_id": int64(1087), "award_id": int64(10001092),
		"choice_ids": int64(4), "sub_award_id": int64(10001100),
	}
	requireWaveE8D1Conflict(t, reward, a, exchangeParams, "1087 source hero not owned")
	if got := stackQuantity(t, p, a.PlayerID, 40001092); got != 4 {
		t.Fatalf("1087 refused exchange debited %d source stones", 4-got)
	}
	bornHero(t, p, a, revision, 10001092, 9001)
	exchangeOp := op()
	exchangeStatus, exchangeReply := waveE2Claim(t, reward, a, exchangeOp, exchangeParams)
	exchangeRaw, _ := json.Marshal(exchangeReply)
	if exchangeStatus != http.StatusOK {
		t.Fatalf("1087 exchange: %d %#v", exchangeStatus, exchangeReply)
	}
	if waveE9BNumber(t, exchangeReply["exchange_stone_num"]) != 2 {
		t.Fatalf("1087 reply = %#v, want exchange_stone_num=2", exchangeReply)
	}
	if got := stackQuantity(t, p, a.PlayerID, 40001092); got != 0 {
		t.Fatalf("1087 source stones left %d", got)
	}
	if got := stackQuantity(t, p, a.PlayerID, 40001100); got != 2 {
		t.Fatalf("1087 target stones = %d, want 2", got)
	}
	exchangeStatus, exchangeReplay := waveE2Claim(t, reward, a, exchangeOp, exchangeParams)
	exchangeReplayRaw, _ := json.Marshal(exchangeReplay)
	if exchangeStatus != http.StatusOK || !bytes.Equal(exchangeRaw, exchangeReplayRaw) {
		t.Fatalf("1087 exact replay: %d %#v", exchangeStatus, exchangeReplay)
	}
	requireWaveE8D1Conflict(t, reward, a, map[string]any{
		"activity_id": int64(1087), "award_id": int64(10001092),
		"choice_ids": int64(3), "sub_award_id": int64(10001100),
	}, "1087 odd stone count")
	requireWaveE8D1Conflict(t, reward, a, map[string]any{
		"activity_id": int64(1087), "award_id": int64(10001092),
		"choice_ids": int64(2), "sub_award_id": int64(10001092),
	}, "1087 same hero")
}

func waveE9BNumber(t *testing.T, value any) int64 {
	t.Helper()
	switch number := value.(type) {
	case int64:
		return number
	case int:
		return int64(number)
	case float64:
		return int64(number)
	case json.Number:
		parsed, err := number.Int64()
		if err != nil {
			t.Fatalf("bad json.Number %q: %v", number, err)
		}
		return parsed
	default:
		t.Fatalf("not a number: %#v", value)
		return 0
	}
}

func waveE9BVector(t *testing.T, value any) []int64 {
	t.Helper()
	list, ok := value.([]any)
	if !ok {
		t.Fatalf("not a list: %#v", value)
	}
	out := make([]int64, 0, len(list))
	for _, element := range list {
		out = append(out, waveE9BNumber(t, element))
	}
	return out
}
