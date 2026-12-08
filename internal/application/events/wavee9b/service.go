// Package wavee9b applies Wave E9B's five activities on the shared event
// foundation: 1135 Find Gambler Doll (activity_zhanghe_doll_shop exchange),
// 1139 Multi-Skin Discount (charge-point skin shop), 1212 Mystery Gift
// (24-hour award-less claim), 1230 Charge Skin Rerun (charge threshold) and
// 1087 EN SX Hero Exchange (contract-stone exchange). Every mutation runs
// through the shared MutationRunner and the shared claim ledger; no activity
// keeps a state table of its own, so the wave adds no migration.
package wavee9b

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"gxb.local/backend/v2/internal/application/characterasset"
	appevents "gxb.local/backend/v2/internal/application/events"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/domain/character"
	"gxb.local/backend/v2/internal/domain/economy"
	"gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/wavee9b"
	"gxb.local/backend/v2/internal/domain/grant"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/domain/summon"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

const exchangeCounter = "exchange_stone_num"

// Claims reads the shared claim ledger rows of one occurrence.
type Claims interface {
	ClaimsForPlayerTx(context.Context, tx.Queryer, int64, int64, int) ([]appevents.Claim, error)
}

// Gifts expands one gift row of the caller-pinned content revision.
type Gifts interface {
	GiftTxAtRevision(context.Context, tx.Queryer, string, int64) ([]events.RewardLine, bool, error)
}

// Heroes resolves the pinned content's hero contract stone. The summon
// catalogue carries the client hero:stoneID(partner_id) mapping.
type Heroes interface {
	SummonCatalogTx(context.Context, tx.Queryer, string) (summon.Catalog, error)
}

// Roster reads the player's owned heroes so 1087 can prove the source hero is
// owned at the client's five-star minimum (Activity1087.lua:139,
// ActivityExchangeHeroWindow.lua:264-294).
type Roster interface {
	ListHeroesTx(context.Context, tx.Queryer, identity.PlayerID) ([]character.Hero, error)
}

// Rewards validates reward lines against the caller's exact content revision.
type Rewards interface {
	CheckRewardsTxAtRevision(context.Context, tx.Queryer, string, []events.RewardLine) error
}

// Stacks reads the player's canonical item stacks: 1139 refuses a skin item the
// player already holds in the backpack.
type Stacks interface {
	ListStacksTx(context.Context, tx.Queryer, identity.PlayerID) ([]economy.StackState, error)
}

// Skins reads the Hero skin entitlements: 1139 refuses a skin the player has
// already activated.
type Skins interface {
	ListHeroSkinEntitlementsTx(context.Context, tx.Queryer, identity.PlayerID, int64) ([]character.HeroSkinEntitlement, error)
}

// Appearance resolves one skin item's model and partner from the caller's exact
// content revision.
type Appearance interface {
	AppearanceSkinItemTx(context.Context, tx.Queryer, string, int64) (characterasset.AppearanceSkinItemDefinition, bool, error)
}

// Costs debits a material cost inside the caller's transaction. It is the
// fallback for a purchase whose reward is a new hero entity (no fungible
// restoration line the material-exchange union can settle).
type Costs interface {
	DebitMaterialCostTx(context.Context, tx.Tx, identity.PlayerID, appi5.MaterialCost, operation.Context) (appi5.MaterialDebitResult, error)
}

// Child is one Wave E9B activity: MID 229 details, the pinned catalogue gate
// and the MID 231 claim all read the same rule table.
type Child struct {
	ActivityID int64
	Claims     Claims
	Gifts      Gifts
	Charges    appevents.ChargeReads
	Heroes     Heroes
	Roster     Roster
	Rewards    Rewards
	Costs      Costs
	Stacks     Stacks
	Skins      Skins
	Appearance Appearance
	// Entitlements reserves the shared claim rows and settles free or priced
	// rewards through ChoiceGrant.
	Entitlements appevents.Entitlements
}

func (c *Child) detailsReady() bool {
	if c == nil || c.Claims == nil {
		return false
	}
	switch c.ActivityID {
	case d.ZhangheDollActivityID, d.MysteryGiftActivityID, d.HeroExchangeActivityID:
		return true
	case d.MultiskinActivityID, d.ChargeSkinActivityID:
		return c.Charges != nil
	default:
		return false
	}
}

func (c *Child) claimReady() bool {
	if c == nil || !c.detailsReady() ||
		c.Entitlements.Claims == nil || c.Entitlements.Grant.Grants == nil || c.Entitlements.Grant.Exchange == nil {
		return false
	}
	switch c.ActivityID {
	case d.HeroExchangeActivityID:
		return c.Roster != nil
	case d.MultiskinActivityID:
		return c.Stacks != nil && c.Skins != nil && c.Appearance != nil
	default:
		return true
	}
}

// DetailsTx builds the MID 229 details object from indexed reads only. It
// never writes and never advances shared state.
func (c *Child) DetailsTx(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, at time.Time) (map[string]any, error) {
	if !c.detailsReady() || q == nil || !playerID.Valid() || occurrence.ID <= 0 || at.IsZero() || occurrence.ActivityID != c.ActivityID {
		return nil, appevents.ErrUnavailable
	}
	claims, err := c.Claims.ClaimsForPlayerTx(ctx, q, int64(playerID), occurrence.ID, appevents.MaxClaimsLimit)
	if err != nil {
		return nil, err
	}
	switch c.ActivityID {
	case d.ZhangheDollActivityID:
		return d.DollDetails(d.ShopCounts(recordsOf(claims))), nil
	case d.MultiskinActivityID:
		earned, err := c.windowCharge(ctx, q, playerID, occurrence, at)
		if err != nil {
			return nil, err
		}
		spent, err := d.SpentPoints(recordsOf(claims))
		if err != nil {
			return nil, err
		}
		return d.MultiskinDetails(d.PointBalance(earned, spent)), nil
	case d.MysteryGiftActivityID:
		return d.MysteryDetails(occurrence.StartsAt, hasClaim(claims, 1)), nil
	case d.ChargeSkinActivityID:
		charge, err := c.windowCharge(ctx, q, playerID, occurrence, at)
		if err != nil {
			return nil, err
		}
		return d.ChargeSkinDetails(charge, hasClaim(claims, 1)), nil
	case d.HeroExchangeActivityID:
		return d.ExchangeDetails(), nil
	default:
		return nil, appevents.ErrUnavailable
	}
}

// ExactDetailsTx pins the details projection to the occurrence's exact
// definition revision. The caller already resolved and checked that revision
// through ExactDefinitionTx; this seam only refuses an unpinned record.
func (c *Child) ExactDetailsTx(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, definition appevents.DefinitionRecord, at time.Time) (map[string]any, error) {
	if definition.ContentRevision == "" {
		return nil, appevents.ErrCatalogueMissing
	}
	return c.DetailsTx(ctx, q, playerID, occurrence, at)
}

// CheckCatalogueTx is the pinned-catalogue gate: every gift, stack item and
// hero the activity can grant or spend must resolve from the caller's exact
// content revision, never from the active revision.
func (c *Child) CheckCatalogueTx(ctx context.Context, q tx.Queryer, activityID int64, revision string) error {
	if c == nil || q == nil || activityID != c.ActivityID || revision == "" {
		return appevents.ErrCatalogueMissing
	}
	switch activityID {
	case d.ZhangheDollActivityID:
		return c.checkDollCatalogue(ctx, q, revision)
	case d.MultiskinActivityID:
		return c.checkMultiskinCatalogue(ctx, q, revision)
	case d.MysteryGiftActivityID:
		return c.checkGiftCatalogue(ctx, q, revision, d.MysteryGiftID)
	case d.ChargeSkinActivityID:
		return c.checkGiftCatalogue(ctx, q, revision, d.ChargeSkinGiftID)
	case d.HeroExchangeActivityID:
		return c.checkExchangeCatalogue(ctx, q, revision)
	default:
		return appevents.ErrCatalogueMissing
	}
}

func (c *Child) checkDollCatalogue(ctx context.Context, q tx.Queryer, revision string) error {
	if c.Rewards == nil {
		return appevents.ErrUnavailable
	}
	lines := make([]events.RewardLine, 0, d.ShopRowCount+1)
	for _, row := range d.ShopRows() {
		lines = append(lines, shopLine(row, 1))
	}
	lines = append(lines, events.RewardLine{Kind: events.RewardKindItem, ItemID: d.DollItemID, Amount: 1})
	return c.checkRewards(ctx, q, revision, lines)
}

func (c *Child) checkMultiskinCatalogue(ctx context.Context, q tx.Queryer, revision string) error {
	if c.Gifts == nil || c.Rewards == nil {
		return appevents.ErrUnavailable
	}
	for _, giftID := range d.GiftIDs() {
		lines, found, err := c.Gifts.GiftTxAtRevision(ctx, q, revision, giftID)
		if err != nil {
			return err
		}
		if !found || len(lines) == 0 {
			return appevents.ErrCatalogueMissing
		}
	}
	return c.checkRewards(ctx, q, revision, []events.RewardLine{
		{Kind: events.RewardKindItem, ItemID: d.NormalDiscountItemID, Amount: 1},
		{Kind: events.RewardKindItem, ItemID: d.SuperDiscountItemID, Amount: 1},
	})
}

func (c *Child) checkExchangeCatalogue(ctx context.Context, q tx.Queryer, revision string) error {
	if c.Heroes == nil || c.Rewards == nil {
		return appevents.ErrUnavailable
	}
	catalog, err := c.Heroes.SummonCatalogTx(ctx, q, revision)
	if err != nil {
		if errors.Is(err, summon.ErrUnavailable) {
			return appevents.ErrCatalogueMissing
		}
		return err
	}
	lines := make([]events.RewardLine, 0, len(d.ExchangeHeroes()))
	for _, heroID := range d.ExchangeHeroes() {
		hero, found := catalog.Hero(heroID)
		if !found || hero.StoneItemID <= 0 {
			return appevents.ErrCatalogueMissing
		}
		lines = append(lines, events.RewardLine{Kind: events.RewardKindItem, ItemID: hero.StoneItemID, Amount: 1})
	}
	return c.checkRewards(ctx, q, revision, lines)
}

func (c *Child) checkGiftCatalogue(ctx context.Context, q tx.Queryer, revision string, giftID int64) error {
	if c.Gifts == nil {
		return appevents.ErrUnavailable
	}
	lines, found, err := c.Gifts.GiftTxAtRevision(ctx, q, revision, giftID)
	if err != nil {
		return err
	}
	if !found || len(lines) == 0 {
		return appevents.ErrCatalogueMissing
	}
	return nil
}

func (c *Child) checkRewards(ctx context.Context, q tx.Queryer, revision string, lines []events.RewardLine) error {
	if c.Rewards == nil {
		return appevents.ErrUnavailable
	}
	if err := c.Rewards.CheckRewardsTxAtRevision(ctx, q, revision, lines); err != nil {
		if errors.Is(err, economy.ErrUnknownResource) || errors.Is(err, appevents.ErrCatalogueMissing) {
			return appevents.ErrCatalogueMissing
		}
		return err
	}
	return nil
}

// ClaimRewardTx serves every MID 231 shape of the wave. The shared runner
// answered an exact receipt replay before this body runs, so a post-end replay
// never reaches the running check below.
func (c *Child) ClaimRewardTx(ctx context.Context, scope appevents.MutationScope, request appevents.RewardRequest) (appevents.ClaimResult, error) {
	if !c.claimReady() || request.ActivityID != c.ActivityID || scope.Tx == nil || scope.Occurrence.ID <= 0 {
		return appevents.ClaimResult{}, appevents.ErrUnavailable
	}
	switch c.ActivityID {
	case d.ZhangheDollActivityID:
		return c.claimDoll(ctx, scope, request)
	case d.MultiskinActivityID:
		return c.claimMultiskin(ctx, scope, request)
	case d.MysteryGiftActivityID:
		return c.claimMystery(ctx, scope, request)
	case d.ChargeSkinActivityID:
		return c.claimChargeSkin(ctx, scope, request)
	case d.HeroExchangeActivityID:
		return c.claimExchange(ctx, scope, request)
	default:
		return appevents.ClaimResult{}, appevents.ErrUnavailable
	}
}

// claimDoll buys one shop row quantity. The client sends award_id = row index
// and sub_award_id = gift_num (ZhangheDollDetailWindow.lua:232).
func (c *Child) claimDoll(ctx context.Context, scope appevents.MutationScope, request appevents.RewardRequest) (appevents.ClaimResult, error) {
	if !request.HasAward || request.Choice < 1 || len(request.ChoiceIDs) != 0 {
		return appevents.ClaimResult{}, appevents.ErrClaimMalformed
	}
	row, found := d.ShopRowOf(request.AwardID)
	if !found {
		return appevents.ClaimResult{}, appevents.ErrClaimMalformed
	}
	at := scope.TimedOperation.DecisionAt()
	if at.IsZero() || !scope.Occurrence.Active(at) {
		return appevents.ClaimResult{}, refused("the activity is not running")
	}
	claims, err := c.Claims.ClaimsForPlayerTx(ctx, scope.Tx, int64(scope.Actor.PlayerID), scope.Occurrence.ID, appevents.MaxClaimsLimit)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	records := recordsOf(claims)
	counts := d.ShopCounts(records)
	quantity := int64(request.Choice)
	if err := d.ValidateBuy(row, quantity, counts[row.ID-1]); err != nil {
		return appevents.ClaimResult{}, refused(err.Error())
	}
	period := d.BuyPeriod(quantity, purchaseToken(scope))
	receipt := purchaseReceipt(scope.Occurrence.ID, int64(scope.Actor.PlayerID), row.ID, period)
	_, inserted, err := c.Entitlements.Claims.InsertClaimTx(ctx, scope.Tx, appevents.Claim{
		PlayerID: int64(scope.Actor.PlayerID), OccurrenceID: scope.Occurrence.ID, Tier: row.ID, Period: period,
		Choice: 1, ClaimedAt: at.UTC(), GrantReceipt: receipt,
	})
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	if !inserted {
		return appevents.ClaimResult{}, refused("that shop row was already settled")
	}
	lines := []events.RewardLine{shopLine(row, quantity)}
	cost := appi5.MaterialCost{Stacks: []appi5.StackMaterialCost{{ItemID: d.DollItemID, Amount: row.DollCost * quantity}}}
	awards, err := c.settleResolvedPurchase(ctx, scope, lines, cost, receipt)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	refreshed, err := c.Claims.ClaimsForPlayerTx(ctx, scope.Tx, int64(scope.Actor.PlayerID), scope.Occurrence.ID, appevents.MaxClaimsLimit)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	return appevents.ClaimResult{Awards: awards, BaseInfo: d.DollDetails(d.ShopCounts(recordsOf(refreshed)))}, nil
}

// claimMultiskin buys one skin with the charge-point balance and one optional
// coupon. The client sends award_id = sell_id and sub_award_id = discount_id
// (Activity1139.lua:390-396, MultiskinBuyWindow.lua:156-158).
func (c *Child) claimMultiskin(ctx context.Context, scope appevents.MutationScope, request appevents.RewardRequest) (appevents.ClaimResult, error) {
	if !request.HasAward || len(request.ChoiceIDs) != 0 {
		return appevents.ClaimResult{}, appevents.ErrClaimMalformed
	}
	row, found := d.SellRowOf(request.AwardID)
	if !found {
		return appevents.ClaimResult{}, appevents.ErrClaimMalformed
	}
	choice, valid := d.DiscountChoice(int64(request.Choice))
	if !valid {
		return appevents.ClaimResult{}, appevents.ErrClaimMalformed
	}
	price := d.Price(row, choice)
	cost := appi5.MaterialCost{}
	if item := d.DiscountItem(choice); item != 0 {
		cost.Stacks = []appi5.StackMaterialCost{{ItemID: item, Amount: 1}}
	}
	result, err := c.Entitlements.ClaimPurchaseTx(ctx, scope,
		appevents.Entitlement{RowID: row.ID, Period: appevents.PermanentPeriod(), Choice: choice},
		cost,
		func(ctx context.Context, read appevents.RewardReadScope) ([]events.RewardLine, error) {
			if !read.Occurrence.Active(read.DecisionAt) {
				return nil, refused("the activity is not running")
			}
			if err := c.checkSkinOwnership(ctx, read.Query, read.Actor.PlayerID, read.ContentRevision, row, read.DecisionAt); err != nil {
				return nil, err
			}
			claims, err := c.Claims.ClaimsForPlayerTx(ctx, read.Query, int64(read.Actor.PlayerID), read.Occurrence.ID, appevents.MaxClaimsLimit)
			if err != nil {
				return nil, err
			}
			spent, err := d.SpentPointsExcept(recordsOf(claims), row.ID)
			if err != nil {
				return nil, err
			}
			earned, err := c.windowCharge(ctx, read.Query, read.Actor.PlayerID, read.Occurrence, read.DecisionAt)
			if err != nil {
				return nil, err
			}
			if d.PointBalance(earned, spent) < price {
				return nil, refused("the charge point balance is not enough")
			}
			return c.giftLines(ctx, read, row.GiftID)
		})
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	point, err := c.pointBalance(ctx, scope)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	return appevents.ClaimResult{Awards: result.Awards, BaseInfo: d.MultiskinBaseInfo(point)}, nil
}

// claimMystery serves 1212's award-less request. The window calls
// getActivityReward(1212, nil) and claims only after the 24-hour countdown
// (Activity1212.lua:38-48,61).
func (c *Child) claimMystery(ctx context.Context, scope appevents.MutationScope, request appevents.RewardRequest) (appevents.ClaimResult, error) {
	if request.HasAward || request.Choice != 0 || len(request.ChoiceIDs) != 0 {
		return appevents.ClaimResult{}, appevents.ErrClaimMalformed
	}
	result, err := c.Entitlements.ClaimTx(ctx, scope,
		appevents.Entitlement{RowID: 1, Period: appevents.PermanentPeriod(), Choice: 1},
		func(ctx context.Context, read appevents.RewardReadScope) ([]events.RewardLine, error) {
			if !read.Occurrence.Active(read.DecisionAt) {
				return nil, refused("the activity is not running")
			}
			if !d.MysteryClaimable(read.Occurrence.StartsAt, read.DecisionAt) {
				return nil, refused("the mystery gift is still being prepared")
			}
			return c.giftLines(ctx, read, d.MysteryGiftID)
		})
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	return appevents.ClaimResult{Awards: result.Awards}, nil
}

// claimChargeSkin serves 1230's award_id 1 once the occurrence's qualifying
// charge reaches activity_skin_charge2:price(1) (Activity1230.lua:236-243).
func (c *Child) claimChargeSkin(ctx context.Context, scope appevents.MutationScope, request appevents.RewardRequest) (appevents.ClaimResult, error) {
	if !request.HasAward || request.AwardID != 1 || request.Choice != 0 || len(request.ChoiceIDs) != 0 {
		return appevents.ClaimResult{}, appevents.ErrClaimMalformed
	}
	at := scope.TimedOperation.DecisionAt()
	if at.IsZero() || !scope.Occurrence.Active(at) {
		return appevents.ClaimResult{}, refused("the activity is not running")
	}
	result, err := c.Entitlements.ClaimTx(ctx, scope,
		appevents.Entitlement{RowID: 1, Period: appevents.PermanentPeriod(), Choice: 1},
		func(ctx context.Context, read appevents.RewardReadScope) ([]events.RewardLine, error) {
			charge, err := c.windowCharge(ctx, read.Query, read.Actor.PlayerID, read.Occurrence, read.DecisionAt)
			if err != nil {
				return nil, err
			}
			if charge < d.ChargeSkinThreshold {
				return nil, refused("the recharge threshold is not met")
			}
			return c.giftLines(ctx, read, d.ChargeSkinGiftID)
		})
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	charge, err := c.windowCharge(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence, at)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	return appevents.ClaimResult{Awards: result.Awards, BaseInfo: d.ChargeSkinDetails(charge, true)}, nil
}

// claimExchange serves 1087: debits award_id's contract stone and grants
// choice_ids source stones at the 2:1 rate to sub_award_id
// (ActivityExchangeHeroWindow.lua:257-272).
func (c *Child) claimExchange(ctx context.Context, scope appevents.MutationScope, request appevents.RewardRequest) (appevents.ClaimResult, error) {
	if !request.HasAward || request.Choice <= 0 || len(request.ChoiceIDs) != 1 {
		return appevents.ClaimResult{}, appevents.ErrClaimMalformed
	}
	sourceStones := request.ChoiceIDs[0]
	targetStones, err := d.ValidateExchange(request.AwardID, int64(request.Choice), sourceStones)
	if err != nil {
		return appevents.ClaimResult{}, refused(err.Error())
	}
	at := scope.TimedOperation.DecisionAt()
	if at.IsZero() || !scope.Occurrence.Active(at) {
		return appevents.ClaimResult{}, refused("the activity is not running")
	}
	if err := c.checkExchangeSource(ctx, scope.Tx, scope.Actor.PlayerID, request.AwardID); err != nil {
		return appevents.ClaimResult{}, err
	}
	sourceStone, err := c.contractStone(ctx, scope.Tx, scope.ContentRevision, request.AwardID)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	targetStone, err := c.contractStone(ctx, scope.Tx, scope.ContentRevision, int64(request.Choice))
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	lines := []events.RewardLine{{Kind: events.RewardKindItem, ItemID: targetStone, Amount: targetStones}}
	cost := appi5.MaterialCost{Stacks: []appi5.StackMaterialCost{{ItemID: sourceStone, Amount: sourceStones}}}
	receipt := exchangeReceipt(scope, int64(scope.Actor.PlayerID))
	awards, err := c.Entitlements.Grant.SettlePurchaseTx(ctx, scope.Tx, scope.Actor, scope.GrantOperation, &scope.Occurrence,
		lines, cost, scope.ContentRevision, receipt, false)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	return appevents.ClaimResult{Awards: awards, Counters: map[string]int64{exchangeCounter: targetStones}}, nil
}

// settleResolvedPurchase settles a priced reward whose lines may contain a new
// hero entity. ChoiceGrant.SettlePurchaseTx requires a fungible restoration
// line; a fresh hero has none, so that case debits after the hero roster lock
// (rank 400 -> 700/722). A fungible line keeps the i5 union that closes debit
// and grant locks before either writes.
func (c *Child) settleResolvedPurchase(ctx context.Context, scope appevents.MutationScope, lines []events.RewardLine, cost appi5.MaterialCost, receipt string) ([]map[string]any, error) {
	exchange := c.Entitlements.Grant.Exchange
	if exchange == nil {
		return nil, appevents.ErrUnavailable
	}
	awards, fungible, err := c.Entitlements.Grant.ResolveLinesTx(ctx, scope.Tx, scope.Actor, scope.GrantOperation, lines, scope.ContentRevision)
	if err != nil {
		return nil, err
	}
	if len(fungible) == 0 {
		if c.Costs == nil {
			return nil, appevents.ErrUnavailable
		}
		if _, err := c.Costs.DebitMaterialCostTx(ctx, scope.Tx, scope.Actor.PlayerID, cost, scope.GrantOperation); err != nil {
			return nil, err
		}
		return awards, nil
	}
	prepared, err := exchange.PrepareMaterialExchangeGrantTx(ctx, scope.Tx, scope.Actor, appi5.MaterialExchangeRequest{
		Cost: cost,
		Restoration: grant.Plan{
			PlayerID: scope.Actor.PlayerID,
			Source: grant.SourceIdentity{
				Domain: "events", Operation: "claim", BusinessKey: receipt,
				Occurrence: strconv.FormatInt(scope.Occurrence.ID, 10), PolicyVersion: appevents.ClaimPolicyVersion,
			},
			Lines: fungible,
		},
	}, scope.GrantOperation)
	if err != nil {
		return nil, err
	}
	if _, err := exchange.ApplyMaterialExchangeTx(ctx, scope.Tx, prepared); err != nil {
		return nil, err
	}
	return awards, nil
}

func (c *Child) pointBalance(ctx context.Context, scope appevents.MutationScope) (int64, error) {
	claims, err := c.Claims.ClaimsForPlayerTx(ctx, scope.Tx, int64(scope.Actor.PlayerID), scope.Occurrence.ID, appevents.MaxClaimsLimit)
	if err != nil {
		return 0, err
	}
	spent, err := d.SpentPoints(recordsOf(claims))
	if err != nil {
		return 0, err
	}
	earned, err := c.windowCharge(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence, scope.TimedOperation.DecisionAt())
	if err != nil {
		return 0, err
	}
	return d.PointBalance(earned, spent), nil
}

// windowCharge sums the qualifying diamonds charged inside the occurrence
// window. The client compares the same occurrence-scoped charge for 1139
// points and 1230's threshold.
func (c *Child) windowCharge(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, at time.Time) (int64, error) {
	if c.Charges == nil {
		return 0, appevents.ErrUnavailable
	}
	from := occurrence.StartsAt
	to := at
	if occurrence.EndsAt != nil && occurrence.EndsAt.Before(to) {
		to = *occurrence.EndsAt
	}
	if !to.After(from) {
		return 0, nil
	}
	return c.Charges.PlayerChargeTx(ctx, q, playerID, from, to)
}

func (c *Child) giftLines(ctx context.Context, read appevents.RewardReadScope, giftID int64) ([]events.RewardLine, error) {
	lines, found, err := c.Gifts.GiftTxAtRevision(ctx, read.Query, read.ContentRevision, giftID)
	if err != nil {
		return nil, err
	}
	if !found || len(lines) == 0 {
		return nil, appevents.ErrCatalogueMissing
	}
	return lines, nil
}

// checkSkinOwnership refuses a 1139 purchase whose skin item is already in the
// backpack or whose skin entitlement is already active, the two conditions the
// stock window blocks before it opens the buy popup (Activity1139.lua:341-351).
func (c *Child) checkSkinOwnership(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, revision string, row d.SellRow, at time.Time) error {
	definition, found, err := c.Appearance.AppearanceSkinItemTx(ctx, q, revision, row.SkinItem)
	if err != nil {
		return err
	}
	if !found {
		return appevents.ErrCatalogueMissing
	}
	stacks, err := c.Stacks.ListStacksTx(ctx, q, playerID)
	if err != nil {
		return err
	}
	for _, stack := range stacks {
		if stack.ItemID == row.SkinItem && stack.Quantity > 0 {
			return refused("the skin item is already in the backpack")
		}
	}
	entitlements, err := c.Skins.ListHeroSkinEntitlementsTx(ctx, q, playerID, definition.HeroOriginTableID)
	if err != nil {
		return err
	}
	for _, entitlement := range entitlements {
		if entitlement.ModelID == definition.ModelID && entitlement.EffectiveAt(at) {
			return refused("the skin is already owned")
		}
	}
	return nil
}

// checkExchangeSource proves the actor owns award_id's base hero at the
// client's five-star minimum before any stone is debited
// (ActivityExchangeHeroWindow.lua:264-294, Activity1087.lua:139).
func (c *Child) checkExchangeSource(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, awardID int64) error {
	heroes, err := c.Roster.ListHeroesTx(ctx, q, playerID)
	if err != nil {
		return err
	}
	owned, star := false, int64(0)
	for _, hero := range heroes {
		if hero.OriginTableID == awardID {
			owned, star = true, hero.Star
			break
		}
	}
	if err := d.ValidateExchangeSource(owned, star); err != nil {
		return refused(err.Error())
	}
	return nil
}

func (c *Child) contractStone(ctx context.Context, q tx.Queryer, revision string, heroID int64) (int64, error) {
	catalog, err := c.Heroes.SummonCatalogTx(ctx, q, revision)
	if err != nil {
		return 0, err
	}
	hero, found := catalog.Hero(heroID)
	if !found || hero.StoneItemID <= 0 {
		return 0, appevents.ErrCatalogueMissing
	}
	return hero.StoneItemID, nil
}

// SettleMinigameTx settles nothing: every award is a per-player claim.
func (*Child) SettleMinigameTx(context.Context, tx.Tx, events.Occurrence, time.Time) error {
	return nil
}

// PurgeMinigameTx deletes nothing: the activities keep no state of their own.
func (*Child) PurgeMinigameTx(context.Context, tx.Tx, time.Time, int) (int64, error) {
	return 0, nil
}

// AllowsNoAwardClaim reports the stock MID 231 shape: only 1212 calls
// getActivityReward with no award id (Activity1212.lua:42).
func (c *Child) AllowsNoAwardClaim() bool {
	return c != nil && c.ActivityID == d.MysteryGiftActivityID
}

// Module is one activity's EA-17 registration. Only 1087 answers an extra
// top-level counter (exchange_stone_num).
func Module(child *Child) appevents.Module {
	module := appevents.Module{
		ActivityID: child.ActivityID,
		Archetype:  events.ArchetypeMinigame,
		Details:    child,
		Minigame:   child,
		Catalogue:  child,
	}
	if child.ActivityID != 0 {
		module.TransactionalClaims = child
	}
	if child.ActivityID == d.HeroExchangeActivityID {
		module.RewardCounters = []string{exchangeCounter}
	}
	return module
}

func recordsOf(claims []appevents.Claim) []d.Record {
	out := make([]d.Record, 0, len(claims))
	for _, claim := range claims {
		out = append(out, d.Record{Tier: claim.Tier, Period: claim.Period, Choice: claim.Choice})
	}
	return out
}

func hasClaim(claims []appevents.Claim, tier int64) bool {
	for _, claim := range claims {
		if claim.Tier == tier {
			return true
		}
	}
	return false
}

func shopLine(row d.ShopRow, quantity int64) events.RewardLine {
	kind := events.RewardKindItem
	if row.Hero {
		kind = events.RewardKindHero
	}
	return events.RewardLine{Kind: kind, ItemID: row.ItemID, Amount: row.ItemNum * quantity}
}

// purchaseToken is the 64-bit operation prefix that keeps two purchases of one
// row distinct; the mutation receipt still owns exact replay.
func purchaseToken(scope appevents.MutationScope) string {
	token := strings.ReplaceAll(scope.TimedOperation.Operation().ID.String(), "-", "")
	if len(token) > 16 {
		token = token[:16]
	}
	return token
}

func purchaseReceipt(occurrenceID, playerID, rowID int64, period string) string {
	return "events:wavee9b:" + strconv.FormatInt(occurrenceID, 10) + ":" + strconv.FormatInt(playerID, 10) +
		":" + strconv.FormatInt(rowID, 10) + ":" + period
}

func exchangeReceipt(scope appevents.MutationScope, playerID int64) string {
	return "events:wavee9b:1087:" + strconv.FormatInt(scope.Occurrence.ID, 10) + ":" + strconv.FormatInt(playerID, 10) +
		":" + scope.TimedOperation.Operation().ID.String()
}

func refused(reason string) error {
	return fmt.Errorf("%w: %s", appevents.ErrClaimRejected, reason)
}

var (
	_ appevents.ActivityDetailBuilder      = (*Child)(nil)
	_ appevents.ExactActivityDetailBuilder = (*Child)(nil)
	_ appevents.TransactionalClaims        = (*Child)(nil)
	_ appevents.TransactionalDailyClaims   = (*Child)(nil)
	_ appevents.MinigameChild              = (*Child)(nil)
	_ appevents.CatalogueReadiness         = (*Child)(nil)
)
