package wavee10d

import (
	"errors"
	"fmt"
)

var (
	// ErrInvalid is a request or table the rules cannot express.
	ErrInvalid = errors.New("wave e10d: invalid request")
	// ErrRefused is one permanent rule refusal.
	ErrRefused = errors.New("wave e10d: refused")
)

const (
	// LukangDrawPeriod is the claim period of every 1207 draw.
	LukangDrawPeriod = "draw"
	// LukangExtraPeriod is the claim period of every 1207 progress gift.
	LukangExtraPeriod = "extra"
	// TreasureDrawPeriod is the claim period of every 1220 draw.
	TreasureDrawPeriod = "draw"
	// ContractBuyPeriod is the claim period of every 1223 ticket.
	ContractBuyPeriod = "buy"
)

// WeightedIndex picks one zero-based row from rates given a uniform value.
// A zero rate never wins; a negative rate is a table error.
func WeightedIndex(rates []int64, value uint64) (int, error) {
	total := int64(0)
	for _, rate := range rates {
		if rate < 0 {
			return 0, fmt.Errorf("%w: negative weight", ErrInvalid)
		}
		total += rate
	}
	if total <= 0 {
		return 0, fmt.Errorf("%w: empty weight table", ErrInvalid)
	}
	roll := int64(value % uint64(total))
	for index, rate := range rates {
		if rate == 0 {
			continue
		}
		if roll < rate {
			return index, nil
		}
		roll -= rate
	}
	return len(rates) - 1, nil
}

// LukangCost is the crystal price of draw number drawNumber (1..10).
func LukangCost(drawNumber int64) (int64, error) {
	if drawNumber < 1 || drawNumber > LukangDrawCount {
		return 0, fmt.Errorf("%w: draw number %d", ErrInvalid, drawNumber)
	}
	return LukangCosts[drawNumber-1], nil
}

// LukangDrawAllowed gates a fresh draw on the ten-draw window.
func LukangDrawAllowed(progress int64) error {
	if progress < 0 {
		return fmt.Errorf("%w: progress %d", ErrInvalid, progress)
	}
	if progress >= LukangDrawCount {
		return fmt.Errorf("%w: the ten draws are complete", ErrRefused)
	}
	return nil
}

// LukangPick picks draw drawNumber's reward row: the column rate_<drawNumber>
// holds each gift's weight for that draw.
func LukangPick(drawNumber int64, value uint64) (LukangReward, error) {
	if drawNumber < 1 || drawNumber > LukangDrawCount {
		return LukangReward{}, fmt.Errorf("%w: draw number %d", ErrInvalid, drawNumber)
	}
	rates := make([]int64, len(LukangRewards))
	for index, reward := range LukangRewards {
		rates[index] = reward.Rates[drawNumber-1]
	}
	index, err := WeightedIndex(rates, value)
	if err != nil {
		return LukangReward{}, err
	}
	return LukangRewards[index], nil
}

// LukangGiftIDs lists the ten draw gifts and the four progress gifts, the
// rows CheckCatalogueTx must find in the pinned content revision.
func LukangGiftIDs() []int64 {
	out := make([]int64, 0, len(LukangRewards)+len(LukangExtras))
	for _, reward := range LukangRewards {
		out = append(out, reward.GiftID)
	}
	for _, extra := range LukangExtras {
		out = append(out, extra.GiftID)
	}
	return out
}

// LukangExtraOf returns one activity_lukang_extra_reward.lua row.
func LukangExtraOf(id int64) (LukangExtra, bool) {
	for _, extra := range LukangExtras {
		if extra.ID == id {
			return extra, true
		}
	}
	return LukangExtra{}, false
}

// LukangExtraAllowed gates one progress gift on its threshold and its
// one-time flag.
func LukangExtraAllowed(extra LukangExtra, progress int64, awarded bool) error {
	if awarded {
		return fmt.Errorf("%w: gift %d is already open", ErrRefused, extra.ID)
	}
	if progress < extra.Progress {
		return fmt.Errorf("%w: gift %d needs %d draws, has %d", ErrRefused, extra.ID, extra.Progress, progress)
	}
	return nil
}

// LukangDetails is the MID 234 object Activity1207.lua reads:
// details.progress, details.is_awarded[1..10] and details.extra_awarded[1..4].
func LukangDetails(progress int64, awarded, extra []int64) map[string]any {
	return map[string]any{
		"progress":      clamp(progress, 0, LukangDrawCount),
		"is_awarded":    flagList(awarded, int(LukangDrawCount)),
		"extra_awarded": flagList(extra, int(LukangExtraCount)),
	}
}

// TreasureCost is the 1220 bundle price: crystal normally, or the ticket item
// when the client chose sub_type 2.
func TreasureCost(times int64, card bool) (crystal int64, tickets int64, err error) {
	var price int64
	switch times {
	case TreasureDrawOne:
		price = TreasureOncePrice
	case TreasureDrawTen:
		price = TreasureTenPrice
	default:
		return 0, 0, fmt.Errorf("%w: bundle %d", ErrInvalid, times)
	}
	if card {
		return 0, times, nil
	}
	return price, 0, nil
}

// TreasureGroupOf returns one activity_girls_treasure.lua row by id.
func TreasureGroupOf(id int64) (TreasureGroup, bool) {
	for _, group := range TreasureGroups {
		if group.ID == id {
			return group, true
		}
	}
	return TreasureGroup{}, false
}

// TreasurePickGroup picks the pool one draw enters.
func TreasurePickGroup(value uint64) (TreasureGroup, error) {
	rates := make([]int64, len(TreasureGroups))
	for index, group := range TreasureGroups {
		rates[index] = group.Rate
	}
	index, err := WeightedIndex(rates, value)
	if err != nil {
		return TreasureGroup{}, err
	}
	return TreasureGroups[index], nil
}

// TreasurePickDrop picks one row inside the chosen pool.
func TreasurePickDrop(group TreasureGroup, value uint64) (TreasureDrop, error) {
	if len(group.Drops) == 0 {
		return TreasureDrop{}, fmt.Errorf("%w: empty pool %d", ErrInvalid, group.Pool)
	}
	rates := make([]int64, len(group.Drops))
	for index, drop := range group.Drops {
		rates[index] = drop.Rate
	}
	index, err := WeightedIndex(rates, value)
	if err != nil {
		return TreasureDrop{}, err
	}
	return group.Drops[index], nil
}

// TreasureForceSX reports whether the next draw must enter the SX pool.
func TreasureForceSX(sxCount int64) bool {
	return sxCount+1 >= TreasureSXPity
}

// TreasureForcedGroup returns the pool a draw must enter, and whether a force
// applies. The SX pity wins because it also satisfies the girl guarantee; the
// tenth draw of a ten bundle enters the NORMAL pool when no earlier draw of
// the bundle entered a girl pool.
func TreasureForcedGroup(ordinal, times, sxCount int64, girlDrawn bool) (int64, bool) {
	if TreasureForceSX(sxCount) {
		return TreasureSXGroup, true
	}
	if times == TreasureDrawTen && ordinal == times-1 && !girlDrawn {
		return TreasureNormalGroup, true
	}
	return 0, false
}

// TreasureSXCount counts draws since the latest SX award from choices ordered
// newest first. The count stops at the pity window, which is all the next draw
// decision needs.
func TreasureSXCount(newestFirst []int64) int64 {
	var count int64
	for _, choice := range newestFirst {
		if choice == TreasureSXGroup {
			break
		}
		count++
		if count >= TreasureSXPity {
			break
		}
	}
	return count
}

// TreasureDetails is the MID 234 object Activity1220.lua reads:
// details.record and details.sx_count.
func TreasureDetails(record []map[string]any, sxCount int64) map[string]any {
	if record == nil {
		record = []map[string]any{}
	}
	return map[string]any{"record": record, "sx_count": clamp(sxCount, 0, TreasureSXPity)}
}

// ContractPurchaseAllowed gates one ticket purchase on the twenty-ticket
// event limit (misc.lua activity_tie_ticket_buy_limit).
func ContractPurchaseAllowed(num, bought int64) error {
	if num < 1 || bought < 0 {
		return fmt.Errorf("%w: buy %d after %d", ErrInvalid, num, bought)
	}
	if num > ContractTicketLimit-bought {
		return fmt.Errorf("%w: buying %d would pass the limit of %d", ErrRefused, num, ContractTicketLimit)
	}
	return nil
}

// ContractDetails is the MID 234 object Activity1223.lua reads. up_count is
// the draw count since the last Up reward, which refreshLayout divides by ten
// to show the remaining ten pulls (Activity1223.lua:240-246).
func ContractDetails(buyTimes, upCount int64) map[string]any {
	return map[string]any{"buy_times": clamp(buyTimes, 0, ContractTicketLimit), "up_count": clamp(upCount, 0, ContractUpSafe-1)}
}

func clamp(value, low, high int64) int64 {
	if value < low {
		return low
	}
	if value > high {
		return high
	}
	return value
}

func flagList(values []int64, size int) []int64 {
	flags := make([]int64, size)
	for index := 0; index < len(values) && index < size; index++ {
		if values[index] > 0 {
			flags[index] = 1
		}
	}
	return flags
}
