// Package eventrecharge holds the generated recharge-board catalogue of events
// 1102 and 1103 (I11A_EVENT_RECHARGE_V1 section 2). It depends on the standard
// library only, so the content compiler and the pure event rules share one
// typed row shape. Thresholds and rewards are content: the 1.164.0 client
// ships different numbers for the same rows.
package eventrecharge

import (
	"errors"
	"fmt"
)

const (
	ContractID    = "I11A_EVENT_RECHARGE_V1"
	PolicyID      = "I11A_EVENT_RECHARGE_POLICY_V1"
	PolicyVersion = 1

	// MizhuActivityID is event 1102 (Mi Zhu's Treasure Bowl); the client row
	// activity.lua:2124-2144 sets all_server=1 and days=2.
	MizhuActivityID   = 1102
	MizhuDefaultDays  = 2
	MizhuRows         = 13
	MizhuPersonalRows = 7
	MizhuWholeRows    = 6

	// GoddessActivityID is event 1103 (Goddess Strategy Path); the client row
	// activity.lua:2145-2165 sets all_server=0 and days=3.
	GoddessActivityID   = 1103
	GoddessDefaultDays  = 3
	GoddessRows         = 14
	GoddessPersonalRows = 5
	GoddessWholeRows    = 9

	// TypePersonal is the first tab of both tables: the player's own recharge
	// tiers (1102 self) or the daily recharge tiers (1103 single day).
	TypePersonal = 1
	// TypeWhole is the second tab: 1102's logical-server recharge tiers and
	// 1103's total-score tiers.
	TypeWhole = 2

	// MaxThreshold is the int64-safe bound a claim threshold may take.
	MaxThreshold = 1 << 62
)

var ErrUnavailable = errors.New("event recharge catalogue unavailable")

// Item is one expanded gift line of a board row.
type Item struct {
	ItemID  int64 `json:"item_id"`
	ItemNum int64 `json:"item_num"`
}

// Row is one row of activity_mizhu_treasure or activity_goddess_strategy with
// its single gift expanded: the threshold is the recharge column (diamonds for
// the first tab, diamonds or points for the second), Point is get_point.
type Row struct {
	ID        int64  `json:"id"`
	Type      int64  `json:"type"`
	Threshold int64  `json:"threshold"`
	Point     int64  `json:"point"`
	GiftID    int64  `json:"gift_id"`
	Items     []Item `json:"items"`
}

// Activity is one board: its client id, its activity.lua days and its rows.
type Activity struct {
	ActivityID  int64 `json:"activity_id"`
	DefaultDays int64 `json:"default_days"`
	Rows        []Row `json:"rows"`
}

// Catalog is the generated catalogue of both boards.
type Catalog struct {
	SchemaVersion int        `json:"schema_version"`
	ContractID    string     `json:"contract_id"`
	Activities    []Activity `json:"activities"`
}

func (c Catalog) Validate() error {
	if c.SchemaVersion != 1 || c.ContractID != ContractID || len(c.Activities) != 2 {
		return ErrUnavailable
	}
	for index, activity := range c.Activities {
		expected := int64(MizhuActivityID)
		if index == 1 {
			expected = GoddessActivityID
		}
		if activity.ActivityID != expected {
			return fmt.Errorf("%w: activity order", ErrUnavailable)
		}
		if err := activity.validate(); err != nil {
			return err
		}
	}
	return nil
}

func (a Activity) validate() error {
	days, rows, personal, whole := int64(MizhuDefaultDays), int(MizhuRows), MizhuPersonalRows, MizhuWholeRows
	if a.ActivityID == GoddessActivityID {
		days, rows, personal, whole = GoddessDefaultDays, GoddessRows, GoddessPersonalRows, GoddessWholeRows
	}
	if a.DefaultDays != days || len(a.Rows) != rows {
		return fmt.Errorf("%w: activity %d census", ErrUnavailable, a.ActivityID)
	}
	lastID, personalRows, wholeRows := int64(0), 0, 0
	lastThreshold := map[int64]int64{TypePersonal: 0, TypeWhole: 0}
	for _, row := range a.Rows {
		if row.ID <= lastID {
			return fmt.Errorf("%w: activity %d row order", ErrUnavailable, a.ActivityID)
		}
		lastID = row.ID
		if err := row.validate(a.ActivityID); err != nil {
			return err
		}
		if row.Threshold <= lastThreshold[row.Type] {
			return fmt.Errorf("%w: activity %d threshold order", ErrUnavailable, a.ActivityID)
		}
		lastThreshold[row.Type] = row.Threshold
		if row.Type == TypePersonal {
			personalRows++
		} else {
			wholeRows++
		}
	}
	if personalRows != personal || wholeRows != whole {
		return fmt.Errorf("%w: activity %d type census", ErrUnavailable, a.ActivityID)
	}
	return nil
}

func (r Row) validate(activityID int64) error {
	if r.ID <= 0 || (r.Type != TypePersonal && r.Type != TypeWhole) || r.Threshold <= 0 || r.Threshold > MaxThreshold || r.Point < 0 || r.GiftID <= 0 || len(r.Items) == 0 {
		return fmt.Errorf("%w: activity %d row %d", ErrUnavailable, activityID, r.ID)
	}
	if activityID == MizhuActivityID && r.Point != 0 {
		return fmt.Errorf("%w: activity %d row %d carries a score", ErrUnavailable, activityID, r.ID)
	}
	personalWithoutPoint := r.Type == TypePersonal && r.Point <= 0
	wholeWithPoint := r.Type == TypeWhole && r.Point != 0
	if activityID == GoddessActivityID && (personalWithoutPoint || wholeWithPoint) {
		return fmt.Errorf("%w: activity %d row %d score column", ErrUnavailable, activityID, r.ID)
	}
	for _, item := range r.Items {
		if item.ItemID <= 0 || item.ItemNum <= 0 {
			return fmt.Errorf("%w: activity %d row %d item line", ErrUnavailable, activityID, r.ID)
		}
	}
	return nil
}

// Board returns one activity's rows.
func (c Catalog) Board(activityID int64) (Activity, bool) {
	for _, activity := range c.Activities {
		if activity.ActivityID == activityID {
			return activity, true
		}
	}
	return Activity{}, false
}

// RowOf returns one row id of the board.
func (a Activity) RowOf(rowID int64) (Row, bool) {
	for _, row := range a.Rows {
		if row.ID == rowID {
			return row, true
		}
	}
	return Row{}, false
}

// RowsOfType lists the rows of one tab in threshold order.
func (a Activity) RowsOfType(rowType int64) []Row {
	out := make([]Row, 0, len(a.Rows))
	for _, row := range a.Rows {
		if row.Type == rowType {
			out = append(out, row)
		}
	}
	return out
}
