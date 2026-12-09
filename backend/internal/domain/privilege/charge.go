package privilege

import (
	"errors"
	"strconv"
	"time"

	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/ids"
)

// I9_COMMERCE_CHARGE_V1: a tap is a PRIVATE_POLICY grant, no payment exists (D455).
const (
	TapPolicy = "I10_CHARGE_TAP_V1"
	TapClass  = "PLAYER_TAP_PRESERVATION"

	CardNone      = ""
	CardMonth     = "MONTH"
	CardPrivilege = "PRIVILEGE"

	TuningGrant    = "GRANT"
	TuningDisabled = "DISABLED"

	secondsPerDay = 86400
)

var ErrChargeRefused = errors.New("charge refused")

type ChargeProduct struct {
	ID      int64 `json:"id"`
	Diamond int64 `json:"diamond"`
	// VIPExp is the VIP progress the charge row carries when it is not its
	// diamond (charge_list.lua vip_exp, e.g. 1163's zero-diamond gift bags).
	VIPExp            int64  `json:"vip_exp,omitempty"`
	ExtraDiamond      int64  `json:"extra_diamond"`
	FirstExtraDiamond int64  `json:"first_extra_diamond"`
	Card              string `json:"card"`
	CardDays          int64  `json:"card_days"`
}

// VipAward is the gift of one VIP level (C11: vip.lua reward_item through gift.lua).
type VipAward struct {
	Level    int64   `json:"level"`
	GiftID   int64   `json:"gift_id"`
	Items    []int64 `json:"items"`
	ItemNums []int64 `json:"item_nums"`
	Crystal  int64   `json:"crystal"`
}

// GiftBagProduct is one VIP-window gift bag: a giftbag.lua page-2 row expanded
// through gift.lua. OneShot is is_buy_remove; RequireCharge is the bag that must
// already be bought (0 for none). Crystal and Mana are the gift's settleable
// scalars; VIPXP is gift.lua vip_exp.
type GiftBagProduct struct {
	ID            int64   `json:"id"`
	GiftID        int64   `json:"gift_id"`
	Crystal       int64   `json:"crystal"`
	Mana          int64   `json:"mana"`
	VIPXP         int64   `json:"vip_exp"`
	Items         []int64 `json:"items"`
	ItemNums      []int64 `json:"item_nums"`
	OneShot       bool    `json:"one_shot"`
	RequireCharge int64   `json:"require_charge"`
}

type ChargeCatalog struct {
	Policy            string          `json:"policy"`
	PrivilegeSkillMax int64           `json:"privilege_skill_max"`
	Products          []ChargeProduct `json:"products"`
	VipAwards         []VipAward      `json:"vip_awards"`
	// GiftBags is empty on revisions installed before I10 C4A, so its absence
	// stays valid and simply leaves the tap without gift bags.
	GiftBags []GiftBagProduct `json:"giftbags,omitempty"`
}

func (c ChargeCatalog) Validate() error {
	if c.Policy != TapPolicy || c.PrivilegeSkillMax < 0 || len(c.Products) == 0 || len(c.VipAwards) != 15 {
		return ErrUnavailable
	}
	seen := make(map[int64]struct{}, len(c.Products))
	bagSeen := make(map[int64]struct{}, len(c.GiftBags))
	for _, p := range c.Products {
		_, repeated := seen[p.ID]
		negative := p.Diamond < 0 || p.ExtraDiamond < 0 || p.FirstExtraDiamond < 0 || p.CardDays < 0
		cardMismatch := (p.Card == CardNone) != (p.CardDays == 0)
		unknownCard := p.Card != CardNone && p.Card != CardMonth && p.Card != CardPrivilege
		if p.ID <= 0 || repeated || negative || cardMismatch || unknownCard {
			return ErrUnavailable
		}
		seen[p.ID] = struct{}{}
	}
	for _, bag := range c.GiftBags {
		_, clash := seen[bag.ID]
		_, repeated := bagSeen[bag.ID]
		vectorMismatch := len(bag.Items) != len(bag.ItemNums)
		for i := 0; i < len(bag.Items) && !vectorMismatch; i++ {
			vectorMismatch = bag.Items[i] <= 0 || bag.ItemNums[i] <= 0
		}
		negative := bag.Crystal < 0 || bag.Mana < 0 || bag.VIPXP < 0
		if bag.ID <= 0 || bag.GiftID <= 0 || clash || repeated || negative || vectorMismatch {
			return ErrUnavailable
		}
		bagSeen[bag.ID] = struct{}{}
	}
	for _, bag := range c.GiftBags {
		if bag.RequireCharge < 0 || (bag.RequireCharge > 0 && bag.RequireCharge == bag.ID) {
			return ErrUnavailable
		}
		if bag.RequireCharge > 0 {
			if _, known := bagSeen[bag.RequireCharge]; !known {
				return ErrUnavailable
			}
		}
	}
	for index, award := range c.VipAwards {
		itemsValid := len(award.Items) == len(award.ItemNums) && len(award.Items) > 0
		if itemsValid {
			for i, item := range award.Items {
				if item <= 0 || award.ItemNums[i] <= 0 {
					itemsValid = false
					break
				}
			}
		}
		if award.Level != int64(index+1) || award.GiftID <= 0 || award.Crystal < 0 || !itemsValid {
			return ErrUnavailable
		}
	}
	return nil
}

func (c ChargeCatalog) Product(id int64) (ChargeProduct, bool) {
	for _, p := range c.Products {
		if p.ID == id {
			return p, true
		}
	}
	return ChargeProduct{}, false
}

func (c ChargeCatalog) GiftBag(id int64) (GiftBagProduct, bool) {
	for _, bag := range c.GiftBags {
		if bag.ID == id {
			return bag, true
		}
	}
	return GiftBagProduct{}, false
}

// ChargeOverride replaces the source values of one product. A nil field keeps
// the source value; off withdraws the product from the shop and the tap (D476).
type ChargeOverride struct {
	Crystal  *int64 `json:"crystal,omitempty"`
	VIPXP    *int64 `json:"vip_xp,omitempty"`
	CardDays *int64 `json:"card_days,omitempty"`
	Off      bool   `json:"off,omitempty"`
}

func (t ChargeTuning) ProductOff(id int64) bool {
	return t.Products[strconv.FormatInt(id, 10)].Off
}

// ChargeTuning is the operator overlay; an invalid one leaves the source policy (I11 writes it).
type ChargeTuning struct {
	Version  int64                     `json:"version"`
	Mode     string                    `json:"mode"`
	Products map[string]ChargeOverride `json:"products"`
	// PrivilegeSkillMax replaces the source monthly-privilege skill-point cap;
	// nil keeps the source value.
	PrivilegeSkillMax *int64 `json:"privilege_skill_max,omitempty"`
	// VipSkillCap replaces the source skill cap of one VIP level; an absent
	// level keeps the source row.
	VipSkillCap map[string]int64 `json:"vip_skill_cap,omitempty"`
}

func (t ChargeTuning) Validate() error {
	if t.Version < 1 || (t.Mode != TuningGrant && t.Mode != TuningDisabled) {
		return ErrUnavailable
	}
	if t.PrivilegeSkillMax != nil && *t.PrivilegeSkillMax < 0 {
		return ErrUnavailable
	}
	for rawLevel, value := range t.VipSkillCap {
		level, err := strconv.ParseInt(rawLevel, 10, 64)
		if err != nil || level < 0 || level > 15 || value < 0 {
			return ErrUnavailable
		}
	}
	for _, o := range t.Products {
		for _, v := range []*int64{o.Crystal, o.VIPXP, o.CardDays} {
			if v != nil && *v < 0 {
				return ErrUnavailable
			}
		}
	}
	return nil
}

// PrivilegeSkillMaxValue applies the overlay's cap to the source value when the
// overlay is valid and carries one.
func (t ChargeTuning) PrivilegeSkillMaxValue(source int64) int64 {
	if t.Validate() != nil || t.PrivilegeSkillMax == nil {
		return source
	}
	return *t.PrivilegeSkillMax
}

// TunedCatalog applies the overlay's per-VIP skill caps. An invalid overlay, or
// one the source catalog cannot represent, keeps the source catalog in force.
func (t ChargeTuning) TunedCatalog(source Catalog) Catalog {
	if t.Validate() != nil || len(t.VipSkillCap) == 0 || source.Validate() != nil {
		return source
	}
	tuned := source
	tuned.Rows = append([]Threshold(nil), source.Rows...)
	for rawLevel, value := range t.VipSkillCap {
		level, _ := strconv.ParseInt(rawLevel, 10, 64)
		tuned.Rows[level].SkillCap = value
	}
	if tuned.Validate() != nil {
		return source
	}
	return tuned
}

type ChargeGrant struct {
	Crystal  int64
	VIPXP    int64
	Card     string
	CardDays int64
}

// DecideGrant applies C5: the first-buy bonus only on a product's first purchase; VIP adds diamond alone (D456).
func DecideGrant(p ChargeProduct, priorCount int64, t ChargeTuning, tuned bool) (ChargeGrant, error) {
	out := ChargeGrant{Crystal: p.Diamond + p.ExtraDiamond, VIPXP: p.Diamond, Card: p.Card, CardDays: p.CardDays}
	if priorCount == 0 {
		out.Crystal += p.FirstExtraDiamond
	}
	if tuned && t.Validate() == nil {
		if t.Mode == TuningDisabled || t.ProductOff(p.ID) {
			return ChargeGrant{}, ErrChargeRefused
		}
		out = out.tuned(t.Products[strconv.FormatInt(p.ID, 10)])
	}
	if out.Crystal == 0 && (out.Card == CardNone || out.CardDays == 0) {
		return ChargeGrant{}, ErrChargeRefused
	}
	return out, nil
}

// GiftBagGrant is one gift bag's reward after the one-shot, require_charge and
// D476 terms are applied.
type GiftBagGrant struct {
	Crystal  int64
	VIPXP    int64
	Mana     int64
	Items    []int64
	ItemNums []int64
}

// DecideGiftBagGrant refuses a bag already bought (one-shot), a bag whose
// require_charge predecessor is still unbought, and a bag withdrawn by the D476
// overlay; the overlay can also reprice crystal and VIP xp.
func DecideGiftBagGrant(p GiftBagProduct, priorCount, requiredCount int64, t ChargeTuning, tuned bool) (GiftBagGrant, error) {
	if p.OneShot && priorCount > 0 {
		return GiftBagGrant{}, ErrChargeRefused
	}
	if p.RequireCharge > 0 && requiredCount <= 0 {
		return GiftBagGrant{}, ErrChargeRefused
	}
	out := GiftBagGrant{Crystal: p.Crystal, VIPXP: p.VIPXP, Mana: p.Mana, Items: p.Items, ItemNums: p.ItemNums}
	if tuned && t.Validate() == nil {
		if t.Mode == TuningDisabled || t.ProductOff(p.ID) {
			return GiftBagGrant{}, ErrChargeRefused
		}
		override := t.Products[strconv.FormatInt(p.ID, 10)]
		if override.Crystal != nil {
			out.Crystal = *override.Crystal
		}
		if override.VIPXP != nil {
			out.VIPXP = *override.VIPXP
		}
	}
	if out.Crystal == 0 && out.Mana == 0 && len(out.Items) == 0 {
		return GiftBagGrant{}, ErrChargeRefused
	}
	return out, nil
}

func (g ChargeGrant) tuned(o ChargeOverride) ChargeGrant {
	if o.Crystal != nil {
		g.Crystal = *o.Crystal
	}
	if o.VIPXP != nil {
		g.VIPXP = *o.VIPXP
	}
	if o.CardDays != nil {
		g.CardDays = *o.CardDays
	}
	return g
}

// Cards holds epoch seconds; 0 means never held and expiry needs no write.
type Cards struct {
	MonthCardStart   int64 `json:"month_card_start"`
	MonthCardEnd     int64 `json:"month_card_end"`
	PrivilegeCardEnd int64 `json:"privilege_card_end"`
}

// Purchase is the stock 354 row; times are epoch seconds.
type Purchase struct {
	ChargeID    int64 `json:"charge_id"`
	ChargeCount int64 `json:"charge_count"`
	LastBuyTime int64 `json:"last_buy_time"`
}

// GiftBag is the stock 354 giftbags[] row. EndTime -1 suppresses the stock
// countdown (GiftViewWindow.lua:277-279); availability is server-authoritative.
type GiftBag struct {
	ChargeID    int64 `json:"charge_id"`
	ChargeCount int64 `json:"charge_count"`
	LastBuyTime int64 `json:"last_buy_time"`
	EndTime     int64 `json:"end_time"`
}

// PlayerCharge is the bounded other-player read of C16.
type PlayerCharge struct {
	PlayerID identity.PlayerID `json:"player_id"`
	Charge   int64             `json:"charge"`
	VIPLevel int64             `json:"vip_level"`
}

// Extended applies D463: a held card adds days.
func (c Cards) Extended(card string, days, now int64) Cards {
	switch card {
	case CardMonth:
		if c.MonthCardEnd <= now {
			c.MonthCardStart = now
		}
		c.MonthCardEnd = max(now, c.MonthCardEnd) + days*secondsPerDay
	case CardPrivilege:
		c.PrivilegeCardEnd = max(now, c.PrivilegeCardEnd) + days*secondsPerDay
	}
	return c
}

func (c Cards) PrivilegeActive(now int64) bool { return c.PrivilegeCardEnd > now }

// LeftDays rounds up: the client shows a card with any time left.
func LeftDays(end, now int64) int64 {
	if end <= now {
		return 0
	}
	return (end - now + secondsPerDay - 1) / secondsPerDay
}

// ChargeEvent is one row of the paid-recharge ledger (I11A_EVENT_RECHARGE_V1
// section 1): the base product diamonds of one settled tap. Gift, mail, quest,
// operator and redeem diamonds never reach it.
type ChargeEvent struct {
	EventID            ids.UUID
	PlayerID           identity.PlayerID
	LogicalServerID    identity.LogicalServerID
	ChargeID           int64
	QualifyingDiamonds int64
	At                 time.Time
	OperationID        ids.UUID
}

func (e ChargeEvent) Validate() error {
	if e.EventID.IsZero() || e.OperationID.IsZero() || !e.PlayerID.Valid() || !e.LogicalServerID.Valid() {
		return ErrUnavailable
	}
	if e.ChargeID <= 0 || e.QualifyingDiamonds <= 0 || e.At.IsZero() {
		return ErrUnavailable
	}
	return nil
}
