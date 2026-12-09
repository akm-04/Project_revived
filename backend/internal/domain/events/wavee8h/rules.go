// Package wavee8h holds the pure rules of event 1178, the Returning Player
// Event (client ActivityRecallWindow.lua and activity_recall.lua). The window
// reads details.base_info.recall_time/recalled_player/player_names and
// details.mission_info.counts/is_awarded, then claims one mission through MID
// 231 with the mission id as award_id. This bridge serves the recall mission
// family from the socialrecall owner; every other source column has no producer
// in this bridge and stays UNKNOWN (count zero, claim refused).
package wavee8h

import (
	"errors"
	"fmt"
)

// ActivityID is the client activity id (enums.lua xyd.Activities.Recall).
const ActivityID int64 = 1178

// PolicyID is the contract identity every receipt records.
const PolicyID = "I11A_EVENTS_WAVE_E8H_V1"

// PlayerNameLimit bounds the recalled names the details reply carries.
const PlayerNameLimit = 20

// Source is the first field of the client's "req" column: the mission source
// code, not the tab. Only SourceSummonedFriends has a producer in this bridge.
type Source int64

const (
	SourceLoginDays            Source = 1
	SourceSummonVowsGirl       Source = 2
	SourceAquarisLive          Source = 3
	SourceLibraryScene         Source = 4
	SourceHeroScrolls          Source = 5
	SourceDailyMedals          Source = 6
	SourceCampaignBattles      Source = 7
	SourceSummonedFriends      Source = 8
	SourceSummonedFriendLogins Source = 9
	SourceSummonedFriendSpend  Source = 10
)

// Mission is one activity_recall.lua row (id, "source|target", gift, show,
// mission_type).
type Mission struct {
	ID        int64
	Source    Source
	Target    int64
	GiftID    int64
	Tab       int64
	ShowLevel int64
}

var rows = []Mission{
	{1, SourceLoginDays, 1, 90002044, 1, 0},
	{2, SourceLoginDays, 2, 90002045, 1, 0},
	{3, SourceLoginDays, 3, 90002046, 1, 0},
	{4, SourceLoginDays, 4, 90002047, 1, 0},
	{5, SourceLoginDays, 5, 90002048, 1, 0},
	{6, SourceLoginDays, 6, 90002049, 1, 0},
	{7, SourceLoginDays, 7, 90002050, 1, 0},
	{8, SourceLoginDays, 15, 90002051, 1, 0},
	{9, SourceSummonVowsGirl, 1, 90002052, 1, 100},
	{10, SourceAquarisLive, 1, 90002053, 1, 0},
	{11, SourceLibraryScene, 1, 90002054, 1, 0},
	{12, SourceHeroScrolls, 10, 90002055, 1, 0},
	{13, SourceHeroScrolls, 30, 90002056, 1, 0},
	{14, SourceDailyMedals, 50, 90002057, 1, 0},
	{15, SourceDailyMedals, 100, 90002058, 1, 0},
	{16, SourceCampaignBattles, 10, 90002059, 1, 0},
	{17, SourceCampaignBattles, 30, 90002060, 1, 0},
	{18, SourceSummonedFriends, 1, 90002061, 2, 0},
	{19, SourceSummonedFriends, 2, 90002062, 2, 0},
	{20, SourceSummonedFriends, 3, 90002063, 2, 0},
	{21, SourceSummonedFriendLogins, 1, 90002064, 2, 0},
	{22, SourceSummonedFriendLogins, 2, 90002065, 2, 0},
	{23, SourceSummonedFriendLogins, 3, 90002066, 2, 0},
	{24, SourceSummonedFriendSpend, 2000, 90002067, 2, 0},
	{25, SourceSummonedFriendSpend, 5000, 90002068, 2, 0},
	{26, SourceSummonedFriendSpend, 10000, 90002069, 2, 0},
	{27, SourceSummonedFriendSpend, 50000, 90002070, 2, 0},
}

var (
	// ErrInvalid is a request or state the rules cannot express.
	ErrInvalid = errors.New("wave e8h invalid")
	// ErrRefused is one permanent rule refusal.
	ErrRefused = errors.New("wave e8h refused")
)

// Missions returns the 27 rows in id order.
func Missions() []Mission { return append([]Mission(nil), rows...) }

// MissionOf finds one row by its mission id.
func MissionOf(id int64) (Mission, bool) {
	for _, row := range rows {
		if row.ID == id {
			return row, true
		}
	}
	return Mission{}, false
}

// GiftIDs returns every mission gift row.
func GiftIDs() []int64 {
	out := make([]int64, 0, len(rows))
	for _, row := range rows {
		out = append(out, row.GiftID)
	}
	return out
}

// RecallState is the socialrecall-owner projection of one player inside the
// occurrence window. Completed counts distinct summoned friends whose recall
// completed in the window; that is the only mission producer this bridge owns.
type RecallState struct {
	RecallTime      int64
	RecalledPlayer  int64
	PlayerNames     []string
	SummonedFriends int64
}

// CountFor is one mission's progress. Every source except SourceSummonedFriends
// is UNKNOWN here: no owner read in this bridge produces it, so it stays zero
// and its claim is refused rather than fabricated.
func CountFor(mission Mission, state RecallState) int64 {
	if mission.Source == SourceSummonedFriends {
		return state.SummonedFriends
	}
	return 0
}

// DisplayedCount caps the bar the client formats as count/target.
func DisplayedCount(raw, target int64) int64 {
	if raw > target {
		return target
	}
	if raw < 0 {
		return 0
	}
	return raw
}

// Details is the MID 229/234 object ActivityRecallWindow.lua reads. counts and
// is_awarded are 1-based JSON arrays in mission-id order because the client
// indexes them with the numeric mission id (ActivityRecallWindow.lua:242-243,
// MainSceneTopWindow.lua:3040-3041).
func Details(state RecallState, claimed map[int64]bool) map[string]any {
	counts := make([]int64, len(rows))
	awarded := make([]int64, len(rows))
	for index, row := range rows {
		counts[index] = DisplayedCount(CountFor(row, state), row.Target)
		awarded[index] = flag(claimed[row.ID])
	}
	names := state.PlayerNames
	if names == nil {
		names = []string{}
	}
	return map[string]any{
		"base_info": map[string]any{
			"recall_time":     state.RecallTime,
			"recalled_player": state.RecalledPlayer,
			"player_names":    names,
		},
		"mission_info": map[string]any{"counts": counts, "is_awarded": awarded},
	}
}

// ClaimAllowed gates one fresh mission claim on its own progress.
func ClaimAllowed(mission Mission, state RecallState) error {
	raw := CountFor(mission, state)
	if raw < mission.Target {
		return fmt.Errorf("%w: mission %d needs %d, has %d", ErrRefused, mission.ID, mission.Target, raw)
	}
	return nil
}

func flag(value bool) int64 {
	if value {
		return 1
	}
	return 0
}
