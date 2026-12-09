package vipweekly

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	appevents "gxb.local/backend/v2/internal/application/events"
	"gxb.local/backend/v2/internal/application/generation"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/domain/economy"
	"gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/vipweekly"
	"gxb.local/backend/v2/internal/domain/grant"
	"gxb.local/backend/v2/internal/domain/identity"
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

type fakeClaims struct {
	rows            []appevents.Claim
	loseReservation bool
	prefixes        []string
}

func (f *fakeClaims) ClaimCountsByAwardPeriodPrefixTx(_ context.Context, _ tx.Queryer, _ int64, occurrenceID int64, prefix string) (map[int64]int64, error) {
	f.prefixes = append(f.prefixes, prefix)
	counts := make(map[int64]int64)
	for _, row := range f.rows {
		if row.OccurrenceID == occurrenceID && strings.HasPrefix(row.Period, prefix+":") {
			counts[row.Tier]++
		}
	}
	return counts, nil
}

func (f *fakeClaims) InsertClaimTx(_ context.Context, _ tx.Tx, claim appevents.Claim) (appevents.Claim, bool, error) {
	for _, row := range f.rows {
		if row.Tier == claim.Tier && row.Period == claim.Period {
			return row, false, nil
		}
	}
	if f.loseReservation {
		return claim, false, nil
	}
	f.rows = append(f.rows, claim)
	return claim, true, nil
}

type fakeGifts struct{}

func (fakeGifts) GiftTxAtRevision(_ context.Context, _ tx.Queryer, _ string, giftID int64) ([]events.RewardLine, bool, error) {
	return []events.RewardLine{{Kind: events.RewardKindItem, ItemID: 50001010, Amount: 1}}, giftID > 0, nil
}

type fakePrivileges struct{ vip int64 }

func (f fakePrivileges) SnapshotTx(context.Context, tx.Queryer, identity.PlayerID, time.Time) (appi5.PrivilegeSnapshot, error) {
	return appi5.PrivilegeSnapshot{VIPLevel: f.vip}, nil
}

type fakeBalances struct{ crystal int64 }

func (f fakeBalances) ReadScalarTx(context.Context, tx.Queryer, identity.PlayerID, string) (economy.ScalarBalance, bool, error) {
	return economy.ScalarBalance{Amount: f.crystal}, true, nil
}

type fakeExchange struct {
	prepared int
	applied  int
	cost     appi5.MaterialCost
	lines    []grant.Line
}

func (f *fakeExchange) PrepareMaterialExchangeGrantTx(_ context.Context, _ tx.Tx, _ identity.ActorContext, request appi5.MaterialExchangeRequest, _ operation.Context) (*appi5.PreparedMaterialExchange, error) {
	f.prepared++
	f.cost = request.Cost
	f.lines = request.Restoration.Lines
	return &appi5.PreparedMaterialExchange{}, nil
}

func (f *fakeExchange) ApplyMaterialExchangeTx(context.Context, tx.Tx, *appi5.PreparedMaterialExchange) (appi5.MaterialExchangeResult, error) {
	f.applied++
	return appi5.MaterialExchangeResult{}, nil
}

func actorContext() identity.ActorContext {
	return identity.ActorContext{PlayerID: 100001, LogicalServerID: 1}
}

func scopeAt(t *testing.T, at time.Time, occurrence events.Occurrence) appevents.MutationScope {
	t.Helper()
	var id ids.UUID
	id[15] = 9
	timed, err := generation.NewTimedOperation(operation.Context{ID: id, StartedAt: at}, at)
	if err != nil {
		t.Fatal(err)
	}
	return appevents.MutationScope{
		Tx: testTx{}, Actor: actorContext(), TimedOperation: timed, Occurrence: occurrence,
		Definition: appevents.DefinitionRecord{ActivityID: d.ActivityID, ContentRevision: "content",
			Body: events.Definition{ActivityID: d.ActivityID, Revision: 1, Archetype: events.ArchetypeMinigame}},
		ContentRevision: "content", GrantOperation: operation.Context{ID: id, StartedAt: at},
	}
}

func runningOccurrence(at time.Time) events.Occurrence {
	return events.Occurrence{ID: 55, LogicalServerID: 1, ActivityID: d.ActivityID, StartsAt: at.Add(-time.Hour)}
}

func newChild(claims *fakeClaims, vip, crystal int64) (*Child, *fakeExchange) {
	exchange := &fakeExchange{}
	child := &Child{
		Claims: claims, Gifts: fakeGifts{}, Privileges: fakePrivileges{vip: vip}, Balances: fakeBalances{crystal: crystal},
		Grant: appevents.ChoiceGrant{Exchange: exchange},
	}
	return child, exchange
}

func TestDetailsReadsTheCurrentWeek(t *testing.T) {
	at := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	week := d.WeekPeriod(at)
	claims := &fakeClaims{rows: []appevents.Claim{
		{OccurrenceID: runningOccurrence(at).ID, Tier: 1, Period: d.PurchasePeriod(at, 1)},
		{OccurrenceID: runningOccurrence(at).ID, Tier: 5, Period: d.PurchasePeriod(at, 2)},
		{OccurrenceID: runningOccurrence(at).ID, Tier: 7, Period: week + ":1"},
	}}
	child, _ := newChild(claims, 0, 0)
	details, err := child.DetailsTx(context.Background(), testTx{}, 100001, runningOccurrence(at), at)
	if err != nil {
		t.Fatal(err)
	}
	nums := details["buy_nums"].([]int64)
	if nums[0] != 1 || nums[4] != 1 || nums[6] != 1 {
		t.Fatalf("buy_nums = %v", nums)
	}
}

func TestDetailsCountsOnlyTheCurrentWeekBeyondTheLifetimePage(t *testing.T) {
	at := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	week := d.WeekPeriod(at)
	rows := make([]appevents.Claim, 0, 1001)
	for index := 0; index < 1000; index++ {
		rows = append(rows, appevents.Claim{OccurrenceID: runningOccurrence(at).ID, Tier: int64(index%13) + 1, Period: "week:1:1"})
	}
	rows = append(rows, appevents.Claim{OccurrenceID: runningOccurrence(at).ID, Tier: 7, Period: week + ":1"},
		appevents.Claim{OccurrenceID: runningOccurrence(at).ID, Tier: 7, Period: week + ":2"})
	claims := &fakeClaims{rows: rows}
	child, _ := newChild(claims, 0, 0)
	details, err := child.DetailsTx(context.Background(), testTx{}, 100001, runningOccurrence(at), at)
	if err != nil {
		t.Fatal(err)
	}
	nums := details["buy_nums"].([]int64)
	if nums[6] != 2 {
		t.Fatalf("buy_nums = %v, want row 7 count 2 despite the lifetime rows", nums)
	}
	if len(claims.prefixes) != 1 || claims.prefixes[0] != week {
		t.Fatalf("count prefixes = %v, want %q", claims.prefixes, week)
	}
}

func TestPurchaseSettlesCrystalAndGift(t *testing.T) {
	at := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	claims := &fakeClaims{}
	child, exchange := newChild(claims, 7, 5000)
	result, err := child.ClaimRewardTx(context.Background(), scopeAt(t, at, runningOccurrence(at)),
		appevents.RewardRequest{ActivityID: d.ActivityID, AwardID: 1, HasAward: true})
	if err != nil {
		t.Fatal(err)
	}
	if exchange.prepared != 1 || exchange.applied != 1 {
		t.Fatalf("exchange = %+v", exchange)
	}
	if len(exchange.cost.Scalars) != 1 || exchange.cost.Scalars[0].ResourceKey != "crystal" || exchange.cost.Scalars[0].Amount != 100 {
		t.Fatalf("cost = %+v", exchange.cost)
	}
	if len(exchange.lines) != 1 || exchange.lines[0].ItemID != 50001010 {
		t.Fatalf("lines = %+v", exchange.lines)
	}
	if len(result.Awards) != 1 || result.Awards[0]["table_id"] != int64(50001010) {
		t.Fatalf("awards = %#v", result.Awards)
	}
	if len(claims.rows) != 1 || claims.rows[0].Period != d.PurchasePeriod(at, 1) {
		t.Fatalf("claims = %+v", claims.rows)
	}
}

func TestPurchaseRefusals(t *testing.T) {
	at := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	occurrence := runningOccurrence(at)
	request := appevents.RewardRequest{ActivityID: d.ActivityID, AwardID: 1, HasAward: true}

	lowVIP, _ := newChild(&fakeClaims{}, 0, 5000)
	if _, err := lowVIP.ClaimRewardTx(context.Background(), scopeAt(t, at, occurrence), request); !errors.Is(err, appevents.ErrClaimRejected) {
		t.Fatalf("vip = %v", err)
	}

	limited, _ := newChild(&fakeClaims{rows: []appevents.Claim{{OccurrenceID: runningOccurrence(at).ID, Tier: 1, Period: d.PurchasePeriod(at, 1)}}}, 7, 5000)
	if _, err := limited.ClaimRewardTx(context.Background(), scopeAt(t, at, occurrence), request); !errors.Is(err, appevents.ErrClaimRejected) {
		t.Fatalf("limit = %v", err)
	}

	poor, _ := newChild(&fakeClaims{}, 7, 99)
	if _, err := poor.ClaimRewardTx(context.Background(), scopeAt(t, at, occurrence), request); !errors.Is(err, economy.ErrInsufficientBalance) {
		t.Fatalf("crystal = %v", err)
	}

	secondPurchase, _ := newChild(&fakeClaims{rows: []appevents.Claim{{OccurrenceID: runningOccurrence(at).ID, Tier: 1, Period: d.PurchasePeriod(at, 1)}}}, 7, 5000)
	if _, err := secondPurchase.ClaimRewardTx(context.Background(), scopeAt(t, at, occurrence), request); !errors.Is(err, appevents.ErrClaimRejected) {
		t.Fatalf("second purchase = %v", err)
	}

	lost := &fakeClaims{loseReservation: true}
	lostChild, _ := newChild(lost, 7, 5000)
	if _, err := lostChild.ClaimRewardTx(context.Background(), scopeAt(t, at, occurrence), request); !errors.Is(err, appevents.ErrClaimRejected) {
		t.Fatalf("lost reservation = %v", err)
	}

	malformed := appevents.RewardRequest{ActivityID: d.ActivityID, HasAward: true, ChoiceIDs: []int64{1}}
	if _, err := lowVIP.ClaimRewardTx(context.Background(), scopeAt(t, at, occurrence), malformed); !errors.Is(err, appevents.ErrClaimMalformed) {
		t.Fatalf("choice ids = %v", err)
	}
}

func TestModuleRegistersAsTransactionalMinigame(t *testing.T) {
	modules, err := appevents.NewModules(Module(Child{}))
	if err != nil {
		t.Fatal(err)
	}
	if _, served := modules.Served(d.ActivityID); !served {
		t.Fatal("module not served")
	}
	if modules.Catalogue(d.ActivityID) == nil || modules.Details(d.ActivityID) == nil {
		t.Fatal("capabilities missing")
	}
}
