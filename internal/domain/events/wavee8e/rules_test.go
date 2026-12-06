package wavee8e

import "testing"

func TestMissionTablesPinTheClientRows(t *testing.T) {
	for _, tc := range []struct {
		activityID int64
		rows       int
		firstGift  int64
		lastGift   int64
	}{
		{TrainingActivityID, 11, 90009401, 90009411},
		{Training2ActivityID, 11, 9898001, 9898011},
		{SkinWarmup2ActivityID, 6, 90009501, 0},
	} {
		missions := Missions(tc.activityID)
		if len(missions) != tc.rows {
			t.Fatalf("%d missions = %d, want %d", tc.activityID, len(missions), tc.rows)
		}
		if missions[0].GiftID != tc.firstGift || missions[len(missions)-1].GiftID != tc.lastGift {
			t.Fatalf("%d gifts = %d..%d, want %d..%d", tc.activityID,
				missions[0].GiftID, missions[len(missions)-1].GiftID, tc.firstGift, tc.lastGift)
		}
		for index, mission := range missions {
			if mission.ID != int64(index+1) {
				t.Fatalf("%d mission %d has id %d", tc.activityID, index+1, mission.ID)
			}
		}
	}
	if got := Missions(CvWarmupActivityID); got != nil {
		t.Fatalf("1164 mission table = %#v", got)
	}
	if got := GiftIDs(CvWarmupActivityID); got != nil {
		t.Fatalf("1164 gifts = %#v", got)
	}
	if got := len(GiftIDs(SkinWarmup2ActivityID)); got != 3 {
		t.Fatalf("1146 claimable gifts = %d, want 3", got)
	}
	if got := len(GiftIDs(TrainingActivityID)); got != 11 {
		t.Fatalf("1140 gifts = %d, want 11", got)
	}
}

func TestTrainingDetailsIndexByMissionID(t *testing.T) {
	facts := Facts{
		PartnerStar: 4, PartnerLevel: 80, PartnerColor: 12, HasPartner: true,
		Claimed: []int64{1},
	}
	details, err := Details(TrainingActivityID, facts)
	if err != nil {
		t.Fatal(err)
	}
	list := details["mission_list"].([]map[string]any)
	if len(list) != 11 {
		t.Fatalf("mission_list = %d rows", len(list))
	}
	awards := details["base_info"].(map[string]any)["is_awards"].([]int64)
	if len(awards) != 11 || awards[0] != 1 || awards[1] != 0 {
		t.Fatalf("is_awards = %#v", awards)
	}
	for index, want := range []struct {
		count   int64
		complet bool
	}{
		{0, false}, {0, false}, {4, true}, {4, false}, {0, false},
		{0, false}, {0, false}, {0, false}, {80, true}, {12, true}, {0, false},
	} {
		got := list[index]
		if got["count"] != want.count || got["is_complete"] != flag(want.complet) {
			t.Fatalf("mission %d = %#v, want count %d complete %v", index+1, got, want.count, want.complet)
		}
	}
	if _, hasServerCount := details["server_count"]; hasServerCount {
		t.Fatal("1140 must not serve server_count")
	}
}

func TestSkinWarmup2DetailsServeServerCountAndPersonalChain(t *testing.T) {
	facts := Facts{ServerCount: 1200, Claimed: []int64{1, 2, 3}}
	details, err := Details(SkinWarmup2ActivityID, facts)
	if err != nil {
		t.Fatal(err)
	}
	if details["server_count"] != int64(1200) {
		t.Fatalf("server_count = %#v", details["server_count"])
	}
	list := details["mission_list"].([]map[string]any)
	if len(list) != 6 {
		t.Fatalf("mission_list = %d rows", len(list))
	}
	if list[0]["count"] != int64(0) || list[0]["is_complete"] != int64(0) ||
		list[1]["count"] != int64(0) || list[1]["is_complete"] != int64(0) {
		t.Fatalf("personal battle rows = %#v, want UNKNOWN zeros", list[:2])
	}
	if list[2]["count"] != int64(0) || list[2]["is_complete"] != int64(0) {
		t.Fatalf("mission 3 = %#v, want the unmet chain", list[2])
	}
	if list[3]["is_complete"] != int64(1) || list[4]["is_complete"] != int64(1) || list[5]["is_complete"] != int64(0) {
		t.Fatalf("server rows = %#v", list[3:])
	}
	awards := details["base_info"].(map[string]any)["is_awards"].([]int64)
	if len(awards) != 6 || awards[0] != 1 || awards[5] != 0 {
		t.Fatalf("is_awards = %#v", awards)
	}
}

func TestCvWarmupDetailsReadBaseInfoAndEveryPartyRow(t *testing.T) {
	details, err := Details(CvWarmupActivityID, Facts{ShareClaimed: true})
	if err != nil {
		t.Fatal(err)
	}
	base := details["base_info"].(map[string]any)
	if base["is_awarded"] != int64(1) {
		t.Fatalf("base_info = %#v", base)
	}
	list := details["mission_list"].([]map[string]any)
	if len(list) != len(partyMissionIDs) {
		t.Fatalf("mission_list = %d rows", len(list))
	}
	for index, row := range list {
		if row["mission_id"] != partyMissionIDs[index] || row["is_complete"] != int64(0) || row["is_award"] != int64(0) {
			t.Fatalf("row %d = %#v", index, row)
		}
	}
}

func TestClaimableRefusesIncompleteAndGiftlessRows(t *testing.T) {
	facts := Facts{PartnerStar: 5, PartnerLevel: 80, PartnerColor: 12, HasPartner: true}
	if _, err := Claimable(TrainingActivityID, 1, facts); err == nil {
		t.Fatal("an incomplete battle mission was claimable")
	}
	if _, err := Claimable(TrainingActivityID, 99, facts); err == nil {
		t.Fatal("an unknown mission was claimable")
	}
	if _, err := Claimable(TrainingActivityID, 9, Facts{PartnerLevel: 85}); err == nil {
		t.Fatal("a partnerless player was claimable")
	}
	if _, err := Claimable(SkinWarmup2ActivityID, 4, Facts{ServerCount: 600}); err == nil {
		t.Fatal("a display-only server row was claimable")
	}
	// The claim ledger owns "already claimed": the entitlement must answer the
	// stored row before this gate, so the gate does not reject it by itself.
	if _, err := Claimable(TrainingActivityID, 9, Facts{PartnerLevel: 80, HasPartner: true, Claimed: []int64{9}}); err != nil {
		t.Fatalf("a claimed row must stay redeemable by the ledger: %v", err)
	}
	mission, err := Claimable(TrainingActivityID, 10, facts)
	if err != nil || mission.GiftID != 90009410 {
		t.Fatalf("mission 10 = %#v %v", mission, err)
	}
}

func TestTraining2TableExceptionsAreExact(t *testing.T) {
	level, _ := MissionOf(Training2ActivityID, 9)
	if !IsComplete(Training2ActivityID, level, Facts{PartnerLevel: 80, HasPartner: true}) {
		t.Fatal("1197 row 9 must complete at exactly level 80")
	}
	if IsComplete(Training2ActivityID, level, Facts{PartnerLevel: 81, HasPartner: true}) ||
		Progress(Training2ActivityID, level, Facts{PartnerLevel: 81, HasPartner: true}) != 81 {
		t.Fatal("1197 row 9 must exclude a partner above level 80")
	}
	color, _ := MissionOf(Training2ActivityID, 10)
	if IsComplete(Training2ActivityID, color, Facts{PartnerColor: 12, HasPartner: true}) ||
		Progress(Training2ActivityID, color, Facts{PartnerColor: 12, HasPartner: true}) != 0 {
		t.Fatal("1197 row 10 needs a promotion fact, not the current colour")
	}
	if !IsComplete(TrainingActivityID, level, Facts{PartnerLevel: 81, HasPartner: true}) {
		t.Fatal("1140 row 9 has no level exception")
	}
	if !IsComplete(TrainingActivityID, color, Facts{PartnerColor: 13, HasPartner: true}) {
		t.Fatal("1140 row 10 has no colour exception")
	}
}
