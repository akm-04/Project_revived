// Package eventpetgift holds the generated event 1057 pet-gift catalogue
// (I11A_EVENTS_X33_FAMILIES_V1 section 4). It depends on the standard library
// only, so the content compiler and the pure event rules share one typed row
// shape. Prices, VIP gates, purchase limits, fixed gifts and drop groups are
// content of the pinned revision, never server constants.
package eventpetgift

import (
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"strconv"
)

const (
	ContractID    = "I11A_EVENTS_X33_FAMILIES_V1"
	PolicyID      = "I11A_EVENT_PETGIFT_POLICY_V1"
	PolicyVersion = 1

	// ActivityID is event 1057 (activity.lua row 1057: the pet gift shop,
	// all_server=0, days=7, cut-off 7).
	ActivityID      = 1057
	DefaultDays     = 7
	Rows            = 18
	RateTotal       = 10000
	GroupPetEssence = 9999122
	GroupPetGear    = 9999128
)

var ErrUnavailable = errors.New("event petgift catalogue unavailable")

// Item is one fixed gift line.
type Item struct {
	ItemID  int64 `json:"item_id"`
	ItemNum int64 `json:"item_num"`
}

// Drop is one weighted entry of a drop group. Rate is out of RateTotal.
type Drop struct {
	ItemID  int64 `json:"item_id"`
	ItemNum int64 `json:"item_num"`
	Rate    int64 `json:"rate"`
}

// DropGroup is one source dropbox_id with its entries in source order.
type DropGroup struct {
	GroupID int64  `json:"group_id"`
	Entries []Drop `json:"entries"`
}

// RateSum is the group's total weight; every validated group sums to RateTotal.
func (g DropGroup) RateSum() int64 {
	total := int64(0)
	for _, entry := range g.Entries {
		total += entry.Rate
	}
	return total
}

// Row is one activity_petgift row with its gift expanded: DiscountPrice is the
// crystal price, Limit -1 means unlimited, DropGroupID zero means no roll.
type Row struct {
	ID            int64  `json:"id"`
	GiftID        int64  `json:"gift_id"`
	DiscountPrice int64  `json:"discount_price"`
	VIPReq        int64  `json:"vip_req"`
	Limit         int64  `json:"limit"`
	Items         []Item `json:"items,omitempty"`
	Mana          int64  `json:"mana,omitempty"`
	DropGroupID   int64  `json:"drop_group_id,omitempty"`
}

// Catalog is the generated event 1057 catalogue.
type Catalog struct {
	SchemaVersion int         `json:"schema_version"`
	ContractID    string      `json:"contract_id"`
	ActivityID    int64       `json:"activity_id"`
	DefaultDays   int64       `json:"default_days"`
	Rows          []Row       `json:"rows"`
	DropGroups    []DropGroup `json:"drop_groups"`
}

func (c Catalog) Validate() error {
	if c.SchemaVersion != 1 || c.ContractID != ContractID || c.ActivityID != ActivityID || c.DefaultDays != DefaultDays || len(c.Rows) != Rows {
		return ErrUnavailable
	}
	for index, row := range c.Rows {
		if row.ID != int64(index+1) {
			return fmt.Errorf("%w: row order at %d", ErrUnavailable, row.ID)
		}
		if err := row.validate(); err != nil {
			return err
		}
	}
	if err := c.validateGroups(); err != nil {
		return err
	}
	for index, row := range c.Rows {
		if index < 2 {
			continue
		}
		if row.DropGroupID != 0 {
			return fmt.Errorf("%w: row %d has an unexpected drop group", ErrUnavailable, row.ID)
		}
	}
	if c.Rows[0].DropGroupID != GroupPetEssence || c.Rows[1].DropGroupID != GroupPetGear {
		return fmt.Errorf("%w: rows 1 and 2 drop groups", ErrUnavailable)
	}
	return nil
}

func (r Row) validate() error {
	if r.ID <= 0 || r.GiftID <= 0 || r.DiscountPrice <= 0 || r.VIPReq < 0 || r.Limit == 0 || r.Limit < -1 {
		return fmt.Errorf("%w: row %d fields", ErrUnavailable, r.ID)
	}
	for _, item := range r.Items {
		if item.ItemID <= 0 || item.ItemNum <= 0 {
			return fmt.Errorf("%w: row %d item", ErrUnavailable, r.ID)
		}
	}
	if len(r.Items) == 0 && r.Mana <= 0 {
		return fmt.Errorf("%w: row %d has no fixed reward", ErrUnavailable, r.ID)
	}
	if r.DropGroupID < 0 {
		return fmt.Errorf("%w: row %d drop group", ErrUnavailable, r.ID)
	}
	return nil
}

func (c Catalog) validateGroups() error {
	seen := make(map[int64]struct{}, len(c.DropGroups))
	for _, group := range c.DropGroups {
		if group.GroupID <= 0 {
			return fmt.Errorf("%w: drop group id", ErrUnavailable)
		}
		if _, duplicate := seen[group.GroupID]; duplicate {
			return fmt.Errorf("%w: duplicate drop group %d", ErrUnavailable, group.GroupID)
		}
		seen[group.GroupID] = struct{}{}
		if len(group.Entries) == 0 || group.RateSum() != RateTotal {
			return fmt.Errorf("%w: drop group %d weight", ErrUnavailable, group.GroupID)
		}
		for _, entry := range group.Entries {
			if entry.ItemID <= 0 || entry.ItemNum <= 0 || entry.Rate <= 0 {
				return fmt.Errorf("%w: drop group %d entry", ErrUnavailable, group.GroupID)
			}
		}
	}
	for _, row := range c.Rows {
		if row.DropGroupID == 0 {
			continue
		}
		if _, found := seen[row.DropGroupID]; !found {
			return fmt.Errorf("%w: row %d references missing group %d", ErrUnavailable, row.ID, row.DropGroupID)
		}
	}
	return nil
}

// RowOf returns one row by its client id.
func (c Catalog) RowOf(rowID int64) (Row, bool) {
	for _, row := range c.Rows {
		if row.ID == rowID {
			return row, true
		}
	}
	return Row{}, false
}

// GroupOf returns one drop group by its id.
func (c Catalog) GroupOf(groupID int64) (DropGroup, bool) {
	for _, group := range c.DropGroups {
		if group.GroupID == groupID {
			return group, true
		}
	}
	return DropGroup{}, false
}

// Draw picks the entry of one group for the given operation-bound entropy:
// SHA-256 over the decimal operation id, the group id and the draw ordinal,
// read as one big-endian uint64 and reduced into [0, RateTotal). The same
// operation and ordinal always pick the same entry, so a definite retry or an
// exact replay never re-rolls a purchased pack.
func Draw(group DropGroup, operationID string, ordinal int64) (Drop, error) {
	if operationID == "" || ordinal <= 0 {
		return Drop{}, fmt.Errorf("%w: draw arguments", ErrUnavailable)
	}
	if len(group.Entries) == 0 || group.RateSum() != RateTotal {
		return Drop{}, fmt.Errorf("%w: draw group %d", ErrUnavailable, group.GroupID)
	}
	digest := sha256.Sum256([]byte(operationID + "|" + strconv.FormatInt(group.GroupID, 10) + "|" + strconv.FormatInt(ordinal, 10)))
	roll := int64(binary.BigEndian.Uint64(digest[:8]) % RateTotal)
	cursor := int64(0)
	for _, entry := range group.Entries {
		cursor += entry.Rate
		if roll < cursor {
			return entry, nil
		}
	}
	return group.Entries[len(group.Entries)-1], nil
}
