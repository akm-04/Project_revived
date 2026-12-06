package wavee10c

import (
	"errors"
	"testing"
)

func TestEveryChestPoolHasPositiveRates(t *testing.T) {
	for _, activityID := range []int64{Activity1106ID, Activity1206ID} {
		for awardID := int64(1); awardID <= ChestTierCount; awardID++ {
			pool, found := BoxPool(activityID, awardID)
			if !found || len(pool) == 0 {
				t.Fatalf("activity %d award %d pool missing", activityID, awardID)
			}
			total := int64(0)
			for _, hero := range pool {
				if hero.HeroID <= 0 || hero.Rate <= 0 {
					t.Fatalf("activity %d award %d row = %#v", activityID, awardID, hero)
				}
				total += hero.Rate
			}
			// activity_chest.lua type 3 sums to 9700, so the bound is real data,
			// not the client's nominal 10000.
			if total < 9000 || total > 10200 {
				t.Fatalf("activity %d award %d total rate = %d", activityID, awardID, total)
			}
		}
	}
	if _, found := BoxPool(Activity1106ID, 0); found {
		t.Fatal("award 0 must not resolve")
	}
	if _, found := BoxPool(9999, 1); found {
		t.Fatal("unknown activity must not resolve")
	}
}

func TestPickHeroFollowsTheWeightOrder(t *testing.T) {
	pool, _ := BoxPool(Activity1106ID, 1)
	// The first row covers 0..2099 of the 10000-point wheel.
	if hero, err := PickHero(pool, 0); err != nil || hero.HeroID != 10001143 {
		t.Fatalf("roll 0 = %#v, %v", hero, err)
	}
	if hero, err := PickHero(pool, 2100); err != nil || hero.HeroID != 10001256 {
		t.Fatalf("roll 2100 = %#v, %v", hero, err)
	}
	if hero, err := PickHero(pool, 9999); err != nil || hero.HeroID != 10001113 {
		t.Fatalf("roll 9999 = %#v, %v", hero, err)
	}
	last := pool[len(pool)-1]
	if hero, err := PickHero(pool, 10000); err != nil || hero.HeroID != pool[0].HeroID {
		t.Fatalf("wrapped roll = %#v, %v (last row %#v)", hero, err, last)
	}
}

func TestMagicCardAndBonusScrolls(t *testing.T) {
	for value := uint64(0); value < 12; value++ {
		card := MagicCard(value)
		if card < 0 || card > 5 {
			t.Fatalf("card %d out of range", card)
		}
		want := int64(0)
		if card > 0 {
			want = 2 * card
		}
		if got := BonusScrolls(card); got != want {
			t.Fatalf("bonus of card %d = %d, want %d", card, got, want)
		}
	}
	if got := ScrollItem(10001260); got != 40001260 {
		t.Fatalf("scroll item = %d, want 40001260", got)
	}
}

func TestChestCostsAndGates(t *testing.T) {
	cases := []struct {
		activityID int64
		awardID    int64
		crystal    int64
		tickets    int64
		vip        int64
	}{
		{Activity1106ID, 1, 2355, 0, 9},
		{Activity1106ID, 2, 3055, 0, 5},
		{Activity1106ID, 3, 1055, 0, 0},
		{Activity1206ID, 1, 0, 8, 9},
		{Activity1206ID, 2, 0, 9, 5},
		{Activity1206ID, 3, 0, 3, 0},
	}
	for _, row := range cases {
		crystal, tickets, ok := BoxCost(row.activityID, row.awardID)
		if !ok || crystal != row.crystal || tickets != row.tickets {
			t.Fatalf("cost %d/%d = %d/%d/%v", row.activityID, row.awardID, crystal, tickets, ok)
		}
		vip, known := VIPRequirement(row.awardID)
		if !known || vip != row.vip {
			t.Fatalf("vip %d = %d/%v", row.awardID, vip, known)
		}
	}
	if _, _, ok := BoxCost(Activity1106ID, 4); ok {
		t.Fatal("award 4 must not have a cost")
	}
}

func TestAliceBoxPointsAndDetails(t *testing.T) {
	if got := AliceBoxPoints(20000, map[int64]int64{1: 1, 2: 2}); got != 20000-2588-2*5188 {
		t.Fatalf("points = %d", got)
	}
	if got := AliceBoxPoints(10, nil); got != 10 {
		t.Fatalf("plain points = %d, want 10", got)
	}
	if got := AliceBoxPoints(-5, nil); got != 0 {
		t.Fatalf("negative recharge points = %d, want 0", got)
	}
	details := AliceBoxDetails(300, map[int64]int64{2: 1})
	baseInfo, ok := details["base_info"].(map[string]any)
	if !ok {
		t.Fatalf("base_info = %#v", details["base_info"])
	}
	if baseInfo["charge_count"] != int64(300) {
		t.Fatalf("charge_count = %#v", baseInfo["charge_count"])
	}
	awarded := baseInfo["is_awarded"].([]int64)
	if len(awarded) != 3 || awarded[0] != 0 || awarded[1] != 1 || awarded[2] != 0 {
		t.Fatalf("is_awarded = %v", awarded)
	}
}

func TestAliceBoxClaimGate(t *testing.T) {
	row, found := AliceBoxRowOf(2)
	if !found || row.Cost != 5188 || row.Limit != 2 || row.GiftID != 90001769 {
		t.Fatalf("row = %#v", row)
	}
	if err := AliceBoxClaimAllowed(row, 0, 5188); err != nil {
		t.Fatalf("allowed = %v", err)
	}
	if err := AliceBoxClaimAllowed(row, 0, 5187); !errors.Is(err, ErrRefused) {
		t.Fatalf("short points err = %v", err)
	}
	if err := AliceBoxClaimAllowed(row, 2, 100000); !errors.Is(err, ErrRefused) {
		t.Fatalf("limit err = %v", err)
	}
	if _, found := AliceBoxRowOf(4); found {
		t.Fatal("row 4 must not exist")
	}
	gifts := AliceBoxGiftIDs()
	if len(gifts) != 3 || gifts[2] != 90001770 {
		t.Fatalf("gifts = %v", gifts)
	}
}
