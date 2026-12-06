package shop

import (
	"context"
	"errors"
	"testing"
	"time"

	gen "gxb.local/backend/v2/internal/application/generation"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	achd "gxb.local/backend/v2/internal/domain/achievement"
	"gxb.local/backend/v2/internal/domain/economy"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/domain/modes"
	"gxb.local/backend/v2/internal/domain/objective"
	"gxb.local/backend/v2/internal/domain/player"
	d "gxb.local/backend/v2/internal/domain/shop"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/policy"
	"gxb.local/backend/v2/internal/foundation/tx"
)

type stubAchievements struct{ err error }

func (s stubAchievements) ObserveShopPurchaseTx(context.Context, tx.Tx, identity.PlayerID, string, time.Time) error {
	return s.err
}

type recordingFacts struct {
	calls int
	facts []objective.Fact
}

func (f *recordingFacts) PrepareTx(c context.Context, _ tx.Tx, _ identity.PlayerID, _ gen.TimedOperation) (context.Context, error) {
	return c, nil
}

func (f *recordingFacts) RecordTx(_ context.Context, _ tx.Tx, _ operation.Context, facts ...objective.Fact) error {
	f.calls++
	f.facts = append(f.facts, facts...)
	return nil
}

func purchaseScope(t *testing.T) (gen.TimedScope, operation.Context) {
	t.Helper()
	id, err := ids.NewUUID()
	if err != nil {
		t.Fatal(err)
	}
	policies, err := policy.NewSet(policy.Ref{Name: "content", Version: "test-revision"})
	if err != nil {
		t.Fatal(err)
	}
	op := operation.Context{ID: id, StartedAt: time.Unix(1700000000, 0).UTC(), EntropySeed: [32]byte{1}, Policies: policies}
	timed, err := gen.NewTimedOperation(op, op.StartedAt)
	if err != nil {
		t.Fatal(err)
	}
	return gen.TimedScope{Operation: timed}, op
}

type stubShopStore struct {
	row      d.Row
	found    bool
	inserted *d.Row
	saved    *d.Row
}

func (s *stubShopStore) LockShopTx(context.Context, tx.Tx, identity.PlayerID, int64) (d.Row, bool, error) {
	return s.row, s.found, nil
}

func (s *stubShopStore) InsertShopTx(_ context.Context, _ tx.Tx, row d.Row) error {
	s.inserted = &row
	return nil
}

func (s *stubShopStore) SaveShopTx(_ context.Context, _ tx.Tx, row d.Row) error {
	s.saved = &row
	return nil
}

func (s *stubShopStore) TuningTx(context.Context, tx.Queryer) (d.Tuning, bool, error) {
	return d.Tuning{}, false, nil
}

type stubProgression struct{ level int64 }

func (s stubProgression) ReadProgressionTx(context.Context, tx.Queryer, identity.PlayerID) (player.Progression, error) {
	return player.Progression{Level: s.level}, nil
}

func forcedTestCatalog(tuning d.Tuning) d.Catalog {
	return d.Catalog{
		Shops: map[int64]d.Shop{1: {Type: 1, SlotNum: 1, Table: "shop_item"}},
		StockTables: map[string][]d.SourceRow{
			"shop_item": {{ID: 1, Slots: []d.SourceSlot{{Groups: []d.Group{{DropboxID: 100, Weight: 1}}}}}},
		},
		Groups: map[int64][]d.Roll{
			100: {{ItemID: 50000001, ItemNum: 1, SellType: 1, SellPrice: 100, Rate: 1}},
		},
		Tuning: tuning,
	}
}

func TestStateRerollsGenerationOlderThanAForcedRefresh(t *testing.T) {
	sc, _ := purchaseScope(t)
	now := sc.Operation.DecisionAt()
	pid := identity.PlayerID(10001001)
	catalog := forcedTestCatalog(d.Tuning{Refreshes: []d.RefreshEntry{{ShopType: 1, At: now.Add(-time.Hour)}}})
	row := d.Row{PlayerID: pid, ShopType: 1, Generation: 3, RefreshDay: modes.Day(now), Stock: d.Stock{
		ScheduleDay: modes.Day(now), Slots: []d.StockSlot{{Index: 1, ItemID: 1, ItemNum: 1, SellPrice: 1}}, GeneratedAt: now.Add(-2 * time.Hour),
	}}
	service := Service{Store: &stubShopStore{row: row, found: true}, Progression: stubProgression{level: 100}}
	loaded, insert, changed, err := service.state(context.Background(), sc, catalog, catalog.Shops[1], pid)
	if err != nil {
		t.Fatal(err)
	}
	if insert || !changed {
		t.Fatalf("forced reroll inserted=%t changed=%t", insert, changed)
	}
	if loaded.Generation != 4 {
		t.Fatalf("generation = %d, want 4", loaded.Generation)
	}
	if !loaded.Stock.GeneratedAt.Equal(now.UTC()) {
		t.Fatalf("generated_at = %s, want %s", loaded.Stock.GeneratedAt, now.UTC())
	}
}

func TestStateKeepsGenerationAfterAForcedRefresh(t *testing.T) {
	sc, _ := purchaseScope(t)
	now := sc.Operation.DecisionAt()
	pid := identity.PlayerID(10001001)
	catalog := forcedTestCatalog(d.Tuning{Refreshes: []d.RefreshEntry{{ShopType: 1, At: now.Add(-time.Hour)}}})
	row := d.Row{PlayerID: pid, ShopType: 1, Generation: 3, RefreshDay: modes.Day(now), Stock: d.Stock{
		ScheduleDay: modes.Day(now), Slots: []d.StockSlot{{Index: 1}}, GeneratedAt: now.Add(-time.Minute),
	}}
	service := Service{Store: &stubShopStore{row: row, found: true}, Progression: stubProgression{level: 100}}
	loaded, _, changed, err := service.state(context.Background(), sc, catalog, catalog.Shops[1], pid)
	if err != nil {
		t.Fatal(err)
	}
	if changed || loaded.Generation != 3 {
		t.Fatalf("fresh generation rerolled: changed=%t generation=%d", changed, loaded.Generation)
	}
}

func TestCurrentStateRefusesGenerationBeforeAForcedRefresh(t *testing.T) {
	sc, _ := purchaseScope(t)
	now := sc.Operation.DecisionAt()
	pid := identity.PlayerID(10001001)
	catalog := forcedTestCatalog(d.Tuning{Refreshes: []d.RefreshEntry{{ShopType: 1, At: now.Add(-time.Hour)}}})
	stale := d.Row{PlayerID: pid, ShopType: 1, Stock: d.Stock{Slots: []d.StockSlot{{Index: 1}}, GeneratedAt: now.Add(-2 * time.Hour)}}
	service := Service{Store: &stubShopStore{row: stale, found: true}}
	if _, err := service.currentState(context.Background(), sc, catalog, catalog.Shops[1], pid); !errors.Is(err, d.ErrStaleState) {
		t.Fatalf("stale forced generation = %v, want stale state", err)
	}
	fresh := d.Row{PlayerID: pid, ShopType: 1, Stock: d.Stock{Slots: []d.StockSlot{{Index: 1}}, GeneratedAt: now.Add(-time.Minute)}}
	service.Store = &stubShopStore{row: fresh, found: true}
	if _, err := service.currentState(context.Background(), sc, catalog, catalog.Shops[1], pid); err != nil {
		t.Fatalf("fresh forced generation refused: %v", err)
	}
}

func TestObservePurchaseRecordsOneCrystalFact(t *testing.T) {
	sc, op := purchaseScope(t)
	facts := &recordingFacts{}
	service := Service{Achievements: stubAchievements{}, Facts: facts}
	player := identity.PlayerID(10001001)
	if err := service.observePurchase(context.Background(), sc, player, 20); err != nil {
		t.Fatal(err)
	}
	if facts.calls != 1 || len(facts.facts) != 1 {
		t.Fatalf("calls=%d facts=%+v", facts.calls, facts.facts)
	}
	fact := facts.facts[0]
	if fact.PlayerID != player || fact.SourceDomain != "shop" || fact.SourceBusinessKey != op.ID.String() || fact.Kind != objective.ShopPurchaseKind || fact.Delta != 20 {
		t.Fatalf("fact %+v", fact)
	}
}

func TestObservePurchaseWithoutCrystalRecordsNoFact(t *testing.T) {
	sc, _ := purchaseScope(t)
	facts := &recordingFacts{}
	service := Service{Achievements: stubAchievements{}, Facts: facts}
	if err := service.observePurchase(context.Background(), sc, identity.PlayerID(10001001), 0); err != nil {
		t.Fatal(err)
	}
	if facts.calls != 0 {
		t.Fatalf("coin-only purchase recorded %d facts", facts.calls)
	}
}

func TestObservePurchaseMapsAchievementOvertaken(t *testing.T) {
	sc, _ := purchaseScope(t)
	player := identity.PlayerID(10001001)
	service := Service{Achievements: stubAchievements{err: errors.New("defect")}, Facts: &recordingFacts{}}
	if err := service.observePurchase(context.Background(), sc, player, 20); err == nil {
		t.Fatal("achievement defect was swallowed")
	}
	service.Achievements = stubAchievements{err: achd.ErrOvertaken}
	if err := service.observePurchase(context.Background(), sc, player, 20); !errors.Is(err, d.ErrStaleState) {
		t.Fatalf("overtaken purchase: %v", err)
	}
}

func TestInfoOmitsHotHeroForSpaceShopWithoutFeaturedStock(t *testing.T) {
	sc, _ := purchaseScope(t)
	catalog := d.Catalog{Shops: map[int64]d.Shop{8: {Type: 8}, 1: {Type: 1}}}
	service := Service{}
	for _, testCase := range []struct {
		shopType int64
		present  bool
	}{{shopType: 8, present: false}, {shopType: 1, present: true}} {
		reply, err := service.info(context.Background(), sc, catalog, catalog.Shops[testCase.shopType], d.Row{}, identity.PlayerID(10001001))
		if err != nil {
			t.Fatal(err)
		}
		if _, present := reply["hot_hero"]; present != testCase.present {
			t.Fatalf("shop type %d hot_hero present=%t, want %t", testCase.shopType, present, testCase.present)
		}
	}
}

func TestCrystalDebitReadsOnlyTheCrystalScalar(t *testing.T) {
	mixed := appi5.MaterialCost{Scalars: []appi5.ScalarMaterialCost{{ResourceKey: "crystal", Amount: 30}, {ResourceKey: "mana", Amount: 7}}}
	if got := crystalDebit(mixed); got != 30 {
		t.Fatalf("crystal debit %d", got)
	}
	manaOnly := appi5.MaterialCost{Scalars: []appi5.ScalarMaterialCost{{ResourceKey: "mana", Amount: 7}}}
	if got := crystalDebit(manaOnly); got != 0 {
		t.Fatalf("mana-only debit %d", got)
	}
}

type stubScalarBalances struct {
	amounts map[string]int64
}

func (s stubScalarBalances) ReadStackTx(context.Context, tx.Queryer, identity.PlayerID, int64) (economy.StackState, bool, error) {
	return economy.StackState{}, false, nil
}

func (s stubScalarBalances) ReadScalarTx(_ context.Context, _ tx.Queryer, _ identity.PlayerID, key string) (economy.ScalarBalance, bool, error) {
	amount, exists := s.amounts[key]
	return economy.ScalarBalance{ResourceKey: key, Amount: amount}, exists, nil
}

// A type-30 slot is priced in summon_coin (currency 25): the debit is the
// scalar balance, exactly like every other coin, and a short balance refuses.
func TestAddCostDebitsSummonCoin(t *testing.T) {
	service := Service{Balances: stubScalarBalances{amounts: map[string]int64{"summon_coin": 12}}}
	bill := newSettlement()
	slot := d.StockSlot{Index: 1, SellType: int64(d.SellSummonCoin), SellPrice: 5}
	if err := service.addCost(context.Background(), gen.TimedScope{}, d.Catalog{}, slot, 5, identity.PlayerID(10001001), bill); err != nil {
		t.Fatal(err)
	}
	if bill.scalars["summon_coin"] != 5 {
		t.Fatalf("summon_coin debit = %d, want 5", bill.scalars["summon_coin"])
	}
}

func TestAddCostRefusesSummonCoinShortfall(t *testing.T) {
	service := Service{Balances: stubScalarBalances{amounts: map[string]int64{"summon_coin": 4}}}
	slot := d.StockSlot{Index: 1, SellType: int64(d.SellSummonCoin), SellPrice: 5}
	err := service.addCost(context.Background(), gen.TimedScope{}, d.Catalog{}, slot, 5, identity.PlayerID(10001001), newSettlement())
	if !errors.Is(err, economy.ErrInsufficientBalance) {
		t.Fatalf("short summon_coin = %v, want insufficient balance", err)
	}
}
