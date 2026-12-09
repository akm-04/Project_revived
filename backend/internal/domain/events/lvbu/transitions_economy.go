package lvbu

import (
	"fmt"
	"strconv"
	"strings"

	cd "gxb.local/backend/v2/internal/domain/combat"
)

// NormalSummonType is the only raffle the client spins. Type 22 is the VIP tab,
// which shows the star shop in place of the draw buttons and is refused
// (LvbuRaffleWindow.lua:180-190, 327-353).
const NormalSummonType int64 = 21

// ShopQuantityLimit is the client's misc.friend_buy_limit: one 1430 buy carries
// at most ten units (LvbuSureExchangeWindow.lua:94-95).
const ShopQuantityLimit int64 = 10

// SPItemStackCap is the client item stack of 40001276, the ceiling the stock
// confirm window applies to one 3117 buy (LvbuSureExchangeWindow.lua:79-87;
// resource catalogue stack_item:40001276 = 999).
const SPItemStackCap int64 = 999

// LuckCertain is the luck at which the lucky-star slot always hits: luck is in
// the dropbox rate base (rates are /10000), so the chance is luck/LuckCertain.
const LuckCertain int64 = 10000

// summonLuckStep is the summon row's rate_step (summon.lua row 21: 150): every
// paid draw adds it to luck, and the client shows floor(normal/rate_step), so
// the shown luck counts paid draws since the last star (owner ruling
// 2026-11-30, I11A_EVENT_LVBU_POLICY_V1 version 2).
func summonLuckStep(row SummonRow) (int64, error) {
	step, err := strconv.ParseInt(strings.TrimSpace(row.RateStep), 10, 64)
	if err != nil || step <= 0 {
		return 0, fmt.Errorf("%w: summon %d rate_step %q", ErrUnavailable, row.Type, row.RateStep)
	}
	return step, nil
}

// Summon is MID 1428: the normal raffle. Index 1 is the daily free single and
// needs free_summon_times; index 2 is a paid single and 3 a paid five. Every
// paid draw accrues luck and rolls the lucky-star slot; a hit grants the
// table_id -1 star row and clears luck, otherwise the draw rolls dropbox 520002.
func Summon(state State, catalog Catalog, summonType, summonIndex int64, stream *cd.Stream) (Result, error) {
	if summonType != NormalSummonType {
		return Result{}, fmt.Errorf("%w: summon type %d", ErrRefused, summonType)
	}
	row, found := findSummon(catalog, summonType)
	if !found {
		return Result{}, fmt.Errorf("%w: summon type %d", ErrUnavailable, summonType)
	}
	if summonIndex < 1 || summonIndex > int64(len(row.Crystal)) || summonIndex > int64(len(row.Draws)) {
		return Result{}, fmt.Errorf("%w: summon index %d", ErrInvalid, summonIndex)
	}
	if stream == nil {
		return Result{}, ErrUnavailable
	}
	cost := row.Crystal[summonIndex-1]
	draws := row.Draws[summonIndex-1]
	if cost < 0 || draws <= 0 {
		return Result{}, fmt.Errorf("%w: summon %d policy", ErrUnavailable, summonType)
	}
	if summonIndex == 1 && state.FreeSummonTimes <= 0 {
		return Result{}, fmt.Errorf("%w: the free draw is spent", ErrRefused)
	}
	luckStep, err := summonLuckStep(row)
	if err != nil {
		return Result{}, err
	}
	out := Clone(state)
	result := Result{Cost: Cost{Crystal: cost}}
	awards := make([]any, 0, draws)
	if summonIndex == 1 {
		out.FreeSummonTimes--
	}
	paid := cost > 0
	for draw := int64(0); draw < draws; draw++ {
		if paid {
			out.Luck = minInt64(out.Luck+luckStep, LuckCertain)
			out.Normal += luckStep
		}
		if out.Luck > 0 && int64(stream.Uniform(uint64(LuckCertain))) < out.Luck {
			out.Luck = 0
			out.Normal = 0
			out.LuckyStar++
			awards = append(awards, starAwardRow())
			continue
		}
		drop, err := rollDropbox(catalog, row.Dropbox, stream)
		if err != nil {
			return Result{}, err
		}
		awards = append(awards, itemAwardRow(drop.ItemID, drop.ItemNum))
		result.Grants = append(result.Grants, Grant{ItemID: drop.ItemID, Amount: drop.ItemNum})
	}
	out.SummonTimes += draws
	result.State = out
	result.Reply = map[string]any{
		"normal":            out.Normal,
		"super":             out.Super,
		"summon_times":      out.SummonTimes,
		"free_summon_times": out.FreeSummonTimes,
		"lucky_star":        out.LuckyStar,
		"awards":            awards,
	}
	return result, nil
}

// ClaimMilestone is MID 231 for activity 1083: award award_id claims the
// milestone whose raffle threshold the player reached, once per occurrence.
func ClaimMilestone(state State, catalog Catalog, awardID int64, heroItems map[int64]bool) (Result, error) {
	if awardID < 1 || awardID > int64(len(catalog.Milestones)) {
		return Result{}, fmt.Errorf("%w: award %d", ErrInvalid, awardID)
	}
	row := catalog.Milestones[awardID-1]
	if row.ID != awardID {
		return Result{}, ErrUnavailable
	}
	if state.SummonTimes < row.RaffleTimes {
		return Result{}, fmt.Errorf("%w: %d summons are below %d", ErrRefused, state.SummonTimes, row.RaffleTimes)
	}
	if state.IsAwards[awardID-1] != 0 {
		return Result{}, fmt.Errorf("%w: award %d is claimed", ErrRefused, awardID)
	}
	expansion, err := expandGift(catalog, row.GiftID, 1, heroItems)
	if err != nil {
		return Result{}, err
	}
	out := Clone(state)
	out.IsAwards[awardID-1] = 1
	return Result{State: out, Grants: expansion.grants, HeroAwards: expansion.heroes, Reply: map[string]any{"awards": expansion.awards}}, nil
}

// ShopExchange is MID 1437: the lucky-star shop. VIP rows need the row's VIP
// level, each row keeps its per-occurrence limit (-1 unlimited) and the cost is
// spent in lucky stars.
func ShopExchange(state State, catalog Catalog, id, vip int64, heroItems map[int64]bool) (Result, error) {
	if id < 1 || id > int64(len(catalog.Exchange)) {
		return Result{}, fmt.Errorf("%w: exchange row %d", ErrInvalid, id)
	}
	row := catalog.Exchange[id-1]
	if row.ID != id {
		return Result{}, ErrUnavailable
	}
	if row.VIP > 0 && vip < row.VIP {
		return Result{}, fmt.Errorf("%w: exchange row %d needs VIP %d", ErrRefused, id, row.VIP)
	}
	used := state.ExchangeTimes[id-1]
	if row.Limit >= 0 && used >= row.Limit {
		return Result{}, fmt.Errorf("%w: exchange row %d reached its limit", ErrRefused, id)
	}
	if state.LuckyStar < row.Cost {
		return Result{}, fmt.Errorf("%w: %d lucky stars are below the cost %d", ErrRefused, state.LuckyStar, row.Cost)
	}
	expansion, err := expandGift(catalog, row.GiftID, 1, heroItems)
	if err != nil {
		return Result{}, err
	}
	out := Clone(state)
	out.LuckyStar -= row.Cost
	out.ExchangeTimes[id-1] = used + 1
	return Result{State: out, Grants: expansion.grants, HeroAwards: expansion.heroes, Reply: map[string]any{
		"lucky_star":     out.LuckyStar,
		"exchange_times": exchangeTimes(out.ExchangeTimes),
		"awards":         expansion.awards,
	}}, nil
}

// CardFacts are the ownership facts 1438 re-checks before the one card grant.
type CardFacts struct {
	HeroOwned bool
	CardCount int64
}

// CardGrant is MID 1438: one broken card per occurrence while the player owns
// neither the Kratos hero nor the card (I11A_EVENT_LVBU_V1 §5, §8).
func CardGrant(state State, catalog Catalog, facts CardFacts) (Result, error) {
	if state.CardClaimed {
		return Result{}, fmt.Errorf("%w: the card was already granted", ErrRefused)
	}
	if facts.HeroOwned {
		return Result{}, fmt.Errorf("%w: the hero is owned", ErrRefused)
	}
	if facts.CardCount > 0 {
		return Result{}, fmt.Errorf("%w: the card is held", ErrRefused)
	}
	card, err := catalog.MiscInt("lvbu_broken_card")
	if err != nil || card <= 0 {
		return Result{}, ErrUnavailable
	}
	out := Clone(state)
	out.CardClaimed = true
	return Result{State: out, Grants: []Grant{{ItemID: card, Amount: 1}}, Reply: map[string]any{
		"awards":         []any{itemAwardRow(card, 1)},
		"fengxian_times": out.FengxianTimes,
	}}, nil
}

// Repair is MID 1429: the repair price in lvbu_coin and one broken card become
// the Kratos hero. Ownership is the service's pre-debit check; the reply's
// partner_info is the full hero object the summon reply builds.
func Repair(state State, catalog Catalog) (Result, error) {
	price, err := catalog.MiscInt("lvbu_repair_dollar")
	if err != nil || price <= 0 {
		return Result{}, ErrUnavailable
	}
	card, err := catalog.MiscInt("lvbu_broken_card")
	if err != nil || card <= 0 {
		return Result{}, ErrUnavailable
	}
	hero, err := catalog.MiscInt("lvbu_partner_id")
	if err != nil || hero <= 0 {
		return Result{}, ErrUnavailable
	}
	return Result{
		State:      state,
		Cost:       Cost{LvbuCoin: price, Items: []ItemCost{{ItemID: card, Amount: 1}}},
		HeroAwards: []HeroAward{{TableID: hero, AwardIndex: -1, RefuseWhenOwned: true, ReplyKey: "partner_info"}},
		Reply:      map[string]any{},
	}, nil
}

// ShopFacts are the roster and backpack facts the 1430 gates re-check
// (LvbuShopWindow.lua:52-92). KratosFengxianTier is the client's awaken tier
// 0/1/2 that selects a fengxian stage.
type ShopFacts struct {
	KratosStar         int64
	KratosAwakened     bool
	KratosFengxianTier int64
	LvlingqiAwakened   bool
	LilyStar           int64
	MemoirOwned        bool
	RaisingChildOwned  bool
}

// ShopBuy is MID 1430: one activity_lvbu_shop_item row costs sell_price x num
// lvbu_coin, grants its gift per unit, re-checks the client's unlock covers and
// applies the fengxian stage limit of row 12.
func ShopBuy(state State, catalog Catalog, id, num int64, facts ShopFacts, heroItems map[int64]bool) (Result, error) {
	if id < 1 || id > int64(len(catalog.ShopItems)) {
		return Result{}, fmt.Errorf("%w: shop row %d", ErrInvalid, id)
	}
	row := catalog.ShopItems[id-1]
	if row.ID != id {
		return Result{}, ErrUnavailable
	}
	spItem, err := catalog.MiscInt("activity_lvbu_shop_lvbusp_item_id")
	if err != nil {
		return Result{}, ErrUnavailable
	}
	if row.ShowItem == spItem {
		return Result{}, fmt.Errorf("%w: shop row %d is served by 3117", ErrRefused, id)
	}
	if num < 1 {
		return Result{}, fmt.Errorf("%w: quantity %d", ErrInvalid, num)
	}
	if num > ShopQuantityLimit {
		return Result{}, fmt.Errorf("%w: quantity %d", ErrRefused, num)
	}
	unlock, gated := shopUnlocks[id]
	if gated && !unlock.satisfied(facts) {
		return Result{}, fmt.Errorf("%w: shop row %d is locked", ErrRefused, id)
	}
	out := Clone(state)
	fengxianItem, err := catalog.MiscInt("activity_lvbu_shop_fengxian_item_id")
	if err != nil {
		return Result{}, ErrUnavailable
	}
	if row.ShowItem == fengxianItem {
		stage := FengxianStage(catalog, state.FengxianTimes, facts.KratosStar, facts.KratosFengxianTier)
		limit := FengxianLimit(catalog, stage)
		if limit >= 0 && state.FengxianTimes+num > limit {
			return Result{}, fmt.Errorf("%w: the fengxian stage %d allows %d", ErrRefused, stage, limit)
		}
		out.FengxianTimes += num
	}
	expansion, err := expandGift(catalog, row.GiftID, num, heroItems)
	if err != nil {
		return Result{}, err
	}
	return Result{State: out, Cost: Cost{LvbuCoin: row.SellPrice * num}, Grants: expansion.grants, HeroAwards: expansion.heroes, Reply: map[string]any{
		"awards":         expansion.awards,
		"fengxian_times": out.FengxianTimes,
	}}, nil
}

// ExchangeLvbuSP is MID 3117: buy the SP shop gift at the stage's price, with
// the stage's activity_lvbu_shop_lvbusp buy limit against lvbusp_times.
func ExchangeLvbuSP(state State, catalog Catalog, stage, num int64, heroItems map[int64]bool) (Result, error) {
	row, found := stageByID(catalog.LvbuSP, stage)
	if !found {
		return Result{}, fmt.Errorf("%w: SP stage %d", ErrInvalid, stage)
	}
	if num < 1 || num > SPItemStackCap {
		return Result{}, fmt.Errorf("%w: quantity %d", ErrInvalid, num)
	}
	if row.BuyLimit > 0 && state.LvbuSPTimes+num > row.BuyLimit {
		return Result{}, fmt.Errorf("%w: the SP stage %d allows %d", ErrRefused, stage, row.BuyLimit)
	}
	giftID, err := spGiftID(catalog)
	if err != nil {
		return Result{}, err
	}
	expansion, err := expandGift(catalog, giftID, num, heroItems)
	if err != nil {
		return Result{}, err
	}
	out := Clone(state)
	out.LvbuSPTimes += num
	return Result{State: out, Cost: Cost{LvbuCoin: row.Price * num}, Grants: expansion.grants, HeroAwards: expansion.heroes, Reply: map[string]any{
		"lvbusp_times": out.LvbuSPTimes,
		"awards":       expansion.awards,
	}}, nil
}

// FengxianStage is the client's stage selection for shop row 12: the highest
// activity_lvbu_shop_fengxian row whose star and awaken gates the Kratos hero
// meets; stage 4 additionally needs the stage-3 limit already bought
// (LvbuShopWindow.lua:21-50).
func FengxianStage(catalog Catalog, times, kratosStar, kratosTier int64) int64 {
	for index := len(catalog.Fengxian) - 1; index >= 0; index-- {
		row := catalog.Fengxian[index]
		if row.AwakenTimes > kratosTier || row.Star > kratosStar {
			continue
		}
		if row.ID == 4 {
			third, found := stageByID(catalog.Fengxian, 3)
			if !found || times < third.BuyLimit {
				continue
			}
		}
		return row.ID
	}
	return 0
}

// FengxianLimit is the buy_limit of one fengxian stage; -1 is unlimited and
// stage 0 (not unlocked) allows nothing.
func FengxianLimit(catalog Catalog, stage int64) int64 {
	row, found := stageByID(catalog.Fengxian, stage)
	if !found {
		return 0
	}
	return row.BuyLimit
}

// LvbuspStage is the client's SP stage selection: the highest
// activity_lvbu_shop_lvbusp row the Kratos hero meets (LvbuShopWindow.lua:226-239).
func LvbuspStage(catalog Catalog, kratosStar, kratosTier int64) int64 {
	for index := len(catalog.LvbuSP) - 1; index >= 0; index-- {
		row := catalog.LvbuSP[index]
		if row.AwakenTimes > kratosTier || row.Star > kratosStar {
			continue
		}
		return row.ID
	}
	return 0
}

// shopUnlock is one client hard-coded row gate (LvbuShopWindow.lua:63-85).
type shopUnlock struct {
	kratosStar        int64
	kratosAwakened    bool
	lvlingqiAwakened  bool
	lilyStar          int64
	memoirOwned       bool
	raisingChildOwned bool
}

var shopUnlocks = map[int64]shopUnlock{
	4:  {kratosStar: 5},
	5:  {kratosAwakened: true},
	8:  {kratosStar: 5},
	9:  {kratosStar: 3},
	10: {memoirOwned: true},
	11: {lvlingqiAwakened: true},
	14: {lilyStar: 5},
	15: {raisingChildOwned: true},
}

func (u shopUnlock) satisfied(facts ShopFacts) bool {
	if facts.KratosStar < u.kratosStar || facts.LilyStar < u.lilyStar {
		return false
	}
	if u.kratosAwakened && !facts.KratosAwakened {
		return false
	}
	if u.lvlingqiAwakened && !facts.LvlingqiAwakened {
		return false
	}
	if u.memoirOwned && !facts.MemoirOwned {
		return false
	}
	if u.raisingChildOwned && !facts.RaisingChildOwned {
		return false
	}
	return true
}

// giftExpansion is one gift row rendered into reply awards and grant lines; a
// hero line stays a HeroAward for the service to materialize.
type giftExpansion struct {
	awards []any
	grants []Grant
	heroes []HeroAward
}

func expandGift(catalog Catalog, giftID, multiplier int64, heroItems map[int64]bool) (giftExpansion, error) {
	if multiplier < 1 {
		return giftExpansion{}, fmt.Errorf("%w: gift %d multiplier", ErrInvalid, giftID)
	}
	gift, found := findGift(catalog, giftID)
	if !found {
		return giftExpansion{}, fmt.Errorf("%w: gift %d", ErrUnavailable, giftID)
	}
	out := giftExpansion{}
	for _, item := range gift.Items {
		amount := item.ItemNum * multiplier
		if heroItems[item.ItemID] {
			if amount != 1 {
				return giftExpansion{}, fmt.Errorf("%w: gift %d hero line %d", ErrUnavailable, giftID, item.ItemID)
			}
			out.awards = append(out.awards, heroPlaceholderRow(item.ItemID))
			out.heroes = append(out.heroes, HeroAward{TableID: item.ItemID, AwardIndex: len(out.awards) - 1})
			continue
		}
		out.awards = append(out.awards, itemAwardRow(item.ItemID, amount))
		out.grants = append(out.grants, Grant{ItemID: item.ItemID, Amount: amount})
	}
	return out, nil
}

func itemAwardRow(itemID, amount int64) map[string]any {
	return map[string]any{"table_id": itemID, "item_num": amount}
}

func heroPlaceholderRow(tableID int64) map[string]any {
	return map[string]any{"table_id": tableID, "item_num": int64(1), "is_partner": true}
}

// starAwardRow is the lucky-star slot award: the client's animation matches
// table_id -1 to the 59009000 slot and the award window paints the star icon
// from the lucky_star key (LvbuRaffleWindow.lua:435, AlertAwardWindow.lua:184).
func starAwardRow() map[string]any {
	return map[string]any{"table_id": int64(-1), "item_num": int64(1), "lucky_star": int64(1)}
}

func exchangeTimes(times []int64) []any {
	out := make([]any, len(times))
	for index, used := range times {
		out[index] = used
	}
	return out
}

func findSummon(catalog Catalog, summonType int64) (SummonRow, bool) {
	for _, row := range catalog.Summon {
		if row.Type == summonType {
			return row, true
		}
	}
	return SummonRow{}, false
}

func findGift(catalog Catalog, giftID int64) (Gift, bool) {
	for _, gift := range catalog.Gifts {
		if gift.ID == giftID {
			return gift, true
		}
	}
	return Gift{}, false
}

func stageByID(stages []Stage, id int64) (Stage, bool) {
	for _, row := range stages {
		if row.ID == id {
			return row, true
		}
	}
	return Stage{}, false
}

// spGiftID is the gift of the shop row that shows the SP item.
func spGiftID(catalog Catalog) (int64, error) {
	spItem, err := catalog.MiscInt("activity_lvbu_shop_lvbusp_item_id")
	if err != nil {
		return 0, ErrUnavailable
	}
	for _, row := range catalog.ShopItems {
		if row.ShowItem == spItem {
			return row.GiftID, nil
		}
	}
	return 0, ErrUnavailable
}

// rollDropbox rolls one dropbox.lua line by rate.
func rollDropbox(catalog Catalog, dropboxID int64, stream *cd.Stream) (DropboxRow, error) {
	rows, present := catalog.Dropboxes[strconv.FormatInt(dropboxID, 10)]
	if !present || len(rows) == 0 {
		return DropboxRow{}, fmt.Errorf("%w: dropbox %d", ErrUnavailable, dropboxID)
	}
	index, err := pickWeighted(stream, len(rows), func(index int) int64 { return rows[index].Rate })
	if err != nil {
		return DropboxRow{}, err
	}
	return rows[index], nil
}

func minInt64(left, right int64) int64 {
	if left < right {
		return left
	}
	return right
}
