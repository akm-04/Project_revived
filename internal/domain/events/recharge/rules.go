// Package recharge applies the event 1102 (Mi Zhu's Treasure Bowl) and 1103
// (Goddess Strategy Path) paid-recharge board rules as pure functions
// (I11A_EVENT_RECHARGE_V1 sections 2-4): the caller reads the ledger counters
// and the claim ledger, this package decides details, eligibility and periods.
package recharge

import (
	"errors"
	"fmt"
	"strconv"
	"time"

	"gxb.local/backend/v2/internal/domain/modes"
	"gxb.local/backend/v2/internal/foundation/eventrecharge"
)

const (
	PolicyID      = eventrecharge.PolicyID
	PolicyVersion = eventrecharge.PolicyVersion
)

var (
	ErrRefused     = errors.New("event recharge refused")
	ErrInvalid     = errors.New("event recharge invalid")
	ErrUnavailable = errors.New("event recharge unavailable")
)

// PermanentPeriod is the one claim-ledger period of a per-occurrence tier
// (event 1102 both tabs, event 1103's total tab).
const PermanentPeriod = "permanent"

// dayPeriodPrefix marks the game-day period of one 1103 daily claim; the day
// number comes from modes.Day (05:00 GMT+8), so the reset is the calendar's.
const dayPeriodPrefix = "day:"

// Facts are the ledger counters and claim sets one read produced.
type Facts struct {
	// PersonalCharge is event 1102's charge_count or 1103's
	// daily_charge_count: the player's own paid diamonds in the read window.
	PersonalCharge int64
	// ServerCharge is event 1102's whole_charge_count: every player's paid
	// diamonds on the logical server in the occurrence.
	ServerCharge int64
	// TotalPoint is event 1103's total_point: the summed daily tier points.
	TotalPoint int64
	// ClaimedPersonal holds the type-1 row ids claimed in the current period
	// (1103: the current game day; 1102: the occurrence).
	ClaimedPersonal map[int64]bool
	// ClaimedWhole holds the type-2 row ids claimed in the occurrence.
	ClaimedWhole map[int64]bool
}

// Details renders the four stock details fields of one board. Every map lists
// every row id of its tab as a string-keyed 0/1 value, because the client
// iterates pairs() and indexes [tostring(id)] (Activity1102.lua:211-226,
// Activity1103.lua:202-223, Activities.lua:784-824).
func Details(activity eventrecharge.Activity, facts Facts) map[string]any {
	if activity.ActivityID == eventrecharge.GoddessActivityID {
		return map[string]any{
			"total_point":        facts.TotalPoint,
			"daily_charge_count": facts.PersonalCharge,
			"daily_awarded":      awardMap(activity.RowsOfType(eventrecharge.TypePersonal), facts.ClaimedPersonal),
			"whole_awarded":      awardMap(activity.RowsOfType(eventrecharge.TypeWhole), facts.ClaimedWhole),
		}
	}
	return map[string]any{
		"charge_count":       facts.PersonalCharge,
		"whole_charge_count": facts.ServerCharge,
		"self_awarded":       awardMap(activity.RowsOfType(eventrecharge.TypePersonal), facts.ClaimedPersonal),
		"whole_awarded":      awardMap(activity.RowsOfType(eventrecharge.TypeWhole), facts.ClaimedWhole),
	}
}

func awardMap(rows []eventrecharge.Row, claimed map[int64]bool) map[string]any {
	out := make(map[string]any, len(rows))
	for _, row := range rows {
		value := int64(0)
		if claimed[row.ID] {
			value = 1
		}
		out[strconv.FormatInt(row.ID, 10)] = value
	}
	return out
}

// Eligible reports whether one board row's stock gate is met. The claim ledger
// owns the once-only rule; this is only the threshold and the 1102 personal
// gate (RR 2.4, 6 q5).
func Eligible(activityID int64, row eventrecharge.Row, facts Facts) error {
	switch activityID {
	case eventrecharge.MizhuActivityID:
		if row.Type == eventrecharge.TypePersonal {
			return requireCharge(facts.PersonalCharge, row.Threshold)
		}
		if facts.PersonalCharge <= 0 {
			return fmt.Errorf("%w: the player has not recharged", ErrRefused)
		}
		return requireCharge(facts.ServerCharge, row.Threshold)
	case eventrecharge.GoddessActivityID:
		if row.Type == eventrecharge.TypePersonal {
			return requireCharge(facts.PersonalCharge, row.Threshold)
		}
		return requireCharge(facts.TotalPoint, row.Threshold)
	}
	return ErrUnavailable
}

func requireCharge(reached, threshold int64) error {
	if reached < threshold {
		return fmt.Errorf("%w: %d of %d", ErrRefused, reached, threshold)
	}
	return nil
}

// Period is the claim-ledger period of one row: the game-day token of a 1103
// daily tier, permanent for every per-occurrence tier.
func Period(activityID, rowType int64, at time.Time) string {
	if activityID == eventrecharge.GoddessActivityID && rowType == eventrecharge.TypePersonal {
		return dayPeriodPrefix + strconv.FormatInt(modes.Day(at), 10)
	}
	return PermanentPeriod
}

// DayRange is one game-day slice of an occurrence window, half-open.
type DayRange struct {
	From time.Time
	To   time.Time
}

// MaxPointDays bounds the daily sums of one 1103 read. The shipped boards run
// two or three days; an operator occurrence longer than this counts only its
// last MaxPointDays game days.
const MaxPointDays = 32

// DayWindows lists the game-day ranges intersecting [from, to), counted back
// from the last day when the window spans more than max days. A window that
// ends exactly on a 05:00 boundary does not include the next day.
func DayWindows(from, to time.Time, max int) ([]DayRange, error) {
	if from.IsZero() || to.IsZero() || max < 1 {
		return nil, ErrUnavailable
	}
	if !to.After(from) {
		return nil, nil
	}
	firstDay := modes.Day(from)
	lastDay := modes.Day(to.Add(-time.Nanosecond))
	if lastDay-firstDay+1 > int64(max) {
		firstDay = lastDay - int64(max) + 1
	}
	out := make([]DayRange, 0, lastDay-firstDay+1)
	for day := firstDay; day <= lastDay; day++ {
		start := modes.DayBegins(day)
		end := modes.DayBegins(day + 1)
		if start.Before(from) {
			start = from
		}
		if end.After(to) {
			end = to
		}
		if end.After(start) {
			out = append(out, DayRange{From: start, To: end})
		}
	}
	return out, nil
}

// PointTotal sums event 1103's daily tier points: each game day adds get_point
// once for every daily tier that day's recharge reached (RR 3.2, 6 q7-8). The
// daily gift claim is a separate tab and does not affect the score.
func PointTotal(activity eventrecharge.Activity, dayCharges []int64) int64 {
	tiers := activity.RowsOfType(eventrecharge.TypePersonal)
	total := int64(0)
	for _, charge := range dayCharges {
		for _, row := range tiers {
			if charge >= row.Threshold {
				total += row.Point
			}
		}
	}
	return total
}

// ClaimWindowOpen reports whether a claim may be written at at. Event 1102
// accepts the occurrence's 24 h claim grace day; event 1103 only while the
// occurrence is RUNNING (its client checkTime has no grace day).
func ClaimWindowOpen(activityID int64, running bool, active bool) bool {
	if activityID == eventrecharge.GoddessActivityID {
		return running
	}
	return active
}
