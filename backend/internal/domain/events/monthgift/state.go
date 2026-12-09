// Package monthgift holds event 1228's pure Monthly Gift rules
// (I11A_EVENTS_WAVE_E2_V1 section 2.4): the five weekly gift rows from
// activity_month_gift.lua, the week bucket the client computes from the
// occurrence start, the backpack item that proves the fund was bought and the
// MID 229 details projection. It reads no clock, transaction or wire type.
package monthgift

import (
	"errors"
	"fmt"
	"time"
)

// ActivityID is the client activity id (activity.lua:4771).
const ActivityID int64 = 1228

// PolicyID is the contract identity the claim receipt records.
const PolicyID = "EVENT_MONTHGIFT_I11A"

// GiftItemID is misc.lua:9406-9407 activity_month_gift_item_id. Owning it means
// the month fund gift bag was bought.
const GiftItemID int64 = 50002106

// WeekSeconds is the client's 604800-second week bucket
// (Activity1228.lua:120-121, Activities.lua:960-962).
const WeekSeconds int64 = 604800

// RowCount is the number of activity_month_gift.lua rows the window renders.
const RowCount int64 = 5

// Row is one activity_month_gift.lua row: the client row id and the gift its
// weekly claim grants.
type Row struct {
	ID     int64
	GiftID int64
}

var rows = []Row{
	{ID: 1, GiftID: 90001768},
	{ID: 2, GiftID: 90001769},
	{ID: 3, GiftID: 90001770},
	{ID: 4, GiftID: 90001771},
	{ID: 5, GiftID: 90001772},
}

// Rows returns a copy of the activity_month_gift.lua rows.
func Rows() []Row {
	return append([]Row(nil), rows...)
}

// RowOf returns the row with the client award id, never a different row.
func RowOf(id int64) (Row, bool) {
	for _, row := range rows {
		if row.ID == id {
			return row, true
		}
	}
	return Row{}, false
}

var (
	// ErrInvalid is a state or argument the rules cannot express.
	ErrInvalid = errors.New("month gift invalid")
	// ErrRefused is one permanent claim refusal.
	ErrRefused = errors.New("month gift refused")
)

// TierAt returns the 1-based weekly tier of at inside an occurrence. It refuses
// an instant outside [startsAt, endsAt] and a week beyond the five gift rows.
func TierAt(at, startsAt time.Time, endsAt *time.Time) (int64, error) {
	if at.IsZero() || startsAt.IsZero() {
		return 0, ErrInvalid
	}
	if at.Before(startsAt) {
		return 0, fmt.Errorf("%w: the activity has not started", ErrRefused)
	}
	if endsAt != nil && at.After(*endsAt) {
		return 0, fmt.Errorf("%w: the activity has ended", ErrRefused)
	}
	tier := int64(at.Sub(startsAt)/(time.Duration(WeekSeconds)*time.Second)) + 1
	if tier < 1 || tier > RowCount {
		return 0, fmt.Errorf("%w: week %d is outside the five gift rows", ErrRefused, tier)
	}
	return tier, nil
}

// CheckClaim refuses a claim the player may not make: an unknown tier, an
// unbought fund or a week the claim ledger already holds.
func CheckClaim(tier int64, ownsItem bool, claimed []int64) error {
	if _, found := RowOf(tier); !found {
		return fmt.Errorf("%w: tier %d does not exist", ErrRefused, tier)
	}
	if !ownsItem {
		return fmt.Errorf("%w: the month gift item is not owned", ErrRefused)
	}
	for _, id := range claimed {
		if id == tier {
			return fmt.Errorf("%w: week %d is already claimed", ErrRefused, tier)
		}
	}
	return nil
}

// Details is the MID 229 object Activity1228.lua reads: the purchase flag and
// the five-slot is_award array the window indexes by zero-based week.
func Details(ownsItem bool, claimed []int64) (map[string]any, error) {
	bought := int64(0)
	if ownsItem {
		bought = 1
	}
	flags := make([]int64, RowCount)
	for _, id := range claimed {
		if id < 1 || id > RowCount {
			return nil, fmt.Errorf("%w: claimed tier %d", ErrInvalid, id)
		}
		flags[id-1] = 1
	}
	return map[string]any{
		"is_buy":   bought,
		"is_award": flags,
	}, nil
}
