package wavee8d1

import (
	"errors"
	"testing"
	"time"
)

func gmt8() *time.Location { return time.FixedZone("GMT+8", 8*3600) }

func TestRowsMatchTheStockTables(t *testing.T) {
	if len(DailyRechargeRows()) != 3 || len(ContractRows()) != 2 || len(SakuraRows()) != 5 || len(DateRows()) != 6 {
		t.Fatalf("row counts = %d/%d/%d/%d", len(DailyRechargeRows()), len(ContractRows()), len(SakuraRows()), len(DateRows()))
	}
	if row, ok := DailyRechargeRowOf(2); !ok || row.Threshold != 980 || row.GiftID != 90001003 {
		t.Fatalf("activity_day row 2 = %+v", row)
	}
	if row, ok := ContractRowOf(1); !ok || row.DayMin != 2 || row.DayMax != 2 || row.Level != 15 || row.GiftID != 90001025 {
		t.Fatalf("activity_stone row 1 = %+v", row)
	}
	if row, ok := SakuraRowOf(5); !ok || row.Threshold != 24900 || row.GiftID != 90001248 {
		t.Fatalf("activity_sakura_charge row 5 = %+v", row)
	}
	if row, ok := DateRowOf(6); !ok || row.Threshold != 2500 || row.GiftID != 90001399 {
		t.Fatalf("activity_date_indonesia row 6 = %+v", row)
	}
	if _, ok := DateRowOf(7); ok {
		t.Fatal("date row 7 exists")
	}
	if got := GiftIDs(IndonesianDateActivityID); len(got) != 6 || got[0] != 90001394 || got[5] != 90001399 {
		t.Fatalf("1093 gifts = %v", got)
	}
}

func TestEventDayTurnsAtFiveGMT8(t *testing.T) {
	start := time.Date(2026, 12, 1, 6, 0, 0, 0, gmt8())
	if got := EventDay(start, start.Add(22*time.Hour)); got != 1 {
		t.Fatalf("within day one = %d", got)
	}
	if got := EventDay(start, time.Date(2026, 12, 2, 5, 0, 0, 0, gmt8())); got != 2 {
		t.Fatalf("after the 05:00 boundary = %d", got)
	}
	if got := ClampedEventDay(start, time.Date(2026, 12, 9, 6, 0, 0, 0, gmt8()), 3); got != 3 {
		t.Fatalf("clamped day = %d", got)
	}
	from, to := DayWindow(start, time.Date(2026, 12, 2, 6, 0, 0, 0, gmt8()))
	if !from.Equal(time.Date(2026, 12, 2, 5, 0, 0, 0, gmt8())) || !to.After(from) {
		t.Fatalf("day window = %s..%s", from, to)
	}
	from, to = DayWindow(start, start.Add(time.Hour))
	if !from.Equal(start) {
		t.Fatalf("day window must keep the occurrence start: %s", from)
	}
}

func TestDetailsShapes(t *testing.T) {
	if got := DailyRechargeDetails(1, 300, false); got["day_count"] != int64(1) || got["charge_count"] != int64(300) ||
		got["can_award"] != int64(1) || got["is_awarded"] != int64(0) {
		t.Fatalf("1002 fresh = %#v", got)
	}
	if got := DailyRechargeDetails(2, 300, false); got["can_award"] != int64(0) {
		t.Fatalf("1002 below today's 980 = %#v", got)
	}
	if got := DailyRechargeDetails(1, 300, true); got["can_award"] != int64(0) || got["is_awarded"] != int64(1) {
		t.Fatalf("1002 claimed = %#v", got)
	}
	if got := ContractDetails(2, nil); got["day_count"] != int64(2) || got["is_awards"] != "0|0" || got["is_awarded"] != int64(0) {
		t.Fatalf("1019 fresh = %#v", got)
	}
	if got := ContractDetails(2, []int64{1}); got["is_awards"] != "1|0" || got["is_awarded"] != int64(1) {
		t.Fatalf("1019 claimed = %#v", got)
	}
	if got := SakuraDetails(4180, []int64{1, 3}); got["charge_count"] != int64(4180) || got["is_awards"] != "1|0|1|0|0" {
		t.Fatalf("1047 = %#v", got)
	}
	if got := DateDetails(1000, []int64{1, 2}); got["day_count"] != int64(3) || got["charge_count"] != int64(1000) || got["is_awarded"] != int64(0) {
		t.Fatalf("1093 current = %#v", got)
	}
	if got := DateDetails(0, []int64{1, 2, 3, 4, 5, 6}); got["day_count"] != int64(0) || got["is_awarded"] != int64(1) {
		t.Fatalf("1093 done = %#v", got)
	}
}

func TestClaimGates(t *testing.T) {
	if err := ContractOpen(ContractRow{DayMin: 2, DayMax: 2, Level: 15}, 1, 15, 300); !errors.Is(err, ErrRefused) {
		t.Fatalf("1019 row 1 on day 1 = %v", err)
	}
	if err := ContractOpen(ContractRow{DayMin: 2, DayMax: 2, Level: 15}, 2, 14, 300); !errors.Is(err, ErrRefused) {
		t.Fatalf("1019 row 1 below level = %v", err)
	}
	if err := ContractOpen(ContractRow{DayMin: 2, DayMax: 2, Level: 15}, 2, 15, 0); err != nil {
		t.Fatalf("1019 row 1 = %v", err)
	}
	if err := ContractOpen(ContractRow{DayMin: 1, DayMax: 3, Threshold: 300}, 3, 1, 299); !errors.Is(err, ErrRefused) {
		t.Fatalf("1019 row 2 below charge = %v", err)
	}
	if err := DateClaimAllowed(DateRow{ID: 2, Threshold: 800}, []int64{1}, 1000); err != nil {
		t.Fatalf("1093 step 2 = %v", err)
	}
	if err := DateClaimAllowed(DateRow{ID: 2, Threshold: 800}, nil, 1000); !errors.Is(err, ErrRefused) {
		t.Fatalf("1093 out of order = %v", err)
	}
	if err := DateClaimAllowed(DateRow{ID: 1, Threshold: 500}, nil, 499); !errors.Is(err, ErrRefused) {
		t.Fatalf("1093 below charge = %v", err)
	}
}
