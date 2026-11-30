package zhuge

import (
	"fmt"
	"math"
	"strconv"

	cd "gxb.local/backend/v2/internal/domain/combat"
)

// SweepDraws is the zr §3 U5 default: ten bundle rolls per sweep. The
// catalogue's zhuge_forest_sweep_base_num is the same value and is what the
// transition reads; the constant names the fixed shape the tests pin.
const SweepDraws int64 = 10

// heroPlaceholder is the reply row the service replaces after the Character
// owner materializes the hero or its duplicate conversion.
func heroPlaceholder(tableID int64) map[string]any {
	return map[string]any{"table_id": tableID, "item_num": int64(1), "is_partner": true, "to_stone": false}
}

func itemAwardRow(itemID, amount int64) map[string]any {
	return map[string]any{"table_id": itemID, "item_num": amount, "is_partner": false, "to_stone": false}
}

// purchaseCount reads one per-player 2199 purchase counter.
func purchaseCount(state State, id int64) int64 {
	if id < 1 || id > ShopItemRows {
		return 0
	}
	index := int(id - 1)
	if index >= len(state.Purchases) {
		return 0
	}
	return state.Purchases[index]
}

func addPurchase(state *State, id int64) {
	if id < 1 || id > ShopItemRows {
		return
	}
	for len(state.Purchases) < ShopItemRows {
		state.Purchases = append(state.Purchases, 0)
	}
	state.Purchases[id-1]++
}

// starGift selects the sweep drop pool by The K.'s star: the client hints the
// star-3/4/5 boosted pools (ZhugForestSweepWindow.lua:115-126) and misc names
// them zhuge_forest_sweep_gift1..3 (misc.lua:7810-7828).
func starGift(catalog Catalog, star int64) (int64, error) {
	key := "zhuge_forest_sweep_gift"
	switch {
	case star >= 5:
		key = "zhuge_forest_sweep_gift3"
	case star == 4:
		key = "zhuge_forest_sweep_gift2"
	case star == 3:
		key = "zhuge_forest_sweep_gift1"
	}
	giftID, err := catalog.MiscInt(key)
	if err != nil || giftID <= 0 {
		return 0, ErrUnavailable
	}
	return giftID, nil
}

// Sweep answers 2178: ten draws from the star-selected forest pool, paid from
// sweep_energy. discount applies U13's ten-stamina reduction when the player
// owns 50001736 or 10001200; the client compares the discounted skin cost with
// the true least cost (ZhugForestSweepWindow.lua:99-102).
func Sweep(state State, catalog Catalog, theKStar int64, discount bool, heroes map[int64]HeroLine, now int64, stream *cd.Stream) (Result, error) {
	if stream == nil {
		return Result{}, ErrUnavailable
	}
	if state.Base.IsPassed != 1 {
		return Result{}, fmt.Errorf("%w: the forest is not passed", ErrRefused)
	}
	draws, err := catalog.MiscInt("zhuge_forest_sweep_base_num")
	if err != nil || draws <= 0 {
		return Result{}, ErrUnavailable
	}
	giftID, err := starGift(catalog, theKStar)
	if err != nil {
		return Result{}, err
	}
	gift, present := catalog.Gift(giftID)
	if !present || gift.Drops == 0 {
		return Result{}, ErrUnavailable
	}
	rows, present := catalog.Dropbox(gift.Drops)
	if !present {
		return Result{}, ErrUnavailable
	}
	total := int64(0)
	for _, row := range rows {
		total += row.Rate
	}
	if total <= 0 {
		return Result{}, ErrUnavailable
	}
	least := state.Base.LeastUseCost
	if least <= 0 {
		return Result{}, fmt.Errorf("%w: no least forest cost", ErrRefused)
	}
	cost := least
	if discount {
		cost = least - 10
		if cost < 0 {
			cost = 0
		}
	}
	if state.Base.SweepEnergy < cost {
		return Result{}, fmt.Errorf("%w: sweep energy", ErrRefused)
	}
	out := Clone(state)
	out.Base.SweepEnergy -= cost
	out.Base.SkinLeastUseCost = cost
	result := Result{State: out, Grants: []Grant{}}
	bundles := make([]any, 0, draws)
	for draw := int64(0); draw < draws; draw++ {
		roll := int64(stream.Uniform(uint64(total)))
		chosen := rows[len(rows)-1]
		for _, row := range rows {
			if roll < row.Rate {
				chosen = row
				break
			}
			roll -= row.Rate
		}
		if _, isHero := heroes[chosen.ItemID]; isHero {
			return Result{}, fmt.Errorf("%w: sweep pool %d carries a hero", ErrUnavailable, gift.Drops)
		}
		award := itemAwardRow(chosen.ItemID, chosen.ItemNum)
		bundles = append(bundles, []any{[]any{award}})
		result.Grants = append(result.Grants, Grant{ItemID: chosen.ItemID, Amount: chosen.ItemNum})
		appendLog(&result.State, chosen.ItemID, chosen.ItemNum, now)
	}
	result.Reply = map[string]any{"base_info": BaseObject(result.State), "result_awards": bundles}
	return result, nil
}

// CompleteTask answers 2186: the client fought the selected notebook task
// locally; a win pays that note's cube and either way the selection is spent.
func CompleteTask(state State, catalog Catalog, isWin bool, heroes map[int64]HeroLine, now int64) (Result, error) {
	selected := state.Note.CurSelect
	if selected == 0 {
		return Result{}, fmt.Errorf("%w: no notebook task selected", ErrRefused)
	}
	if selected != state.Note.BlackTask && selected != state.Note.WhiteTask {
		return Result{}, fmt.Errorf("%w: task %d is not the daily selection", ErrRefused, selected)
	}
	note, present := catalog.Note(selected)
	if !present || len(note.GiftIDs) == 0 {
		return Result{}, fmt.Errorf("%w: note %d", ErrUnavailable, selected)
	}
	out := Clone(state)
	out.Note.CurSelect = 0
	result := Result{State: out}
	if isWin {
		// Every note row carries the white and black gift pair, and no client
		// reader settles which one a type pays. This keeps L1's default:
		// type 1 (black) pays 90001663, type 2 (white) pays 90001662.
		giftIndex := 0
		if note.Type == 1 && len(note.GiftIDs) > 1 {
			giftIndex = 1
		}
		expansion, err := expandGift(catalog, note.GiftIDs[giftIndex], 1, heroes)
		if err != nil {
			return Result{}, err
		}
		result.Grants = expansion.grants
		result.HeroAwards = expansion.heroes
		for _, row := range expansion.awards {
			appendAwardLog(&result.State, row, now)
		}
		result.Reply = map[string]any{"note_info": NoteObject(out.Note), "awards": expansion.awards}
		return result, nil
	}
	result.Reply = map[string]any{"note_info": NoteObject(out.Note), "awards": []any{}}
	return result, nil
}

// SummonBox answers 2188: summon_index 1 is one draw, 2 is ten. Each draw picks
// the super pool with rate_step/10000, then a weighted row (ZR R12-R14, U6).
func SummonBox(state State, catalog Catalog, summonType, summonIndex, kongMingStar int64, heroes map[int64]HeroLine, now int64, stream *cd.Stream) (Result, error) {
	if stream == nil {
		return Result{}, ErrUnavailable
	}
	summon, present := catalog.Summon(summonType)
	if !present {
		return Result{}, fmt.Errorf("%w: summon type %d", ErrRefused, summonType)
	}
	if summonIndex < 1 || summonIndex > int64(len(summon.SummonNums)) {
		return Result{}, fmt.Errorf("%w: summon index %d", ErrInvalid, summonIndex)
	}
	if summonType == 32 && kongMingStar < 3 {
		return Result{}, fmt.Errorf("%w: the white-II box needs a three-star KongMing", ErrRefused)
	}
	draws := summon.SummonNums[summonIndex-1]
	if draws <= 0 || summon.SummonItem <= 0 {
		return Result{}, ErrUnavailable
	}
	out := Clone(state)
	result := Result{State: out, Cost: Cost{Items: []GiftItem{{ItemID: summon.SummonItem, ItemNum: draws}}}}
	awards := make([]any, 0, draws)
	for draw := int64(0); draw < draws; draw++ {
		pool := summon.NormalPool
		if summon.RateStep > 0 && int64(stream.Uniform(10000)) < summon.RateStep {
			pool = summon.SuperPool
		}
		rows, present := catalog.Dropbox(pool)
		if !present {
			return Result{}, fmt.Errorf("%w: pool %d", ErrUnavailable, pool)
		}
		total := int64(0)
		for _, row := range rows {
			total += row.Rate
		}
		if total <= 0 {
			return Result{}, ErrUnavailable
		}
		roll := int64(stream.Uniform(uint64(total)))
		chosen := rows[len(rows)-1]
		for _, row := range rows {
			if roll < row.Rate {
				chosen = row
				break
			}
			roll -= row.Rate
		}
		if hero, isHero := heroes[chosen.ItemID]; isHero {
			count := int64(1)
			if hero.Card {
				count = chosen.ItemNum
			}
			awards = append(awards, heroPlaceholder(hero.TableID))
			result.HeroAwards = append(result.HeroAwards, HeroAward{TableID: hero.TableID, Count: count, AwardIndex: len(awards) - 1})
			continue
		}
		awards = append(awards, itemAwardRow(chosen.ItemID, chosen.ItemNum))
		result.Grants = append(result.Grants, Grant{ItemID: chosen.ItemID, Amount: chosen.ItemNum})
		appendLog(&result.State, chosen.ItemID, chosen.ItemNum, now)
	}
	result.Reply = map[string]any{"awards": awards}
	return result, nil
}

// FightBoss answers 2193: one local fight's damage, clamped to the per-hit cap
// and the remaining boss HP. A free try is spent first, then one azure shard.
func FightBoss(state State, catalog Catalog, damage int64, heroes map[int64]HeroLine, now int64) (Result, error) {
	if damage <= 0 {
		return Result{}, fmt.Errorf("%w: damage %d", ErrInvalid, damage)
	}
	if state.Boss.IsPassed == 1 {
		return Result{}, fmt.Errorf("%w: the boss is already passed", ErrRefused)
	}
	maxDamage, err := catalog.MiscInt("zhuge_teleport_max_damage")
	if err != nil || maxDamage <= 0 {
		return Result{}, ErrUnavailable
	}
	shard, err := catalog.MiscInt("zhuge_teleport_item")
	if err != nil || shard <= 0 {
		return Result{}, ErrUnavailable
	}
	remaining := state.Boss.TotalHP - state.Boss.CurDamage
	if remaining <= 0 {
		return Result{}, fmt.Errorf("%w: no boss HP left", ErrRefused)
	}
	if damage > maxDamage {
		damage = maxDamage
	}
	if damage > remaining {
		damage = remaining
	}
	out := Clone(state)
	result := Result{State: out}
	if out.Boss.FreeTimes > 0 {
		out.Boss.FreeTimes--
	} else {
		result.Cost.Items = append(result.Cost.Items, GiftItem{ItemID: shard, ItemNum: 1})
	}
	out.Boss.CurDamage += damage
	awards := []any{}
	if out.Boss.CurDamage >= out.Boss.TotalHP {
		out.Boss.IsPassed = 1
		giftID, err := catalog.MiscInt("zhuge_teleport_gift")
		if err != nil || giftID <= 0 {
			return Result{}, ErrUnavailable
		}
		expansion, err := expandGift(catalog, giftID, 1, heroes)
		if err != nil {
			return Result{}, err
		}
		result.Grants = expansion.grants
		result.HeroAwards = expansion.heroes
		for _, row := range expansion.awards {
			appendAwardLog(&out, row, now)
		}
		awards = expansion.awards
	}
	result.State = out
	result.Reply = map[string]any{"boss_info": BossObject(out), "awards": awards}
	return result, nil
}

// ExchangeBook answers 2199: one azure-shard exchange row, gated by its
// condition and buy_limit.
func ExchangeBook(state State, catalog Catalog, id int64, facts ShopFacts, heroes map[int64]HeroLine, now int64) (Result, error) {
	row, present := catalog.ShopItem(id)
	if !present {
		return Result{}, fmt.Errorf("%w: exchange row %d", ErrRefused, id)
	}
	if !conditionMet(row.Condition, facts) {
		return Result{}, fmt.Errorf("%w: exchange row %d is locked", ErrRefused, id)
	}
	if row.BuyLimit > 0 && purchaseCount(state, id) >= row.BuyLimit {
		return Result{}, fmt.Errorf("%w: exchange row %d is sold out", ErrRefused, id)
	}
	shard, err := catalog.MiscInt("zhuge_teleport_item")
	if err != nil || shard <= 0 {
		return Result{}, ErrUnavailable
	}
	expansion, err := expandGift(catalog, row.GiftID, 1, heroes)
	if err != nil {
		return Result{}, err
	}
	out := Clone(state)
	addPurchase(&out, id)
	for _, award := range expansion.awards {
		appendAwardLog(&out, award, now)
	}
	return Result{State: out, Cost: Cost{Items: []GiftItem{{ItemID: shard, ItemNum: row.Price}}}, Grants: expansion.grants, HeroAwards: expansion.heroes, Reply: map[string]any{"base_info": BaseObject(out), "awards": expansion.awards}}, nil
}

func conditionMet(condition int64, facts ShopFacts) bool {
	switch condition {
	case 0:
		return true
	case 1:
		hero, owned := facts.Heroes[10001144]
		return owned && hero.Star >= 3
	case 2:
		_, owned := facts.Heroes[10001242]
		return owned
	case 3:
		hero, owned := facts.Heroes[10001200]
		return owned && hero.Star >= 3
	case 4:
		hero, owned := facts.Heroes[10001200]
		return owned && hero.Awakened
	case 5:
		hero, owned := facts.Heroes[10001144]
		return owned && hero.Star >= 5
	case 6:
		return facts.Items[230001006] > 0
	case 7:
		return facts.Items[230001009] > 0
	}
	return false
}

// BuyShopItem answers 2191: one forest-shop item for crystal, capped by the
// player's shop bag.
func BuyShopItem(state State, catalog Catalog, itemID, now int64) (Result, error) {
	row, present := catalog.ShopRow(itemID)
	if !present {
		return Result{}, fmt.Errorf("%w: shop item %d", ErrRefused, itemID)
	}
	bagMax, err := catalog.MiscInt("zhuge_forest_bag_max_num")
	if err != nil || bagMax <= 0 {
		return Result{}, ErrUnavailable
	}
	capacity := state.Base.ExtraShopNum + bagMax
	if state.Base.CurShopNum >= capacity {
		return Result{}, fmt.Errorf("%w: the shop bag is full", ErrRefused)
	}
	out := Clone(state)
	out.Base.CurShopNum++
	appendLog(&out, itemID, 1, now)
	return Result{State: out, Cost: Cost{Crystal: row.Cost}, Grants: []Grant{{ItemID: itemID, Amount: 1}}, Reply: BaseObject(out)}, nil
}

// UseItem answers 2192: consume one forest-shop item on one roster member and
// apply the row's effect types (U16).
func UseItem(state State, catalog Catalog, itemID, partnerID, owned int64) (Result, error) {
	if owned <= 0 {
		return Result{}, fmt.Errorf("%w: item %d is not owned", ErrRefused, itemID)
	}
	row, present := catalog.ShopRow(itemID)
	if !present {
		return Result{}, fmt.Errorf("%w: shop item %d", ErrRefused, itemID)
	}
	position, found := memberByInit(state.Members, partnerID)
	if !found {
		return Result{}, fmt.Errorf("%w: member %d", ErrRefused, partnerID)
	}
	out := Clone(state)
	member := &out.Members[position]
	if hasEffect(row.Types, 3) {
		if member.Health != 2 {
			return Result{}, fmt.Errorf("%w: member %d is not dead", ErrRefused, partnerID)
		}
	} else if hasEffect(row.Types, 4) {
		if member.Health == 2 || member.TableID != member.InitID {
			return Result{}, fmt.Errorf("%w: member %d cannot awaken", ErrRefused, partnerID)
		}
	} else if member.Health == 2 {
		return Result{}, fmt.Errorf("%w: member %d is dead", ErrRefused, partnerID)
	}
	for index, effectType := range row.Types {
		if index >= len(row.Values) {
			return Result{}, ErrUnavailable
		}
		value, err := strconv.ParseFloat(row.Values[index], 64)
		if err != nil {
			return Result{}, ErrUnavailable
		}
		switch effectType {
		case 1:
			delta := int64(math.Round(value * float64(member.MaxHP)))
			member.HP += delta
			if member.HP < 0 {
				member.HP = 0
			}
			if member.HP > member.MaxHP {
				member.HP = member.MaxHP
			}
			if member.HP == 0 {
				member.Health = 2
			}
		case 2:
			delta := int64(math.Round(value * 1000))
			member.MP += delta
			if member.MP < 0 {
				member.MP = 0
			}
			if member.MP > 1000 {
				member.MP = 1000
			}
		case 3:
			member.Health = 1
			member.HP = member.MaxHP
		case 4:
			partner, ok := catalog.PartnerByID(member.InitID)
			if !ok || partner.AwakenID <= 0 {
				return Result{}, fmt.Errorf("%w: member %d has no awakened form", ErrRefused, partnerID)
			}
			member.TableID = partner.AwakenID
		default:
			return Result{}, fmt.Errorf("%w: effect %d", ErrUnavailable, effectType)
		}
	}
	if out.Base.CurShopNum > 0 {
		out.Base.CurShopNum--
	}
	return Result{State: out, Cost: Cost{Items: []GiftItem{{ItemID: itemID, ItemNum: 1}}}, Reply: map[string]any{"member_infos": Details(out)["member_infos"]}}, nil
}

func hasEffect(types []int64, wanted int64) bool {
	for _, effect := range types {
		if effect == wanted {
			return true
		}
	}
	return false
}

// giftExpansion is one gift row rendered into reply rows, grant lines and hero
// awards the service materializes.
type giftExpansion struct {
	awards []any
	grants []Grant
	heroes []HeroAward
}

func expandGift(catalog Catalog, giftID, multiplier int64, heroes map[int64]HeroLine) (giftExpansion, error) {
	if multiplier < 1 {
		return giftExpansion{}, fmt.Errorf("%w: gift %d multiplier", ErrInvalid, giftID)
	}
	gift, present := catalog.Gift(giftID)
	if !present {
		return giftExpansion{}, fmt.Errorf("%w: gift %d", ErrUnavailable, giftID)
	}
	out := giftExpansion{}
	for _, item := range gift.Items {
		if item.ItemID <= 0 || item.ItemNum <= 0 {
			continue
		}
		amount := item.ItemNum * multiplier
		if hero, isHero := heroes[item.ItemID]; isHero {
			count := int64(1)
			if hero.Card {
				count = amount
			}
			out.awards = append(out.awards, heroPlaceholder(hero.TableID))
			out.heroes = append(out.heroes, HeroAward{TableID: hero.TableID, Count: count, AwardIndex: len(out.awards) - 1})
			continue
		}
		out.awards = append(out.awards, itemAwardRow(item.ItemID, amount))
		out.grants = append(out.grants, Grant{ItemID: item.ItemID, Amount: amount})
	}
	return out, nil
}

func appendAwardLog(state *State, raw any, now int64) {
	award, ok := raw.(map[string]any)
	if !ok {
		return
	}
	itemID, _ := award["table_id"].(int64)
	itemNum, _ := award["item_num"].(int64)
	if isPartner, _ := award["is_partner"].(bool); isPartner {
		return
	}
	appendLog(state, itemID, itemNum, now)
}
