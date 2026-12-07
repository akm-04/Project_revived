// Package wavee13b holds the pure rules of activity 1226 Summer Festival
// fishing (Activity1226.lua, ActivityFishingMainWindow.lua and its shop and
// book windows). It reads the stock tables activity_fish.lua,
// activity_fish_shop.lua, activity_fishing_rate_fix.lua and the
// misc.lua activity_fishing_* rows, and touches no clock, SQL, transaction or
// wire type.
package wavee13b

import "errors"

const (
	// ActivityFishingID is event 1226 (xyd.Activities.Fishing, Activity1226.lua).
	ActivityFishingID int64 = 1226

	// PolicyID is the in-force contract identity the receipts record.
	PolicyID = "I11A_EVENTS_V1"

	// RodEquip, HookEquip and BaitEquip are the client's gear type numbers
	// (ActivityFishingMainWindow.lua:5-9).
	RodEquip  int64 = 1
	HookEquip int64 = 2
	BaitEquip int64 = 3

	// EquipIndexes is the three rows each gear kind offers
	// (ActivityFishingMainWindow.lua:86).
	EquipIndexes int64 = 3

	// FishCount is the 16-row activity_fish.lua book.
	FishCount = 16
	// FishRarityCount is the six quality weights of activity_fishing_base_rates.
	FishRarityCount = 6

	// FishingCoinItemID is misc.lua activity_fishing_coin_item_id.
	FishingCoinItemID int64 = 50002090
	// CollectionGiftID is misc.lua activity_fishing_collection_reward.
	CollectionGiftID int64 = 90040383
	// CollectionFishCount is the 16 fish the book tracks (txt_bar "/16").
	CollectionFishCount = 16

	// StatePeriod is the one per-player state row of the shared claim ledger.
	StatePeriod = "state"
	// FishPeriod is the per-fish catch record period.
	FishPeriod = "fish"
	// BuyPeriod is the per-purchase entitlement period.
	BuyPeriod = "buy"
	// StateTier is the state row's tier inside the occurrence.
	StateTier int64 = 1
)

var (
	// RodItemIDs is misc.lua activity_fishing_rod_item_ids.
	RodItemIDs = []int64{50002091, 50002092, 50002093}
	// HookItemIDs is misc.lua activity_fishhook_item_ids.
	HookItemIDs = []int64{50002094, 50002095, 50002096}
	// BaitItemIDs is misc.lua activity_fishing_bait_item_ids.
	BaitItemIDs = []int64{50002097, 50002098, 50002099}
	// BaseRates is misc.lua activity_fishing_base_rates: the quality weights
	// before the equipped gear fixes.
	BaseRates = [FishRarityCount]int64{4400, 2400, 1800, 800, 400, 200}
	// LevelThresholds is misc.lua activity_fishing_levels_exp. The client starts
	// at level 1 and adds one level per threshold the total exp reaches
	// (ActivityFishingMainWindow.lua:496-515).
	LevelThresholds = []int64{1000, 2000, 5000, 10000}
)

// ErrInvalid marks a request the compiled tables cannot accept.
var ErrInvalid = errors.New("wavee13b: invalid input")

// ErrRefused marks a well-formed request the player is not eligible for.
var ErrRefused = errors.New("wavee13b: refused")

// Fish is one activity_fish.lua row. Weights are kept in tenths of a kilogram
// because the client prints one decimal place and the table itself carries
// decimals only to one.
type Fish struct {
	ID        int64
	Rarity    int64
	MinWeight int64
	MaxWeight int64
	Price     int64
	Exp       int64
}

// Fishes is activity_fish.lua in row order.
var Fishes = [FishCount]Fish{
	{ID: 1, Rarity: 1, MinWeight: 220, MaxWeight: 920, Price: 80, Exp: 80},
	{ID: 2, Rarity: 1, MinWeight: 28, MaxWeight: 36, Price: 80, Exp: 80},
	{ID: 3, Rarity: 1, MinWeight: 5, MaxWeight: 160, Price: 80, Exp: 80},
	{ID: 4, Rarity: 1, MinWeight: 4, MaxWeight: 18, Price: 80, Exp: 80},
	{ID: 5, Rarity: 2, MinWeight: 16, MaxWeight: 32, Price: 100, Exp: 100},
	{ID: 6, Rarity: 2, MinWeight: 60, MaxWeight: 480, Price: 100, Exp: 100},
	{ID: 7, Rarity: 2, MinWeight: 4, MaxWeight: 16, Price: 100, Exp: 100},
	{ID: 8, Rarity: 3, MinWeight: 12, MaxWeight: 80, Price: 120, Exp: 120},
	{ID: 9, Rarity: 3, MinWeight: 5, MaxWeight: 10, Price: 120, Exp: 120},
	{ID: 10, Rarity: 3, MinWeight: 3, MaxWeight: 8, Price: 120, Exp: 120},
	{ID: 11, Rarity: 4, MinWeight: 8, MaxWeight: 48, Price: 160, Exp: 160},
	{ID: 12, Rarity: 4, MinWeight: 480, MaxWeight: 2980, Price: 160, Exp: 160},
	{ID: 13, Rarity: 5, MinWeight: 120, MaxWeight: 1260, Price: 240, Exp: 240},
	{ID: 14, Rarity: 5, MinWeight: 21000, MaxWeight: 48600, Price: 240, Exp: 240},
	{ID: 15, Rarity: 6, MinWeight: 326, MaxWeight: 486, Price: 360, Exp: 360},
	{ID: 16, Rarity: 6, MinWeight: 268, MaxWeight: 428, Price: 360, Exp: 360},
}

// FishOf returns one activity_fish.lua row.
func FishOf(id int64) (Fish, bool) {
	if id < 1 || id > int64(len(Fishes)) {
		return Fish{}, false
	}
	return Fishes[id-1], true
}

// RateFix is one activity_fishing_rate_fix.lua row: the six quality weight
// deltas of one gear row.
type RateFix struct {
	ID    int64
	Rates [FishRarityCount]int64
}

// RateFixes is activity_fishing_rate_fix.lua in row order.
var RateFixes = []RateFix{
	{ID: 1001, Rates: [FishRarityCount]int64{-380, 120, 120, 80, 40, 20}},
	{ID: 1002, Rates: [FishRarityCount]int64{-640, 120, 240, 160, 80, 40}},
	{ID: 1003, Rates: [FishRarityCount]int64{-780, 0, 360, 240, 120, 60}},
	{ID: 2001, Rates: [FishRarityCount]int64{-380, 120, 120, 80, 40, 20}},
	{ID: 2002, Rates: [FishRarityCount]int64{-640, 120, 240, 160, 80, 40}},
	{ID: 2003, Rates: [FishRarityCount]int64{-780, 0, 360, 240, 120, 60}},
	{ID: 3001, Rates: [FishRarityCount]int64{-380, 120, 120, 80, 40, 20}},
	{ID: 3002, Rates: [FishRarityCount]int64{-640, 120, 240, 160, 80, 40}},
	{ID: 3003, Rates: [FishRarityCount]int64{-780, 0, 360, 240, 120, 60}},
}

// RateWeight applies the equipped rod, hook and bait fixes to the base quality
// weights. Gear rows are keyed 1000*type+index (1001..1003 rod, 2001..2003
// hook, 3001..3003 bait).
func RateWeight(rod, hook, bait int64) ([FishRarityCount]int64, error) {
	weights := BaseRates
	for _, gear := range []struct {
		kind  int64
		index int64
	}{{RodEquip, rod}, {HookEquip, hook}, {BaitEquip, bait}} {
		fix, found := rateFixOf(gear.kind, gear.index)
		if !found {
			return weights, ErrInvalid
		}
		for index := range weights {
			weights[index] += fix.Rates[index]
			if weights[index] < 0 {
				return weights, ErrInvalid
			}
		}
	}
	return weights, nil
}

func rateFixOf(kind, index int64) (RateFix, bool) {
	if index < 1 || index > EquipIndexes {
		return RateFix{}, false
	}
	id := kind*1000 + index
	for _, row := range RateFixes {
		if row.ID == id {
			return row, true
		}
	}
	return RateFix{}, false
}

// RarityByRoll picks a fish quality from the weights using a uniform roll.
func RarityByRoll(weights [FishRarityCount]int64, roll uint64) (int64, error) {
	total := int64(0)
	for _, weight := range weights {
		total += weight
	}
	if total <= 0 {
		return 0, ErrInvalid
	}
	point := int64(roll % uint64(total))
	for index, weight := range weights {
		if point < weight {
			return int64(index) + 1, nil
		}
		point -= weight
	}
	return 0, ErrInvalid
}

// FishByRarity picks one fish of the quality using a uniform roll. Only the six
// rows that share the quality are eligible.
func FishByRarity(rarity int64, roll uint64) (Fish, error) {
	if rarity < 1 || rarity > FishRarityCount {
		return Fish{}, ErrInvalid
	}
	candidates := make([]Fish, 0, FishCount)
	for _, fish := range Fishes {
		if fish.Rarity == rarity {
			candidates = append(candidates, fish)
		}
	}
	if len(candidates) == 0 {
		return Fish{}, ErrInvalid
	}
	return candidates[int(roll%uint64(len(candidates)))], nil
}

// WeightByRoll picks the catch weight inside the fish range. The client prints
// the value in kilograms with one decimal.
func WeightByRoll(fish Fish, roll uint64) int64 {
	if fish.MaxWeight <= fish.MinWeight {
		return fish.MinWeight
	}
	return fish.MinWeight + int64(roll%uint64(fish.MaxWeight-fish.MinWeight+1))
}

// Level is the client's fishing level for a total exp. The misc.lua rows are
// per-level costs: the client subtracts each row in turn and stops when the
// remainder cannot pay the next one (ActivityFishingMainWindow.lua:601-614).
func Level(exp int64) int64 {
	level := int64(1)
	remaining := exp
	for _, threshold := range LevelThresholds {
		if remaining < threshold {
			break
		}
		remaining -= threshold
		level++
	}
	return level
}

// EquipItemID maps a gear kind and one-based index to its item id.
func EquipItemID(kind, index int64) (int64, bool) {
	if index < 1 || index > EquipIndexes {
		return 0, false
	}
	ids, found := gearItems(kind)
	if !found {
		return 0, false
	}
	return ids[index-1], true
}

func gearItems(kind int64) ([]int64, bool) {
	switch kind {
	case RodEquip:
		return RodItemIDs, true
	case HookEquip:
		return HookItemIDs, true
	case BaitEquip:
		return BaitItemIDs, true
	default:
		return nil, false
	}
}

// ShopRow is one activity_fish_shop.lua row.
type ShopRow struct {
	ID           int64
	ItemID       int64
	BuyLimit     int64
	DailyRefresh int64
	CostType     int64
	NeedItem     int64
	NeedLev      int64
	Price        int64
}

// ShopRows is activity_fish_shop.lua in row order.
var ShopRows = []ShopRow{
	{ID: 1, ItemID: 50002092, BuyLimit: 1, DailyRefresh: 0, CostType: 50002090, NeedItem: 0, NeedLev: 2, Price: 200},
	{ID: 2, ItemID: 50002093, BuyLimit: 1, DailyRefresh: 0, CostType: 2, NeedItem: 0, NeedLev: 4, Price: 200},
	{ID: 3, ItemID: 50002095, BuyLimit: 1, DailyRefresh: 0, CostType: 50002090, NeedItem: 0, NeedLev: 3, Price: 200},
	{ID: 4, ItemID: 50002096, BuyLimit: 1, DailyRefresh: 0, CostType: 2, NeedItem: 0, NeedLev: 5, Price: 200},
	{ID: 5, ItemID: 50002097, BuyLimit: 20, DailyRefresh: 0, CostType: 1, NeedItem: 0, NeedLev: 1, Price: 50000},
	{ID: 6, ItemID: 50002097, BuyLimit: -1, DailyRefresh: 0, CostType: 2, NeedItem: 0, NeedLev: 1, Price: 50},
	{ID: 7, ItemID: 50002098, BuyLimit: 5, DailyRefresh: 1, CostType: 50002090, NeedItem: 0, NeedLev: 3, Price: 150},
	{ID: 8, ItemID: 50002098, BuyLimit: -1, DailyRefresh: 0, CostType: 2, NeedItem: 0, NeedLev: 3, Price: 50},
	{ID: 9, ItemID: 50002099, BuyLimit: 5, DailyRefresh: 1, CostType: 50002090, NeedItem: 0, NeedLev: 5, Price: 200},
	{ID: 10, ItemID: 50002099, BuyLimit: -1, DailyRefresh: 0, CostType: 2, NeedItem: 0, NeedLev: 5, Price: 65},
	{ID: 11, ItemID: 50001375, BuyLimit: -1, DailyRefresh: 0, CostType: 50002090, NeedItem: 0, NeedLev: 1, Price: 600},
	{ID: 12, ItemID: 50001005, BuyLimit: -1, DailyRefresh: 0, CostType: 50002090, NeedItem: 0, NeedLev: 1, Price: 150},
	{ID: 13, ItemID: 40001254, BuyLimit: 160, DailyRefresh: 1, CostType: 50002090, NeedItem: 0, NeedLev: 3, Price: 270},
	{ID: 14, ItemID: 50002111, BuyLimit: 1, DailyRefresh: 0, CostType: 50002090, NeedItem: 0, NeedLev: 3, Price: 18000},
	{ID: 15, ItemID: 50002049, BuyLimit: 1, DailyRefresh: 0, CostType: 50002090, NeedItem: 0, NeedLev: 4, Price: 16500},
	{ID: 16, ItemID: 40001212, BuyLimit: 160, DailyRefresh: 1, CostType: 50002090, NeedItem: 0, NeedLev: 4, Price: 180},
	{ID: 17, ItemID: 40001102, BuyLimit: 160, DailyRefresh: 1, CostType: 50002090, NeedItem: 0, NeedLev: 5, Price: 150},
	{ID: 18, ItemID: 50001909, BuyLimit: 1, DailyRefresh: 0, CostType: 50002090, NeedItem: 0, NeedLev: 5, Price: 19800},
	{ID: 19, ItemID: 110004045, BuyLimit: 1, DailyRefresh: 0, CostType: 50002090, NeedItem: 0, NeedLev: 5, Price: 8000},
	{ID: 20, ItemID: 110004044, BuyLimit: 1, DailyRefresh: 0, CostType: 50002090, NeedItem: 0, NeedLev: 5, Price: 8000},
}

// ShopRowOf returns one shop row.
func ShopRowOf(id int64) (ShopRow, bool) {
	if id < 1 || id > int64(len(ShopRows)) {
		return ShopRow{}, false
	}
	return ShopRows[id-1], true
}

// Cost is one unit cost of a shop row: an item stack when ItemID is positive,
// otherwise the named scalar.
type Cost struct {
	ItemID      int64
	ResourceKey string
	Amount      int64
}

// UnitCost maps the row's cost_type. The client treats 1 as mana, 2 as crystal
// and any value above 1000 as an item id (ActivityFishingShopWindow.lua:206-212,
// ActivityFishingShopDetailWindow.lua:245-258).
func (row ShopRow) UnitCost() (Cost, bool) {
	if row.Price <= 0 {
		return Cost{}, false
	}
	switch row.CostType {
	case 1:
		return Cost{ResourceKey: "mana", Amount: row.Price}, true
	case 2:
		return Cost{ResourceKey: "crystal", Amount: row.Price}, true
	default:
		if row.CostType > 1000 {
			return Cost{ItemID: row.CostType, Amount: row.Price}, true
		}
		return Cost{}, false
	}
}

// BuysAllowed refuses a purchase over the row's remaining limit. A negative
// buy_limit is unlimited (ActivityFishingShopWindow.lua:118-128).
func (row ShopRow) BuysAllowed(bought, num int64) error {
	if num < 1 {
		return ErrInvalid
	}
	if row.BuyLimit < 0 {
		return nil
	}
	if bought+num > row.BuyLimit {
		return ErrRefused
	}
	return nil
}

// CollectionComplete reports whether every fish has been caught at least once.
func CollectionComplete(caught int) bool {
	return caught >= CollectionFishCount
}
