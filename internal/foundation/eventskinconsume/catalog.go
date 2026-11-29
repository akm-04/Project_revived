// Package eventskinconsume holds the generated event 1149 skin-consume
// catalogue (I11A_EVENT_SKINCONSUME_V1 section 3). It depends on the standard
// library only, so the content compiler and the pure event rules share one
// typed row shape. Prices, exclusions, VIP gates and gift lines are content of
// the pinned revision, never server constants.
package eventskinconsume

import (
	"errors"
	"fmt"
)

const (
	ContractID    = "I11A_EVENT_SKINCONSUME_V1"
	PolicyID      = "I11A_EVENT_SKINCONSUME_POLICY_V1"
	PolicyVersion = 1

	// ActivityID is event 1149 (activity.lua row 1149: the skin-combination
	// consume activity, all_server=1, days=3).
	ActivityID  = 1149
	DefaultDays = 3
	// Rows is the activity_skin_consume_set census; the client indexes the
	// award_str cells by these ids (Activity1149.lua:5-9,52-63).
	Rows = 3
	// MaxConsume is the int64-safe bound a price may take.
	MaxConsume = 1 << 62
)

var ErrUnavailable = errors.New("event skin-consume catalogue unavailable")

// Item is one expanded gift line of a purchase row.
type Item struct {
	ItemID  int64 `json:"item_id"`
	ItemNum int64 `json:"item_num"`
}

// Row is one activity_skin_consume_set row with its gift expanded: Consume is
// the crystal price, Exclude the row ids a purchase blocks, VIPLimit the
// minimum VIP level and GiftID the client gift row.
type Row struct {
	ID       int64   `json:"id"`
	Name     string  `json:"name"`
	Consume  int64   `json:"consume"`
	Exclude  []int64 `json:"exclude"`
	GiftID   int64   `json:"gift_id"`
	VIPLimit int64   `json:"vip_limit"`
	Items    []Item  `json:"items"`
}

// Catalog is the generated event 1149 catalogue.
type Catalog struct {
	SchemaVersion int    `json:"schema_version"`
	ContractID    string `json:"contract_id"`
	ActivityID    int64  `json:"activity_id"`
	DefaultDays   int64  `json:"default_days"`
	Rows          []Row  `json:"rows"`
}

func (c Catalog) Validate() error {
	if c.SchemaVersion != 1 || c.ContractID != ContractID || c.ActivityID != ActivityID || c.DefaultDays != DefaultDays || len(c.Rows) != Rows {
		return ErrUnavailable
	}
	for index, row := range c.Rows {
		expected := int64(index + 1)
		if row.ID != expected {
			return fmt.Errorf("%w: row order at %d", ErrUnavailable, row.ID)
		}
		if err := row.validate(); err != nil {
			return err
		}
	}
	return nil
}

func (r Row) validate() error {
	if r.ID <= 0 || r.Name == "" || r.Consume <= 0 || r.Consume > MaxConsume || r.GiftID <= 0 || r.VIPLimit < 0 {
		return fmt.Errorf("%w: row %d", ErrUnavailable, r.ID)
	}
	seenExclude := make(map[int64]struct{}, len(r.Exclude))
	for _, excluded := range r.Exclude {
		if excluded <= 0 || excluded > Rows || excluded == r.ID {
			return fmt.Errorf("%w: row %d exclude %d", ErrUnavailable, r.ID, excluded)
		}
		if _, duplicate := seenExclude[excluded]; duplicate {
			return fmt.Errorf("%w: row %d duplicate exclude %d", ErrUnavailable, r.ID, excluded)
		}
		seenExclude[excluded] = struct{}{}
	}
	if len(r.Items) == 0 {
		return fmt.Errorf("%w: row %d has no gift line", ErrUnavailable, r.ID)
	}
	for _, item := range r.Items {
		if item.ItemID <= 0 || item.ItemNum <= 0 {
			return fmt.Errorf("%w: row %d gift line", ErrUnavailable, r.ID)
		}
	}
	return nil
}

// RowOf returns one purchase row by its client id.
func (c Catalog) RowOf(rowID int64) (Row, bool) {
	for _, row := range c.Rows {
		if row.ID == rowID {
			return row, true
		}
	}
	return Row{}, false
}
