// Package onlinegift holds event 1029's pure Online Time Gift rules: the four
// elapsed-time rows from activity_online.lua, the claimed-tier counter and the
// instant the next tier's timer started, and the MID 229 details derived from
// them. It reads no clock, transaction or wire type.
package onlinegift

import (
	"errors"
	"fmt"
	"time"
)

// ActivityID is the client activity id (activity.lua:614).
const ActivityID int64 = 1029

// PolicyID is the contract identity the claim receipt records.
const PolicyID = "EVENT_ONLINEGIFT_I11A"

// LevelRequirement is activity.lua:630 level_req.
const LevelRequirement int64 = 10

// RowCount is the number of activity_online.lua rows the window renders.
const RowCount int64 = 4

// Row is one activity_online.lua row: the one-based client row id, the seconds
// that must elapse since the previous claim and the gift the claim grants.
type Row struct {
	Index   int64
	Seconds int64
	GiftID  int64
}

var rows = []Row{
	{Index: 1, Seconds: 300, GiftID: 90001063},
	{Index: 2, Seconds: 900, GiftID: 90001064},
	{Index: 3, Seconds: 2400, GiftID: 90001065},
	{Index: 4, Seconds: 5400, GiftID: 90001066},
}

// Rows returns a copy of the activity_online.lua rows.
func Rows() []Row {
	return append([]Row(nil), rows...)
}

// RowOfGift returns the row the client's gift id names.
func RowOfGift(giftID int64) (Row, bool) {
	for _, row := range rows {
		if row.GiftID == giftID {
			return row, true
		}
	}
	return Row{}, false
}

// RowOfIndex returns the row with the one-based tier index.
func RowOfIndex(index int64) (Row, bool) {
	for _, row := range rows {
		if row.Index == index {
			return row, true
		}
	}
	return Row{}, false
}

var (
	// ErrInvalid is a state the rules cannot express.
	ErrInvalid = errors.New("online gift invalid")
	// ErrRefused is one permanent claim refusal.
	ErrRefused = errors.New("online gift refused")
)

// State is one (occurrence, player) online-gift row. AwardTime is when the
// current tier's timer started: the occurrence start before the first claim,
// then the previous claim time.
type State struct {
	GiftTimes int64
	AwardTime time.Time
}

// Initial is the projection of a player with no stored row: nothing claimed and
// the timer started at the occurrence start.
func Initial(startsAt time.Time) State {
	return State{GiftTimes: 0, AwardTime: startsAt}
}

// Validate refuses a stored row outside the four rows or with no timer.
func (state State) Validate() error {
	if state.GiftTimes < 0 || state.GiftTimes > RowCount {
		return fmt.Errorf("%w: gift times %d", ErrInvalid, state.GiftTimes)
	}
	if !state.AwardTime.IsZero() {
		return nil
	}
	if state.GiftTimes != 0 {
		return fmt.Errorf("%w: claimed tiers without an award time", ErrInvalid)
	}
	return nil
}

// NextIndex is the one-based tier the player may claim next.
func NextIndex(state State) (int64, bool) {
	if state.GiftTimes < 0 || state.GiftTimes >= RowCount {
		return 0, false
	}
	return state.GiftTimes + 1, true
}

// Claim validates one claim of the client's gift id at and returns the row and
// the advanced state. The gift must be the next tier, it must not have been
// claimed, and its seconds must have elapsed since AwardTime.
func Claim(state State, giftID int64, at time.Time) (Row, State, error) {
	if err := state.Validate(); err != nil {
		return Row{}, State{}, err
	}
	if at.IsZero() {
		return Row{}, State{}, fmt.Errorf("%w: no claim time", ErrInvalid)
	}
	row, found := RowOfGift(giftID)
	if !found {
		return Row{}, State{}, fmt.Errorf("%w: gift %d", ErrRefused, giftID)
	}
	next, claimable := NextIndex(state)
	if !claimable || row.Index != next {
		return Row{}, State{}, fmt.Errorf("%w: gift %d is not the next tier", ErrRefused, giftID)
	}
	if state.AwardTime.IsZero() {
		return Row{}, State{}, fmt.Errorf("%w: the timer has not started", ErrRefused)
	}
	// The client compares whole Unix seconds (Activity1029.lua:97), so a
	// sub-second remainder must not hold a claim back.
	if at.Unix()-state.AwardTime.Unix() < row.Seconds {
		return Row{}, State{}, fmt.Errorf("%w: gift %d is not ready", ErrRefused, giftID)
	}
	return row, State{GiftTimes: row.Index, AwardTime: at}, nil
}

// Details is the MID 229 object Activity1029.lua and the lobby countdown read:
// the claimed count, the timer start and the server time, all in Unix seconds.
func Details(state State, at time.Time) (map[string]any, error) {
	if err := state.Validate(); err != nil {
		return nil, err
	}
	if at.IsZero() {
		return nil, fmt.Errorf("%w: no server time", ErrInvalid)
	}
	return map[string]any{
		"gift_times":  state.GiftTimes,
		"award_time":  state.AwardTime.Unix(),
		"server_time": at.Unix(),
	}, nil
}
