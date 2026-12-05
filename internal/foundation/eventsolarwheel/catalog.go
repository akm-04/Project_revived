// Package eventsolarwheel holds the generated event 1100 Lucky Wheel-Solar
// catalogue (I11A_EVENTS_X33_FAMILIES_V1 section 5). It depends on the standard
// library only, so the content compiler and the pure event rules share one
// typed row shape. Wheel slots, shop prices, summon costs and both drop pools
// are content of the pinned revision, never server constants.
package eventsolarwheel

import (
	"errors"
	"fmt"
)

const (
	ContractID    = "I11A_EVENTS_X33_FAMILIES_V1"
	PolicyID      = "I11A_EVENT_SOLARWHEEL_POLICY_V1"
	PolicyVersion = 1

	// ActivityID is event 1100 (activity.lua row 1100: Lucky Wheel-Solar,
	// days=7).
	ActivityID  = 1100
	DefaultDays = 7

	// TicketItemID is misc.activitySquareTurntable2Ticket: the single-draw
	// ticket the client checks in the backpack before it sends index 4.
	TicketItemID int64 = 50005076
	// EssenceItemID is Solar Essence, the rare pool reward and the shop
	// currency (summon.lua row 25 super_dropbox 580025, shop cost column).
	EssenceItemID int64 = 200001002

	// NormalDropbox and RareDropbox are the summon row's dropbox and
	// super_dropbox groups.
	NormalDropbox int64 = 580026
	RareDropbox   int64 = 580025

	// RateStep and RateScale are the summon row's rate_step and the dropbox
	// rate base: each pull adds RateStep luck and the rare pool fires at
	// luck/RateScale.
	RateStep  int64 = 150
	RateScale int64 = 10000
	// SummonSpecial is the summon row's summon_special.
	SummonSpecial int64 = 10

	// WheelSlots is the activity_square_turntable2 row census.
	WheelSlots = 14
	// ShopRows is the activity_square_turntable2_shop row census.
	ShopRows = 8
	// SummonModes is the summon row's cost/count vector length.
	SummonModes = 4
	// RareSlot is the wheel slot the rare pool lights up (id 12, item
	// 200001002, is_valua 1).
	RareSlot int64 = 12
)

var ErrUnavailable = errors.New("event solar wheel catalogue unavailable")

// Slot is one activity_square_turntable2 row: the wheel animation position and
// the item it displays.
type Slot struct {
	ID      int64  `json:"id"`
	ItemID  int64  `json:"item_id"`
	Name    string `json:"name"`
	ItemNum int64  `json:"item_num"`
	IsRare  bool   `json:"is_rare"`
	X       int64  `json:"x"`
	Y       int64  `json:"y"`
}

// Outcome is one dropbox.lua roll line of either pool.
type Outcome struct {
	ID      int64 `json:"id"`
	ItemID  int64 `json:"item_id"`
	ItemNum int64 `json:"item_num"`
	Rate    int64 `json:"rate"`
}

// ShopRow is one activity_square_turntable2_shop row: the reward, its VIP gate
// and its per-occurrence limit, with the cost in Solar Essence.
type ShopRow struct {
	ID      int64 `json:"id"`
	ItemID  int64 `json:"item_id"`
	ItemNum int64 `json:"item_num"`
	VIP     int64 `json:"vip"`
	Cost    int64 `json:"cost"`
	Times   int64 `json:"times"`
}

// Summon is summon.lua row 25: the crystal cost and draw count per client
// index plus both pools and the luck step.
type Summon struct {
	Costs         []int64 `json:"costs"`
	Counts        []int64 `json:"counts"`
	NormalDropbox int64   `json:"normal_dropbox"`
	RareDropbox   int64   `json:"rare_dropbox"`
	RateStep      int64   `json:"rate_step"`
	SummonSpecial int64   `json:"summon_special"`
	IsReset       bool    `json:"is_reset"`
}

// Catalog is the generated event 1100 catalogue.
type Catalog struct {
	SchemaVersion int       `json:"schema_version"`
	ContractID    string    `json:"contract_id"`
	PolicyID      string    `json:"policy_id"`
	PolicyVersion int       `json:"policy_version"`
	ActivityID    int64     `json:"activity_id"`
	DefaultDays   int64     `json:"default_days"`
	TicketItemID  int64     `json:"ticket_item_id"`
	EssenceItemID int64     `json:"essence_item_id"`
	Slots         []Slot    `json:"slots"`
	NormalPool    []Outcome `json:"normal_pool"`
	RarePool      []Outcome `json:"rare_pool"`
	Shop          []ShopRow `json:"shop"`
	Summon        Summon    `json:"summon"`
}

// Validate checks the fixed catalogue shape the contract pins.
func (c Catalog) Validate() error {
	if c.SchemaVersion != 1 || c.ContractID != ContractID || c.PolicyID != PolicyID || c.PolicyVersion != PolicyVersion ||
		c.ActivityID != ActivityID || c.DefaultDays != DefaultDays || c.TicketItemID != TicketItemID || c.EssenceItemID != EssenceItemID {
		return fmt.Errorf("%w: envelope", ErrUnavailable)
	}
	if err := c.validateSlots(); err != nil {
		return err
	}
	if err := c.validatePool("normal", c.NormalPool, WheelSlots-1); err != nil {
		return err
	}
	if err := c.validatePool("rare", c.RarePool, 1); err != nil {
		return err
	}
	if err := c.validateShop(); err != nil {
		return err
	}
	return c.validateSummon()
}

func (c Catalog) validateSlots() error {
	if len(c.Slots) != WheelSlots {
		return fmt.Errorf("%w: slot census %d", ErrUnavailable, len(c.Slots))
	}
	rare := 0
	seen := make(map[int64]struct{}, len(c.Slots))
	for index, slot := range c.Slots {
		if slot.ID != int64(index+1) || slot.ItemID <= 0 || slot.ItemNum <= 0 || slot.Name == "" {
			return fmt.Errorf("%w: slot %d", ErrUnavailable, slot.ID)
		}
		if _, duplicate := seen[slot.ID]; duplicate {
			return fmt.Errorf("%w: duplicate slot %d", ErrUnavailable, slot.ID)
		}
		seen[slot.ID] = struct{}{}
		if slot.IsRare {
			rare++
			if slot.ID != RareSlot || slot.ItemID != EssenceItemID || slot.ItemNum != 1 {
				return fmt.Errorf("%w: rare slot %d", ErrUnavailable, slot.ID)
			}
		}
	}
	if rare != 1 {
		return fmt.Errorf("%w: rare slot count %d", ErrUnavailable, rare)
	}
	return nil
}

func (c Catalog) validatePool(name string, pool []Outcome, want int) error {
	if len(pool) != want {
		return fmt.Errorf("%w: %s pool census %d", ErrUnavailable, name, len(pool))
	}
	total := int64(0)
	seen := make(map[int64]struct{}, len(pool))
	for _, outcome := range pool {
		if outcome.ID <= 0 || outcome.ItemID <= 0 || outcome.ItemNum <= 0 || outcome.Rate <= 0 {
			return fmt.Errorf("%w: %s outcome %d", ErrUnavailable, name, outcome.ID)
		}
		if _, duplicate := seen[outcome.ID]; duplicate {
			return fmt.Errorf("%w: duplicate %s outcome %d", ErrUnavailable, name, outcome.ID)
		}
		seen[outcome.ID] = struct{}{}
		total += outcome.Rate
	}
	if total != RateScale {
		return fmt.Errorf("%w: %s pool rate total %d", ErrUnavailable, name, total)
	}
	if name == "rare" {
		if pool[0].ItemID != EssenceItemID || pool[0].ItemNum != 1 {
			return fmt.Errorf("%w: rare pool essence", ErrUnavailable)
		}
	}
	return nil
}

func (c Catalog) validateShop() error {
	if len(c.Shop) != ShopRows {
		return fmt.Errorf("%w: shop census %d", ErrUnavailable, len(c.Shop))
	}
	seen := make(map[int64]struct{}, len(c.Shop))
	for index, row := range c.Shop {
		if row.ID != int64(index+1) || row.ItemID <= 0 || row.ItemNum <= 0 || row.VIP < 0 || row.Cost <= 0 || row.Times < -1 {
			return fmt.Errorf("%w: shop row %d", ErrUnavailable, row.ID)
		}
		if _, duplicate := seen[row.ID]; duplicate {
			return fmt.Errorf("%w: duplicate shop row %d", ErrUnavailable, row.ID)
		}
		seen[row.ID] = struct{}{}
	}
	return nil
}

func (c Catalog) validateSummon() error {
	summon := c.Summon
	if len(summon.Costs) != SummonModes || len(summon.Counts) != SummonModes {
		return fmt.Errorf("%w: summon vector length", ErrUnavailable)
	}
	for index := 0; index < SummonModes; index++ {
		if summon.Costs[index] < 0 || summon.Counts[index] <= 0 {
			return fmt.Errorf("%w: summon mode %d", ErrUnavailable, index+1)
		}
	}
	if summon.NormalDropbox != NormalDropbox || summon.RareDropbox != RareDropbox ||
		summon.RateStep != RateStep || summon.SummonSpecial != SummonSpecial || !summon.IsReset {
		return fmt.Errorf("%w: summon row", ErrUnavailable)
	}
	return nil
}

// ShopRowOf returns one shop row by its client id.
func (c Catalog) ShopRowOf(id int64) (ShopRow, bool) {
	for _, row := range c.Shop {
		if row.ID == id {
			return row, true
		}
	}
	return ShopRow{}, false
}

// SlotOf returns one wheel slot by its client id.
func (c Catalog) SlotOf(id int64) (Slot, bool) {
	for _, slot := range c.Slots {
		if slot.ID == id {
			return slot, true
		}
	}
	return Slot{}, false
}
