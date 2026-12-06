// Package wavee8g2 holds the pure rules of event 1179 New Year Twenty-Four
// Trials (client Activity1179.lua and activity_twenty_four_mission.lua). The
// client reads base_info.cur_mission and a 1-based mission_list of {count,
// is_award} entries; every mission is a cumulative threshold over the whole
// occurrence (ACTIVITY_TWENTY_FOUR_RULE rule 2), and claims advance in order
// (rule 3). It never reads a clock, a transaction or a wire type.
package wavee8g2

import (
	"errors"
	"fmt"
)

// ActivityID is the client activity id (enums.lua xyd.Activities.TwentyFourMission).
const ActivityID int64 = 1179

// TotalMissions is misc.lua activity_twenty_four_mission_id (24): the final
// mission id and the size of mission_list.
const TotalMissions int64 = 24

// MissionType is the table's type column.
type MissionType int64

const (
	SpendStamina     MissionType = 1
	VoyageBattle     MissionType = 2
	PvPWin           MissionType = 3
	EnchantLevels    MissionType = 4
	GainScrolls      MissionType = 5
	SpendSkillPoints MissionType = 7
	ChampionWin      MissionType = 8
	SpendDiamonds    MissionType = 9
	IncreaseIntimacy MissionType = 10
)

// Mission is one activity_twenty_four_mission.lua row. GiftID is the row's
// gift column; the final mission names no gift row (its reward is the selected
// skin from misc.lua activity_twenty_four_skin).
type Mission struct {
	ID     int64
	Type   MissionType
	Target int64
	GiftID int64
}

// rows is data/tables/activity_twenty_four_mission.lua (id, type, num, gift).
var rows = []Mission{
	{1, SpendStamina, 100, 99002001},
	{2, VoyageBattle, 2, 99002002},
	{3, PvPWin, 3, 99002003},
	{4, SpendDiamonds, 500, 99002004},
	{5, GainScrolls, 30, 99002005},
	{6, SpendStamina, 300, 99002006},
	{7, SpendSkillPoints, 20, 99002007},
	{8, GainScrolls, 80, 99002008},
	{9, ChampionWin, 10, 99002009},
	{10, EnchantLevels, 1, 99002010},
	{11, SpendStamina, 500, 99002011},
	{12, IncreaseIntimacy, 2, 99002012},
	{13, SpendDiamonds, 1000, 99002013},
	{14, SpendStamina, 700, 99002014},
	{15, SpendSkillPoints, 20, 99002015},
	{16, GainScrolls, 120, 99002016},
	{17, SpendDiamonds, 2500, 99002017},
	{18, EnchantLevels, 20, 99002018},
	{19, GainScrolls, 200, 99002019},
	{20, SpendSkillPoints, 30, 99002020},
	{21, PvPWin, 7, 99002021},
	{22, SpendStamina, 900, 99002022},
	{23, GainScrolls, 300, 99002023},
	{24, SpendDiamonds, 4500, 0},
}

// skinItems is misc.lua activity_twenty_four_skin parsed as index -> item id
// (parse=4 means a pipe-separated list). Activity1179.lua:32-38 and the award
// window index this list by the selected skin.
var skinItems = []int64{50001333, 50005020, 50005173}

var (
	ErrInvalid = errors.New("wavee8g2 invalid")
	ErrRefused = errors.New("wavee8g2 refused")
)

// Missions returns the 24 rows in id order.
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

// GiftIDs returns every gift row the first 23 missions grant.
func GiftIDs() []int64 {
	out := make([]int64, 0, len(rows))
	for _, row := range rows {
		if row.GiftID > 0 {
			out = append(out, row.GiftID)
		}
	}
	return out
}

// SkinItems returns the three selectable final skins.
func SkinItems() []int64 { return append([]int64(nil), skinItems...) }

// SkinItem maps the client's 1-based skin index to its item id.
func SkinItem(choice int) (int64, bool) {
	if choice < 1 || choice > len(skinItems) {
		return 0, false
	}
	return skinItems[choice-1], true
}

// Counts is one live read of the nine cumulative producers.
type Counts struct {
	StaminaSpent     int64
	Voyages          int64
	PvPWins          int64
	Enchants         int64
	Scrolls          int64
	SkillPointsSpent int64
	ChampionWins     int64
	DiamondsSpent    int64
	Intimacy         int64
}

// CountFor is one mission's cumulative value.
func CountFor(mission Mission, counts Counts) int64 {
	switch mission.Type {
	case SpendStamina:
		return counts.StaminaSpent
	case VoyageBattle:
		return counts.Voyages
	case PvPWin:
		return counts.PvPWins
	case EnchantLevels:
		return counts.Enchants
	case GainScrolls:
		return counts.Scrolls
	case SpendSkillPoints:
		return counts.SkillPointsSpent
	case ChampionWin:
		return counts.ChampionWins
	case SpendDiamonds:
		return counts.DiamondsSpent
	case IncreaseIntimacy:
		return counts.Intimacy
	default:
		return 0
	}
}

// DisplayedCount caps the bar the client formats as count/num. Claim gating
// always uses the uncapped value.
func DisplayedCount(raw, target int64) int64 {
	if raw > target {
		return target
	}
	if raw < 0 {
		return 0
	}
	return raw
}

// CurrentMission is the first mission without a claim, or the final mission
// once all 24 are claimed. exclude skips the row a fresh entitlement has just
// reserved, because that row is already visible inside the prepare callback.
func CurrentMission(claimed map[int64]bool, exclude int64) int64 {
	for _, row := range rows {
		if row.ID != exclude && claimed[row.ID] {
			continue
		}
		return row.ID
	}
	return TotalMissions
}

// ClaimAllowed gates one fresh claim: the mission must be current and its
// cumulative count must reach the row's target.
func ClaimAllowed(mission Mission, current, raw int64) error {
	if current != mission.ID {
		return fmt.Errorf("%w: mission %d is not current", ErrRefused, mission.ID)
	}
	if raw < mission.Target {
		return fmt.Errorf("%w: mission %d needs %d, has %d", ErrRefused, mission.ID, mission.Target, raw)
	}
	return nil
}

// Details is the MID 229 object Activity1179.lua reads.
func Details(counts Counts, claimed map[int64]bool) (map[string]any, error) {
	list := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		list = append(list, map[string]any{
			"count":    DisplayedCount(CountFor(row, counts), row.Target),
			"is_award": flag(claimed[row.ID]),
		})
	}
	return map[string]any{
		"base_info":    BaseInfo(CurrentMission(claimed, 0)),
		"mission_list": list,
	}, nil
}

// BaseInfo is the refreshed MID 231 block; Activity1179.lua:135 assigns
// base_info.cur_mission after a claim.
func BaseInfo(current int64) map[string]any {
	if current < 1 || current > TotalMissions {
		current = TotalMissions
	}
	return map[string]any{"cur_mission": current}
}

func flag(value bool) int64 {
	if value {
		return 1
	}
	return 0
}
