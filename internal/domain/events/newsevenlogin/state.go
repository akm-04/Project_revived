// Package newsevenlogin holds the pure event 1200 account seven-day login rules
// (I11A_EVENTS_WAVE_E1_V1 section 2.3). It reuses the state and login-day
// advancement of the 1003 domain, and adds the 1200 details projection and the
// explicit award_id claim check the Activity1200 window sends. It never reads
// a clock, a transaction or a wire type.
package newsevenlogin

import (
	"errors"
	"fmt"

	d "gxb.local/backend/v2/internal/domain/events/sevenlogin"
)

// MaxDays is the activity_seven_day row count.
const MaxDays int64 = d.MaxDays

// PolicyID is the contract identity the claim ledger records.
const PolicyID = "I11A_EVENTS_WAVE_E1_V1"

var (
	// ErrInvalid is a day or claim set the rules cannot express.
	ErrInvalid = errors.New("newsevenlogin invalid")
	// ErrRefused is one permanent claim refusal.
	ErrRefused = errors.New("newsevenlogin refused")
)

// Details is the MID 229 object Activity1200.lua reads: the counted login day
// and the seven-slot claimed-day flag list.
func Details(state d.State, claimed []int64) (map[string]any, error) {
	if err := state.Validate(); err != nil {
		return nil, err
	}
	set, err := claimSet(claimed)
	if err != nil {
		return nil, err
	}
	flags := make([]int64, MaxDays)
	for day := int64(1); day <= MaxDays; day++ {
		if _, present := set[day]; present {
			flags[day-1] = 1
		}
	}
	return map[string]any{"login_day": state.LoginDays, "is_award": flags}, nil
}

// ClaimDay checks one explicit award day: it must be a real, already counted
// day and must not have been claimed before.
func ClaimDay(state d.State, claimed []int64, awardID int64) error {
	if err := state.Validate(); err != nil {
		return err
	}
	if awardID < 1 || awardID > MaxDays {
		return fmt.Errorf("%w: award day %d", ErrInvalid, awardID)
	}
	set, err := claimSet(claimed)
	if err != nil {
		return err
	}
	if awardID > state.LoginDays {
		return fmt.Errorf("%w: award day %d is not counted", ErrRefused, awardID)
	}
	if _, claimedAlready := set[awardID]; claimedAlready {
		return fmt.Errorf("%w: award day %d is already claimed", ErrRefused, awardID)
	}
	return nil
}

// claimSet validates the claimed day ids: unique and within 1..MaxDays.
func claimSet(claimed []int64) (map[int64]struct{}, error) {
	set := make(map[int64]struct{}, len(claimed))
	for _, day := range claimed {
		if day < 1 || day > MaxDays {
			return nil, fmt.Errorf("%w: claimed day %d", ErrInvalid, day)
		}
		if _, duplicate := set[day]; duplicate {
			return nil, fmt.Errorf("%w: duplicate claimed day %d", ErrInvalid, day)
		}
		set[day] = struct{}{}
	}
	return set, nil
}
