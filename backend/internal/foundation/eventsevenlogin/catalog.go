// Package eventsevenlogin holds the generated seven-day login catalogue of
// event 1003 (I11A_EVENT_SEVENLOGIN_V1). It depends on the standard library
// only, so the content compiler and the content store share one typed row
// shape without importing domain or application packages.
package eventsevenlogin

import (
	"errors"
	"fmt"
)

const (
	ContractID    = "I11A_EVENT_SEVENLOGIN_V1"
	SchemaVersion = 1

	// ActivityID is event 1003 (New Server Seven-Day Login); the client
	// activity row sets days=-1 (permanent) and the details drive the seven
	// reward rows of activity_week.lua.
	ActivityID int64 = 1003

	// DayCount is the activity_week row count the client lists.
	DayCount = 7

	KindItem     = "item"
	KindHero     = "hero"
	KindCurrency = "currency"

	ResourceCrystal = "crystal"
)

var ErrUnavailable = errors.New("event sevenlogin catalogue unavailable")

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

var expectedGiftIDs = [DayCount]int64{90001005, 90001006, 90001007, 90001008, 90001009, 90001010, 90001011}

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
	var crystals, heroes int
	for _, line := range r.Lines {
		if err := line.validate(); err != nil {
			return fmt.Errorf("%w: day %d", err, r.Day)
		}
		if line.Kind == KindHero {
			heroes++
		}
		if line.Kind == KindCurrency && line.ResourceKey == ResourceCrystal {
			crystals++
			if line.Amount != 88 {
				return fmt.Errorf("%w: day %d crystal amount", ErrUnavailable, r.Day)
			}
		}
	}
	if r.Day == 1 && crystals != 0 {
		return fmt.Errorf("%w: day 1 grants crystal", ErrUnavailable)
	}
	if r.Day > 1 && crystals != 1 {
		return fmt.Errorf("%w: day %d crystal census", ErrUnavailable, r.Day)
	}
	if (r.Day == 3) != (heroes == 1) {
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
		if l.ItemID != 0 || l.ResourceKey != ResourceCrystal {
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
