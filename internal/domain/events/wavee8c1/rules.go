// Package wavee8c1 holds the pure rules of the Wave E8C1 holiday and
// anniversary activities: 1017 Halloween login gift, 1041 Lantern Festival
// riddle, 1066 first-anniversary cake and 1095 anniversary share. Each
// activity projects its MID 229 details from the occurrence clock and the
// shared player_event_claims ledger; none keeps a state table of its own, so
// adding them needs no migration. It reads no transaction, clock or wire type.
package wavee8c1

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"gxb.local/backend/v2/internal/domain/modes"
)

const (
	// HalloweenActivityID is event 1017 (enums.lua:1720, activity.lua:361).
	HalloweenActivityID int64 = 1017
	// LanternActivityID is event 1041 (enums.lua:1744, activity.lua:865).
	LanternActivityID int64 = 1041
	// AnniversaryCakeActivityID is event 1066 (activity.lua:1369).
	AnniversaryCakeActivityID int64 = 1066
	// AnniversaryShareActivityID is event 1095 (activity.lua:1978).
	AnniversaryShareActivityID int64 = 1095

	// HalloweenDays is activity.lua:366's days/cut-off_time.
	HalloweenDays int64 = 3
	// LanternDays is activity.lua:870's days/cut-off_time (six lanterns, one a day).
	LanternDays int64 = 6
	// AnniversaryCakeDays is activity.lua:1374's days/cut-off_time.
	AnniversaryCakeDays int64 = 5
	// AnniversaryShareDays is activity.lua:1983's days/cut-off_time.
	AnniversaryShareDays int64 = 7
)

// ErrInvalid is an activity, day or claim set the rules cannot express.
var ErrInvalid = errors.New("wave e8c1 invalid")

// Row is one client gift row: the table's 1-based id and its gift id.
type Row struct {
	ID     int64
	GiftID int64
}

// halloweenRows is data/tables/activity_mid_autumn.lua's three rows, whose
// names the 1017 window shows (Activity1017.lua:49,70,77).
var halloweenRows = []Row{
	{ID: 1, GiftID: 90001022},
	{ID: 2, GiftID: 90001023},
	{ID: 3, GiftID: 90001024},
}

// cakeRows is data/tables/activity_anniversary_cake.lua's five rows.
var cakeRows = []Row{
	{ID: 1, GiftID: 90001386},
	{ID: 2, GiftID: 90001387},
	{ID: 3, GiftID: 90001388},
	{ID: 4, GiftID: 90001389},
	{ID: 5, GiftID: 90001390},
}

// shareRows is event 1095's single gift row, the activity.lua:1982 gift column
// the window claims with award_id 1 (Activity1095.lua:63).
var shareRows = []Row{{ID: 1, GiftID: 99010001}}

// Rows returns a copy of one activity's gift rows.
func Rows(activityID int64) []Row {
	switch activityID {
	case HalloweenActivityID:
		return append([]Row(nil), halloweenRows...)
	case AnniversaryCakeActivityID:
		return append([]Row(nil), cakeRows...)
	case AnniversaryShareActivityID:
		return append([]Row(nil), shareRows...)
	default:
		return nil
	}
}

// RowOf returns one activity row by its 1-based id.
func RowOf(activityID, id int64) (Row, bool) {
	rows := Rows(activityID)
	if id < 1 || id > int64(len(rows)) {
		return Row{}, false
	}
	return rows[id-1], true
}

// GiftIDs lists every gift one activity can grant. 1041 has no MID 231 claim:
// its rewards arrive through the unbuilt riddle answer reply.
func GiftIDs(activityID int64) []int64 {
	rows := Rows(activityID)
	out := make([]int64, 0, len(rows))
	for _, row := range rows {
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

// HalloweenDetails is the MID 229 object Activity1017.lua indexes: day_count
// (:42,:45,:47), can_award and is_awarded (:48-51) and the pipe-delimited
// is_awards vector (:86-93). Only the row whose id equals day_count is
// claimable; earlier rows read as expired and later rows as not begun.
func HalloweenDetails(day int64, claimed []int64) map[string]any {
	count := int64(len(halloweenRows))
	day = clampDay(day, count)
	set := claimedSet(claimed)
	row, known := RowOf(HalloweenActivityID, day)
	claimedToday := false
	if known {
		_, claimedToday = set[row.ID]
	}
	return map[string]any{
		"day_count":  day,
		"can_award":  flag(!claimedToday && known),
		"is_awarded": flag(claimedToday),
		"is_awards":  pipeFlags(count, set),
	}
}

// CakeDetails is the MID 229 object Activity1066.lua indexes: day
// (:21,:45,:50,:90) and award_flag (:51,:57). award_flag is the 1-based day
// vector the window indexes as award_flag[day].
func CakeDetails(day int64, claimed []int64) map[string]any {
	day = clampDay(day, int64(len(cakeRows)))
	return map[string]any{
		"day":        day,
		"award_flag": CakeAwardFlags(claimed),
	}
}

// CakeAwardFlags is the day vector Activity1066.lua reads twice: details
// (:51,:57) and the act_info block of the claim reply (:186).
func CakeAwardFlags(claimed []int64) []int64 {
	set := claimedSet(claimed)
	flags := make([]int64, len(cakeRows))
	for index, row := range cakeRows {
		if _, present := set[row.ID]; present {
			flags[index] = 1
		}
	}
	return flags
}

// ShareDetails is the MID 229 object Activity1095.lua reads: is_award (:62).
func ShareDetails(claimed []int64) map[string]any {
	set := claimedSet(claimed)
	_, claimedOnce := set[1]
	return map[string]any{"is_award": flag(claimedOnce)}
}

// LanternDetails is the MID 229 object Activity1041.lua indexes: days
// (:28,:60,:72,...) and the 1-based subject_status, ans_status and open_time
// vectors (:29-31,:35,:39,:70). days is the day whose lantern is open; the
// other three vectors stay zero because events 1041's riddle producers
// (MID 242 open subject, 243 answer, 244 select award) are not built.
func LanternDetails(day int64) map[string]any {
	day = clampDay(day, LanternDays)
	return map[string]any{
		"days":           day,
		"subject_status": make([]int64, LanternDays),
		"ans_status":     make([]int64, LanternDays),
		"open_time":      make([]int64, LanternDays),
	}
}

// ClaimRow is the row one claim may grant. 1017 and 1066 pick the current
// clamped event day's row with no award id; 1095 names award id 1.
func ClaimRow(activityID, requested int64) (Row, error) {
	switch activityID {
	case HalloweenActivityID:
		row, found := RowOf(activityID, requested)
		if !found {
			return Row{}, fmt.Errorf("%w: day %d", ErrInvalid, requested)
		}
		return row, nil
	case AnniversaryCakeActivityID:
		row, found := RowOf(activityID, requested)
		if !found {
			return Row{}, fmt.Errorf("%w: day %d", ErrInvalid, requested)
		}
		return row, nil
	case AnniversaryShareActivityID:
		if requested != 1 {
			return Row{}, fmt.Errorf("%w: award %d", ErrInvalid, requested)
		}
		return shareRows[0], nil
	default:
		return Row{}, fmt.Errorf("%w: activity %d", ErrInvalid, activityID)
	}
}

func clampDay(day, count int64) int64 {
	if day < 1 {
		return 1
	}
	if day > count {
		return count
	}
	return day
}

func claimedSet(tiers []int64) map[int64]struct{} {
	claimed := make(map[int64]struct{}, len(tiers))
	for _, tier := range tiers {
		claimed[tier] = struct{}{}
	}
	return claimed
}

// pipeFlags is the "0|1|..." string the windows index 1-based by row id.
func pipeFlags(count int64, claimed map[int64]struct{}) string {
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
