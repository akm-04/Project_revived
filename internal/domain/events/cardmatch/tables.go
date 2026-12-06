// Package cardmatch owns event 1161 Lucky Card Match: the 16-row card table
// (activity_card_match.lua), its three draw pools and per-row weights, the
// per-flip diamond cost vector and reset cost (misc.lua), the seven-row score
// shop (activity_card_match_shop.lua) and the 18-slot board rules. It reads no
// clock, SQL, transaction or wire type.
package cardmatch

// ActivityID is event 1161 (activity.lua row 1161: 幸運對對碰, CARD_MATCH).
const ActivityID int64 = 1161

const (
	// BoardSlots is the client's 3x6 grid (Activity1161.lua:8 var_0_7 = 18).
	BoardSlots = 18
	// CardKinds is the board's distinct card count: BoardSlots/2.
	CardKinds = 9
	// SpecialCardID is activity_card_match row 16: item_id -1, the special
	// card that pays a score instead of an item.
	SpecialCardID int64 = 16
	// SpecialScorePerMatch is one score for matching the special pair; it is
	// the unit the shop prices are stated in (activity_card_match_shop.lua
	// sell_price 1..3, Activity1161.lua:119 "Special card:%d").
	SpecialScorePerMatch int64 = 1
	// ResetCost is misc.activitCardMatchResetCost: 100 diamonds to reopen a
	// board that still has a revealed card (Activity1161.lua:287-298).
	ResetCost int64 = 100
	// ShopRows is activity_card_match_shop.lua's row census.
	ShopRows = 7

	// PolicyID is the contract identity every card match receipt records.
	PolicyID = "I11A_EVENT_CARDMATCH_POLICY_V1"
)

// PoolCounts are misc.activity_card_match_num "6|2|1": how many distinct card
// types each set contributes to one board.
var PoolCounts = [3]int64{6, 2, 1}

// FlipCosts are misc.activity_card_match_cost, indexed by the number of cards
// already revealed: the first three flips are free, the opening card of each
// later pair costs diamonds and its match is free.
var FlipCosts = []int64{0, 0, 0, 200, 0, 300, 0, 350, 0, 400, 0, 450, 0, 460, 0, 480, 0, 500}

// Card is one activity_card_match.lua row.
type Card struct {
	ID     int64
	ItemID int64
	Amount int64
	Set    int64
	Rate   int64
}

// Cards is activity_card_match.lua in row order.
var Cards = []Card{
	{ID: 1, ItemID: 50001181, Amount: 5, Set: 1, Rate: 1000},
	{ID: 2, ItemID: 50001421, Amount: 2, Set: 1, Rate: 1000},
	{ID: 3, ItemID: 50001007, Amount: 1, Set: 1, Rate: 1000},
	{ID: 4, ItemID: 50001407, Amount: 1, Set: 1, Rate: 1000},
	{ID: 5, ItemID: 50001886, Amount: 30, Set: 1, Rate: 1000},
	{ID: 6, ItemID: 50001419, Amount: 5, Set: 1, Rate: 1000},
	{ID: 7, ItemID: 50001885, Amount: 10, Set: 1, Rate: 1000},
	{ID: 8, ItemID: 50001375, Amount: 1, Set: 1, Rate: 1000},
	{ID: 9, ItemID: 50005148, Amount: 10, Set: 1, Rate: 1000},
	{ID: 10, ItemID: 40001098, Amount: 15, Set: 1, Rate: 1000},
	{ID: 11, ItemID: 40001078, Amount: 15, Set: 2, Rate: 1000},
	{ID: 12, ItemID: 50001464, Amount: 3, Set: 2, Rate: 1000},
	{ID: 13, ItemID: 40001222, Amount: 15, Set: 2, Rate: 1000},
	{ID: 14, ItemID: 40001127, Amount: 20, Set: 2, Rate: 1000},
	{ID: 15, ItemID: 40001125, Amount: 10, Set: 2, Rate: 1000},
	{ID: SpecialCardID, ItemID: -1, Amount: 0, Set: 3, Rate: 10000},
}

// ShopRow is one activity_card_match_shop.lua row: the reward, its per
// occurrence buy limit and its price in special-card scores.
type ShopRow struct {
	ID     int64
	ItemID int64
	Amount int64
	Limit  int64
	Price  int64
}

// Shop is activity_card_match_shop.lua in row order; the client addresses a
// row by its 1-based list position (ActivityCardMatchShopWindow.lua:142).
var Shop = []ShopRow{
	{ID: 1, ItemID: 50001796, Amount: 1, Limit: 1, Price: 2},
	{ID: 2, ItemID: 50005192, Amount: 1, Limit: 1, Price: 2},
	{ID: 3, ItemID: 50001857, Amount: 1, Limit: 1, Price: 2},
	{ID: 4, ItemID: 50005014, Amount: 10, Limit: 3, Price: 1},
	{ID: 5, ItemID: 50005015, Amount: 5, Limit: 3, Price: 1},
	{ID: 6, ItemID: 50005017, Amount: 10, Limit: 3, Price: 1},
	{ID: 7, ItemID: 50005018, Amount: 5, Limit: 3, Price: 1},
}

// CardOf returns one card row by its client id.
func CardOf(id int64) (Card, bool) {
	for _, card := range Cards {
		if card.ID == id {
			return card, true
		}
	}
	return Card{}, false
}

// ShopRowOf returns one shop row by its client list position.
func ShopRowOf(id int64) (ShopRow, bool) {
	for _, row := range Shop {
		if row.ID == id {
			return row, true
		}
	}
	return ShopRow{}, false
}

// ValidateTables proves the compiled tables keep the client census.
func ValidateTables() error {
	if len(Cards) != 16 || len(Shop) != ShopRows || len(FlipCosts) != BoardSlots {
		return ErrInvalid
	}
	setCounts := map[int64]int64{}
	for index, card := range Cards {
		if card.ID != int64(index+1) || card.Set < 1 || card.Set > 3 || card.Rate <= 0 {
			return ErrInvalid
		}
		if card.ID == SpecialCardID {
			if card.ItemID != -1 || card.Amount != 0 {
				return ErrInvalid
			}
		} else if card.ItemID <= 0 || card.Amount <= 0 {
			return ErrInvalid
		}
		setCounts[card.Set]++
	}
	for set, count := range PoolCounts {
		if setCounts[int64(set+1)] < count {
			return ErrInvalid
		}
	}
	for index, row := range Shop {
		if row.ID != int64(index+1) || row.ItemID <= 0 || row.Amount <= 0 || row.Limit <= 0 || row.Price <= 0 {
			return ErrInvalid
		}
	}
	return nil
}
