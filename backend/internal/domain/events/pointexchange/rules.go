// Package pointexchange holds event 1018's pure Point Exchange rules
// (I11A_EVENTS_WAVE_E5_V1 section 1.1): the seven activity_integral.lua rows,
// the five activity_mission.lua daily missions and the MID 229 details object.
// It reads no clock, transaction or wire type.
package pointexchange

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"gxb.local/backend/v2/internal/domain/modes"
)

// ActivityID is the client activity id (activity.lua:381).
const ActivityID int64 = 1018

// PolicyID is the contract identity the claim receipt records.
const PolicyID = "EVENT_POINTEXCHANGE_I11A"

// PeriodPrefix marks one exchange claim row of this activity.
const PeriodPrefix = "ex:"

const (
	// ExchangeRowCount is the number of activity_integral.lua offers.
	ExchangeRowCount = 7
	// MissionRowCount is the number of activity_mission.lua daily missions.
	MissionRowCount = 5
	// EarnDays is the client's point-earning window: Activity1018.lua:73
	// reports finished after day_count 7.
	EarnDays int64 = 7
	// MissionPoints is the gift of one completed mission (activity_mission.lua
	// integral 5).
	MissionPoints int64 = 5
	// MaxDailyPoints is five completed missions (I11A_EVENTS_WAVE_E5_V1 1.1).
	MaxDailyPoints int64 = MissionRowCount * MissionPoints
)

var (
	// ErrInvalid is a state or argument the rules cannot express.
	ErrInvalid = errors.New("point exchange invalid")
	// ErrRefused is one permanent exchange refusal.
	ErrRefused = errors.New("point exchange refused")
	// ErrInsufficientPoints is the point cost exceeding the earned balance.
	ErrInsufficientPoints = errors.New("point exchange insufficient points")
)

// ExchangeRow is one activity_integral.lua row: the client award id, the gift
// it grants, the point cost, the per-occurrence exchange limit (zero is
// unlimited) and the first game day it opens.
type ExchangeRow struct {
	ID            int64
	GiftID        int64
	PointCost     int64
	ExchangeLimit int64
	BeginDay      int64
}

var exchangeRows = []ExchangeRow{
	{ID: 10001, GiftID: 90003004, PointCost: 25, ExchangeLimit: 1, BeginDay: 7},
	{ID: 10002, GiftID: 90003007, PointCost: 35, ExchangeLimit: 1, BeginDay: 3},
	{ID: 10003, GiftID: 90003002, PointCost: 5, ExchangeLimit: 0, BeginDay: 0},
	{ID: 10004, GiftID: 90003005, PointCost: 10, ExchangeLimit: 0, BeginDay: 0},
	{ID: 10005, GiftID: 90003001, PointCost: 15, ExchangeLimit: 0, BeginDay: 0},
	{ID: 10006, GiftID: 90003003, PointCost: 15, ExchangeLimit: 0, BeginDay: 0},
	{ID: 10007, GiftID: 90003006, PointCost: 15, ExchangeLimit: 0, BeginDay: 0},
}

// Rows returns a copy of the activity_integral.lua rows.
func Rows() []ExchangeRow {
	return append([]ExchangeRow(nil), exchangeRows...)
}

// RowOf returns the row with the client award id, never a different row.
func RowOf(id int64) (ExchangeRow, bool) {
	for _, row := range exchangeRows {
		if row.ID == id {
			return row, true
		}
	}
	return ExchangeRow{}, false
}

// GiftIDs lists every gift the activity can grant in row order.
func GiftIDs() []int64 {
	ids := make([]int64, 0, ExchangeRowCount)
	for _, row := range exchangeRows {
		ids = append(ids, row.GiftID)
	}
	return ids
}

// MissionRow is one activity_mission.lua daily mission: the client id, the
// action target and the points one completion grants.
type MissionRow struct {
	ID     int64
	Target int64
	Points int64
}

var missionRows = []MissionRow{
	{ID: 10001, Target: 1, Points: MissionPoints},
	{ID: 10002, Target: 2, Points: MissionPoints},
	{ID: 10003, Target: 3, Points: MissionPoints},
	{ID: 10004, Target: 3, Points: MissionPoints},
	{ID: 10005, Target: 1, Points: MissionPoints},
}

// Missions returns a copy of the activity_mission.lua rows.
func Missions() []MissionRow {
	return append([]MissionRow(nil), missionRows...)
}

// MissionIDs lists the mission ids in client row order.
func MissionIDs() []int64 {
	ids := make([]int64, 0, MissionRowCount)
	for _, mission := range missionRows {
		ids = append(ids, mission.ID)
	}
	return ids
}

// Record is the claim-ledger view one stored row contributes.
type Record struct {
	Tier   int64
	Period string
}

// ExchangePeriod is the claim-ledger period of the ordinal-th (1-based)
// exchange of one award row, so several unlimited buys stay distinct rows.
func ExchangePeriod(ordinal int64) string {
	return PeriodPrefix + strconv.FormatInt(ordinal, 10)
}

// DayCount is the 1-based game day since the occurrence began. The client
// itself tests day_count > 7, so the value is not clamped.
func DayCount(startsAt, at time.Time) int64 {
	if startsAt.IsZero() || at.IsZero() {
		return 1
	}
	day := modes.Day(at.UTC()) - modes.Day(startsAt.UTC()) + 1
	if day < 1 {
		return 1
	}
	return day
}

// DayWindow is the half-open [from, to) game day of the occurrence's day-th
// (1-based) day, with from raised to the occurrence start so play before a
// fresh occurrence never counts.
func DayWindow(startsAt time.Time, day int64) (time.Time, time.Time) {
	first := modes.Day(startsAt.UTC())
	from := modes.DayBegins(first + day - 1)
	if startsAt.UTC().After(from) {
		from = startsAt.UTC()
	}
	return from, modes.DayBegins(first + day)
}

// CompletedMissions counts the missions whose action progress reached target.
func CompletedMissions(progress []int64) int64 {
	if len(progress) != MissionRowCount {
		return 0
	}
	var completed int64
	for index, mission := range missionRows {
		if progress[index] >= mission.Target {
			completed++
		}
	}
	return completed
}

// DailyPoints is the points of one day's completed missions.
func DailyPoints(completed int64) int64 {
	if completed <= 0 {
		return 0
	}
	if completed > MissionRowCount {
		completed = MissionRowCount
	}
	return completed * MissionPoints
}

// EarnedPoints sums the earning days' completed missions. perDay holds one
// progress vector per occurrence day; days beyond EarnDays earn nothing.
func EarnedPoints(perDay [][]int64) int64 {
	var earned int64
	for day, progress := range perDay {
		if int64(day+1) > EarnDays {
			break
		}
		earned += DailyPoints(CompletedMissions(progress))
	}
	return earned
}

// ExchangeCounts returns the exchanges per award row id (index 0 is row 1).
func ExchangeCounts(records []Record) []int64 {
	counts := make([]int64, ExchangeRowCount)
	for _, record := range records {
		row, found := RowOf(record.Tier)
		if !found || !strings.HasPrefix(record.Period, PeriodPrefix) {
			continue
		}
		counts[indexOf(row.ID)]++
	}
	return counts
}

// SpentPoints sums the point cost of every exchange claim row.
func SpentPoints(records []Record) int64 {
	var spent int64
	for _, record := range records {
		row, found := RowOf(record.Tier)
		if !found || !strings.HasPrefix(record.Period, PeriodPrefix) {
			continue
		}
		spent += row.PointCost
	}
	return spent
}

func indexOf(id int64) int {
	for index, row := range exchangeRows {
		if row.ID == id {
			return index
		}
	}
	return 0
}

// CheckExchange applies the open-day, exchange-limit and point-cost gates.
func CheckExchange(row ExchangeRow, dayCount, bought, integral int64) error {
	if _, found := RowOf(row.ID); !found {
		return fmt.Errorf("%w: unknown row %d", ErrInvalid, row.ID)
	}
	if dayCount < row.BeginDay {
		return fmt.Errorf("%w: row %d opens on day %d", ErrRefused, row.ID, row.BeginDay)
	}
	if bought < 0 || (row.ExchangeLimit > 0 && bought >= row.ExchangeLimit) {
		return fmt.Errorf("%w: row %d reached its limit %d", ErrRefused, row.ID, row.ExchangeLimit)
	}
	if integral < row.PointCost {
		return fmt.Errorf("%w: row %d costs %d", ErrInsufficientPoints, row.ID, row.PointCost)
	}
	return nil
}

// Details is the MID 229 object Activity1018.lua reads.
func Details(dayCount, dailyPoints, integral, endTime int64, exchangeNums, missionNums []int64) (map[string]any, error) {
	if dayCount < 1 || dailyPoints < 0 || integral < 0 || endTime <= 0 {
		return nil, fmt.Errorf("%w: day=%d daily=%d integral=%d end=%d", ErrInvalid, dayCount, dailyPoints, integral, endTime)
	}
	if len(exchangeNums) != ExchangeRowCount || len(missionNums) != MissionRowCount {
		return nil, fmt.Errorf("%w: %d exchanges and %d missions", ErrInvalid, len(exchangeNums), len(missionNums))
	}
	for _, value := range exchangeNums {
		if value < 0 {
			return nil, fmt.Errorf("%w: negative exchange count", ErrInvalid)
		}
	}
	for _, value := range missionNums {
		if value < 0 {
			return nil, fmt.Errorf("%w: negative mission progress", ErrInvalid)
		}
	}
	awardIDs := make([]int64, 0, ExchangeRowCount)
	for _, row := range exchangeRows {
		awardIDs = append(awardIDs, row.ID)
	}
	return map[string]any{
		"day_count":      dayCount,
		"daily_integral": dailyPoints,
		"integral":       integral,
		"end_time":       endTime,
		"award_ids":      awardIDs,
		"exchange_nums":  exchangeNums,
		"mission_ids":    MissionIDs(),
		"mission_nums":   missionNums,
	}, nil
}
