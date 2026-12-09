package solarwheel

import (
	"errors"
	"fmt"
	"time"

	"gxb.local/backend/v2/internal/foundation/eventsolarwheel"
)

var (
	// ErrInvalid is a request the row set cannot express.
	ErrInvalid = errors.New("solarwheel: invalid request")
	// ErrRefused is a permanent rule refusal (free spent, VIP, limit).
	ErrRefused = errors.New("solarwheel: refused")
	// ErrInsufficient is an unaffordable shop row.
	ErrInsufficient = errors.New("solarwheel: insufficient essence")
	// ErrUnavailable is missing or malformed content.
	ErrUnavailable = eventsolarwheel.ErrUnavailable
)

// Award is one pull's item line in draw order.
type Award struct {
	ItemID  int64
	ItemNum int64
}

// Cost is the price of one summon request.
type Cost struct {
	Crystal int64
	Ticket  int64
}

// SummonResult is one summon request's terminal effects.
type SummonResult struct {
	State  State
	Awards []Award
	Cost   Cost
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

// Summon applies one MID 1555 request: index 1 is the lazy free single, 2 the
// 200-crystal single, 3 the 950-crystal five and 4 the ticket single. Every
// pull, free included, adds rate_step to normal and rolls the rare pool at
// normal/10000; a rare hit resets normal to zero.
func Summon(catalog eventsolarwheel.Catalog, state State, index int64, at time.Time, draw Draw) (SummonResult, error) {
	if err := catalog.Validate(); err != nil {
		return SummonResult{}, err
	}
	if draw == nil {
		return SummonResult{}, ErrUnavailable
	}
	if index < 1 || index > eventsolarwheel.SummonModes {
		return SummonResult{}, fmt.Errorf("%w: summon index %d", ErrInvalid, index)
	}
	state = state.Normalized()
	if index == 1 && FreeSummonTimes(state, at) <= 0 {
		return SummonResult{}, fmt.Errorf("%w: the free draw is spent", ErrRefused)
	}
	count := catalog.Summon.Counts[index-1]
	if count <= 0 {
		return SummonResult{}, fmt.Errorf("%w: summon count", ErrUnavailable)
	}
	result := SummonResult{State: state, Awards: make([]Award, 0, count)}
	if index == 4 {
		result.Cost.Ticket = 1
	} else {
		result.Cost.Crystal = catalog.Summon.Costs[index-1]
	}
	for ordinal := int64(0); ordinal < count; ordinal++ {
		result.State.NormalLuck += catalog.Summon.RateStep
		rare := result.State.NormalLuck >= eventsolarwheel.RateScale ||
			int64(draw("solarwheel/rare", uint64(ordinal))%uint64(eventsolarwheel.RateScale)) < result.State.NormalLuck
		if rare {
			result.State.NormalLuck = 0
			result.State.SuperCount++
			result.Awards = append(result.Awards, pick(catalog.RarePool, draw("solarwheel/rare-drop", uint64(ordinal))))
		} else {
			result.Awards = append(result.Awards, pick(catalog.NormalPool, draw("solarwheel/normal", uint64(ordinal))))
		}
		result.State.Score++
	}
	if index == 1 {
		result.State.LastFreeDay = GameDay(at)
	}
	return result, nil
}

// ShopExchange applies one MID 231 shop row: VIP gate, per-occurrence limit and
// the Solar Essence price. Limits reset with a new occurrence because the state
// row is keyed by occurrence id; an extend keeps the same key.
func ShopExchange(catalog eventsolarwheel.Catalog, state State, rowID, vip, essence int64) (ShopResult, error) {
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

func pick(pool []eventsolarwheel.Outcome, value uint64) Award {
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
