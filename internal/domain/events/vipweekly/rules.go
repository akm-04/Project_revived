// Package vipweekly holds event 1044's pure VIP weekly-pack rules
// (I11A_EVENTS_WAVE_E4_V1 section 1.1): the thirteen activity_vipoff.lua rows,
// the GMT+8 weekly period identity the claim ledger keys on, the VIP and
// buy-limit gate and the MID 229 details object. It reads no clock, transaction
// or wire type.
package vipweekly

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"gxb.local/backend/v2/internal/domain/modes"
)

// ActivityID is the client activity id (activity.lua:928).
const ActivityID int64 = 1044

// PolicyID is the contract identity the claim receipt records.
const PolicyID = "EVENT_VIPWEEKLY_I11A"

// CrystalKey is the i5 scalar the pack costs.
const CrystalKey = "crystal"

// RowCount is the number of activity_vipoff.lua offers the window lists.
const RowCount = 13

// Row is one activity_vipoff.lua row: the row id, the gift it grants, the
// crystal price, the per-week buy limit, the bag type (week) and the VIP gate.
type Row struct {
	ID            int64
	GiftID        int64
	DiscountPrice int64
	BuyLimit      int64
	Week          int64
	VIPReq        int64
}

var rows = []Row{
	{ID: 1, GiftID: 91990170, DiscountPrice: 100, BuyLimit: 1, Week: 1, VIPReq: 1},
	{ID: 2, GiftID: 91990171, DiscountPrice: 200, BuyLimit: 1, Week: 1, VIPReq: 2},
	{ID: 3, GiftID: 91990172, DiscountPrice: 300, BuyLimit: 1, Week: 1, VIPReq: 3},
	{ID: 4, GiftID: 91990173, DiscountPrice: 600, BuyLimit: 1, Week: 1, VIPReq: 4},
	{ID: 5, GiftID: 91990174, DiscountPrice: 700, BuyLimit: 2, Week: 1, VIPReq: 5},
	{ID: 6, GiftID: 91990175, DiscountPrice: 1000, BuyLimit: 2, Week: 1, VIPReq: 6},
	{ID: 7, GiftID: 91990176, DiscountPrice: 1200, BuyLimit: 4, Week: 1, VIPReq: 7},
	{ID: 8, GiftID: 91990180, DiscountPrice: 2500, BuyLimit: 1, Week: 2, VIPReq: 6},
	{ID: 9, GiftID: 91990181, DiscountPrice: 1500, BuyLimit: 1, Week: 2, VIPReq: 7},
	{ID: 10, GiftID: 91990182, DiscountPrice: 1000, BuyLimit: 1, Week: 2, VIPReq: 8},
	{ID: 11, GiftID: 91990183, DiscountPrice: 1500, BuyLimit: 1, Week: 2, VIPReq: 9},
	{ID: 12, GiftID: 91990184, DiscountPrice: 2000, BuyLimit: 1, Week: 2, VIPReq: 10},
	{ID: 13, GiftID: 91990185, DiscountPrice: 3000, BuyLimit: 1, Week: 2, VIPReq: 13},
}

// Rows returns a copy of the activity_vipoff.lua rows.
func Rows() []Row {
	return append([]Row(nil), rows...)
}

// RowOf returns the row with the client award id, never a different row.
func RowOf(id int64) (Row, bool) {
	if id < 1 || id > RowCount {
		return Row{}, false
	}
	return rows[id-1], true
}

// GiftIDs lists every gift the activity can grant in row order.
func GiftIDs() []int64 {
	ids := make([]int64, 0, RowCount)
	for _, row := range rows {
		ids = append(ids, row.GiftID)
	}
	return ids
}

var (
	// ErrInvalid is a state or argument the rules cannot express.
	ErrInvalid = errors.New("vip weekly invalid")
	// ErrRefused is one permanent purchase refusal.
	ErrRefused = errors.New("vip weekly refused")
	// ErrInsufficientCrystal is the crystal price exceeding the balance.
	ErrInsufficientCrystal = errors.New("vip weekly insufficient crystal")
)

// Record is the claim-ledger view one purchase row contributes: its client
// row id and its stored period.
type Record struct {
	Tier   int64
	Period string
}

// WeekPeriod is the claim-ledger period prefix of the GMT+8 game week
// containing at (Monday 05:00 boundary, D84). Every purchase of that week
// shares it and appends its ordinal.
func WeekPeriod(at time.Time) string {
	return "week:" + strconv.FormatInt(modes.WeekStart(at), 10)
}

// PurchasePeriod is the period of the ordinal-th (1-based) purchase of one
// week, so several buys under a row's buy_limit stay distinct ledger rows.
func PurchasePeriod(at time.Time, ordinal int64) string {
	return WeekPeriod(at) + ":" + strconv.FormatInt(ordinal, 10)
}

func inWeek(period, week string) bool {
	return strings.HasPrefix(period, week+":")
}

// Counts returns the purchases per row id (index 0 is row 1) of one week.
func Counts(records []Record, week string) []int64 {
	counts := make([]int64, RowCount)
	for _, record := range records {
		if record.Tier < 1 || record.Tier > RowCount || !inWeek(record.Period, week) {
			continue
		}
		counts[record.Tier-1]++
	}
	return counts
}

// Check applies the VIP gate, the weekly buy limit and the crystal price.
func Check(row Row, vipLevel, bought, crystal int64) error {
	if row.ID < 1 || row.ID > RowCount {
		return fmt.Errorf("%w: unknown row %d", ErrInvalid, row.ID)
	}
	if vipLevel < row.VIPReq {
		return fmt.Errorf("%w: row %d needs vip %d", ErrRefused, row.ID, row.VIPReq)
	}
	if bought < 0 || bought >= row.BuyLimit {
		return fmt.Errorf("%w: row %d reached its weekly limit %d", ErrRefused, row.ID, row.BuyLimit)
	}
	if crystal < row.DiscountPrice {
		return fmt.Errorf("%w: row %d costs %d", ErrInsufficientCrystal, row.ID, row.DiscountPrice)
	}
	return nil
}

// ResetWeeks is the per-row counter Activity1044.lua indexes by row id
// (Activity1044.lua:101-106). The client evaluates 7*(week-reset)-weekday, so a
// row's reset is its bag's week minus one; that keeps both tabs' refresh timer
// within the coming week.
func ResetWeeks() []int64 {
	out := make([]int64, RowCount)
	for index, row := range rows {
		out[index] = row.Week - 1
	}
	return out
}

// Details is the MID 229 object Activity1044.lua reads: the per-row weekly
// buy_nums vector and the reset_weeks vector indexed by row id.
func Details(counts []int64) (map[string]any, error) {
	if len(counts) != RowCount {
		return nil, fmt.Errorf("%w: %d counts", ErrInvalid, len(counts))
	}
	buyNums := make([]int64, RowCount)
	for index, count := range counts {
		if count < 0 {
			return nil, fmt.Errorf("%w: negative count %d", ErrInvalid, count)
		}
		buyNums[index] = count
	}
	return map[string]any{"buy_nums": buyNums, "reset_weeks": ResetWeeks()}, nil
}
