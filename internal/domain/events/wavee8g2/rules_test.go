package wavee8g2

import (
	"errors"
	"testing"
)

func TestMissionTableMatchesClientRows(t *testing.T) {
	missions := Missions()
	if len(missions) != int(TotalMissions) {
		t.Fatalf("missions = %d, want %d", len(missions), TotalMissions)
	}
	if got := GiftIDs(); len(got) != 23 || got[0] != 99002001 || got[22] != 99002023 {
		t.Fatalf("gift ids = %v", got)
	}
	if final, found := MissionOf(24); !found || final.Type != SpendDiamonds || final.Target != 4500 || final.GiftID != 0 {
		t.Fatalf("final mission = %#v found=%v", final, found)
	}
	if _, found := MissionOf(25); found {
		t.Fatal("mission 25 must not exist")
	}
}

func TestCurrentMissionAdvancesInOrder(t *testing.T) {
	claimed := map[int64]bool{}
	if got := CurrentMission(claimed, 0); got != 1 {
		t.Fatalf("current = %d, want 1", got)
	}
	for id := int64(1); id < TotalMissions; id++ {
		claimed[id] = true
		if got := CurrentMission(claimed, 0); got != id+1 {
			t.Fatalf("after %d current = %d, want %d", id, got, id+1)
		}
	}
	claimed[TotalMissions] = true
	if got := CurrentMission(claimed, 0); got != TotalMissions {
		t.Fatalf("all claimed current = %d, want %d", got, TotalMissions)
	}
	// The freshly reserved row must not move the current pointer inside the
	// prepare callback.
	delete(claimed, TotalMissions)
	if got := CurrentMission(claimed, 12); got != 12 {
		t.Fatalf("excluded current = %d, want 12", got)
	}
}

func TestDetailsCapsBarsAndFlagsClaims(t *testing.T) {
	counts := Counts{StaminaSpent: 900, Voyages: 2, PvPWins: 7, Enchants: 20, Scrolls: 300,
		SkillPointsSpent: 30, ChampionWins: 10, DiamondsSpent: 4500, Intimacy: 2}
	details, err := Details(counts, map[int64]bool{1: true})
	if err != nil {
		t.Fatal(err)
	}
	base := details["base_info"].(map[string]any)
	if base["cur_mission"] != int64(2) {
		t.Fatalf("cur_mission = %#v", base["cur_mission"])
	}
	list := details["mission_list"].([]map[string]any)
	if len(list) != int(TotalMissions) {
		t.Fatalf("mission_list = %d", len(list))
	}
	want := map[int]int64{0: 100, 5: 300, 10: 500, 13: 700, 21: 900}
	for index, count := range want {
		if list[index]["count"] != count {
			t.Fatalf("mission %d count = %#v, want %d", index+1, list[index]["count"], count)
		}
	}
	if list[0]["is_award"] != int64(1) || list[1]["is_award"] != int64(0) {
		t.Fatalf("is_award flags = %#v", list[:2])
	}
}

func TestClaimGateIsSequentialAndCompletes(t *testing.T) {
	first, _ := MissionOf(1)
	if err := ClaimAllowed(first, 1, 99); !errors.Is(err, ErrRefused) {
		t.Fatalf("incomplete claim err = %v", err)
	}
	if err := ClaimAllowed(first, 2, 100); !errors.Is(err, ErrRefused) {
		t.Fatalf("out-of-order claim err = %v", err)
	}
	if err := ClaimAllowed(first, 1, 100); err != nil {
		t.Fatalf("complete claim err = %v", err)
	}
}

func TestFinalSkinSelection(t *testing.T) {
	for index, want := range []int64{50001333, 50005020, 50005173} {
		got, found := SkinItem(index + 1)
		if !found || got != want {
			t.Fatalf("skin %d = %d found=%v, want %d", index+1, got, found, want)
		}
	}
	if _, found := SkinItem(0); found {
		t.Fatal("choice 0 must not resolve")
	}
	if _, found := SkinItem(4); found {
		t.Fatal("choice 4 must not resolve")
	}
}
