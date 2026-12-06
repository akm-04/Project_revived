package wavee11e

import "testing"

func TestStarRollBounds(t *testing.T) {
	floor, found := StarFloorOf(1)
	if !found {
		t.Fatal("floor 1 missing")
	}
	if outcome := StarRoll(floor, 0); !outcome.Exit {
		t.Fatalf("roll 0 = %#v, want exit", outcome)
	}
	if outcome := StarRoll(floor, 100); outcome.Special != 1 {
		t.Fatalf("roll 100 = %#v, want special 1", outcome)
	}
	if outcome := StarRoll(floor, 5600); !outcome.Normal {
		t.Fatalf("roll 5600 = %#v, want normal", outcome)
	}
	if outcome := StarRoll(floor, 6000); outcome != (StarOutcome{}) {
		t.Fatalf("roll 6000 = %#v, want empty", outcome)
	}
}

func TestStarAreas(t *testing.T) {
	area, err := StarArea(1, 7)
	if err != nil || len(area) != 1 || area[0] != 7 {
		t.Fatalf("type 1 area = %v %v", area, err)
	}
	// Cell 8 is row 2 column 2, so the cross is complete.
	area, err = StarArea(2, 8)
	if err != nil || len(area) != 5 {
		t.Fatalf("type 2 area = %v %v", area, err)
	}
	// Cell 7 is the first column, so the cross is clipped by the board edge.
	area, err = StarArea(2, 7)
	if err != nil || len(area) != 4 {
		t.Fatalf("clipped type 2 area = %v %v", area, err)
	}
	for _, cell := range area {
		if cell < 1 || cell > StarTreasureCells {
			t.Fatalf("cross left the board: %v", area)
		}
	}
	if _, err := StarArea(1, 0); err == nil {
		t.Fatal("location 0 accepted")
	}
	// Types 3 and 4 have no stock area, so they are refused rather than guessed.
	if _, err := StarArea(3, 8); err == nil {
		t.Fatal("type 3 accepted")
	}
}

func TestStarDrawDropIsBoundedByPool(t *testing.T) {
	drop, err := StarDrawDrop(StarNormalDrops1, 0)
	if err != nil || drop.ItemID != 50001001 || drop.Amount != 3 {
		t.Fatalf("first drop = %#v %v", drop, err)
	}
}

func TestStarNextFloorKeepsMaximum(t *testing.T) {
	next, maximum, err := StarNextFloor(3, 5)
	if err != nil || next != 4 || maximum != 5 {
		t.Fatalf("next = %d/%d %v", next, maximum, err)
	}
	next, maximum, err = StarNextFloor(5, 5)
	if err != nil || next != 6 || maximum != 6 {
		t.Fatalf("next = %d/%d %v", next, maximum, err)
	}
	if _, _, err := StarNextFloor(9, 9); err == nil {
		t.Fatal("floor 9 advanced")
	}
}

func TestStickChooseIsDistinctAndDeterministic(t *testing.T) {
	open := []int64{1, 2, 3, 4, 5}
	picked, err := StickChoose(open, []uint64{0, 0, 0}, 3)
	if err != nil || len(picked) != 3 {
		t.Fatalf("picked = %v %v", picked, err)
	}
	seen := map[int64]bool{}
	for _, id := range picked {
		if seen[id] {
			t.Fatalf("duplicate pick %v", picked)
		}
		seen[id] = true
	}
	if _, err := StickChoose(open, []uint64{0}, 2); err == nil {
		t.Fatal("short entropy accepted")
	}
}

func TestStickFuAndPoints(t *testing.T) {
	if fu, bans := StickFu(4, 1); fu != 0 || bans != 1 {
		t.Fatalf("fu = %d bans = %d", fu, bans)
	}
	if fu, bans := StickFu(0, 10); fu != 0 || bans != 2 {
		t.Fatalf("fu = %d bans = %d", fu, bans)
	}
	if points := StickPoints([]int64{1, 2, 3}); points != 3 {
		t.Fatalf("points = %d", points)
	}
}

func TestStickResetCharged(t *testing.T) {
	if left, charged := StickResetCharged(1); left != 0 || charged {
		t.Fatalf("first reset = %d %v, want free", left, charged)
	}
	if _, charged := StickResetCharged(0); !charged {
		t.Fatal("second reset = free, want charged")
	}
}

func TestIsHero(t *testing.T) {
	if !IsHero(10001274) || IsHero(50001155) || IsHero(20001223) {
		t.Fatal("hero range misclassified")
	}
}

func TestStarSuperChance(t *testing.T) {
	if StarSuperChance(0) != 0 || StarSuperChance(1) != StarTreasureSummonStep || StarSuperChance(1000) != StarTreasureRateBase {
		t.Fatalf("super chance = %d/%d/%d", StarSuperChance(0), StarSuperChance(1), StarSuperChance(1000))
	}
}

func TestStickPurchaseAllowed(t *testing.T) {
	row, found := StickShopOf(1)
	if !found {
		t.Fatal("shop row 1 missing")
	}
	if err := StickPurchaseAllowed(row, 0, row.Point); err != nil {
		t.Fatalf("buy = %v", err)
	}
	if err := StickPurchaseAllowed(row, 1, row.Point*2); err == nil {
		t.Fatal("limit ignored")
	}
	if err := StickPurchaseAllowed(row, 0, row.Point-1); err == nil {
		t.Fatal("balance ignored")
	}
}

func TestStickRankRewardOf(t *testing.T) {
	if _, ok := StickRankRewardOf(0); ok {
		t.Fatal("rank 0 should not match")
	}
	if _, ok := StickRankRewardOf(51); ok {
		t.Fatal("rank 51 should not match")
	}
	r1, ok := StickRankRewardOf(1)
	if !ok || len(r1.Items) != 2 || r1.Items[0].ItemID != 50035018 || r1.Items[1].ItemID != 50005165 {
		t.Fatalf("rank 1 = %+v (ok=%v)", r1, ok)
	}
	r4, ok := StickRankRewardOf(4)
	if !ok || len(r4.Items) != 1 || r4.Items[0].ItemID != 50005165 {
		t.Fatalf("rank 4 = %+v (ok=%v)", r4, ok)
	}
	r50, ok := StickRankRewardOf(50)
	if !ok || len(r50.Items) != 1 || r50.Items[0].ItemID != 50005164 {
		t.Fatalf("rank 50 = %+v (ok=%v)", r50, ok)
	}
}
