// Package wavee8i2 holds the pure rules of activities 1124 and 1231 (the two
// hot-spring gift sheets) and 1128 (the new growth fund). It reads no clock,
// transaction or wire type: the client tables are the source.
package wavee8i2

import (
	"errors"
	"fmt"
	"strconv"
)

const (
	// HotSpring1124ActivityID is event 1124 (activity.lua:2587).
	HotSpring1124ActivityID int64 = 1124
	// HotSpring1231ActivityID is event 1231 (activity.lua:4834).
	HotSpring1231ActivityID int64 = 1231
	// FundNewActivityID is event 1128 (activity.lua:2671).
	FundNewActivityID int64 = 1128

	// PolicyID is the contract identity every receipt records.
	PolicyID = "I11A_EVENTS_WAVE_E8I2_V1"

	// FundTierCount is the number of is_buy slots the client indexes.
	FundTierCount int64 = 3
	// FundRebateCount is the number of rebate rows one fund lists.
	FundRebateCount int64 = 6

	// CrystalResourceKey is the fund price and rebate currency.
	CrystalResourceKey = "crystal"
)

var (
	// ErrInvalid is a table, state or request the rules cannot express.
	ErrInvalid = errors.New("wave e8i2 invalid")
	// ErrRefused is one claim or purchase refusal.
	ErrRefused = errors.New("wave e8i2 refused")
)

// ChargeRow is one activity_skin_set.lua row: the client row id, the paid
// diamonds that unlock it, the mutually exclusive rows and its gift.
type ChargeRow struct {
	ID       int64
	Charge   int64
	GiftID   int64
	Excludes []int64
}

var hotSpringRows = map[int64][]ChargeRow{
	HotSpring1124ActivityID: {
		{ID: 1, Charge: 14688, GiftID: 90005011, Excludes: []int64{2}},
		{ID: 2, Charge: 22700, GiftID: 90005012, Excludes: []int64{1, 3}},
		{ID: 3, Charge: 13688, GiftID: 90005013, Excludes: []int64{2}},
	},
	HotSpring1231ActivityID: {
		{ID: 1, Charge: 10588, GiftID: 99091006, Excludes: []int64{2}},
		{ID: 2, Charge: 15500, GiftID: 99091007, Excludes: []int64{1, 3}},
		{ID: 3, Charge: 8788, GiftID: 99091008, Excludes: []int64{2}},
	},
}

// HotSpringRows returns the activity's rows in client order.
func HotSpringRows(activityID int64) []ChargeRow {
	source := hotSpringRows[activityID]
	out := make([]ChargeRow, len(source))
	for index, row := range source {
		out[index] = row
		out[index].Excludes = append([]int64(nil), row.Excludes...)
	}
	return out
}

// HotSpringRowOf returns one row by client award id.
func HotSpringRowOf(activityID, awardID int64) (ChargeRow, bool) {
	for _, row := range hotSpringRows[activityID] {
		if row.ID == awardID {
			return row, true
		}
	}
	return ChargeRow{}, false
}

// HotSpringGiftIDs lists the activity's three gift rows.
func HotSpringGiftIDs(activityID int64) []int64 {
	rows := hotSpringRows[activityID]
	out := make([]int64, 0, len(rows))
	for _, row := range rows {
		out = append(out, row.GiftID)
	}
	return out
}

// HotSpringDetails is the MID 229/234 object Activity1124.lua and
// Activity1231.lua read: the three claimed flags and the raw charge total.
func HotSpringDetails(activityID int64, claimed map[int64]bool, charge int64) (map[string]any, error) {
	rows := hotSpringRows[activityID]
	if len(rows) == 0 {
		return nil, fmt.Errorf("%w: hot spring activity %d", ErrInvalid, activityID)
	}
	if charge < 0 {
		return nil, fmt.Errorf("%w: charge %d", ErrInvalid, charge)
	}
	flags := make([]int64, len(rows))
	for index, row := range rows {
		if claimed[row.ID] {
			flags[index] = 1
		}
	}
	return map[string]any{"award_str": flags, "charge": charge}, nil
}

// HotSpringClaimAllowed applies Activity1124.lua/Activity1231.lua: no excluded
// row is claimed and the raw window charge still covers every claimed row plus
// this one.
func HotSpringClaimAllowed(activityID int64, row ChargeRow, claimed map[int64]bool, charge int64) error {
	rows := hotSpringRows[activityID]
	if len(rows) == 0 {
		return fmt.Errorf("%w: hot spring activity %d", ErrInvalid, activityID)
	}
	if _, found := HotSpringRowOf(activityID, row.ID); !found {
		return fmt.Errorf("%w: hot spring row %d", ErrInvalid, row.ID)
	}
	if claimed[row.ID] {
		return fmt.Errorf("%w: row %d is already claimed", ErrRefused, row.ID)
	}
	for _, excluded := range row.Excludes {
		if claimed[excluded] {
			return fmt.Errorf("%w: row %d excludes row %d", ErrRefused, row.ID, excluded)
		}
	}
	spent := int64(0)
	for _, candidate := range rows {
		if claimed[candidate.ID] {
			spent += candidate.Charge
		}
	}
	if charge < spent+row.Charge {
		return fmt.Errorf("%w: charge %d below %d", ErrRefused, charge, spent+row.Charge)
	}
	return nil
}

// Rebate is one activity_fund_new.lua rebateN cell: the player level and the
// diamonds it pays.
type Rebate struct {
	Level    int64
	Diamonds int64
}

// FundTier is one activity_fund_new.lua row: the client fund id, its VIP
// requirement, its crystal price and its six rebates.
type FundTier struct {
	ID             int64
	VIPRequirement int64
	Cost           int64
	Rebates        []Rebate
}

var fundTiers = []FundTier{
	{ID: 1, VIPRequirement: 2, Cost: 800, Rebates: []Rebate{
		{15, 800}, {35, 100}, {45, 100}, {55, 200}, {65, 200}, {75, 200},
	}},
	{ID: 2, VIPRequirement: 4, Cost: 3500, Rebates: []Rebate{
		{15, 3500}, {35, 600}, {45, 600}, {55, 1000}, {65, 1000}, {75, 1000},
	}},
	{ID: 3, VIPRequirement: 5, Cost: 7000, Rebates: []Rebate{
		{15, 7000}, {35, 1500}, {45, 1500}, {55, 2500}, {65, 2500}, {75, 2500},
	}},
}

// FundTiers returns a copy of the three fund rows.
func FundTiers() []FundTier {
	out := make([]FundTier, len(fundTiers))
	for index, tier := range fundTiers {
		out[index] = tier
		out[index].Rebates = append([]Rebate(nil), tier.Rebates...)
	}
	return out
}

// FundTierOf returns one fund by client id.
func FundTierOf(id int64) (FundTier, bool) {
	for _, tier := range fundTiers {
		if tier.ID == id {
			copy := tier
			copy.Rebates = append([]Rebate(nil), tier.Rebates...)
			return copy, true
		}
	}
	return FundTier{}, false
}

// FundRebateOf returns one rebate row by its unlock level.
func FundRebateOf(tierID, level int64) (Rebate, bool) {
	for _, tier := range fundTiers {
		if tier.ID != tierID {
			continue
		}
		for _, rebate := range tier.Rebates {
			if rebate.Level == level {
				return rebate, true
			}
		}
	}
	return Rebate{}, false
}

// FundRebateAt returns the rebate at the client's one-based row position:
// Activity1128.lua sends the row slot as sub_award_id, not the unlock level
// (Activity1128.lua:196-204,263; activity_fund_new.lua rows 1..6).
func FundRebateAt(tierID, position int64) (Rebate, bool) {
	for _, tier := range fundTiers {
		if tier.ID != tierID {
			continue
		}
		if position < 1 || position > int64(len(tier.Rebates)) {
			return Rebate{}, false
		}
		return tier.Rebates[position-1], true
	}
	return Rebate{}, false
}

// FundRebateIndex is the one-based client row position of a rebate level.
func FundRebateIndex(tierID, level int64) (int64, bool) {
	for _, tier := range fundTiers {
		if tier.ID != tierID {
			continue
		}
		for index, rebate := range tier.Rebates {
			if rebate.Level == level {
				return int64(index) + 1, true
			}
		}
	}
	return 0, false
}

// FundRowID encodes one (fund, level) rebate into the single claim-ledger row
// id. The purchase marker uses the bare fund id, so the two bands never meet:
// 100*fund + level stays in the hundreds, the marker below ten.
func FundRowID(tierID, level int64) int64 { return tierID*100 + level }

// FundRowParts splits a FundRowID back into its fund and level.
func FundRowParts(rowID int64) (tierID, level int64, ok bool) {
	tierID = rowID / 100
	level = rowID % 100
	if _, found := FundRebateOf(tierID, level); !found {
		return 0, 0, false
	}
	return tierID, level, true
}

// FundPurchaseRowID is the claim-ledger row that marks one bought fund.
func FundPurchaseRowID(tierID int64) int64 { return tierID }

// FundDetails is the MID 229/234 object Activity1128.lua reads: is_buy indexed
// by fund id and is_awards_<fund> indexed by rebate row position.
func FundDetails(bought []bool, claimed map[int64][]bool) (map[string]any, error) {
	if int64(len(bought)) != FundTierCount {
		return nil, fmt.Errorf("%w: fund tiers %d", ErrInvalid, len(bought))
	}
	flags := make([]int64, FundTierCount)
	for index, value := range bought {
		if value {
			flags[index] = 1
		}
	}
	out := map[string]any{"is_buy": flags}
	for _, tier := range fundTiers {
		rows := claimed[tier.ID]
		if int64(len(rows)) != FundRebateCount {
			return nil, fmt.Errorf("%w: fund %d awards %d", ErrInvalid, tier.ID, len(rows))
		}
		tierFlags := make([]int64, FundRebateCount)
		for index, value := range rows {
			if value {
				tierFlags[index] = 1
			}
		}
		out["is_awards_"+strconv.FormatInt(tier.ID, 10)] = tierFlags
	}
	return out, nil
}

// FundPurchaseAllowed applies Activity1128.lua's buy gates: the fund is not
// bought yet and the player's VIP reaches the row's requirement.
func FundPurchaseAllowed(tier FundTier, vipLevel int64, bought bool) error {
	if bought {
		return fmt.Errorf("%w: fund %d is already bought", ErrRefused, tier.ID)
	}
	if vipLevel < tier.VIPRequirement {
		return fmt.Errorf("%w: VIP %d below %d", ErrRefused, vipLevel, tier.VIPRequirement)
	}
	return nil
}

// FundClaimAllowed applies Activity1128.lua's claim gates: the fund is bought,
// the player reached the rebate level and the rebate is unclaimed.
func FundClaimAllowed(tier FundTier, rebate Rebate, bought, claimed bool, level int64) error {
	if !bought {
		return fmt.Errorf("%w: fund %d is not bought", ErrRefused, tier.ID)
	}
	if level < rebate.Level {
		return fmt.Errorf("%w: level %d below %d", ErrRefused, level, rebate.Level)
	}
	if claimed {
		return fmt.Errorf("%w: fund %d level %d is already claimed", ErrRefused, tier.ID, rebate.Level)
	}
	return nil
}
