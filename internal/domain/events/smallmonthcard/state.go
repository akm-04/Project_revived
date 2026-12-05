// Package smallmonthcard holds event 1097's pure Growing Mushroom rules
// (I11A_EVENTS_WAVE_E4_V1 section 1.1): the seven-day watering phase, the
// thirty-day claim phase and the MID 229/1888 details object. It reads no
// clock, transaction or wire type.
package smallmonthcard

import (
	"errors"
	"fmt"
	"strconv"
	"time"

	"gxb.local/backend/v2/internal/domain/modes"
)

// ActivityID is the client activity id (activity.lua:2020).
const ActivityID int64 = 1097

// PolicyID is the contract identity the claim receipt records.
const PolicyID = "EVENT_SMALLMONTHCARD_I11A"

const (
	// WaterTier and ClaimTier are the two claim-ledger row ids this activity
	// uses: one row per watered day and one per claimed day, so the same ledger
	// expresses both phases without a state table.
	WaterTier int64 = 1
	ClaimTier int64 = 2

	// GrowDays is misc.lua small_monthcard_period1.
	GrowDays int64 = 7
	// ClaimDays is misc.lua small_monthcard_period2.
	ClaimDays int64 = 30
	// DailyCrystal is misc.lua small_monthcard_diamond, the daily claim gift.
	DailyCrystal int64 = 60

	// CrystalKey is the i5 scalar the daily claim credits.
	CrystalKey = "crystal"
)

var (
	// ErrInvalid is a state or argument the rules cannot express.
	ErrInvalid = errors.New("small month card invalid")
	// ErrRefused is one permanent command refusal.
	ErrRefused = errors.New("small month card refused")
)

// Record is the claim-ledger view one stored row contributes.
type Record struct {
	Tier   int64
	Period string
}

// DayPeriod is the claim-ledger period of the GMT+8 game day containing at.
func DayPeriod(at time.Time) string {
	return "day:" + strconv.FormatInt(modes.Day(at), 10)
}

// State is the player's progress through the two phases.
type State struct {
	GrowDay      int64
	ClaimDays    int64
	WateredToday bool
	ClaimedToday bool
}

// StateOf folds one occurrence's claim rows into the progress state.
func StateOf(records []Record, at time.Time) State {
	today := DayPeriod(at)
	var state State
	for _, record := range records {
		switch record.Tier {
		case WaterTier:
			if state.GrowDay < GrowDays {
				state.GrowDay++
			}
			if record.Period == today {
				state.WateredToday = true
			}
		case ClaimTier:
			if state.ClaimDays < ClaimDays {
				state.ClaimDays++
			}
			if record.Period == today {
				state.ClaimedToday = true
			}
		}
	}
	return state
}

// Step is 1 while the mushroom is still growing and 2 once it is ripe.
func (state State) Step() int64 {
	if state.GrowDay >= GrowDays {
		return 2
	}
	return 1
}

// DayCount is the value the window's progress bar shows against its 7- or
// 30-day total (Activity1097.lua:137-148).
func (state State) DayCount() int64 {
	if state.Step() == 2 {
		return state.ClaimDays
	}
	return state.GrowDay
}

// CheckWater refuses a watering that is not allowed.
func CheckWater(state State) error {
	if state.Step() != 1 {
		return fmt.Errorf("%w: the mushroom is already ripe", ErrRefused)
	}
	if state.WateredToday {
		return fmt.Errorf("%w: the mushroom was already watered today", ErrRefused)
	}
	return nil
}

// CheckClaim refuses a daily claim that is not allowed.
func CheckClaim(state State) error {
	if state.Step() != 2 {
		return fmt.Errorf("%w: the mushroom is not ripe", ErrRefused)
	}
	if state.ClaimDays >= ClaimDays {
		return fmt.Errorf("%w: the card already paid %d days", ErrRefused, ClaimDays)
	}
	if state.ClaimedToday {
		return fmt.Errorf("%w: today's gift was already claimed", ErrRefused)
	}
	return nil
}

// Details is the object Activity1097.lua indexes: step, grow_day, day_count,
// is_login (watered today) and is_awarded (claimed today).
func Details(state State) map[string]any {
	watered, awarded := int64(0), int64(0)
	if state.WateredToday {
		watered = 1
	}
	if state.ClaimedToday {
		awarded = 1
	}
	return map[string]any{
		"step":       state.Step(),
		"grow_day":   state.GrowDay,
		"day_count":  state.DayCount(),
		"is_login":   watered,
		"is_awarded": awarded,
	}
}
