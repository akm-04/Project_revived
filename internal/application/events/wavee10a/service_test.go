package wavee10a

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
	d "gxb.local/backend/v2/internal/domain/events/wavee10a"
	"gxb.local/backend/v2/internal/domain/grant"
	"gxb.local/backend/v2/internal/domain/identity"
	domainsummon "gxb.local/backend/v2/internal/domain/summon"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

type spendWindowEvent struct {
	at     time.Time
	amount int64
}

type spendWindowFake struct {
	events []spendWindowEvent
}

func (f spendWindowFake) SpendWindowTx(_ context.Context, _ tx.Queryer, _ identity.PlayerID, resource string, from, to time.Time) (int64, error) {
	if resource != appevents.ScalarSpendResource("crystal") {
		return 0, nil
	}
	var total int64
	for _, event := range f.events {
		if !event.at.Before(from) && event.at.Before(to) {
			total += event.amount
		}
	}
	return total, nil
}

type tradingCardRateFake struct {
	rate int64
	err  error
}

func (f tradingCardRateFake) GachaponTradingCardsTx(context.Context, tx.Queryer, string) (int64, error) {
	return f.rate, f.err
}

func TestGashaponTradingCardTokensPerRequest(t *testing.T) {
	child := Child{ActivityID: d.GashaponActivityID}
	for _, c := range []struct {
		rate  int64
		pulls int64
		want  int64
	}{{1, 1, 1}, {1, 10, 10}, {2, 10, 20}, {0, 10, 0}} {
		child.TradingCards = tradingCardRateFake{rate: c.rate}
		got, err := child.tradingCardTokens(context.Background(), nil, "content", c.pulls)
		if err != nil || got != c.want {
			t.Fatalf("rate %d x %d pulls = %d, %v; want %d", c.rate, c.pulls, got, err, c.want)
		}
	}
	if got, err := child.tradingCardTokens(context.Background(), nil, "content", 10); err != nil || got != 0 {
		t.Fatalf("a nil reader paid %d, %v", got, err)
	}
	child.TradingCards = tradingCardRateFake{err: errors.New("summon content unavailable")}
	if _, err := child.tradingCardTokens(context.Background(), nil, "content", 1); err == nil {
		t.Fatal("an unavailable summon rate was not reported")
	}
}

type gashaponTestTx struct{}

func (gashaponTestTx) QueryRow(context.Context, string, ...any) tx.Row { return gashaponTestRow{} }
func (gashaponTestTx) Exec(context.Context, string, ...any) (tx.CommandTag, error) {
	return gashaponTestTag(1), nil
}
func (gashaponTestTx) Commit(context.Context) error   { return nil }
func (gashaponTestTx) Rollback(context.Context) error { return nil }

type gashaponTestRow struct{}

func (gashaponTestRow) Scan(...any) error { return errors.New("unexpected scan") }

type gashaponTestTag int64

func (tag gashaponTestTag) RowsAffected() int64 { return int64(tag) }

type gashaponClaims struct {
	rows int
}

func (*gashaponClaims) ClaimTx(context.Context, tx.Queryer, int64, int64, int64, string) (*appevents.Claim, error) {
	return nil, nil
}

func (c *gashaponClaims) InsertClaimTx(_ context.Context, _ tx.Tx, claim appevents.Claim) (appevents.Claim, bool, error) {
	c.rows++
	return claim, true, nil
}

func (*gashaponClaims) UpdateClaimReplyTx(context.Context, tx.Tx, appevents.Claim, json.RawMessage) error {
	return nil
}

type gashaponGrant struct {
	lines []grant.Line
}

func (g *gashaponGrant) SettleGrantTx(_ context.Context, _ tx.Tx, _ identity.ActorContext, plan grant.Plan, _ operation.Context, _ appi5.GrantTxOptions) (appi5.GrantResult, error) {
	g.lines = append(g.lines, plan.Lines...)
	return appi5.GrantResult{}, nil
}

type gashaponLogins struct{ days int64 }

func (f gashaponLogins) LoginDaysTx(context.Context, tx.Queryer, identity.PlayerID, int64) (int64, error) {
	return f.days, nil
}

type gashaponCounts struct{}

func (gashaponCounts) ClaimChoiceCountsTx(context.Context, tx.Queryer, int64, int64, string) (int64, map[int]int64, error) {
	return 0, map[int]int64{}, nil
}

type gashaponFacts struct{}

func (gashaponFacts) SumFactDeltaTx(context.Context, tx.Queryer, identity.PlayerID, string, time.Time, time.Time) (int64, error) {
	return 0, nil
}

type gashaponCharges struct{}

func (gashaponCharges) PlayerChargeCoinCountTx(context.Context, tx.Queryer, identity.PlayerID, time.Time, time.Time, int64) (int64, error) {
	return 0, nil
}

type gashaponHeroes struct{}

func (gashaponHeroes) LockStoryRosterTx(context.Context, tx.Tx, identity.PlayerID) error { return nil }

func (gashaponHeroes) OwnsOriginTx(context.Context, tx.Tx, identity.PlayerID, int64) (bool, error) {
	return false, nil
}

func (gashaponHeroes) AwardStoryPartnerTx(_ context.Context, _ tx.Tx, playerID identity.PlayerID, itemID int64, _ string, _ operation.Context) (character.Hero, *character.CollectionAdmissionProof, error) {
	return character.Hero{PlayerID: playerID, TableID: itemID, OriginTableID: itemID},
		&character.CollectionAdmissionProof{Player: playerID, OriginTableID: itemID}, nil
}

type gashaponFragments struct{}

func (gashaponFragments) HeroFragmentsTx(context.Context, tx.Queryer, string, int64) ([2]int64, error) {
	return [2]int64{9000001, 30}, nil
}

func gashaponHeroWire(hero character.Hero) (map[string]any, error) {
	return map[string]any{"table_id": hero.TableID, "item_num": int64(1)}, nil
}

type gashaponHeroContentFake struct{}

func (gashaponHeroContentFake) HeroNormalSummonTx(_ context.Context, _ tx.Queryer, _ string, itemID int64) (character.HeroNormalSummonPolicy, error) {
	return character.HeroNormalSummonPolicy{Template: character.HeroAcquisitionTemplate{TableID: itemID, OriginTableID: itemID}}, nil
}

func gashaponScope(t *testing.T, activityID int64, at time.Time) appevents.MutationScope {
	t.Helper()
	var id ids.UUID
	id[15] = 7
	timed, err := generation.NewTimedOperation(operation.Context{ID: id, StartedAt: at}, at)
	if err != nil {
		t.Fatal(err)
	}
	end := at.Add(time.Hour)
	return appevents.MutationScope{
		Tx: gashaponTestTx{}, Actor: identity.ActorContext{PlayerID: 100001, LogicalServerID: 1}, TimedOperation: timed,
		Occurrence:      events.Occurrence{ID: 66, LogicalServerID: 1, ActivityID: activityID, StartsAt: at.Add(-time.Hour), EndsAt: &end},
		Definition:      appevents.DefinitionRecord{ActivityID: activityID, ContentRevision: "content", Body: events.Definition{ActivityID: activityID, Revision: 1, Archetype: events.ArchetypeMinigame}},
		ContentRevision: "content", GrantOperation: operation.Context{ID: id, StartedAt: at},
	}
}

// TestGashaponPullPaysTradingCardsInThePullTransaction proves the 1068 pull
// grants rate*pulls summon_coin through the same claim settle as its drop.
func TestGashaponPullPaysTradingCardsInThePullTransaction(t *testing.T) {
	at := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	newChild := func(rate int64, logins int64) (*Child, *gashaponClaims, *gashaponGrant) {
		claims := &gashaponClaims{}
		settle := &gashaponGrant{}
		return &Child{
			ActivityID: d.GashaponActivityID, ClaimCounts: gashaponCounts{}, Logins: gashaponLogins{days: logins},
			Facts: gashaponFacts{}, ChargeCoins: gashaponCharges{}, TradingCards: tradingCardRateFake{rate: rate},
			Entitlements: appevents.Entitlements{Claims: claims, Grant: appevents.ChoiceGrant{
				Grants: settle, HeroContent: gashaponHeroContentFake{}, Heroes: gashaponHeroes{},
				Fragments: gashaponFragments{}, HeroWire: gashaponHeroWire,
			}},
		}, claims, settle
	}

	child, claims, settle := newChild(1, 1)
	result, err := child.ClaimRewardTx(context.Background(), gashaponScope(t, d.GashaponActivityID, at), appevents.RewardRequest{ActivityID: d.GashaponActivityID, SubAwardID: 1})
	if err != nil {
		t.Fatal(err)
	}
	if coins := gashaponSummonCoin(result.Awards); len(result.Awards) != 2 || len(coins) != 1 || coins[0]["item_num"] != int64(1) || coins[0]["type"] != domainsummon.TradingCardResourceKey {
		t.Fatalf("one pull awards = %#v", result.Awards)
	}
	if amount := gashaponSummonCoinLines(settle.lines); amount != 1 || claims.rows != 1 {
		t.Fatalf("one pull granted %d summon_coin over %d claims, want 1/1", amount, claims.rows)
	}

	child, claims, settle = newChild(1, 10)
	result, err = child.ClaimRewardTx(context.Background(), gashaponScope(t, d.GashaponActivityID, at), appevents.RewardRequest{ActivityID: d.GashaponActivityID, SubAwardID: 2})
	if err != nil {
		t.Fatal(err)
	}
	if coins := gashaponSummonCoin(result.Awards); len(result.Awards) != 11 || len(coins) != 1 || coins[0]["item_num"] != int64(10) {
		t.Fatalf("ten pull awards = %#v", result.Awards)
	}
	if amount := gashaponSummonCoinLines(settle.lines); amount != 10 || claims.rows != 10 {
		t.Fatalf("ten pull granted %d summon_coin over %d claims, want 10/10", amount, claims.rows)
	}

	child, _, settle = newChild(0, 1)
	result, err = child.ClaimRewardTx(context.Background(), gashaponScope(t, d.GashaponActivityID, at), appevents.RewardRequest{ActivityID: d.GashaponActivityID, SubAwardID: 1})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Awards) != 1 || len(gashaponSummonCoin(result.Awards)) != 0 || gashaponSummonCoinLines(settle.lines) != 0 {
		t.Fatalf("a zero rate paid %#v", result.Awards)
	}
}

func gashaponSummonCoin(awards []map[string]any) []map[string]any {
	var out []map[string]any
	for _, award := range awards {
		if award["table_id"] == int64(-1) {
			out = append(out, award)
		}
	}
	return out
}

func gashaponSummonCoinLines(lines []grant.Line) int64 {
	var amount int64
	for _, line := range lines {
		if line.Kind == grant.ScalarCurrency && line.ResourceKey == domainsummon.TradingCardResourceKey {
			amount += line.Amount
		}
	}
	return amount
}

// TestAliceBox2PointsResetAtFiveGMT8 proves 1227 reads only the current game
// day: a Day 1 crystal spend earns points on Day 1 and none after the 05:00
// GMT+8 boundary, even though the occurrence is still running.
func TestAliceBox2PointsResetAtFiveGMT8(t *testing.T) {
	gmt8 := time.FixedZone("GMT+8", 8*3600)
	occurrence := events.Occurrence{
		ID: 1, ActivityID: d.AliceBox2ActivityID,
		StartsAt: time.Date(2026, 12, 1, 4, 0, 0, 0, gmt8),
	}
	dayOne := time.Date(2026, 12, 1, 12, 0, 0, 0, gmt8)
	dayTwo := time.Date(2026, 12, 2, 6, 0, 0, 0, gmt8)
	child := Child{ActivityID: d.AliceBox2ActivityID, Spends: spendWindowFake{events: []spendWindowEvent{
		{at: time.Date(2026, 12, 1, 9, 0, 0, 0, gmt8), amount: 10000},
	}}}

	dayOnePoints, err := child.aliceBox2Points(context.Background(), nil, identity.PlayerID(7), occurrence, dayOne, nil)
	if err != nil {
		t.Fatal(err)
	}
	if dayOnePoints != 1000 {
		t.Fatalf("day one points = %d, want 1000", dayOnePoints)
	}

	dayTwoPoints, err := child.aliceBox2Points(context.Background(), nil, identity.PlayerID(7), occurrence, dayTwo, nil)
	if err != nil {
		t.Fatal(err)
	}
	if dayTwoPoints != 0 {
		t.Fatalf("day two points = %d, want 0 after the 05:00 GMT+8 reset", dayTwoPoints)
	}
}
