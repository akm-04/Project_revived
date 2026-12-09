// Package wavee10d holds the pure rules of the Wave E10D activities: 1207
// Lukang's paper-card house (activity_lukang_*.lua), 1220 Girls' Treasure
// (activity_girls_treasure.lua and the dropbox pools it names) and 1223 the
// Contract shop and its summon (misc.lua activity_tie_* rows and
// activity_contract.lua). It reads no clock, SQL, transaction or wire type.
package wavee10d

const (
	// Activity1207ID is event 1207 (xyd.Activities.Lukang, Activity1207.lua).
	Activity1207ID int64 = 1207
	// Activity1220ID is event 1220 (xyd.Activities.GirlsTreasure,
	// Activity1220.lua).
	Activity1220ID int64 = 1220
	// Activity1223ID is event 1223 (xyd.Activities.Contract, Activity1223.lua).
	Activity1223ID int64 = 1223

	// PolicyID is the contract identity the receipts and grants record.
	PolicyID = "I11A_EVENTS_WAVE_E10D_V1"

	// LukangDrawCount is the ten draw numbers activity_lukang_cost.lua prices.
	LukangDrawCount int64 = 10
	// LukangExtraCount is the four progress gifts activity_lukang_extra_reward.lua
	// lists.
	LukangExtraCount int64 = 4

	// TreasureDrawOne and TreasureDrawTen are the two client bundle sizes.
	TreasureDrawOne int64 = 1
	TreasureDrawTen int64 = 10
	// TreasureSXGroup, TreasureNormalGroup and TreasureItemGroup are the
	// activity_girls_treasure.lua row ids. The same ids are the claim choices.
	TreasureSXGroup     int64 = 1
	TreasureNormalGroup int64 = 2
	TreasureItemGroup   int64 = 3
	// TreasureOncePrice and TreasureTenPrice are
	// misc.lua activity_girls_treasure_once_price and _ten_times_price.
	TreasureOncePrice int64 = 300
	TreasureTenPrice  int64 = 2700
	// TreasureTicketItemID is misc.lua activity_girls_treasure_item.
	TreasureTicketItemID int64 = 50002066
	// TreasureCrystalSubType and TreasureCardSubType are the client sub_type
	// values (Activity1220.lua:20-23).
	TreasureCrystalSubType int64 = 1
	TreasureCardSubType    int64 = 2
	// TreasureSXPity is activity_girls_treasure.lua row 1 time: the SX pool is
	// forced on the draw that makes fifty draws without one.
	TreasureSXPity int64 = 50

	// ContractTicketPrice is misc.lua activity_tie_ticket_price.
	ContractTicketPrice int64 = 300
	// ContractTicketLimit is misc.lua activity_tie_ticket_buy_limit.
	ContractTicketLimit int64 = 20
	// ContractTicketItemID is misc.lua activity_tie_summon_item.
	ContractTicketItemID int64 = 50002080
)

// LukangCosts is activity_lukang_cost.lua in draw-number order: draw n costs
// LukangCosts[n-1] crystal, and the first draw is free.
var LukangCosts = [LukangDrawCount]int64{0, 150, 350, 400, 650, 800, 1100, 1200, 1300, 1700}

// LukangReward is one activity_lukang_reward.lua row. Rates[d] is the row's
// weight when the player takes draw number d+1; every column sums to 10000.
type LukangReward struct {
	ID     int64
	GiftID int64
	Rates  [LukangDrawCount]int64
}

// LukangRewards is activity_lukang_reward.lua in row order.
var LukangRewards = []LukangReward{
	{ID: 1, GiftID: 91207001, Rates: [LukangDrawCount]int64{0, 0, 0, 0, 0, 60, 120, 220, 1450, 8150}},
	{ID: 2, GiftID: 91207002, Rates: [LukangDrawCount]int64{0, 0, 40, 80, 340, 450, 870, 2740, 4340, 1140}},
	{ID: 3, GiftID: 91207003, Rates: [LukangDrawCount]int64{0, 0, 50, 160, 400, 730, 1410, 3330, 3310, 610}},
	{ID: 4, GiftID: 91207004, Rates: [LukangDrawCount]int64{30, 370, 500, 670, 1180, 1960, 2890, 1790, 570, 40}},
	{ID: 5, GiftID: 91207005, Rates: [LukangDrawCount]int64{50, 610, 820, 1120, 1840, 2420, 2070, 890, 170, 10}},
	{ID: 6, GiftID: 91207006, Rates: [LukangDrawCount]int64{60, 630, 770, 1100, 1900, 2360, 2100, 950, 120, 10}},
	{ID: 7, GiftID: 91207007, Rates: [LukangDrawCount]int64{1210, 2340, 2200, 2060, 1330, 630, 180, 30, 10, 10}},
	{ID: 8, GiftID: 91207008, Rates: [LukangDrawCount]int64{1750, 2250, 2120, 1830, 1260, 590, 150, 30, 10, 10}},
	{ID: 9, GiftID: 91207009, Rates: [LukangDrawCount]int64{3510, 1800, 1650, 1520, 910, 450, 130, 10, 10, 10}},
	{ID: 10, GiftID: 91207010, Rates: [LukangDrawCount]int64{3390, 2000, 1850, 1460, 840, 350, 80, 10, 10, 10}},
}

// LukangExtra is one activity_lukang_extra_reward.lua row: a gift unlocked at
// a progress threshold.
type LukangExtra struct {
	ID       int64
	Progress int64
	GiftID   int64
}

// LukangExtras is activity_lukang_extra_reward.lua in row order.
var LukangExtras = []LukangExtra{
	{ID: 1, Progress: 3, GiftID: 91207011},
	{ID: 2, Progress: 5, GiftID: 91207012},
	{ID: 3, Progress: 7, GiftID: 91207013},
	{ID: 4, Progress: 9, GiftID: 91207014},
}

// TreasureDrop is one dropbox.lua row of a Girls' Treasure pool. Hero marks
// the 800001/800002 hero pools; the 800003 pool holds items.
type TreasureDrop struct {
	ItemID int64
	Amount int64
	Rate   int64
	Hero   bool
}

// TreasureGroup is one activity_girls_treasure.lua row and its pool.
type TreasureGroup struct {
	ID    int64
	Pool  int64
	Rate  int64
	Drops []TreasureDrop
}

// TreasureGroups is activity_girls_treasure.lua in row order. The group rates
// 30/825/9145 sum to 10000.
var TreasureGroups = []TreasureGroup{
	{ID: 1, Pool: 800001, Rate: 30, Drops: []TreasureDrop{
		{ItemID: 10001197, Amount: 1, Rate: 5, Hero: true},
		{ItemID: 10001218, Amount: 1, Rate: 5, Hero: true},
		{ItemID: 10001230, Amount: 1, Rate: 5, Hero: true},
		{ItemID: 10001234, Amount: 1, Rate: 5, Hero: true},
		{ItemID: 10001181, Amount: 1, Rate: 5, Hero: true},
		{ItemID: 10001228, Amount: 1, Rate: 5, Hero: true},
	}},
	{ID: 2, Pool: 800002, Rate: 825, Drops: []TreasureDrop{
		{ItemID: 10001261, Amount: 1, Rate: 15, Hero: true},
		{ItemID: 10001236, Amount: 1, Rate: 15, Hero: true},
		{ItemID: 10001255, Amount: 1, Rate: 15, Hero: true},
		{ItemID: 10001249, Amount: 1, Rate: 15, Hero: true},
		{ItemID: 10001208, Amount: 1, Rate: 15, Hero: true},
		{ItemID: 10001235, Amount: 1, Rate: 15, Hero: true},
		{ItemID: 10001233, Amount: 1, Rate: 15, Hero: true},
		{ItemID: 10001263, Amount: 1, Rate: 15, Hero: true},
		{ItemID: 10001239, Amount: 1, Rate: 15, Hero: true},
		{ItemID: 10001216, Amount: 1, Rate: 15, Hero: true},
		{ItemID: 10001227, Amount: 1, Rate: 15, Hero: true},
		{ItemID: 10001257, Amount: 1, Rate: 15, Hero: true},
		{ItemID: 10001202, Amount: 1, Rate: 15, Hero: true},
		{ItemID: 10001016, Amount: 1, Rate: 15, Hero: true},
		{ItemID: 10001058, Amount: 1, Rate: 15, Hero: true},
		{ItemID: 10001029, Amount: 1, Rate: 15, Hero: true},
		{ItemID: 10001012, Amount: 1, Rate: 15, Hero: true},
		{ItemID: 10001025, Amount: 1, Rate: 15, Hero: true},
		{ItemID: 10001128, Amount: 1, Rate: 15, Hero: true},
		{ItemID: 10001018, Amount: 1, Rate: 15, Hero: true},
		{ItemID: 10001027, Amount: 1, Rate: 15, Hero: true},
		{ItemID: 10001060, Amount: 1, Rate: 15, Hero: true},
		{ItemID: 10001076, Amount: 1, Rate: 15, Hero: true},
		{ItemID: 10001106, Amount: 1, Rate: 15, Hero: true},
		{ItemID: 10001124, Amount: 1, Rate: 15, Hero: true},
		{ItemID: 10001049, Amount: 1, Rate: 15, Hero: true},
		{ItemID: 10001129, Amount: 1, Rate: 15, Hero: true},
		{ItemID: 10001138, Amount: 1, Rate: 15, Hero: true},
		{ItemID: 10001102, Amount: 1, Rate: 15, Hero: true},
		{ItemID: 10001085, Amount: 1, Rate: 15, Hero: true},
		{ItemID: 10001044, Amount: 1, Rate: 15, Hero: true},
		{ItemID: 10001116, Amount: 1, Rate: 15, Hero: true},
		{ItemID: 10001048, Amount: 1, Rate: 15, Hero: true},
		{ItemID: 10001108, Amount: 1, Rate: 15, Hero: true},
		{ItemID: 10001105, Amount: 1, Rate: 15, Hero: true},
		{ItemID: 10001070, Amount: 1, Rate: 15, Hero: true},
		{ItemID: 10001191, Amount: 1, Rate: 15, Hero: true},
		{ItemID: 10001172, Amount: 1, Rate: 15, Hero: true},
		{ItemID: 10001093, Amount: 1, Rate: 15, Hero: true},
		{ItemID: 10001073, Amount: 1, Rate: 15, Hero: true},
		{ItemID: 10001120, Amount: 1, Rate: 15, Hero: true},
		{ItemID: 10001098, Amount: 1, Rate: 15, Hero: true},
		{ItemID: 10001132, Amount: 1, Rate: 15, Hero: true},
		{ItemID: 10001083, Amount: 1, Rate: 15, Hero: true},
		{ItemID: 10001088, Amount: 1, Rate: 15, Hero: true},
		{ItemID: 10001151, Amount: 1, Rate: 15, Hero: true},
		{ItemID: 10001161, Amount: 1, Rate: 15, Hero: true},
		{ItemID: 10001115, Amount: 1, Rate: 15, Hero: true},
		{ItemID: 10001164, Amount: 1, Rate: 15, Hero: true},
		{ItemID: 10001094, Amount: 1, Rate: 15, Hero: true},
		{ItemID: 10001153, Amount: 1, Rate: 15, Hero: true},
		{ItemID: 10001142, Amount: 1, Rate: 15, Hero: true},
		{ItemID: 10001112, Amount: 1, Rate: 15, Hero: true},
		{ItemID: 10001141, Amount: 1, Rate: 15, Hero: true},
		{ItemID: 10001125, Amount: 1, Rate: 15, Hero: true},
	}},
	{ID: 3, Pool: 800003, Rate: 9145, Drops: []TreasureDrop{
		{ItemID: 50001125, Amount: 1, Rate: 325, Hero: false},
		{ItemID: 50001129, Amount: 1, Rate: 325, Hero: false},
		{ItemID: 50001007, Amount: 3, Rate: 325, Hero: false},
		{ItemID: 50005148, Amount: 2, Rate: 325, Hero: false},
		{ItemID: 50001375, Amount: 1, Rate: 325, Hero: false},
		{ItemID: 50001181, Amount: 1, Rate: 325, Hero: false},
		{ItemID: 50005012, Amount: 1, Rate: 325, Hero: false},
		{ItemID: 50001174, Amount: 1, Rate: 325, Hero: false},
		{ItemID: 50001175, Amount: 1, Rate: 325, Hero: false},
		{ItemID: 50001121, Amount: 1, Rate: 325, Hero: false},
		{ItemID: 50001475, Amount: 1, Rate: 325, Hero: false},
		{ItemID: 50001476, Amount: 1, Rate: 325, Hero: false},
		{ItemID: 20001119, Amount: 1, Rate: 325, Hero: false},
		{ItemID: 20001109, Amount: 1, Rate: 325, Hero: false},
		{ItemID: 20001107, Amount: 1, Rate: 325, Hero: false},
		{ItemID: 20001105, Amount: 1, Rate: 325, Hero: false},
		{ItemID: 20001120, Amount: 1, Rate: 325, Hero: false},
		{ItemID: 20001100, Amount: 1, Rate: 325, Hero: false},
		{ItemID: 20001114, Amount: 1, Rate: 325, Hero: false},
		{ItemID: 20001087, Amount: 1, Rate: 325, Hero: false},
		{ItemID: 20001097, Amount: 1, Rate: 325, Hero: false},
		{ItemID: 20001106, Amount: 1, Rate: 325, Hero: false},
		{ItemID: 20001116, Amount: 1, Rate: 325, Hero: false},
		{ItemID: 20001094, Amount: 1, Rate: 330, Hero: false},
		{ItemID: 20001095, Amount: 1, Rate: 335, Hero: false},
		{ItemID: 20001223, Amount: 1, Rate: 335, Hero: false},
		{ItemID: 50001005, Amount: 5, Rate: 335, Hero: false},
		{ItemID: 50001011, Amount: 2, Rate: 335, Hero: false},
	}},
}
