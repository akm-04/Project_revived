package wavee13b

import (
	"errors"
	"testing"
)

func TestTablesMatchTheStockActivityFishRows(t *testing.T) {
	if len(Fishes) != FishCount {
		t.Fatalf("fishes = %d, want %d", len(Fishes), FishCount)
	}
	for index, fish := range Fishes {
		if fish.ID != int64(index+1) {
			t.Fatalf("fish %d has id %d", index, fish.ID)
		}
		if fish.Rarity < 1 || fish.Rarity > FishRarityCount {
			t.Fatalf("fish %d rarity %d", fish.ID, fish.Rarity)
		}
		if fish.MinWeight <= 0 || fish.MaxWeight < fish.MinWeight {
			t.Fatalf("fish %d weights %d..%d", fish.ID, fish.MinWeight, fish.MaxWeight)
		}
		if fish.Price <= 0 || fish.Exp <= 0 {
			t.Fatalf("fish %d price/exp %d/%d", fish.ID, fish.Price, fish.Exp)
		}
	}
	for rarity := int64(1); rarity <= FishRarityCount; rarity++ {
		count := 0
		for _, fish := range Fishes {
			if fish.Rarity == rarity {
				count++
			}
		}
		if count == 0 {
			t.Fatalf("rarity %d has no fish", rarity)
		}
	}
}

func TestRateFixesCoverEveryGearRow(t *testing.T) {
	for kind := RodEquip; kind <= BaitEquip; kind++ {
		for index := int64(1); index <= EquipIndexes; index++ {
			if _, found := rateFixOf(kind, index); !found {
				t.Fatalf("kind %d index %d has no rate fix", kind, index)
			}
			if _, found := EquipItemID(kind, index); !found {
				t.Fatalf("kind %d index %d has no item id", kind, index)
			}
		}
	}
	if _, found := rateFixOf(RodEquip, 4); found {
		t.Fatal("index 4 must be refused")
	}
	if _, found := EquipItemID(4, 1); found {
		t.Fatal("kind 4 must be refused")
	}
	if len(RodItemIDs) != int(EquipIndexes) || len(HookItemIDs) != int(EquipIndexes) || len(BaitItemIDs) != int(EquipIndexes) {
		t.Fatal("gear item lists must carry three rows each")
	}
}

func TestRateWeightAppliesEveryGearFix(t *testing.T) {
	weights, err := RateWeight(1, 1, 1)
	if err != nil {
		t.Fatal(err)
	}
	want := [FishRarityCount]int64{3260, 2760, 2160, 1040, 520, 260}
	if weights != want {
		t.Fatalf("weights = %v, want %v", weights, want)
	}
	best, err := RateWeight(3, 3, 3)
	if err != nil {
		t.Fatal(err)
	}
	if best[0] != 4400-780-780-780 || best[5] != 200+60+60+60 {
		t.Fatalf("best weights = %v", best)
	}
	if _, err := RateWeight(0, 1, 1); !errors.Is(err, ErrInvalid) {
		t.Fatalf("rod 0 err = %v", err)
	}
}

func TestRarityAndWeightRollsStayInsideTheTables(t *testing.T) {
	weights, err := RateWeight(1, 1, 1)
	if err != nil {
		t.Fatal(err)
	}
	total := int64(0)
	for _, weight := range weights {
		total += weight
	}
	for roll := uint64(0); roll < uint64(total); roll += 137 {
		rarity, err := RarityByRoll(weights, roll)
		if err != nil {
			t.Fatal(err)
		}
		fish, err := FishByRarity(rarity, roll)
		if err != nil {
			t.Fatal(err)
		}
		if fish.Rarity != rarity {
			t.Fatalf("fish %d rarity %d, want %d", fish.ID, fish.Rarity, rarity)
		}
		weight := WeightByRoll(fish, roll)
		if weight < fish.MinWeight || weight > fish.MaxWeight {
			t.Fatalf("fish %d weight %d outside %d..%d", fish.ID, weight, fish.MinWeight, fish.MaxWeight)
		}
	}
	if _, err := RarityByRoll([FishRarityCount]int64{}, 1); !errors.Is(err, ErrInvalid) {
		t.Fatalf("empty weights err = %v", err)
	}
	if _, err := FishByRarity(7, 1); !errors.Is(err, ErrInvalid) {
		t.Fatalf("rarity 7 err = %v", err)
	}
}

func TestLevelFollowsTheClientThresholds(t *testing.T) {
	cases := []struct {
		exp   int64
		level int64
	}{{0, 1}, {999, 1}, {1000, 2}, {2999, 2}, {3000, 3}, {7999, 3}, {8000, 4}, {17999, 4}, {18000, 5}, {999999, 5}}
	for _, test := range cases {
		if got := Level(test.exp); got != test.level {
			t.Fatalf("level(%d) = %d, want %d", test.exp, got, test.level)
		}
	}
}

func TestShopRowsMatchTheStockTable(t *testing.T) {
	if len(ShopRows) != 20 {
		t.Fatalf("shop rows = %d, want 20", len(ShopRows))
	}
	for index, row := range ShopRows {
		if row.ID != int64(index+1) {
			t.Fatalf("row %d has id %d", index, row.ID)
		}
		if row.ItemID <= 0 || row.Price <= 0 {
			t.Fatalf("row %d item/price %d/%d", row.ID, row.ItemID, row.Price)
		}
		if row.BuyLimit == 0 {
			t.Fatalf("row %d has a zero buy limit", row.ID)
		}
		if _, ok := row.UnitCost(); !ok {
			t.Fatalf("row %d cost type %d", row.ID, row.CostType)
		}
	}
	if _, found := ShopRowOf(21); found {
		t.Fatal("row 21 must be refused")
	}
}

func TestShopCostAndLimits(t *testing.T) {
	row, _ := ShopRowOf(5)
	cost, ok := row.UnitCost()
	if !ok || cost.ResourceKey != "mana" || cost.Amount != 50000 {
		t.Fatalf("row 5 cost = %+v", cost)
	}
	row, _ = ShopRowOf(2)
	cost, ok = row.UnitCost()
	if !ok || cost.ResourceKey != "crystal" || cost.Amount != 200 {
		t.Fatalf("row 2 cost = %+v", cost)
	}
	row, _ = ShopRowOf(7)
	cost, ok = row.UnitCost()
	if !ok || cost.ItemID != FishingCoinItemID || cost.Amount != 150 {
		t.Fatalf("row 7 cost = %+v", cost)
	}
	limited, _ := ShopRowOf(13)
	if err := limited.BuysAllowed(159, 1); err != nil {
		t.Fatalf("row 13 at 159: %v", err)
	}
	if err := limited.BuysAllowed(160, 1); !errors.Is(err, ErrRefused) {
		t.Fatalf("row 13 at 160 err = %v", err)
	}
	unlimited, _ := ShopRowOf(6)
	if err := unlimited.BuysAllowed(100000, 1000); err != nil {
		t.Fatalf("row 6 unlimited: %v", err)
	}
	if err := limited.BuysAllowed(0, 0); !errors.Is(err, ErrInvalid) {
		t.Fatalf("zero num err = %v", err)
	}
}

func TestCollectionCompleteNeedsEveryFish(t *testing.T) {
	if CollectionComplete(15) {
		t.Fatal("15 fish must not complete the book")
	}
	if !CollectionComplete(16) {
		t.Fatal("16 fish must complete the book")
	}
}
