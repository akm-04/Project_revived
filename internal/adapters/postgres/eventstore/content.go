package eventstore

import (
	"context"
	"errors"

	"gxb.local/backend/v2/internal/adapters/postgres/contentstore"
	"gxb.local/backend/v2/internal/adapters/postgres/kernelstore"
	"gxb.local/backend/v2/internal/domain/economy"
	"gxb.local/backend/v2/internal/domain/events"
	"gxb.local/backend/v2/internal/domain/grant"
	itemsenergy "gxb.local/backend/v2/internal/domain/itemsenergy"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// ContentGifts expands gift ids through the content owner's daily-buy read.
// That catalogue carries every stock item row and the gift rows the offline
// generator exports for shipped event definitions (EA-4, EA-11). A gift row
// with random, summon, equip or non-currency scalar contents is reported as
// not expandable rather than silently losing part of the award.
type ContentGifts struct{}

// GiftTx reads one gift row from the active content revision.
func (ContentGifts) GiftTx(ctx context.Context, query tx.Queryer, giftID int64) ([]events.RewardLine, bool, error) {
	if query == nil || giftID <= 0 {
		return nil, false, errInvalid
	}
	revision, err := (contentstore.Store{}).ActiveRevision(ctx, query)
	if err != nil {
		return nil, false, err
	}
	return (ContentGifts{}).GiftTxAtRevision(ctx, query, revision, giftID)
}

// GiftTxAtRevision reads one gift row from the caller's pinned content
// revision and never falls back to the active one (X3).
func (ContentGifts) GiftTxAtRevision(ctx context.Context, query tx.Queryer, revision string, giftID int64) ([]events.RewardLine, bool, error) {
	if query == nil || revision == "" || giftID <= 0 {
		return nil, false, errInvalid
	}
	catalog, err := (contentstore.Store{}).DailyBuyInputsTx(ctx, query, revision)
	if err != nil {
		return nil, false, err
	}
	gift, found := catalog.Gifts[giftID]
	if !found {
		return nil, false, nil
	}
	return expandGift(gift, catalog)
}

// GiftLinesTxAtRevision expands a gift row whose random drop groups are rolled
// from the caller's operation-derived stream. An exact operation replay is
// served from the stored claim snapshot, so a retry never rolls again.
func (ContentGifts) GiftLinesTxAtRevision(ctx context.Context, query tx.Queryer, revision string, giftID int64, stream itemsenergy.UniformSource) ([]events.RewardLine, bool, error) {
	if query == nil || revision == "" || giftID <= 0 || stream == nil {
		return nil, false, errInvalid
	}
	catalog, err := (contentstore.Store{}).DailyBuyInputsTx(ctx, query, revision)
	if err != nil {
		return nil, false, err
	}
	gift, found := catalog.Gifts[giftID]
	if !found {
		return nil, false, nil
	}
	return expandGiftRolling(gift, catalog, stream)
}

// PurchaseGiftTxAtRevision expands one paid purchase gift whose vip_exp is the
// same crystal amount its charge product carries once. The recall packs'
// client shows the gift's crystal as the pack's diamonds and the tap grants
// VIP xp from the product, so the row is accepted only when vip_exp equals
// crystal and vip_exp is positive; the caller strips the crystal line back
// into the product's Diamond and must not grant it twice.
func (ContentGifts) PurchaseGiftTxAtRevision(ctx context.Context, query tx.Queryer, revision string, giftID int64) ([]events.RewardLine, bool, error) {
	if query == nil || revision == "" || giftID <= 0 {
		return nil, false, errInvalid
	}
	catalog, err := (contentstore.Store{}).DailyBuyInputsTx(ctx, query, revision)
	if err != nil {
		return nil, false, err
	}
	gift, found := catalog.Gifts[giftID]
	if !found {
		return nil, false, nil
	}
	if gift.VipExp <= 0 || gift.VipExp != gift.Crystal {
		return nil, false, nil
	}
	gift.VipExp = 0
	return expandGift(gift, catalog)
}

// expandGift turns one deterministic gift row into reward lines. A gift with
// a random drop group is not deterministically expandable and stays refused.
func expandGift(gift itemsenergy.Gift, catalog itemsenergy.Catalog) ([]events.RewardLine, bool, error) {
	return expandGiftRolling(gift, catalog, nil)
}

// expandGiftRolling turns one gift row into reward lines, drawing each drop
// group from the stream. Hero items (client item type -1) become hero lines;
// every other item is a stack item, and mana/crystal are the only gift scalars
// the claim path grants today.
func expandGiftRolling(gift itemsenergy.Gift, catalog itemsenergy.Catalog, stream itemsenergy.UniformSource) ([]events.RewardLine, bool, error) {
	if gift.SkinFragment != 0 {
		return nil, false, nil
	}
	return expandGiftWithSkinFragment(gift, catalog, stream, false)
}

// SkinFragmentGiftLinesTxAtRevision expands a star gift that also carries a
// skin_fragment scalar. The shared expander refuses that scalar because the
// event claim path cannot settle it as a stack or currency line; this narrower
// read returns the remaining deterministic lines and the fragment amount so the
// caller can credit its own scalar owner. 99002166 is the only stock row used
// this way.
func (ContentGifts) SkinFragmentGiftLinesTxAtRevision(ctx context.Context, query tx.Queryer, revision string, giftID int64) ([]events.RewardLine, int64, bool, error) {
	if query == nil || revision == "" || giftID <= 0 {
		return nil, 0, false, errInvalid
	}
	catalog, err := (contentstore.Store{}).DailyBuyInputsTx(ctx, query, revision)
	if err != nil {
		return nil, 0, false, err
	}
	gift, found := catalog.Gifts[giftID]
	if !found {
		return nil, 0, false, nil
	}
	lines, found, err := expandGiftWithSkinFragment(gift, catalog, nil, true)
	return lines, gift.SkinFragment, found, err
}

func expandGiftWithSkinFragment(gift itemsenergy.Gift, catalog itemsenergy.Catalog, stream itemsenergy.UniformSource, allowSkinFragment bool) ([]events.RewardLine, bool, error) {
	if gift.SummonID != 0 || (gift.Equip != "" && gift.Equip != "0") || len(gift.Items) != len(gift.ItemNums) {
		return nil, false, nil
	}
	if len(gift.Drops) != 0 && stream == nil {
		return nil, false, nil
	}
	if !currencyOnlyGift(gift, allowSkinFragment) {
		return nil, false, nil
	}
	lines := make([]events.RewardLine, 0, len(gift.Items)+2)
	for index, itemID := range gift.Items {
		// Client gift rows use item id 0 with amount 0 as the empty slot of a
		// scalar-only gift (for example 90010008's 50000 crystal).
		if itemID == 0 {
			continue
		}
		amount := gift.ItemNums[index]
		if amount <= 0 {
			return nil, false, nil
		}
		item, known := catalog.Items[itemID]
		if !known {
			return nil, false, nil
		}
		if item.Type == -1 {
			if amount != 1 {
				return nil, false, nil
			}
			lines = append(lines, events.RewardLine{Kind: events.RewardKindHero, ItemID: itemID, Amount: 1})
			continue
		}
		// A fixed horcrux row (type 24) is a generated Spirit entity this claim
		// path cannot settle as a stack grant; refuse the whole gift.
		if item.Type == 24 {
			return nil, false, nil
		}
		lines = append(lines, events.RewardLine{Kind: events.RewardKindItem, ItemID: itemID, Amount: amount})
	}
	if gift.Mana > 0 {
		lines = append(lines, events.RewardLine{Kind: events.RewardKindCurrency, ResourceKey: "mana", Amount: gift.Mana})
	}
	if gift.Crystal > 0 {
		lines = append(lines, events.RewardLine{Kind: events.RewardKindCurrency, ResourceKey: "crystal", Amount: gift.Crystal})
	}
	for _, dropboxID := range gift.Drops {
		group, known := catalog.Dropbox(dropboxID)
		if !known || stream == nil {
			return nil, false, nil
		}
		roll, err := catalog.DrawDrop(group, stream)
		if err != nil {
			return nil, false, nil
		}
		reward, err := catalog.DropReward(roll)
		// A horcrux row is a generated entity this claim path cannot settle;
		// refuse the whole gift instead of dropping it half-granted.
		if err != nil || reward.PlayerExp != 0 || len(reward.Temporals) != 0 || len(reward.Spirits) != 0 {
			return nil, false, nil
		}
		for _, heroID := range reward.Heroes {
			lines = append(lines, events.RewardLine{Kind: events.RewardKindHero, ItemID: heroID, Amount: 1})
		}
		for _, stack := range reward.Stacks {
			lines = append(lines, events.RewardLine{Kind: events.RewardKindItem, ItemID: stack.ItemID, Amount: stack.Amount})
		}
		for _, scalar := range reward.Scalars {
			lines = append(lines, events.RewardLine{Kind: events.RewardKindCurrency, ResourceKey: scalar.ResourceKey, Amount: scalar.Amount})
		}
	}
	return lines, len(lines) > 0, nil
}

// currencyOnlyGift reports that the row carries no gift scalar the claim path
// cannot grant. Mana and crystal become currency lines above.
func currencyOnlyGift(gift itemsenergy.Gift, allowSkinFragment bool) bool {
	return gift.Energy == 0 && gift.VipExp == 0 && gift.ArenaCoin == 0 &&
		gift.MarchCoin == 0 && gift.LuckyCoin == 0 && gift.FriendshipCoin == 0 &&
		(allowSkinFragment || gift.SkinFragment == 0) && gift.Exp == 0 && gift.Badge == 0 && gift.Soul == 0 &&
		gift.Vip == 0 && gift.ExBadge == 0 && gift.TutorCoin == 0 && gift.SkinCoin == 0 &&
		gift.SpiritEnergy == 0
}

// ContentCatalogue checks a reward line against the active content: stack items
// and currencies resolve as resources, hero lines must be acquisition items the
// character owner can grant (I11A_OPERATOR_COMMANDS_V1 ruling 9).
type ContentCatalogue struct{}

// CheckRewardsTx refuses a line set the active content revision does not carry.
func (c ContentCatalogue) CheckRewardsTx(ctx context.Context, query tx.Queryer, lines []events.RewardLine) error {
	if query == nil {
		return errInvalid
	}
	revision, err := (contentstore.Store{}).ActiveRevision(ctx, query)
	if err != nil {
		return err
	}
	return c.CheckRewardsTxAtRevision(ctx, query, revision, lines)
}

// CheckRewardsTxAtRevision refuses a line set the caller's exact pinned content
// revision does not carry (I11A_EVENTS_EXTENSION_RUNTIME_V1 exact-pin rule).
func (ContentCatalogue) CheckRewardsTxAtRevision(ctx context.Context, query tx.Queryer, revision string, lines []events.RewardLine) error {
	if query == nil || revision == "" {
		return errInvalid
	}
	store := contentstore.Store{}
	for _, line := range lines {
		if line.Kind == events.RewardKindHero {
			if _, err := store.HeroNormalSummonTx(ctx, query, revision, line.ItemID); err != nil {
				if errors.Is(err, kernelstore.ErrNoRows) {
					return economy.ErrUnknownResource
				}
				return err
			}
			continue
		}
		contentLine, err := grantLine(line)
		if err != nil {
			return err
		}
		if _, err := store.ResolveResourceTx(ctx, query, revision, contentLine); err != nil {
			return err
		}
	}
	return nil
}

func grantLine(line events.RewardLine) (grant.Line, error) {
	switch line.Kind {
	case events.RewardKindItem:
		return grant.Line{Kind: grant.StackItem, ItemID: line.ItemID, Amount: line.Amount}, nil
	case events.RewardKindCurrency:
		return grant.Line{Kind: grant.ScalarCurrency, ResourceKey: line.ResourceKey, Amount: line.Amount}, nil
	default:
		return grant.Line{}, errInvalid
	}
}
