package wavee10a

import (
	"errors"
	"fmt"
)

var (
	// ErrInvalid is a request or table the rules cannot express.
	ErrInvalid = errors.New("wave e10a: invalid request")
	// ErrRefused is a permanent rule refusal.
	ErrRefused = errors.New("wave e10a: refused")
)

const (
	// SpringDialPeriod is the claim period of every 1037 spin.
	SpringDialPeriod = "spin"
	// GashaponDrawPeriod is the claim period of every 1068 pull and
	// GashaponPityPeriod the period of every pity gift.
	GashaponDrawPeriod = "draw"
	GashaponPityPeriod = "pity"
)

// WeightedIndex picks one zero-based row from rates given a uniform value.
func WeightedIndex(rates []int64, value uint64) (int, error) {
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

// SpringDialPick returns the wheel row a uniform value lands on.
func SpringDialPick(value uint64) (SpringDialRow, error) {
	rates := make([]int64, len(SpringDialRows))
	for index, row := range SpringDialRows {
		rates[index] = row.Rate
	}
	index, err := WeightedIndex(rates, value)
	if err != nil {
		return SpringDialRow{}, err
	}
	return SpringDialRows[index], nil
}

// SpringDialTimes is the remaining spin count: the free login chance plus one
// per qualifying paid row, less the spins taken, plus the extra spins row 7
// granted. Every term is clamped so a stale read never goes negative.
func SpringDialTimes(freeChances, paidRows, draws, extraSpins int64) int64 {
	if freeChances < 0 {
		freeChances = 0
	}
	if paidRows < 0 {
		paidRows = 0
	}
	if draws < 0 {
		draws = 0
	}
	if extraSpins < 0 {
		extraSpins = 0
	}
	times := freeChances + paidRows - draws + extraSpins
	if times < 0 {
		return 0
	}
	return times
}

// SpringDialDetails is the MID 229 object Activity1037.lua reads: the remaining
// spins (:32-34) and the lucky-star balance (:35-36).
func SpringDialDetails(times, luckyStars int64) map[string]any {
	return map[string]any{"times": times, "lucky_star": luckyStars}
}

// SpringDialStarAward is the lucky-star award entry. The stock window reads
// lucky_star from the entry itself (SpringTurntableActivityWindow.lua:290-292)
// and the award window renders the client's -100 star icon
// (AlertAwardWindow.lua:171-172).
func SpringDialStarAward() map[string]any {
	return map[string]any{"table_id": SpringDialStarItemID, "item_num": int64(1), "lucky_star": int64(1)}
}

// GashaponCoins is the draw coin balance: one per distinct login day, one per
// distinct game day reaching 150 daily-quest medal points, and one per separate
// paid row of 300 diamonds, less the pulls taken.
func GashaponCoins(loginDays, medalDays, chargeCoins, draws int64) int64 {
	if loginDays < 0 {
		loginDays = 0
	}
	if medalDays < 0 {
		medalDays = 0
	}
	if chargeCoins < 0 {
		chargeCoins = 0
	}
	if draws < 0 {
		draws = 0
	}
	coins := loginDays*GashaponLoginCoinsPerDay + medalDays + chargeCoins - draws
	if coins < 0 {
		return 0
	}
	return coins
}

// GashaponRecordInfo is the pity progress the client renders: cur_num wraps
// every 20 pulls and record counts the unclaimed guarantee gifts.
func GashaponRecordInfo(draws, pities int64) (curNum int64, record int64) {
	if draws < 0 {
		draws = 0
	}
	if pities < 0 {
		pities = 0
	}
	curNum = draws % GashaponPityThreshold
	record = draws/GashaponPityThreshold - pities
	if record < 0 {
		record = 0
	}
	return curNum, record
}

// GashaponDrawCount is the client's 1x/10x selector: index 1 pulls once, index
// 2 pulls ten or the remaining coins (Activity1068.lua:114-124,132-140).
func GashaponDrawCount(index, coins int64) (int64, error) {
	switch index {
	case 1:
		if coins < 1 {
			return 0, fmt.Errorf("%w: no draw coin", ErrRefused)
		}
		return 1, nil
	case 2:
		count := int64(10)
		if coins < count {
			count = coins
		}
		if count < 1 {
			return 0, fmt.Errorf("%w: no draw coin", ErrRefused)
		}
		return count, nil
	default:
		return 0, fmt.Errorf("%w: draw index %d", ErrInvalid, index)
	}
}

// GashaponDetails is the MID 229 object Activity1068.lua reads: the coin count
// (:16, :263), the server time (:20) and the pity progress (:262).
func GashaponDetails(serverTime, coins, draws, pities int64) map[string]any {
	curNum, record := GashaponRecordInfo(draws, pities)
	return map[string]any{
		"server_time": serverTime,
		"times":       coins,
		"record_info": map[string]any{"cur_num": curNum, "record": record},
	}
}

// PickDrop rolls one compiled pool with a uniform value.
func PickDrop(pool []Drop, value uint64) (Drop, error) {
	rates := make([]int64, len(pool))
	for index, drop := range pool {
		if drop.ItemID <= 0 || drop.Amount <= 0 || drop.Rate <= 0 {
			return Drop{}, fmt.Errorf("%w: drop row %d", ErrInvalid, drop.ItemID)
		}
		rates[index] = drop.Rate
	}
	index, err := WeightedIndex(rates, value)
	if err != nil {
		return Drop{}, err
	}
	return pool[index], nil
}

// VIPBoxPool returns the chest's hero pool and the VIP level it requires.
// award_id 2 is the VIP9 chest and award_id 1 the VIP5 chest
// (VipBoxDrawWindow.lua:6-9,83,105-110,128-132).
func VIPBoxPool(awardID int64) ([]VIPBoxHero, int64, error) {
	switch awardID {
	case 2:
		return VIPBoxFirstPool, VIPBoxFirstLevel, nil
	case 1:
		return VIPBoxSecondPool, VIPBoxSecondLevel, nil
	default:
		return nil, 0, fmt.Errorf("%w: award id %d", ErrInvalid, awardID)
	}
}

// VIPBoxHeroAt picks one hero of a chest with a uniform value. The client table
// carries no per-hero weight, so the rows are equally likely.
func VIPBoxHeroAt(pool []VIPBoxHero, value uint64) (VIPBoxHero, error) {
	if len(pool) == 0 {
		return VIPBoxHero{}, fmt.Errorf("%w: empty chest", ErrInvalid)
	}
	return pool[value%uint64(len(pool))], nil
}

// VIPBoxMagicCard is the 0..5 magic card number.
func VIPBoxMagicCard(value uint64) int64 {
	return int64(value % uint64(VIPBoxMagicCardSides))
}

// VIPBoxBonusScrolls is rule 3: the bonus scroll count is 2*(card number) and
// zero when the card shows zero.
func VIPBoxBonusScrolls(card int64) int64 {
	if card <= 0 {
		return 0
	}
	return 2 * card
}

// VIPBoxScrollItem is the hero's 契約書 item id.
func VIPBoxScrollItem(heroID int64) int64 {
	return heroID + VIPBoxScrollItemOffset
}

// PetGrowUpBagOf returns one activity_petgrowup.lua bag by its 1-based row id.
func PetGrowUpBagOf(id int64) (PetGrowUpBag, bool) {
	for _, bag := range PetGrowUpBags {
		if bag.ID == id {
			return PetGrowUpBag{ID: bag.ID, Price: bag.Price, GiftIDs: append([]int64(nil), bag.GiftIDs...)}, true
		}
	}
	return PetGrowUpBag{}, false
}

// PetGrowUpChoice maps the client's sub_award_id (the chosen gift id) to the
// claim's 1..10 choice index (SelectGiftBagWindow.lua:328-334).
func PetGrowUpChoice(bag PetGrowUpBag, giftID int64) (int, int64, error) {
	for index, candidate := range bag.GiftIDs {
		if candidate == giftID {
			return index + 1, candidate, nil
		}
	}
	return 0, 0, fmt.Errorf("%w: gift %d is not in bag %d", ErrRefused, giftID, bag.ID)
}

// PetGrowUpDetails is the MID 229 object Activity1160.lua reads:
// details.base_info.is_awards, one flag per bag (:201-232, :370-390).
func PetGrowUpDetails(claimed map[int64]bool) map[string]any {
	flags := make([]int64, PetGrowUpBagCount)
	for index, bag := range PetGrowUpBags {
		if claimed[bag.ID] {
			flags[index] = 1
		}
	}
	return map[string]any{"base_info": map[string]any{"is_awards": flags}}
}

// AliceBox2RowOf returns one activity_alice_box2.lua tier.
func AliceBox2RowOf(id int64) (AliceBox2Row, bool) {
	for _, row := range AliceBox2Rows {
		if row.ID == id {
			return row, true
		}
	}
	return AliceBox2Row{}, false
}

// AliceBox2Points is today's point balance: ten spent diamonds are one point,
// less the cost of every redemption taken today (ACTIVITY_ALICE_BOX2_RULE).
func AliceBox2Points(spentDiamonds int64, redemptionsByTier map[int64]int64) int64 {
	if spentDiamonds < 0 {
		spentDiamonds = 0
	}
	points := spentDiamonds / AliceBox2DiamondsPerPoint
	for _, row := range AliceBox2Rows {
		spent := redemptionsByTier[row.ID]
		if spent > 0 {
			points -= row.Cost * spent
		}
	}
	if points < 0 {
		return 0
	}
	return points
}

// AliceBox2Details is the MID 229 object Activity1227.lua reads:
// details.base_info.point and is_awarded[1..3] (:39-40, :77, :131-140).
func AliceBox2Details(points int64, redemptionsByTier map[int64]int64) map[string]any {
	awarded := make([]int64, AliceBox2TierCount)
	for index, row := range AliceBox2Rows {
		awarded[index] = redemptionsByTier[row.ID]
	}
	return map[string]any{"base_info": map[string]any{"point": points, "is_awarded": awarded}}
}

// MagicVendingDetails is the MID 229 object Activity1175.lua reads: the summon
// target the switch command stored (:18).
func MagicVendingDetails(showPartnerID int64) map[string]any {
	if showPartnerID < 0 {
		showPartnerID = 0
	}
	return map[string]any{"show_partner_id": showPartnerID}
}
