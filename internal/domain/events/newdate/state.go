// Package newdate holds the pure partner-dating seven-day login rules of
// events 1107 and 1126 (I11A_EVENTS_WAVE_E1_V1 section 2.3): the selected
// partner, the counted dating day and the last claim game day, plus the
// selection, paid rechoose and next-day claim checks. It depends on the
// generated foundation catalogue only, never on a transaction or wire type.
package newdate

import (
	"errors"
	"fmt"

	"gxb.local/backend/v2/internal/foundation/eventnewdate"
)

// MaxDays is the dating day row count.
const MaxDays int64 = eventnewdate.DayCount

// PolicyID is the contract identity the claim ledger records.
const PolicyID = "I11A_EVENTS_WAVE_E1_V1"

var (
	// ErrInvalid is a state, catalogue or day the rules cannot express.
	ErrInvalid = errors.New("newdate invalid")
	// ErrRefused is one permanent selection or claim refusal.
	ErrRefused = errors.New("newdate refused")
	// ErrUnavailable is a missing catalogue or owner capability.
	ErrUnavailable = errors.New("newdate unavailable")
)

// State is one (occurrence, player) dating progress row. LastClaimDay is the
// 05:00 GMT+8 game-day number of the last claimed day, zero before any.
type State struct {
	HeroID       int64 `json:"hero_id"`
	DatingDay    int64 `json:"dating_day"`
	LastClaimDay int64 `json:"last_claim_day"`
}

// Validate rejects a state the client could not have produced.
func (s State) Validate() error {
	if s.HeroID < 0 || s.DatingDay < 0 || s.DatingDay > MaxDays || s.LastClaimDay < 0 {
		return fmt.Errorf("%w: hero %d dating day %d claim day %d", ErrInvalid, s.HeroID, s.DatingDay, s.LastClaimDay)
	}
	return nil
}

// IsLogin reports whether the player already claimed on the current game day.
func IsLogin(state State, gameDay int64) bool {
	return gameDay > 0 && state.LastClaimDay == gameDay
}

// Details is the MID 229 object Activity1107.lua / Activity1126.lua reads.
func Details(state State, gameDay int64) (map[string]any, error) {
	if err := state.Validate(); err != nil {
		return nil, err
	}
	isLogin := int64(0)
	if IsLogin(state, gameDay) {
		isLogin = 1
	}
	return map[string]any{"hero_id": state.HeroID, "dating_day": state.DatingDay, "is_login": isLogin}, nil
}

// Select sets the initial partner. The stock window only offers the picker
// before a partner exists; a second free pick would bypass the paid rechoose.
func Select(state State, activity eventnewdate.Activity, heroID int64) (State, error) {
	if err := state.Validate(); err != nil {
		return State{}, err
	}
	if state.HeroID != 0 {
		return State{}, fmt.Errorf("%w: a partner is already selected", ErrRefused)
	}
	if !activity.HasPartner(heroID) {
		return State{}, fmt.Errorf("%w: hero %d is not a presenting partner", ErrInvalid, heroID)
	}
	next := state
	next.HeroID = heroID
	return next, nil
}

// Change clears the partner for the paid rechoose. It preserves the counted
// dating day and the last claim day. Once day seven is claimed no reward is
// left, so a rechoose would only cost the player crystals.
func Change(state State) (State, error) {
	if err := state.Validate(); err != nil {
		return State{}, err
	}
	if state.HeroID == 0 {
		return State{}, fmt.Errorf("%w: no partner is selected", ErrRefused)
	}
	if state.DatingDay >= MaxDays {
		return State{}, fmt.Errorf("%w: every dating gift is already claimed", ErrRefused)
	}
	next := state
	next.HeroID = 0
	return next, nil
}

// Claim checks one dating gift: a partner must be selected, the current game
// day must not be claimed yet, the request must name the next day and the
// catalogue must carry that day. It returns the row and the next state.
func Claim(state State, activity eventnewdate.Activity, awardID, gameDay int64) (eventnewdate.Row, State, error) {
	if err := state.Validate(); err != nil {
		return eventnewdate.Row{}, State{}, err
	}
	if gameDay <= 0 {
		return eventnewdate.Row{}, State{}, fmt.Errorf("%w: game day %d", ErrInvalid, gameDay)
	}
	if state.HeroID == 0 {
		return eventnewdate.Row{}, State{}, fmt.Errorf("%w: no partner is selected", ErrRefused)
	}
	if IsLogin(state, gameDay) {
		return eventnewdate.Row{}, State{}, fmt.Errorf("%w: today's gift is already claimed", ErrRefused)
	}
	if awardID < 1 || awardID > MaxDays || awardID != state.DatingDay+1 {
		return eventnewdate.Row{}, State{}, fmt.Errorf("%w: award day %d", ErrInvalid, awardID)
	}
	row, found := activity.RowOf(awardID)
	if !found {
		return eventnewdate.Row{}, State{}, fmt.Errorf("%w: award day %d", ErrInvalid, awardID)
	}
	next := state
	next.DatingDay = awardID
	next.LastClaimDay = gameDay
	return row, next, nil
}
