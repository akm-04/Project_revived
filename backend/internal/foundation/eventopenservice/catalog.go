// Package eventopenservice holds the generated event 1042 Launch Carnival
// catalogue (I11A_EVENTS_WAVE_E1_V1 section 2.4). It depends on the standard
// library only, so the content compiler and the content store share one typed
// row shape without importing domain or application packages.
package eventopenservice

import (
	"errors"
	"fmt"
)

const (
	ContractID    = "I11A_EVENTS_WAVE_E1_V1"
	SchemaVersion = 1

	// ActivityID is event 1042 Launch Carnival (Open Service). The client
	// activity row sets days=-1 and level_req=1.
	ActivityID int64 = 1042

	// DayCount is the seven reward tabs; TypeCount is the fifteen mission
	// types of activity_openserver.lua.
	DayCount    = 7
	TypeCount   = 15
	RowCount    = 105
	RowsPerDay  = 15
	RowsPerType = 7

	KindItem     = "item"
	KindHero     = "hero"
	KindCurrency = "currency"
)

var ErrUnavailable = errors.New("event openservice catalogue unavailable")

// RewardLine is one expanded reward of a task. Item and hero lines carry an
// item id; currency lines carry a resource key.
type RewardLine struct {
	Kind        string `json:"kind"`
	ItemID      int64  `json:"item_id"`
	ResourceKey string `json:"resource_key"`
	Amount      int64  `json:"amount"`
}

// Row is one client task: its encoded id, mission type, condition, reward day
// and expanded gift lines.
type Row struct {
	ID        int64        `json:"id"`
	Type      int64        `json:"type"`
	Condition int64        `json:"condition"`
	Day       int64        `json:"day"`
	StartDay  int64        `json:"start_day"`
	EndDay    int64        `json:"end_day"`
	GiftID    int64        `json:"gift_id"`
	Lines     []RewardLine `json:"lines"`
}

// Catalog is the generated catalogue of the 105 Open Service tasks.
type Catalog struct {
	SchemaVersion int    `json:"schema_version"`
	ContractID    string `json:"contract_id"`
	ActivityID    int64  `json:"activity_id"`
	Rows          []Row  `json:"rows"`
}

// placement is where one mission type lives in the client's id scheme: a
// label is the second id digit group and a day of zero spans all seven days.
type placement struct {
	day   int64
	label int64
}

// typePlacement pins the shipped 1.631 activity_openserver layout. Type 1 is
// the per-day cumulative-recharge row (label 1, one row each day); every other
// type is a seven-step ladder on one day and label.
var typePlacement = [TypeCount + 1]placement{
	1: {0, 1},
	2: {1, 2}, 3: {1, 3},
	4: {2, 2}, 5: {2, 3},
	6: {3, 2}, 7: {3, 3},
	15: {4, 2}, 8: {4, 3},
	9: {5, 2}, 10: {5, 3},
	11: {6, 2}, 12: {6, 3},
	13: {7, 2}, 14: {7, 3},
}

func (c Catalog) Validate() error {
	if c.SchemaVersion != SchemaVersion || c.ContractID != ContractID || c.ActivityID != ActivityID || len(c.Rows) != RowCount {
		return fmt.Errorf("%w: catalogue census", ErrUnavailable)
	}
	types := make(map[int64]int, TypeCount)
	days := make(map[int64]int, DayCount)
	ids := make(map[int64]struct{}, RowCount)
	for _, row := range c.Rows {
		if err := row.validate(); err != nil {
			return err
		}
		if _, duplicate := ids[row.ID]; duplicate {
			return fmt.Errorf("%w: duplicate task %d", ErrUnavailable, row.ID)
		}
		ids[row.ID] = struct{}{}
		types[row.Type]++
		days[row.Day]++
	}
	if len(types) != TypeCount || len(days) != DayCount {
		return fmt.Errorf("%w: type or day census", ErrUnavailable)
	}
	for kind := int64(1); kind <= TypeCount; kind++ {
		if types[kind] != RowsPerType {
			return fmt.Errorf("%w: type %d census", ErrUnavailable, kind)
		}
	}
	for day := int64(1); day <= DayCount; day++ {
		if days[day] != RowsPerDay {
			return fmt.Errorf("%w: day %d census", ErrUnavailable, day)
		}
	}
	return nil
}

func (r Row) validate() error {
	if r.ID <= 0 || r.Type < 1 || r.Type > TypeCount || r.Condition <= 0 || r.GiftID <= 0 {
		return fmt.Errorf("%w: task %d fields", ErrUnavailable, r.ID)
	}
	if r.Day != r.ID/1000 || r.Day < 1 || r.Day > DayCount {
		return fmt.Errorf("%w: task %d day", ErrUnavailable, r.ID)
	}
	if r.StartDay < 1 || r.EndDay < r.StartDay || r.EndDay > DayCount {
		return fmt.Errorf("%w: task %d window", ErrUnavailable, r.ID)
	}
	place := typePlacement[r.Type]
	if place.day != 0 && place.day != r.Day {
		return fmt.Errorf("%w: task %d type %d day", ErrUnavailable, r.ID, r.Type)
	}
	if label := (r.ID % 1000) / 100; label != place.label {
		return fmt.Errorf("%w: task %d label", ErrUnavailable, r.ID)
	}
	sequence := r.ID % 100
	if r.Type == 1 {
		if sequence != 1 {
			return fmt.Errorf("%w: task %d sequence", ErrUnavailable, r.ID)
		}
	} else if sequence < 1 || sequence > RowsPerType {
		return fmt.Errorf("%w: task %d sequence", ErrUnavailable, r.ID)
	}
	if len(r.Lines) == 0 {
		return fmt.Errorf("%w: task %d has no reward", ErrUnavailable, r.ID)
	}
	for _, line := range r.Lines {
		if err := line.validate(); err != nil {
			return fmt.Errorf("%w: task %d", err, r.ID)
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
		if l.ItemID != 0 || l.ResourceKey == "" {
			return fmt.Errorf("%w: currency line", ErrUnavailable)
		}
	default:
		return fmt.Errorf("%w: reward kind", ErrUnavailable)
	}
	return nil
}

// RowOf returns one task row.
func (c Catalog) RowOf(id int64) (Row, bool) {
	for _, row := range c.Rows {
		if row.ID == id {
			return row, true
		}
	}
	return Row{}, false
}

// TypeRows returns every task of one mission type in id order.
func (c Catalog) TypeRows(kind int64) []Row {
	out := make([]Row, 0, RowsPerType)
	for _, row := range c.Rows {
		if row.Type == kind {
			out = append(out, row)
		}
	}
	return out
}
