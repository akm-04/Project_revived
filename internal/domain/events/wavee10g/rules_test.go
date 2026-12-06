package wavee10g

import (
	"errors"
	"testing"
)

func TestMissionsAndRewardsMatchClientTables(t *testing.T) {
	if len(Missions()) != int(PieceCount) {
		t.Fatalf("missions = %d, want %d", len(Missions()), PieceCount)
	}
	wantAmounts := []int64{1, 2, 3, 5, 20, 50, 100, 500, 5, 10, 20, 50, 1, 2, 3, 5, 1000, 2000, 5000, 10000}
	wantTypes := []int64{1, 1, 1, 1, 2, 2, 2, 2, 3, 3, 3, 3, 4, 4, 4, 4, 5, 5, 5, 5}
	for index, mission := range Missions() {
		if mission.ID != int64(index+1) || mission.Amount != wantAmounts[index] || mission.Type != wantTypes[index] {
			t.Fatalf("mission %d = %+v", index+1, mission)
		}
	}
	for _, activityID := range Activities() {
		rows := Rewards(activityID)
		if len(rows) != 6 {
			t.Fatalf("%d rewards = %d", activityID, len(rows))
		}
		if len(GiftIDs(activityID)) != 6 {
			t.Fatalf("%d gifts = %v", activityID, GiftIDs(activityID))
		}
	}
	if gift, _ := RewardOf(Activity1064ID, 5); gift.GiftID != 90001380 {
		t.Fatalf("1064 full reward gift = %d", gift.GiftID)
	}
	if gift, _ := RewardOf(Activity1186ID, 5); gift.GiftID != 99991030 {
		t.Fatalf("1186 full reward gift = %d", gift.GiftID)
	}
}

func TestPendantSetIsUniqueEventPendants(t *testing.T) {
	ids := PendantItemIDs()
	if len(ids) != 20 {
		t.Fatalf("pendant ids = %d", len(ids))
	}
	seen := map[int64]bool{}
	for _, id := range ids {
		if seen[id] {
			t.Fatalf("duplicate pendant %d", id)
		}
		seen[id] = true
	}
}

func TestCountForMapsEachMissionType(t *testing.T) {
	counts := Counts{Pendants: 2, Scrolls: 60, PvPBattles: 9, MedalDays: 3, DiamondSpent: 2100}
	cases := map[int64]int64{1: 2, 5: 60, 9: 9, 13: 3, 17: 2100}
	for missionID, want := range cases {
		mission, _ := MissionOf(missionID)
		if got := CountFor(mission, counts); got != want {
			t.Fatalf("mission %d count = %d, want %d", missionID, got, want)
		}
	}
}

func TestDisplayedCountCapsAtTarget(t *testing.T) {
	if got := DisplayedCount(25, 20); got != 20 {
		t.Fatalf("capped = %d", got)
	}
	if got := DisplayedCount(-1, 20); got != 0 {
		t.Fatalf("negative = %d", got)
	}
	if got := DisplayedCount(7, 20); got != 7 {
		t.Fatalf("raw = %d", got)
	}
}

func TestPutAllowed(t *testing.T) {
	if err := PutAllowed(1, false, 1); err != nil {
		t.Fatalf("fresh piece: %v", err)
	}
	if err := PutAllowed(1, false, 0); !errors.Is(err, ErrRefused) {
		t.Fatalf("short count = %v", err)
	}
	if err := PutAllowed(1, true, 5); !errors.Is(err, ErrRefused) {
		t.Fatalf("placed twice = %v", err)
	}
	if err := PutAllowed(0, false, 99); !errors.Is(err, ErrInvalid) {
		t.Fatalf("unknown piece = %v", err)
	}
}

func TestDetailsUnlocksColumnThenFullPuzzle(t *testing.T) {
	counts := Counts{Pendants: 5, Scrolls: 500, PvPBattles: 50, MedalDays: 5, DiamondSpent: 10000}
	column := map[int64]bool{1: true, 5: true, 9: true, 13: true, 17: true}
	details, err := Details(Activity1064ID, counts, column, nil)
	if err != nil {
		t.Fatal(err)
	}
	infos, ok := details["jig_infos"].([]map[string]any)
	if !ok || len(infos) != 20 {
		t.Fatalf("jig_infos = %#v", details["jig_infos"])
	}
	if got := infos[0]["count"]; got != int64(1) {
		t.Fatalf("piece 1 count = %#v", got)
	}
	if got := infos[0]["is_put"]; got != int64(1) {
		t.Fatalf("piece 1 is_put = %#v", got)
	}
	if got := infos[4]["count"]; got != int64(20) {
		t.Fatalf("piece 5 displayed count = %#v", got)
	}
	wantColumn := []int64{1, 0, 0, 0, 0, 0}
	if got := details["can_award"].([]int64); !equalInt64(got, wantColumn) {
		t.Fatalf("column can_award = %v", got)
	}
	all := map[int64]bool{}
	for missionID := int64(1); missionID <= PieceCount; missionID++ {
		all[missionID] = true
	}
	details, err = Details(Activity1186ID, counts, all, map[int64]bool{5: true})
	if err != nil {
		t.Fatal(err)
	}
	for index, flag := range details["can_award"].([]int64) {
		if flag != 1 {
			t.Fatalf("full can_award at %d = %v", index, details["can_award"])
		}
	}
	wantAwards := []int64{0, 0, 0, 0, 1, 0}
	if got := details["is_awards"].([]int64); !equalInt64(got, wantAwards) {
		t.Fatalf("is_awards = %v", got)
	}
}

func TestRecordsSplitPlacementAndClaims(t *testing.T) {
	records := []Record{
		{Tier: 3, Period: PutPeriod},
		{Tier: 6, Period: PutPeriod},
		{Tier: 1, Period: "permanent"},
		{Tier: 99, Period: "permanent"},
		{Tier: 2, Period: "day:1"},
	}
	put := PutPieces(records)
	if len(put) != 2 || !put[3] || !put[6] {
		t.Fatalf("put pieces = %v", put)
	}
	claimed := ClaimedRewards(Activity1064ID, records, "permanent")
	if len(claimed) != 1 || !claimed[1] {
		t.Fatalf("claimed rewards = %v", claimed)
	}
}

func equalInt64(left, right []int64) bool {
	if len(left) != len(right) {
		return false
	}
	for index := range left {
		if left[index] != right[index] {
			return false
		}
	}
	return true
}
