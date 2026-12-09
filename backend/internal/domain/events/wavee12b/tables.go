// Package wavee12b holds the pure rules of event 1225, Happy Balloon Game
// (Activity1225.lua and the five activity_balloon_* tables). It reads no
// clock, SQL, transaction or wire type.
package wavee12b

import "fmt"

const (
	// ActivityID is event 1225 (activity.lua row "Happy Balloon Game").
	ActivityID int64 = 1225
	// PolicyID is the registered contract identity receipts and grants record.
	PolicyID = "I11A_EVENTS_V1"
	// DartItemID is misc.lua activity_balloon_item_id.
	DartItemID int64 = 50002083
	// BalloonCells is the fixed 16-balloon board of every pool.
	BalloonCells = 16
	// RoundLimit, RoundSpecial and RefreshLimit are misc.lua activity_balloon_*.
	RoundLimit   int64 = 25
	RoundSpecial int64 = 6
	RefreshLimit int64 = 10
	// DrawCost is misc.lua activity_balloon_item_num; BuyPrice is
	// activity_balloon_diamond_price.
	DrawCost int64 = 1
	BuyPrice int64 = 160
	// StatePeriod is the one mutable per-player state row of the activity.
	StatePeriod = "state"
	// SkinPoolID is the only type-1 pool.
	SkinPoolID int64 = 10
)

// Drop is one activity_balloon_dropbox.lua row (160 rows, 10 boxes).
type Drop struct {
	ID     int64
	ItemID int64
	Amount int64
	Rate   int64
}

// Box is one dropbox: 16 reward rows whose rates sum to 10000.
type Box struct {
	ID    int64
	Drops [BalloonCells]Drop
}

// Pool is one activity_balloon_pool.lua row: Type 3 normal, 2 rare, 1 skin.
type Pool struct {
	ID           int64
	Type         int64
	BoxID        int64
	SpecialRowID int64
}

// RoundRate is one activity_balloon_rounds_rate.lua row (weights of 10000).
type RoundRate struct {
	Round  int64
	Normal int64
	Rare   int64
	Skin   int64
}

// Mission is one activity_balloon_mission.lua row. Type 1 is immediately
// complete; type 2 completes at Num darts thrown.
type Mission struct {
	ID      int64
	Type    int64
	Num     int64
	ItemID  int64
	ItemNum int64
	NextID  int64
}

// Pools is activity_balloon_pool.lua.
var Pools = []Pool{
	{ID: 1, Type: 3, BoxID: 10001, SpecialRowID: 10001016},
	{ID: 2, Type: 3, BoxID: 10002, SpecialRowID: 10002016},
	{ID: 3, Type: 3, BoxID: 10003, SpecialRowID: 10003016},
	{ID: 4, Type: 3, BoxID: 10004, SpecialRowID: 10004016},
	{ID: 5, Type: 3, BoxID: 10005, SpecialRowID: 10005016},
	{ID: 6, Type: 3, BoxID: 10006, SpecialRowID: 10006016},
	{ID: 7, Type: 2, BoxID: 10007, SpecialRowID: 10007016},
	{ID: 8, Type: 2, BoxID: 10008, SpecialRowID: 10008016},
	{ID: 9, Type: 2, BoxID: 10009, SpecialRowID: 10009016},
	{ID: 10, Type: 1, BoxID: 10010, SpecialRowID: 10010016},
}

// Boxes is activity_balloon_dropbox.lua grouped by dropbox id.
var Boxes = []Box{
	{ID: 10001, Drops: [BalloonCells]Drop{
		{ID: 10001001, ItemID: 50001538, Amount: 5, Rate: 650},
		{ID: 10001002, ItemID: 50001126, Amount: 5, Rate: 650},
		{ID: 10001003, ItemID: 50001130, Amount: 5, Rate: 650},
		{ID: 10001004, ItemID: 50001004, Amount: 10, Rate: 650},
		{ID: 10001005, ItemID: 50001007, Amount: 1, Rate: 650},
		{ID: 10001006, ItemID: 50001174, Amount: 1, Rate: 650},
		{ID: 10001007, ItemID: 50001175, Amount: 1, Rate: 650},
		{ID: 10001008, ItemID: 50005148, Amount: 2, Rate: 650},
		{ID: 10001009, ItemID: 50001005, Amount: 5, Rate: 650},
		{ID: 10001010, ItemID: 50001011, Amount: 1, Rate: 650},
		{ID: 10001011, ItemID: 50001011, Amount: 2, Rate: 650},
		{ID: 10001012, ItemID: 50001007, Amount: 5, Rate: 650},
		{ID: 10001013, ItemID: 50001016, Amount: 3, Rate: 650},
		{ID: 10001014, ItemID: 50005182, Amount: 5, Rate: 650},
		{ID: 10001015, ItemID: 50005018, Amount: 2, Rate: 650},
		{ID: 10001016, ItemID: 50001181, Amount: 15, Rate: 250},
	}},
	{ID: 10002, Drops: [BalloonCells]Drop{
		{ID: 10002001, ItemID: 50001538, Amount: 5, Rate: 650},
		{ID: 10002002, ItemID: 50001126, Amount: 5, Rate: 650},
		{ID: 10002003, ItemID: 50001130, Amount: 5, Rate: 650},
		{ID: 10002004, ItemID: 50001004, Amount: 10, Rate: 650},
		{ID: 10002005, ItemID: 50001007, Amount: 1, Rate: 650},
		{ID: 10002006, ItemID: 50001174, Amount: 1, Rate: 650},
		{ID: 10002007, ItemID: 50001175, Amount: 1, Rate: 650},
		{ID: 10002008, ItemID: 50005148, Amount: 2, Rate: 650},
		{ID: 10002009, ItemID: 50001005, Amount: 5, Rate: 650},
		{ID: 10002010, ItemID: 50001011, Amount: 1, Rate: 650},
		{ID: 10002011, ItemID: 50001011, Amount: 2, Rate: 650},
		{ID: 10002012, ItemID: 50001007, Amount: 5, Rate: 650},
		{ID: 10002013, ItemID: 50001016, Amount: 3, Rate: 650},
		{ID: 10002014, ItemID: 50005182, Amount: 5, Rate: 650},
		{ID: 10002015, ItemID: 50005018, Amount: 2, Rate: 650},
		{ID: 10002016, ItemID: 50001984, Amount: 20, Rate: 250},
	}},
	{ID: 10003, Drops: [BalloonCells]Drop{
		{ID: 10003001, ItemID: 50001538, Amount: 5, Rate: 650},
		{ID: 10003002, ItemID: 50001126, Amount: 5, Rate: 650},
		{ID: 10003003, ItemID: 50001130, Amount: 5, Rate: 650},
		{ID: 10003004, ItemID: 50001004, Amount: 10, Rate: 650},
		{ID: 10003005, ItemID: 50001007, Amount: 1, Rate: 650},
		{ID: 10003006, ItemID: 50001174, Amount: 1, Rate: 650},
		{ID: 10003007, ItemID: 50001175, Amount: 1, Rate: 650},
		{ID: 10003008, ItemID: 50005148, Amount: 2, Rate: 650},
		{ID: 10003009, ItemID: 50001005, Amount: 5, Rate: 650},
		{ID: 10003010, ItemID: 50002168, Amount: 3, Rate: 650},
		{ID: 10003011, ItemID: 50001011, Amount: 2, Rate: 650},
		{ID: 10003012, ItemID: 50001007, Amount: 5, Rate: 650},
		{ID: 10003013, ItemID: 50001016, Amount: 3, Rate: 650},
		{ID: 10003014, ItemID: 50005182, Amount: 5, Rate: 650},
		{ID: 10003015, ItemID: 50005015, Amount: 2, Rate: 650},
		{ID: 10003016, ItemID: 50001173, Amount: 8, Rate: 250},
	}},
	{ID: 10004, Drops: [BalloonCells]Drop{
		{ID: 10004001, ItemID: 50001538, Amount: 5, Rate: 650},
		{ID: 10004002, ItemID: 50001126, Amount: 5, Rate: 650},
		{ID: 10004003, ItemID: 50001130, Amount: 5, Rate: 650},
		{ID: 10004004, ItemID: 50001004, Amount: 10, Rate: 650},
		{ID: 10004005, ItemID: 50001007, Amount: 1, Rate: 650},
		{ID: 10004006, ItemID: 50001174, Amount: 1, Rate: 650},
		{ID: 10004007, ItemID: 50001175, Amount: 1, Rate: 650},
		{ID: 10004008, ItemID: 50005148, Amount: 2, Rate: 650},
		{ID: 10004009, ItemID: 50001005, Amount: 5, Rate: 650},
		{ID: 10004010, ItemID: 50002168, Amount: 3, Rate: 650},
		{ID: 10004011, ItemID: 50001011, Amount: 2, Rate: 650},
		{ID: 10004012, ItemID: 50001007, Amount: 5, Rate: 650},
		{ID: 10004013, ItemID: 50001016, Amount: 3, Rate: 650},
		{ID: 10004014, ItemID: 50005182, Amount: 5, Rate: 650},
		{ID: 10004015, ItemID: 50005015, Amount: 2, Rate: 650},
		{ID: 10004016, ItemID: 50002149, Amount: 5, Rate: 250},
	}},
	{ID: 10005, Drops: [BalloonCells]Drop{
		{ID: 10005001, ItemID: 50001538, Amount: 5, Rate: 650},
		{ID: 10005002, ItemID: 50001126, Amount: 5, Rate: 650},
		{ID: 10005003, ItemID: 50001130, Amount: 5, Rate: 650},
		{ID: 10005004, ItemID: 50001004, Amount: 10, Rate: 650},
		{ID: 10005005, ItemID: 50001007, Amount: 1, Rate: 650},
		{ID: 10005006, ItemID: 50001174, Amount: 1, Rate: 650},
		{ID: 10005007, ItemID: 50001175, Amount: 1, Rate: 650},
		{ID: 10005008, ItemID: 50005148, Amount: 2, Rate: 650},
		{ID: 10005009, ItemID: 50001005, Amount: 5, Rate: 650},
		{ID: 10005010, ItemID: 50002168, Amount: 3, Rate: 650},
		{ID: 10005011, ItemID: 50001011, Amount: 2, Rate: 650},
		{ID: 10005012, ItemID: 50001007, Amount: 5, Rate: 650},
		{ID: 10005013, ItemID: 50001016, Amount: 3, Rate: 650},
		{ID: 10005014, ItemID: 50005182, Amount: 5, Rate: 650},
		{ID: 10005015, ItemID: 50005012, Amount: 2, Rate: 650},
		{ID: 10005016, ItemID: 50002146, Amount: 3, Rate: 250},
	}},
	{ID: 10006, Drops: [BalloonCells]Drop{
		{ID: 10006001, ItemID: 50001538, Amount: 5, Rate: 650},
		{ID: 10006002, ItemID: 50001126, Amount: 5, Rate: 650},
		{ID: 10006003, ItemID: 50001130, Amount: 5, Rate: 650},
		{ID: 10006004, ItemID: 50001004, Amount: 10, Rate: 650},
		{ID: 10006005, ItemID: 50001007, Amount: 1, Rate: 650},
		{ID: 10006006, ItemID: 50001174, Amount: 1, Rate: 650},
		{ID: 10006007, ItemID: 50001175, Amount: 1, Rate: 650},
		{ID: 10006008, ItemID: 50005148, Amount: 2, Rate: 650},
		{ID: 10006009, ItemID: 50001005, Amount: 5, Rate: 650},
		{ID: 10006010, ItemID: 50002168, Amount: 5, Rate: 650},
		{ID: 10006011, ItemID: 50001011, Amount: 2, Rate: 650},
		{ID: 10006012, ItemID: 50001007, Amount: 5, Rate: 650},
		{ID: 10006013, ItemID: 50001016, Amount: 3, Rate: 650},
		{ID: 10006014, ItemID: 50005182, Amount: 5, Rate: 650},
		{ID: 10006015, ItemID: 50005012, Amount: 2, Rate: 650},
		{ID: 10006016, ItemID: 50001666, Amount: 3000, Rate: 250},
	}},
	{ID: 10007, Drops: [BalloonCells]Drop{
		{ID: 10007001, ItemID: 50001476, Amount: 1, Rate: 650},
		{ID: 10007002, ItemID: 50001343, Amount: 1000, Rate: 650},
		{ID: 10007003, ItemID: 50001344, Amount: 1000, Rate: 650},
		{ID: 10007004, ItemID: 50001475, Amount: 1, Rate: 650},
		{ID: 10007005, ItemID: 50001007, Amount: 1, Rate: 650},
		{ID: 10007006, ItemID: 50001174, Amount: 1, Rate: 650},
		{ID: 10007007, ItemID: 50001175, Amount: 1, Rate: 650},
		{ID: 10007008, ItemID: 50005149, Amount: 2, Rate: 650},
		{ID: 10007009, ItemID: 50001345, Amount: 1000, Rate: 650},
		{ID: 10007010, ItemID: 50001177, Amount: 1, Rate: 650},
		{ID: 10007011, ItemID: 50001176, Amount: 2, Rate: 650},
		{ID: 10007012, ItemID: 50002168, Amount: 5, Rate: 650},
		{ID: 10007013, ItemID: 50001016, Amount: 3, Rate: 650},
		{ID: 10007014, ItemID: 50001375, Amount: 5, Rate: 650},
		{ID: 10007015, ItemID: 50001113, Amount: 1, Rate: 650},
		{ID: 10007016, ItemID: 50005140, Amount: 1, Rate: 250},
	}},
	{ID: 10008, Drops: [BalloonCells]Drop{
		{ID: 10008001, ItemID: 50001476, Amount: 1, Rate: 650},
		{ID: 10008002, ItemID: 50001343, Amount: 1000, Rate: 650},
		{ID: 10008003, ItemID: 50001344, Amount: 1000, Rate: 650},
		{ID: 10008004, ItemID: 50001475, Amount: 1, Rate: 650},
		{ID: 10008005, ItemID: 50001007, Amount: 1, Rate: 650},
		{ID: 10008006, ItemID: 50001174, Amount: 1, Rate: 650},
		{ID: 10008007, ItemID: 50001175, Amount: 1, Rate: 650},
		{ID: 10008008, ItemID: 50005149, Amount: 2, Rate: 650},
		{ID: 10008009, ItemID: 50001345, Amount: 1000, Rate: 650},
		{ID: 10008010, ItemID: 50001177, Amount: 1, Rate: 650},
		{ID: 10008011, ItemID: 50001176, Amount: 2, Rate: 650},
		{ID: 10008012, ItemID: 50001007, Amount: 5, Rate: 650},
		{ID: 10008013, ItemID: 50001016, Amount: 3, Rate: 650},
		{ID: 10008014, ItemID: 50005182, Amount: 5, Rate: 650},
		{ID: 10008015, ItemID: 50005016, Amount: 1, Rate: 650},
		{ID: 10008016, ItemID: 50001561, Amount: 1, Rate: 250},
	}},
	{ID: 10009, Drops: [BalloonCells]Drop{
		{ID: 10009001, ItemID: 50001476, Amount: 1, Rate: 650},
		{ID: 10009002, ItemID: 50001343, Amount: 1000, Rate: 650},
		{ID: 10009003, ItemID: 50001344, Amount: 1000, Rate: 650},
		{ID: 10009004, ItemID: 50001475, Amount: 1, Rate: 650},
		{ID: 10009005, ItemID: 50001007, Amount: 1, Rate: 650},
		{ID: 10009006, ItemID: 50001174, Amount: 1, Rate: 650},
		{ID: 10009007, ItemID: 50001175, Amount: 1, Rate: 650},
		{ID: 10009008, ItemID: 50005149, Amount: 2, Rate: 650},
		{ID: 10009009, ItemID: 50001345, Amount: 1000, Rate: 650},
		{ID: 10009010, ItemID: 50001177, Amount: 1, Rate: 650},
		{ID: 10009011, ItemID: 50001176, Amount: 2, Rate: 650},
		{ID: 10009012, ItemID: 50001007, Amount: 5, Rate: 650},
		{ID: 10009013, ItemID: 50001016, Amount: 3, Rate: 650},
		{ID: 10009014, ItemID: 50005182, Amount: 5, Rate: 650},
		{ID: 10009015, ItemID: 50005013, Amount: 1, Rate: 650},
		{ID: 10009016, ItemID: 50001891, Amount: 1, Rate: 250},
	}},
	{ID: 10010, Drops: [BalloonCells]Drop{
		{ID: 10010001, ItemID: 90001001, Amount: 2, Rate: 650},
		{ID: 10010002, ItemID: 90001002, Amount: 2, Rate: 650},
		{ID: 10010003, ItemID: 90001003, Amount: 2, Rate: 650},
		{ID: 10010004, ItemID: 90001004, Amount: 2, Rate: 650},
		{ID: 10010005, ItemID: 90001023, Amount: 2, Rate: 650},
		{ID: 10010006, ItemID: 90001006, Amount: 2, Rate: 650},
		{ID: 10010007, ItemID: 90001019, Amount: 2, Rate: 650},
		{ID: 10010008, ItemID: 90001008, Amount: 2, Rate: 650},
		{ID: 10010009, ItemID: 90001024, Amount: 2, Rate: 650},
		{ID: 10010010, ItemID: 90001010, Amount: 2, Rate: 650},
		{ID: 10010011, ItemID: 90001022, Amount: 2, Rate: 650},
		{ID: 10010012, ItemID: 90001012, Amount: 2, Rate: 650},
		{ID: 10010013, ItemID: 90001013, Amount: 2, Rate: 650},
		{ID: 10010014, ItemID: 90001014, Amount: 2, Rate: 650},
		{ID: 10010015, ItemID: 90001015, Amount: 2, Rate: 650},
		{ID: 10010016, ItemID: 50005038, Amount: 1, Rate: 250},
	}},
}

// Rates is activity_balloon_rounds_rate.lua.
var Rates = []RoundRate{
	{Round: 1, Normal: 9400, Rare: 600, Skin: 0},
	{Round: 2, Normal: 9200, Rare: 800, Skin: 0},
	{Round: 3, Normal: 9100, Rare: 900, Skin: 0},
	{Round: 4, Normal: 8900, Rare: 750, Skin: 350},
	{Round: 5, Normal: 8500, Rare: 800, Skin: 700},
	{Round: 6, Normal: 8500, Rare: 1500, Skin: 0},
	{Round: 7, Normal: 7500, Rare: 2500, Skin: 0},
	{Round: 8, Normal: 7500, Rare: 2500, Skin: 0},
	{Round: 9, Normal: 7500, Rare: 2500, Skin: 0},
	{Round: 10, Normal: 7500, Rare: 2500, Skin: 0},
	{Round: 11, Normal: 6500, Rare: 3500, Skin: 0},
	{Round: 12, Normal: 6500, Rare: 3500, Skin: 0},
	{Round: 13, Normal: 6500, Rare: 3500, Skin: 0},
	{Round: 14, Normal: 6500, Rare: 3500, Skin: 0},
	{Round: 15, Normal: 6500, Rare: 3500, Skin: 0},
	{Round: 16, Normal: 6500, Rare: 3500, Skin: 0},
	{Round: 17, Normal: 6500, Rare: 3500, Skin: 0},
	{Round: 18, Normal: 6500, Rare: 3500, Skin: 0},
	{Round: 19, Normal: 6500, Rare: 3500, Skin: 0},
	{Round: 20, Normal: 6500, Rare: 3500, Skin: 0},
	{Round: 21, Normal: 5500, Rare: 4500, Skin: 0},
	{Round: 22, Normal: 5500, Rare: 4500, Skin: 0},
	{Round: 23, Normal: 5500, Rare: 4500, Skin: 0},
	{Round: 24, Normal: 5500, Rare: 4500, Skin: 0},
	{Round: 25, Normal: 5500, Rare: 4500, Skin: 0},
}

// Missions is activity_balloon_mission.lua in claim order.
var Missions = []Mission{
	{ID: 10001, Type: 1, Num: -1, ItemID: 50002083, ItemNum: 1, NextID: 10002},
	{ID: 10002, Type: 2, Num: 10, ItemID: 50002083, ItemNum: 1, NextID: 10003},
	{ID: 10003, Type: 2, Num: 20, ItemID: 50002083, ItemNum: 1, NextID: 10004},
	{ID: 10004, Type: 2, Num: 35, ItemID: 50002083, ItemNum: 2, NextID: 10005},
	{ID: 10005, Type: 2, Num: 50, ItemID: 50002083, ItemNum: 3, NextID: 0},
}

// RefreshPrices is activity_balloon_refresh_price.lua: the price of the
// (index+1)-th daily refresh.
var RefreshPrices = []int64{
	0, 10, 20, 30, 40, 50, 60, 70, 80, 90,
}

// PoolOf returns one activity_balloon_pool.lua row.
func PoolOf(id int64) (Pool, bool) {
	for _, pool := range Pools {
		if pool.ID == id {
			return pool, true
		}
	}
	return Pool{}, false
}

// BoxOf returns one activity_balloon_dropbox.lua box.
func BoxOf(id int64) (Box, bool) {
	for _, box := range Boxes {
		if box.ID == id {
			return box, true
		}
	}
	return Box{}, false
}

// RateOf returns one activity_balloon_rounds_rate.lua row.
func RateOf(round int64) (RoundRate, bool) {
	for _, rate := range Rates {
		if rate.Round == round {
			return rate, true
		}
	}
	return RoundRate{}, false
}

// MissionOf returns one activity_balloon_mission.lua row.
func MissionOf(id int64) (Mission, bool) {
	for _, mission := range Missions {
		if mission.ID == id {
			return mission, true
		}
	}
	return Mission{}, false
}

// RefreshPrice returns the crystal price of the (times)-th daily refresh.
func RefreshPrice(times int64) (int64, bool) {
	if times < 1 || times > int64(len(RefreshPrices)) {
		return 0, false
	}
	return RefreshPrices[times-1], true
}

// PoolsOfType returns the pool ids of one type in table order.
func PoolsOfType(poolType int64) []int64 {
	out := make([]int64, 0, len(Pools))
	for _, pool := range Pools {
		if pool.Type == poolType {
			out = append(out, pool.ID)
		}
	}
	return out
}

// SpecialDrop resolves a pool's speical_item_id to its dropbox row.
func SpecialDrop(pool Pool) (Drop, bool) {
	box, found := BoxOf(pool.BoxID)
	if !found {
		return Drop{}, false
	}
	for _, drop := range box.Drops {
		if drop.ID == pool.SpecialRowID {
			return drop, true
		}
	}
	return Drop{}, false
}

// ValidateTables proves the compiled census that the unit tests rely on.
func ValidateTables() error {
	if len(Pools) != 10 || len(Boxes) != 10 || len(Rates) != 25 || len(Missions) != 5 || len(RefreshPrices) != 10 {
		return fmt.Errorf("%w: census pools=%d boxes=%d rates=%d missions=%d prices=%d", ErrInvalid,
			len(Pools), len(Boxes), len(Rates), len(Missions), len(RefreshPrices))
	}
	for _, pool := range Pools {
		if pool.ID <= 0 || (pool.Type != 1 && pool.Type != 2 && pool.Type != 3) || pool.BoxID <= 0 {
			return fmt.Errorf("%w: pool %d", ErrInvalid, pool.ID)
		}
		box, found := BoxOf(pool.BoxID)
		if !found {
			return fmt.Errorf("%w: pool %d box %d", ErrInvalid, pool.ID, pool.BoxID)
		}
		total := int64(0)
		specials := 0
		pairs := make(map[[2]int64]bool, BalloonCells)
		for _, drop := range box.Drops {
			if drop.ID <= 0 || drop.ItemID <= 0 || drop.Amount <= 0 || drop.Rate <= 0 {
				return fmt.Errorf("%w: box %d drop %d", ErrInvalid, box.ID, drop.ID)
			}
			pair := [2]int64{drop.ItemID, drop.Amount}
			if pairs[pair] {
				return fmt.Errorf("%w: box %d repeats item %d x%d", ErrInvalid, box.ID, drop.ItemID, drop.Amount)
			}
			pairs[pair] = true
			total += drop.Rate
			if drop.Rate == 250 {
				specials++
			}
		}
		if total != 10000 || specials != 1 {
			return fmt.Errorf("%w: box %d total=%d specials=%d", ErrInvalid, box.ID, total, specials)
		}
		if _, found := SpecialDrop(pool); !found {
			return fmt.Errorf("%w: pool %d special %d", ErrInvalid, pool.ID, pool.SpecialRowID)
		}
	}
	for index, rate := range Rates {
		if rate.Round != int64(index+1) || rate.Normal < 0 || rate.Rare < 0 || rate.Skin < 0 ||
			rate.Normal+rate.Rare+rate.Skin != 10000 {
			return fmt.Errorf("%w: rate %d", ErrInvalid, rate.Round)
		}
	}
	for index, mission := range Missions {
		if mission.ID <= 0 || (mission.Type != 1 && mission.Type != 2) || mission.ItemID <= 0 || mission.ItemNum <= 0 {
			return fmt.Errorf("%w: mission %d", ErrInvalid, mission.ID)
		}
		if index == len(Missions)-1 {
			if mission.NextID != 0 {
				return fmt.Errorf("%w: last mission next %d", ErrInvalid, mission.NextID)
			}
			continue
		}
		next := Missions[index+1]
		if mission.NextID != next.ID || mission.Num >= next.Num {
			return fmt.Errorf("%w: mission %d chain", ErrInvalid, mission.ID)
		}
	}
	for index, price := range RefreshPrices {
		if price != int64(index)*10 {
			return fmt.Errorf("%w: refresh price %d=%d", ErrInvalid, index+1, price)
		}
	}
	return nil
}
