// Package wavee8d1 holds the pure rules of the Wave E8D1 threshold events:
// 1002 Daily Recharge, 1019 Contract Giveaway, 1047 Sakura Recharge Giveaway and
// 1093 Indonesian Junior Date Battle. Each activity projects its MID 229 details
// from existing reads (the commerceprivilege charge ledger and the shared claim
// ledger) and keeps no state table of its own, so adding them needs no
// migration. It reads no clock, transaction or wire type.
package wavee8d1

import (
	"errors"
	"strings"
	"time"

	"gxb.local/backend/v2/internal/domain/modes"
)

const (
	// DailyRechargeActivityID is event 1002 (activity.lua:46).
	DailyRechargeActivityID int64 = 1002
	// ContractGiveawayActivityID is event 1019 (activity.lua:403).
	ContractGiveawayActivityID int64 = 1019
	// SakuraRechargeActivityID is event 1047 (activity.lua:970).
	SakuraRechargeActivityID int64 = 1047
	// IndonesianDateActivityID is event 1093 (activity.lua:1936).
	IndonesianDateActivityID int64 = 1093

	// DailyRechargeDays is activity.lua:46's days/cut-off_time.
	DailyRechargeDays int64 = 3
	// SakuraRechargeDays is activity.lua:970's days/cut-off_time.
	SakuraRechargeDays int64 = 7
	// IndonesianDateDays is activity.lua:1936's days/cut-off_time.
	IndonesianDateDays int64 = 5
	// ContractWindowDays is activity.lua:403's cut-off_time; the client shows
	// cutOffTime - day_count + 1 days left even though days is -1.
	ContractWindowDays int64 = 3
)

var (
	// ErrInvalid is a table, state or claim set the rules cannot express.
	ErrInvalid = errors.New("wave e8d1 invalid")
	// ErrRefused is one permanent claim refusal.
	ErrRefused = errors.New("wave e8d1 refused")
)

// DailyRechargeRow is one activity_day.lua row: a game-day index, the charge
// threshold of that day and its gift.
type DailyRechargeRow struct {
	ID        int64
	Threshold int64
	GiftID    int64
}

// dailyRechargeRows is activity_day.lua:11-31 in row order. The client window
// shows only the row whose id equals details.day_count (Activity1002.lua:148).
var dailyRechargeRows = []DailyRechargeRow{
	{ID: 1, Threshold: 300, GiftID: 90001002},
	{ID: 2, Threshold: 980, GiftID: 90001003},
	{ID: 3, Threshold: 300, GiftID: 90001004},
}

// DailyRechargeRows returns a copy of the three rows.
func DailyRechargeRows() []DailyRechargeRow {
	return append([]DailyRechargeRow(nil), dailyRechargeRows...)
}

// DailyRechargeRowOf returns one row by its 1-based day index.
func DailyRechargeRowOf(id int64) (DailyRechargeRow, bool) {
	if id < 1 || id > int64(len(dailyRechargeRows)) {
		return DailyRechargeRow{}, false
	}
	return dailyRechargeRows[id-1], true
}

// ContractRow is one activity_stone.lua row: the event-day range that opens it,
// the player level it needs and the charge it needs.
type ContractRow struct {
	ID        int64
	DayMin    int64
	DayMax    int64
	Level     int64
	Threshold int64
	GiftID    int64
}

// contractRows is activity_stone.lua:11-31 in row order.
var contractRows = []ContractRow{
	{ID: 1, DayMin: 2, DayMax: 2, Level: 15, Threshold: 0, GiftID: 90001025},
	{ID: 2, DayMin: 1, DayMax: 3, Level: 0, Threshold: 300, GiftID: 90001026},
}

// ContractRows returns a copy of the two rows.
func ContractRows() []ContractRow { return append([]ContractRow(nil), contractRows...) }

// ContractRowOf returns one row by its 1-based award id.
func ContractRowOf(id int64) (ContractRow, bool) {
	if id < 1 || id > int64(len(contractRows)) {
		return ContractRow{}, false
	}
	return contractRows[id-1], true
}

// ContractOpen applies Activity1019.lua:121-144's day, level and charge gates.
// The charge the client compares is player.charge (SelfPlayer.lua:186), the
// lifetime qualifying charge the commerceprivilege root reports.
func ContractOpen(row ContractRow, day, level, lifetimeCharge int64) error {
	if day < row.DayMin || day > row.DayMax {
		return ErrRefused
	}
	if level < row.Level {
		return ErrRefused
	}
	if lifetimeCharge < row.Threshold {
		return ErrRefused
	}
	return nil
}

// SakuraRow is one activity_sakura_charge.lua row.
type SakuraRow struct {
	ID        int64
	Threshold int64
	GiftID    int64
}

// sakuraRows is activity_sakura_charge.lua:11-41 in row order.
var sakuraRows = []SakuraRow{
	{ID: 1, Threshold: 4180, GiftID: 90001244},
	{ID: 2, Threshold: 10280, GiftID: 90001245},
	{ID: 3, Threshold: 14980, GiftID: 90001246},
	{ID: 4, Threshold: 19900, GiftID: 90001247},
	{ID: 5, Threshold: 24900, GiftID: 90001248},
}

// SakuraRows returns a copy of the five rows.
func SakuraRows() []SakuraRow { return append([]SakuraRow(nil), sakuraRows...) }

// SakuraRowOf returns one row by its 1-based award id.
func SakuraRowOf(id int64) (SakuraRow, bool) {
	if id < 1 || id > int64(len(sakuraRows)) {
		return SakuraRow{}, false
	}
	return sakuraRows[id-1], true
}

// DateRow is one activity_date_indonesia.lua row: a sequential date step and
// the charge that opens it.
type DateRow struct {
	ID        int64
	Threshold int64
	GiftID    int64
}

// dateRows is activity_date_indonesia.lua:11-46 in row order.
var dateRows = []DateRow{
	{ID: 1, Threshold: 500, GiftID: 90001394},
	{ID: 2, Threshold: 800, GiftID: 90001395},
	{ID: 3, Threshold: 1000, GiftID: 90001396},
	{ID: 4, Threshold: 1500, GiftID: 90001397},
	{ID: 5, Threshold: 2000, GiftID: 90001398},
	{ID: 6, Threshold: 2500, GiftID: 90001399},
}

// DateRowCount is the number of sequential date steps.
const DateRowCount int64 = 6

// DateRows returns a copy of the six rows.
func DateRows() []DateRow { return append([]DateRow(nil), dateRows...) }

// DateRowOf returns one row by its 1-based step id.
func DateRowOf(id int64) (DateRow, bool) {
	if id < 1 || id > DateRowCount {
		return DateRow{}, false
	}
	return dateRows[id-1], true
}

// GiftIDs lists every gift one activity can grant.
func GiftIDs(activityID int64) []int64 {
	switch activityID {
	case DailyRechargeActivityID:
		return dailyRechargeGiftIDs()
	case ContractGiveawayActivityID:
		out := make([]int64, 0, len(contractRows))
		for _, row := range contractRows {
			out = append(out, row.GiftID)
		}
		return out
	case SakuraRechargeActivityID:
		out := make([]int64, 0, len(sakuraRows))
		for _, row := range sakuraRows {
			out = append(out, row.GiftID)
		}
		return out
	case IndonesianDateActivityID:
		out := make([]int64, 0, len(dateRows))
		for _, row := range dateRows {
			out = append(out, row.GiftID)
		}
		return out
	default:
		return nil
	}
}

func dailyRechargeGiftIDs() []int64 {
	out := make([]int64, 0, len(dailyRechargeRows))
	for _, row := range dailyRechargeRows {
		out = append(out, row.GiftID)
	}
	return out
}

// EventDay is the 1-based game day since the occurrence began. A start inside
// the current game day is day 1; the 05:00 GMT+8 boundary is modes.Day's.
func EventDay(startsAt, at time.Time) int64 {
	day := modes.Day(at) - modes.Day(startsAt) + 1
	if day < 1 {
		return 1
	}
	return day
}

// ClampedEventDay is EventDay limited to an activity that ends after maxDays.
func ClampedEventDay(startsAt, at time.Time, maxDays int64) int64 {
	day := EventDay(startsAt, at)
	if maxDays > 0 && day > maxDays {
		return maxDays
	}
	return day
}

// DayWindow is the current game day capped at the occurrence start and the
// decision instant. The caller reads charge inside it.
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

// DailyRechargeDetails is the MID 229 object Activity1002.lua reads:
// details.day_count (only that day's row is listed, Activity1002.lua:148),
// details.can_award (Activity1002.lua:96), details.is_awarded (:94) and the
// optional details.charge_count ActivityNormal.lua:141-160 shows.
func DailyRechargeDetails(day, charge int64, claimedToday bool) map[string]any {
	row, known := DailyRechargeRowOf(day)
	canAward := !claimedToday && known && charge >= row.Threshold
	return map[string]any{
		"day_count":    day,
		"charge_count": charge,
		"can_award":    flag(canAward),
		"is_awarded":   flag(claimedToday),
	}
}

// ContractDetails is the MID 229 object Activity1019.lua indexes: day_count
// (:41,:121) and the pipe-delimited is_awards vector (:104,:111).
func ContractDetails(day int64, claimedTiers []int64) map[string]any {
	claimed := claimedSet(claimedTiers)
	return map[string]any{
		"day_count":  day,
		"is_awards":  awardsVector(int64(len(contractRows)), claimed),
		"is_awarded": flag(len(claimed) > 0),
	}
}

// SakuraDetails is the MID 229 object Activity1047.lua indexes: charge_count
// (:33,:136) and the pipe-delimited is_awards vector (:111,:137).
func SakuraDetails(charge int64, claimedTiers []int64) map[string]any {
	claimed := claimedSet(claimedTiers)
	return map[string]any{
		"charge_count": charge,
		"is_awards":    awardsVector(int64(len(sakuraRows)), claimed),
		"is_awarded":   flag(len(claimed) > 0),
	}
}

// DateDetails is the MID 229 object Activity1093.lua indexes: day_count
// (:65,:172,:204) and charge_count (:180,:193). day_count is the first
// unclaimed date step, or 0 once every step is claimed, which is the 100%
// branch of the window's progress bar (Activity1093.lua:66-69) and the
// all-done branch of initBottom (:172,:235).
func DateDetails(charge int64, claimedTiers []int64) map[string]any {
	day := FirstUnclaimedDateStep(claimedTiers)
	return map[string]any{
		"day_count":    day,
		"charge_count": charge,
		"is_awarded":   flag(day == 0),
	}
}

// FirstUnclaimedDateStep is the first sequential date step the player has not
// claimed, or 0 when all six are claimed.
func FirstUnclaimedDateStep(claimedTiers []int64) int64 {
	claimed := claimedSet(claimedTiers)
	for id := int64(1); id <= DateRowCount; id++ {
		if _, found := claimed[id]; !found {
			return id
		}
	}
	return 0
}

// DateClaimAllowed applies the sequential progression and the cumulative
// charge threshold of one date step. claimed must exclude the step being
// reserved: the shared entitlements service inserts the claim row before the
// eligibility callback runs.
func DateClaimAllowed(row DateRow, claimedTiers []int64, charge int64) error {
	if first := FirstUnclaimedDateStep(claimedTiers); first != row.ID {
		return ErrRefused
	}
	if charge < row.Threshold {
		return ErrRefused
	}
	return nil
}

func claimedSet(tiers []int64) map[int64]struct{} {
	claimed := make(map[int64]struct{}, len(tiers))
	for _, tier := range tiers {
		claimed[tier] = struct{}{}
	}
	return claimed
}

// awardsVector is the "0|1|..." string the windows index 1-based by award id.
func awardsVector(count int64, claimed map[int64]struct{}) string {
	if count <= 0 {
		return ""
	}
	parts := make([]string, count)
	for id := int64(1); id <= count; id++ {
		parts[id-1] = "0"
		if _, found := claimed[id]; found {
			parts[id-1] = "1"
		}
	}
	return strings.Join(parts, "|")
}

func flag(value bool) int64 {
	if value {
		return 1
	}
	return 0
}
