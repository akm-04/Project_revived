// Package wavee10h holds the pure rules of the Wave E10H activities: 1075
// Firework Display (activity_firework_type.lua, activity_firework_shop.lua and
// activity_firework_fever.lua) and 1089 Lantern Festival Yuanxiao Cooking
// (activity_cook_rice_ball.lua and misc.lua activity_cook_time). It reads no
// clock, SQL, transaction or wire type.
package wavee10h

const (
	// ActivityFireworkID is event 1075 (enums.lua xyd.Activities.FIREWORK).
	ActivityFireworkID int64 = 1075
	// ActivityYuanxiaoID is event 1089 (activity.lua row 1089, the
	// Activity1089.lua window).
	ActivityYuanxiaoID int64 = 1089

	// PolicyID is the contract identity the receipts and grants record.
	PolicyID = "I11A_EVENTS_WAVE_E10H_V1"

	// FireworkPhotoTotal is FireworkMainWindow.lua's totalShot: the window
	// shows totalShot - details.photo_times chances.
	FireworkPhotoTotal int64 = 10
	// FireworkFreePhotos is FIREWORK_RULE_TEXT rule 2: five free photos a day.
	FireworkFreePhotos int64 = 5
	// FireworkMaxSend bounds one send to the item's stock stack cap.
	FireworkMaxSend int64 = 999
	// FireworkFiresLimit bounds the shared firework list one details answer
	// carries.
	FireworkFiresLimit = 50
	// FireworkSkyLifetimeSeconds is how long a launch stays visible and
	// photo-eligible. The client shows one fire for at most five seconds plus
	// the longest 3.3s end stage; a minute covers a short queue and still
	// refuses an ancient id.
	// shortcut: a fixed lifetime, not the client's actual queue depth.
	FireworkSkyLifetimeSeconds int64 = 60
	// FireworkFireIDShift packs a send ordinal under its player id in the
	// occurrence-wide fire id the client echoes back to the photo request.
	FireworkFireIDShift = 20

	// FireworkStatePeriod stores the firework queue and today's sent units.
	FireworkStatePeriod = "fires"
	// FireworkSendPeriod stores one claim row per firework unit sent.
	FireworkSendPeriod = "send"
	// FireworkPhotoPeriod stores one claim row per successful photo.
	FireworkPhotoPeriod = "photo"
	// FireworkShopPeriodPrefix stores one row per shop redemption.
	FireworkShopPeriodPrefix = "shop:"
	// FireworkShopTierBase keeps shop rows out of the small progress tiers.
	FireworkShopTierBase int64 = 10_000_000

	// YuanxiaoPotCount is the six pots of Activity1089.lua.
	YuanxiaoPotCount int64 = 6
	// YuanxiaoCookSeconds is misc.lua activity_cook_time (600).
	YuanxiaoCookSeconds int64 = 600
	// YuanxiaoDailyTimes is YUANXIAO_COOK_RULE_TEXT rule 1: ten raw yuanxiao a day.
	YuanxiaoDailyTimes int64 = 10
	// YuanxiaoItemID is the cooked 手製餃子 item (50005181).
	YuanxiaoItemID int64 = 50005181
	// YuanxiaoPotPeriod stores one mutable pot state row per pot.
	YuanxiaoPotPeriod = "pot"
	// YuanxiaoEatPeriod stores one row per feeding.
	YuanxiaoEatPeriod = "eat"
	// YuanxiaoEatTierBase keeps feeding rows away from the six pot tiers.
	YuanxiaoEatTierBase int64 = 1_000_000
)

// FireworkType is one activity_firework_type.lua row.
type FireworkType struct {
	ID          int64
	ItemID      int64
	SendTickets int64
	ShotTickets int64
	Fever       int64
	StartStage  float64
	MiddleStage float64
	EndStage    float64
}

// FireworkTypes is activity_firework_type.lua in row order.
var FireworkTypes = []FireworkType{
	{ID: 1, ItemID: 50001165, SendTickets: 20, ShotTickets: 2, Fever: 1, StartStage: 0.2, MiddleStage: 0.9, EndStage: 1.1},
	{ID: 2, ItemID: 50001166, SendTickets: 100, ShotTickets: 10, Fever: 2, StartStage: 0.3, MiddleStage: 1.5, EndStage: 1.8},
	{ID: 3, ItemID: 50001167, SendTickets: 600, ShotTickets: 60, Fever: 7, StartStage: 0.4, MiddleStage: 2.0, EndStage: 3.3},
}

// FireworkTypeOf returns one firework type by its client id.
func FireworkTypeOf(id int64) (FireworkType, bool) {
	for _, row := range FireworkTypes {
		if row.ID == id {
			return row, true
		}
	}
	return FireworkType{}, false
}

// FireworkTypeByItem returns the firework type one stock item id consumes.
func FireworkTypeByItem(itemID int64) (FireworkType, bool) {
	for _, row := range FireworkTypes {
		if row.ItemID == itemID {
			return row, true
		}
	}
	return FireworkType{}, false
}

// FireworkFeverLevel is one activity_firework_fever.lua row.
type FireworkFeverLevel struct {
	ID               int64
	FeverRequirement int64
	TotalRequirement int64
	GiftID           int64
}

// FireworkFeverLevels is activity_firework_fever.lua in row order.
var FireworkFeverLevels = []FireworkFeverLevel{
	{ID: 1, FeverRequirement: 0, TotalRequirement: 0, GiftID: 0},
	{ID: 2, FeverRequirement: 1000, TotalRequirement: 1000, GiftID: 90001460},
	{ID: 3, FeverRequirement: 1500, TotalRequirement: 2500, GiftID: 90001461},
	{ID: 4, FeverRequirement: 2000, TotalRequirement: 4500, GiftID: 90001462},
	{ID: 5, FeverRequirement: 2500, TotalRequirement: 7000, GiftID: 90001463},
	{ID: 6, FeverRequirement: 3000, TotalRequirement: 10000, GiftID: 90001464},
}

// FireworkShopRow is one activity_firework_shop.lua row. BuyLimit -1 is unlimited.
type FireworkShopRow struct {
	ID       int64
	GiftID   int64
	Tickets  int64
	BuyLimit int64
}

// FireworkShopRows is activity_firework_shop.lua in row order.
var FireworkShopRows = []FireworkShopRow{
	{ID: 1, GiftID: 90001487, Tickets: 66, BuyLimit: 10},
	{ID: 2, GiftID: 90001488, Tickets: 833, BuyLimit: 20},
	{ID: 3, GiftID: 90001489, Tickets: 11333, BuyLimit: 1},
	{ID: 4, GiftID: 90001490, Tickets: 120, BuyLimit: 80},
	{ID: 5, GiftID: 90001491, Tickets: 8800, BuyLimit: 1},
	{ID: 6, GiftID: 90001492, Tickets: 120, BuyLimit: 80},
	{ID: 7, GiftID: 90001494, Tickets: 6666, BuyLimit: 1},
	{ID: 8, GiftID: 90001495, Tickets: 11850, BuyLimit: 5},
	{ID: 9, GiftID: 90001496, Tickets: 73, BuyLimit: 80},
	{ID: 10, GiftID: 90001497, Tickets: 66, BuyLimit: -1},
	{ID: 11, GiftID: 90001498, Tickets: 2000, BuyLimit: -1},
	{ID: 12, GiftID: 90001499, Tickets: 20, BuyLimit: 10},
	{ID: 13, GiftID: 777001, Tickets: 6133, BuyLimit: 1},
	{ID: 14, GiftID: 777002, Tickets: 213, BuyLimit: 30},
	{ID: 15, GiftID: 777003, Tickets: 4800, BuyLimit: 1},
	{ID: 16, GiftID: 777004, Tickets: 53, BuyLimit: 80},
	{ID: 17, GiftID: 777005, Tickets: 4000, BuyLimit: 1},
	{ID: 18, GiftID: 777006, Tickets: 60, BuyLimit: 40},
}

// FireworkShopRowOf returns one shop row by its client id.
func FireworkShopRowOf(id int64) (FireworkShopRow, bool) {
	for _, row := range FireworkShopRows {
		if row.ID == id {
			return row, true
		}
	}
	return FireworkShopRow{}, false
}

// FireworkFeverGiftIDs lists the heat-level gifts the pinned catalogue must
// expand; the client shows the next level's pack and has no claim call, so a
// send that crosses a level grants it.
func FireworkFeverGiftIDs() []int64 {
	out := make([]int64, 0, len(FireworkFeverLevels))
	for _, row := range FireworkFeverLevels {
		if row.GiftID > 0 {
			out = append(out, row.GiftID)
		}
	}
	return out
}

// FireworkShopGiftIDs lists every shop gift the pinned catalogue must expand.
func FireworkShopGiftIDs() []int64 {
	out := make([]int64, 0, len(FireworkShopRows))
	for _, row := range FireworkShopRows {
		out = append(out, row.GiftID)
	}
	return out
}

// YuanxiaoAward is one activity_cook_rice_ball.lua row: the two girls and
// their random gift.
type YuanxiaoAward struct {
	ID     int64
	GiftID int64
}

// YuanxiaoAwards is activity_cook_rice_ball.lua in row order.
var YuanxiaoAwards = []YuanxiaoAward{
	{ID: 1, GiftID: 90001593},
	{ID: 2, GiftID: 90001594},
}

// YuanxiaoAwardOf returns one feeding award by its client id.
func YuanxiaoAwardOf(id int64) (YuanxiaoAward, bool) {
	for _, row := range YuanxiaoAwards {
		if row.ID == id {
			return row, true
		}
	}
	return YuanxiaoAward{}, false
}

// YuanxiaoGiftIDs lists the two feeding gifts the pinned catalogue must expand.
func YuanxiaoGiftIDs() []int64 {
	out := make([]int64, 0, len(YuanxiaoAwards))
	for _, row := range YuanxiaoAwards {
		out = append(out, row.GiftID)
	}
	return out
}
