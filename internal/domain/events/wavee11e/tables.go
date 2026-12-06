// Package wavee11e holds the pure rules of the Wave E11E activities: 1070
// Star Treasure Hunt (activity_star_exploration*.lua, dropbox.lua 470011-470016
// and summon.lua rows 17-19) and 1138 Stick Bless (activity_sticker*.lua and the
// misc.lua activity_sticker_* rows). It reads no clock, SQL, transaction or wire
// type.
package wavee11e

const (
	// ActivityStarTreasureID is event 1070 (xyd.Activities.StarTreasure,
	// app/model/StarTreasure.lua).
	ActivityStarTreasureID int64 = 1070
	// ActivityStickBlessID is event 1138 (xyd.Activities.StickBless,
	// app/model/StickBless.lua).
	ActivityStickBlessID int64 = 1138

	// PolicyID is the contract identity the receipts and grants record.
	PolicyID = "I11A_EVENTS_V1"
)

// Star Treasure (1070). The board is the 5x6 grid StarTreasureMainWindow.lua
// draws; misc.lua star_treasure_max_floor is 9.
const (
	StarTreasureRows        int64 = 5
	StarTreasureColumns     int64 = 6
	StarTreasureCells       int64 = StarTreasureRows * StarTreasureColumns
	StarTreasureMaxFloor    int64 = 9
	StarTreasureRateBase    int64 = 10000
	StarTreasureRecordLimit       = 50
	StarTreasureSummonStep  int64 = 76
)

// StarItem is one activity_star_exploration_item.lua row: the tool type and the
// stock item it consumes.
type StarItem struct {
	ID     int64
	Type   int64
	Ratio  int64
	ItemID int64
}

var StarItems = []StarItem{
	{ID: 1, Type: 1, Ratio: 1, ItemID: 50001155},
	{ID: 2, Type: 2, Ratio: 1, ItemID: 50001156},
	{ID: 3, Type: 3, Ratio: 1, ItemID: 50001157},
	{ID: 4, Type: 4, Ratio: 1, ItemID: 50001158},
}

// StarShop is one activity_star_exploration_shop.lua row.
type StarShop struct {
	ID      int64
	ItemID  int64
	ItemNum int64
	Price   int64
}

var StarShops = []StarShop{
	{ID: 1, ItemID: 50001155, ItemNum: 10, Price: 400},
	{ID: 2, ItemID: 50001156, ItemNum: 2, Price: 360},
}

// StarSpecial is one special column of an activity_star_exploration.lua row.
type StarSpecial struct {
	ItemID  int64
	Num     int64
	Rate    int64
	ShowLog bool
}

// StarFloor is one activity_star_exploration.lua row.
type StarFloor struct {
	Floor      int64
	NormalGift int64
	NormalRate int64
	ExitRate   int64
	Specials   []StarSpecial
}

var StarFloors = []StarFloor{
	{Floor: 1, NormalGift: 90001403, NormalRate: 400, ExitRate: 100, Specials: []StarSpecial{
		{ItemID: 50001012, Num: 1, Rate: 5000}, {ItemID: 50001015, Num: 1, Rate: 100}, {ItemID: 20001090, Num: 1, Rate: 400},
	}},
	{Floor: 2, NormalGift: 90001403, NormalRate: 400, ExitRate: 100, Specials: []StarSpecial{
		{ItemID: 50001418, Num: 1, Rate: 200}, {ItemID: 50001024, Num: 1, Rate: 4000}, {ItemID: 20001087, Num: 1, Rate: 1000},
	}},
	{Floor: 3, NormalGift: 90001403, NormalRate: 400, ExitRate: 50, Specials: []StarSpecial{
		{ItemID: 50001420, Num: 4, Rate: 5}, {ItemID: 50001476, Num: 1, Rate: 100}, {ItemID: 20001108, Num: 1, Rate: 100},
	}},
	{Floor: 4, NormalGift: 90001404, NormalRate: 400, ExitRate: 50, Specials: []StarSpecial{
		{ItemID: 50001012, Num: 2, Rate: 500}, {ItemID: 60001147, Num: 10, Rate: 50}, {ItemID: 20001115, Num: 1, Rate: 1000},
	}},
	{Floor: 5, NormalGift: 90001404, NormalRate: 400, ExitRate: 50, Specials: []StarSpecial{
		{ItemID: 50001015, Num: 2, Rate: 1000}, {ItemID: 50001094, Num: 2, Rate: 500}, {ItemID: 50001421, Num: 2, Rate: 5}, {ItemID: 51100030, Num: 1, Rate: 100, ShowLog: true},
	}},
	{Floor: 6, NormalGift: 90001404, NormalRate: 400, ExitRate: 50, Specials: []StarSpecial{
		{ItemID: 50001375, Num: 1, Rate: 2000, ShowLog: true}, {ItemID: 60001147, Num: 40, Rate: 50, ShowLog: true}, {ItemID: 51100031, Num: 1, Rate: 100},
	}},
	{Floor: 7, NormalGift: 90001405, NormalRate: 400, ExitRate: 50, Specials: []StarSpecial{
		{ItemID: 50001476, Num: 2, Rate: 100}, {ItemID: 50001155, Num: 1, Rate: 500}, {ItemID: 90001019, Num: 10, Rate: 5}, {ItemID: 20001140, Num: 1, Rate: 100},
	}},
	{Floor: 8, NormalGift: 90001405, NormalRate: 400, ExitRate: 50, Specials: []StarSpecial{
		{ItemID: 60001479, Num: 50, Rate: 200}, {ItemID: 60001147, Num: 50, Rate: 5, ShowLog: true}, {ItemID: 51100031, Num: 1, Rate: 100},
	}},
	{Floor: 9, NormalGift: 90001405, NormalRate: 400, ExitRate: 0, Specials: []StarSpecial{
		{ItemID: 51100030, Num: 1, Rate: 1, ShowLog: true}, {ItemID: 50001016, Num: 3, Rate: 50}, {ItemID: 60001479, Num: 50, Rate: 10}, {ItemID: 20001153, Num: 1, Rate: 100},
	}},
}

// StarDrop is one dropbox.lua row of a normal or super summon pool.
type StarDrop struct {
	ItemID int64
	Amount int64
	Rate   int64
}

var StarNormalDrops1 = []StarDrop{
	{ItemID: 50001001, Amount: 3, Rate: 10},
	{ItemID: 50001001, Amount: 5, Rate: 10},
	{ItemID: 50001001, Amount: 8, Rate: 10},
	{ItemID: 50001001, Amount: 10, Rate: 10},
	{ItemID: 50001002, Amount: 3, Rate: 10},
	{ItemID: 50001002, Amount: 5, Rate: 10},
	{ItemID: 50001003, Amount: 1, Rate: 10},
	{ItemID: 50001008, Amount: 3, Rate: 10},
	{ItemID: 50001008, Amount: 5, Rate: 10},
	{ItemID: 50001008, Amount: 8, Rate: 10},
	{ItemID: 50001008, Amount: 10, Rate: 10},
	{ItemID: 50001009, Amount: 2, Rate: 10},
	{ItemID: 50001013, Amount: 5, Rate: 10},
	{ItemID: 50001013, Amount: 8, Rate: 10},
	{ItemID: 50001013, Amount: 10, Rate: 10},
	{ItemID: 50001013, Amount: 20, Rate: 10},
	{ItemID: 50001014, Amount: 1, Rate: 10},
	{ItemID: 50001086, Amount: 1, Rate: 10},
	{ItemID: 50001087, Amount: 2, Rate: 10},
	{ItemID: 50001087, Amount: 3, Rate: 10},
	{ItemID: 50001087, Amount: 5, Rate: 10},
	{ItemID: 50001090, Amount: 2, Rate: 10},
	{ItemID: 50001090, Amount: 3, Rate: 10},
	{ItemID: 50001090, Amount: 5, Rate: 10},
}
var StarSuperDrops1 = []StarDrop{
	{ItemID: 50001004, Amount: 5, Rate: 50},
	{ItemID: 50001006, Amount: 1, Rate: 50},
	{ItemID: 50001012, Amount: 50, Rate: 50},
	{ItemID: 50001015, Amount: 2, Rate: 50},
	{ItemID: 50001086, Amount: 2, Rate: 50},
	{ItemID: 50001087, Amount: 10, Rate: 50},
	{ItemID: 50001088, Amount: 2, Rate: 50},
	{ItemID: 40001001, Amount: 2, Rate: 10},
	{ItemID: 40001002, Amount: 2, Rate: 10},
	{ItemID: 40001003, Amount: 2, Rate: 10},
	{ItemID: 40001004, Amount: 2, Rate: 10},
	{ItemID: 40001005, Amount: 2, Rate: 10},
}
var StarNormalDrops2 = []StarDrop{
	{ItemID: 50001002, Amount: 2, Rate: 10},
	{ItemID: 50001002, Amount: 5, Rate: 10},
	{ItemID: 50001002, Amount: 8, Rate: 10},
	{ItemID: 50001003, Amount: 1, Rate: 10},
	{ItemID: 50001003, Amount: 2, Rate: 10},
	{ItemID: 50001003, Amount: 3, Rate: 10},
	{ItemID: 50001004, Amount: 1, Rate: 10},
	{ItemID: 50001004, Amount: 2, Rate: 10},
	{ItemID: 50001004, Amount: 3, Rate: 10},
	{ItemID: 50001006, Amount: 1, Rate: 10},
	{ItemID: 50001009, Amount: 3, Rate: 10},
	{ItemID: 50001009, Amount: 4, Rate: 10},
	{ItemID: 50001012, Amount: 1, Rate: 10},
	{ItemID: 50001013, Amount: 10, Rate: 10},
	{ItemID: 50001013, Amount: 15, Rate: 10},
	{ItemID: 50001013, Amount: 20, Rate: 10},
	{ItemID: 50001014, Amount: 2, Rate: 10},
	{ItemID: 50001015, Amount: 1, Rate: 10},
	{ItemID: 50001086, Amount: 1, Rate: 10},
	{ItemID: 50001086, Amount: 2, Rate: 10},
	{ItemID: 50001088, Amount: 1, Rate: 10},
	{ItemID: 50001088, Amount: 2, Rate: 10},
	{ItemID: 50001090, Amount: 3, Rate: 10},
	{ItemID: 50001090, Amount: 5, Rate: 10},
	{ItemID: 50001090, Amount: 8, Rate: 10},
	{ItemID: 40001001, Amount: 2, Rate: 5},
	{ItemID: 40001002, Amount: 2, Rate: 5},
	{ItemID: 40001003, Amount: 2, Rate: 5},
	{ItemID: 40001004, Amount: 2, Rate: 5},
	{ItemID: 40001005, Amount: 2, Rate: 5},
	{ItemID: 40001008, Amount: 2, Rate: 5},
	{ItemID: 40001019, Amount: 2, Rate: 5},
	{ItemID: 40001020, Amount: 2, Rate: 5},
	{ItemID: 40001021, Amount: 2, Rate: 5},
	{ItemID: 40001022, Amount: 2, Rate: 5},
	{ItemID: 40001034, Amount: 2, Rate: 5},
	{ItemID: 40001046, Amount: 2, Rate: 5},
	{ItemID: 40001054, Amount: 2, Rate: 5},
	{ItemID: 40001065, Amount: 2, Rate: 5},
	{ItemID: 40001006, Amount: 1, Rate: 10},
	{ItemID: 40001007, Amount: 1, Rate: 10},
	{ItemID: 40001010, Amount: 1, Rate: 10},
	{ItemID: 40001011, Amount: 1, Rate: 10},
	{ItemID: 40001013, Amount: 1, Rate: 10},
	{ItemID: 40001023, Amount: 1, Rate: 10},
	{ItemID: 40001024, Amount: 1, Rate: 10},
	{ItemID: 40001026, Amount: 1, Rate: 10},
	{ItemID: 40001028, Amount: 1, Rate: 10},
	{ItemID: 40001031, Amount: 1, Rate: 10},
	{ItemID: 40001033, Amount: 1, Rate: 10},
	{ItemID: 40001047, Amount: 1, Rate: 10},
	{ItemID: 40001053, Amount: 1, Rate: 10},
	{ItemID: 40001063, Amount: 1, Rate: 10},
	{ItemID: 40001075, Amount: 1, Rate: 10},
	{ItemID: 40001080, Amount: 1, Rate: 10},
	{ItemID: 40001086, Amount: 1, Rate: 10},
	{ItemID: 40001091, Amount: 1, Rate: 10},
}
var StarSuperDrops2 = []StarDrop{
	{ItemID: 50001005, Amount: 1, Rate: 50},
	{ItemID: 50001005, Amount: 2, Rate: 50},
	{ItemID: 50001007, Amount: 1, Rate: 50},
	{ItemID: 50001010, Amount: 1, Rate: 50},
	{ItemID: 50001010, Amount: 2, Rate: 50},
	{ItemID: 50001010, Amount: 3, Rate: 50},
	{ItemID: 50001016, Amount: 1, Rate: 50},
	{ItemID: 50001016, Amount: 2, Rate: 50},
	{ItemID: 50001016, Amount: 3, Rate: 50},
	{ItemID: 50001089, Amount: 1, Rate: 50},
	{ItemID: 50001089, Amount: 2, Rate: 50},
	{ItemID: 50001094, Amount: 1, Rate: 50},
	{ItemID: 10001001, Amount: 1, Rate: 10},
	{ItemID: 10001002, Amount: 1, Rate: 10},
	{ItemID: 10001003, Amount: 1, Rate: 10},
	{ItemID: 10001004, Amount: 1, Rate: 10},
	{ItemID: 10001005, Amount: 1, Rate: 10},
	{ItemID: 10001008, Amount: 1, Rate: 10},
	{ItemID: 10001019, Amount: 1, Rate: 10},
	{ItemID: 10001020, Amount: 1, Rate: 10},
	{ItemID: 10001021, Amount: 1, Rate: 10},
	{ItemID: 10001022, Amount: 1, Rate: 10},
	{ItemID: 10001034, Amount: 1, Rate: 10},
	{ItemID: 10001046, Amount: 1, Rate: 10},
	{ItemID: 10001054, Amount: 1, Rate: 10},
	{ItemID: 10001065, Amount: 1, Rate: 10},
}
var StarNormalDrops3 = []StarDrop{
	{ItemID: 50001004, Amount: 1, Rate: 30},
	{ItemID: 50001004, Amount: 2, Rate: 30},
	{ItemID: 50001005, Amount: 1, Rate: 30},
	{ItemID: 50001005, Amount: 2, Rate: 30},
	{ItemID: 50001006, Amount: 1, Rate: 30},
	{ItemID: 50001006, Amount: 2, Rate: 30},
	{ItemID: 50001007, Amount: 1, Rate: 30},
	{ItemID: 50001010, Amount: 1, Rate: 30},
	{ItemID: 50001010, Amount: 2, Rate: 30},
	{ItemID: 50001010, Amount: 3, Rate: 30},
	{ItemID: 50001012, Amount: 1, Rate: 30},
	{ItemID: 50001012, Amount: 2, Rate: 30},
	{ItemID: 50001012, Amount: 3, Rate: 30},
	{ItemID: 50001013, Amount: 10, Rate: 30},
	{ItemID: 50001013, Amount: 20, Rate: 30},
	{ItemID: 50001013, Amount: 30, Rate: 30},
	{ItemID: 50001015, Amount: 1, Rate: 30},
	{ItemID: 50001015, Amount: 2, Rate: 30},
	{ItemID: 50001016, Amount: 1, Rate: 30},
	{ItemID: 50001088, Amount: 1, Rate: 30},
	{ItemID: 50001088, Amount: 2, Rate: 30},
	{ItemID: 50001089, Amount: 1, Rate: 30},
	{ItemID: 50001090, Amount: 5, Rate: 30},
	{ItemID: 50001090, Amount: 8, Rate: 30},
	{ItemID: 50001090, Amount: 10, Rate: 30},
	{ItemID: 50001090, Amount: 15, Rate: 30},
	{ItemID: 50001094, Amount: 1, Rate: 30},
	{ItemID: 40001006, Amount: 3, Rate: 5},
	{ItemID: 40001007, Amount: 3, Rate: 5},
	{ItemID: 40001010, Amount: 3, Rate: 5},
	{ItemID: 40001011, Amount: 3, Rate: 5},
	{ItemID: 40001013, Amount: 3, Rate: 5},
	{ItemID: 40001023, Amount: 3, Rate: 5},
	{ItemID: 40001024, Amount: 3, Rate: 5},
	{ItemID: 40001026, Amount: 3, Rate: 5},
	{ItemID: 40001028, Amount: 3, Rate: 5},
	{ItemID: 40001031, Amount: 3, Rate: 5},
	{ItemID: 40001033, Amount: 3, Rate: 5},
	{ItemID: 40001036, Amount: 3, Rate: 5},
	{ItemID: 40001040, Amount: 3, Rate: 5},
	{ItemID: 40001047, Amount: 3, Rate: 5},
	{ItemID: 40001053, Amount: 3, Rate: 5},
	{ItemID: 40001055, Amount: 3, Rate: 5},
	{ItemID: 40001063, Amount: 3, Rate: 5},
	{ItemID: 40001075, Amount: 3, Rate: 5},
	{ItemID: 40001080, Amount: 3, Rate: 5},
	{ItemID: 40001086, Amount: 3, Rate: 5},
	{ItemID: 40001091, Amount: 3, Rate: 5},
	{ItemID: 40001009, Amount: 2, Rate: 10},
	{ItemID: 40001014, Amount: 2, Rate: 10},
	{ItemID: 40001015, Amount: 2, Rate: 10},
	{ItemID: 40001016, Amount: 2, Rate: 10},
	{ItemID: 40001017, Amount: 2, Rate: 10},
	{ItemID: 40001018, Amount: 2, Rate: 10},
	{ItemID: 40001025, Amount: 2, Rate: 10},
	{ItemID: 40001027, Amount: 2, Rate: 10},
	{ItemID: 40001029, Amount: 2, Rate: 10},
	{ItemID: 40001030, Amount: 2, Rate: 10},
	{ItemID: 40001038, Amount: 2, Rate: 10},
	{ItemID: 40001039, Amount: 2, Rate: 10},
	{ItemID: 40001044, Amount: 2, Rate: 10},
	{ItemID: 40001048, Amount: 2, Rate: 10},
	{ItemID: 40001050, Amount: 2, Rate: 10},
	{ItemID: 40001051, Amount: 2, Rate: 10},
	{ItemID: 40001057, Amount: 2, Rate: 10},
	{ItemID: 40001058, Amount: 2, Rate: 10},
	{ItemID: 40001060, Amount: 2, Rate: 10},
	{ItemID: 40001066, Amount: 2, Rate: 10},
	{ItemID: 40001078, Amount: 2, Rate: 10},
	{ItemID: 40001081, Amount: 2, Rate: 10},
	{ItemID: 40001083, Amount: 2, Rate: 10},
}
var StarSuperDrops3 = []StarDrop{
	{ItemID: 50001005, Amount: 2, Rate: 50},
	{ItemID: 50001005, Amount: 3, Rate: 50},
	{ItemID: 50001007, Amount: 1, Rate: 50},
	{ItemID: 50001011, Amount: 1, Rate: 50},
	{ItemID: 50001016, Amount: 1, Rate: 50},
	{ItemID: 50001016, Amount: 2, Rate: 50},
	{ItemID: 50001089, Amount: 1, Rate: 50},
	{ItemID: 50001089, Amount: 2, Rate: 50},
	{ItemID: 50001094, Amount: 2, Rate: 50},
	{ItemID: 10001001, Amount: 1, Rate: 10},
	{ItemID: 10001002, Amount: 1, Rate: 10},
	{ItemID: 10001003, Amount: 1, Rate: 10},
	{ItemID: 10001004, Amount: 1, Rate: 10},
	{ItemID: 10001005, Amount: 1, Rate: 10},
	{ItemID: 10001142, Amount: 1, Rate: 10},
	{ItemID: 10001070, Amount: 1, Rate: 10},
	{ItemID: 10001072, Amount: 1, Rate: 10},
	{ItemID: 10001021, Amount: 1, Rate: 10},
	{ItemID: 10001115, Amount: 1, Rate: 10},
	{ItemID: 10001133, Amount: 1, Rate: 10},
	{ItemID: 10001046, Amount: 1, Rate: 10},
	{ItemID: 10001112, Amount: 1, Rate: 10},
	{ItemID: 10001065, Amount: 1, Rate: 10},
}

// Stick Bless (1138). misc.lua activity_sticker_* drives the costs; the board
// is the 100 activity_sticker.lua rows the window lays out five per row.
const (
	StickCells     int64 = 100
	StickStickCost int64 = 1
	StickBanCount  int64 = 5
	StickItemID    int64 = 50001678
	StickResetCost int64 = 200
	StickBuyCost   int64 = 950
	StickBuyNum    int64 = 5
	StickRankLimit int64 = 50
	StickMaxSticks int64 = 10
	// StickBlessWordWindow.lua:712,723 assigns status 1 to a pasted cell and
	// -1 to a banned one; 0 stays open.
	StickStatusOpen int = 0
	StickStatusDone int = 1
	StickStatusBan  int = -1
)

// Sticker is one activity_sticker.lua row. Weight is the table's rate doubled,
// because 122.5 is a half point; each set sums to 20000.
type Sticker struct {
	ID      int64
	Set     int64
	ItemID  int64
	ItemNum int64
	Weight  int64
	Rarity  int64
	Point   int64
}

var Stickers = []Sticker{
	{ID: 1, Set: 1, ItemID: 50001011, ItemNum: 1, Weight: 950, Rarity: 1, Point: 1},
	{ID: 2, Set: 1, ItemID: 50001047, ItemNum: 1, Weight: 950, Rarity: 1, Point: 1},
	{ID: 3, Set: 1, ItemID: 20001223, ItemNum: 1, Weight: 950, Rarity: 1, Point: 1},
	{ID: 4, Set: 1, ItemID: 20001114, ItemNum: 1, Weight: 950, Rarity: 1, Point: 1},
	{ID: 5, Set: 1, ItemID: 20001117, ItemNum: 1, Weight: 950, Rarity: 1, Point: 1},
	{ID: 6, Set: 1, ItemID: 20001120, ItemNum: 1, Weight: 950, Rarity: 1, Point: 1},
	{ID: 7, Set: 1, ItemID: 50001178, ItemNum: 1, Weight: 950, Rarity: 1, Point: 1},
	{ID: 8, Set: 1, ItemID: 50001177, ItemNum: 1, Weight: 950, Rarity: 1, Point: 1},
	{ID: 9, Set: 1, ItemID: 50001179, ItemNum: 1, Weight: 950, Rarity: 1, Point: 1},
	{ID: 10, Set: 1, ItemID: 50001176, ItemNum: 1, Weight: 950, Rarity: 1, Point: 1},
	{ID: 11, Set: 1, ItemID: 50001885, ItemNum: 3, Weight: 245, Rarity: 2, Point: 1},
	{ID: 12, Set: 1, ItemID: 50005148, ItemNum: 10, Weight: 245, Rarity: 2, Point: 1},
	{ID: 13, Set: 1, ItemID: 20001413, ItemNum: 1, Weight: 20, Rarity: 3, Point: 1},
	{ID: 14, Set: 1, ItemID: 50005149, ItemNum: 5, Weight: 245, Rarity: 2, Point: 1},
	{ID: 15, Set: 1, ItemID: 50001886, ItemNum: 5, Weight: 245, Rarity: 2, Point: 1},
	{ID: 16, Set: 1, ItemID: 50001173, ItemNum: 1, Weight: 950, Rarity: 1, Point: 1},
	{ID: 17, Set: 1, ItemID: 50001172, ItemNum: 1, Weight: 950, Rarity: 1, Point: 1},
	{ID: 18, Set: 1, ItemID: 50001174, ItemNum: 1, Weight: 950, Rarity: 1, Point: 1},
	{ID: 19, Set: 1, ItemID: 50001175, ItemNum: 1, Weight: 950, Rarity: 1, Point: 1},
	{ID: 20, Set: 1, ItemID: 50001181, ItemNum: 1, Weight: 950, Rarity: 1, Point: 1},
	{ID: 21, Set: 1, ItemID: 20001114, ItemNum: 1, Weight: 950, Rarity: 1, Point: 1},
	{ID: 22, Set: 1, ItemID: 20001091, ItemNum: 1, Weight: 950, Rarity: 1, Point: 1},
	{ID: 23, Set: 1, ItemID: 20001090, ItemNum: 1, Weight: 950, Rarity: 1, Point: 1},
	{ID: 24, Set: 1, ItemID: 20001095, ItemNum: 1, Weight: 950, Rarity: 1, Point: 1},
	{ID: 25, Set: 1, ItemID: 20001092, ItemNum: 1, Weight: 950, Rarity: 1, Point: 1},
	{ID: 26, Set: 2, ItemID: 50001343, ItemNum: 213, Weight: 950, Rarity: 1, Point: 1},
	{ID: 27, Set: 2, ItemID: 50001345, ItemNum: 213, Weight: 950, Rarity: 1, Point: 1},
	{ID: 28, Set: 2, ItemID: 50001344, ItemNum: 213, Weight: 950, Rarity: 1, Point: 1},
	{ID: 29, Set: 2, ItemID: 50001010, ItemNum: 40, Weight: 950, Rarity: 1, Point: 1},
	{ID: 30, Set: 2, ItemID: 50001047, ItemNum: 1, Weight: 950, Rarity: 1, Point: 1},
	{ID: 31, Set: 2, ItemID: 50001407, ItemNum: 2, Weight: 950, Rarity: 1, Point: 1},
	{ID: 32, Set: 2, ItemID: 50001408, ItemNum: 2, Weight: 950, Rarity: 1, Point: 1},
	{ID: 33, Set: 2, ItemID: 50001124, ItemNum: 4, Weight: 950, Rarity: 1, Point: 1},
	{ID: 34, Set: 2, ItemID: 50001128, ItemNum: 4, Weight: 950, Rarity: 1, Point: 1},
	{ID: 35, Set: 2, ItemID: 50001120, ItemNum: 4, Weight: 950, Rarity: 1, Point: 1},
	{ID: 36, Set: 2, ItemID: 50001886, ItemNum: 5, Weight: 245, Rarity: 2, Point: 1},
	{ID: 37, Set: 2, ItemID: 50005148, ItemNum: 5, Weight: 245, Rarity: 2, Point: 1},
	{ID: 38, Set: 2, ItemID: 20001414, ItemNum: 1, Weight: 20, Rarity: 3, Point: 1},
	{ID: 39, Set: 2, ItemID: 20001415, ItemNum: 1, Weight: 20, Rarity: 2, Point: 1},
	{ID: 40, Set: 2, ItemID: 50001885, ItemNum: 1, Weight: 470, Rarity: 2, Point: 1},
	{ID: 41, Set: 2, ItemID: 50001407, ItemNum: 2, Weight: 950, Rarity: 1, Point: 1},
	{ID: 42, Set: 2, ItemID: 50001408, ItemNum: 2, Weight: 950, Rarity: 1, Point: 1},
	{ID: 43, Set: 2, ItemID: 50001124, ItemNum: 1, Weight: 950, Rarity: 1, Point: 1},
	{ID: 44, Set: 2, ItemID: 50001128, ItemNum: 1, Weight: 950, Rarity: 1, Point: 1},
	{ID: 45, Set: 2, ItemID: 50001120, ItemNum: 1, Weight: 950, Rarity: 1, Point: 1},
	{ID: 46, Set: 2, ItemID: 50001418, ItemNum: 1, Weight: 950, Rarity: 1, Point: 1},
	{ID: 47, Set: 2, ItemID: 50001421, ItemNum: 3, Weight: 950, Rarity: 1, Point: 1},
	{ID: 48, Set: 2, ItemID: 50001181, ItemNum: 1, Weight: 950, Rarity: 1, Point: 1},
	{ID: 49, Set: 2, ItemID: 50001422, ItemNum: 1, Weight: 950, Rarity: 1, Point: 1},
	{ID: 50, Set: 2, ItemID: 50005024, ItemNum: 18, Weight: 950, Rarity: 1, Point: 1},
	{ID: 51, Set: 3, ItemID: 50001475, ItemNum: 2, Weight: 950, Rarity: 1, Point: 1},
	{ID: 52, Set: 3, ItemID: 50001476, ItemNum: 1, Weight: 950, Rarity: 1, Point: 1},
	{ID: 53, Set: 3, ItemID: 50001003, ItemNum: 10, Weight: 950, Rarity: 1, Point: 1},
	{ID: 54, Set: 3, ItemID: 50001006, ItemNum: 3, Weight: 950, Rarity: 1, Point: 1},
	{ID: 55, Set: 3, ItemID: 50001007, ItemNum: 1, Weight: 950, Rarity: 1, Point: 1},
	{ID: 56, Set: 3, ItemID: 50001047, ItemNum: 1, Weight: 950, Rarity: 1, Point: 1},
	{ID: 57, Set: 3, ItemID: 50001012, ItemNum: 100, Weight: 950, Rarity: 1, Point: 1},
	{ID: 58, Set: 3, ItemID: 50001016, ItemNum: 2, Weight: 950, Rarity: 1, Point: 1},
	{ID: 59, Set: 3, ItemID: 50005018, ItemNum: 1, Weight: 950, Rarity: 1, Point: 1},
	{ID: 60, Set: 3, ItemID: 50005013, ItemNum: 1, Weight: 950, Rarity: 1, Point: 1},
	{ID: 61, Set: 3, ItemID: 50001885, ItemNum: 3, Weight: 245, Rarity: 2, Point: 1},
	{ID: 62, Set: 3, ItemID: 50005148, ItemNum: 10, Weight: 245, Rarity: 2, Point: 1},
	{ID: 63, Set: 3, ItemID: 20001416, ItemNum: 1, Weight: 20, Rarity: 3, Point: 1},
	{ID: 64, Set: 3, ItemID: 50005149, ItemNum: 5, Weight: 245, Rarity: 2, Point: 1},
	{ID: 65, Set: 3, ItemID: 50001886, ItemNum: 5, Weight: 245, Rarity: 2, Point: 1},
	{ID: 66, Set: 3, ItemID: 50001113, ItemNum: 1, Weight: 950, Rarity: 1, Point: 1},
	{ID: 67, Set: 3, ItemID: 50001024, ItemNum: 1, Weight: 950, Rarity: 1, Point: 1},
	{ID: 68, Set: 3, ItemID: 50001375, ItemNum: 3, Weight: 950, Rarity: 1, Point: 1},
	{ID: 69, Set: 3, ItemID: 50001375, ItemNum: 2, Weight: 950, Rarity: 1, Point: 1},
	{ID: 70, Set: 3, ItemID: 50001375, ItemNum: 1, Weight: 950, Rarity: 1, Point: 1},
	{ID: 71, Set: 3, ItemID: 50005016, ItemNum: 1, Weight: 950, Rarity: 1, Point: 1},
	{ID: 72, Set: 3, ItemID: 50005012, ItemNum: 1, Weight: 950, Rarity: 1, Point: 1},
	{ID: 73, Set: 3, ItemID: 50005015, ItemNum: 1, Weight: 950, Rarity: 1, Point: 1},
	{ID: 74, Set: 3, ItemID: 50001476, ItemNum: 2, Weight: 950, Rarity: 1, Point: 1},
	{ID: 75, Set: 3, ItemID: 50001475, ItemNum: 4, Weight: 950, Rarity: 1, Point: 1},
	{ID: 76, Set: 4, ItemID: 50001120, ItemNum: 4, Weight: 950, Rarity: 1, Point: 1},
	{ID: 77, Set: 4, ItemID: 50001421, ItemNum: 3, Weight: 950, Rarity: 1, Point: 1},
	{ID: 78, Set: 4, ItemID: 50001015, ItemNum: 4, Weight: 950, Rarity: 1, Point: 1},
	{ID: 79, Set: 4, ItemID: 50001083, ItemNum: 40, Weight: 950, Rarity: 1, Point: 1},
	{ID: 80, Set: 4, ItemID: 50001047, ItemNum: 1, Weight: 950, Rarity: 1, Point: 1},
	{ID: 81, Set: 4, ItemID: 50001181, ItemNum: 1, Weight: 950, Rarity: 1, Point: 1},
	{ID: 82, Set: 4, ItemID: 50001178, ItemNum: 1, Weight: 950, Rarity: 1, Point: 1},
	{ID: 83, Set: 4, ItemID: 50001174, ItemNum: 1, Weight: 950, Rarity: 1, Point: 1},
	{ID: 84, Set: 4, ItemID: 50001418, ItemNum: 1, Weight: 950, Rarity: 1, Point: 1},
	{ID: 85, Set: 4, ItemID: 50001113, ItemNum: 1, Weight: 950, Rarity: 1, Point: 1},
	{ID: 86, Set: 4, ItemID: 50001886, ItemNum: 5, Weight: 245, Rarity: 2, Point: 1},
	{ID: 87, Set: 4, ItemID: 50005148, ItemNum: 5, Weight: 245, Rarity: 2, Point: 1},
	{ID: 88, Set: 4, ItemID: 20001417, ItemNum: 1, Weight: 20, Rarity: 3, Point: 1},
	{ID: 89, Set: 4, ItemID: 20001418, ItemNum: 1, Weight: 20, Rarity: 2, Point: 1},
	{ID: 90, Set: 4, ItemID: 50001885, ItemNum: 1, Weight: 470, Rarity: 2, Point: 1},
	{ID: 91, Set: 4, ItemID: 50005182, ItemNum: 5, Weight: 950, Rarity: 1, Point: 1},
	{ID: 92, Set: 4, ItemID: 50001476, ItemNum: 1, Weight: 950, Rarity: 1, Point: 1},
	{ID: 93, Set: 4, ItemID: 50001375, ItemNum: 3, Weight: 950, Rarity: 1, Point: 1},
	{ID: 94, Set: 4, ItemID: 50001173, ItemNum: 1, Weight: 950, Rarity: 1, Point: 1},
	{ID: 95, Set: 4, ItemID: 50001006, ItemNum: 3, Weight: 950, Rarity: 1, Point: 1},
	{ID: 96, Set: 4, ItemID: 50001475, ItemNum: 2, Weight: 950, Rarity: 1, Point: 1},
	{ID: 97, Set: 4, ItemID: 20001091, ItemNum: 1, Weight: 950, Rarity: 1, Point: 1},
	{ID: 98, Set: 4, ItemID: 50001408, ItemNum: 2, Weight: 950, Rarity: 1, Point: 1},
	{ID: 99, Set: 4, ItemID: 50001128, ItemNum: 1, Weight: 950, Rarity: 1, Point: 1},
	{ID: 100, Set: 4, ItemID: 50001124, ItemNum: 1, Weight: 950, Rarity: 1, Point: 1},
}

// StickerShop is one activity_sticker_shop.lua row. BuyLimit -1 is unlimited.
type StickerShop struct {
	ID       int64
	ItemID   int64
	ItemNum  int64
	Point    int64
	BuyLimit int64
}

var StickerShops = []StickerShop{
	{ID: 1, ItemID: 10001274, ItemNum: 1, Point: 59, BuyLimit: 1},
	{ID: 2, ItemID: 10001266, ItemNum: 1, Point: 64, BuyLimit: 1},
	{ID: 3, ItemID: 10001262, ItemNum: 1, Point: 43, BuyLimit: 1},
	{ID: 4, ItemID: 50002088, ItemNum: 1, Point: 59, BuyLimit: 1},
	{ID: 5, ItemID: 10001251, ItemNum: 1, Point: 64, BuyLimit: 1},
	{ID: 6, ItemID: 10001259, ItemNum: 1, Point: 49, BuyLimit: 1},
	{ID: 7, ItemID: 50002123, ItemNum: 1, Point: 49, BuyLimit: 1},
	{ID: 8, ItemID: 20001485, ItemNum: 1, Point: 33, BuyLimit: 1},
	{ID: 9, ItemID: 20001486, ItemNum: 1, Point: 14, BuyLimit: 1},
	{ID: 10, ItemID: 20001487, ItemNum: 1, Point: 34, BuyLimit: 1},
	{ID: 11, ItemID: 20001489, ItemNum: 1, Point: 33, BuyLimit: 1},
	{ID: 12, ItemID: 20001490, ItemNum: 1, Point: 34, BuyLimit: 1},
	{ID: 13, ItemID: 50009251, ItemNum: 1, Point: 49, BuyLimit: 5},
	{ID: 14, ItemID: 50009252, ItemNum: 1, Point: 49, BuyLimit: 5},
	{ID: 15, ItemID: 50009253, ItemNum: 1, Point: 49, BuyLimit: 5},
	{ID: 16, ItemID: 50009254, ItemNum: 1, Point: 29, BuyLimit: 5},
	{ID: 17, ItemID: 50009255, ItemNum: 1, Point: 29, BuyLimit: 5},
	{ID: 18, ItemID: 50009256, ItemNum: 1, Point: 29, BuyLimit: 5},
	{ID: 19, ItemID: 50009443, ItemNum: 1, Point: 24, BuyLimit: 5},
	{ID: 20, ItemID: 50009444, ItemNum: 1, Point: 24, BuyLimit: 5},
	{ID: 21, ItemID: 50009445, ItemNum: 1, Point: 24, BuyLimit: 5},
	{ID: 22, ItemID: 50009446, ItemNum: 1, Point: 24, BuyLimit: 5},
	{ID: 23, ItemID: 50009447, ItemNum: 1, Point: 24, BuyLimit: 5},
	{ID: 24, ItemID: 50001512, ItemNum: 1, Point: 39, BuyLimit: -1},
	{ID: 25, ItemID: 50001513, ItemNum: 1, Point: 59, BuyLimit: 2},
	{ID: 26, ItemID: 50001011, ItemNum: 1, Point: 1, BuyLimit: -1},
}

// StickSettlementMaxRank is the highest rank rewarded by activity_sticker_rank.lua.
const StickSettlementMaxRank int64 = 50

// StickerRankReward is one activity_sticker_rank.lua row.
type StickerRankReward struct {
	ID      int64
	MinRank int64
	MaxRank int64
	Items   []struct {
		ItemID  int64
		ItemNum int64
	}
}

// StickerRankRewards is the verbatim activity_sticker_rank.lua table.
var StickerRankRewards = []StickerRankReward{
	{
		ID: 1, MinRank: 1, MaxRank: 3,
		Items: []struct {
			ItemID  int64
			ItemNum int64
		}{
			{ItemID: 50035018, ItemNum: 1},
			{ItemID: 50005165, ItemNum: 1},
		},
	},
	{
		ID: 2, MinRank: 4, MaxRank: 10,
		Items: []struct {
			ItemID  int64
			ItemNum int64
		}{
			{ItemID: 50005165, ItemNum: 1},
		},
	},
	{
		ID: 3, MinRank: 11, MaxRank: 50,
		Items: []struct {
			ItemID  int64
			ItemNum int64
		}{
			{ItemID: 50005164, ItemNum: 1},
		},
	},
}

// StickRankRewardOf returns the activity_sticker_rank.lua row matching rank.
func StickRankRewardOf(rank int64) (StickerRankReward, bool) {
	if rank < 1 || rank > StickSettlementMaxRank {
		return StickerRankReward{}, false
	}
	for _, row := range StickerRankRewards {
		if rank >= row.MinRank && rank <= row.MaxRank {
			return row, true
		}
	}
	return StickerRankReward{}, false
}
