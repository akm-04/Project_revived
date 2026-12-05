// Package eventnewsevenlogin holds the generated event 1200 account seven-day
// login catalogue (I11A_EVENTS_WAVE_E1_V1 section 2.3). It depends on the
// standard library only, so the content compiler and the application module
// share one typed row shape. The reward rows are content of the pinned
// revision, never server constants.
package eventnewsevenlogin

import (
	"errors"
	"fmt"
)

const (
	ContractID    = "I11A_EVENTS_WAVE_E1_V1"
	SchemaVersion = 1

	// ActivityID is event 1200 (创号7日登錄): the client activity row sets
	// days=-1 and the details drive the seven reward rows of
	// activity_seven_day.lua.
	ActivityID int64 = 1200

	// DayCount is the activity_seven_day row count the client lists.
	DayCount = 7

	KindItem     = "item"
	KindHero     = "hero"
	KindCurrency = "currency"

	ResourceCrystal = "crystal"
	ResourceMana    = "mana"
)

var ErrUnavailable = errors.New("event newsevenlogin catalogue unavailable")

// RewardLine is one expanded reward of a login day. Item and hero lines carry
// an item id; currency lines carry a resource key.
type RewardLine struct {
	Kind        string `json:"kind"`
	ItemID      int64  `json:"item_id"`
	ResourceKey string `json:"resource_key"`
	Amount      int64  `json:"amount"`
}

// Row is one login day: the source row id, its gift id and expanded lines.
type Row struct {
	Day    int64        `json:"day"`
	GiftID int64        `json:"gift_id"`
	Lines  []RewardLine `json:"lines"`
}

// Catalog is the generated catalogue of the seven login days.
type Catalog struct {
	SchemaVersion int    `json:"schema_version"`
	ContractID    string `json:"contract_id"`
	ActivityID    int64  `json:"activity_id"`
	Rows          []Row  `json:"rows"`
}

var expectedGiftIDs = [DayCount]int64{91199131, 91199132, 91199133, 91199134, 91199135, 91199136, 91199137}

// Validate pins the seven-day login catalogue shape.
func (c Catalog) Validate() error {
	if c.SchemaVersion != SchemaVersion || c.ContractID != ContractID || c.ActivityID != ActivityID || len(c.Rows) != DayCount {
		return fmt.Errorf("%w: catalogue census", ErrUnavailable)
	}
	for index, row := range c.Rows {
		day := int64(index + 1)
		if row.Day != day || row.GiftID != expectedGiftIDs[index] || len(row.Lines) == 0 {
			return fmt.Errorf("%w: day %d census", ErrUnavailable, day)
		}
		if err := row.validate(); err != nil {
			return err
		}
	}
	return nil
}

func (r Row) validate() error {
	var heroes int
	for _, line := range r.Lines {
		if err := line.validate(); err != nil {
			return fmt.Errorf("%w: day %d", err, r.Day)
		}
		if line.Kind == KindHero {
			heroes++
		}
	}
	if (r.Day == 6) != (heroes == 1) {
		return fmt.Errorf("%w: day %d hero census", ErrUnavailable, r.Day)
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
		if l.ItemID != 0 || (l.ResourceKey != ResourceCrystal && l.ResourceKey != ResourceMana) {
			return fmt.Errorf("%w: currency line", ErrUnavailable)
		}
	default:
		return fmt.Errorf("%w: reward kind", ErrUnavailable)
	}
	return nil
}

// RowOf returns one login day row.
func (c Catalog) RowOf(day int64) (Row, bool) {
	for _, row := range c.Rows {
		if row.Day == day {
			return row, true
		}
	}
	return Row{}, false
}
