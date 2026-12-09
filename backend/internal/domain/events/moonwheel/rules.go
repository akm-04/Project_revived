package moonwheel

import (
	"errors"
	"fmt"
	"time"

	"gxb.local/backend/v2/internal/domain/modes"
	"gxb.local/backend/v2/internal/foundation/eventmoonwheel"
)

var (
	// ErrInvalid is a request the row set cannot express.
	ErrInvalid = errors.New("moonwheel: invalid request")
	// ErrRefused is a permanent rule refusal (free spent, VIP, limit).
	ErrRefused = errors.New("moonwheel: refused")
	// ErrInsufficient is an unaffordable shop row.
	ErrInsufficient = errors.New("moonwheel: insufficient essence")
	// ErrUnavailable is missing or malformed content.
	ErrUnavailable = eventmoonwheel.ErrUnavailable
)

// Award is one pull's item line in draw order.
type Award struct {
	ItemID  int64
	ItemNum int64
}

// SummonResult is one summon request's terminal effects.
type SummonResult struct {
	State  State
	Awards []Award
}

// ShopResult is one shop exchange's terminal effects.
type ShopResult struct {
	State     State
	Award     Award
	Cost      int64
	LuckyStar int64
}

// Draw returns deterministic entropy for one pull ordinal. The application
// derives it from the operation seed so a retry replays the same draw.
type Draw func(label string, ordinal uint64) uint64

// FreeSummonTimes is the remaining pull allowance:
// max(0, elapsed game days + recharged diamonds/100 - summon_times). The
// elapsed game-day index is clamped to [1, durationDays]; a non-positive
// duration means the five-day default.
func FreeSummonTimes(startAt, at time.Time, durationDays, rechargedDiamonds, summonTimes int64) int64 {
	if durationDays <= 0 {
		durationDays = eventmoonwheel.DefaultDays
	}
	dailyPulls := modes.Day(at) - modes.Day(startAt) + 1
	if dailyPulls < 1 {
		dailyPulls = 1
	}
	if dailyPulls > durationDays {
		dailyPulls = durationDays
	}
	earned := dailyPulls
	if rechargedDiamonds > 0 {
		earned += rechargedDiamonds / 100
	}
	remaining := earned - summonTimes
	if remaining < 0 {
		return 0
	}
	return remaining
}

// Summon applies one MID 1554 request: index 2 is a single pull and index 3 a
// five pull. It refuses when the remaining allowance is below the pull count.
// Each pull rolls the rare pool at normal_luck/10000; a rare hit resets the
// luck and increments the super count, a miss adds rate_step.
func Summon(catalog eventmoonwheel.Catalog, state State, index int64, startAt, at time.Time, durationDays, rechargedDiamonds int64, draw Draw) (SummonResult, error) {
	if err := catalog.Validate(); err != nil {
		return SummonResult{}, err
	}
	if draw == nil {
		return SummonResult{}, ErrUnavailable
	}
	if index < 2 || index > eventmoonwheel.SummonModes {
		return SummonResult{}, fmt.Errorf("%w: summon index %d", ErrInvalid, index)
	}
	state = state.Normalized()
	count := catalog.Summon.Counts[index-1]
	if count <= 0 {
		return SummonResult{}, fmt.Errorf("%w: summon count", ErrUnavailable)
	}
	if FreeSummonTimes(startAt, at, durationDays, rechargedDiamonds, state.SummonTimes) < count {
		return SummonResult{}, fmt.Errorf("%w: the free draws are spent", ErrRefused)
	}
	result := SummonResult{State: state, Awards: make([]Award, 0, count)}
	for ordinal := int64(0); ordinal < count; ordinal++ {
		roll := int64(draw("moonwheel/rare", uint64(ordinal)) % uint64(eventmoonwheel.RateScale))
		rare := result.State.NormalLuck >= eventmoonwheel.RateScale || roll < result.State.NormalLuck
		if rare {
			result.State.NormalLuck = 0
			result.State.SuperCount++
			result.Awards = append(result.Awards, pick(catalog.RarePool, draw("moonwheel/rare-drop", uint64(ordinal))))
		} else {
			result.State.NormalLuck += eventmoonwheel.RateStep
			result.Awards = append(result.Awards, pick(catalog.NormalPool, draw("moonwheel/normal", uint64(ordinal))))
		}
		result.State.SummonTimes++
	}
	return result, nil
}

// Exchange applies one MID 231 shop row: VIP gate, per-occurrence limit and
// the Moon Essence price. Limits reset with a new occurrence because the state
// row is keyed by occurrence id; an extend keeps the same key.
func Exchange(catalog eventmoonwheel.Catalog, state State, rowID, vip, essence int64) (ShopResult, error) {
	if err := catalog.Validate(); err != nil {
		return ShopResult{}, err
	}
	row, present := catalog.ShopRowOf(rowID)
	if !present {
		return ShopResult{}, fmt.Errorf("%w: shop row %d", ErrInvalid, rowID)
	}
	state = state.Normalized()
	if row.VIP > vip {
		return ShopResult{}, fmt.Errorf("%w: shop row %d needs VIP %d", ErrRefused, rowID, row.VIP)
	}
	if row.Times >= 0 && state.ExchangeCounts[rowID-1] >= row.Times {
		return ShopResult{}, fmt.Errorf("%w: shop row %d limit reached", ErrRefused, rowID)
	}
	if essence < row.Cost {
		return ShopResult{}, ErrInsufficient
	}
	state.ExchangeCounts[rowID-1]++
	return ShopResult{
		State:     state,
		Award:     Award{ItemID: row.ItemID, ItemNum: row.ItemNum},
		Cost:      row.Cost,
		LuckyStar: essence - row.Cost,
	}, nil
}

func pick(pool []eventmoonwheel.Outcome, value uint64) Award {
	total := int64(0)
	for _, outcome := range pool {
		total += outcome.Rate
	}
	roll := int64(value % uint64(total))
	for _, outcome := range pool {
		if roll < outcome.Rate {
			return Award{ItemID: outcome.ItemID, ItemNum: outcome.ItemNum}
		}
		roll -= outcome.Rate
	}
	last := pool[len(pool)-1]
	return Award{ItemID: last.ItemID, ItemNum: last.ItemNum}
}
