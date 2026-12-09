package anniversarygacha

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	appevents "gxb.local/backend/v2/internal/application/events"
	"gxb.local/backend/v2/internal/application/generation"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/domain/character"
	"gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/anniversarygacha"
	"gxb.local/backend/v2/internal/domain/grant"
	"gxb.local/backend/v2/internal/domain/identity"
	domainsummon "gxb.local/backend/v2/internal/domain/summon"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

type testTx struct{}

func (testTx) QueryRow(context.Context, string, ...any) tx.Row             { return testRow{} }
func (testTx) Exec(context.Context, string, ...any) (tx.CommandTag, error) { return testTag(1), nil }
func (testTx) Commit(context.Context) error                                { return nil }
func (testTx) Rollback(context.Context) error                              { return nil }

type testRow struct{}

func (testRow) Scan(...any) error { return errors.New("unexpected scan") }

type testTag int64

func (tag testTag) RowsAffected() int64 { return int64(tag) }

type fakeStore struct {
	state d.State
	found bool
	saved d.State
}

func (f *fakeStore) ReadAnniversaryGachaStateTx(context.Context, tx.Queryer, int64, identity.PlayerID) (d.State, bool, error) {
	return f.state, f.found, nil
}

func (f *fakeStore) LockAnniversaryGachaStateTx(context.Context, tx.Tx, int64, identity.PlayerID, d.State, time.Time) (d.State, error) {
	return f.state, nil
}

func (f *fakeStore) SaveAnniversaryGachaStateTx(_ context.Context, _ tx.Tx, _ int64, _ identity.PlayerID, state d.State, _ time.Time) error {
	f.saved, f.state = state, state
	return nil
}

func (f *fakeStore) PurgeAnniversaryGachaSettledTx(context.Context, tx.Tx, time.Time, int) (int64, error) {
	return 0, nil
}

type fakeLogins struct{ days int64 }

func (f fakeLogins) LoginDaysTx(context.Context, tx.Queryer, identity.PlayerID, int64) (int64, error) {
	return f.days, nil
}

type fakeFacts struct {
	medals int64
	byTime func(from, to time.Time) int64
}

func (f fakeFacts) SumFactDeltaTx(_ context.Context, _ tx.Queryer, _ identity.PlayerID, _ string, from, to time.Time) (int64, error) {
	if f.byTime != nil {
		return f.byTime(from, to), nil
	}
	return f.medals, nil
}

type fakeChargeCoins struct{ coins int64 }

func (f fakeChargeCoins) PlayerChargeCoinCountTx(context.Context, tx.Queryer, identity.PlayerID, time.Time, time.Time, int64) (int64, error) {
	return f.coins, nil
}

type fakeGrant struct {
	calls int
	lines []grant.Line
}

func (f *fakeGrant) SettleGrantTx(_ context.Context, _ tx.Tx, _ identity.ActorContext, plan grant.Plan, _ operation.Context, _ appi5.GrantTxOptions) (appi5.GrantResult, error) {
	f.calls++
	f.lines = append([]grant.Line(nil), plan.Lines...)
	return appi5.GrantResult{}, nil
}

type fakeExchange struct {
	calls int
	cost  appi5.MaterialCost
	lines []grant.Line
}

func (f *fakeExchange) PrepareMaterialExchangeGrantTx(_ context.Context, _ tx.Tx, _ identity.ActorContext, request appi5.MaterialExchangeRequest, _ operation.Context) (*appi5.PreparedMaterialExchange, error) {
	f.calls++
	f.cost = request.Cost
	f.lines = append([]grant.Line(nil), request.Restoration.Lines...)
	return &appi5.PreparedMaterialExchange{}, nil
}

func (f *fakeExchange) ApplyMaterialExchangeTx(context.Context, tx.Tx, *appi5.PreparedMaterialExchange) (appi5.MaterialExchangeResult, error) {
	return appi5.MaterialExchangeResult{}, nil
}

func scopeAt(t *testing.T, at time.Time) appevents.MutationScope {
	t.Helper()
	var id ids.UUID
	id[15] = 9
	timed, err := generation.NewTimedOperation(operation.Context{ID: id, StartedAt: at}, at)
	if err != nil {
		t.Fatal(err)
	}
	end := at.Add(time.Hour)
	return appevents.MutationScope{
		Tx: testTx{}, Actor: identity.ActorContext{PlayerID: 100001, LogicalServerID: 1}, TimedOperation: timed,
		Occurrence: events.Occurrence{ID: 55, LogicalServerID: 1, ActivityID: d.ActivityID, StartsAt: at.Add(-time.Hour), EndsAt: &end},
		Definition: appevents.DefinitionRecord{ActivityID: d.ActivityID, ContentRevision: "content",
			Body: events.Definition{ActivityID: d.ActivityID, Revision: 1, Archetype: events.ArchetypeMinigame}},
		ContentRevision: "content", GrantOperation: operation.Context{ID: id, StartedAt: at},
	}
}

type fakeHeroContent struct{}

func (fakeHeroContent) HeroNormalSummonTx(_ context.Context, _ tx.Queryer, _ string, itemID int64) (character.HeroNormalSummonPolicy, error) {
	return character.HeroNormalSummonPolicy{Template: character.HeroAcquisitionTemplate{TableID: itemID, OriginTableID: itemID}}, nil
}

type fakeHeroes struct{}

func (fakeHeroes) LockStoryRosterTx(context.Context, tx.Tx, identity.PlayerID) error { return nil }

func (fakeHeroes) OwnsOriginTx(context.Context, tx.Tx, identity.PlayerID, int64) (bool, error) {
	return false, nil
}

func (fakeHeroes) AwardStoryPartnerTx(_ context.Context, _ tx.Tx, playerID identity.PlayerID, itemID int64, _ string, _ operation.Context) (character.Hero, *character.CollectionAdmissionProof, error) {
	return character.Hero{PlayerID: playerID, TableID: itemID, OriginTableID: itemID},
		&character.CollectionAdmissionProof{Player: playerID, OriginTableID: itemID}, nil
}

type fakeFragments struct{}

func (fakeFragments) HeroFragmentsTx(context.Context, tx.Queryer, string, int64) ([2]int64, error) {
	return [2]int64{9000001, 30}, nil
}

func fakeHeroWire(hero character.Hero) (map[string]any, error) {
	return map[string]any{"table_id": hero.TableID, "item_num": int64(1)}, nil
}

func newChild() (*Child, *fakeStore, *fakeExchange) {
	store := &fakeStore{}
	exchange := &fakeExchange{}
	return &Child{
		Store: store, Logins: fakeLogins{days: 3}, Facts: fakeFacts{medals: 300}, ChargeCoins: fakeChargeCoins{coins: 2},
		Grant: appevents.ChoiceGrant{Grants: &fakeGrant{}, Exchange: exchange, HeroContent: fakeHeroContent{},
			Heroes: fakeHeroes{}, Fragments: fakeFragments{}, HeroWire: fakeHeroWire},
	}, store, exchange
}

type tradingCardRateFake struct {
	rate int64
	err  error
}

func (f tradingCardRateFake) GachaponTradingCardsTx(context.Context, tx.Queryer, string) (int64, error) {
	return f.rate, f.err
}

func summonCoinAwards(awards []map[string]any) []map[string]any {
	var out []map[string]any
	for _, award := range awards {
		if award["table_id"] == int64(-1) {
			out = append(out, award)
		}
	}
	return out
}

// TestPullPaysTradingCardsInThePullTransaction proves the 1187 pull settles
// rate*pulls summon_coin with its drops and appends the client's award entry.
func TestPullPaysTradingCardsInThePullTransaction(t *testing.T) {
	at := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	child, _, _ := newChild()
	child.TradingCards = tradingCardRateFake{rate: 1}
	result, err := child.ClaimRewardTx(context.Background(), scopeAt(t, at), appevents.RewardRequest{ActivityID: d.ActivityID, SubAwardID: 1})
	if err != nil {
		t.Fatal(err)
	}
	coins := summonCoinAwards(result.Awards)
	if len(result.Awards) != 2 || len(coins) != 1 || coins[0]["item_num"] != int64(1) || coins[0]["type"] != domainsummon.TradingCardResourceKey {
		t.Fatalf("one pull awards = %#v", result.Awards)
	}
	settled := child.Grant.Grants.(*fakeGrant)
	if amount := summonCoinLines(settled.lines); amount != 1 {
		t.Fatalf("one pull settled %d summon_coin, want 1", amount)
	}

	child, store, _ := newChild()
	child.Logins = fakeLogins{days: 10}
	child.Facts = fakeFacts{}
	child.ChargeCoins = fakeChargeCoins{}
	child.TradingCards = tradingCardRateFake{rate: 1}
	result, err = child.ClaimRewardTx(context.Background(), scopeAt(t, at), appevents.RewardRequest{ActivityID: d.ActivityID, SubAwardID: 2})
	if err != nil {
		t.Fatal(err)
	}
	coins = summonCoinAwards(result.Awards)
	if len(result.Awards) != 11 || len(coins) != 1 || coins[0]["item_num"] != int64(10) || store.saved.Draws != 10 {
		t.Fatalf("ten pull awards = %#v draws = %d", result.Awards, store.saved.Draws)
	}
	if amount := summonCoinLines(child.Grant.Grants.(*fakeGrant).lines); amount != 10 {
		t.Fatalf("ten pull settled %d summon_coin, want 10", amount)
	}

	child, _, _ = newChild()
	child.TradingCards = tradingCardRateFake{}
	result, err = child.ClaimRewardTx(context.Background(), scopeAt(t, at), appevents.RewardRequest{ActivityID: d.ActivityID, SubAwardID: 1})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Awards) != 1 || len(summonCoinAwards(result.Awards)) != 0 || summonCoinLines(child.Grant.Grants.(*fakeGrant).lines) != 0 {
		t.Fatalf("a zero rate paid %#v", result.Awards)
	}

	child, _, _ = newChild()
	child.TradingCards = tradingCardRateFake{err: errors.New("summon content unavailable")}
	if _, err = child.ClaimRewardTx(context.Background(), scopeAt(t, at), appevents.RewardRequest{ActivityID: d.ActivityID, SubAwardID: 1}); err == nil {
		t.Fatal("an unavailable summon rate did not refuse the pull")
	}
}

func summonCoinLines(lines []grant.Line) int64 {
	var amount int64
	for _, line := range lines {
		if line.Kind == grant.ScalarCurrency && line.ResourceKey == domainsummon.TradingCardResourceKey {
			amount += line.Amount
		}
	}
	return amount
}

func TestDetailsSumCoinsAndShowThePity(t *testing.T) {
	at := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	child, store, _ := newChild()
	store.found = true
	store.state = d.State{Draws: 62, Claimed: 1}
	body, err := child.DetailsTx(context.Background(), testTx{}, 100001, scopeAt(t, at).Occurrence, at)
	if err != nil {
		t.Fatal(err)
	}
	if body["server_time"] != at.Unix() {
		t.Fatalf("server_time = %#v", body["server_time"])
	}
	// 3 login + 2 medal + 2 charge - 62 draws leaves nothing.
	if body["times"] != int64(0) {
		t.Fatalf("times = %#v", body["times"])
	}
	record := body["record_info"].(map[string]any)
	if record["cur_num"] != int64(2) || record["record"] != int64(0) {
		t.Fatalf("record_info = %#v", record)
	}
}

func TestExactDetailsRefusesAnUnpinnedRevision(t *testing.T) {
	at := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	child, _, _ := newChild()
	scope := scopeAt(t, at)
	definition := scope.Definition
	definition.ContentRevision = ""
	if _, err := child.ExactDetailsTx(context.Background(), testTx{}, 100001, scope.Occurrence, definition, at); !errors.Is(err, appevents.ErrCatalogueMissing) {
		t.Fatalf("unpinned revision err = %v", err)
	}
}

func TestPullOnceConsumesACoinAndRepliesRecordInfo(t *testing.T) {
	at := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	child, store, exchange := newChild()
	result, err := child.ClaimRewardTx(context.Background(), scopeAt(t, at), appevents.RewardRequest{ActivityID: d.ActivityID, HasAward: false, SubAwardID: 1})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Awards) != 1 || result.RecordInfo == nil || result.RecordInfo.CurNum != 1 {
		t.Fatalf("result = %#v", result)
	}
	if store.saved.Draws != 1 {
		t.Fatalf("saved draws = %d", store.saved.Draws)
	}
	if exchange.calls != 0 {
		t.Fatalf("a free pull went through the priced settler: %d", exchange.calls)
	}
}

func TestTenPullTakesOnlyTheRemainingCoins(t *testing.T) {
	at := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	child, store, _ := newChild()
	child.Logins = fakeLogins{days: 5}
	child.Facts = fakeFacts{}
	child.ChargeCoins = fakeChargeCoins{}
	result, err := child.ClaimRewardTx(context.Background(), scopeAt(t, at), appevents.RewardRequest{ActivityID: d.ActivityID, SubAwardID: 2})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Awards) != 5 || store.saved.Draws != 5 {
		t.Fatalf("awards = %d draws = %d, want 5/5", len(result.Awards), store.saved.Draws)
	}
}

func TestPullWithoutACoinIsRefused(t *testing.T) {
	at := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	child, _, _ := newChild()
	child.Logins = fakeLogins{}
	child.Facts = fakeFacts{}
	child.ChargeCoins = fakeChargeCoins{}
	if _, err := child.ClaimRewardTx(context.Background(), scopeAt(t, at), appevents.RewardRequest{ActivityID: d.ActivityID, SubAwardID: 1}); !errors.Is(err, appevents.ErrClaimRejected) {
		t.Fatalf("no coin err = %v", err)
	}
}

func TestPullRefusesAnAwardBearingRequest(t *testing.T) {
	at := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	child, _, _ := newChild()
	for _, request := range []appevents.RewardRequest{
		{ActivityID: d.ActivityID, HasAward: true, AwardID: 1},
		{ActivityID: d.ActivityID, SubAwardID: 3},
		{ActivityID: d.ActivityID, SubAwardID: 1, Choice: 2},
		{ActivityID: d.ActivityID, SubAwardID: 1, ChoiceIDs: []int64{1}},
	} {
		if _, err := child.ClaimRewardTx(context.Background(), scopeAt(t, at), request); !errors.Is(err, appevents.ErrClaimMalformed) {
			t.Fatalf("request %#v err = %v", request, err)
		}
	}
}

func TestClaimGiftNeedsSixtyPulls(t *testing.T) {
	at := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	child, store, _ := newChild()
	if _, err := child.claimGift(context.Background(), scopeAt(t, at)); !errors.Is(err, appevents.ErrClaimRejected) {
		t.Fatalf("early gift err = %v", err)
	}
	store.state = d.State{Draws: 60}
	raw, err := child.claimGift(context.Background(), scopeAt(t, at))
	if err != nil {
		t.Fatal(err)
	}
	if store.saved.Claimed != 1 {
		t.Fatalf("claimed = %d", store.saved.Claimed)
	}
	var reply map[string]any
	if err := json.Unmarshal(raw, &reply); err != nil {
		t.Fatal(err)
	}
	if len(reply["awards"].([]any)) != 1 || reply["record_info"].(map[string]any)["record"] != float64(0) {
		t.Fatalf("reply = %#v", reply)
	}
}

func TestMedalCoinsDoNotCarryAcrossDaysAndCapAtOnePerDay(t *testing.T) {
	// 05:00 GMT+8 is 21:00 UTC. Span two game days:
	// day 1: [2026-12-03 22:00Z .. 2026-12-04 21:00Z)
	// day 2: [2026-12-04 21:00Z .. 2026-12-05 12:00Z)
	startsAt := time.Date(2026, 12, 3, 22, 0, 0, 0, time.UTC)
	at := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	end := at.Add(24 * time.Hour)
	occ := events.Occurrence{ID: 55, LogicalServerID: 1, ActivityID: d.ActivityID, StartsAt: startsAt, EndsAt: &end}
	def := appevents.DefinitionRecord{ActivityID: d.ActivityID, ContentRevision: "content",
		Body: events.Definition{ActivityID: d.ActivityID, Revision: 1, Archetype: events.ArchetypeMinigame}}

	// Case 1: 100 medals on day 1 + 50 medals on day 2 => 0 coins (no cross-day carryover).
	child, _, _ := newChild()
	child.Logins = fakeLogins{days: 0}
	child.ChargeCoins = fakeChargeCoins{coins: 0}
	dayBoundary := time.Date(2026, 12, 4, 21, 0, 0, 0, time.UTC)
	child.Facts = fakeFacts{byTime: func(from, to time.Time) int64 {
		if to.Equal(dayBoundary) || to.Before(dayBoundary) {
			return 100
		}
		return 50
	}}
	det, err := child.ExactDetailsTx(context.Background(), testTx{}, 100001, occ, def, at)
	if err != nil {
		t.Fatal(err)
	}
	if det["times"] != int64(0) {
		t.Fatalf("cross-day 100+50 times = %v, want 0", det["times"])
	}

	// Case 2: 300 medals on day 1 + 0 on day 2 => 1 coin (capped at 1 per day).
	child.Facts = fakeFacts{byTime: func(from, to time.Time) int64 {
		if to.Equal(dayBoundary) || to.Before(dayBoundary) {
			return 300
		}
		return 0
	}}
	det, err = child.ExactDetailsTx(context.Background(), testTx{}, 100001, occ, def, at)
	if err != nil {
		t.Fatal(err)
	}
	if det["times"] != int64(1) {
		t.Fatalf("single-day 300 times = %v, want 1", det["times"])
	}

	// Case 3: 150 medals on day 1 + 150 medals on day 2 => 2 coins.
	child.Facts = fakeFacts{byTime: func(from, to time.Time) int64 {
		return 150
	}}
	det, err = child.ExactDetailsTx(context.Background(), testTx{}, 100001, occ, def, at)
	if err != nil {
		t.Fatal(err)
	}
	if det["times"] != int64(2) {
		t.Fatalf("two qualifying days times = %v, want 2", det["times"])
	}
}
