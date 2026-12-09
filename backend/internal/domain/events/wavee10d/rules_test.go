package wavee10d

import (
	"errors"
	"testing"
)

func TestLukangTables(t *testing.T) {
	if len(LukangRewards) != int(LukangDrawCount) {
		t.Fatalf("reward rows = %d, want %d", len(LukangRewards), LukangDrawCount)
	}
	for draw := 0; draw < int(LukangDrawCount); draw++ {
		total := int64(0)
		for _, reward := range LukangRewards {
			if reward.Rates[draw] < 0 {
				t.Fatalf("reward %d draw %d has a negative rate", reward.ID, draw+1)
			}
			total += reward.Rates[draw]
		}
		if total != 10000 {
			t.Fatalf("draw %d rates sum to %d, want 10000", draw+1, total)
		}
	}
	if LukangCosts[0] != 0 || LukangCosts[9] != 1700 {
		t.Fatalf("costs = %v", LukangCosts)
	}
	if len(LukangGiftIDs()) != 14 {
		t.Fatalf("gift ids = %v", LukangGiftIDs())
	}
}

func TestLukangPick(t *testing.T) {
	cases := []struct {
		draw  int64
		value uint64
		want  int64
	}{
		{draw: 1, value: 0, want: 4},
		{draw: 1, value: 29, want: 4},
		{draw: 1, value: 30, want: 5},
		{draw: 10, value: 0, want: 1},
	}
	for _, testCase := range cases {
		reward, err := LukangPick(testCase.draw, testCase.value)
		if err != nil {
			t.Fatalf("draw %d value %d: %v", testCase.draw, testCase.value, err)
		}
		if reward.ID != testCase.want {
			t.Fatalf("draw %d value %d = row %d, want %d", testCase.draw, testCase.value, reward.ID, testCase.want)
		}
	}
	if _, err := LukangPick(0, 0); !errors.Is(err, ErrInvalid) {
		t.Fatalf("draw 0 error = %v", err)
	}
}

func TestLukangRules(t *testing.T) {
	for draw := int64(1); draw <= LukangDrawCount; draw++ {
		if _, err := LukangCost(draw); err != nil {
			t.Fatalf("cost %d: %v", draw, err)
		}
	}
	if cost, _ := LukangCost(10); cost != 1700 {
		t.Fatalf("draw 10 cost = %d", cost)
	}
	if err := LukangDrawAllowed(9); err != nil {
		t.Fatalf("progress 9: %v", err)
	}
	if err := LukangDrawAllowed(10); !errors.Is(err, ErrRefused) {
		t.Fatalf("progress 10 error = %v", err)
	}
	extra, found := LukangExtraOf(1)
	if !found || extra.Progress != 3 {
		t.Fatalf("extra 1 = %+v found=%v", extra, found)
	}
	if err := LukangExtraAllowed(extra, 2, false); !errors.Is(err, ErrRefused) {
		t.Fatalf("extra at 2 draws error = %v", err)
	}
	if err := LukangExtraAllowed(extra, 3, false); err != nil {
		t.Fatalf("extra at 3 draws: %v", err)
	}
	if err := LukangExtraAllowed(extra, 3, true); !errors.Is(err, ErrRefused) {
		t.Fatalf("extra awarded error = %v", err)
	}
	details := LukangDetails(12, []int64{1, 0, 2, 1}, []int64{1})
	if details["progress"] != int64(10) {
		t.Fatalf("details progress = %#v", details["progress"])
	}
	flags := details["is_awarded"].([]int64)
	if len(flags) != 10 || flags[0] != 1 || flags[1] != 0 || flags[2] != 1 || flags[3] != 1 {
		t.Fatalf("is_awarded = %v", flags)
	}
	extraFlags := details["extra_awarded"].([]int64)
	if len(extraFlags) != 4 || extraFlags[0] != 1 || extraFlags[1] != 0 {
		t.Fatalf("extra_awarded = %v", extraFlags)
	}
}

func TestTreasureTables(t *testing.T) {
	groupTotal := int64(0)
	for _, group := range TreasureGroups {
		groupTotal += group.Rate
		dropTotal := int64(0)
		for _, drop := range group.Drops {
			if drop.Rate <= 0 || drop.Amount <= 0 || drop.ItemID <= 0 {
				t.Fatalf("group %d has drop %+v", group.ID, drop)
			}
			dropTotal += drop.Rate
		}
		if dropTotal != group.Rate {
			t.Fatalf("group %d drop rates sum to %d, want %d", group.ID, dropTotal, group.Rate)
		}
	}
	if groupTotal != 10000 {
		t.Fatalf("group rates sum to %d, want 10000", groupTotal)
	}
}

func TestTreasurePick(t *testing.T) {
	cases := []struct {
		value uint64
		want  int64
	}{
		{value: 0, want: TreasureSXGroup},
		{value: 29, want: TreasureSXGroup},
		{value: 30, want: TreasureNormalGroup},
		{value: 854, want: TreasureNormalGroup},
		{value: 855, want: TreasureItemGroup},
	}
	for _, testCase := range cases {
		group, err := TreasurePickGroup(testCase.value)
		if err != nil {
			t.Fatalf("value %d: %v", testCase.value, err)
		}
		if group.ID != testCase.want {
			t.Fatalf("group value %d = %d, want %d", testCase.value, group.ID, testCase.want)
		}
	}
	group, _ := TreasureGroupOf(TreasureItemGroup)
	drop, err := TreasurePickDrop(group, 0)
	if err != nil {
		t.Fatal(err)
	}
	if drop.ItemID != 50001125 || drop.Amount != 1 || drop.Hero {
		t.Fatalf("first item drop = %+v", drop)
	}
	heroGroup, _ := TreasureGroupOf(TreasureSXGroup)
	heroDrop, err := TreasurePickDrop(heroGroup, 0)
	if err != nil || !heroDrop.Hero {
		t.Fatalf("first SX drop = %+v err=%v", heroDrop, err)
	}
}

func TestTreasurePity(t *testing.T) {
	if TreasureForceSX(48) || !TreasureForceSX(49) || !TreasureForceSX(50) {
		t.Fatal("SX pity boundary is wrong")
	}
	if got := TreasureSXCount(nil); got != 0 {
		t.Fatalf("empty sx count = %d", got)
	}
	if got := TreasureSXCount([]int64{2, 3, 1, 2}); got != 2 {
		t.Fatalf("sx count = %d, want 2", got)
	}
	counts := make([]int64, 60)
	for index := range counts {
		counts[index] = TreasureNormalGroup
	}
	if got := TreasureSXCount(counts); got != TreasureSXPity {
		t.Fatalf("capped sx count = %d, want %d", got, TreasureSXPity)
	}
	details := TreasureDetails(nil, 3)
	record, ok := details["record"].([]map[string]any)
	if !ok || len(record) != 0 || details["sx_count"] != int64(3) {
		t.Fatalf("details = %#v", details)
	}
}

func TestTreasureTenDrawGirlGuarantee(t *testing.T) {
	cases := []struct {
		name      string
		ordinal   int64
		times     int64
		sxCount   int64
		girlDrawn bool
		wantID    int64
		wantForce bool
	}{
		{name: "tenth draw forces normal", ordinal: 9, times: TreasureDrawTen, wantID: TreasureNormalGroup, wantForce: true},
		{name: "earlier draw is not forced", ordinal: 8, times: TreasureDrawTen, wantForce: false},
		{name: "a girl already drawn", ordinal: 9, times: TreasureDrawTen, sxCount: 5, girlDrawn: true, wantForce: false},
		{name: "single draw is not forced", ordinal: 0, times: TreasureDrawOne, wantForce: false},
		{name: "SX pity wins at the tenth draw", ordinal: 9, times: TreasureDrawTen, sxCount: TreasureSXPity - 1, wantID: TreasureSXGroup, wantForce: true},
		{name: "SX pity wins before the tenth draw", ordinal: 0, times: TreasureDrawTen, sxCount: TreasureSXPity - 1, wantID: TreasureSXGroup, wantForce: true},
		{name: "SX pity not yet due at the tenth draw", ordinal: 9, times: TreasureDrawTen, sxCount: TreasureSXPity - 2, wantID: TreasureNormalGroup, wantForce: true},
	}
	for _, testCase := range cases {
		id, forced := TreasureForcedGroup(testCase.ordinal, testCase.times, testCase.sxCount, testCase.girlDrawn)
		if id != testCase.wantID || forced != testCase.wantForce {
			t.Fatalf("%s = (%d,%v), want (%d,%v)", testCase.name, id, forced, testCase.wantID, testCase.wantForce)
		}
	}
	for _, drop := range mustTreasureGroup(t, TreasureNormalGroup).Drops {
		if !drop.Hero {
			t.Fatalf("NORMAL pool drop %+v is not a girl", drop)
		}
	}
}

func mustTreasureGroup(t *testing.T, id int64) TreasureGroup {
	t.Helper()
	group, found := TreasureGroupOf(id)
	if !found {
		t.Fatalf("group %d missing", id)
	}
	return group
}

func TestTreasureCost(t *testing.T) {
	if crystal, tickets, err := TreasureCost(TreasureDrawOne, false); err != nil || crystal != 300 || tickets != 0 {
		t.Fatalf("one crystal = %d/%d err=%v", crystal, tickets, err)
	}
	if crystal, tickets, err := TreasureCost(TreasureDrawTen, false); err != nil || crystal != 2700 || tickets != 0 {
		t.Fatalf("ten crystal = %d/%d err=%v", crystal, tickets, err)
	}
	if crystal, tickets, err := TreasureCost(TreasureDrawTen, true); err != nil || crystal != 0 || tickets != 10 {
		t.Fatalf("ten cards = %d/%d err=%v", crystal, tickets, err)
	}
	if _, _, err := TreasureCost(2, false); !errors.Is(err, ErrInvalid) {
		t.Fatalf("bundle 2 error = %v", err)
	}
}

func TestContractRules(t *testing.T) {
	if err := ContractPurchaseAllowed(1, 0); err != nil {
		t.Fatalf("first ticket: %v", err)
	}
	if err := ContractPurchaseAllowed(20, 0); err != nil {
		t.Fatalf("twenty tickets: %v", err)
	}
	if err := ContractPurchaseAllowed(1, ContractTicketLimit); !errors.Is(err, ErrRefused) {
		t.Fatalf("past the limit error = %v", err)
	}
	if err := ContractPurchaseAllowed(0, 0); !errors.Is(err, ErrInvalid) {
		t.Fatalf("zero tickets error = %v", err)
	}
	details := ContractDetails(7, 0)
	if details["buy_times"] != int64(7) || details["up_count"] != int64(0) {
		t.Fatalf("contract details = %#v", details)
	}
}
