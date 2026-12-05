package flipgift

import (
	"encoding/binary"
	"errors"
	"fmt"
	"hash/fnv"

	"gxb.local/backend/v2/internal/domain/events"
)

var (
	// ErrInvalid is a request or table the rules cannot express.
	ErrInvalid = errors.New("flipgift: invalid request")
	// ErrRefused is a permanent rule refusal (spent free flip, unearned flip).
	ErrRefused = errors.New("flipgift: refused")
)

// State is one player's progress in one occurrence of either gift event.
type State struct {
	FlipCount   int64
	LastFreeDay int64
	CatClaimed  int64
}

// NewState is the empty progress of a player who has not played.
func NewState() State { return State{} }

// Cost is one summon request's price.
type Cost struct {
	Crystal int64
	Ticket  int64
}

// SummonResult is one summon request's terminal effects.
type SummonResult struct {
	State  State
	Awards []events.RewardLine
	Cost   Cost
}

// RecordInfo is the client's cat progress: cur_num wraps every PityThreshold
// flips and record counts the cat rewards not yet claimed.
func RecordInfo(flipCount, catClaimed int64) (curNum int64, record int64) {
	if flipCount < 0 {
		flipCount = 0
	}
	if catClaimed < 0 {
		catClaimed = 0
	}
	curNum = flipCount % PityThreshold
	record = flipCount/PityThreshold - catClaimed
	if record < 0 {
		record = 0
	}
	return curNum, record
}

// FreeSummonTimes is event 1121's lazy daily free flip: one when the player has
// not taken today's free flip in this occurrence, zero otherwise.
func FreeSummonTimes(state State, currentGameDay int64) int64 {
	if state.LastFreeDay == currentGameDay {
		return 0
	}
	return 1
}

// AvailableTimes is event 1122's earned flips not yet drawn:
// max(0, floor(rechargedDiamonds/100) - flipCount).
func AvailableTimes(rechargedDiamonds, flipCount int64) int64 {
	if rechargedDiamonds < 0 {
		rechargedDiamonds = 0
	}
	times := rechargedDiamonds/ChargeDiamondPerFlip - flipCount
	if times < 0 {
		return 0
	}
	return times
}

// ConsumeGiftDetails is event 1121's MID 229 details object.
func ConsumeGiftDetails(state State, currentGameDay int64) map[string]any {
	curNum, record := RecordInfo(state.FlipCount, state.CatClaimed)
	return map[string]any{
		"free_summon_times": FreeSummonTimes(state, currentGameDay),
		"record_info":       recordInfo(curNum, record),
	}
}

// ChargeGiftDetails is event 1122's MID 229 details object.
func ChargeGiftDetails(state State, rechargedDiamonds int64) map[string]any {
	curNum, record := RecordInfo(state.FlipCount, state.CatClaimed)
	return map[string]any{
		"times":       AvailableTimes(rechargedDiamonds, state.FlipCount),
		"record_info": recordInfo(curNum, record),
	}
}

func recordInfo(curNum, record int64) map[string]any {
	return map[string]any{"cur_num": curNum, "record": record}
}

// SummonType is the summon_type the client sends for one activity.
func SummonType(activityID int64) (int64, bool) {
	switch activityID {
	case ConsumeGiftActivityID:
		return ConsumeSummonType, true
	case ChargeGiftActivityID:
		return ChargeSummonType, true
	default:
		return 0, false
	}
}

// ConsumeGift applies one event 1121 summon: index 1 is the lazy free single,
// 2 the 200-crystal single, 3 the 950-crystal five and 4 the ticket single.
func ConsumeGift(state State, currentGameDay, index, occurrenceID, playerID int64) (SummonResult, error) {
	count, cost, err := consumeMode(index)
	if err != nil {
		return SummonResult{}, err
	}
	if index == 1 {
		if state.LastFreeDay == currentGameDay {
			return SummonResult{}, fmt.Errorf("%w: the daily free flip is spent", ErrRefused)
		}
		state.LastFreeDay = currentGameDay
	}
	awards, err := drawNormal(ConsumeGiftActivityID, occurrenceID, playerID, state.FlipCount, count)
	if err != nil {
		return SummonResult{}, err
	}
	state.FlipCount += count
	return SummonResult{State: state, Awards: awards, Cost: cost}, nil
}

// ChargeGift applies one event 1122 summon: index 1 draws one earned flip and
// index 2 draws five. Earned flips come from diamonds charged in the occurrence.
func ChargeGift(state State, rechargedDiamonds, index, occurrenceID, playerID int64) (SummonResult, error) {
	count, err := chargeMode(index)
	if err != nil {
		return SummonResult{}, err
	}
	if AvailableTimes(rechargedDiamonds, state.FlipCount) < count {
		return SummonResult{}, fmt.Errorf("%w: %d flips are not available", ErrRefused, count)
	}
	awards, err := drawNormal(ChargeGiftActivityID, occurrenceID, playerID, state.FlipCount, count)
	if err != nil {
		return SummonResult{}, err
	}
	state.FlipCount += count
	return SummonResult{State: state, Awards: awards}, nil
}

// CatClaim grants one due cat reward (MID 231). A claim consumes one record
// step and returns the activity's rare dropbox row.
func CatClaim(activityID int64, state State) (State, []events.RewardLine, error) {
	_, record := RecordInfo(state.FlipCount, state.CatClaimed)
	if record <= 0 {
		return state, nil, fmt.Errorf("%w: no cat reward is due", ErrRefused)
	}
	drop, found := rareDropboxes[activityID]
	if !found {
		return state, nil, fmt.Errorf("%w: rare dropbox of %d", ErrInvalid, activityID)
	}
	state.CatClaimed++
	return state, []events.RewardLine{drop.rewardLine()}, nil
}

func consumeMode(index int64) (int64, Cost, error) {
	switch index {
	case 1:
		return 1, Cost{}, nil
	case 2:
		return 1, Cost{Crystal: ConsumeOnceCost}, nil
	case 3:
		return 5, Cost{Crystal: ConsumeFiveCost}, nil
	case 4:
		return 1, Cost{Ticket: 1}, nil
	default:
		return 0, Cost{}, fmt.Errorf("%w: consume summon index %d", ErrInvalid, index)
	}
}

func chargeMode(index int64) (int64, error) {
	switch index {
	case 1:
		return 1, nil
	case 2:
		return 5, nil
	default:
		return 0, fmt.Errorf("%w: charge summon index %d", ErrInvalid, index)
	}
}

func drawNormal(activityID, occurrenceID, playerID, firstIndex, count int64) ([]events.RewardLine, error) {
	pool, found := normalDropboxes[activityID]
	if !found || count <= 0 || firstIndex < 0 {
		return nil, fmt.Errorf("%w: normal dropbox of %d", ErrInvalid, activityID)
	}
	total := int64(0)
	for _, drop := range pool {
		total += drop.Rate
	}
	if total <= 0 {
		return nil, fmt.Errorf("%w: normal dropbox weights of %d", ErrInvalid, activityID)
	}
	lines := make([]events.RewardLine, 0, count)
	for offset := int64(0); offset < count; offset++ {
		drop := pick(pool, total, drawValue(occurrenceID, playerID, firstIndex+offset))
		lines = append(lines, drop.rewardLine())
	}
	return lines, nil
}

func pick(pool []Drop, total int64, value uint64) Drop {
	roll := int64(value % uint64(total))
	for _, drop := range pool {
		if roll < drop.Rate {
			return drop
		}
		roll -= drop.Rate
	}
	return pool[len(pool)-1]
}

// drawValue is the per-flip entropy: a FNV-1a hash of the occurrence, player and
// absolute flip index, so a replay of the same flip always draws the same row.
func drawValue(occurrenceID, playerID, flipIndex int64) uint64 {
	var seed [24]byte
	binary.BigEndian.PutUint64(seed[0:8], uint64(occurrenceID))
	binary.BigEndian.PutUint64(seed[8:16], uint64(playerID))
	binary.BigEndian.PutUint64(seed[16:24], uint64(flipIndex))
	digest := fnv.New64a()
	_, _ = digest.Write(seed[:])
	return digest.Sum64()
}

func (drop Drop) rewardLine() events.RewardLine {
	if drop.Hero {
		return events.RewardLine{Kind: events.RewardKindHero, ItemID: drop.ItemID, Amount: drop.Amount}
	}
	return events.RewardLine{Kind: events.RewardKindItem, ItemID: drop.ItemID, Amount: drop.Amount}
}
