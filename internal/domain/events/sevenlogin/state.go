// Package sevenlogin holds the pure event 1003 New Server Seven-Day Login
// rules (I11A_EVENT_SEVENLOGIN_V1 D1/D2): one stored login-day count advanced
// once per distinct 05:00 GMT+8 game day, and the MID 229 details derived from
// it plus the claimed day rows in the shared claim ledger. It never reads a
// clock, a transaction or a wire type.
package sevenlogin

import (
	"errors"
	"fmt"
	"strings"
)

// MaxDays is the activity_week login row count.
const MaxDays int64 = 7

// PolicyID is the contract identity the claim ledger records.
const PolicyID = "I11A_EVENT_SEVENLOGIN_V1"

var (
	// ErrInvalid is a state, day or claim set the rules cannot express.
	ErrInvalid = errors.New("sevenlogin invalid")
	// ErrRefused is one permanent claim refusal.
	ErrRefused = errors.New("sevenlogin refused")
)

// State is one (occurrence, player) login progress row. LastLoginDay is the
// 05:00 GMT+8 game-day number of the last counted login, zero before any.
type State struct {
	LoginDays    int64 `json:"login_days"`
	LastLoginDay int64 `json:"last_login_day"`
}

func (s State) Validate() error {
	if s.LoginDays < 0 || s.LoginDays > MaxDays {
		return fmt.Errorf("%w: login days %d", ErrInvalid, s.LoginDays)
	}
	if s.LastLoginDay < 0 {
		return fmt.Errorf("%w: last login day %d", ErrInvalid, s.LastLoginDay)
	}
	if (s.LoginDays == 0) != (s.LastLoginDay == 0) {
		return fmt.Errorf("%w: login days and last login day disagree", ErrInvalid)
	}
	return nil
}

// Initial is the state a player's first counted login creates.
func Initial(gameDay int64) (State, error) {
	if gameDay <= 0 {
		return State{}, fmt.Errorf("%w: game day %d", ErrInvalid, gameDay)
	}
	return State{LoginDays: 1, LastLoginDay: gameDay}, nil
}

// Advance counts one distinct game day. A same-day login changes nothing and a
// clock rollback never lowers the count. Missed days do not skip or reset: each
// distinct later day adds exactly one, capped at MaxDays (D1).
func Advance(state State, gameDay int64) (State, bool, error) {
	if err := state.Validate(); err != nil {
		return State{}, false, err
	}
	if gameDay <= 0 {
		return State{}, false, fmt.Errorf("%w: game day %d", ErrInvalid, gameDay)
	}
	if state.LastLoginDay == 0 {
		next, err := Initial(gameDay)
		return next, err == nil, err
	}
	if gameDay <= state.LastLoginDay {
		return state, false, nil
	}
	next := state
	next.LastLoginDay = gameDay
	if next.LoginDays < MaxDays {
		next.LoginDays++
	}
	return next, true, nil
}

// claimSet validates the claimed day ids: unique, within 1..MaxDays and a
// contiguous prefix, because the client only offers the next unclaimed day.
func claimSet(claimed []int64) (map[int64]struct{}, int64, error) {
	set := make(map[int64]struct{}, len(claimed))
	for _, day := range claimed {
		if day < 1 || day > MaxDays {
			return nil, 0, fmt.Errorf("%w: claimed day %d", ErrInvalid, day)
		}
		if _, duplicate := set[day]; duplicate {
			return nil, 0, fmt.Errorf("%w: duplicate claimed day %d", ErrInvalid, day)
		}
		set[day] = struct{}{}
	}
	for day := int64(1); day <= int64(len(set)); day++ {
		if _, present := set[day]; !present {
			return nil, 0, fmt.Errorf("%w: claimed days are not a prefix", ErrInvalid)
		}
	}
	return set, int64(len(set)), nil
}

// NextDay returns the first unclaimed day while the stored login count still
// covers it. A player who has claimed every counted day has nothing to claim.
func NextDay(state State, claimed []int64) (int64, bool, error) {
	if err := state.Validate(); err != nil {
		return 0, false, err
	}
	_, count, err := claimSet(claimed)
	if err != nil {
		return 0, false, err
	}
	if count >= state.LoginDays || count >= MaxDays {
		return 0, false, nil
	}
	return count + 1, true, nil
}

// Details is the MID 229 object Activity1003.lua reads: the counted day, the
// claimed count, whether the current day is claimable or claimed, and the
// seven-slot is_awards pipe string.
func Details(state State, claimed []int64) (map[string]any, error) {
	if err := state.Validate(); err != nil {
		return nil, err
	}
	set, count, err := claimSet(claimed)
	if err != nil {
		return nil, err
	}
	canAward := int64(0)
	if count < state.LoginDays && count < MaxDays {
		canAward = 1
	}
	isAwarded := int64(0)
	if state.LoginDays > 0 && count >= state.LoginDays {
		isAwarded = 1
	}
	flags := make([]string, MaxDays)
	for day := int64(1); day <= MaxDays; day++ {
		flags[day-1] = "0"
		if _, present := set[day]; present {
			flags[day-1] = "1"
		}
	}
	return map[string]any{
		"day_count":  state.LoginDays,
		"sign_times": count,
		"can_award":  canAward,
		"is_awarded": isAwarded,
		"is_awards":  strings.Join(flags, "|"),
	}, nil
}
