// Package petgift holds the pure event 1057 pet-gift purchase rules
// (I11A_EVENTS_X33_FAMILIES_V1 section 4): the per-occurrence purchase counts,
// the VIP and limit gate and the deterministic drop-group draw. It depends on
// the generated foundation catalogue only, never on a transaction or wire type.
package petgift

import (
	"errors"
	"fmt"

	"gxb.local/backend/v2/internal/foundation/eventpetgift"
)

// RowCount is the number of activity_petgift offers the client lists.
const RowCount = eventpetgift.Rows

var (
	// ErrInvalid is a state or catalogue the rules cannot express.
	ErrInvalid = errors.New("petgift invalid")
	// ErrRefused is one permanent purchase refusal.
	ErrRefused = errors.New("petgift refused")
	// ErrInsufficientCrystal is the crystal price exceeding the balance.
	ErrInsufficientCrystal = errors.New("petgift insufficient crystal")
)

// State is the stored purchase counts of one (player, occurrence): one count
// per activity_petgift row id, in source order. The client reads them as the
// details.buy_nums array (Activity1057.lua:132-137).
type State struct {
	Counts []int64 `json:"counts"`
}

// NewState is a player who has bought nothing.
func NewState() State {
	return State{Counts: make([]int64, RowCount)}
}

func (s State) Validate() error {
	if len(s.Counts) != RowCount {
		return fmt.Errorf("%w: %d counts", ErrInvalid, len(s.Counts))
	}
	for _, count := range s.Counts {
		if count < 0 {
			return fmt.Errorf("%w: negative count %d", ErrInvalid, count)
		}
	}
	return nil
}

// Details renders the buy_nums array the client indexes by row id.
func (s State) Details() []int64 {
	out := make([]int64, len(s.Counts))
	copy(out, s.Counts)
	return out
}

// Purchases reports how many times one row was bought.
func (s State) Purchases(rowID int64) int64 {
	if rowID <= 0 || rowID > RowCount {
		return 0
	}
	return s.Counts[rowID-1]
}

// Purchase applies the VIP gate, the per-occurrence purchase limit and the
// crystal price and returns the row and the next state. Limit -1 is unlimited.
// It does not debit or grant; the application owns those effects.
func Purchase(catalog eventpetgift.Catalog, state State, rowID, vipLevel, crystal int64) (eventpetgift.Row, State, error) {
	if err := catalog.Validate(); err != nil {
		return eventpetgift.Row{}, State{}, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	if err := state.Validate(); err != nil {
		return eventpetgift.Row{}, State{}, err
	}
	row, found := catalog.RowOf(rowID)
	if !found {
		return eventpetgift.Row{}, State{}, fmt.Errorf("%w: award %d is not a table id", ErrRefused, rowID)
	}
	if vipLevel < row.VIPReq {
		return eventpetgift.Row{}, State{}, fmt.Errorf("%w: award %d needs vip %d", ErrRefused, row.ID, row.VIPReq)
	}
	if row.Limit >= 0 && state.Purchases(row.ID) >= row.Limit {
		return eventpetgift.Row{}, State{}, fmt.Errorf("%w: award %d reached its limit %d", ErrRefused, row.ID, row.Limit)
	}
	if crystal < row.DiscountPrice {
		return eventpetgift.Row{}, State{}, fmt.Errorf("%w: award %d costs %d", ErrInsufficientCrystal, row.ID, row.DiscountPrice)
	}
	next := state
	next.Counts = state.Details()
	next.Counts[row.ID-1]++
	return row, next, nil
}

// Draw resolves one row's drop group for the operation's first (and only)
// purchased pack. A row without a drop group returns (zero, false).
func Draw(catalog eventpetgift.Catalog, row eventpetgift.Row, operationID string) (eventpetgift.Drop, bool, error) {
	if row.DropGroupID == 0 {
		return eventpetgift.Drop{}, false, nil
	}
	group, found := catalog.GroupOf(row.DropGroupID)
	if !found {
		return eventpetgift.Drop{}, false, fmt.Errorf("%w: row %d drop group %d", ErrInvalid, row.ID, row.DropGroupID)
	}
	drop, err := eventpetgift.Draw(group, operationID, 1)
	if err != nil {
		return eventpetgift.Drop{}, false, err
	}
	return drop, true, nil
}
