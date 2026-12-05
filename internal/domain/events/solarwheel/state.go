// Package solarwheel owns event 1100's pure Lucky Wheel-Solar rules: the
// 1083-style luck progression and rare pool, the lazy daily free draw, the
// eight shop limits and the state shape. It reads no clock, transaction or
// content beyond the pinned catalogue passed in.
package solarwheel

import (
	"strconv"
	"strings"
	"time"

	"gxb.local/backend/v2/internal/domain/modes"
)

// ExchangeRows is the shop limit vector length.
const ExchangeRows = 8

var gmt8 = time.FixedZone("GMT+8", 8*3600)

// State is one player's event 1100 progress in one occurrence.
type State struct {
	NormalLuck     int64
	SuperCount     int64
	Score          int64
	LastFreeDay    string
	ExchangeCounts []int64
}

// NewState is the empty progress of a player who has not played this
// occurrence.
func NewState() State {
	return State{ExchangeCounts: make([]int64, ExchangeRows)}
}

// Normalized pads the exchange vector so a stored short array still projects
// eight cells.
func (state State) Normalized() State {
	out := state
	out.ExchangeCounts = make([]int64, ExchangeRows)
	copy(out.ExchangeCounts, state.ExchangeCounts)
	return out
}

// GameDay is the GMT+8 05:00 game-day date of at, the identity of one lazy
// free draw.
func GameDay(at time.Time) string {
	return modes.DayBegins(modes.Day(at)).In(gmt8).Format("2006-01-02")
}

// FreeSummonTimes is the lazy daily free pull: one if the player has not taken
// today's free draw, zero otherwise. Missed days never stack.
func FreeSummonTimes(state State, at time.Time) int64 {
	if state.LastFreeDay == GameDay(at) {
		return 0
	}
	return 1
}

// ExchangeTimes renders the eight shop limits as the client's pipe string
// (ActivitySunRaffleShopWindow.lua:239-252).
func ExchangeTimes(state State) string {
	state = state.Normalized()
	cells := make([]string, ExchangeRows)
	for index, used := range state.ExchangeCounts {
		cells[index] = strconv.FormatInt(used, 10)
	}
	return strings.Join(cells, "|")
}
