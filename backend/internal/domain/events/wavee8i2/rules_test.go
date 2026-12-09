package wavee8i2

import (
	"encoding/json"
	"errors"
	"testing"
)

func TestHotSpringRowsMatchClientTables(t *testing.T) {
	first := HotSpringRows(HotSpring1124ActivityID)
	if len(first) != 3 {
		t.Fatalf("1124 rows = %d, want 3", len(first))
	}
	want := []ChargeRow{
		{ID: 1, Charge: 14688, GiftID: 90005011, Excludes: []int64{2}},
		{ID: 2, Charge: 22700, GiftID: 90005012, Excludes: []int64{1, 3}},
		{ID: 3, Charge: 13688, GiftID: 90005013, Excludes: []int64{2}},
	}
	for index, row := range want {
		got := first[index]
		if got.ID != row.ID || got.Charge != row.Charge || got.GiftID != row.GiftID {
			t.Fatalf("1124 row %d = %#v, want %#v", index, got, row)
		}
		if len(got.Excludes) != len(row.Excludes) {
			t.Fatalf("1124 row %d excludes = %v, want %v", index, got.Excludes, row.Excludes)
		}
		for position := range row.Excludes {
			if got.Excludes[position] != row.Excludes[position] {
				t.Fatalf("1124 row %d excludes = %v, want %v", index, got.Excludes, row.Excludes)
			}
		}
	}
	second := HotSpringRows(HotSpring1231ActivityID)
	if second[0].Charge != 10588 || second[1].Charge != 15500 || second[2].Charge != 8788 {
		t.Fatalf("1231 charges = %d,%d,%d", second[0].Charge, second[1].Charge, second[2].Charge)
	}
	if second[0].GiftID != 99091006 || second[1].GiftID != 99091007 || second[2].GiftID != 99091008 {
		t.Fatalf("1231 gifts = %d,%d,%d", second[0].GiftID, second[1].GiftID, second[2].GiftID)
	}
	if gifts := HotSpringGiftIDs(HotSpring1124ActivityID); len(gifts) != 3 || gifts[0] != 90005011 {
		t.Fatalf("1124 gift ids = %v", gifts)
	}
	if _, found := HotSpringRowOf(HotSpring1124ActivityID, 4); found {
		t.Fatal("row 4 must not exist")
	}
}

func TestHotSpringDetailsAndClaimGates(t *testing.T) {
	details, err := HotSpringDetails(HotSpring1124ActivityID, map[int64]bool{1: true}, 30000)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(details)
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != `{"award_str":[1,0,0],"charge":30000}` {
		t.Fatalf("1124 details = %s", raw)
	}

	row, found := HotSpringRowOf(HotSpring1124ActivityID, 1)
	if !found {
		t.Fatal("row 1 missing")
	}
	if err := HotSpringClaimAllowed(HotSpring1124ActivityID, row, nil, 14688); err != nil {
		t.Fatalf("row 1 at exact charge: %v", err)
	}
	if err := HotSpringClaimAllowed(HotSpring1124ActivityID, row, nil, 14687); !errors.Is(err, ErrRefused) {
		t.Fatalf("row 1 below charge: %v", err)
	}
	bundle, _ := HotSpringRowOf(HotSpring1124ActivityID, 2)
	if err := HotSpringClaimAllowed(HotSpring1124ActivityID, bundle, map[int64]bool{1: true}, 50000); !errors.Is(err, ErrRefused) {
		t.Fatalf("row 2 after row 1: %v", err)
	}
	left, _ := HotSpringRowOf(HotSpring1124ActivityID, 3)
	if err := HotSpringClaimAllowed(HotSpring1124ActivityID, left, map[int64]bool{1: true}, 14688+13688); err != nil {
		t.Fatalf("row 3 after row 1: %v", err)
	}
	if err := HotSpringClaimAllowed(HotSpring1124ActivityID, left, map[int64]bool{1: true}, 14688+13687); !errors.Is(err, ErrRefused) {
		t.Fatalf("row 3 after row 1 below the sum: %v", err)
	}
}

func TestFundRowsMatchClientTable(t *testing.T) {
	tiers := FundTiers()
	if len(tiers) != 3 {
		t.Fatalf("fund tiers = %d, want 3", len(tiers))
	}
	wantCosts := []int64{800, 3500, 7000}
	wantVIP := []int64{2, 4, 5}
	for index, tier := range tiers {
		if tier.Cost != wantCosts[index] || tier.VIPRequirement != wantVIP[index] {
			t.Fatalf("fund %d = %#v", index, tier)
		}
		if len(tier.Rebates) != 6 || tier.Rebates[0].Level != 15 || tier.Rebates[5].Level != 75 {
			t.Fatalf("fund %d rebates = %#v", index, tier.Rebates)
		}
	}
	first := tiers[0]
	if first.Rebates[0].Diamonds != 800 || first.Rebates[1].Diamonds != 100 {
		t.Fatalf("fund 1 rebates = %#v", first.Rebates)
	}
	wantedLevels := []int64{15, 35, 45, 55, 65, 75}
	for index, wanted := range wantedLevels {
		rebate, found := FundRebateAt(1, int64(index)+1)
		if !found || rebate.Level != wanted {
			t.Fatalf("fund 1 position %d = %#v,%v, want level %d", index+1, rebate, found, wanted)
		}
	}
	for _, position := range []int64{-1, 0, 7} {
		if _, found := FundRebateAt(1, position); found {
			t.Fatalf("fund 1 position %d must not exist", position)
		}
	}
	if _, found := FundTierOf(4); found {
		t.Fatal("fund 4 must not exist")
	}
	if rowID := FundRowID(1, 15); rowID != 115 {
		t.Fatalf("fund row id = %d, want 115", rowID)
	}
	tierID, level, ok := FundRowParts(115)
	if !ok || tierID != 1 || level != 15 {
		t.Fatalf("fund row parts = %d,%d,%v", tierID, level, ok)
	}
	if _, _, ok := FundRowParts(116); ok {
		t.Fatal("116 is not a rebate row")
	}
	if FundPurchaseRowID(1) == FundRowID(1, 15) {
		t.Fatal("purchase marker collides with a rebate row")
	}
}

func TestFundDetailsAndGates(t *testing.T) {
	claimed := map[int64][]bool{
		1: {true, false, false, false, false, false},
		2: {},
		3: {false, false, false, false, false, true},
	}
	if _, err := FundDetails([]bool{true, false, false}, claimed); !errors.Is(err, ErrInvalid) {
		t.Fatalf("short rebate list: %v", err)
	}
	claimed[2] = make([]bool, 6)
	details, err := FundDetails([]bool{true, false, false}, claimed)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(details)
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != `{"is_awards_1":[1,0,0,0,0,0],"is_awards_2":[0,0,0,0,0,0],"is_awards_3":[0,0,0,0,0,1],"is_buy":[1,0,0]}` {
		t.Fatalf("fund details = %s", raw)
	}

	tier, found := FundTierOf(1)
	if !found {
		t.Fatal("fund 1 missing")
	}
	rebate, found := FundRebateOf(1, 15)
	if !found {
		t.Fatal("fund 1 rebate 15 missing")
	}
	if err := FundPurchaseAllowed(tier, 2, false); err != nil {
		t.Fatalf("fund 1 buy: %v", err)
	}
	if err := FundPurchaseAllowed(tier, 1, false); !errors.Is(err, ErrRefused) {
		t.Fatalf("fund 1 under VIP: %v", err)
	}
	if err := FundPurchaseAllowed(tier, 5, true); !errors.Is(err, ErrRefused) {
		t.Fatalf("fund 1 rebuy: %v", err)
	}
	if err := FundClaimAllowed(tier, rebate, true, false, 15); err != nil {
		t.Fatalf("fund 1 rebate 15: %v", err)
	}
	if err := FundClaimAllowed(tier, rebate, false, false, 15); !errors.Is(err, ErrRefused) {
		t.Fatalf("fund 1 unbought: %v", err)
	}
	if err := FundClaimAllowed(tier, rebate, true, false, 14); !errors.Is(err, ErrRefused) {
		t.Fatalf("fund 1 under level: %v", err)
	}
	if err := FundClaimAllowed(tier, rebate, true, true, 15); !errors.Is(err, ErrRefused) {
		t.Fatalf("fund 1 reclaied: %v", err)
	}
}
