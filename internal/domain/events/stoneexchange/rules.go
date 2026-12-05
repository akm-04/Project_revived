// Package stoneexchange holds event 1229's pure Contract Exchange rules
// (I11A_EVENTS_WAVE_E5_V1 section 1.1): the eight activity_de_exchange.lua
// rows, the ticket identity of each row, the per-row buy limit and the MID 229
// details object. It reads no clock, transaction or wire type.
package stoneexchange

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// ActivityID is the client activity id (activity.lua:4791).
const ActivityID int64 = 1229

// PolicyID is the contract identity the claim receipt records.
const PolicyID = "EVENT_STONEEXCHANGE_I11A"

// PeriodPrefix marks one purchase claim row of this activity.
const PeriodPrefix = "ex:"

const (
	// RowCount is the number of activity_de_exchange.lua rows.
	RowCount = 8
	// NormalTicketID is the normal contract ticket (misc.lua
	// activity_exchange_item1).
	NormalTicketID int64 = 50005148
	// SXTicketID is the SX contract ticket (misc.lua activity_exchange_item2).
	SXTicketID int64 = 50005149
	// Rate is the ticket count one exchange costs (misc.lua
	// activity_exchange_nomal_rate and activity_exchange_sx_rate are both 2).
	Rate int64 = 2
)

var (
	// ErrInvalid is a state or argument the rules cannot express.
	ErrInvalid = errors.New("stone exchange invalid")
	// ErrRefused is one permanent purchase refusal.
	ErrRefused = errors.New("stone exchange refused")
)

// Row is one activity_de_exchange.lua row: the client id, the partner whose
// contract stone is granted, the buy limit and the SX ticket flag.
type Row struct {
	ID        int64
	PartnerID int64
	Limit     int64
	IsSX      bool
}

var rows = []Row{
	{ID: 1, PartnerID: 10001001, Limit: 20},
	{ID: 2, PartnerID: 10001002, Limit: 3},
	{ID: 3, PartnerID: 10001003, Limit: 1, IsSX: true},
	{ID: 4, PartnerID: 10001004, Limit: 3, IsSX: true},
	{ID: 5, PartnerID: 10001005, Limit: 3},
	{ID: 6, PartnerID: 10001006, Limit: 3},
	{ID: 7, PartnerID: 10001007, Limit: 3},
	{ID: 8, PartnerID: 10001008, Limit: 3},
}

// Rows returns a copy of the activity_de_exchange.lua rows.
func Rows() []Row {
	return append([]Row(nil), rows...)
}

// RowOf returns the row with the client request id, never a different row.
func RowOf(id int64) (Row, bool) {
	for _, row := range rows {
		if row.ID == id {
			return row, true
		}
	}
	return Row{}, false
}

// TicketID is the contract ticket a row costs.
func TicketID(row Row) int64 {
	if row.IsSX {
		return SXTicketID
	}
	return NormalTicketID
}

// Record is the claim-ledger view one stored row contributes.
type Record struct {
	Tier   int64
	Period string
}

// BuyPeriod is the claim-ledger period of the ordinal-th (1-based) purchased
// stone. One ledger row per stone keeps two concurrent purchases of the same
// row colliding on the same ordinal instead of both passing a stale limit.
func BuyPeriod(ordinal int64) string {
	return PeriodPrefix + strconv.FormatInt(ordinal, 10)
}

// Counts returns the stones bought per row id (index 0 is row 1).
func Counts(records []Record) []int64 {
	counts := make([]int64, RowCount)
	for _, record := range records {
		if record.Tier < 1 || record.Tier > RowCount {
			continue
		}
		if !strings.HasPrefix(record.Period, PeriodPrefix) {
			continue
		}
		counts[record.Tier-1]++
	}
	return counts
}

// ValidateBuy applies the row limit to one positive stone count.
func ValidateBuy(row Row, amount, bought int64) error {
	if _, found := RowOf(row.ID); !found {
		return fmt.Errorf("%w: unknown row %d", ErrInvalid, row.ID)
	}
	if amount <= 0 || amount > row.Limit {
		return fmt.Errorf("%w: row %d wants %d stones", ErrRefused, row.ID, amount)
	}
	if bought < 0 || bought >= row.Limit || bought+amount > row.Limit {
		return fmt.Errorf("%w: row %d reached its limit %d", ErrRefused, row.ID, row.Limit)
	}
	return nil
}

// Details is the MID 229 object Activity1229.lua reads: buy_times indexed by
// request row id.
func Details(counts []int64) (map[string]any, error) {
	if len(counts) != RowCount {
		return nil, fmt.Errorf("%w: %d counts", ErrInvalid, len(counts))
	}
	buyTimes := make([]int64, RowCount)
	for index, count := range counts {
		if count < 0 {
			return nil, fmt.Errorf("%w: negative count %d", ErrInvalid, count)
		}
		buyTimes[index] = count
	}
	return map[string]any{"buy_times": buyTimes}, nil
}
