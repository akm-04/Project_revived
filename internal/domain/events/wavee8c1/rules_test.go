package wavee8c1

import (
	"testing"
	"time"
)

func TestGiftRowsMatchTheClientTables(t *testing.T) {
	for _, test := range []struct {
		activityID int64
		want       []int64
	}{
		{HalloweenActivityID, []int64{90001022, 90001023, 90001024}},
		{AnniversaryCakeActivityID, []int64{90001386, 90001387, 90001388, 90001389, 90001390}},
		{AnniversaryShareActivityID, []int64{99010001}},
		{LanternActivityID, nil},
	} {
		got := GiftIDs(test.activityID)
		if len(got) != len(test.want) {
			t.Fatalf("%d gifts = %v, want %v", test.activityID, got, test.want)
		}
		for index := range got {
			if got[index] != test.want[index] {
				t.Fatalf("%d gifts = %v, want %v", test.activityID, got, test.want)
			}
		}
	}
	if row, found := RowOf(HalloweenActivityID, 2); !found || row.GiftID != 90001023 {
		t.Fatalf("1017 row 2 = %+v %v", row, found)
	}
	if _, found := RowOf(AnniversaryShareActivityID, 2); found {
		t.Fatal("1095 must have exactly one row")
	}
}

func TestEventDayTurnsAtFiveGMT8(t *testing.T) {
	gmt8 := time.FixedZone("GMT+8", 8*3600)
	start := time.Date(2026, 12, 6, 6, 0, 0, 0, gmt8) // 22:00 UTC on the 5th
	if day := EventDay(start, start.Add(time.Hour)); day != 1 {
		t.Fatalf("day one = %d", day)
	}
	boundary := time.Date(2026, 12, 7, 5, 0, 0, 0, gmt8)
	if day := EventDay(start, boundary); day != 2 {
		t.Fatalf("day two = %d", day)
	}
	if day := ClampedEventDay(start, start.Add(200*time.Hour), 3); day != 3 {
		t.Fatalf("clamped day = %d", day)
	}
	if day := EventDay(start, start.Add(-time.Hour)); day != 1 {
		t.Fatalf("a decision before the start stays day one: %d", day)
	}
}

func TestHalloweenDetailsTrackTheCurrentDay(t *testing.T) {
	fresh := HalloweenDetails(1, nil)
	if fresh["day_count"] != int64(1) || fresh["can_award"] != int64(1) ||
		fresh["is_awarded"] != int64(0) || fresh["is_awards"] != "0|0|0" {
		t.Fatalf("1017 day one = %#v", fresh)
	}
	claimed := HalloweenDetails(1, []int64{1, 9})
	if claimed["can_award"] != int64(0) || claimed["is_awarded"] != int64(1) || claimed["is_awards"] != "1|0|0" {
		t.Fatalf("1017 claimed = %#v", claimed)
	}
	second := HalloweenDetails(2, []int64{1})
	if second["day_count"] != int64(2) || second["can_award"] != int64(1) ||
		second["is_awarded"] != int64(0) || second["is_awards"] != "1|0|0" {
		t.Fatalf("1017 day two = %#v", second)
	}
	if last := HalloweenDetails(9, nil); last["day_count"] != int64(3) {
		t.Fatalf("1017 clamped day = %#v", last)
	}
}

func TestCakeDetailsExposeTheDayFlagVector(t *testing.T) {
	if details := CakeDetails(0, nil); details["day"] != int64(1) {
		t.Fatalf("1066 day one = %#v", details)
	}
	details := CakeDetails(3, []int64{1, 3})
	if details["day"] != int64(3) {
		t.Fatalf("1066 day = %#v", details["day"])
	}
	flags, ok := details["award_flag"].([]int64)
	if !ok || len(flags) != 5 {
		t.Fatalf("1066 award_flag = %#v", details["award_flag"])
	}
	want := []int64{1, 0, 1, 0, 0}
	for index := range want {
		if flags[index] != want[index] {
			t.Fatalf("1066 award_flag = %v, want %v", flags, want)
		}
	}
	if clamped := CakeDetails(8, nil); clamped["day"] != int64(5) {
		t.Fatalf("1066 clamped day = %#v", clamped)
	}
}

func TestShareDetailsReadTheOneAward(t *testing.T) {
	if details := ShareDetails(nil); details["is_award"] != int64(0) {
		t.Fatalf("1095 fresh = %#v", details)
	}
	if details := ShareDetails([]int64{1}); details["is_award"] != int64(1) {
		t.Fatalf("1095 claimed = %#v", details)
	}
}

func TestLanternDetailsCarryTheSixDayVectors(t *testing.T) {
	details := LanternDetails(2)
	if details["days"] != int64(2) {
		t.Fatalf("1041 days = %#v", details["days"])
	}
	for _, key := range []string{"subject_status", "ans_status", "open_time"} {
		vector, ok := details[key].([]int64)
		if !ok || len(vector) != int(LanternDays) {
			t.Fatalf("1041 %s = %#v", key, details[key])
		}
		for index, value := range vector {
			if value != 0 {
				t.Fatalf("1041 %s[%d] = %d, want the unbuilt producer's zero", key, index, value)
			}
		}
	}
	if clamped := LanternDetails(9); clamped["days"] != int64(6) {
		t.Fatalf("1041 clamped days = %#v", clamped["days"])
	}
}

func TestClaimRowRefusals(t *testing.T) {
	if _, err := ClaimRow(HalloweenActivityID, 0); err == nil {
		t.Fatal("1017 accepted day zero")
	}
	if row, err := ClaimRow(AnniversaryCakeActivityID, 4); err != nil || row.GiftID != 90001389 {
		t.Fatalf("1066 day 4 = %+v %v", row, err)
	}
	if _, err := ClaimRow(AnniversaryShareActivityID, 2); err == nil {
		t.Fatal("1095 accepted award 2")
	}
	if _, err := ClaimRow(LanternActivityID, 1); err == nil {
		t.Fatal("1041 must have no claim row")
	}
}
