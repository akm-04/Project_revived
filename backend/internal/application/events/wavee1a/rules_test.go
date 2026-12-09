package wavee1a

import (
	"reflect"
	"testing"
)

func TestSevenDayGoalGiftPicksHighestQualifyingRow(t *testing.T) {
	for _, test := range []struct {
		level  int64
		giftID int64
		ok     bool
	}{
		{level: 0}, {level: 36}, {level: 37, giftID: 90001019, ok: true},
		{level: 39, giftID: 90001019, ok: true}, {level: 40, giftID: 90001020, ok: true},
		{level: 42, giftID: 90001020, ok: true}, {level: 43, giftID: 90001021, ok: true},
		{level: 99, giftID: 90001021, ok: true},
	} {
		giftID, ok := SevenDayGoalGift(test.level)
		if giftID != test.giftID || ok != test.ok {
			t.Fatalf("SevenDayGoalGift(%d) = %d %v, want %d %v", test.level, giftID, ok, test.giftID, test.ok)
		}
	}
}

func TestFirstRechargeGiftCensus(t *testing.T) {
	for tier, want := range map[int64]int64{1: 90001736, 2: 90001737, 3: 90001738} {
		if got, ok := FirstRechargeGift(tier); !ok || got != want {
			t.Fatalf("FirstRechargeGift(%d) = %d %v, want %d", tier, got, ok, want)
		}
	}
	for _, tier := range []int64{0, 4, -1} {
		if _, ok := FirstRechargeGift(tier); ok {
			t.Fatalf("FirstRechargeGift(%d) accepted an out-of-range tier", tier)
		}
	}
}

func TestBeginnerAssistTierCensus(t *testing.T) {
	for tier, want := range map[int64]struct {
		threshold int64
		giftID    int64
	}{1: {1200, 90001626}, 2: {2400, 90001627}, 3: {3600, 90001628}} {
		threshold, giftID, ok := BeginnerAssistTier(tier)
		if !ok || threshold != want.threshold || giftID != want.giftID {
			t.Fatalf("BeginnerAssistTier(%d) = %d %d %v", tier, threshold, giftID, ok)
		}
	}
	for _, tier := range []int64{0, 4, -1} {
		if _, _, ok := BeginnerAssistTier(tier); ok {
			t.Fatalf("BeginnerAssistTier(%d) accepted out-of-range tier", tier)
		}
	}
}

func TestFirstRechargeDetails(t *testing.T) {
	fresh := FirstRechargeDetails(980, false)
	if fresh["award_id"] != int64(90001001) || fresh["charge"] != int64(980) || fresh["can_award"] != int64(1) || fresh["is_awarded"] != int64(0) {
		t.Fatalf("fresh details = %#v", fresh)
	}
	if got := FirstRechargeDetails(0, false); got["can_award"] != int64(0) {
		t.Fatalf("unrecharged details = %#v", got)
	}
	claimed := FirstRechargeDetails(980, true)
	if claimed["can_award"] != int64(1) || claimed["is_awarded"] != int64(1) {
		t.Fatalf("claimed details = %#v", claimed)
	}
}

func TestSevenDayGoalDetails(t *testing.T) {
	if got := SevenDayGoalDetails(0, 37, true, false); got["end_time"] != int64(0) || got["can_award"] != int64(1) || got["is_awarded"] != int64(0) {
		t.Fatalf("qualifying details = %#v", got)
	}
	if got := SevenDayGoalDetails(1234, 36, true, false); got["end_time"] != int64(1234) || got["can_award"] != int64(0) {
		t.Fatalf("low level details = %#v", got)
	}
	if got := SevenDayGoalDetails(0, 43, false, false); got["can_award"] != int64(0) {
		t.Fatalf("unknown level details = %#v", got)
	}
	if got := SevenDayGoalDetails(0, 43, true, true); got["can_award"] != int64(0) || got["is_awarded"] != int64(1) {
		t.Fatalf("claimed details = %#v", got)
	}
}

func TestBeginnerAssistDetailsKeepsClientVectorLength(t *testing.T) {
	fresh := BeginnerAssistDetails(1300, nil)
	if fresh["charge_count"] != int64(1300) || fresh["award_count"] != int64(0) {
		t.Fatalf("fresh details = %#v", fresh)
	}
	if got := fresh["is_awarded"]; !reflect.DeepEqual(got, []int64{0, 0, 0}) {
		t.Fatalf("fresh is_awarded = %#v", got)
	}
	claimed := BeginnerAssistDetails(3600, []int64{3, 1})
	if claimed["award_count"] != int64(2) {
		t.Fatalf("claimed award_count = %#v", claimed["award_count"])
	}
	if got := claimed["is_awarded"]; !reflect.DeepEqual(got, []int64{1, 3, 0}) {
		t.Fatalf("claimed is_awarded = %#v", got)
	}
}

func TestGiftIDsCoverEveryClientRow(t *testing.T) {
	for activityID, want := range map[int64]int{
		FirstRechargeActivityID: 4, SevenDayGoalActivityID: 3, MondayPackActivityID: 1, BeginnerAssistActivityID: 3,
	} {
		if got := GiftIDs(activityID); len(got) != want {
			t.Fatalf("GiftIDs(%d) = %v", activityID, got)
		}
	}
}
