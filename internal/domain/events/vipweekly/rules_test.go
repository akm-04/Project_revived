package vipweekly

import (
	"errors"
	"testing"
	"time"
)

func TestRowsMatchActivityVipoff(t *testing.T) {
	wantRows := []Row{
		{ID: 1, GiftID: 91990170, DiscountPrice: 100, BuyLimit: 1, Week: 1, VIPReq: 1},
		{ID: 2, GiftID: 91990171, DiscountPrice: 200, BuyLimit: 1, Week: 1, VIPReq: 2},
		{ID: 3, GiftID: 91990172, DiscountPrice: 300, BuyLimit: 1, Week: 1, VIPReq: 3},
		{ID: 4, GiftID: 91990173, DiscountPrice: 600, BuyLimit: 1, Week: 1, VIPReq: 4},
		{ID: 5, GiftID: 91990174, DiscountPrice: 700, BuyLimit: 2, Week: 1, VIPReq: 5},
		{ID: 6, GiftID: 91990175, DiscountPrice: 1000, BuyLimit: 2, Week: 1, VIPReq: 6},
		{ID: 7, GiftID: 91990176, DiscountPrice: 1200, BuyLimit: 4, Week: 1, VIPReq: 7},
		{ID: 8, GiftID: 91990180, DiscountPrice: 2500, BuyLimit: 1, Week: 2, VIPReq: 6},
		{ID: 9, GiftID: 91990181, DiscountPrice: 1500, BuyLimit: 1, Week: 2, VIPReq: 7},
		{ID: 10, GiftID: 91990182, DiscountPrice: 1000, BuyLimit: 1, Week: 2, VIPReq: 8},
		{ID: 11, GiftID: 91990183, DiscountPrice: 1500, BuyLimit: 1, Week: 2, VIPReq: 9},
		{ID: 12, GiftID: 91990184, DiscountPrice: 2000, BuyLimit: 1, Week: 2, VIPReq: 10},
		{ID: 13, GiftID: 91990185, DiscountPrice: 3000, BuyLimit: 1, Week: 2, VIPReq: 13},
	}
	gotRows := Rows()
	if len(gotRows) != RowCount || RowCount != len(wantRows) {
		t.Fatalf("rows = %d", len(gotRows))
	}
	gifts := GiftIDs()
	for index, want := range wantRows {
		if gotRows[index] != want {
			t.Fatalf("row %d = %+v, want %+v", index+1, gotRows[index], want)
		}
		got, found := RowOf(want.ID)
		if !found || got != want {
			t.Fatalf("RowOf(%d) = %+v %v, want %+v", want.ID, got, found, want)
		}
		if gifts[index] != want.GiftID {
			t.Fatalf("gift %d = %d, want %d", index+1, gifts[index], want.GiftID)
		}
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
