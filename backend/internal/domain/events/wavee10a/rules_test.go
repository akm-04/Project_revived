package wavee10a

import "testing"

func TestSpringDialTableCensus(t *testing.T) {
	if len(SpringDialRows) != 10 {
		t.Fatalf("rows = %d, want 10", len(SpringDialRows))
	}
	total := int64(0)
	for index, row := range SpringDialRows {
		if row.Index != int64(index+1) || row.Rate <= 0 {
			t.Fatalf("row %d = %+v", index+1, row)
		}
		total += row.Rate
		if row.LuckyStar != (row.Index == 2 || row.Index == 5 || row.Index == 9) {
			t.Fatalf("row %d lucky star flag = %v", row.Index, row.LuckyStar)
		}
		if row.ExtraSpin != (row.Index == 7) {
			t.Fatalf("row %d extra spin flag = %v", row.Index, row.ExtraSpin)
		}
	}
	if total != SpringDialTotalWeight {
		t.Fatalf("weight sum = %d, want %d", total, SpringDialTotalWeight)
	}
	if len(SpringDialGiftIDs()) != 6 {
		t.Fatalf("gift ids = %v, want six", SpringDialGiftIDs())
	}
}

func TestSpringDialPickBoundaries(t *testing.T) {
	cases := []struct {
		value uint64
		index int64
	}{
		{0, 1}, {1499, 1}, {1500, 2}, {2499, 2}, {2500, 3}, {3999, 3},
		{4000, 4}, {5499, 4}, {5500, 5}, {6499, 5}, {6500, 6}, {6999, 6},
		{7000, 7}, {7999, 7}, {8000, 8}, {8499, 8}, {8500, 9}, {9499, 9},
		{9500, 10}, {9999, 10}, {10000, 1},
	}
	for _, testCase := range cases {
		row, err := SpringDialPick(testCase.value)
		if err != nil {
			t.Fatal(err)
		}
		if row.Index != testCase.index {
			t.Fatalf("value %d picked row %d, want %d", testCase.value, row.Index, testCase.index)
		}
	}
}

func TestSpringDialTimes(t *testing.T) {
	if got := SpringDialTimes(1, 0, 0, 0); got != 1 {
		t.Fatalf("free chance = %d, want 1", got)
	}
	if got := SpringDialTimes(1, 2, 3, 1); got != 1 {
		t.Fatalf("with one extra spin = %d, want 1", got)
	}
	if got := SpringDialTimes(1, 0, 5, 1); got != 0 {
		t.Fatalf("overdrawn = %d, want 0", got)
	}
	if got := SpringDialTimes(-3, -2, -1, -4); got != 0 {
		t.Fatalf("clamped = %d, want 0", got)
	}
	if details := SpringDialDetails(2, 3); details["times"] != int64(2) || details["lucky_star"] != int64(3) {
		t.Fatalf("details = %#v", details)
	}
	award := SpringDialStarAward()
	if award["table_id"] != SpringDialStarItemID || award["lucky_star"] != int64(1) {
		t.Fatalf("star award = %#v", award)
	}
}

func TestGashaponPoolsAndRules(t *testing.T) {
	if len(GashaponNormalPool) != GashaponNormalRows || len(GashaponPityPool) != GashaponPityRows {
		t.Fatalf("pools = %d/%d", len(GashaponNormalPool), len(GashaponPityPool))
	}
	for _, pool := range [][]Drop{GashaponNormalPool, GashaponPityPool} {
		total := int64(0)
		for _, drop := range pool {
			if drop.ItemID <= 0 || drop.Amount <= 0 || drop.Rate <= 0 {
				t.Fatalf("bad drop %+v", drop)
			}
			total += drop.Rate
		}
		if total != GashaponPoolWeight {
			t.Fatalf("pool weight = %d, want %d", total, GashaponPoolWeight)
		}
	}
	pity, err := PickDrop(GashaponPityPool, 7000)
	if err != nil || pity.ItemID != 10001215 {
		t.Fatalf("pity at 7000 = %+v, %v", pity, err)
	}
	if _, err := PickDrop(nil, 0); err == nil {
		t.Fatal("empty pool must refuse")
	}
}

func TestGashaponCoinsAndProgress(t *testing.T) {
	if got := GashaponCoins(3, 2, 1, 4); got != 2 {
		t.Fatalf("coins = %d, want 2", got)
	}
	if got := GashaponCoins(-1, -1, -1, 5); got != 0 {
		t.Fatalf("clamped coins = %d, want 0", got)
	}
	for _, testCase := range []struct {
		index int64
		coins int64
		want  int64
		ok    bool
	}{
		{1, 0, 0, false}, {1, 1, 1, true}, {2, 0, 0, false},
		{2, 3, 3, true}, {2, 30, 10, true}, {3, 30, 0, false},
	} {
		count, err := GashaponDrawCount(testCase.index, testCase.coins)
		if testCase.ok != (err == nil) || count != testCase.want {
			t.Fatalf("draw count(%d,%d) = %d, %v", testCase.index, testCase.coins, count, err)
		}
	}
	cur, record := GashaponRecordInfo(41, 1)
	if cur != 1 || record != 1 {
		t.Fatalf("record info(41,1) = %d,%d", cur, record)
	}
	cur, record = GashaponRecordInfo(19, 5)
	if cur != 19 || record != 0 {
		t.Fatalf("record info(19,5) = %d,%d", cur, record)
	}
	details := GashaponDetails(500, 4, 41, 1)
	info := details["record_info"].(map[string]any)
	if details["times"] != int64(4) || info["cur_num"] != int64(1) || info["record"] != int64(1) {
		t.Fatalf("details = %#v", details)
	}
}

func TestVIPBoxRules(t *testing.T) {
	first, level, err := VIPBoxPool(2)
	if err != nil || level != VIPBoxFirstLevel || len(first) != 8 {
		t.Fatalf("first chest = %d heroes, level %d, %v", len(first), level, err)
	}
	second, level, err := VIPBoxPool(1)
	if err != nil || level != VIPBoxSecondLevel || len(second) != 8 {
		t.Fatalf("second chest = %d heroes, level %d, %v", len(second), level, err)
	}
	if _, _, err := VIPBoxPool(3); err == nil {
		t.Fatal("award 3 must refuse")
	}
	rare := 0
	for _, hero := range first {
		if hero.Rare {
			rare++
		}
	}
	if rare != 2 {
		t.Fatalf("rare heroes = %d, want 2", rare)
	}
	hero, err := VIPBoxHeroAt(second, 9)
	if err != nil || hero.HeroID != second[1].HeroID {
		t.Fatalf("hero at 9 = %+v, %v", hero, err)
	}
	if _, err := VIPBoxHeroAt(nil, 0); err == nil {
		t.Fatal("empty chest must refuse")
	}
	for value, want := range map[uint64]int64{0: 0, 5: 5, 6: 0, 11: 5} {
		if got := VIPBoxMagicCard(value); got != want {
			t.Fatalf("card(%d) = %d, want %d", value, got, want)
		}
	}
	if VIPBoxBonusScrolls(0) != 0 || VIPBoxBonusScrolls(3) != 6 {
		t.Fatalf("bonus scrolls = %d/%d", VIPBoxBonusScrolls(0), VIPBoxBonusScrolls(3))
	}
	if VIPBoxScrollItem(10001071) != 40001071 {
		t.Fatalf("scroll item = %d", VIPBoxScrollItem(10001071))
	}
}

func TestPetGrowUpRules(t *testing.T) {
	if len(PetGrowUpBags) != int(PetGrowUpBagCount) || len(PetGrowUpGiftIDs()) != 15 {
		t.Fatalf("bags = %d, gifts = %d", len(PetGrowUpBags), len(PetGrowUpGiftIDs()))
	}
	wantPrices := []int64{1000, 2000, 4000, 6000, 8000}
	for index, bag := range PetGrowUpBags {
		if bag.ID != int64(index+1) || bag.Price != wantPrices[index] || len(bag.GiftIDs) != 3 {
			t.Fatalf("bag %d = %+v", index+1, bag)
		}
	}
	bag, found := PetGrowUpBagOf(3)
	if !found {
		t.Fatal("bag 3 missing")
	}
	choice, gift, err := PetGrowUpChoice(bag, 90001877)
	if err != nil || choice != 2 || gift != 90001877 {
		t.Fatalf("choice = %d, %d, %v", choice, gift, err)
	}
	if _, _, err := PetGrowUpChoice(bag, 90001870); err == nil {
		t.Fatal("a gift of another bag must refuse")
	}
	if _, found := PetGrowUpBagOf(6); found {
		t.Fatal("bag 6 must not exist")
	}
	details := PetGrowUpDetails(map[int64]bool{1: true, 3: true})
	flags := details["base_info"].(map[string]any)["is_awards"].([]int64)
	if len(flags) != 5 || flags[0] != 1 || flags[1] != 0 || flags[2] != 1 {
		t.Fatalf("flags = %v", flags)
	}
}

func TestAliceBox2Rules(t *testing.T) {
	if len(AliceBox2Rows) != int(AliceBox2TierCount) || len(AliceBox2GiftIDs()) != 3 {
		t.Fatalf("rows = %d", len(AliceBox2Rows))
	}
	row, found := AliceBox2RowOf(2)
	if !found || row.Cost != 500 || row.Limit != 4 || row.GiftID != 99091002 {
		t.Fatalf("row 2 = %+v", row)
	}
	if points := AliceBox2Points(5000, nil); points != 500 {
		t.Fatalf("points = %d, want 500", points)
	}
	if points := AliceBox2Points(5000, map[int64]int64{1: 1, 2: 1, 3: 1}); points != 0 {
		t.Fatalf("underflow points = %d, want clamped 0", points)
	}
	if points := AliceBox2Points(30000, map[int64]int64{1: 10, 2: 4, 3: 4}); points != 0 {
		t.Fatalf("fully spent points = %d, want 0", points)
	}
	if points := AliceBox2Points(30000, map[int64]int64{1: 2}); points != 2500 {
		t.Fatalf("points after two tier-1 = %d, want 2500", points)
	}
	details := AliceBox2Details(750, map[int64]int64{1: 3, 3: 1})
	base := details["base_info"].(map[string]any)
	awarded := base["is_awarded"].([]int64)
	if base["point"] != int64(750) || len(awarded) != 3 || awarded[0] != 3 || awarded[1] != 0 || awarded[2] != 1 {
		t.Fatalf("details = %#v", details)
	}
}

func TestMagicVendingDetails(t *testing.T) {
	details := MagicVendingDetails(10001092)
	if details["show_partner_id"] != int64(10001092) {
		t.Fatalf("details = %#v", details)
	}
	if MagicVendingDetails(-1)["show_partner_id"] != int64(0) {
		t.Fatal("negative target must clamp to zero")
	}
}
