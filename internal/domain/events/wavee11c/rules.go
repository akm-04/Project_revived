package wavee11c

import (
	"errors"
	"fmt"
)

var (
	// ErrInvalid is a request or table the rules cannot express.
	ErrInvalid = errors.New("wave e11c: invalid request")
	// ErrRefused is one permanent rule refusal.
	ErrRefused = errors.New("wave e11c: refused")
)

// SnowBallModels draws details.models: SnowBallModelInitNum zero-based picks
// from activity_snowball.lua weighted by appear_rate. The seed is derived from
// the occurrence and the player, so a reload serves the same list and the
// claim can resolve an award_id without storing it.
//
// UNKNOWN: the stock client reads details.models with zero-based index
// (SnowBallWindow.lua:488-494,618) while a JSON array is one-based in Lua. The
// server serves a plain array; award_id 0 is the background click and
// award_id n (1..30) names models[n-1].
func SnowBallModels(seed uint64) []int64 {
	state := seed
	out := make([]int64, 0, SnowBallModelInitNum)
	for int64(len(out)) < SnowBallModelInitNum {
		roll := nextRandom(&state)
		out = append(out, SnowModels[weightedIndex(roll)].ModelID)
	}
	return out
}

// SnowBallModelOf returns one activity_snowball.lua row by model id.
func SnowBallModelOf(modelID int64) (SnowModel, bool) {
	for _, model := range SnowModels {
		if model.ModelID == modelID {
			return model, true
		}
	}
	return SnowModel{}, false
}

// SnowBallHit rolls one hit against the row's hit_rate or super_hit_rate. A
// value at or above the rate misses.
func SnowBallHit(model SnowModel, super bool, roll uint64) bool {
	rate := model.HitRate
	if super {
		rate = model.SuperHitRate
	}
	if rate <= 0 {
		return false
	}
	return int64(roll%uint64(SnowBallHitRateScale)) < rate
}

// SnowBallItem is the snow ball stack the selected type spends.
func SnowBallItem(super bool) int64 {
	if super {
		return SnowBallSuperItemID
	}
	return SnowBallItemID
}

// SnowBallDetails is the MID 234 object SnowBallWindow reads: details.models.
func SnowBallDetails(models []int64) map[string]any {
	list := make([]any, 0, len(models))
	for _, model := range models {
		list = append(list, model)
	}
	return map[string]any{"models": list}
}

// FreeSupportAvailable reports the unused daily free support.
func FreeSupportAvailable(callsToday int64) int64 {
	if callsToday < 0 {
		return 0
	}
	if callsToday == 0 {
		return 1
	}
	return 0
}

// SupportPrice is the crystal price of the next support: the first one of a
// game day is free, every later one costs SupportCost.
func SupportPrice(callsToday int64) (int64, error) {
	if callsToday < 0 {
		return 0, fmt.Errorf("%w: calls today %d", ErrInvalid, callsToday)
	}
	if callsToday == 0 {
		return 0, nil
	}
	return SupportCost, nil
}

// SupportDetails is the MID 234/2544 object Activity1129.lua reads:
// server_support, base_info.person_support, base_info.free_times and the
// per-row base_info.is_awards vector.
func SupportDetails(serverSupport, personSupport, freeTimes int64, awarded []bool) map[string]any {
	flags := make([]any, 0, len(SupportRows))
	for index := range SupportRows {
		flags = append(flags, flagValue(flagAt(awarded, index)))
	}
	return map[string]any{
		"server_support": clamp(serverSupport, 0, 1<<40),
		"base_info": map[string]any{
			"person_support": clamp(personSupport, 0, 1<<40),
			"free_times":     clamp(freeTimes, 0, 1),
			"is_awards":      flags,
		},
	}
}

// SupportClaimAllowed gates one personal row on its popularity threshold.
func SupportClaimAllowed(row SupportRow, personSupport int64) error {
	if personSupport < row.Charge {
		return fmt.Errorf("%w: row %d needs %d popularity, has %d", ErrRefused, row.ID, row.Charge, personSupport)
	}
	return nil
}

// PartyStage is the 1-based partner stage of a party day: days 1-2 stage 1,
// 3-4 stage 2, 5-6 stage 3; day 7 has no stage.
func PartyStage(dayCount int64) int64 {
	if dayCount < 1 {
		dayCount = 1
	}
	return (dayCount + 1) / 2
}

// PartyDayCount is the 1-based elapsed party day, clamped to PartyDays.
func PartyDayCount(elapsedDays int64) int64 {
	if elapsedDays < 1 {
		return 1
	}
	if elapsedDays > PartyDays {
		return PartyDays
	}
	return elapsedDays
}

// PartyMissionView is one mission_list entry the client renders.
type PartyMissionView struct {
	ID       int64
	Count    int64
	Complete bool
	Awarded  bool
}

// PartyStageMissions lists the nine mission ids of a stage; an after-party
// stage has none.
func PartyStageMissions(stage int64) []int64 {
	if stage < 1 || stage > int64(len(PartyStageMissionIDs)) {
		return nil
	}
	return PartyStageMissionIDs[stage-1]
}

// PartyMissionComplete gates a star or top-up mission on its progress.
func PartyMissionComplete(mission PartyMission, progress int64) bool {
	return progress >= mission.Condition
}

// PartyDetails is the MID 234 object Activity1152.lua reads: day_count,
// hero_stars, base_info.stars, base_info.is_extra_awards and mission_list.
func PartyDetails(dayCount, stage, stars int64, heroStars map[int64]int64, extraAwarded []bool, missions []PartyMissionView) map[string]any {
	starMap := make(map[string]any, len(heroStars))
	for partnerID, partnerStars := range heroStars {
		starMap[fmt.Sprintf("%d", partnerID)] = partnerIDStars(partnerStars)
	}
	extraFlags := make([]any, 0, len(PartyExtraNums))
	for index := range PartyExtraNums {
		extraFlags = append(extraFlags, flagValue(flagAt(extraAwarded, index)))
	}
	rows := make([]any, 0, len(missions))
	for _, mission := range missions {
		complete := int64(0)
		if mission.Complete {
			complete = 1
		}
		awarded := int64(0)
		if mission.Awarded {
			awarded = 1
		}
		rows = append(rows, map[string]any{
			"mission_id":  mission.ID,
			"count":       clamp(mission.Count, 0, 1<<40),
			"is_complete": complete,
			"is_award":    awarded,
		})
	}
	return map[string]any{
		"day_count":  clamp(dayCount, 1, PartyDays),
		"hero_stars": starMap,
		"base_info": map[string]any{
			"stars":           clamp(stars, 0, 1<<40),
			"is_extra_awards": extraFlags,
		},
		"mission_list": rows,
	}
}

// PartyExtraAllowed gates one star threshold gift.
func PartyExtraAllowed(id int64, stars int64, awarded bool) error {
	if id < 1 || id > int64(len(PartyExtraNums)) {
		return fmt.Errorf("%w: star award %d", ErrInvalid, id)
	}
	if awarded {
		return fmt.Errorf("%w: star award %d is already open", ErrRefused, id)
	}
	if stars < PartyExtraNums[id-1] {
		return fmt.Errorf("%w: star award %d needs %d stars, has %d", ErrRefused, id, PartyExtraNums[id-1], stars)
	}
	return nil
}

func partnerIDStars(stars int64) int64 {
	return clamp(stars, 0, 1<<40)
}

func weightedIndex(roll uint64) int {
	total := int64(0)
	for _, model := range SnowModels {
		if model.AppearRate > 0 {
			total += model.AppearRate
		}
	}
	if total <= 0 {
		return 0
	}
	value := int64(roll % uint64(total))
	for index, model := range SnowModels {
		if model.AppearRate <= 0 {
			continue
		}
		if value < model.AppearRate {
			return index
		}
		value -= model.AppearRate
	}
	return len(SnowModels) - 1
}

func nextRandom(state *uint64) uint64 {
	*state += 0x9e3779b97f4a7c15
	value := *state
	value = (value ^ (value >> 30)) * 0xbf58476d1ce4e5b9
	value = (value ^ (value >> 27)) * 0x94d049bb133111eb
	return value ^ (value >> 31)
}

func flagAt(flags []bool, index int) bool {
	return index >= 0 && index < len(flags) && flags[index]
}

func flagValue(flag bool) int64 {
	if flag {
		return 1
	}
	return 0
}

func clamp(value, low, high int64) int64 {
	if value < low {
		return low
	}
	if value > high {
		return high
	}
	return value
}
