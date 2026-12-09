// Package wavee7 holds the pure rules of the Wave E7 asset events 1136, 1156
// and 1166: the stock activity tables, the MID 229 details derived from the
// purchase and claim ledgers, and the exact claim gates. It reads no clock,
// transaction or wire type.
package wavee7

import (
	"errors"
	"fmt"
	"strconv"
	"time"
)

const (
	// LevelChargeActivityID is event 1136 (activity.lua:1136).
	LevelChargeActivityID int64 = 1136
	// CultivateActivityID is event 1156 (activity.lua:1156).
	CultivateActivityID int64 = 1156
	// FundNewActivityID is event 1166 (activity.lua:1166).
	FundNewActivityID int64 = 1166

	// LevelChargePolicyID is the claim/purchase policy identity of event 1136.
	LevelChargePolicyID = "EVENT_WAVE_E7_LEVEL_CHARGE_I11A"
	// CultivatePolicyID is the claim policy identity of event 1156.
	CultivatePolicyID = "EVENT_WAVE_E7_CULTIVATE_I11A"
	// FundNewPolicyID is the claim policy identity of event 1166.
	FundNewPolicyID = "EVENT_WAVE_E7_FUND_NEW_I11A"

	// LevelChargeDiscountWindow is activity_level_charge_discount_time
	// (data/tables/misc.lua:43200): the twelve hours after open_time in which
	// the discount charge id is sold (Activity1136.lua:94-95).
	LevelChargeDiscountWindow = 12 * time.Hour
)

var (
	// ErrInvalid is a table, state or claim set the rules cannot express.
	ErrInvalid = errors.New("wave e7 invalid")
	// ErrRefused is one permanent claim or purchase refusal.
	ErrRefused = errors.New("wave e7 refused")
)

// LevelChargeRow is one activity_level_charge_gift.lua row: the client row id,
// the level that unlocks it, its gift and the normal/discount charge ids.
type LevelChargeRow struct {
	ID               int64
	Level            int64
	GiftID           int64
	ChargeID         int64
	DiscountChargeID int64
}

var levelChargeRows = []LevelChargeRow{
	{ID: 1, Level: 10, GiftID: 90001763, ChargeID: 80004001, DiscountChargeID: 80004006},
	{ID: 2, Level: 20, GiftID: 90001764, ChargeID: 80004002, DiscountChargeID: 80004007},
	{ID: 3, Level: 30, GiftID: 90001765, ChargeID: 80004003, DiscountChargeID: 80004008},
	{ID: 4, Level: 40, GiftID: 90001766, ChargeID: 80004004, DiscountChargeID: 80004009},
	{ID: 5, Level: 50, GiftID: 90001767, ChargeID: 80004005, DiscountChargeID: 80004010},
}

// LevelChargeRows returns a copy of the table rows.
func LevelChargeRows() []LevelChargeRow { return append([]LevelChargeRow(nil), levelChargeRows...) }

// LevelChargeRowOf returns one row by client id.
func LevelChargeRowOf(id int64) (LevelChargeRow, bool) {
	for _, row := range levelChargeRows {
		if row.ID == id {
			return row, true
		}
	}
	return LevelChargeRow{}, false
}

// LevelChargeRowOfCharge returns the row one normal or discount charge id buys.
func LevelChargeRowOfCharge(chargeID int64) (LevelChargeRow, bool) {
	for _, row := range levelChargeRows {
		if row.ChargeID == chargeID || row.DiscountChargeID == chargeID {
			return row, true
		}
	}
	return LevelChargeRow{}, false
}

// LevelChargeChargeIDs lists both charge ids of every row.
func LevelChargeChargeIDs() []int64 {
	out := make([]int64, 0, len(levelChargeRows)*2)
	for _, row := range levelChargeRows {
		out = append(out, row.ChargeID, row.DiscountChargeID)
	}
	return out
}

// LevelChargeDetails is the MID 229 object Activity1136.lua reads: award_infos
// keyed by tostring(row id), each with the purchase flag and the unlock time
// the 12-hour discount counts from. The client only reads open_time for an
// unbought row, so a bought row keeps whatever unlock time it had.
func LevelChargeDetails(level int64, awarded map[int64]bool, unlockedSince time.Time) map[string]any {
	infos := make(map[string]any, len(levelChargeRows))
	for _, row := range levelChargeRows {
		isAwarded := int64(0)
		if awarded[row.ID] {
			isAwarded = 1
		}
		openTime := int64(0)
		if level >= row.Level && !unlockedSince.IsZero() {
			openTime = unlockedSince.Unix()
		}
		infos[strconv.FormatInt(row.ID, 10)] = map[string]any{"is_awarded": isAwarded, "open_time": openTime}
	}
	return map[string]any{"award_infos": infos}
}

// CultivateRow is one activity_cultivate.lua row. Type 1 rows are bought with
// their own charge id; type 2 rows are claimed once the diamond spend condition
// is met.
type CultivateRow struct {
	ID        int64
	Day       int64
	Type      int64
	Condition int64
	ChargeID  int64
	GiftID    int64
	StoneNums int64
}

var cultivateRows = []CultivateRow{
	{ID: 1, Day: 1, Type: 1, ChargeID: 90003901, GiftID: 90001826, StoneNums: 100},
	{ID: 2, Day: 2, Type: 1, ChargeID: 90003902, GiftID: 90001827, StoneNums: 20},
	{ID: 3, Day: 2, Type: 1, ChargeID: 90003903, GiftID: 90001828},
	{ID: 4, Day: 3, Type: 1, ChargeID: 90003904, GiftID: 90001829, StoneNums: 20},
	{ID: 5, Day: 3, Type: 1, ChargeID: 90003905, GiftID: 90001830},
	{ID: 6, Day: 4, Type: 1, ChargeID: 90003906, GiftID: 90001831, StoneNums: 20},
	{ID: 7, Day: 4, Type: 1, ChargeID: 90003907, GiftID: 90001832},
	{ID: 8, Day: 5, Type: 1, ChargeID: 90003908, GiftID: 90001833, StoneNums: 20},
	{ID: 9, Day: 5, Type: 1, ChargeID: 90003909, GiftID: 90001834},
	{ID: 10, Day: 6, Type: 2, Condition: 1300, GiftID: 90001835, StoneNums: 20},
	{ID: 11, Day: 6, Type: 2, Condition: 1700, GiftID: 90001836},
	{ID: 12, Day: 7, Type: 2, Condition: 3300, GiftID: 90001837, StoneNums: 50},
	{ID: 13, Day: 7, Type: 2, Condition: 8800, GiftID: 90001838},
}

// CultivateRowCount is the number of rows the client indexes in awards.
const CultivateRowCount int64 = 13

// CultivateRows returns a copy of the table rows.
func CultivateRows() []CultivateRow { return append([]CultivateRow(nil), cultivateRows...) }

// CultivateRowOf returns one row by client id.
func CultivateRowOf(id int64) (CultivateRow, bool) {
	for _, row := range cultivateRows {
		if row.ID == id {
			return row, true
		}
	}
	return CultivateRow{}, false
}

// CultivateRowOfCharge returns the type-1 row one charge id buys.
func CultivateRowOfCharge(chargeID int64) (CultivateRow, bool) {
	for _, row := range cultivateRows {
		if row.ChargeID != 0 && row.ChargeID == chargeID {
			return row, true
		}
	}
	return CultivateRow{}, false
}

// CultivatePairOf returns the first pack of the same day a type-1 row pairs
// with. The client disables the second pack until the first is bought
// (Activity1156.lua:350).
func CultivatePairOf(row CultivateRow) (CultivateRow, bool) {
	previous, found := CultivateRowOf(row.ID - 1)
	if !found || previous.Type != 1 || previous.Day != row.Day {
		return CultivateRow{}, false
	}
	return previous, true
}

// CultivateChargeIDs lists every type-1 charge id.
func CultivateChargeIDs() []int64 {
	out := make([]int64, 0, len(cultivateRows))
	for _, row := range cultivateRows {
		if row.ChargeID != 0 {
			out = append(out, row.ChargeID)
		}
	}
	return out
}

// CultivateDetails is the MID 229 object Activity1156.lua reads: the event day,
// the server-selected hero table id, the thirteen award flags and the two
// diamond counters.
func CultivateDetails(day, hero int64, awards []bool, consume6, consume7 int64) (map[string]any, error) {
	if day < 1 || day > 7 {
		return nil, fmt.Errorf("%w: cultivate day %d", ErrInvalid, day)
	}
	if hero < 0 {
		return nil, fmt.Errorf("%w: cultivate hero %d", ErrInvalid, hero)
	}
	if int64(len(awards)) != CultivateRowCount {
		return nil, fmt.Errorf("%w: cultivate awards %d", ErrInvalid, len(awards))
	}
	flags := make([]int64, CultivateRowCount)
	for index, claimed := range awards {
		if claimed {
			flags[index] = 1
		}
	}
	return map[string]any{"day": day, "hero": hero, "awards": flags, "consume6": consume6, "consume7": consume7}, nil
}

// CultivateClaimAllowed applies the Activity1156.lua claim gates of a type-2
// row: the event day is open, the row's half was not claimed yet, the earlier
// half of the same day was claimed, the hero is chosen and the diamond spend
// condition is met.
func CultivateClaimAllowed(row CultivateRow, awards []bool, day, hero, consumed int64) error {
	if row.Type != 2 {
		return fmt.Errorf("%w: row %d is not claimable", ErrRefused, row.ID)
	}
	if hero <= 0 {
		return fmt.Errorf("%w: no hero is under cultivation", ErrRefused)
	}
	if day < row.Day {
		return fmt.Errorf("%w: day %d is not open", ErrRefused, row.Day)
	}
	if int64(len(awards)) != CultivateRowCount {
		return fmt.Errorf("%w: cultivate awards %d", ErrInvalid, len(awards))
	}
	if awards[row.ID-1] {
		return fmt.Errorf("%w: row %d is already claimed", ErrRefused, row.ID)
	}
	// Rows 10/11 and 12/13 are the two halves of days 6 and 7; the second half
	// is only open after the first one was claimed.
	if previous, found := CultivateRowOf(row.ID - 1); found && previous.Day == row.Day && !awards[row.ID-2] {
		return fmt.Errorf("%w: the first half of day %d is not claimed", ErrRefused, row.Day)
	}
	if consumed < row.Condition {
		return fmt.Errorf("%w: consumed diamonds %d below %d", ErrRefused, consumed, row.Condition)
	}
	return nil
}

// FundTier is one activity_fund_new2.lua row: the client tier id, its charge id
// and the diamonds buying it grants immediately.
type FundTier struct {
	ID       int64
	ChargeID int64
	Diamond  int64
}

var fundTiers = []FundTier{
	{ID: 1, ChargeID: 80007018, Diamond: 500},
	{ID: 2, ChargeID: 80007019, Diamond: 1000},
	{ID: 3, ChargeID: 80007020, Diamond: 2000},
}

// Rebate is one rebateN cell: the player level that unlocks it and the diamonds
// it pays.
type Rebate struct {
	Level    int64
	Diamonds int64
}

// FundTierCount is the number of is_buy slots the client indexes.
const FundTierCount int64 = 3

// RebateCount is the number of rebate rows one tier lists.
const RebateCount int64 = 9

var fundRebates = map[int64][]Rebate{
	1: {{10, 20}, {20, 30}, {30, 40}, {40, 60}, {50, 80}, {56, 100}, {60, 120}, {65, 140}, {71, 160}},
	2: {{10, 150}, {20, 200}, {30, 250}, {40, 300}, {50, 400}, {56, 500}, {60, 600}, {65, 700}, {71, 900}},
	3: {{10, 250}, {20, 300}, {30, 350}, {40, 400}, {50, 500}, {56, 700}, {60, 900}, {65, 1200}, {71, 1400}},
}

// FundTiers returns a copy of the three tier rows.
func FundTiers() []FundTier { return append([]FundTier(nil), fundTiers...) }

// FundTierOf returns one tier by client id.
func FundTierOf(id int64) (FundTier, bool) {
	for _, tier := range fundTiers {
		if tier.ID == id {
			return tier, true
		}
	}
	return FundTier{}, false
}

// FundTierOfCharge returns the tier one charge id buys.
func FundTierOfCharge(chargeID int64) (FundTier, bool) {
	for _, tier := range fundTiers {
		if tier.ChargeID == chargeID {
			return tier, true
		}
	}
	return FundTier{}, false
}

// FundChargeIDs lists the three charge ids.
func FundChargeIDs() []int64 {
	out := make([]int64, 0, len(fundTiers))
	for _, tier := range fundTiers {
		out = append(out, tier.ChargeID)
	}
	return out
}

// FundRebates returns the tier's rebate rows in client order.
func FundRebates(tierID int64) []Rebate {
	return append([]Rebate(nil), fundRebates[tierID]...)
}

// RebateOf returns the rebate row with the given unlock level.
func RebateOf(tierID, level int64) (Rebate, bool) {
	for _, rebate := range fundRebates[tierID] {
		if rebate.Level == level {
			return rebate, true
		}
	}
	return Rebate{}, false
}

// FundRebateAt returns the rebate row the client's sub_award_id names: a
// 1-based position in the tier's client-ordered rebate list
// (Activity1166.lua:251 passes the list index, not the level).
func FundRebateAt(tierID, position int64) (Rebate, bool) {
	rows := fundRebates[tierID]
	if position < 1 || position > int64(len(rows)) {
		return Rebate{}, false
	}
	return rows[position-1], true
}

// FundDetails is the MID 229 object Activity1166.lua reads: is_buy indexed by
// tier position and is_awards_<tier> indexed by rebate position.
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
		if int64(len(rows)) != RebateCount {
			return nil, fmt.Errorf("%w: fund tier %d awards %d", ErrInvalid, tier.ID, len(rows))
		}
		tierFlags := make([]int64, RebateCount)
		for index, value := range rows {
			if value {
				tierFlags[index] = 1
			}
		}
		out["is_awards_"+strconv.FormatInt(tier.ID, 10)] = tierFlags
	}
	return out, nil
}

// FundRowID encodes one (tier, level) rebate into the single claim-ledger row
// id. The ledger is unique per occurrence and tier, so the tier must stay part
// of the id: 100*tier + level stays below four digits for the stock levels.
func FundRowID(tierID, level int64) int64 { return tierID*100 + level }

// FundRowParts splits a FundRowID back into its tier and level.
func FundRowParts(rowID int64) (tierID, level int64, ok bool) {
	tierID = rowID / 100
	level = rowID % 100
	if _, found := FundTierOf(tierID); !found {
		return 0, 0, false
	}
	if _, found := RebateOf(tierID, level); !found {
		return 0, 0, false
	}
	return tierID, level, true
}

// FundClaimAllowed applies the Activity1166.lua claim gates: the tier is
// bought, the player reached the rebate level and the rebate is unclaimed.
func FundClaimAllowed(tier FundTier, rebate Rebate, bought, claimed bool, level int64) error {
	if !bought {
		return fmt.Errorf("%w: fund tier %d is not bought", ErrRefused, tier.ID)
	}
	if level < rebate.Level {
		return fmt.Errorf("%w: level %d below %d", ErrRefused, level, rebate.Level)
	}
	if claimed {
		return fmt.Errorf("%w: tier %d level %d is already claimed", ErrRefused, tier.ID, rebate.Level)
	}
	return nil
}

// ChargeOwner reports which Wave E7 activity owns one charge id.
func ChargeOwner(chargeID int64) (int64, bool) {
	if _, found := LevelChargeRowOfCharge(chargeID); found {
		return LevelChargeActivityID, true
	}
	if _, found := CultivateRowOfCharge(chargeID); found {
		return CultivateActivityID, true
	}
	if _, found := FundTierOfCharge(chargeID); found {
		return FundNewActivityID, true
	}
	return 0, false
}
