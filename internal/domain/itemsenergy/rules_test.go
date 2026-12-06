package itemsenergy

import (
	"errors"
	"testing"
)

func testCatalog() Catalog {
	return Catalog{
		Revision: "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
		Items: map[int64]Item{
			50000001: {ID: 50000001, Type: 4, SubType: 5, Stack: 999, Energy: 50, Gifts: []int64{100}},
			50000002: {ID: 50000002, Type: 4, SubType: 1, Stack: 999, Mana: 7},
			50000003: {ID: 50000003, Type: 4, SubType: 1, Stack: 999, Crystal: 3},
			50000004: {ID: 50000004, Type: 4, SubType: 12, Stack: 999, MagicEnergy: 10, MagicDust: 2},
			50000005: {ID: 50000005, Type: -1, Stack: 0},
			50000006: {ID: 50000006, Type: 1, Stack: 0},
			50000007: {ID: 50000007, Type: 4, SubType: 1, Stack: 999},
			50000008: {ID: 50000008, Type: 24, Stack: 999999, Mana: 10000},
			50000009: {ID: 50000009, Type: 4, SubType: 1, Stack: 99, Gifts: []int64{105}},
			50000011: {ID: 50000011, Type: 4, SubType: 1, Stack: 99, Gifts: []int64{106}},
		},
		Gifts: map[int64]Gift{
			100: {ID: 100, Items: []int64{50000002}, ItemNums: []int64{3}, Drops: []int64{200}, Crystal: 5},
			101: {ID: 101, Items: []int64{50000005}, ItemNums: []int64{1}},
			102: {ID: 102, Items: []int64{50000006}, ItemNums: []int64{1}},
			103: {ID: 103, Items: []int64{50000007}, ItemNums: []int64{1}, LuckyCoin: 1},
			104: {ID: 104, Items: []int64{50000007}, ItemNums: []int64{1}, Equip: "17001|1"},
			105: {ID: 105, Items: []int64{50000008}, ItemNums: []int64{1}},
			106: {ID: 106, Drops: []int64{202}},
		},
		Dropboxes: map[int64]Dropbox{
			200: {ID: 200, Rolls: []DropRoll{{ID: 1, ItemID: 50000003, ItemNum: 2, Rate: 1, RollType: 1}}},
			201: {ID: 201, Rolls: []DropRoll{{ID: 1, ItemID: 50000002, ItemNum: 1, Rate: 1, RollType: 1}, {ID: 2, ItemID: 50000003, ItemNum: 1, Rate: 3, RollType: 1}}},
			202: {ID: 202, Rolls: []DropRoll{{ID: 1, ItemID: 50000008, ItemNum: 1, Rate: 1, RollType: 1}}},
		},
		VIP: map[int64]VIPRow{
			0:  {Level: 0, NumEnergy: 1, NumMidas: 1},
			15: {Level: 15, NumEnergy: 16, NumMidas: 300},
		},
		Monthly:     MonthlyPrivilege{NumEnergy: 4, NumMidas: 30},
		RefreshCost: map[int64]RefreshCost{1: {ID: 1, BuyEnergyCost: 50, BuyManaCost: 10, BuyManaRatioMillionths: 1000000}},
		Misc: Misc{BuyEnergyNum: 120, EnergyMaxLimit: 500, MidasBase: 20000, MidasLevelIncrease: 100,
			MidasFloatUpBasisPoints: 500, MidasCritTypes: []int64{1, 2}, MidasCritRates: []int64{9000, 1000}},
		DailyConsume: map[int64]DailyConsume{1: {ID: 1, Cost: 50, Num: 1, Value: 1}},
	}
}

type sequenceUniform []uint64

func (s sequenceUniform) Uniform(n uint64) uint64 {
	value := s[0]
	if value >= n {
		value = n - 1
	}
	return value
}

func TestSellAndItemUseRules(t *testing.T) {
	catalog := testCatalog()
	item := catalog.Items[50000002]
	key, unit, ok := SellUnitPrice(item)
	if !ok || key != "mana" || unit != 7 {
		t.Fatalf("sell price = %s %d %v", key, unit, ok)
	}
	if _, _, ok := SellUnitPrice(catalog.Items[50000007]); ok {
		t.Fatal("zero-price item is sellable")
	}
	if _, _, ok := SellUnitPrice(catalog.Items[50000005]); ok {
		t.Fatal("entity item is sellable")
	}
	if _, _, ok := SellUnitPrice(catalog.Items[50000006]); ok {
		t.Fatal("zero-stack item is sellable")
	}
	if gain, err := EnergyItemGain(catalog.Items[50000001], 2); err != nil || gain != 100 {
		t.Fatalf("energy gain = %d %v", gain, err)
	}
	if _, err := EnergyItemGain(item, 1); !errors.Is(err, ErrRefused) {
		t.Fatalf("non-energy item accepted: %v", err)
	}
	lines, err := MagicItemGrants(catalog.Items[50000004], 2)
	if err != nil || len(lines) != 2 || lines[0].Amount != 20 || lines[1].Amount != 4 {
		t.Fatalf("magic grants = %+v %v", lines, err)
	}
	if _, err := MagicItemGrants(item, 1); !errors.Is(err, ErrRefused) {
		t.Fatalf("non-magic item accepted: %v", err)
	}
}

func TestGoldenHandPipeline(t *testing.T) {
	catalog := testCatalog()
	mana, crit, cost, err := catalog.MidasMana(1, 1, 1, sequenceUniform{0, 0})
	if err != nil || mana != 20100 || crit != 1 || cost != 10 {
		t.Fatalf("single = %d %d %d %v", mana, crit, cost, err)
	}
	mana, crit, cost, err = catalog.MidasMana(1, 1, 10, sequenceUniform{0, 0})
	if err != nil || mana != 201000 || crit != 1 || cost != 10 {
		t.Fatalf("tenfold = %d %d %d %v", mana, crit, cost, err)
	}
	tenfoldCost, err := catalog.TenfoldCost(1)
	if err != nil || tenfoldCost != 60 {
		t.Fatalf("tenfold cost = %d %v", tenfoldCost, err)
	}
	allowance, err := catalog.MidasAllowance(15, true)
	if err != nil || allowance != 330 {
		t.Fatalf("midas allowance = %d %v", allowance, err)
	}
	energyAllowance, err := catalog.EnergyBuyAllowance(15, true)
	if err != nil || energyAllowance != 20 {
		t.Fatalf("energy allowance = %d %v", energyAllowance, err)
	}
}

type advancingUniform struct {
	values []uint64
	index  int
}

func (u *advancingUniform) Uniform(n uint64) uint64 {
	value := u.values[u.index]
	u.index++
	if value >= n {
		value = n - 1
	}
	return value
}

// TestMidasFloatBoundsArePinned pins the exact floor and ceiling of the
// contract's one-ceil pipeline from the source float/crit bounds, independent
// of any wallet balance.
func TestMidasFloatBoundsArePinned(t *testing.T) {
	catalog := testCatalog()
	low, crit, _, err := catalog.MidasMana(1, 1, 1, &advancingUniform{values: []uint64{0, 0}})
	if err != nil || crit != 1 || low != 20100 {
		t.Fatalf("lower bound = %d %d %v", low, crit, err)
	}
	high, crit, _, err := catalog.MidasMana(1, 1, 1, &advancingUniform{values: []uint64{9999, uint64(1)<<53 - 1}})
	if err != nil || crit != 2 || high != 42210 {
		t.Fatalf("upper bound = %d %d %v", high, crit, err)
	}
	tenfold, _, _, err := catalog.MidasMana(1, 1, 10, &advancingUniform{values: []uint64{9999, uint64(1)<<53 - 1}})
	if err != nil || tenfold != 422100 {
		t.Fatalf("tenfold upper bound = %d %v", tenfold, err)
	}
}

func TestBoxResolutionAndFailClosed(t *testing.T) {
	catalog := testCatalog()
	plan, err := catalog.ResolveBox(50000001, 100, 2)
	if err != nil || plan.Num != 2 || len(plan.Groups) != 1 {
		t.Fatalf("resolve = %+v %v", plan, err)
	}
	rewards, err := catalog.GiftRewards(plan.Gift, plan.Num)
	if err != nil || len(rewards.Stacks) != 1 || rewards.Stacks[0].Amount != 6 || rewards.Scalars[0].Amount != 10 {
		t.Fatalf("fixed rewards = %+v %v", rewards, err)
	}
	roll, err := catalog.DrawDrop(plan.Groups[0], sequenceUniform{0})
	if err != nil || roll.ItemID != 50000003 || roll.ItemNum != 2 {
		t.Fatalf("draw = %+v %v", roll, err)
	}
	if roll, err := catalog.DrawDrop(catalog.Dropboxes[201], sequenceUniform{2}); err != nil || roll.ID != 2 {
		t.Fatalf("weighted draw = %+v %v", roll, err)
	}
	hero, err := catalog.GiftRewards(catalog.Gifts[101], 1)
	if err != nil || len(hero.Heroes) != 1 || hero.Heroes[0] != 50000005 {
		t.Fatalf("hero reward = %+v %v", hero, err)
	}
	for giftID := int64(102); giftID <= 103; giftID++ {
		if _, err := catalog.GiftRewards(catalog.Gifts[giftID], 1); !errors.Is(err, ErrRefused) {
			t.Fatalf("gift %d was not refused fail-closed: %v", giftID, err)
		}
	}
	equipment, err := catalog.GiftRewards(catalog.Gifts[104], 1)
	if err != nil || len(equipment.Equipment) != 1 || equipment.Equipment[0].HeroTableID != 17001 || equipment.Equipment[0].Color != 1 {
		t.Fatalf("gear pack selector = %+v %v", equipment.Equipment, err)
	}
	catalog.Gifts[107] = Gift{ID: 107, Equip: "17001"}
	if _, err := catalog.GiftRewards(catalog.Gifts[107], 1); !errors.Is(err, ErrRefused) {
		t.Fatalf("malformed gear pack selector accepted: %v", err)
	}
	if _, err := catalog.ResolveBox(50000001, 999, 1); !errors.Is(err, ErrRefused) {
		t.Fatalf("foreign gift id accepted: %v", err)
	}
	if _, err := catalog.ResolveBox(50000001, 100, 1000); err != nil {
		t.Fatalf("a num above the definition stack is bounded by the locked player stack: %v", err)
	}
	if _, err := catalog.ResolveBox(50000006, 102, 1); !errors.Is(err, ErrRefused) {
		t.Fatalf("zero-stack item accepted: %v", err)
	}
}

type recordingUniform struct {
	script []uint64
	calls  []uint64
}

func (r *recordingUniform) Uniform(n uint64) uint64 {
	r.calls = append(r.calls, n)
	value := r.script[len(r.calls)-1]
	if value >= n {
		value = n - 1
	}
	return value
}

func TestBoxDrawScheduleIsUnitThenDropsOrder(t *testing.T) {
	catalog := testCatalog()
	catalog.Items[50000010] = Item{ID: 50000010, Type: 4, SubType: 1, Stack: 99, Gifts: []int64{300}}
	catalog.Gifts[300] = Gift{ID: 300, Items: []int64{50000002}, ItemNums: []int64{1}, Drops: []int64{201, 201}}
	plan, err := catalog.ResolveBox(50000010, 300, 2)
	if err != nil {
		t.Fatal(err)
	}
	stream := &recordingUniform{script: []uint64{0, 2, 2, 0}}
	rewards, err := catalog.RollBox(plan, stream)
	if err != nil {
		t.Fatal(err)
	}
	if len(stream.calls) != 4 {
		t.Fatalf("draw count = %d", len(stream.calls))
	}
	if rewards.Stacks[0].ItemID != 50000002 || rewards.Stacks[0].Amount != 2 {
		t.Fatalf("fixed stacks = %+v", rewards.Stacks)
	}
	drawn := rewards.Stacks[1:]
	want := []int64{50000002, 50000003, 50000003, 50000002}
	if len(drawn) != len(want) {
		t.Fatalf("drawn = %+v", drawn)
	}
	for index := range want {
		if drawn[index].ItemID != want[index] {
			t.Fatalf("draw %d = %d want %d (%+v)", index, drawn[index].ItemID, want[index], drawn)
		}
	}
}

// TestHorcruxRewardsRefuseBeforeMutation pins the type-24 horcrux family: a
// fixed gift row and a drawn drop both classify as generated spirit instances,
// the draw is still consumed exactly once, and a row with a blocked scalar
// refuses the whole gift.
func TestHorcruxRewardsRefuseBeforeMutation(t *testing.T) {
	catalog := testCatalog()
	fixed, err := catalog.GiftRewards(catalog.Gifts[105], 1)
	if err != nil || len(fixed.Spirits) != 1 || fixed.Spirits[0].ItemID != 50000008 || fixed.Spirits[0].Amount != 1 {
		t.Fatalf("fixed horcrux row = %+v %v", fixed.Spirits, err)
	}
	twice, err := catalog.GiftRewards(catalog.Gifts[105], 2)
	if err != nil || len(twice.Spirits) != 1 || twice.Spirits[0].Amount != 2 {
		t.Fatalf("two horcrux units = %+v %v", twice.Spirits, err)
	}
	if _, err := catalog.ResolveBox(50000009, 105, 1); err != nil {
		t.Fatalf("box with a fixed horcrux row does not resolve: %v", err)
	}
	plan, err := catalog.ResolveBox(50000011, 106, 1)
	if err != nil {
		t.Fatal(err)
	}
	for attempt := 0; attempt < 2; attempt++ {
		stream := &recordingUniform{script: []uint64{0}}
		rewards, err := catalog.RollBox(plan, stream)
		if err != nil || len(rewards.Spirits) != 1 || rewards.Spirits[0].ItemID != 50000008 || rewards.Spirits[0].Amount != 1 {
			t.Fatalf("rolled horcrux attempt %d = %+v %v", attempt, rewards.Spirits, err)
		}
		if len(stream.calls) != 1 {
			t.Fatalf("rolled horcrux attempt %d drew %d times", attempt, len(stream.calls))
		}
	}
	catalog.Gifts[108] = Gift{ID: 108, Items: []int64{50000007}, ItemNums: []int64{1}, LuckyCoin: 1, Equip: "17001|1"}
	if _, err := catalog.GiftRewards(catalog.Gifts[108], 1); !errors.Is(err, ErrRefused) {
		t.Fatalf("blocked scalar beside a gear pack was not refused: %v", err)
	}
}
