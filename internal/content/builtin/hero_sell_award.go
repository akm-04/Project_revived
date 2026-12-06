package builtin

import "errors"

// HeroSellAwardCatalog is the I10_HERO_SELL_AWARD_V1 compiled reverse index of
// the stock hero-sell choice packs: item.lua's gifts column joined to gift.lua.
// A gift may name more than one owning pack in the stock table; the command
// debits the first candidate pack the player actually owns.
type HeroSellAwardCatalog struct {
	SchemaVersion   int                         `json:"schema_version"`
	PolicyID        string                      `json:"policy_id"`
	Source          string                      `json:"source"`
	SourceRowCounts HeroSellAwardSourceRowCount `json:"source_row_counts"`
	Gifts           []HeroSellAwardGift         `json:"gifts"`
}

type HeroSellAwardSourceRowCount struct {
	OwnerItems          int `json:"owner_items"`
	GiftLinks           int `json:"gift_links"`
	ResolvedGifts       int `json:"resolved_gifts"`
	MissingGiftRows     int `json:"missing_gift_rows"`
	UnusableGifts       int `json:"unusable_gifts"`
	DuplicateGiftOwners int `json:"duplicate_gift_owners"`
}

type HeroSellAwardGift struct {
	GiftID         int64   `json:"gift_id"`
	Owners         []int64 `json:"owners"`
	Items          []int64 `json:"items"`
	ItemNums       []int64 `json:"item_nums"`
	Crystal        int64   `json:"crystal"`
	Mana           int64   `json:"mana"`
	ArenaCoin      int64   `json:"arena_coin"`
	MarchCoin      int64   `json:"march_coin"`
	FriendshipCoin int64   `json:"friendship_coin"`
	Energy         int64   `json:"energy"`
	SpiritEnergy   int64   `json:"spirit_energy"`
	Exp            int64   `json:"exp"`
}

func (c HeroSellAwardCatalog) Validate() error {
	if c.SchemaVersion != SchemaVersion || c.PolicyID != "HERO_SELL_AWARD_I10" || c.Source != "data/tables/item.lua+data/tables/gift.lua" {
		return errors.New("builtin content: invalid hero-sell award catalogue identity")
	}
	if len(c.Gifts) == 0 || len(c.Gifts) != c.SourceRowCounts.ResolvedGifts {
		return errors.New("builtin content: invalid hero-sell award catalogue rows")
	}
	last := int64(0)
	for _, gift := range c.Gifts {
		if gift.GiftID <= last || len(gift.Owners) == 0 || len(gift.Items) == 0 || len(gift.Items) != len(gift.ItemNums) {
			return errors.New("builtin content: invalid hero-sell award gift row")
		}
		last = gift.GiftID
		previousOwner := int64(0)
		for _, owner := range gift.Owners {
			if owner <= previousOwner {
				return errors.New("builtin content: hero-sell award owners are not strictly ordered")
			}
			previousOwner = owner
		}
		for _, amount := range gift.ItemNums {
			if amount <= 0 {
				return errors.New("builtin content: hero-sell award item count is not positive")
			}
		}
		if gift.Crystal < 0 || gift.Mana < 0 || gift.ArenaCoin < 0 || gift.MarchCoin < 0 || gift.FriendshipCoin < 0 || gift.Energy < 0 || gift.SpiritEnergy < 0 || gift.Exp < 0 {
			return errors.New("builtin content: hero-sell award scalar is negative")
		}
	}
	return nil
}
