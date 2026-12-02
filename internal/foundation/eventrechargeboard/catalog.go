// Package eventrechargeboard holds the generated recharge-board catalogue of
// events 1058, 1072 and 1073 (I11A_RECHARGEBOARD_CONTENT_V1 B1). It depends on
// the standard library only, so the content compiler and the content store
// share one typed row shape without importing domain or application packages.
//
// Choice means the position in the source gift vector, not a gift identity:
// 1058 rows 1 and 8 repeat the same ten gift ids on purpose.
package eventrechargeboard

import (
	"errors"
	"fmt"
)

const (
	ContractID    = "I11A_RECHARGEBOARD_CONTENT_V1"
	SchemaVersion = 1

	// PetDayActivityID is event 1058 (pet-day paid-charge board); the client
	// activity row sets days=3 and the table keeps sparse row id 8 on day 3.
	PetDayActivityID  = 1058
	PetDayDefaultDays = 3

	// NewDayChargeActivityID is event 1072 (current-day charge board); the
	// client activity row sets days=7 and the table has no day column.
	NewDayChargeActivityID  = 1072
	NewDayChargeDefaultDays = 7

	// NewChargeActivityID is event 1073 (cumulative charge board); the client
	// activity row sets days=7 and the table has no day column.
	NewChargeActivityID  = 1073
	NewChargeDefaultDays = 7

	KindItem     = "item"
	KindHero     = "hero"
	KindCurrency = "currency"

	ResourceMana    = "mana"
	ResourceCrystal = "crystal"
)

var ErrUnavailable = errors.New("event rechargeboard catalogue unavailable")

// RewardLine is one expanded reward of a choice. Item and hero lines carry an
// item id; currency lines carry a resource key. The unused field stays zero.
type RewardLine struct {
	Kind        string `json:"kind"`
	ItemID      int64  `json:"item_id"`
	ResourceKey string `json:"resource_key"`
	Amount      int64  `json:"amount"`
}

// Choice is one source gift vector position with its expanded reward lines.
type Choice struct {
	GiftID int64        `json:"gift_id"`
	Lines  []RewardLine `json:"lines"`
}

// Row is one table row: the sparse source id, the source day (zero when the
// table has no day column), the charge threshold and the ordered choices.
type Row struct {
	ID        int64    `json:"id"`
	Day       int64    `json:"day"`
	Threshold int64    `json:"threshold"`
	Choices   []Choice `json:"choices"`
}

// Activity is one board: its client id, activity.lua days and its rows.
type Activity struct {
	ActivityID  int64 `json:"activity_id"`
	DefaultDays int64 `json:"default_days"`
	Rows        []Row `json:"rows"`
}

// Catalog is the generated catalogue of the three boards.
type Catalog struct {
	SchemaVersion int        `json:"schema_version"`
	ContractID    string     `json:"contract_id"`
	Activities    []Activity `json:"activities"`
}

type rowSpec struct {
	id        int64
	day       int64
	threshold int64
	arity     int
}

type activitySpec struct {
	id   int64
	days int64
	rows []rowSpec
}

// expected pins the source census of B1: 19 rows and 73 ordered choices.
// Day zero is the absent source day column, not a gameplay reset decision.
var expected = []activitySpec{
	{PetDayActivityID, PetDayDefaultDays, []rowSpec{
		{1, 1, 300, 10},
		{2, 2, 980, 1},
		{8, 3, 300, 10},
	}},
	{NewDayChargeActivityID, NewDayChargeDefaultDays, []rowSpec{
		{1, 0, 100, 1},
		{2, 0, 300, 1},
		{3, 0, 500, 10},
		{4, 0, 1000, 10},
		{5, 0, 1500, 10},
		{6, 0, 2000, 1},
	}},
	{NewChargeActivityID, NewChargeDefaultDays, []rowSpec{
		{1, 0, 300, 10},
		{2, 0, 980, 1},
		{3, 0, 1500, 1},
		{4, 0, 2190, 1},
		{5, 0, 3690, 1},
		{6, 0, 6480, 1},
		{7, 0, 9480, 1},
		{8, 0, 11800, 1},
		{9, 0, 12800, 1},
		{10, 0, 13800, 1},
	}},
}

func (c Catalog) Validate() error {
	if c.SchemaVersion != SchemaVersion || c.ContractID != ContractID || len(c.Activities) != len(expected) {
		return ErrUnavailable
	}
	for index, activity := range c.Activities {
		if err := activity.validate(expected[index]); err != nil {
			return err
		}
	}
	return nil
}

func (a Activity) validate(spec activitySpec) error {
	if a.ActivityID != spec.id || a.DefaultDays != spec.days || len(a.Rows) != len(spec.rows) {
		return fmt.Errorf("%w: activity %d census", ErrUnavailable, spec.id)
	}
	for index, row := range a.Rows {
		want := spec.rows[index]
		if row.ID != want.id || row.Day != want.day || row.Threshold != want.threshold || len(row.Choices) != want.arity {
			return fmt.Errorf("%w: activity %d row %d census", ErrUnavailable, spec.id, want.id)
		}
		if err := row.validate(spec.id); err != nil {
			return err
		}
	}
	return nil
}

func (r Row) validate(activityID int64) error {
	if r.ID <= 0 || r.Day < 0 || r.Threshold <= 0 {
		return fmt.Errorf("%w: activity %d row %d fields", ErrUnavailable, activityID, r.ID)
	}
	for _, choice := range r.Choices {
		if choice.GiftID <= 0 || len(choice.Lines) == 0 {
			return fmt.Errorf("%w: activity %d row %d choice", ErrUnavailable, activityID, r.ID)
		}
		for _, line := range choice.Lines {
			if err := line.validate(); err != nil {
				return fmt.Errorf("%w: activity %d row %d gift %d", err, activityID, r.ID, choice.GiftID)
			}
		}
	}
	return nil
}

func (l RewardLine) validate() error {
	if l.Amount <= 0 {
		return fmt.Errorf("%w: reward amount", ErrUnavailable)
	}
	switch l.Kind {
	case KindItem:
		if l.ItemID <= 0 || l.ResourceKey != "" {
			return fmt.Errorf("%w: item line", ErrUnavailable)
		}
	case KindHero:
		if l.ItemID <= 0 || l.ResourceKey != "" || l.Amount != 1 {
			return fmt.Errorf("%w: hero line", ErrUnavailable)
		}
	case KindCurrency:
		if l.ItemID != 0 || (l.ResourceKey != ResourceMana && l.ResourceKey != ResourceCrystal) {
			return fmt.Errorf("%w: currency line", ErrUnavailable)
		}
	default:
		return fmt.Errorf("%w: reward kind", ErrUnavailable)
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
