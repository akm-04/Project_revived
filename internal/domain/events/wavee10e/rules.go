package wavee10e

import (
	"errors"
	"fmt"
	"math"
)

var (
	// ErrInvalid is a request or table the rules cannot express.
	ErrInvalid = errors.New("wave e10e: invalid request")
	// ErrRefused is a permanent rule refusal.
	ErrRefused = errors.New("wave e10e: refused")
)

// PolicyID is the contract identity every receipt records.
const PolicyID = "I11A_EVENTS_WAVE_E10E_V1"

// IsHeroItem reports whether item_id is a hero award. The stock item table
// types every 10001xxx row as a hero (type -1); the compiled love-letter and
// sakura tables only use that range for hero awards.
func IsHeroItem(itemID int64) bool {
	return itemID >= 10000000 && itemID < 11000000
}

// LoveLetterEligible reports whether a raffle row is in the player's pool. A
// row with vip_limit 9 is the SX (rarity 3) pool and needs VIP 9; every other
// row is open to all players (LOVE_LETTER_RULE rule 1).
func LoveLetterEligible(row LoveLetterRow, vipLevel int64) bool {
	return row.VIPLimit <= vipLevel
}

// LoveLetterPool is the weighted pool for a VIP level in compiled row order.
func LoveLetterPool(vipLevel int64) []LoveLetterRow {
	pool := make([]LoveLetterRow, 0, len(LoveLetterRows))
	for _, row := range LoveLetterRows {
		if LoveLetterEligible(row, vipLevel) {
			pool = append(pool, row)
		}
	}
	return pool
}

// LoveLetterPick picks one pool row with a uniform value.
func LoveLetterPick(pool []LoveLetterRow, value uint64) (LoveLetterRow, error) {
	rates := make([]int64, len(pool))
	for index, row := range pool {
		if row.ItemID <= 0 || row.Amount <= 0 || row.Rate <= 0 {
			return LoveLetterRow{}, fmt.Errorf("%w: raffle row %d", ErrInvalid, row.ID)
		}
		rates[index] = row.Rate
	}
	index, err := weightedIndex(rates, value)
	if err != nil {
		return LoveLetterRow{}, err
	}
	return pool[index], nil
}

// LoveLetterResetRarity is the rarity that resets the pity counter: rarest
// (3) for VIP 9, rare (2) otherwise (LOVE_LETTER_RULE rule 3).
func LoveLetterResetRarity(vipLevel int64) int64 {
	if vipLevel >= LoveLetterVIPLevel {
		return 3
	}
	return 2
}

// LoveLetterGuaranteePool is the reset-rarity pool the 40-draw box pays from.
func LoveLetterGuaranteePool(vipLevel int64) []LoveLetterRow {
	rarity := LoveLetterResetRarity(vipLevel)
	pool := make([]LoveLetterRow, 0, len(LoveLetterRows))
	for _, row := range LoveLetterRows {
		if row.Rarity == rarity && LoveLetterEligible(row, vipLevel) {
			pool = append(pool, row)
		}
	}
	return pool
}

// LoveLetterAwardTimes is the client's shown pity progress: the draws taken
// since the last reset-rarity row. resetTier is the highest claim tier whose
// choice reached the reset rarity, or zero when none did.
func LoveLetterAwardTimes(draws, resetTier int64) int64 {
	if draws < 0 {
		draws = 0
	}
	if resetTier < 0 || resetTier > draws {
		resetTier = draws
	}
	return draws - resetTier
}

// LoveLetterCost is the paid raffle cost. raffle_type 1 spends crystals, 2
// spends one Love Letter per draw. One of itemCount and crystals is zero.
func LoveLetterCost(raffleType, times int64) (itemID, itemCount, crystals int64, err error) {
	if times != 1 && times != 10 {
		return 0, 0, 0, fmt.Errorf("%w: draw times %d", ErrInvalid, times)
	}
	switch raffleType {
	case 1:
		if times == 1 {
			return 0, 0, LoveLetterCrystalOnce, nil
		}
		return 0, 0, LoveLetterCrystalTen, nil
	case 2:
		return LoveLetterLetterItemID, times, 0, nil
	default:
		return 0, 0, 0, fmt.Errorf("%w: raffle type %d", ErrInvalid, raffleType)
	}
}

// LoveLetterChangeCost is the source scroll count the 4:1 exchange debits.
func LoveLetterChangeCost(num int64) (int64, error) {
	if num <= 0 || num > math.MaxInt64/LoveLetterExchangeRatio {
		return 0, fmt.Errorf("%w: exchange quantity %d", ErrInvalid, num)
	}
	return num * LoveLetterExchangeRatio, nil
}

// IsLoveLetterExchangeItem reports whether item_id is an exchangeable SX girl
// scroll.
func IsLoveLetterExchangeItem(itemID int64) bool {
	for _, candidate := range LoveLetterExchangeItems {
		if candidate == itemID {
			return true
		}
	}
	return false
}

// LoveLetterDetails is the MID 229 object Activity1183.lua reads
// (details.award_times, :26-30).
func LoveLetterDetails(awardTimes int64) map[string]any {
	return map[string]any{"award_times": awardTimes}
}

// SakuraRecipeOf returns the compose recipe that produces foodID.
func SakuraRecipeOf(foodID int64) (SakuraRecipe, bool) {
	for _, recipe := range SakuraRecipes {
		if recipe.FoodID == foodID {
			return SakuraRecipe{ID: recipe.ID, FoodID: recipe.FoodID,
				Materials: append([]int64(nil), recipe.Materials...), Satisfaction: recipe.Satisfaction}, true
		}
	}
	return SakuraRecipe{}, false
}

// SakuraShopRowOf returns one activity_sakura3_shop.lua row.
func SakuraShopRowOf(id int64) (SakuraShopRow, bool) {
	for _, row := range SakuraShopRows {
		if row.ID == id {
			return row, true
		}
	}
	return SakuraShopRow{}, false
}

// SakuraSatisfaction is the total satisfaction earned by every compose.
func SakuraSatisfaction(byRecipe map[int]int64) int64 {
	total := int64(0)
	for _, recipe := range SakuraRecipes {
		count := byRecipe[int(recipe.ID)]
		if count > 0 {
			total += count * recipe.Satisfaction
		}
	}
	return total
}

// SakuraSpent is the satisfaction spent on every shop exchange.
func SakuraSpent(byShop map[int]int64) int64 {
	total := int64(0)
	for _, row := range SakuraShopRows {
		count := byShop[int(row.ID)]
		if count > 0 {
			total += count * row.Cost
		}
	}
	return total
}

// SakuraSatisfactionBalance is earned minus spent, never negative.
func SakuraSatisfactionBalance(byRecipe, byShop map[int]int64) int64 {
	balance := SakuraSatisfaction(byRecipe) - SakuraSpent(byShop)
	if balance < 0 {
		return 0
	}
	return balance
}

// SakuraUsedItems lists the foods already composed, in recipe order. The client
// keeps the same list in details.base_info.used_items (Sakura2018.lua:37-54).
func SakuraUsedItems(byRecipe map[int]int64) []int64 {
	used := make([]int64, 0, len(SakuraRecipes))
	for _, recipe := range SakuraRecipes {
		if byRecipe[int(recipe.ID)] > 0 {
			used = append(used, recipe.FoodID)
		}
	}
	return used
}

// SakuraBuyTimes is the client's per-row purchase counter keyed by row id
// (Sakura2018ExchangeWindow.lua:125-126).
func SakuraBuyTimes(byShop map[int]int64) map[string]int64 {
	times := make(map[string]int64, len(byShop))
	for id, count := range byShop {
		if count > 0 {
			times[fmt.Sprintf("%d", id)] = count
		}
	}
	return times
}

// SakuraBaseInfo is the refreshed base_info block both the compose and the
// exchange reply carry.
func SakuraBaseInfo(satisfaction int64, used []int64) map[string]any {
	if used == nil {
		used = []int64{}
	}
	return map[string]any{"satisfy": satisfaction, "used_items": used}
}

// SakuraDetails is the MID 229 object Sakura2018.lua reads.
func SakuraDetails(byRecipe, byShop map[int]int64) map[string]any {
	return map[string]any{
		"base_info": SakuraBaseInfo(SakuraSatisfactionBalance(byRecipe, byShop), SakuraUsedItems(byRecipe)),
		"buy_times": SakuraBuyTimes(byShop),
	}
}

// SakuraBuyAllowed reports whether a shop row's per-player limit still allows
// one more exchange.
func SakuraBuyAllowed(row SakuraShopRow, bought int64) bool {
	return row.BuyLimit == SakuraUnlimited || bought < row.BuyLimit
}

func weightedIndex(rates []int64, value uint64) (int, error) {
	total := int64(0)
	for _, rate := range rates {
		if rate <= 0 {
			return 0, fmt.Errorf("%w: non-positive weight", ErrInvalid)
		}
		total += rate
	}
	if total <= 0 {
		return 0, fmt.Errorf("%w: empty weight table", ErrInvalid)
	}
	roll := int64(value % uint64(total))
	for index, rate := range rates {
		if roll < rate {
			return index, nil
		}
		roll -= rate
	}
	return len(rates) - 1, nil
}
