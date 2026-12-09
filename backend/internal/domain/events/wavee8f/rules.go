// Package wavee8f holds the pure rules of the skin warm-up pair: 1189
// (pre-order) and 1190 (official sale). Both serve one row of the client table
// activity_skin_warmup_new.lua for the shared skin item 50001806 and derive the
// MID 229 details their windows index. It never reads a clock, a transaction or
// a wire type.
//
// Client reads this package answers:
//   - Activity1189.lua:39 total_heat, :98 the recharge the booking needs,
//     :102-103 base_info.is_award/is_order, :112 ex_discount after the claim,
//     :117 base_info.total_charge.
//   - Activity1190.lua:48 server_discount, :50 preorder_discount, :60
//     base_info.is_award, :75 the price the window compares, :78/:84
//     base_info.charge.
package wavee8f

import (
	"errors"
	"fmt"
	"math"
)

// Client activity ids the two windows serve (enums.lua:1847-1848).
const (
	PreorderActivityID int64 = 1189
	SaleActivityID     int64 = 1190
	// ClaimRowID is the one permanent claim-ledger row each window holds.
	ClaimRowID int64 = 1
)

var (
	// ErrInvalid is a facts set or activity id the rules cannot express.
	ErrInvalid = errors.New("wavee8f invalid")
	// ErrRefused is a claim the activity's own rules reject.
	ErrRefused = errors.New("wavee8f refused")
)

// noDiscountBasisPoints is the display unit discount_point is stored in: the
// table's fractions 0.9|0.8|0.7|0.6 are 9000..6000 here so a tier comparison
// never depends on binary floating point. The wire carries the fraction.
const noDiscountBasisPoints int64 = 10000

// Row is the one activity_skin_warmup_new.lua row the pair serves
// (data/tables/activity_skin_warmup_new.lua). HeatPointIncrease and
// GiftFormalID are server-side columns: no client window reads them
// (skin_item 50001806 is misc.lua:7948 activity_skin_warmup_new_item_id).
type Row struct {
	Price             int64
	HeatPoints        []int64
	DiscountPoints    []int64
	HeatPointIncrease int64
	Recharge          int64
	ExDiscount        int64
	GiftID            int64
	GiftFormalID      int64
}

var tableRow = Row{
	Price:             4288,
	HeatPoints:        []int64{500, 1000, 1500, 2000},
	DiscountPoints:    []int64{9000, 8000, 7000, 6000},
	HeatPointIncrease: 3,
	Recharge:          300,
	ExDiscount:        600,
	GiftID:            90094001,
	GiftFormalID:      90094002,
}

// GiftID is the gift each window's claim grants: 1189 books the skin with
// gift 90094001 (Activity1189.lua:116 renders that row) and 1190 sells it with
// the table's formal-sale gift column 90094002.
func GiftID(activityID int64) (int64, bool) {
	switch activityID {
	case PreorderActivityID:
		return tableRow.GiftID, true
	case SaleActivityID:
		return tableRow.GiftFormalID, true
	default:
		return 0, false
	}
}

// Facts are the counters one read produced. All of them come from the shared
// commerceprivilege charge ledger and player_event_claims; the pair owns no
// state table of its own.
type Facts struct {
	// TotalHeat is the popularity the server's paid diamonds added in the
	// pre-order window.
	TotalHeat int64
	// PlayerCharge is the player's paid diamonds in this window.
	PlayerCharge int64
	// PreorderCharge is the player's paid diamonds in the 1189 window; a sale
	// window reads it to price the booking discount. 1189 ignores it.
	PreorderCharge int64
	// Claimed is the window's one claim row in player_event_claims.
	Claimed bool
}

// TotalHeat converts a server's paid diamonds into popularity. The client
// never computes heat (Activity1189.lua renders details.total_heat as-is); the
// table's heat_point_increase is the server-side rate, and no client window
// reads that column.
func TotalHeat(serverCharge int64) int64 {
	if serverCharge <= 0 {
		return 0
	}
	if serverCharge > math.MaxInt64/tableRow.HeatPointIncrease {
		return math.MaxInt64
	}
	return serverCharge * tableRow.HeatPointIncrease
}

// DiscountBasisPoints is the discount tier the client itself computes at
// Activity1189.lua:66-80: the heat is capped at the last heat point, the ratio
// of that cap gives floor(ratio*4) tiers, tier 0 has no discount, and each
// tier reads one discount_point entry.
func DiscountBasisPoints(totalHeat int64) int64 {
	last := tableRow.HeatPoints[len(tableRow.HeatPoints)-1]
	heat := totalHeat
	if heat > last {
		heat = last
	}
	if heat <= 0 {
		return noDiscountBasisPoints
	}
	tier := int(heat * 4 / last)
	if tier > len(tableRow.DiscountPoints) {
		tier = len(tableRow.DiscountPoints)
	}
	if tier == 0 {
		return noDiscountBasisPoints
	}
	return tableRow.DiscountPoints[tier-1]
}

// ServerDiscount is the base_info.server_discount factor Activity1190.lua:48
// multiplies by 10.
func ServerDiscount(totalHeat int64) float64 {
	return float64(DiscountBasisPoints(totalHeat)) / float64(noDiscountBasisPoints)
}

// Booked reports whether a player's charge in the pre-order window reaches the
// booking price: SKIN_WARMUP_NEW_TXT rule 1 and Activity1189.lua:98.
func Booked(preorderCharge int64) bool {
	return preorderCharge >= tableRow.Recharge
}

// FinalPrice is the diamond price Activity1190.lua:75 computes:
// floor(price*server_discount - preorder_discount).
func FinalPrice(totalHeat int64, booked bool) int64 {
	price := tableRow.Price * DiscountBasisPoints(totalHeat) / noDiscountBasisPoints
	return price - PreorderDiscount(booked)
}

// PreorderDiscount is the extra diamond discount a booking earns
// (SKIN_WARMUP_NEW_TXT rule 4; Activity1189.lua:112 renders the same value
// after the booking gift).
func PreorderDiscount(booked bool) int64 {
	if !booked {
		return 0
	}
	return tableRow.ExDiscount
}

// Details is the MID 229 object of one window.
func Details(activityID int64, facts Facts) (map[string]any, error) {
	base, err := BaseInfo(activityID, facts)
	if err != nil {
		return nil, err
	}
	switch activityID {
	case PreorderActivityID:
		// Activity1189.lua:39 reads total_heat beside base_info.
		return map[string]any{"total_heat": facts.TotalHeat, "base_info": base}, nil
	case SaleActivityID:
		// Activity1190.lua:48-60 reads server_discount and preorder_discount
		// beside base_info.
		return map[string]any{
			"server_discount":   ServerDiscount(facts.TotalHeat),
			"preorder_discount": PreorderDiscount(Booked(facts.PreorderCharge)),
			"base_info":         base,
		}, nil
	default:
		return nil, fmt.Errorf("%w: activity %d", ErrInvalid, activityID)
	}
}

// BaseInfo is the refreshed base_info block the client assigns after a claim
// (Activity1189.lua:132, Activity1190.lua:91).
func BaseInfo(activityID int64, facts Facts) (map[string]any, error) {
	switch activityID {
	case PreorderActivityID:
		return map[string]any{
			"is_award":     flag(facts.Claimed),
			"is_order":     flag(Booked(facts.PlayerCharge)),
			"total_charge": facts.PlayerCharge,
		}, nil
	case SaleActivityID:
		return map[string]any{
			"is_award": flag(facts.Claimed),
			"charge":   facts.PlayerCharge,
		}, nil
	default:
		return nil, fmt.Errorf("%w: activity %d", ErrInvalid, activityID)
	}
}

// Eligible is the fresh-claim gate of one window.
func Eligible(activityID int64, facts Facts) error {
	if facts.Claimed {
		return fmt.Errorf("%w: the row is already claimed", ErrRefused)
	}
	switch activityID {
	case PreorderActivityID:
		if !Booked(facts.PlayerCharge) {
			return fmt.Errorf("%w: the booking needs %d charged diamonds", ErrRefused, tableRow.Recharge)
		}
		return nil
	case SaleActivityID:
		price := FinalPrice(facts.TotalHeat, Booked(facts.PreorderCharge))
		if price > facts.PlayerCharge {
			return fmt.Errorf("%w: the sale needs %d charged diamonds", ErrRefused, price)
		}
		return nil
	default:
		return fmt.Errorf("%w: activity %d", ErrInvalid, activityID)
	}
}

func flag(value bool) int64 {
	if value {
		return 1
	}
	return 0
}
