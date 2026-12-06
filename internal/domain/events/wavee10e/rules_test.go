package wavee10e

import "testing"

func TestLoveLetterPoolVIPGate(t *testing.T) {
	if got := len(LoveLetterPool(0)); got != 525 {
		t.Fatalf("VIP0 pool = %d, want 525", got)
	}
	if got := len(LoveLetterPool(9)); got != 559 {
		t.Fatalf("VIP9 pool = %d, want 559", got)
	}
	for _, row := range LoveLetterPool(0) {
		if row.VIPLimit != 0 {
			t.Fatalf("VIP0 pool carries gated row %#v", row)
		}
	}
	if !IsHeroItem(LoveLetterRows[0].ItemID) {
		t.Fatalf("rarity 3 row %#v is not a hero", LoveLetterRows[0])
	}
}

func TestLoveLetterPickAndGuarantee(t *testing.T) {
	pool := LoveLetterPool(0)
	row, err := LoveLetterPick(pool, 0)
	if err != nil || row.Rarity == 0 {
		t.Fatalf("pick = %#v %v", row, err)
	}
	if _, err := LoveLetterPick(nil, 0); err == nil {
		t.Fatal("empty pool was picked")
	}
	for _, vip := range []int64{0, 9} {
		guarantee := LoveLetterGuaranteePool(vip)
		want := LoveLetterResetRarity(vip)
		if len(guarantee) == 0 {
			t.Fatalf("VIP%d guarantee pool is empty", vip)
		}
		for _, candidate := range guarantee {
			if candidate.Rarity != want || candidate.VIPLimit > vip {
				t.Fatalf("VIP%d guarantee row %#v", vip, candidate)
			}
		}
	}
}

func TestLoveLetterAwardTimes(t *testing.T) {
	cases := []struct {
		draws, reset, want int64
	}{
		{0, 0, 0},
		{39, 0, 39},
		{40, 0, 40},
		{40, 40, 0},
		{41, 40, 1},
		{10, 10, 0},
		{5, 9, 0},
		{-1, 2, 0},
	}
	for _, test := range cases {
		if got := LoveLetterAwardTimes(test.draws, test.reset); got != test.want {
			t.Fatalf("award times(%d,%d) = %d, want %d", test.draws, test.reset, got, test.want)
		}
	}
}

func TestLoveLetterCost(t *testing.T) {
	if _, _, crystals, err := LoveLetterCost(1, 1); err != nil || crystals != LoveLetterCrystalOnce {
		t.Fatalf("one crystal draw = %d %v", crystals, err)
	}
	if _, _, crystals, err := LoveLetterCost(1, 10); err != nil || crystals != LoveLetterCrystalTen {
		t.Fatalf("ten crystal draw = %d %v", crystals, err)
	}
	item, count, crystals, err := LoveLetterCost(2, 10)
	if err != nil || item != LoveLetterLetterItemID || count != 10 || crystals != 0 {
		t.Fatalf("ten letter draw = %d %d %d %v", item, count, crystals, err)
	}
	if _, _, _, err := LoveLetterCost(3, 1); err == nil {
		t.Fatal("unknown raffle type was accepted")
	}
	if _, _, _, err := LoveLetterCost(1, 5); err == nil {
		t.Fatal("five draws were accepted")
	}
}

func TestLoveLetterChangeCost(t *testing.T) {
	if got, err := LoveLetterChangeCost(3); err != nil || got != 12 {
		t.Fatalf("change cost = %d %v", got, err)
	}
	if _, err := LoveLetterChangeCost(0); err == nil {
		t.Fatal("zero quantity was accepted")
	}
	if _, err := LoveLetterChangeCost(1 << 62); err == nil {
		t.Fatal("overflowing quantity was accepted")
	}
	if !IsLoveLetterExchangeItem(40001117) || IsLoveLetterExchangeItem(50005203) {
		t.Fatal("exchange item set is wrong")
	}
}

func TestSakuraRules(t *testing.T) {
	recipe, found := SakuraRecipeOf(50005199)
	if !found || recipe.ID != 1 || len(recipe.Materials) != 3 || recipe.Satisfaction != 5 {
		t.Fatalf("recipe 50005199 = %#v %v", recipe, found)
	}
	if _, found := SakuraRecipeOf(50005203); found {
		t.Fatal("unknown food was a recipe")
	}
	byRecipe := map[int]int64{1: 2, 4: 1}
	if got := SakuraSatisfaction(byRecipe); got != 11 {
		t.Fatalf("satisfaction = %d, want 11", got)
	}
	byShop := map[int]int64{3: 1, 7: 1}
	if got := SakuraSpent(byShop); got != 6 {
		t.Fatalf("spent = %d, want 6", got)
	}
	if got := SakuraSatisfactionBalance(byRecipe, byShop); got != 5 {
		t.Fatalf("balance = %d, want 5", got)
	}
	if got := SakuraSatisfactionBalance(map[int]int64{}, map[int]int64{1: 1}); got != 0 {
		t.Fatalf("negative balance = %d", got)
	}
	used := SakuraUsedItems(byRecipe)
	if len(used) != 2 || used[0] != 50005199 || used[1] != 50005202 {
		t.Fatalf("used items = %v", used)
	}
	details := SakuraDetails(byRecipe, byShop)
	base := details["base_info"].(map[string]any)
	if base["satisfy"] != int64(5) {
		t.Fatalf("details base_info = %#v", base)
	}
	times := details["buy_times"].(map[string]int64)
	if times["3"] != 1 || times["7"] != 1 {
		t.Fatalf("buy_times = %#v", times)
	}
}
