// Package wavee8a holds the pure login-gift rules of events 1034 (spring login),
// 1043 (children's day peace login) and 1048 (sakura login): the gift rows from
// their client tables and the MID 229 details derived from the shared
// seven-login day state plus the claimed rows in the shared claim ledger. It
// never reads a clock, a transaction or a wire type.
package wavee8a

import (
	"errors"
	"fmt"
	"strings"

	"gxb.local/backend/v2/internal/domain/events/sevenlogin"
)

// Client activity ids the three login-gift windows serve.
const (
	SpringLoginActivityID int64 = 1034
	PeaceLoginActivityID  int64 = 1043
	SakuraLoginActivityID int64 = 1048
)

// ErrInvalid is a claim set or activity the rules cannot express.
var ErrInvalid = errors.New("wavee8a invalid")

// Row is one login-gift table row: the client day id and its gift id.
type Row struct {
	ID     int64
	GiftID int64
}

var rowsByActivity = map[int64][]Row{
	SpringLoginActivityID: {
		{ID: 1, GiftID: 90006001},
		{ID: 2, GiftID: 90006002},
		{ID: 3, GiftID: 90006003},
		{ID: 4, GiftID: 90006004},
		{ID: 5, GiftID: 90006005},
		{ID: 6, GiftID: 90006006},
		{ID: 7, GiftID: 90006007},
	},
	PeaceLoginActivityID: {
		{ID: 1, GiftID: 90006011},
		{ID: 2, GiftID: 90006012},
		{ID: 3, GiftID: 90006013},
	},
	SakuraLoginActivityID: {
		{ID: 1, GiftID: 90006014},
		{ID: 2, GiftID: 90006015},
		{ID: 3, GiftID: 90006016},
		{ID: 4, GiftID: 90006017},
		{ID: 5, GiftID: 90006018},
		{ID: 6, GiftID: 90006019},
		{ID: 7, GiftID: 90006020},
	},
}

// Rows returns a copy of the activity's login-gift rows.
func Rows(activityID int64) []Row {
	return append([]Row(nil), rowsByActivity[activityID]...)
}

// RowOfGift returns the table row that carries the gift id.
func RowOfGift(activityID, giftID int64) (Row, bool) {
	for _, row := range rowsByActivity[activityID] {
		if row.GiftID == giftID {
			return row, true
		}
	}
	return Row{}, false
}

// claimedSet validates the claimed row ids: unique, inside the table and a
// claimedSet validates the claimed row ids and reports how many there are.
// 1034 and 1048 claim the next row in order, so their claims must stay a
// contiguous prefix; 1043 claims the current login day, so its flags may keep
// holes for days whose reward expired (BaseActivity.setBtnGetState state 2).
func claimedSet(rowCount int64, claimed []int64, requirePrefix bool) (map[int64]struct{}, int64, error) {
	set := make(map[int64]struct{}, len(claimed))
	for _, row := range claimed {
		if row < 1 || row > rowCount {
			return nil, 0, fmt.Errorf("%w: claimed row %d", ErrInvalid, row)
		}
		if _, duplicate := set[row]; duplicate {
			return nil, 0, fmt.Errorf("%w: duplicate claimed row %d", ErrInvalid, row)
		}
		set[row] = struct{}{}
	}
	if requirePrefix {
		for row := int64(1); row <= int64(len(set)); row++ {
			if _, present := set[row]; !present {
				return nil, 0, fmt.Errorf("%w: claimed rows are not a prefix", ErrInvalid)
			}
		}
	}
	return set, int64(len(set)), nil
}

// sequentialProgress is 1034/1048's rule: the next row is claimable while the
// counted login days still cover it, and the current day reads as awarded once
// it is claimed or the table is exhausted.
func sequentialProgress(state sevenlogin.State, count, rowCount int64) (canAward, isAwarded int64) {
	if count < state.LoginDays && count < rowCount {
		canAward = 1
	}
	if count > 0 && (count >= state.LoginDays || count >= rowCount) {
		isAwarded = 1
	}
	return canAward, isAwarded
}

// peaceProgress is 1043's rule: only the current login day is claimable and the
// days before it have already expired.
func peaceProgress(state sevenlogin.State, set map[int64]struct{}, rowCount int64) (canAward, isAwarded int64) {
	if state.LoginDays < 1 {
		return 0, 0
	}
	if state.LoginDays > rowCount {
		return 0, 1
	}
	_, claimed := set[state.LoginDays]
	if !claimed {
		return 1, 0
	}
	return 0, 1
}

// NextRow returns the row the activity may claim now.
func NextRow(activityID int64, state sevenlogin.State, claimed []int64) (Row, bool, error) {
	rows := rowsByActivity[activityID]
	if len(rows) == 0 {
		return Row{}, false, fmt.Errorf("%w: activity %d", ErrInvalid, activityID)
	}
	if err := state.Validate(); err != nil {
		return Row{}, false, err
	}
	set, count, err := claimedSet(int64(len(rows)), claimed, activityID != PeaceLoginActivityID)
	if err != nil {
		return Row{}, false, err
	}
	if activityID == PeaceLoginActivityID {
		if state.LoginDays < 1 || state.LoginDays > int64(len(rows)) {
			return Row{}, false, nil
		}
		if _, claimed := set[state.LoginDays]; claimed {
			return Row{}, false, nil
		}
		return rows[state.LoginDays-1], true, nil
	}
	if count >= state.LoginDays || count >= int64(len(rows)) {
		return Row{}, false, nil
	}
	return rows[count], true, nil
}

// Details is the MID 229 object the activity's client window reads.
func Details(activityID int64, state sevenlogin.State, claimed []int64) (map[string]any, error) {
	rows := rowsByActivity[activityID]
	if len(rows) == 0 {
		return nil, fmt.Errorf("%w: activity %d", ErrInvalid, activityID)
	}
	if err := state.Validate(); err != nil {
		return nil, err
	}
	set, count, err := claimedSet(int64(len(rows)), claimed, activityID != PeaceLoginActivityID)
	if err != nil {
		return nil, err
	}
	rowCount := int64(len(rows))
	canAward, isAwarded := sequentialProgress(state, count, rowCount)
	if activityID == PeaceLoginActivityID {
		canAward, isAwarded = peaceProgress(state, set, rowCount)
	}
	switch activityID {
	case SpringLoginActivityID:
		// Activity1034.lua:275-287 reads award_count then increments it, and
		// :340/:349 read is_awarded and award_count for the status and day.
		return map[string]any{
			"award_count": count,
			"can_award":   canAward,
			"is_awarded":  isAwarded,
		}, nil
	case PeaceLoginActivityID:
		// Activity1043.lua:115-121 reads day_count, can_award and is_awarded;
		// :155-162 reads and updates the is_awards pipe flags.
		return map[string]any{
			"day_count":  state.LoginDays,
			"can_award":  canAward,
			"is_awarded": isAwarded,
			"is_awards":  pipeFlags(rows, set),
		}, nil
	case SakuraLoginActivityID:
		// Activity1048.lua:26-27,100,122-128 reads day_count, award_count and
		// the is_awards pipe flags; :148-160 reads can_award/is_awarded.
		return map[string]any{
			"day_count":   state.LoginDays,
			"award_count": count,
			"can_award":   canAward,
			"is_awarded":  isAwarded,
			"is_awards":   pipeFlags(rows, set),
		}, nil
	default:
		return nil, fmt.Errorf("%w: activity %d", ErrInvalid, activityID)
	}
}

func pipeFlags(rows []Row, set map[int64]struct{}) string {
	flags := make([]string, len(rows))
	for index, row := range rows {
		flags[index] = "0"
		if _, present := set[row.ID]; present {
			flags[index] = "1"
		}
	}
	return strings.Join(flags, "|")
}
