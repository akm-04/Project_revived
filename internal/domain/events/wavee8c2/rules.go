// Package wavee8c2 holds the pure rules of the Wave E8C2 activity windows:
// 1061 Dragon Boat Zongzi, 1081 Single Dog Gift, 1101 Scholarship Gift and
// 1192 Wipe-Test Recharge Rebate. Each projects its MID 229 details from the
// shared claim ledger or an existing commerce read; 1061 and 1081 add a MID 231
// claim arm. No rule here reads a clock, transaction or wire type.
package wavee8c2

import (
	"errors"
	"time"

	"gxb.local/backend/v2/internal/domain/modes"
)

const (
	// ZongziActivityID is event 1061 (activity.lua:1264).
	ZongziActivityID int64 = 1061
	// SingleDogActivityID is event 1081 (activity.lua:1684).
	SingleDogActivityID int64 = 1081
	// ScholarshipActivityID is event 1101 (activity.lua:2104).
	ScholarshipActivityID int64 = 1101
	// WipeRebateActivityID is event 1192 (activity.lua:4015).
	WipeRebateActivityID int64 = 1192

	// ZongziDays is activity.lua:1264's days/cut-off_time.
	ZongziDays int64 = 5
	// ZongziPositions is the five zongzi a player may eat each game day
	// (Activity1061.lua:121-146 loops 1..5).
	ZongziPositions int64 = 5
	// ZongziDoneGiftCount is the gift_count the client shows as finished
	// (Activity1061.lua:94 "> 5").
	ZongziDoneGiftCount int64 = 6

	// SingleDogGiftStart is misc.lua:2896 single_doggift_time, the absolute
	// second the client opens the box (Activity1081.lua:333).
	SingleDogGiftStart int64 = 1510369860
	// SingleDogGiftLength is misc.lua:7138 single_doggift_time_length: the
	// one-hour online window after SingleDogGiftStart.
	SingleDogGiftLength int64 = 3600
	// SingleDogOnlineGiftID is misc.lua:2902 single_doggift_online.
	SingleDogOnlineGiftID int64 = 90001559
	// SingleDogOfflineGiftID is misc.lua:2908 single_doggift_offline.
	SingleDogOfflineGiftID int64 = 90001567

	// ScholarshipDays is activity.lua:2104's days/cut-off_time and the 604800
	// seconds Activity1101.lua:172 adds to details.begin_time.
	ScholarshipDays int64 = 7
)

var (
	// ErrRefused is one claim refusal.
	ErrRefused = errors.New("wave e8c2 refused")
)

// ZongziType is one activity_zongzi_type.lua row: the reply's zongzi_id, its
// 1..5 position and the gift that position grants.
type ZongziType struct {
	ID       int64
	Position int64
	GiftID   int64
}

// zongziTypes is activity_zongzi_type.lua:11-171 in row order: day one is ids
// 1..5 (positions 1..5), day two ids 6..10, and so on through day five.
var zongziTypes = []ZongziType{
	{ID: 1, Position: 1, GiftID: 90001301},
	{ID: 2, Position: 2, GiftID: 90001302},
	{ID: 3, Position: 3, GiftID: 90001303},
	{ID: 4, Position: 4, GiftID: 90001304},
	{ID: 5, Position: 5, GiftID: 90001305},
	{ID: 6, Position: 1, GiftID: 90001306},
	{ID: 7, Position: 2, GiftID: 90001307},
	{ID: 8, Position: 3, GiftID: 90001308},
	{ID: 9, Position: 4, GiftID: 90001309},
	{ID: 10, Position: 5, GiftID: 90001310},
	{ID: 11, Position: 1, GiftID: 90001311},
	{ID: 12, Position: 2, GiftID: 90001312},
	{ID: 13, Position: 3, GiftID: 90001313},
	{ID: 14, Position: 4, GiftID: 90001314},
	{ID: 15, Position: 5, GiftID: 90001315},
	{ID: 16, Position: 1, GiftID: 90001316},
	{ID: 17, Position: 2, GiftID: 90001317},
	{ID: 18, Position: 3, GiftID: 90001318},
	{ID: 19, Position: 4, GiftID: 90001319},
	{ID: 20, Position: 5, GiftID: 90001320},
	{ID: 21, Position: 1, GiftID: 90001321},
	{ID: 22, Position: 2, GiftID: 90001322},
	{ID: 23, Position: 3, GiftID: 90001323},
	{ID: 24, Position: 4, GiftID: 90001324},
	{ID: 25, Position: 5, GiftID: 90001325},
}

// zongziWaitTimes is activity_zongzi.lua's time column, the same five values
// for every day: the seconds after the previous eat that the next one opens
// (Activity1061.lua:50,59).
var zongziWaitTimes = []int64{0, 300, 900, 2400, 5400}

// ZongziWaitTimes returns a copy of the five wait seconds.
func ZongziWaitTimes() []int64 { return append([]int64(nil), zongziWaitTimes...) }

// ZongziTypeOf returns the type row of one day and position.
func ZongziTypeOf(day, position int64) (ZongziType, bool) {
	if day < 1 || day > ZongziDays || position < 1 || position > ZongziPositions {
		return ZongziType{}, false
	}
	return zongziTypes[(day-1)*ZongziPositions+position-1], true
}

// ZongziGiftIDs lists the 25 gifts the activity can grant.
func ZongziGiftIDs() []int64 {
	out := make([]int64, 0, len(zongziTypes))
	for _, row := range zongziTypes {
		out = append(out, row.GiftID)
	}
	return out
}

// ZongziTier is the shared claim row a day and position reserve. Day and
// position each stay 1..5, so day*10+position is unique per occurrence.
func ZongziTier(day, position int64) int64 { return day*10 + position }

// ClaimMark is one shared claim row the rules read: its tier and the instant
// the grant was reserved.
type ClaimMark struct {
	Tier      int64
	ClaimedAt time.Time
}

// ZongziDay is the 1-based game day since the occurrence began, clamped to the
// five days activity.lua:1264 declares. The 05:00 GMT+8 boundary is modes.Day's.
func ZongziDay(startsAt, at time.Time) int64 {
	day := modes.Day(at) - modes.Day(startsAt) + 1
	if day < 1 {
		return 1
	}
	if day > ZongziDays {
		return ZongziDays
	}
	return day
}

// ZongziState is the current day's eaten positions, how many were eaten and
// the latest eat instant.
type ZongziState struct {
	Positions [ZongziPositions + 1]bool
	Eaten     int64
	Latest    time.Time
}

// ZongziDayState reads only the marks of one day; previous days stay out of
// today's positions and wait.
func ZongziDayState(day int64, marks []ClaimMark) ZongziState {
	state := ZongziState{}
	for _, mark := range marks {
		markDay, position := mark.Tier/10, mark.Tier%10
		if markDay != day || position < 1 || position > ZongziPositions {
			continue
		}
		if state.Positions[position] {
			continue
		}
		state.Positions[position] = true
		state.Eaten++
		if mark.ClaimedAt.After(state.Latest) {
			state.Latest = mark.ClaimedAt
		}
	}
	return state
}

// ZongziDetails is the MID 229/231 activity_info object Activity1061.lua reads:
// day_count (:50), gift_count (:54), awarded_time (:59) and rewarded_pos (:143).
func ZongziDetails(day int64, marks []ClaimMark) map[string]any {
	state := ZongziDayState(day, marks)
	giftCount := state.Eaten + 1
	if giftCount > ZongziDoneGiftCount {
		giftCount = ZongziDoneGiftCount
	}
	rewarded := make([]int64, ZongziPositions)
	for position := int64(1); position <= ZongziPositions; position++ {
		if state.Positions[position] {
			rewarded[position-1] = 1
		}
	}
	awardTime := int64(0)
	if !state.Latest.IsZero() {
		awardTime = state.Latest.Unix()
	}
	return map[string]any{
		"day_count":    day,
		"gift_count":   giftCount,
		"award_time":   awardTime,
		"rewarded_pos": rewarded,
	}
}

// ZongziEligible applies the client's wait gate (Activity1061.lua:54-67) to a
// fresh eat. marks must exclude the row being reserved; the shared entitlement
// inserts that row before this callback runs.
func ZongziEligible(day, position int64, marks []ClaimMark, at time.Time) error {
	if _, known := ZongziTypeOf(day, position); !known {
		return ErrRefused
	}
	state := ZongziDayState(day, marks)
	if state.Positions[position] {
		return ErrRefused
	}
	if state.Eaten >= ZongziPositions {
		return ErrRefused
	}
	if state.Eaten == 0 {
		return nil
	}
	wait := time.Duration(zongziWaitTimes[state.Eaten]) * time.Second
	if at.Before(state.Latest.Add(wait)) {
		return ErrRefused
	}
	return nil
}

// SingleDogDetails is the MID 229 object Activity1081.lua reads: only
// details.is_reward (:76-82, :294).
func SingleDogDetails(claimed bool) map[string]any {
	return map[string]any{"is_reward": flag(claimed)}
}

// SingleDogOpen reports whether the client lets the box be opened
// (Activity1081.lua:333).
func SingleDogOpen(at time.Time) bool { return at.Unix() >= SingleDogGiftStart }

// SingleDogGiftID picks the online gift inside the one-hour window and the
// offline gift after it (Activity1081.lua:76-82).
func SingleDogGiftID(at time.Time) int64 {
	second := at.Unix()
	if second >= SingleDogGiftStart && second <= SingleDogGiftStart+SingleDogGiftLength {
		return SingleDogOnlineGiftID
	}
	return SingleDogOfflineGiftID
}

// ScholarshipDetails is the MID 229 object Activity1101.lua:171 reads: the
// occurrence start, which the window counts seven days from.
func ScholarshipDetails(startsAt time.Time) map[string]any {
	return map[string]any{"begin_time": startsAt.Unix()}
}

// WipeRebateDetails is the MID 229 object Activity1192.lua:28-29 reads: the
// lifetime qualifying charge and the ordinary month-card flag.
func WipeRebateDetails(lifetimeCharge int64, monthCard bool) map[string]any {
	return map[string]any{
		"base_info": map[string]any{
			"charge":         lifetimeCharge,
			"has_month_card": flag(monthCard),
		},
	}
}

func flag(value bool) int64 {
	if value {
		return 1
	}
	return 0
}
