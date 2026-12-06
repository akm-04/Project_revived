package wavee8h

import (
	"encoding/json"
	"errors"
	"testing"
)

func TestMissionTableMatchesClientRows(t *testing.T) {
	missions := Missions()
	if len(missions) != 27 {
		t.Fatalf("missions = %d, want 27", len(missions))
	}
	if missions[0].Source != SourceLoginDays || missions[0].Target != 1 || missions[0].GiftID != 90002044 {
		t.Fatalf("mission 1 = %#v", missions[0])
	}
	if missions[26].Source != SourceSummonedFriendSpend || missions[26].Target != 50000 || missions[26].GiftID != 90002070 || missions[26].Tab != 2 {
		t.Fatalf("mission 27 = %#v", missions[26])
	}
	if _, found := MissionOf(28); found {
		t.Fatal("mission 28 must not exist")
	}
	gifts := GiftIDs()
	if len(gifts) != 27 || gifts[0] != 90002044 || gifts[26] != 90002070 {
		t.Fatalf("gift ids = %v", gifts)
	}
}

func TestOnlySummonedFriendsHasAProducer(t *testing.T) {
	state := RecallState{SummonedFriends: 3}
	for _, mission := range Missions() {
		want := int64(0)
		if mission.Source == SourceSummonedFriends {
			want = 3
		}
		if got := CountFor(mission, state); got != want {
			t.Fatalf("mission %d source %d count = %d, want %d", mission.ID, mission.Source, got, want)
		}
	}
}

func TestDisplayedCountClamps(t *testing.T) {
	if got := DisplayedCount(5, 3); got != 3 {
		t.Fatalf("overflow count = %d, want 3", got)
	}
	if got := DisplayedCount(-1, 3); got != 0 {
		t.Fatalf("negative count = %d, want 0", got)
	}
	if got := DisplayedCount(2, 3); got != 2 {
		t.Fatalf("plain count = %d, want 2", got)
	}
}

func TestDetailsEmitsOneBasedArrays(t *testing.T) {
	state := RecallState{RecallTime: 1700000000, RecalledPlayer: 1000123, PlayerNames: []string{"A", "B"}, SummonedFriends: 2}
	details := Details(state, map[int64]bool{18: true})

	raw, err := json.Marshal(details)
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatal(err)
	}
	base := decoded["base_info"].(map[string]any)
	if base["recall_time"] != float64(1700000000) || base["recalled_player"] != float64(1000123) {
		t.Fatalf("base_info = %#v", base)
	}
	names := base["player_names"].([]any)
	if len(names) != 2 || names[0] != "A" || names[1] != "B" {
		t.Fatalf("player_names = %#v", names)
	}
	mission := decoded["mission_info"].(map[string]any)
	counts, ok := mission["counts"].([]any)
	if !ok {
		t.Fatalf("counts must be a JSON array, got %T (%#v)", mission["counts"], mission["counts"])
	}
	awarded, ok := mission["is_awarded"].([]any)
	if !ok {
		t.Fatalf("is_awarded must be a JSON array, got %T (%#v)", mission["is_awarded"], mission["is_awarded"])
	}
	if len(counts) != 27 || len(awarded) != 27 {
		t.Fatalf("array lengths = %d/%d, want 27/27", len(counts), len(awarded))
	}
	// The client indexes both arrays with the numeric mission id (1-based).
	if counts[17] != float64(1) || counts[18] != float64(2) || counts[0] != float64(0) {
		t.Fatalf("counts = %#v", counts)
	}
	if awarded[17] != float64(1) || awarded[18] != float64(0) {
		t.Fatalf("is_awarded = %#v", awarded)
	}
}

func TestDetailsCopiesNilNamesToEmptyArray(t *testing.T) {
	raw, err := json.Marshal(Details(RecallState{}, nil))
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatal(err)
	}
	names, ok := decoded["base_info"].(map[string]any)["player_names"].([]any)
	if !ok || len(names) != 0 {
		t.Fatalf("player_names = %#v", decoded["base_info"].(map[string]any)["player_names"])
	}
}

func TestClaimAllowedOnlyForMetSummonedFriends(t *testing.T) {
	summonOne, _ := MissionOf(18)
	if err := ClaimAllowed(summonOne, RecallState{SummonedFriends: 0}); !errors.Is(err, ErrRefused) {
		t.Fatalf("incomplete claim err = %v", err)
	}
	if err := ClaimAllowed(summonOne, RecallState{SummonedFriends: 1}); err != nil {
		t.Fatalf("complete claim err = %v", err)
	}
	loginDay, _ := MissionOf(1)
	if err := ClaimAllowed(loginDay, RecallState{SummonedFriends: 3}); !errors.Is(err, ErrRefused) {
		t.Fatalf("unknown source claim err = %v", err)
	}
}
