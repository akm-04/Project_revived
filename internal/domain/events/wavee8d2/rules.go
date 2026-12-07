// Package wavee8d2 holds the pure rules of the Wave E8D2 charge events: 1063
// Pet Growth Gift Pack, 1098 Barley Bank, 1205 Mi Zhu's Treasure Vault and 1213
// Xiao Qiao Supply Box. Each activity projects its MID 229 details from the
// commerceprivilege charge ledger, the purchase ledger and the shared claim
// ledger, and keeps no state table of its own, so adding them needs no
// migration. It reads no clock, transaction or wire type.
package wavee8d2

import (
	"errors"
	"strconv"
	"time"

	"gxb.local/backend/v2/internal/domain/modes"
)

const (
	// PetGrowthActivityID is event 1063 (activity.lua:1063).
	PetGrowthActivityID int64 = 1063
	// BarleyBankActivityID is event 1098 (activity.lua:1098).
	BarleyBankActivityID int64 = 1098
	// MizhuVaultActivityID is event 1205 (activity.lua:1205).
	MizhuVaultActivityID int64 = 1205
	// SupplyBoxActivityID is event 1213 (activity.lua:1213).
	SupplyBoxActivityID int64 = 1213

	// BarleyBankSwitchSeconds is misc.lua bank_activity_switch_time: phase 1
	// closes and phase 2 opens three days after begin_time
	// (Activity1098.lua:109-110).
	BarleyBankSwitchSeconds int64 = 259200
	// BarleyBankEndSeconds is misc.lua bank_activity_end_time: phase 2 closes
	// seven days after begin_time (Activity1098.lua:109-110).
	BarleyBankEndSeconds int64 = 604800
	// SupplyBoxDiscountSeconds is misc.lua activity_level_charge2_discount_time:
	// the discounted charge id is offered for twelve hours after open_time
	// (Activity1213.lua:93-94).
	SupplyBoxDiscountSeconds int64 = 43200
)

// ErrRefused is one permanent claim or purchase refusal.
var ErrRefused = errors.New("wave e8d2 refused")

// PetGrowthRow is one activity_petsell.lua row: the day's charge threshold and
// the three pet gifts the player picks one of.
type PetGrowthRow struct {
	ID        int64
	Threshold int64
	GiftIDs   []int64
}

var petGrowthRows = []PetGrowthRow{
	{ID: 1, Threshold: 980, GiftIDs: []int64{90001357, 90001358, 90001359}},
	{ID: 2, Threshold: 1980, GiftIDs: []int64{90001360, 90001361, 90001362}},
	{ID: 3, Threshold: 3280, GiftIDs: []int64{90001363, 90001364, 90001365}},
	{ID: 4, Threshold: 7980, GiftIDs: []int64{90001366, 90001367, 90001368}},
	{ID: 5, Threshold: 16800, GiftIDs: []int64{90001369, 90001370, 90001371}},
}

// PetGrowthRowCount is the number of is_awards/can_award slots the client
// indexes (Activity1063.lua:165-166,336-347,501-503).
const PetGrowthRowCount int64 = 5

// PetGrowthRows returns a copy of the five rows.
func PetGrowthRows() []PetGrowthRow {
	out := make([]PetGrowthRow, 0, len(petGrowthRows))
	for _, row := range petGrowthRows {
		out = append(out, PetGrowthRow{ID: row.ID, Threshold: row.Threshold, GiftIDs: append([]int64(nil), row.GiftIDs...)})
	}
	return out
}

// PetGrowthRowOf returns one row by its 1-based row id.
func PetGrowthRowOf(id int64) (PetGrowthRow, bool) {
	for _, row := range petGrowthRows {
		if row.ID == id {
			return PetGrowthRow{ID: row.ID, Threshold: row.Threshold, GiftIDs: append([]int64(nil), row.GiftIDs...)}, true
		}
	}
	return PetGrowthRow{}, false
}

// PetGrowthChoice maps the client's sub_award_id (the chosen gift id) to the
// claim's 1..10 choice index and returns the gift.
func PetGrowthChoice(row PetGrowthRow, giftID int64) (int, int64, error) {
	for index, candidate := range row.GiftIDs {
		if candidate == giftID {
			return index + 1, candidate, nil
		}
	}
	return 0, 0, ErrRefused
}

// PetGrowthDetails is the MID 229 object Activity1063.lua reads: the day's
// charge (TODAY_CHARGE, :54) and the per-row claim/open flags (:165-166).
func PetGrowthDetails(charge int64, claimedToday map[int64]bool) map[string]any {
	isAwards := make([]int64, PetGrowthRowCount)
	canAward := make([]int64, PetGrowthRowCount)
	for index, row := range petGrowthRows {
		claimed := claimedToday[row.ID]
		if claimed {
			isAwards[index] = 1
			continue
		}
		if charge >= row.Threshold {
			canAward[index] = 1
		}
	}
	return map[string]any{"charge_count": charge, "is_awards": isAwards, "can_award": canAward}
}

// BarleyBankPhase is one bank phase: its row id and the rebate ratio. The two
// misc.lua values are 0.2 and 0.1; keeping the ratio as a fraction avoids the
// floating point rounding the client's math.floor(charge * ratio) can hide.
type BarleyBankPhase struct {
	ID          int64
	Numerator   int64
	Denominator int64
}

var barleyBankPhases = []BarleyBankPhase{
	{ID: 1, Numerator: 2, Denominator: 10},
	{ID: 2, Numerator: 1, Denominator: 10},
}

// BarleyBankPhaseCount is the number of charge_count/is_awarded slots the
// client indexes (Activity1098.lua:55,99,144-148).
const BarleyBankPhaseCount int64 = 2

// BarleyBankPhases returns a copy of the two phases.
func BarleyBankPhases() []BarleyBankPhase {
	return append([]BarleyBankPhase(nil), barleyBankPhases...)
}

// BarleyBankPhaseOf returns one phase by its 1-based row id.
func BarleyBankPhaseOf(id int64) (BarleyBankPhase, bool) {
	if id < 1 || id > BarleyBankPhaseCount {
		return BarleyBankPhase{}, false
	}
	return barleyBankPhases[id-1], true
}

// BarleyBankPhasePeriod scopes the claim-ledger period to one phase, so the
// reservation and grant receipt name the phase as well as the occurrence.
func BarleyBankPhasePeriod(phaseID int64) string {
	return "bank:" + strconv.FormatInt(phaseID, 10)
}

// BarleyBankPhaseWindow is the [from, to) charge window of one phase, capped
// at the occurrence end. ok is false when the phase has no positive window.
func BarleyBankPhaseWindow(phaseID int64, startsAt time.Time, endsAt *time.Time) (time.Time, time.Time, bool) {
	var from, to time.Time
	switch phaseID {
	case 1:
		from = startsAt
		to = startsAt.Add(time.Duration(BarleyBankSwitchSeconds) * time.Second)
	case 2:
		from = startsAt.Add(time.Duration(BarleyBankSwitchSeconds) * time.Second)
		to = startsAt.Add(time.Duration(BarleyBankEndSeconds) * time.Second)
	default:
		return time.Time{}, time.Time{}, false
	}
	if endsAt != nil && endsAt.Before(to) {
		to = *endsAt
	}
	if !to.After(from) {
		return time.Time{}, time.Time{}, false
	}
	return from, to, true
}

// BarleyBankClaimAllowed applies Activity1098.lua:144-148: the phase is
// unpaid, the player charged inside it and the phase has closed.
func BarleyBankClaimAllowed(phaseID, charge int64, at, startsAt time.Time) error {
	if phaseID < 1 || phaseID > BarleyBankPhaseCount {
		return ErrRefused
	}
	if charge <= 0 {
		return ErrRefused
	}
	if !at.After(barleyBankPhaseEnd(phaseID, startsAt)) {
		return ErrRefused
	}
	return nil
}

func barleyBankPhaseEnd(phaseID int64, startsAt time.Time) time.Time {
	switch phaseID {
	case 1:
		return startsAt.Add(time.Duration(BarleyBankSwitchSeconds) * time.Second)
	case 2:
		return startsAt.Add(time.Duration(BarleyBankEndSeconds) * time.Second)
	default:
		return startsAt
	}
}

// BarleyBankRebate is floor(charge * ratio) using overflow-safe integer arithmetic.
func BarleyBankRebate(phase BarleyBankPhase, charge int64) int64 {
	if charge <= 0 || phase.Numerator <= 0 || phase.Denominator <= 0 {
		return 0
	}
	return (charge/phase.Denominator)*phase.Numerator + (charge%phase.Denominator)*phase.Numerator/phase.Denominator
}

// BarleyBankDetails is the MID 229 object Activity1098.lua reads: begin_time
// (:109-111), the per-phase charge_count (:99,104) and is_awarded (:55,144).
func BarleyBankDetails(begin time.Time, charges [2]int64, awarded map[int64]bool) map[string]any {
	chargeCounts := make([]int64, BarleyBankPhaseCount)
	isAwarded := make([]int64, BarleyBankPhaseCount)
	for index, phase := range barleyBankPhases {
		chargeCounts[index] = charges[phase.ID-1]
		if awarded[phase.ID] {
			isAwarded[index] = 1
		}
	}
	return map[string]any{"begin_time": begin.Unix(), "charge_count": chargeCounts, "is_awarded": isAwarded}
}

// MizhuVaultRow is one activity_mizhu_treasure_new.lua row: its charge
// threshold and the three chest gifts.
type MizhuVaultRow struct {
	ID        int64
	Threshold int64
	GiftIDs   []int64
}

var mizhuVaultRows = []MizhuVaultRow{
	{ID: 1, Threshold: 500, GiftIDs: []int64{99002212, 99002213, 99002214}},
	{ID: 2, Threshold: 2000, GiftIDs: []int64{99002215, 99002216, 99002217}},
	{ID: 3, Threshold: 5000, GiftIDs: []int64{99002218, 99002219, 99002220}},
	{ID: 4, Threshold: 10000, GiftIDs: []int64{99002221, 99002222, 99002223}},
	{ID: 5, Threshold: 20000, GiftIDs: []int64{99002224, 99002225, 99002226}},
	{ID: 6, Threshold: 30000, GiftIDs: []int64{99002227, 99002228, 99002229}},
	{ID: 7, Threshold: 40000, GiftIDs: []int64{99002230, 99002231, 99002232}},
}

// MizhuVaultRowCount is the number of is_award slots the client indexes
// (Activity1205.lua:113,149,172).
const MizhuVaultRowCount int64 = 7

// MizhuVaultRows returns a copy of the seven rows.
func MizhuVaultRows() []MizhuVaultRow {
	out := make([]MizhuVaultRow, 0, len(mizhuVaultRows))
	for _, row := range mizhuVaultRows {
		out = append(out, MizhuVaultRow{ID: row.ID, Threshold: row.Threshold, GiftIDs: append([]int64(nil), row.GiftIDs...)})
	}
	return out
}

// MizhuVaultRowOf returns one row by its 1-based row id.
func MizhuVaultRowOf(id int64) (MizhuVaultRow, bool) {
	for _, row := range mizhuVaultRows {
		if row.ID == id {
			return MizhuVaultRow{ID: row.ID, Threshold: row.Threshold, GiftIDs: append([]int64(nil), row.GiftIDs...)}, true
		}
	}
	return MizhuVaultRow{}, false
}

// MizhuVaultChoice validates the client's sub_award_id (the chest position) and
// returns the gift of (position, row).
func MizhuVaultChoice(row MizhuVaultRow, position int64) (int, int64, error) {
	if position < 1 || position > int64(len(row.GiftIDs)) {
		return 0, 0, ErrRefused
	}
	return int(position), row.GiftIDs[position-1], nil
}

// MizhuVaultDetails is the MID 229 object Activity1205.lua reads: the total
// charge (:37,193) and the claimed chest position per row (:113,149,172).
func MizhuVaultDetails(charge int64, awarded map[int64]int64) map[string]any {
	isAward := make([]int64, MizhuVaultRowCount)
	for index, row := range mizhuVaultRows {
		isAward[index] = awarded[row.ID]
	}
	return map[string]any{"charge_count": charge, "is_award": isAward}
}

// SupplyBoxRow is one activity_level_charge_gift2.lua row: the level that opens
// it, its gift and the normal/discounted charge ids.
type SupplyBoxRow struct {
	ID               int64
	Level            int64
	GiftID           int64
	ChargeID         int64
	DiscountChargeID int64
}

var supplyBoxRows = []SupplyBoxRow{
	{ID: 1, Level: 10, GiftID: 91207020, ChargeID: 80004021, DiscountChargeID: 80004026},
	{ID: 2, Level: 20, GiftID: 91207021, ChargeID: 80004022, DiscountChargeID: 80004027},
	{ID: 3, Level: 30, GiftID: 91207022, ChargeID: 80004023, DiscountChargeID: 80004028},
	{ID: 4, Level: 40, GiftID: 91207023, ChargeID: 80004024, DiscountChargeID: 80004029},
	{ID: 5, Level: 50, GiftID: 91207024, ChargeID: 80004025, DiscountChargeID: 80004030},
}

// SupplyBoxRows returns a copy of the five rows.
func SupplyBoxRows() []SupplyBoxRow { return append([]SupplyBoxRow(nil), supplyBoxRows...) }

// SupplyBoxRowOf returns one row by client id.
func SupplyBoxRowOf(id int64) (SupplyBoxRow, bool) {
	for _, row := range supplyBoxRows {
		if row.ID == id {
			return row, true
		}
	}
	return SupplyBoxRow{}, false
}

// SupplyBoxRowOfCharge returns the row one normal or discounted charge id buys.
func SupplyBoxRowOfCharge(chargeID int64) (SupplyBoxRow, bool) {
	for _, row := range supplyBoxRows {
		if row.ChargeID == chargeID || row.DiscountChargeID == chargeID {
			return row, true
		}
	}
	return SupplyBoxRow{}, false
}

// SupplyBoxChargeIDs lists both charge ids of every row.
func SupplyBoxChargeIDs() []int64 {
	out := make([]int64, 0, len(supplyBoxRows)*2)
	for _, row := range supplyBoxRows {
		out = append(out, row.ChargeID, row.DiscountChargeID)
	}
	return out
}

// SupplyBoxDetails is the MID 229 object Activity1213.lua reads: award_infos
// keyed by tostring(row id), each with the purchase flag and the unlock time
// the 12-hour discount counts from (:93-96,162).
func SupplyBoxDetails(level int64, awarded map[int64]bool, unlockedSince time.Time) map[string]any {
	infos := make(map[string]any, len(supplyBoxRows))
	for _, row := range supplyBoxRows {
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

// SupplyBoxPurchaseAllowed refuses a purchase whose row is locked by level or
// already bought through either charge id in this occurrence.
func SupplyBoxPurchaseAllowed(row SupplyBoxRow, level int64, purchased map[int64]bool) error {
	if level < row.Level {
		return ErrRefused
	}
	if purchased[row.ChargeID] || purchased[row.DiscountChargeID] {
		return ErrRefused
	}
	return nil
}

// SupplyBoxDiscountExpired reports whether a discounted charge id is past the
// twelve-hour window that opens with the occurrence (Activity1213.lua:93-94:
// the client keeps the discount while now-open_time <= 43200).
func SupplyBoxDiscountExpired(row SupplyBoxRow, chargeID int64, openTime, at time.Time) bool {
	if chargeID != row.DiscountChargeID {
		return false
	}
	return at.After(openTime.Add(time.Duration(SupplyBoxDiscountSeconds) * time.Second))
}

// DayWindow is the current game day capped at the occurrence start and the
// decision instant (the 05:00 GMT+8 boundary is modes.Day's).
func DayWindow(startsAt, at time.Time) (time.Time, time.Time) {
	from := modes.DayBegins(modes.Day(at))
	if startsAt.After(from) {
		from = startsAt
	}
	return from, at
}

// OccurrenceWindow is the occurrence start capped at the decision instant.
func OccurrenceWindow(startsAt time.Time, endsAt *time.Time, at time.Time) (time.Time, time.Time, bool) {
	to := at
	if endsAt != nil && endsAt.Before(to) {
		to = *endsAt
	}
	if !to.After(startsAt) {
		return time.Time{}, time.Time{}, false
	}
	return startsAt, to, true
}

// GiftIDs lists every gift one activity can grant. Barley Bank grants a
// computed crystal rebate, not a gift row.
func GiftIDs(activityID int64) []int64 {
	switch activityID {
	case PetGrowthActivityID:
		out := make([]int64, 0, len(petGrowthRows)*3)
		for _, row := range petGrowthRows {
			out = append(out, row.GiftIDs...)
		}
		return out
	case BarleyBankActivityID:
		return nil
	case MizhuVaultActivityID:
		out := make([]int64, 0, len(mizhuVaultRows)*3)
		for _, row := range mizhuVaultRows {
			out = append(out, row.GiftIDs...)
		}
		return out
	case SupplyBoxActivityID:
		out := make([]int64, 0, len(supplyBoxRows))
		for _, row := range supplyBoxRows {
			out = append(out, row.GiftID)
		}
		return out
	default:
		return nil
	}
}
