package wavee8d2

import (
	"errors"
	"testing"
	"time"
)

func gmt8() *time.Location { return time.FixedZone("GMT+8", 8*3600) }

func TestRowsMatchTheStockTables(t *testing.T) {
	if len(PetGrowthRows()) != 5 || len(BarleyBankPhases()) != 2 || len(MizhuVaultRows()) != 7 || len(SupplyBoxRows()) != 5 {
		t.Fatalf("row counts = %d/%d/%d/%d", len(PetGrowthRows()), len(BarleyBankPhases()), len(MizhuVaultRows()), len(SupplyBoxRows()))
	}
	if row, ok := PetGrowthRowOf(5); !ok || row.Threshold != 16800 || len(row.GiftIDs) != 3 || row.GiftIDs[0] != 90001369 {
		t.Fatalf("activity_petsell row 5 = %+v", row)
	}
	if phase, ok := BarleyBankPhaseOf(2); !ok || phase.Numerator != 1 || phase.Denominator != 10 {
		t.Fatalf("bank phase 2 = %+v", phase)
	}
	if row, ok := MizhuVaultRowOf(7); !ok || row.Threshold != 40000 || row.GiftIDs[2] != 99002232 {
		t.Fatalf("mizhu row 7 = %+v", row)
	}
	if row, ok := SupplyBoxRowOf(5); !ok || row.Level != 50 || row.GiftID != 91207024 || row.ChargeID != 80004025 || row.DiscountChargeID != 80004030 {
		t.Fatalf("supply box row 5 = %+v", row)
	}
	if row, ok := SupplyBoxRowOfCharge(80004026); !ok || row.ID != 1 {
		t.Fatalf("supply box charge 80004026 = %+v", row)
	}
	if _, ok := SupplyBoxRowOfCharge(80004031); ok {
		t.Fatal("supply box charge 80004031 exists")
	}
	if gifts := GiftIDs(1098); len(gifts) != 0 {
		t.Fatalf("1098 gifts = %v", gifts)
	}
	if gifts := GiftIDs(1205); len(gifts) != 21 || gifts[0] != 99002212 || gifts[20] != 99002232 {
		t.Fatalf("1205 gifts = %v", gifts)
	}
}

func TestPetGrowthChoiceAndDetails(t *testing.T) {
	row, ok := PetGrowthRowOf(2)
	if !ok {
		t.Fatal("row 2 missing")
	}
	choice, giftID, err := PetGrowthChoice(row, 90001361)
	if err != nil || choice != 2 || giftID != 90001361 {
		t.Fatalf("choice = %d/%d err=%v", choice, giftID, err)
	}
	if _, _, err := PetGrowthChoice(row, 90001002); !errors.Is(err, ErrRefused) {
		t.Fatalf("outside gift error = %v", err)
	}
	details := PetGrowthDetails(3280, map[int64]bool{1: true})
	isAwards := details["is_awards"].([]int64)
	canAward := details["can_award"].([]int64)
	if details["charge_count"] != int64(3280) {
		t.Fatalf("charge = %v", details["charge_count"])
	}
	if isAwards[0] != 1 || isAwards[1] != 0 || canAward[0] != 0 || canAward[1] != 1 || canAward[2] != 1 || canAward[3] != 0 {
		t.Fatalf("1063 details = %#v", details)
	}
}

func TestBarleyBankWindowsAndDetails(t *testing.T) {
	start := time.Date(2026, 12, 1, 6, 0, 0, 0, gmt8())
	from, to, ok := BarleyBankPhaseWindow(1, start, nil)
	if !ok || !from.Equal(start) || !to.Equal(start.Add(72*time.Hour)) {
		t.Fatalf("phase 1 window = %s..%s ok=%v", from, to, ok)
	}
	from, to, ok = BarleyBankPhaseWindow(2, start, nil)
	if !ok || !from.Equal(start.Add(72*time.Hour)) || !to.Equal(start.Add(168*time.Hour)) {
		t.Fatalf("phase 2 window = %s..%s ok=%v", from, to, ok)
	}
	if err := BarleyBankClaimAllowed(1, 100, start.Add(72*time.Hour), start); !errors.Is(err, ErrRefused) {
		t.Fatalf("phase 1 at its end = %v", err)
	}
	if err := BarleyBankClaimAllowed(1, 100, start.Add(72*time.Hour+time.Second), start); err != nil {
		t.Fatalf("phase 1 after its end = %v", err)
	}
	if err := BarleyBankClaimAllowed(2, 0, start.Add(168*time.Hour+time.Second), start); !errors.Is(err, ErrRefused) {
		t.Fatalf("phase 2 without charge = %v", err)
	}
	if got := BarleyBankRebate(BarleyBankPhase{ID: 1, Numerator: 2, Denominator: 10}, 5000); got != 1000 {
		t.Fatalf("phase 1 rebate = %d", got)
	}
	if got := BarleyBankRebate(BarleyBankPhase{ID: 2, Numerator: 1, Denominator: 10}, 5055); got != 505 {
		t.Fatalf("phase 2 rebate = %d", got)
	}
	details := BarleyBankDetails(start, [2]int64{1000, 5000}, map[int64]bool{1: true})
	isAwarded := details["is_awarded"].([]int64)
	charges := details["charge_count"].([]int64)
	if details["begin_time"] != start.Unix() || charges[0] != 1000 || charges[1] != 5000 || isAwarded[0] != 1 || isAwarded[1] != 0 {
		t.Fatalf("1098 details = %#v", details)
	}
	if period := BarleyBankPhasePeriod(2); period != "bank:2" {
		t.Fatalf("phase period = %s", period)
	}
}

func TestMizhuVaultChoiceAndDetails(t *testing.T) {
	row, ok := MizhuVaultRowOf(4)
	if !ok {
		t.Fatal("row 4 missing")
	}
	choice, giftID, err := MizhuVaultChoice(row, 3)
	if err != nil || choice != 3 || giftID != 99002223 {
		t.Fatalf("choice = %d/%d err=%v", choice, giftID, err)
	}
	if _, _, err := MizhuVaultChoice(row, 4); !errors.Is(err, ErrRefused) {
		t.Fatalf("position 4 error = %v", err)
	}
	details := MizhuVaultDetails(10000, map[int64]int64{1: 2})
	isAward := details["is_award"].([]int64)
	if details["charge_count"] != int64(10000) || isAward[0] != 2 || isAward[1] != 0 {
		t.Fatalf("1205 details = %#v", details)
	}
}

func TestSupplyBoxDetailsAndPurchaseGate(t *testing.T) {
	start := time.Date(2026, 12, 1, 6, 0, 0, 0, gmt8())
	details := SupplyBoxDetails(20, map[int64]bool{1: true}, start)
	infos := details["award_infos"].(map[string]any)
	if infos["1"].(map[string]any)["is_awarded"] != int64(1) {
		t.Fatalf("row 1 bought = %#v", infos["1"])
	}
	if infos["2"].(map[string]any)["open_time"] != start.Unix() {
		t.Fatalf("row 2 open time = %#v", infos["2"])
	}
	if infos["3"].(map[string]any)["open_time"] != int64(0) {
		t.Fatalf("row 3 open time = %#v", infos["3"])
	}
	row, _ := SupplyBoxRowOf(2)
	if err := SupplyBoxPurchaseAllowed(row, 20, map[int64]bool{}); err != nil {
		t.Fatalf("row 2 purchase = %v", err)
	}
	if err := SupplyBoxPurchaseAllowed(row, 19, map[int64]bool{}); !errors.Is(err, ErrRefused) {
		t.Fatalf("row 2 below level = %v", err)
	}
	if err := SupplyBoxPurchaseAllowed(row, 20, map[int64]bool{80004027: true}); !errors.Is(err, ErrRefused) {
		t.Fatalf("row 2 already bought = %v", err)
	}
	if SupplyBoxDiscountExpired(row, row.ChargeID, start, start.Add(24*time.Hour)) {
		t.Fatal("normal charge is not bound to the discount window")
	}
	if SupplyBoxDiscountExpired(row, row.DiscountChargeID, start, start.Add(time.Duration(SupplyBoxDiscountSeconds)*time.Second)) {
		t.Fatal("discount refused at the exact window edge")
	}
	if !SupplyBoxDiscountExpired(row, row.DiscountChargeID, start, start.Add(time.Duration(SupplyBoxDiscountSeconds)*time.Second+time.Second)) {
		t.Fatal("expired discount still accepted")
	}
}

func TestDayAndOccurrenceWindows(t *testing.T) {
	start := time.Date(2026, 12, 1, 6, 0, 0, 0, gmt8())
	at := time.Date(2026, 12, 2, 6, 0, 0, 0, gmt8())
	from, to := DayWindow(start, at)
	if !from.Equal(time.Date(2026, 12, 2, 5, 0, 0, 0, gmt8())) || !to.Equal(at) {
		t.Fatalf("day window = %s..%s", from, to)
	}
	from, to = DayWindow(start, start.Add(time.Hour))
	if !from.Equal(start) {
		t.Fatalf("day window must keep the occurrence start: %s", from)
	}
	if _, _, ok := OccurrenceWindow(start, nil, start); ok {
		t.Fatal("empty occurrence window is open")
	}
	end := start.Add(time.Hour)
	from, to, ok := OccurrenceWindow(start, &end, at)
	if !ok || !to.Equal(end) || !from.Equal(start) {
		t.Fatalf("occurrence window = %s..%s ok=%v", from, to, ok)
	}
}

func TestBarleyBankRebateNoOverflow(t *testing.T) {
	phase1 := BarleyBankPhase{ID: 1, Numerator: 2, Denominator: 10}
	const maxInt64 = int64(^uint64(0) >> 1)
	got := BarleyBankRebate(phase1, maxInt64)
	want := (maxInt64/10)*2 + (maxInt64%10)*2/10
	if got <= 0 || got != want {
		t.Fatalf("BarleyBankRebate(MaxInt64) = %d, want %d", got, want)
	}
}
