//go:build postgres

package playerdisplay_test

import (
	"net/http"
	"reflect"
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
	"gxb.local/backend/v2/internal/application/activitydirectory"
	appevents "gxb.local/backend/v2/internal/application/events"
	wavee9capp "gxb.local/backend/v2/internal/application/events/wavee9c"
	appgen "gxb.local/backend/v2/internal/application/generation"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/domain/events/wavee9c"
	"gxb.local/backend/v2/internal/domain/grant"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/domain/modes"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
	"gxb.local/backend/v2/internal/protocol/httpedge"
	"gxb.local/backend/v2/internal/protocol/replyconformance"
)

type waveE9CFixture struct {
	modules  appevents.Modules
	activity stockruntime.ActivityDispatcher
	reward   stockruntime.ActivityRewardDispatcher
	fusion   stockruntime.WaveE9CDispatcher
	exchange stockruntime.WaveE9CDispatcher
}

func waveE9CServices(t *testing.T, p *pg.Pool, actor identity.ActorContext) waveE9CFixture {
	t.Helper()
	child := func(activityID int64) *wavee9capp.Child {
		return &wavee9capp.Child{
			ActivityID: activityID, Claims: eventstore.Store{}, Gifts: eventstore.ContentGifts{},
			Costs:        appi5.MaterialCostDebiter{Store: i5store.Store{Queryer: p}, Content: contentstore.Store{Queryer: p}},
			Entitlements: extensionEntitlements(p),
		}
	}
	fusion := child(wavee9c.ElementFusionActivityID)
	pool := child(wavee9c.ConsumePoolActivityID)
	modules, err := appevents.NewModules(append(appevents.CoreModules(),
		wavee9capp.Module(fusion), wavee9capp.Module(pool))...)
	if err != nil {
		t.Fatal(err)
	}
	values := i5store.Store{Queryer: p}
	mutations := appevents.MutationRunner{
		Timed:  appgen.TimedRunner{Binder: appgen.Binder{Time: pg.AuthoritativeTime{Queryer: p}}, Runner: tx.Runner{DB: p}},
		Events: eventstore.Store{}, Fence: values, Players: i4store.PlayerRootLocker{},
		Receipts: kernelstore.Store{}, ReceiptRead: kernelstore.Reader{Queryer: p}, Modules: modules,
	}
	fusion.Mutations = &mutations
	pool.Mutations = &mutations
	claims, err := appevents.NewClaimService(appevents.ClaimService{
		Runner: tx.Runner{DB: p}, Store: eventstore.Store{}, Fence: values, Players: i4store.PlayerRootLocker{},
		Levels: i4store.PlayerDirectoryReader{}, Content: contentstore.Store{Queryer: p},
		Modules: modules, Mutations: mutations, ChoiceGrant: extensionEntitlements(p).Grant,
	})
	if err != nil {
		t.Fatal(err)
	}
	registrations := appevents.ActivityRegistrations(eventstore.Store{}, p, nil, modules,
		[]int64{wavee9c.ElementFusionActivityID, wavee9c.ConsumePoolActivityID})
	registry, err := activitydirectory.NewRegistry(registrations, nil)
	if err != nil {
		t.Fatal(err)
	}
	directory := activitydirectory.Runtime{Directory: activitydirectory.Directory{Registry: registry}, Time: pg.AuthoritativeTime{Queryer: p}}
	return waveE9CFixture{
		modules:  modules,
		activity: stockruntime.ActivityDispatcher{Authority: playtestAuthority{actor}, Service: directory, Reads: tx.Runner{DB: p}, Levels: i4store.PlayerDirectoryReader{}},
		reward:   stockruntime.ActivityRewardDispatcher{Authority: playtestAuthority{actor}, Service: claims},
		fusion:   stockruntime.WaveE9CDispatcher{Authority: playtestAuthority{actor}, Service: fusion},
		exchange: stockruntime.WaveE9CDispatcher{Authority: playtestAuthority{actor}, Service: pool},
	}
}

func waveE9CFuse(t *testing.T, f waveE9CFixture, a identity.ActorContext, fusionID int64, at operation.Context) httpedge.Response {
	t.Helper()
	return f.fusion.Dispatch(ctx, playtestRequestOp(a, 1330, map[string]any{"fusion_id": fusionID}, at))
}

func waveE9CExchange(t *testing.T, f waveE9CFixture, a identity.ActorContext, rowID int64, at operation.Context) httpedge.Response {
	t.Helper()
	return f.exchange.Dispatch(ctx, playtestRequestOp(a, 2656, map[string]any{"id": rowID}, at))
}

func waveE9CBaseInfo(t *testing.T, body map[string]any) map[string]any {
	t.Helper()
	base, ok := body["base_info"].(map[string]any)
	if !ok {
		t.Fatalf("reply has no base_info: %#v", body)
	}
	return base
}

// waveE9CAssertLevelSixAwards pins the reward activity_fusion_reward.lua row 6
// specifies: its non-zero drops column replaces the gift column for the level-6
// and post-max awards (Activity1076.lua:388-398).
func waveE9CAssertLevelSixAwards(t *testing.T, awards []map[string]any) {
	t.Helper()
	want := map[int64]int64{50005149: 1, 50001885: 1, 50001047: 1, 50001181: 1, 90001027: 1}
	if len(awards) != len(want) {
		t.Fatalf("1076 level 6 awards = %#v, want %v", awards, want)
	}
	for _, award := range awards {
		itemID := waveE8ANumber(t, award["table_id"])
		amount, expected := want[itemID]
		if !expected {
			t.Fatalf("1076 level 6 unexpected award %d in %#v", itemID, awards)
		}
		if got := waveE8ANumber(t, award["item_num"]); got != amount {
			t.Fatalf("1076 level 6 award %d x%d, want x%d", itemID, got, amount)
		}
		delete(want, itemID)
	}
}

// waveE9CRareClaim stores one draw claim whose award body carries the pool's
// super-rare item, the durable evidence the rare exchange closes on.
func waveE9CRareClaim(t *testing.T, p *pg.Pool, occurrenceID int64, player identity.PlayerID, tier int64, period, item string) {
	t.Helper()
	exec(t, p, `INSERT INTO player_event_claims(player_id,occurrence_id,tier,period,choice,claimed_at,grant_receipt,award_body,payload_version)
		VALUES($1,$2,$3,$4,1,clock_timestamp(),$5,$6::jsonb,1)`,
		int64(player), occurrenceID, tier, period, "e9c-"+period, item)
}

func waveE9COccurrenceID(t *testing.T, p *pg.Pool, activityID int64, server identity.LogicalServerID) int64 {
	t.Helper()
	var occurrenceID int64
	if err := p.QueryRow(ctx, `SELECT id FROM event_occurrences WHERE activity_id=$1 AND logical_server_id=$2 ORDER BY id DESC LIMIT 1`, activityID, int64(server)).Scan(&occurrenceID); err != nil {
		t.Fatal(err)
	}
	return occurrenceID
}

// TestEventWaveE9CNative drives Wave E9C through the real operator deploy, the
// real content revision, the shared claim ledger and both dedicated MIDs:
// 1076 fuses materials into elements, claims every reward level and its
// post-max step; 1168 buys the free, paid, eleven and ticket draws, spends the
// derived points, and replays both MIDs after the occurrence ends.
func TestEventWaveE9CNative(t *testing.T) {
	p := pool(t)
	revision := installed(t, p)
	extensionReset(t, p, wavee9c.ElementFusionActivityID)
	extensionReset(t, p, wavee9c.ConsumePoolActivityID)
	a := bornActor(t, p)
	f := waveE9CServices(t, p, a)
	start := time.Now().UTC().Add(-time.Hour)
	waveE8D1DeployAndSchedule(t, p, f.modules, wavee9c.ElementFusionActivityID, "120h", start)
	waveE8D1DeployAndSchedule(t, p, f.modules, wavee9c.ConsumePoolActivityID, "168h", start)

	// --- 1076 Element Fusion Exchange -------------------------------------
	fusionDetails := waveE2Details(t, f.activity, a, wavee9c.ElementFusionActivityID)
	if waveE8BNumber(t, fusionDetails["award_count"]) != 0 || waveE8BNumber(t, fusionDetails["element_num"]) != 0 ||
		waveE8BNumber(t, fusionDetails["element_lev"]) != 0 {
		t.Fatalf("1076 fresh details = %#v", fusionDetails)
	}
	if ids, _ := fusionDetails["fusion_ids"].(string); ids != wavee9c.FusionIDsWire() {
		t.Fatalf("1076 fusion_ids = %#v", fusionDetails["fusion_ids"])
	}
	waveE9BSeed(t, p, a, revision, "e9c-fusion-materials", []grant.Line{
		{Kind: grant.StackItem, ItemID: 50001182, Amount: 400},
		{Kind: grant.StackItem, ItemID: 50001183, Amount: 400},
		{Kind: grant.StackItem, ItemID: 50001184, Amount: 400},
	})
	requireWaveE8D1Conflict(t, f.reward, a, map[string]any{
		"activity_id": wavee9c.ElementFusionActivityID, "award_id": int64(1), "sub_award_id": int64(1),
	}, "1076 award before its level")

	material := stackQuantity(t, p, a.PlayerID, 50001182)
	fusionOp := op()
	fused := waveE9CFuse(t, f, a, 1, fusionOp)
	fusedBody := waveE1BReply(t, fused)
	if violations := (replyconformance.Checker{}).Check(1330, fusedBody); len(violations) != 0 {
		t.Fatalf("MID 1330 reply conformance: %v", violations)
	}
	fusedDetails, ok := fusedBody["details"].(map[string]any)
	if !ok || waveE8BNumber(t, fusedDetails["element_num"]) != 5 || waveE8BNumber(t, fusedDetails["award_count"]) != 0 {
		t.Fatalf("1076 fusion details = %#v", fusedBody["details"])
	}
	if got := material - stackQuantity(t, p, a.PlayerID, 50001182); got != 3 {
		t.Fatalf("1076 fusion 1 consumed %d of 50001182, want 3", got)
	}
	replay := waveE9CFuse(t, f, a, 1, fusionOp)
	if replay.HTTPStatus != http.StatusOK || !reflect.DeepEqual(replay.Body, fused.Body) {
		t.Fatalf("MID 1330 exact replay status=%d body=%#v first=%#v", replay.HTTPStatus, replay.Body, fused.Body)
	}
	if got := material - stackQuantity(t, p, a.PlayerID, 50001182); got != 3 {
		t.Fatalf("MID 1330 replay consumed again: %d", got)
	}

	// Fusion 13 adds 15 elements; twenty-one runs take the 5 collected so far
	// to 320, past the last threshold (310).
	for index := 0; index < 21; index++ {
		waveE1BReply(t, waveE9CFuse(t, f, a, 13, op()))
	}
	fusionDetails = waveE2Details(t, f.activity, a, wavee9c.ElementFusionActivityID)
	if waveE8BNumber(t, fusionDetails["element_num"]) != 320 || waveE8BNumber(t, fusionDetails["element_lev"]) != wavee9c.FusionMaxLevel {
		t.Fatalf("1076 collected details = %#v", fusionDetails)
	}

	for awardID := int64(1); awardID <= wavee9c.FusionMaxLevel; awardID++ {
		params := map[string]any{"activity_id": wavee9c.ElementFusionActivityID, "award_id": awardID, "sub_award_id": int64(1)}
		status, reply := waveE2Claim(t, f.reward, a, op(), params)
		if status != http.StatusOK {
			t.Fatalf("1076 award %d: %d %#v", awardID, status, reply)
		}
		replyconformance.Check(t, 231, reply)
		awards := waveE8AAwards(t, reply["awards"])
		if len(awards) == 0 {
			t.Fatalf("1076 award %d granted nothing", awardID)
		}
		if awardID == wavee9c.FusionMaxLevel {
			waveE9CAssertLevelSixAwards(t, awards)
		}
	}
	fusionDetails = waveE2Details(t, f.activity, a, wavee9c.ElementFusionActivityID)
	if waveE8BNumber(t, fusionDetails["award_count"]) != wavee9c.FusionMaxLevel {
		t.Fatalf("1076 award_count = %#v", fusionDetails["award_count"])
	}

	// The first post-max award needs 410 elements; 320 is refused, six more
	// level-13 fusions reach 410.
	postMaxParams := map[string]any{"activity_id": wavee9c.ElementFusionActivityID, "award_id": int64(7), "sub_award_id": int64(1)}
	requireWaveE8D1Conflict(t, f.reward, a, postMaxParams, "1076 post-max award below 410 elements")
	for index := 0; index < 6; index++ {
		waveE1BReply(t, waveE9CFuse(t, f, a, 13, op()))
	}
	postMaxOp := op()
	postMaxStatus, postMaxReply := waveE2Claim(t, f.reward, a, postMaxOp, postMaxParams)
	if postMaxStatus != http.StatusOK {
		t.Fatalf("1076 post-max award: %d %#v", postMaxStatus, postMaxReply)
	}
	replyconformance.Check(t, 231, postMaxReply)
	postMaxAwards := waveE8AAwards(t, postMaxReply["awards"])
	if len(postMaxAwards) == 0 {
		t.Fatal("1076 post-max award granted nothing")
	}
	waveE9CAssertLevelSixAwards(t, postMaxAwards)

	// --- 1168 Consume Pool -------------------------------------------------
	exec(t, p, `INSERT INTO player_currency_balances(player_id,resource_key,amount,state_version,updated_at)
		VALUES($1,'crystal',9000,1,clock_timestamp())
		ON CONFLICT(player_id,resource_key) DO UPDATE SET amount=excluded.amount, updated_at=excluded.updated_at`, int64(a.PlayerID))
	waveE9BSeed(t, p, a, revision, "e9c-pool-ticket", []grant.Line{{Kind: grant.StackItem, ItemID: wavee9c.PoolTicketID, Amount: 1}})
	list := f.activity.Dispatch(ctx, playtestRequest(a, 229, map[string]any{}))
	listBody := waveE1BReply(t, list)
	if violations := (replyconformance.Checker{}).Check(229, listBody); len(violations) != 0 {
		t.Fatalf("MID 229 reply conformance: %v", violations)
	}
	poolDetails := waveE2Details(t, f.activity, a, wavee9c.ConsumePoolActivityID)
	base := waveE9CBaseInfo(t, poolDetails)
	limits, _ := base["buy_limit"].([]any)
	if waveE8BNumber(t, base["free_times"]) != 1 || waveE8BNumber(t, base["point"]) != 0 ||
		waveE8BNumber(t, base["special_times"]) != 0 || len(limits) != wavee9c.ExchangeRowCount() {
		t.Fatalf("1168 fresh base_info = %#v", base)
	}

	crystals := waveE8I1ACrystals(t, p, a.PlayerID)
	freeOp := op()
	freeStatus, freeReply := waveE2Claim(t, f.reward, a, freeOp, map[string]any{"activity_id": wavee9c.ConsumePoolActivityID, "award_id": int64(1)})
	if freeStatus != http.StatusOK {
		t.Fatalf("1168 free draw: %d %#v", freeStatus, freeReply)
	}
	replyconformance.Check(t, 231, freeReply)
	if awards := waveE8AAwards(t, freeReply["awards"]); len(awards) == 0 {
		t.Fatal("1168 free draw granted nothing")
	}
	freeBase := waveE9CBaseInfo(t, freeReply)
	if waveE8BNumber(t, freeBase["free_times"]) != 0 || waveE8BNumber(t, freeBase["point"]) != 10 {
		t.Fatalf("1168 free draw base_info = %#v", freeBase)
	}
	if got := waveE8I1ACrystals(t, p, a.PlayerID); got != crystals {
		t.Fatalf("1168 free draw spent crystals: %d -> %d", crystals, got)
	}
	freeReplay := f.reward.Dispatch(ctx, playtestRequestOp(a, 231, map[string]any{"activity_id": wavee9c.ConsumePoolActivityID, "award_id": int64(1)}, freeOp))
	if freeReplay.HTTPStatus != http.StatusOK || !reflect.DeepEqual(freeReplay.Body, freeReply) {
		t.Fatalf("1168 free draw replay status=%d body=%#v first=%#v", freeReplay.HTTPStatus, freeReplay.Body, freeReply)
	}

	paidStatus, paidReply := waveE2Claim(t, f.reward, a, op(), map[string]any{"activity_id": wavee9c.ConsumePoolActivityID, "award_id": int64(1)})
	if paidStatus != http.StatusOK {
		t.Fatalf("1168 paid single draw: %d %#v", paidStatus, paidReply)
	}
	if got := waveE8I1ACrystals(t, p, a.PlayerID); got != crystals-wavee9c.PoolSinglePrice {
		t.Fatalf("1168 paid single draw crystals = %d, want %d", got, crystals-wavee9c.PoolSinglePrice)
	}

	elevenStatus, elevenReply := waveE2Claim(t, f.reward, a, op(), map[string]any{"activity_id": wavee9c.ConsumePoolActivityID, "award_id": int64(2)})
	if elevenStatus != http.StatusOK {
		t.Fatalf("1168 eleven draw: %d %#v", elevenStatus, elevenReply)
	}
	if awards := waveE8AAwards(t, elevenReply["awards"]); len(awards) < int(wavee9c.PoolElevenDraws) {
		t.Fatalf("1168 eleven draw awards = %d", len(awards))
	}
	if got := waveE8I1ACrystals(t, p, a.PlayerID); got != crystals-wavee9c.PoolSinglePrice-wavee9c.PoolElevenPrice {
		t.Fatalf("1168 eleven draw crystals = %d", got)
	}
	if got := waveE8BNumber(t, waveE9CBaseInfo(t, elevenReply)["point"]); got != 130 {
		t.Fatalf("1168 point after draws = %d, want 130", got)
	}

	ticketStatus, ticketReply := waveE2Claim(t, f.reward, a, op(), map[string]any{"activity_id": wavee9c.ConsumePoolActivityID, "award_id": int64(3)})
	if ticketStatus != http.StatusOK {
		t.Fatalf("1168 ticket draw: %d %#v", ticketStatus, ticketReply)
	}
	if got := stackQuantity(t, p, a.PlayerID, wavee9c.PoolTicketID); got != 0 {
		t.Fatalf("1168 ticket left = %d", got)
	}
	if got := waveE8BNumber(t, waveE9CBaseInfo(t, ticketReply)["point"]); got != 140 {
		t.Fatalf("1168 point after ticket = %d, want 140", got)
	}

	exchangeOp := op()
	exchange := waveE9CExchange(t, f, a, 11, exchangeOp)
	exchangeBody := waveE1BReply(t, exchange)
	if violations := (replyconformance.Checker{}).Check(2656, exchangeBody); len(violations) != 0 {
		t.Fatalf("MID 2656 reply conformance: %v", violations)
	}
	exchangeBase := waveE9CBaseInfo(t, exchangeBody)
	exchangeLimits, _ := exchangeBase["buy_limit"].([]any)
	if waveE8BNumber(t, exchangeBase["point"]) != 40 || len(exchangeLimits) != wavee9c.ExchangeRowCount() ||
		waveE8BNumber(t, exchangeLimits[10]) != 1 {
		t.Fatalf("1168 exchange base_info = %#v", exchangeBase)
	}
	if awards := waveE8AAwards(t, exchangeBody["awards"]); len(awards) == 0 {
		t.Fatal("1168 exchange granted nothing")
	}
	exchangeReplay := waveE9CExchange(t, f, a, 11, exchangeOp)
	if exchangeReplay.HTTPStatus != http.StatusOK || !reflect.DeepEqual(exchangeReplay.Body, exchange.Body) {
		t.Fatalf("MID 2656 exact replay status=%d body=%#v first=%#v", exchangeReplay.HTTPStatus, exchangeReplay.Body, exchange.Body)
	}

	// The super-rare is the draw pool's first item; a stored draw body carrying
	// it closes the rare exchange while the same-priced normal row stays open.
	occurrenceID := waveE9COccurrenceID(t, p, wavee9c.ConsumePoolActivityID, a.LogicalServerID)
	waveE9CRareClaim(t, p, occurrenceID, a.PlayerID, 1, "draw:900", `{"awards":[{"table_id":50001799,"item_num":1}]}`)
	for ordinal := int64(901); ordinal <= 905; ordinal++ {
		waveE9CRareClaim(t, p, occurrenceID, a.PlayerID, 2, wavee9c.DrawPeriod(ordinal), `{"awards":[]}`)
	}
	poolDetails = waveE2Details(t, f.activity, a, wavee9c.ConsumePoolActivityID)
	base = waveE9CBaseInfo(t, poolDetails)
	if waveE8BNumber(t, base["special_times"]) == 0 || waveE8BNumber(t, base["point"]) < 549 {
		t.Fatalf("1168 simulated rare base_info = %#v", base)
	}
	rareRefused := waveE9CExchange(t, f, a, 1, op())
	if rareRefused.HTTPStatus != http.StatusConflict {
		t.Fatalf("1168 rare exchange after a win status=%d body=%#v", rareRefused.HTTPStatus, rareRefused.Body)
	}
	normal := waveE9CExchange(t, f, a, 2, op())
	normalBody := waveE1BReply(t, normal)
	if awards := waveE8AAwards(t, normalBody["awards"]); len(awards) == 0 {
		t.Fatal("1168 normal exchange granted nothing")
	}

	// --- post-end exact replays -------------------------------------------
	ended := time.Now().UTC().Add(-time.Minute)
	exec(t, p, `UPDATE event_occurrences SET ends_at=$1, claim_until=$1 WHERE activity_id=$2 AND logical_server_id=$3`,
		ended, wavee9c.ConsumePoolActivityID, int64(a.LogicalServerID))
	exec(t, p, `UPDATE event_occurrences SET ends_at=$1, claim_until=$1 WHERE activity_id=$2 AND logical_server_id=$3`,
		ended, wavee9c.ElementFusionActivityID, int64(a.LogicalServerID))
	postEndFusion := waveE9CFuse(t, f, a, 1, fusionOp)
	if postEndFusion.HTTPStatus != http.StatusOK || !reflect.DeepEqual(postEndFusion.Body, fused.Body) {
		t.Fatalf("post-end MID 1330 replay status=%d body=%#v first=%#v", postEndFusion.HTTPStatus, postEndFusion.Body, fused.Body)
	}
	postEndExchange := waveE9CExchange(t, f, a, 11, exchangeOp)
	if postEndExchange.HTTPStatus != http.StatusOK || !reflect.DeepEqual(postEndExchange.Body, exchange.Body) {
		t.Fatalf("post-end MID 2656 replay status=%d body=%#v first=%#v", postEndExchange.HTTPStatus, postEndExchange.Body, exchange.Body)
	}
	postEndClaim := f.reward.Dispatch(ctx, playtestRequestOp(a, 231, postMaxParams, postMaxOp))
	if postEndClaim.HTTPStatus != http.StatusOK || !reflect.DeepEqual(postEndClaim.Body, postMaxReply) {
		t.Fatalf("post-end MID 231 replay status=%d body=%#v first=%#v", postEndClaim.HTTPStatus, postEndClaim.Body, postMaxReply)
	}
}

// waveE9CSeedDrawClaims writes count tier-1 paid-draw claims so a test can
// cross the 1000-row claim page without spending crystals.
func waveE9CSeedDrawClaims(t *testing.T, p *pg.Pool, player identity.PlayerID, occurrenceID, count int64) {
	t.Helper()
	if _, err := p.Raw().Exec(ctx, `INSERT INTO player_event_claims(player_id,occurrence_id,tier,period,choice,claimed_at,grant_receipt,award_body,payload_version)
SELECT $1,$2,1,'draw:'||g,1,clock_timestamp(),'e9c-seed:'||g,'{"awards":[]}'::jsonb,1 FROM generate_series(1,$3) g`, int64(player), occurrenceID, count); err != nil {
		t.Fatal(err)
	}
}

// TestEventWaveE9CPoolClaimPageNative proves the 1168 draw ordinal is the
// unbounded claim count: after 1000 seeded draw claims the next two paid draws
// still settle distinct draw periods and spend their crystals, and the exchange
// reads its ledger past the claim page.
func TestEventWaveE9CPoolClaimPageNative(t *testing.T) {
	p := pool(t)
	installed(t, p)
	extensionReset(t, p, wavee9c.ConsumePoolActivityID)
	a := bornActor(t, p)
	f := waveE9CServices(t, p, a)
	waveE8D1DeployAndSchedule(t, p, f.modules, wavee9c.ConsumePoolActivityID, "168h", time.Now().UTC().Add(-time.Hour))
	occurrenceID := waveE9COccurrenceID(t, p, wavee9c.ConsumePoolActivityID, a.LogicalServerID)
	waveE9CSeedDrawClaims(t, p, a.PlayerID, occurrenceID, 1000)
	exec(t, p, `INSERT INTO player_currency_balances(player_id,resource_key,amount,state_version,updated_at)
		VALUES($1,'crystal',2000,1,clock_timestamp())
		ON CONFLICT(player_id,resource_key) DO UPDATE SET amount=excluded.amount, updated_at=excluded.updated_at`, int64(a.PlayerID))

	freeStatus, freeReply := waveE2Claim(t, f.reward, a, op(), map[string]any{"activity_id": wavee9c.ConsumePoolActivityID, "award_id": int64(1)})
	if freeStatus != http.StatusOK {
		t.Fatalf("1168 free draw: %d %#v", freeStatus, freeReply)
	}
	if got := waveE8BNumber(t, waveE9CBaseInfo(t, freeReply)["point"]); got != 10010 {
		t.Fatalf("point after 1000 seeds and the free draw = %d, want 10010", got)
	}
	crystals := waveE8I1ACrystals(t, p, a.PlayerID)
	for draw := 1; draw <= 2; draw++ {
		status, reply := waveE2Claim(t, f.reward, a, op(), map[string]any{"activity_id": wavee9c.ConsumePoolActivityID, "award_id": int64(1)})
		if status != http.StatusOK {
			t.Fatalf("1168 paid draw %d past the claim page: %d %#v", draw, status, reply)
		}
		replyconformance.Check(t, 231, reply)
	}
	if got := waveE8I1ACrystals(t, p, a.PlayerID); got != crystals-2*wavee9c.PoolSinglePrice {
		t.Fatalf("two paid draws spent %d crystals, want %d", crystals-got, 2*wavee9c.PoolSinglePrice)
	}
	details := waveE2Details(t, f.activity, a, wavee9c.ConsumePoolActivityID)
	if got := waveE8BNumber(t, waveE9CBaseInfo(t, details)["point"]); got != 10030 {
		t.Fatalf("point after 1003 draws = %d, want 10030", got)
	}
	var drawClaims int64
	if err := p.QueryRow(ctx, `SELECT COUNT(*) FROM player_event_claims WHERE player_id=$1 AND occurrence_id=$2 AND period LIKE 'draw:%'`, int64(a.PlayerID), occurrenceID).Scan(&drawClaims); err != nil {
		t.Fatal(err)
	}
	if drawClaims != 1002 {
		t.Fatalf("draw claim rows = %d, want 1002 distinct ordinals", drawClaims)
	}

	exchange := waveE9CExchange(t, f, a, 1, op())
	if exchange.HTTPStatus != http.StatusOK {
		t.Fatalf("1168 exchange past the claim page: %d %#v", exchange.HTTPStatus, exchange.Body)
	}
	replyconformance.Check(t, 2656, exchange.Body)
	exchangeBase := waveE9CBaseInfo(t, exchange.Body)
	limits, _ := exchangeBase["buy_limit"].([]any)
	if waveE8BNumber(t, exchangeBase["point"]) != 10030-549 || len(limits) != wavee9c.ExchangeRowCount() || waveE8BNumber(t, limits[0]) != 1 {
		t.Fatalf("1168 exchange base_info = %#v", exchangeBase)
	}
}

// TestEventWaveE9CCrossDayNative proves the 1168 free draw resets at the 05:00
// GMT+8 rollover while the earlier day's free draw keeps its points and its
// rare win. Authoritative time cannot move backwards, so Day 1 is a seeded
// ledger row; the Day 2 details and free claim run through production.
func TestEventWaveE9CCrossDayNative(t *testing.T) {
	p := pool(t)
	installed(t, p)
	extensionReset(t, p, wavee9c.ConsumePoolActivityID)
	a := bornActor(t, p)
	f := waveE9CServices(t, p, a)
	waveE8D1DeployAndSchedule(t, p, f.modules, wavee9c.ConsumePoolActivityID, "168h", time.Now().UTC().Add(-time.Hour))
	occurrenceID := waveE9COccurrenceID(t, p, wavee9c.ConsumePoolActivityID, a.LogicalServerID)
	dayOne := "day:" + strconv.FormatInt(modes.Day(time.Now().UTC())-1, 10)
	waveE9CRareClaim(t, p, occurrenceID, a.PlayerID, 1, dayOne, `{"awards":[{"table_id":50001799,"item_num":1}]}`)

	base := waveE9CBaseInfo(t, waveE2Details(t, f.activity, a, wavee9c.ConsumePoolActivityID))
	if waveE8BNumber(t, base["free_times"]) != 1 || waveE8BNumber(t, base["point"]) != 10 ||
		waveE8BNumber(t, base["special_times"]) != 1 {
		t.Fatalf("day 2 base_info = %#v, want free_times=1 point=10 special_times=1", base)
	}
	crystals := waveE8I1ACrystals(t, p, a.PlayerID)
	status, reply := waveE2Claim(t, f.reward, a, op(), map[string]any{"activity_id": wavee9c.ConsumePoolActivityID, "award_id": int64(1)})
	if status != http.StatusOK {
		t.Fatalf("day 2 free draw: %d %#v", status, reply)
	}
	replyconformance.Check(t, 231, reply)
	base = waveE9CBaseInfo(t, reply)
	if waveE8BNumber(t, base["free_times"]) != 0 || waveE8BNumber(t, base["point"]) != 20 ||
		waveE8BNumber(t, base["special_times"]) < 1 {
		t.Fatalf("day 2 free draw base_info = %#v, want free_times=0 point=20 special_times>=1", base)
	}
	if got := waveE8I1ACrystals(t, p, a.PlayerID); got != crystals {
		t.Fatalf("day 2 free draw spent crystals: %d -> %d", crystals, got)
	}
}
