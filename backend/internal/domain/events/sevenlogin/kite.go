package sevenlogin

import (
	"fmt"
	"strconv"
	"strings"
)

// KiteActivityID is the client activity id of the seven-day kite login event
// (activity.lua:1054, activity_kite_login.lua).
const KiteActivityID int64 = 1054

// KiteRow is one activity_kite_login.lua row: the client row id and its gift.
type KiteRow struct {
	ID     int64
	GiftID int64
}

var kiteRows = []KiteRow{
	{ID: 1, GiftID: 90006021},
	{ID: 2, GiftID: 90006022},
	{ID: 3, GiftID: 90006023},
	{ID: 4, GiftID: 90006024},
	{ID: 5, GiftID: 90006025},
	{ID: 6, GiftID: 90006026},
	{ID: 7, GiftID: 90006027},
}

// KiteRows returns a copy of the activity_kite_login.lua rows.
func KiteRows() []KiteRow { return append([]KiteRow(nil), kiteRows...) }

// KiteRowOf returns the row with the client award id, never a different row.
func KiteRowOf(id int64) (KiteRow, bool) {
	for _, row := range kiteRows {
		if row.ID == id {
			return row, true
		}
	}
	return KiteRow{}, false
}

// KiteDetails is the MID 229 object Activity1054.lua reads: the claimed count,
// the current-day state and the seven-slot is_awards pipe string. The login-day
// state and claim prefix rules are the shared seven-login ones because both
// events count distinct 05:00 GMT+8 login days in the same state table.
func KiteDetails(state State, claimed []int64) (map[string]any, error) {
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
		"award_count": count,
		"can_award":   canAward,
		"is_awarded":  isAwarded,
		"is_awards":   strings.Join(flags, "|"),
	}, nil
}

// KiteClaimRow returns the first unclaimed row while the stored login count
// still covers it, mirroring NextDay for the kite gift table.
func KiteClaimRow(state State, claimed []int64) (int64, bool, error) {
	row, claimable, err := NextDay(state, claimed)
	if err != nil || !claimable {
		return 0, false, err
	}
	if _, found := KiteRowOf(row); !found {
		return 0, false, fmt.Errorf("%w: kite row %s", ErrInvalid, strconv.FormatInt(row, 10))
	}
	return row, true, nil
}
