// Package growthfund holds event 1004's pure Growth Fund rules: the seven
// level-gated gift rows from activity_fund.lua, the crystal price and VIP gate
// from misc.lua and Activity1004.lua, and the MID 229 details derived from the
// purchase state plus the claimed tiers in the shared claim ledger. It reads no
// clock, transaction or wire type.
package growthfund

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

// ActivityID is the client activity id (activity.lua:88).
const ActivityID int64 = 1004

// PolicyID is the contract identity the claim and purchase receipts record.
const PolicyID = "EVENT_GROWTHFUND_I11A"

// LevelRequirement is activity.lua:103 level_req.
const LevelRequirement int64 = 10

// VIPRequirement is the Activity1004.lua:63 client gate.
const VIPRequirement int64 = 2

// FundPrice is misc.lua:964 fund_price, debited in crystal.
const FundPrice int64 = 800

// CrystalResourceKey is the i5 scalar the purchase debits.
const CrystalResourceKey = "crystal"

// RowCount is the number of activity_fund.lua rows the window renders.
const RowCount int64 = 7

// Row is one activity_fund.lua row: the client row id, the player level that
// unlocks it and the gift the claim grants.
type Row struct {
	ID     int64
	Level  int64
	GiftID int64
}

var rows = []Row{
	{ID: 1, Level: 15, GiftID: 90001012},
	{ID: 2, Level: 25, GiftID: 90001013},
	{ID: 3, Level: 35, GiftID: 90001014},
	{ID: 4, Level: 45, GiftID: 90001015},
	{ID: 5, Level: 55, GiftID: 90001016},
	{ID: 6, Level: 65, GiftID: 90001017},
	{ID: 7, Level: 75, GiftID: 90001018},
}

// Rows returns a copy of the activity_fund.lua rows.
func Rows() []Row {
	return append([]Row(nil), rows...)
}

// RowOf returns the row with the client award id, never a different row.
func RowOf(id int64) (Row, bool) {
	for _, row := range rows {
		if row.ID == id {
			return row, true
		}
	}
	return Row{}, false
}

// State is one (occurrence, player) purchase row.
type State struct {
	IsBuy    bool
	BoughtAt *time.Time
}

// NewState is the unpurchased default of a player who has not bought the fund.
func NewState() State { return State{} }

// Validate refuses a stored row whose purchase flag and timestamp disagree.
func (state State) Validate() error {
	if !state.IsBuy && state.BoughtAt != nil {
		return fmt.Errorf("%w: an unpurchased fund carries a purchase time", ErrInvalid)
	}
	if state.IsBuy && state.BoughtAt == nil {
		return fmt.Errorf("%w: a purchased fund has no purchase time", ErrInvalid)
	}
	return nil
}

var (
	// ErrInvalid is a state the rules cannot express.
	ErrInvalid = errors.New("growth fund invalid")
	// ErrRefused is one permanent claim or purchase refusal.
	ErrRefused = errors.New("growth fund refused")
)

// Details is the MID 229 object Activity1004.lua reads: the purchase flag and
// the seven-slot is_awards pipe string indexed by client row id.
func Details(state State, claimed []int64) (map[string]any, error) {
	if err := state.Validate(); err != nil {
		return nil, err
	}
	claimedSet := make(map[int64]struct{}, len(claimed))
	for _, id := range claimed {
		if id < 1 || id > RowCount {
			return nil, fmt.Errorf("%w: claimed row %d", ErrInvalid, id)
		}
		claimedSet[id] = struct{}{}
	}
	flags := make([]string, RowCount)
	for id := int64(1); id <= RowCount; id++ {
		flags[id-1] = "0"
		if _, present := claimedSet[id]; present {
			flags[id-1] = "1"
		}
	}
	bought := int64(0)
	if state.IsBuy {
		bought = 1
	}
	return map[string]any{
		"is_buy":    bought,
		"is_awards": strings.Join(flags, "|"),
	}, nil
}
