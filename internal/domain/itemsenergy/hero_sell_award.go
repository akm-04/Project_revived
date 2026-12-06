package itemsenergy

import (
	"fmt"
	"strconv"
)

// HeroSellAward is one compiled MID 1051 choice gift: the owning pack item
// candidates and the deterministic stack lines the gift row grants. Owners come
// from item.lua's gifts column and can name more than one stock pack.
type HeroSellAward struct {
	GiftID         int64
	Owners         []int64
	Items          []int64
	ItemNums       []int64
	Crystal        int64
	Mana           int64
	ArenaCoin      int64
	MarchCoin      int64
	FriendshipCoin int64
	Energy         int64
	SpiritEnergy   int64
	Exp            int64
}

// HeroSellGiftRule is the D476 eligibility overlay of one gift. Off withdraws
// the gift; MinVIP and MinLevel are optional gates (0 means ungated).
type HeroSellGiftRule struct {
	Off      bool
	MinVIP   int64
	MinLevel int64
}

// HeroSellAwardCatalog is the pinned reverse index of one content revision.
type HeroSellAwardCatalog struct {
	Revision string
	Gifts    map[int64]HeroSellAward
	Rules    map[int64]HeroSellGiftRule
}

func (c HeroSellAwardCatalog) Validate() error {
	if len(c.Revision) != 64 || len(c.Gifts) == 0 {
		return fmt.Errorf("%w: incomplete hero-sell award catalogue", ErrUnavailable)
	}
	for giftID, award := range c.Gifts {
		if giftID <= 0 || award.GiftID != giftID || len(award.Owners) == 0 || len(award.Items) == 0 || len(award.Items) != len(award.ItemNums) {
			return fmt.Errorf("%w: invalid hero-sell award gift %d", ErrUnavailable, giftID)
		}
		for _, owner := range award.Owners {
			if owner <= 0 {
				return fmt.Errorf("%w: invalid hero-sell award owner %d", ErrUnavailable, giftID)
			}
		}
		for _, amount := range award.ItemNums {
			if amount <= 0 {
				return fmt.Errorf("%w: invalid hero-sell award amount %d", ErrUnavailable, giftID)
			}
		}
	}
	return nil
}

// Resolve returns the pinned entry for a requested gift.
func (c HeroSellAwardCatalog) Resolve(giftID int64) (HeroSellAward, error) {
	award, ok := c.Gifts[giftID]
	if !ok || award.GiftID != giftID {
		return HeroSellAward{}, fmt.Errorf("%w: unknown hero-sell award gift %d", ErrRefused, giftID)
	}
	return award, nil
}

// Rule reports the operator rule pinned for a gift, if any.
func (c HeroSellAwardCatalog) Rule(giftID int64) (HeroSellGiftRule, bool) {
	rule, ok := c.Rules[giftID]
	return rule, ok
}

// Eligible applies the D476 overlay to an already resolved gift.
func (c HeroSellAwardCatalog) Eligible(giftID, vipLevel, playerLevel int64) error {
	if _, ok := c.Gifts[giftID]; !ok {
		return fmt.Errorf("%w: unknown hero-sell award gift %d", ErrRefused, giftID)
	}
	rule, ok := c.Rules[giftID]
	if !ok {
		return nil
	}
	if rule.Off || vipLevel < rule.MinVIP || playerLevel < rule.MinLevel {
		return fmt.Errorf("%w: hero-sell award gift %d is not eligible", ErrRefused, giftID)
	}
	return nil
}

// ValidateGift proves the pinned entry still matches the gift row of the same
// content revision, so the two compiled views cannot drift apart silently.
func (c HeroSellAwardCatalog) ValidateGift(gift Gift) error {
	award, ok := c.Gifts[gift.ID]
	if !ok {
		return fmt.Errorf("%w: hero-sell award gift %d is not pinned", ErrRefused, gift.ID)
	}
	if !sameIDs(award.Items, gift.Items) || !sameIDs(award.ItemNums, gift.ItemNums) ||
		award.Crystal != gift.Crystal || award.Mana != gift.Mana || award.ArenaCoin != gift.ArenaCoin ||
		award.MarchCoin != gift.MarchCoin || award.FriendshipCoin != gift.FriendshipCoin ||
		award.Energy != gift.Energy || award.SpiritEnergy != gift.SpiritEnergy || award.Exp != gift.Exp {
		return fmt.Errorf("%w: hero-sell award gift %d differs from its content row", ErrUnavailable, gift.ID)
	}
	return nil
}

// Tune applies the validated operator overlay. Any invalid entry rejects the
// whole overlay and the source rules stay in force.
func (c HeroSellAwardCatalog) Tune(t Tuning) (HeroSellAwardCatalog, error) {
	if len(t.HeroSellGifts) == 0 {
		return c, nil
	}
	out := c
	out.Rules = make(map[int64]HeroSellGiftRule, len(c.Rules)+len(t.HeroSellGifts))
	for giftID, rule := range c.Rules {
		out.Rules[giftID] = rule
	}
	for raw, rule := range t.HeroSellGifts {
		giftID, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || giftID <= 0 || rule.MinVIP < 0 || rule.MinLevel < 0 {
			return c, errTuning
		}
		if _, ok := c.Gifts[giftID]; !ok {
			return c, errTuning
		}
		out.Rules[giftID] = HeroSellGiftRule{Off: rule.Off, MinVIP: rule.MinVIP, MinLevel: rule.MinLevel}
	}
	return out, nil
}

func sameIDs(left, right []int64) bool {
	if len(left) != len(right) {
		return false
	}
	for index := range left {
		if left[index] != right[index] {
			return false
		}
	}
	return true
}
