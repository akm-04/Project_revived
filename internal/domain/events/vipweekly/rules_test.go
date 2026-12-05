package vipweekly

import (
	"errors"
	"testing"
	"time"
)

func TestRowsMatchActivityVipoff(t *testing.T) {
	if len(Rows()) != RowCount || RowCount != 13 {
		t.Fatalf("rows = %d", len(Rows()))
	}
	wantGifts := []int64{91990170, 91990171, 91990172, 91990173, 91990174, 91990175, 91990176, 91990180, 91990181, 91990182, 91990183, 91990184, 91990185}
	for index, gift := range GiftIDs() {
		if gift != wantGifts[index] {
			t.Fatalf("gift %d = %d", index+1, gift)
		}
	}
	last, found := RowOf(13)
	if !found || last.GiftID != 91990185 || last.DiscountPrice != 3000 || last.BuyLimit != 1 || last.Week != 2 || last.VIPReq != 13 {
		t.Fatalf("row 13 = %+v %v", last, found)
	}
	if _, found := RowOf(14); found {
		t.Fatal("row 14 exists")
	}
}

func TestWeekPeriodIsTheMondayGameWeek(t *testing.T) {
	gmt8 := time.FixedZone("GMT+8", 8*3600)
	monday := time.Date(2026, 12, 7, 5, 0, 0, 0, gmt8)
	sunday := time.Date(2026, 12, 13, 4, 59, 59, 0, gmt8)
	if WeekPeriod(monday) != WeekPeriod(sunday) {
		t.Fatalf("%q != %q", WeekPeriod(monday), WeekPeriod(sunday))
	}
	next := time.Date(2026, 12, 14, 5, 0, 0, 0, gmt8)
	if WeekPeriod(next) == WeekPeriod(monday) {
		t.Fatal("next week kept the membership")
	}
	if PurchasePeriod(monday, 2) == PurchasePeriod(monday, 1) {
		t.Fatal("ordinals collapsed")
	}
}

func TestCountsStayInsideTheirWeek(t *testing.T) {
	at := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	week := WeekPeriod(at)
	records := []Record{
		{Tier: 5, Period: PurchasePeriod(at, 1)},
		{Tier: 5, Period: PurchasePeriod(at, 2)},
		{Tier: 7, Period: WeekPeriod(at.AddDate(0, 0, -7)) + ":1"},
	}
	counts := Counts(records, week)
	if counts[4] != 2 || counts[6] != 0 {
		t.Fatalf("counts = %v", counts)
	}
}

func TestCheckVIPLimitAndPrice(t *testing.T) {
	row, _ := RowOf(5)
	if err := Check(row, 4, 0, 1000); !errors.Is(err, ErrRefused) {
		t.Fatalf("vip = %v", err)
	}
	if err := Check(row, 5, 2, 1000); !errors.Is(err, ErrRefused) {
		t.Fatalf("limit = %v", err)
	}
	if err := Check(row, 5, 0, 699); !errors.Is(err, ErrInsufficientCrystal) {
		t.Fatalf("price = %v", err)
	}
	if err := Check(row, 5, 1, 700); err != nil {
		t.Fatal(err)
	}
}

func TestDetailsCarryBuyNumsAndResetWeeks(t *testing.T) {
	counts := make([]int64, RowCount)
	counts[0] = 1
	counts[6] = 4
	details, err := Details(counts)
	if err != nil {
		t.Fatal(err)
	}
	nums, ok := details["buy_nums"].([]int64)
	if !ok || len(nums) != RowCount || nums[0] != 1 || nums[6] != 4 || nums[1] != 0 {
		t.Fatalf("buy_nums = %#v", details["buy_nums"])
	}
	resets, ok := details["reset_weeks"].([]int64)
	if !ok || len(resets) != RowCount || resets[0] != 0 || resets[7] != 1 {
		t.Fatalf("reset_weeks = %#v", details["reset_weeks"])
	}
	if _, err := Details(counts[:3]); err == nil {
		t.Fatal("short counts accepted")
	}
}
