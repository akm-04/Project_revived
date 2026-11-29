// Package skinconsume holds the pure event 1149 purchase rules
// (I11A_EVENT_SKINCONSUME_V1 section 2): the three stored purchase flags and
// the eligibility order the MID 3106 transaction applies. It depends on the
// generated foundation catalogue only, never on a transaction or wire type.
package skinconsume

import (
	"errors"
	"fmt"

	"gxb.local/backend/v2/internal/foundation/eventskinconsume"
)

// FlagCount is the number of activity_skin_consume_set cells the client reads.
const FlagCount = eventskinconsume.Rows

var (
	// ErrInvalid is a state or catalogue the rules cannot express.
	ErrInvalid = errors.New("skinconsume invalid")
	// ErrRefused is one permanent purchase refusal of contract rule 2.
	ErrRefused = errors.New("skinconsume refused")
	// ErrInsufficientCrystal is rule 2f: the price exceeds the balance.
	ErrInsufficientCrystal = errors.New("skinconsume insufficient crystal")
)

// State is the stored purchase flags of one (player, occurrence): one 0/1 cell
// per activity_skin_consume_set id, in id order (Activity1149.lua:52-63).
type State struct {
	Flags []int64 `json:"flags"`
}

// NewState is a player who has bought nothing.
func NewState() State {
	return State{Flags: []int64{0, 0, 0}}
}

func (s State) Validate() error {
	if len(s.Flags) != FlagCount {
		return fmt.Errorf("%w: %d flags", ErrInvalid, len(s.Flags))
	}
	for _, flag := range s.Flags {
		if flag != 0 && flag != 1 {
			return fmt.Errorf("%w: flag %d", ErrInvalid, flag)
		}
	}
	return nil
}

// Details renders the award_str array the client indexes (Activity1149.lua:56).
func (s State) Details() []int64 {
	out := make([]int64, len(s.Flags))
	copy(out, s.Flags)
	return out
}

// Bought reports whether one row id is already purchased.
func (s State) Bought(rowID int64) bool {
	if rowID <= 0 || rowID > FlagCount {
		return false
	}
	return s.Flags[rowID-1] == 1
}

// Purchase applies rule 2 in its stated order and returns the row and the next
// state. It does not debit or grant; the application owns those effects.
func Purchase(catalog eventskinconsume.Catalog, state State, awardID, vipLevel, crystal int64) (eventskinconsume.Row, State, error) {
	if err := catalog.Validate(); err != nil {
		return eventskinconsume.Row{}, State{}, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	if err := state.Validate(); err != nil {
		return eventskinconsume.Row{}, State{}, err
	}
	row, found := catalog.RowOf(awardID)
	if !found {
		return eventskinconsume.Row{}, State{}, fmt.Errorf("%w: award %d is not a table id", ErrRefused, awardID)
	}
	if state.Bought(row.ID) {
		return eventskinconsume.Row{}, State{}, fmt.Errorf("%w: award %d is already bought", ErrRefused, row.ID)
	}
	for _, excluded := range row.Exclude {
		if state.Bought(excluded) {
			return eventskinconsume.Row{}, State{}, fmt.Errorf("%w: award %d excludes bought %d", ErrRefused, row.ID, excluded)
		}
	}
	if vipLevel < row.VIPLimit {
		return eventskinconsume.Row{}, State{}, fmt.Errorf("%w: award %d needs vip %d", ErrRefused, row.ID, row.VIPLimit)
	}
	if crystal < row.Consume {
		return eventskinconsume.Row{}, State{}, fmt.Errorf("%w: award %d costs %d", ErrInsufficientCrystal, row.ID, row.Consume)
	}
	next := state
	next.Flags = state.Details()
	next.Flags[row.ID-1] = 1
	return row, next, nil
}
