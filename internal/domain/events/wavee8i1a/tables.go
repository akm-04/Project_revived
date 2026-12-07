// Package wavee8i1a holds the pure rules of the Wave E8I1A windows: 1024
// Server Recharge, 1040 Rare Hero Giveaway, 1108 Skin Charge, 1130 Skin
// Discount, 1133 Moegirls Battle Gift and 1143 Goddess Blessing. It serves the
// MID 229 details each window indexes and the MID 231 claim gates 1024, 1108,
// 1130 and 1133 send; 1040 claims through MID 1051 and 1143 grants nothing. It
// reads no clock, transaction or wire type.
package wavee8i1a

// Client activity ids (enums.lua; 1024/1040/1108/1130/1133/1143 all have a row
// in data/tables/activity.lua).
const (
	ServerChargeActivityID    int64 = 1024
	HeroSellingActivityID     int64 = 1040
	SkinChargeActivityID      int64 = 1108
	SkinDiscountActivityID    int64 = 1130
	MoegirlsGiftActivityID    int64 = 1133
	GoddessBlessingActivityID int64 = 1143
)

// ClaimRowID is the one permanent claim-ledger row 1108 and 1130 hold: both
// windows call getActivityReward with award id 1 (Activity1108.lua:171,
// Activity1130.lua:216).
const ClaimRowID int64 = 1

// noDiscountBasisPoints is the display unit a discount fraction is stored in:
// the 1129 table's 0.9|0.8|0.7 are 9000..7000 here so a price never depends on
// binary floating point. The wire carries the fraction.
const noDiscountBasisPoints int64 = 10000

// ServerChargeRow is one activity_servercharge.lua row: the charged-player
// count that opens it, the gift it grants and the VIP it needs.
type ServerChargeRow struct {
	ID      int64
	Players int64
	GiftID  int64
	VIP     int64
}

// serverChargeRows is data/tables/activity_servercharge.lua:11-136 in row
// order: ids 1-8 are the civil tab and 9-16 the VIP 3 tab.
var serverChargeRows = []ServerChargeRow{
	{ID: 1, Players: 10, GiftID: 90001038, VIP: 0},
	{ID: 2, Players: 20, GiftID: 90001039, VIP: 0},
	{ID: 3, Players: 30, GiftID: 90001040, VIP: 0},
	{ID: 4, Players: 80, GiftID: 90001041, VIP: 0},
	{ID: 5, Players: 150, GiftID: 90001042, VIP: 0},
	{ID: 6, Players: 200, GiftID: 90001043, VIP: 0},
	{ID: 7, Players: 350, GiftID: 90001044, VIP: 0},
	{ID: 8, Players: 500, GiftID: 90001045, VIP: 0},
	{ID: 9, Players: 10, GiftID: 90001046, VIP: 3},
	{ID: 10, Players: 20, GiftID: 90001047, VIP: 3},
	{ID: 11, Players: 30, GiftID: 90001048, VIP: 3},
	{ID: 12, Players: 80, GiftID: 90001049, VIP: 3},
	{ID: 13, Players: 150, GiftID: 90001050, VIP: 3},
	{ID: 14, Players: 200, GiftID: 90001051, VIP: 3},
	{ID: 15, Players: 350, GiftID: 90001052, VIP: 3},
	{ID: 16, Players: 500, GiftID: 90001053, VIP: 3},
}

// ServerChargeRows returns a copy of the sixteen rows.
func ServerChargeRows() []ServerChargeRow {
	return append([]ServerChargeRow(nil), serverChargeRows...)
}

// ServerChargeRowOf returns one row by its 1-based award id.
func ServerChargeRowOf(id int64) (ServerChargeRow, bool) {
	if id < 1 || id > int64(len(serverChargeRows)) {
		return ServerChargeRow{}, false
	}
	return serverChargeRows[id-1], true
}

// HeroSellingDays is activity.lua 1040's days/cut-off_time: the client table
// activity_herosell.lua carries one recharge row per day.
const HeroSellingDays int64 = 7

// HeroSellingPackItemID is activity_herosell.lua's item column: every MID 1051
// award debits one of this pack, so the spend ledger counts the awards taken.
const HeroSellingPackItemID int64 = 50001342

// HeroSellingRecharge is activity_herosell.lua's recharge column: the diamonds
// each day's first and second award need.
var HeroSellingRecharge = []int64{1980, 4980}

// SkinChargePrice and SkinChargeGiftID are activity_skin_charge.lua row 1
// (price 3688, gift 90005008, skin 50001761).
const (
	SkinChargePrice  int64 = 3688
	SkinChargeGiftID int64 = 90005008
)

// SkinDiscountPrice and SkinDiscountGiftID are activity_skin_discount.lua row
// 1 (price 3888, gift 90005019, skin 50001643).
const (
	SkinDiscountPrice  int64 = 3888
	SkinDiscountGiftID int64 = 90005019
)

// SkinDiscountFromActivityID is activity_skin_discount.lua's discount_from
// column: 1129's ServerChargeTx prices 1130's server discount.
const SkinDiscountFromActivityID int64 = 1129

// DiscountTier is one activity_skin_warmup.lua row 1129 reads: the server
// charge that reaches it and the server_discount it grants.
type DiscountTier struct {
	ServerCharge int64
	BasisPoints  int64
}

// discountTiers is data/tables/activity_skin_warmup.lua:11-41 (20000/9000,
// 50000/8000, 75000/7000) in row order. 1129 is not served yet, so only its
// discount ladder is read.
var discountTiers = []DiscountTier{
	{ServerCharge: 20000, BasisPoints: 9000},
	{ServerCharge: 50000, BasisPoints: 8000},
	{ServerCharge: 75000, BasisPoints: 7000},
}

// MoegirlsGiftCost is misc.lua moegirls_activity_cost: the crystals one 1133
// gift costs (Activity1133.lua:131).
const MoegirlsGiftCost int64 = 2500

// MoegirlsGift is one activity_moegirls_gift.lua row.
type MoegirlsGift struct {
	ID     int64
	GiftID int64
}

// moegirlsGifts is data/tables/activity_moegirls_gift.lua:11-31 in row order.
var moegirlsGifts = []MoegirlsGift{
	{ID: 1, GiftID: 90001626},
	{ID: 2, GiftID: 90001627},
	{ID: 3, GiftID: 90001628},
}

// MoegirlsGifts returns a copy of the three rows.
func MoegirlsGifts() []MoegirlsGift { return append([]MoegirlsGift(nil), moegirlsGifts...) }

// MoegirlsGiftOf returns one row by its 1-based award id.
func MoegirlsGiftOf(id int64) (MoegirlsGift, bool) {
	if id < 1 || id > int64(len(moegirlsGifts)) {
		return MoegirlsGift{}, false
	}
	return moegirlsGifts[id-1], true
}

// GoddessRebateRate is the rebate_rate 1143's window prints as a percentage
// (Activity1143.lua:36 divides it by 100): 10000 is 100%.
const GoddessRebateRate int64 = 10000

// GoddessRebateRowID is 1143's one permanent claim row: it stores the total
// rebate already granted to the player in the occurrence.
const GoddessRebateRowID int64 = 1

// GiftIDs lists every gift one activity's MID 231 arm can grant. 1040 claims
// through MID 1051 and 1143 grants nothing, so both list none.
func GiftIDs(activityID int64) []int64 {
	switch activityID {
	case ServerChargeActivityID:
		out := make([]int64, 0, len(serverChargeRows))
		for _, row := range serverChargeRows {
			out = append(out, row.GiftID)
		}
		return out
	case SkinChargeActivityID:
		return []int64{SkinChargeGiftID}
	case SkinDiscountActivityID:
		return []int64{SkinDiscountGiftID}
	case MoegirlsGiftActivityID:
		out := make([]int64, 0, len(moegirlsGifts))
		for _, row := range moegirlsGifts {
			out = append(out, row.GiftID)
		}
		return out
	default:
		return nil
	}
}
