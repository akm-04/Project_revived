package wavee8c2

import (
	"errors"
	"testing"
	"time"
)

func gmt8() *time.Location { return time.FixedZone("GMT+8", 8*3600) }

func TestZongziRowsMatchTheStockTables(t *testing.T) {
	if len(ZongziGiftIDs()) != 25 {
		t.Fatalf("zongzi gifts = %d", len(ZongziGiftIDs()))
	}
	if row, ok := ZongziTypeOf(1, 3); !ok || row.ID != 3 || row.GiftID != 90001303 {
		t.Fatalf("day one position three = %+v", row)
	}
	if row, ok := ZongziTypeOf(5, 5); !ok || row.ID != 25 || row.GiftID != 90001325 {
		t.Fatalf("day five position five = %+v", row)
	}
	if _, ok := ZongziTypeOf(6, 1); ok {
		t.Fatal("day six exists")
	}
	wait := ZongziWaitTimes()
	if len(wait) != 5 || wait[0] != 0 || wait[4] != 5400 {
		t.Fatalf("wait times = %v", wait)
	}
	if ZongziTier(3, 4) != 34 {
		t.Fatalf("tier = %d", ZongziTier(3, 4))
	}
}

func TestZongziDayTurnsAtFiveGMT8(t *testing.T) {
	start := time.Date(2026, 12, 1, 6, 0, 0, 0, gmt8())
	if got := ZongziDay(start, start.Add(22*time.Hour)); got != 1 {
		t.Fatalf("within day one = %d", got)
	}
	if got := ZongziDay(start, time.Date(2026, 12, 2, 5, 0, 0, 0, gmt8())); got != 2 {
		t.Fatalf("after the 05:00 boundary = %d", got)
	}
	if got := ZongziDay(start, time.Date(2026, 12, 9, 6, 0, 0, 0, gmt8())); got != ZongziDays {
		t.Fatalf("clamped day = %d", got)
	}
}

func TestZongziDetailsAndWait(t *testing.T) {
	at := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	marks := []ClaimMark{
		{Tier: ZongziTier(1, 1), ClaimedAt: at.Add(-time.Minute)},
		{Tier: ZongziTier(1, 3), ClaimedAt: at.Add(-30 * time.Second)},
		{Tier: ZongziTier(2, 2), ClaimedAt: at.Add(-time.Hour)},
	}
	details := ZongziDetails(1, marks)
	if details["day_count"] != int64(1) || details["gift_count"] != int64(3) {
		t.Fatalf("details = %#v", details)
	}
	if details["award_time"] != at.Add(-30*time.Second).Unix() {
		t.Fatalf("award_time = %#v", details["award_time"])
	}
	rewarded := details["rewarded_pos"].([]int64)
	want := []int64{1, 0, 1, 0, 0}
	for index := range want {
		if rewarded[index] != want[index] {
			t.Fatalf("rewarded_pos = %v", rewarded)
		}
	}

	if err := ZongziEligible(1, 2, marks, at.Add(869*time.Second)); !errors.Is(err, ErrRefused) {
		t.Fatalf("before the 900s wait = %v", err)
	}
	if err := ZongziEligible(1, 2, marks, at.Add(870*time.Second)); err != nil {
		t.Fatalf("after the 900s wait = %v", err)
	}
	if err := ZongziEligible(1, 1, marks, at.Add(300*time.Second)); !errors.Is(err, ErrRefused) {
		t.Fatalf("eaten position = %v", err)
	}

	fresh := ZongziDetails(1, nil)
	if fresh["gift_count"] != int64(1) || fresh["award_time"] != int64(0) {
		t.Fatalf("fresh = %#v", fresh)
	}
	if err := ZongziEligible(1, 1, nil, at); err != nil {
		t.Fatalf("fresh first eat = %v", err)
	}

	full := []ClaimMark{}
	for position := int64(1); position <= ZongziPositions; position++ {
		full = append(full, ClaimMark{Tier: ZongziTier(1, position), ClaimedAt: at.Add(-time.Hour)})
	}
	if got := ZongziDetails(1, full)["gift_count"]; got != ZongziDoneGiftCount {
		t.Fatalf("full gift_count = %#v", got)
	}
	if err := ZongziEligible(1, 2, full, at); !errors.Is(err, ErrRefused) {
		t.Fatalf("full day = %v", err)
	}
}

func TestSingleDogGiftSelection(t *testing.T) {
	start := time.Unix(SingleDogGiftStart, 0).UTC()
	if !SingleDogOpen(start) || SingleDogOpen(start.Add(-time.Second)) {
		t.Fatal("single dog open boundary")
	}
	if got := SingleDogGiftID(start); got != SingleDogOnlineGiftID {
		t.Fatalf("at start = %d", got)
	}
	if got := SingleDogGiftID(start.Add(time.Duration(SingleDogGiftLength) * time.Second)); got != SingleDogOnlineGiftID {
		t.Fatalf("at window end = %d", got)
	}
	if got := SingleDogGiftID(start.Add(time.Duration(SingleDogGiftLength+1) * time.Second)); got != SingleDogOfflineGiftID {
		t.Fatalf("after window = %d", got)
	}
	if got := SingleDogDetails(true)["is_reward"]; got != int64(1) {
		t.Fatalf("claimed details = %#v", got)
	}
}

func TestDisplayDetailsShapes(t *testing.T) {
	start := time.Date(2026, 12, 1, 6, 0, 0, 0, gmt8())
	if got := ScholarshipDetails(start)["begin_time"]; got != start.Unix() {
		t.Fatalf("begin_time = %#v", got)
	}
	base := WipeRebateDetails(10000, true)["base_info"].(map[string]any)
	if base["charge"] != int64(10000) || base["has_month_card"] != int64(1) {
		t.Fatalf("1192 base_info = %#v", base)
	}
}
