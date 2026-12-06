// Package wavee10c holds the pure rules of the Wave E10C activities: 1106
// Zhanghe's Chest Adventure and 1206 Zhanghe's Chest Adventure 2 (three VIP
// chests whose hero pools live in activity_chest.lua and activity_chest2.lua),
// and 1137 Alice Candy Box (three daily recharge-point tiers from
// activity_alice_box.lua). It reads no clock, SQL, transaction or wire type.
package wavee10c

const (
	// Activity1106ID is event 1106 (enums.lua xyd.Activities.ZhangheBox,
	// ZhangheBoxWindow.lua).
	Activity1106ID int64 = 1106
	// Activity1206ID is event 1206 (xyd.Activities.NewVipBoxDraw,
	// NewVipBoxDrawWindow.lua).
	Activity1206ID int64 = 1206
	// Activity1137ID is event 1137 (xyd.Activities.AliceBox,
	// Activity1137.lua).
	Activity1137ID int64 = 1137

	// PolicyID is the contract identity the receipts and grants record.
	PolicyID = "I11A_EVENTS_WAVE_E10C_V1"

	// ChestTierCount is the three boxes either Zhanghe window draws from.
	ChestTierCount int64 = 3
	// MagicCardSides is ACTIVITY_VIP_BOX_DRAW_TEXT rule 3: the bonus card shows
	// 0..5.
	MagicCardSides int64 = 6
	// ScrollItemOffset maps a hero id to the hero's 契約書 item
	// (10001071 -> 40001071, item.lua type 3).
	ScrollItemOffset int64 = 30000000

	// TicketItemID is misc.lua activity_zhanghe_chest_item (50001969, "Game
	// Ticket"), the 1206 currency.
	TicketItemID int64 = 50001969

	// AliceBoxTierCount is activity_alice_box.lua's row count.
	AliceBoxTierCount int64 = 3
)

// VIPRequirement is the VIP level a chest needs. award_id 1 is the VIP9
// Diamond Chest, 2 the VIP5 Platinum Chest and 3 the open Golden Chest
// (ZhangheBoxWindow.lua:9-13, NewVipBoxDrawWindow.lua:5-9).
func VIPRequirement(awardID int64) (int64, bool) {
	switch awardID {
	case 1:
		return 9, true
	case 2:
		return 5, true
	case 3:
		return 0, true
	default:
		return 0, false
	}
}

// BoxCost is one chest's price: 1106 pays crystal, 1206 pays Game Tickets
// (misc.lua activity_zhanghe_*_chest and activity_zhanghe_*_chest2).
func BoxCost(activityID, awardID int64) (crystal int64, tickets int64, ok bool) {
	switch activityID {
	case Activity1106ID:
		switch awardID {
		case 1:
			return 2355, 0, true
		case 2:
			return 3055, 0, true
		case 3:
			return 1055, 0, true
		}
	case Activity1206ID:
		switch awardID {
		case 1:
			return 0, 8, true
		case 2:
			return 0, 9, true
		case 3:
			return 0, 3, true
		}
	}
	return 0, 0, false
}

// BoxHero is one activity_chest.lua / activity_chest2.lua row: the girl a chest
// can give and her rate weight.
type BoxHero struct {
	HeroID int64
	Rate   int64
}

// BoxPools is activity_chest.lua (1106) and activity_chest2.lua (1206) in file
// row order, keyed by the client's type column and award_id.
var BoxPools = map[int64]map[int64][]BoxHero{
	Activity1106ID: {
		1: {
			{HeroID: 10001143, Rate: 2100}, {HeroID: 10001256, Rate: 800},
			{HeroID: 10001245, Rate: 800}, {HeroID: 10001260, Rate: 200},
			{HeroID: 10001162, Rate: 2000}, {HeroID: 10001109, Rate: 800},
			{HeroID: 10001253, Rate: 2000}, {HeroID: 10001228, Rate: 500},
			{HeroID: 10001113, Rate: 800},
		},
		2: {
			{HeroID: 10001032, Rate: 1300}, {HeroID: 10001035, Rate: 1300},
			{HeroID: 10001228, Rate: 500}, {HeroID: 10001094, Rate: 600},
			{HeroID: 10001117, Rate: 650}, {HeroID: 10001061, Rate: 1200},
			{HeroID: 10001049, Rate: 800}, {HeroID: 10001044, Rate: 1000},
			{HeroID: 10001209, Rate: 300}, {HeroID: 10001090, Rate: 600},
			{HeroID: 10001093, Rate: 1000}, {HeroID: 10001137, Rate: 650},
		},
		3: {
			{HeroID: 10001277, Rate: 300}, {HeroID: 10001070, Rate: 700},
			{HeroID: 10001213, Rate: 300}, {HeroID: 10001187, Rate: 600},
			{HeroID: 10001116, Rate: 900}, {HeroID: 10001094, Rate: 900},
			{HeroID: 10001115, Rate: 1000}, {HeroID: 10001120, Rate: 1000},
			{HeroID: 10001132, Rate: 1000}, {HeroID: 10001142, Rate: 1000},
			{HeroID: 10001182, Rate: 1000}, {HeroID: 10001202, Rate: 1000},
		},
	},
	Activity1206ID: {
		1: {
			{HeroID: 10001271, Rate: 700}, {HeroID: 10001269, Rate: 500},
			{HeroID: 10001273, Rate: 800}, {HeroID: 10001245, Rate: 1000},
			{HeroID: 10001266, Rate: 2300}, {HeroID: 10001275, Rate: 2200},
			{HeroID: 10001264, Rate: 700}, {HeroID: 10001228, Rate: 500},
			{HeroID: 10001267, Rate: 500}, {HeroID: 10001270, Rate: 800},
		},
		2: {
			{HeroID: 10001171, Rate: 800}, {HeroID: 10001176, Rate: 1000},
			{HeroID: 10001037, Rate: 1000}, {HeroID: 10001059, Rate: 1000},
			{HeroID: 10001061, Rate: 1200}, {HeroID: 10001203, Rate: 1200},
			{HeroID: 10001230, Rate: 800}, {HeroID: 10001248, Rate: 900},
			{HeroID: 10001224, Rate: 1100}, {HeroID: 10001092, Rate: 1000},
		},
		3: {
			{HeroID: 10001192, Rate: 200}, {HeroID: 10001233, Rate: 300},
			{HeroID: 10001129, Rate: 1000}, {HeroID: 10001168, Rate: 1100},
			{HeroID: 10001161, Rate: 400}, {HeroID: 10001191, Rate: 800},
			{HeroID: 10001204, Rate: 1000}, {HeroID: 10001206, Rate: 1000},
			{HeroID: 10001187, Rate: 1100}, {HeroID: 10001133, Rate: 1100},
			{HeroID: 10001160, Rate: 1000}, {HeroID: 10001246, Rate: 1000},
		},
	},
}

// BoxPool returns one chest's compiled hero pool.
func BoxPool(activityID, awardID int64) ([]BoxHero, bool) {
	pools, knownActivity := BoxPools[activityID]
	if !knownActivity {
		return nil, false
	}
	pool, knownAward := pools[awardID]
	return pool, knownAward
}

// AliceBoxRow is one activity_alice_box.lua row: its point cost, per-day
// redemption limit and gift.
type AliceBoxRow struct {
	ID     int64
	Cost   int64
	Limit  int64
	GiftID int64
}

// AliceBoxRows is activity_alice_box.lua in row order.
var AliceBoxRows = []AliceBoxRow{
	{ID: 1, Cost: 2588, Limit: 1, GiftID: 90001768},
	{ID: 2, Cost: 5188, Limit: 2, GiftID: 90001769},
	{ID: 3, Cost: 9888, Limit: 3, GiftID: 90001770},
}

// AliceBoxDailySlots is the sum of the three tiers' daily limits: the most
// claims one game day can hold (6).
func AliceBoxDailySlots() int64 {
	slots := int64(0)
	for _, row := range AliceBoxRows {
		slots += row.Limit
	}
	return slots
}

// AliceBoxGiftIDs lists the three gifts the boxes pay.
func AliceBoxGiftIDs() []int64 {
	out := make([]int64, 0, len(AliceBoxRows))
	for _, row := range AliceBoxRows {
		out = append(out, row.GiftID)
	}
	return out
}
