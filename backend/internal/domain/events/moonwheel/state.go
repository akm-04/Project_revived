// Package moonwheel owns event 1090's pure Lucky Wheel-Moon rules: the luck
// progression and rare pool, the lazy daily/recharge pull allowance, the nine
// shop limits and the state shape. It reads no clock, transaction or content
// beyond the pinned catalogue passed in.
package moonwheel

import (
	"strconv"
	"strings"
)

// ExchangeRows is the shop limit vector length.
const ExchangeRows = 9

// State is one player's event 1090 progress in one occurrence.
type State struct {
	NormalLuck     int64
	SuperCount     int64
	SummonTimes    int64
	ExchangeCounts []int64
}

// NewState is the empty progress of a player who has not played this
// occurrence.
func NewState() State {
	return State{ExchangeCounts: make([]int64, ExchangeRows)}
}

// Normalized pads the exchange vector so a stored short array still projects
// nine cells.
func (state State) Normalized() State {
	out := state
	out.ExchangeCounts = make([]int64, ExchangeRows)
	copy(out.ExchangeCounts, state.ExchangeCounts)
	return out
}

// ExchangeTimes renders the nine shop limits as the client's pipe string
// (ActivityMoonRaffleShopWindow.lua:200-213).
func ExchangeTimes(state State) string {
	state = state.Normalized()
	cells := make([]string, ExchangeRows)
	for index, used := range state.ExchangeCounts {
		cells[index] = strconv.FormatInt(used, 10)
	}
	return strings.Join(cells, "|")
}
