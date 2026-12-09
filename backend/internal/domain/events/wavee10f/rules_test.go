package wavee10f

import "testing"

func TestAttrRangeRewardOf(t *testing.T) {
	cases := []struct {
		rank    int64
		range_  int64
		crystal int64
		items   int64
	}{
		{1, 1, 500, 180},
		{2, 2, 450, 100},
		{3, 3, 400, 80},
		{4, 10, 300, 50},
		{10, 10, 300, 50},
		{11, 20, 200, 40},
		{20, 20, 200, 40},
		{21, 100, 100, 30},
		{100, 100, 100, 30},
		{101, 10000, 50, 20},
		{10000, 10000, 50, 20},
	}
	for _, test := range cases {
		reward, found := AttrRangeRewardOf(test.rank)
		if !found {
			t.Fatalf("rank %d has no reward", test.rank)
		}
		if reward.Range != test.range_ || reward.Crystal != test.crystal || reward.ItemID != 40001040 || reward.ItemNum != test.items {
			t.Fatalf("rank %d reward = %+v", test.rank, reward)
		}
	}
	if _, found := AttrRangeRewardOf(0); found {
		t.Fatal("rank 0 must have no reward")
	}
	if _, found := AttrRangeRewardOf(10001); found {
		t.Fatal("rank 10001 must have no reward")
	}
}

func TestNewServerPushTables(t *testing.T) {
	packs := NewServerPushPacks()
	if len(packs) != 6 {
		t.Fatalf("packs = %d, want 6", len(packs))
	}
	wantedOrder := []int64{80006006, 80006001, 80006002, 80006003, 80006004, 80006005}
	for index, chargeID := range wantedOrder {
		if packs[index].ChargeID != chargeID {
			t.Fatalf("pack %d = %d, want %d", index, packs[index].ChargeID, chargeID)
		}
		pack, found := NewServerPushPackOfCharge(chargeID)
		if !found || pack != packs[index] {
			t.Fatalf("pack of charge %d = %+v found=%v", chargeID, pack, found)
		}
	}
	if _, found := NewServerPushPackOfCharge(80009999); found {
		t.Fatal("an unknown charge id must not resolve")
	}
	if got := NewServerPushBuyPeriod(80006006); got != "pack_buy:80006006" {
		t.Fatalf("period = %q", got)
	}
}

func TestNewServerPushBuyTimes(t *testing.T) {
	if got := NewServerPushBuyTimes(nil); got != "0|0|0|0|0|0" {
		t.Fatalf("empty buy_times = %q", got)
	}
	counts := map[int64]int64{80006006: 2, 80006002: 5, 80006005: 1}
	if got := NewServerPushBuyTimes(counts); got != "2|0|5|0|0|1" {
		t.Fatalf("buy_times = %q", got)
	}
	details := NewServerPushDetails(1700000000, counts)
	if details["lev_time"] != int64(1700000000) || details["buy_times"] != "2|0|5|0|0|1" {
		t.Fatalf("details = %#v", details)
	}
}
