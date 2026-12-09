// Package rechargeboard applies the event 1058 (pet-day), 1072 (new-server
// daily) and 1073 (new-server cumulative) paid-recharge board rules as pure
// functions (I11A_EVENTS_X33_FAMILIES_V1 section 3). The caller reads the
// commerceprivilege charge ledger and the claim ledger; this package decides
// details, eligibility and periods.
package rechargeboard

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"gxb.local/backend/v2/internal/domain/events"
	"gxb.local/backend/v2/internal/domain/modes"
	"gxb.local/backend/v2/internal/foundation/eventrechargeboard"
)

const (
	// PolicyID is the contract that owns these three boards.
	PolicyID = "I11A_EVENTS_X33_FAMILIES_V1"
	// PolicyVersion is the family rule revision recorded on the grant.
	PolicyVersion = "1"
	// LevelRequirement is the source activity.lua level_req of every board
	// (1058/1072/1073 all carry level_req=10). A fresh claim below it is
	// refused; an exact operation replay still answers its stored result.
	LevelRequirement int64 = 10
	// PermanentPeriod is the one claim-ledger period of a row collected once
	// per occurrence (every 1058 row and every 1073 tier).
	PermanentPeriod = "permanent"
)

var (
	// ErrRefused is a permanent claim refusal.
	ErrRefused = errors.New("event rechargeboard refused")
	// ErrInvalid is a request the board's rows cannot express.
	ErrInvalid = errors.New("event rechargeboard invalid")
	// ErrUnavailable is absent wiring or content.
	ErrUnavailable = errors.New("event rechargeboard unavailable")
)

// Facts are the ledger counters and claim set one read produced.
type Facts struct {
	// ChargeCount is the qualifying paid diamonds the board counts at the
	// decision instant: the current game day for 1058/1072, the whole
	// occurrence for 1073.
	ChargeCount int64
	// Claimed holds every row id already held in the row's period.
	Claimed map[int64]bool
	// DayIndex is the 1-based occurrence day of the decision instant (D3).
	DayIndex int64
	// Level is the player's canonical level.
	Level int64
	// LevelKnown reports whether the player level exists.
	LevelKnown bool
	// ClaimOpen reports whether the occurrence still accepts fresh claims
	// (D5: no post-end grace).
	ClaimOpen bool
}

// Details renders the stock MID 229 details object of one board.
func Details(activity eventrechargeboard.Activity, facts Facts) map[string]any {
	switch activity.ActivityID {
	case eventrechargeboard.PetDayActivityID:
		return map[string]any{
			"charge_count": facts.ChargeCount,
			"award_ids":    rowIDs(activity.Rows),
			"can_award":    canAward(activity, facts),
			"is_awarded":   flags(activity.Rows, facts.Claimed),
		}
	case eventrechargeboard.NewDayChargeActivityID, eventrechargeboard.NewChargeActivityID:
		return map[string]any{
			"charge_count": facts.ChargeCount,
			"is_awards":    flags(activity.Rows, facts.Claimed),
		}
	}
	return map[string]any{}
}

// Eligible reports whether one row can be freshly claimed. The daily boards
// count only the current game day, so the row day must match the occurrence
// day (D3/D4); event 1058 expires each row after its own day.
func Eligible(activityID int64, row eventrechargeboard.Row, facts Facts) error {
	if !facts.ClaimOpen {
		return fmt.Errorf("%w: the activity is not open for claims", ErrRefused)
	}
	if !facts.LevelKnown || facts.Level < LevelRequirement {
		return fmt.Errorf("%w: the player level requirement is not met", ErrRefused)
	}
	if activityID == eventrechargeboard.PetDayActivityID && row.Day != facts.DayIndex {
		return fmt.Errorf("%w: row %d is only collectable on day %d", ErrRefused, row.ID, row.Day)
	}
	if facts.ChargeCount < row.Threshold {
		return fmt.Errorf("%w: %d of %d qualifying diamonds", ErrRefused, facts.ChargeCount, row.Threshold)
	}
	return nil
}

// Period is the claim-ledger period of one row: the current game day for the
// daily board 1072, permanent for the once-only boards 1058 and 1073.
func Period(activityID int64, at time.Time) string {
	if activityID == eventrechargeboard.NewDayChargeActivityID {
		return "day:" + strconv.FormatInt(modes.Day(at), 10)
	}
	return PermanentPeriod
}

// DayIndex is the 1-based game day of at anchored at the occurrence start
// (D3): the day containing StartsAt is day 1.
func DayIndex(occurrenceStart, at time.Time) int64 {
	return modes.Day(at) - modes.Day(occurrenceStart) + 1
}

// ChargeWindow is the half-open ledger window one board counts at at: the
// current game day clipped to the occurrence for 1058/1072, the whole
// occurrence for 1073. The occurrence end bounds the read even inside a claim
// window, and D5 grants no post-end charge.
func ChargeWindow(activityID int64, occurrence events.Occurrence, at time.Time) (time.Time, time.Time) {
	from := occurrence.StartsAt
	to := at
	if occurrence.EndsAt != nil && occurrence.EndsAt.Before(to) {
		to = *occurrence.EndsAt
	}
	if activityID != eventrechargeboard.NewChargeActivityID {
		if dayStart := modes.DayBegins(modes.Day(at)); dayStart.After(from) {
			from = dayStart
		}
	}
	if to.Before(from) {
		to = from
	}
	return from, to
}

// ClaimOpen reports whether the occurrence accepts fresh claims at at. Every
// board refuses after its end; the client's own windows also grey out then.
func ClaimOpen(occurrence events.Occurrence, at time.Time) bool {
	return occurrence.State(at) == events.PhaseRunning
}

// Choice returns the selected 1-based choice of one row.
func Choice(row eventrechargeboard.Row, position int) (eventrechargeboard.Choice, error) {
	if position < 1 || position > len(row.Choices) {
		return eventrechargeboard.Choice{}, fmt.Errorf("%w: sub_award_id %d", ErrInvalid, position)
	}
	return row.Choices[position-1], nil
}

// RewardLines projects one source choice into the shared grant line shape,
// keeping source order and the distinct item/currency/hero ownership meaning.
func RewardLines(choice eventrechargeboard.Choice) []events.RewardLine {
	lines := make([]events.RewardLine, 0, len(choice.Lines))
	for _, line := range choice.Lines {
		switch line.Kind {
		case eventrechargeboard.KindItem:
			lines = append(lines, events.RewardLine{Kind: events.RewardKindItem, ItemID: line.ItemID, Amount: line.Amount})
		case eventrechargeboard.KindCurrency:
			lines = append(lines, events.RewardLine{Kind: events.RewardKindCurrency, ResourceKey: line.ResourceKey, Amount: line.Amount})
		case eventrechargeboard.KindHero:
			lines = append(lines, events.RewardLine{Kind: events.RewardKindHero, ItemID: line.ItemID, Amount: line.Amount})
		}
	}
	return lines
}

func rowIDs(rows []eventrechargeboard.Row) string {
	ids := make([]string, len(rows))
	for index, row := range rows {
		ids[index] = strconv.FormatInt(row.ID, 10)
	}
	return strings.Join(ids, "|")
}

func flags(rows []eventrechargeboard.Row, claimed map[int64]bool) string {
	values := make([]string, len(rows))
	for index, row := range rows {
		values[index] = "0"
		if claimed[row.ID] {
			values[index] = "1"
		}
	}
	return strings.Join(values, "|")
}

func canAward(activity eventrechargeboard.Activity, facts Facts) string {
	values := make([]string, len(activity.Rows))
	for index, row := range activity.Rows {
		values[index] = "0"
		if facts.Claimed[row.ID] {
			continue
		}
		if Eligible(activity.ActivityID, row, facts) == nil {
			values[index] = "1"
		}
	}
	return strings.Join(values, "|")
}
