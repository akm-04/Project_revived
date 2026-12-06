// Package wavee10e applies Wave E10E on the shared event foundation: 1183 Love
// Letter Delivery (a VIP-gated weighted raffle with a 40-draw guarantee and a
// 4:1 SX scroll exchange) and 1144 Sakura Festival 3 (four compose recipes
// that earn satisfaction and a seven-row satisfaction shop). Progress lives in
// the shared claim ledger; no activity keeps a state table, so the wave adds no
// migration.
package wavee10e

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	appevents "gxb.local/backend/v2/internal/application/events"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/domain/economy"
	"gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/wavee10e"
	"gxb.local/backend/v2/internal/domain/grant"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

const (
	loveLetterDrawPeriod = "draw"
	sakuraComposePeriod  = "compose"
	sakuraExchangePeriod = "exchange"

	actionRaffle    = "raffle"
	actionChange    = "change"
	actionGuarantee = "guarantee"
	actionCompose   = "compose"

	raffleSchema    = "gxb.events.wavee10e.raffle.v1"
	changeSchema    = "gxb.events.wavee10e.change.v1"
	guaranteeSchema = "gxb.events.wavee10e.guarantee.v1"
	composeSchema   = "gxb.events.wavee10e.compose.v1"
)

// RaffleRequest is the MID 2725 body: times is 1 or 10, raffle_type 1 spends
// crystals and 2 spends Love Letters (Activity1183.lua:332-334,392-394).
type RaffleRequest struct {
	Times      int64 `json:"times"`
	RaffleType int64 `json:"raffle_type"`
}

// ChangeRequest is the MID 2726 body: num scrolls of get_item for
// 4*num scrolls of cost_item (LoveLetterHeroChangeWindow.lua:541-546).
type ChangeRequest struct {
	CostItem int64 `json:"cost_item"`
	GetItem  int64 `json:"get_item"`
	Num      int64 `json:"num"`
}

// ClaimCounts counts one player's claim rows of one occurrence and period.
type ClaimCounts interface {
	ClaimChoiceCountsTx(context.Context, tx.Queryer, int64, int64, string) (int64, map[int]int64, error)
}

// ClaimResets finds the last claim tier whose choice reached a rarity.
type ClaimResets interface {
	ClaimMaxTierWithMinChoiceTx(context.Context, tx.Queryer, int64, int64, string, int) (int64, error)
}

// Privileges reads the canonical VIP snapshot.
type Privileges interface {
	SnapshotTx(context.Context, tx.Queryer, identity.PlayerID, time.Time) (appi5.PrivilegeSnapshot, error)
}

// Rewards validates reward lines against the caller's exact content revision.
type Rewards interface {
	CheckRewardsTxAtRevision(context.Context, tx.Queryer, string, []events.RewardLine) error
}

// Costs debits a material cost inside the caller's transaction.
type Costs interface {
	DebitMaterialCostTx(context.Context, tx.Tx, identity.PlayerID, appi5.MaterialCost, operation.Context) (appi5.MaterialDebitResult, error)
}

// Child is one Wave E10E activity. Mutations is a pointer so composition can
// attach the shared runner after the module list exists.
type Child struct {
	ActivityID   int64
	ClaimCounts  ClaimCounts
	ClaimResets  ClaimResets
	Privileges   Privileges
	Rewards      Rewards
	Costs        Costs
	Entitlements appevents.Entitlements
	Mutations    *appevents.MutationRunner
}

func (c *Child) detailsReady() bool {
	if c == nil {
		return false
	}
	switch c.ActivityID {
	case d.LoveLetterActivityID:
		return c.ClaimCounts != nil && c.ClaimResets != nil && c.Privileges != nil
	case d.SakuraFestivalActivityID:
		return c.ClaimCounts != nil
	default:
		return false
	}
}

func (c *Child) loveLetterReady() bool {
	return c != nil && c.detailsReady() && c.mutationReady()
}

func (c *Child) sakuraReady() bool {
	return c != nil && c.detailsReady() && c.mutationReady()
}

func (c *Child) mutationReady() bool {
	return c.Entitlements.Claims != nil && c.Entitlements.Grant.Grants != nil &&
		c.Entitlements.Grant.Exchange != nil && c.Costs != nil && c.Mutations != nil
}

// DetailsTx builds the MID 229 object from aggregate reads only.
func (c *Child) DetailsTx(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, at time.Time) (map[string]any, error) {
	if !c.detailsReady() || q == nil || !playerID.Valid() || occurrence.ID <= 0 || at.IsZero() ||
		occurrence.ActivityID != c.ActivityID {
		return nil, appevents.ErrUnavailable
	}
	switch c.ActivityID {
	case d.LoveLetterActivityID:
		return c.loveLetterDetails(ctx, q, playerID, occurrence, at)
	case d.SakuraFestivalActivityID:
		return c.sakuraFestivalDetails(ctx, q, playerID, occurrence)
	default:
		return nil, appevents.ErrUnavailable
	}
}

// ExactDetailsTx pins the details projection to the occurrence's exact
// definition revision.
func (c *Child) ExactDetailsTx(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, definition appevents.DefinitionRecord, at time.Time) (map[string]any, error) {
	if definition.ContentRevision == "" {
		return nil, appevents.ErrCatalogueMissing
	}
	if err := c.CheckCatalogueTx(ctx, q, occurrence.ActivityID, definition.ContentRevision); err != nil {
		return nil, err
	}
	return c.DetailsTx(ctx, q, playerID, occurrence, at)
}

// CheckCatalogueTx proves every reward and cost row resolves from the pinned
// content revision.
func (c *Child) CheckCatalogueTx(ctx context.Context, q tx.Queryer, activityID int64, revision string) error {
	if c == nil || q == nil || activityID != c.ActivityID || revision == "" || c.Rewards == nil {
		return appevents.ErrCatalogueMissing
	}
	lines := catalogueLines(activityID)
	if len(lines) == 0 {
		return appevents.ErrCatalogueMissing
	}
	if err := c.Rewards.CheckRewardsTxAtRevision(ctx, q, revision, lines); err != nil {
		if errors.Is(err, economy.ErrUnknownResource) || errors.Is(err, appevents.ErrCatalogueMissing) {
			return appevents.ErrCatalogueMissing
		}
		return err
	}
	return nil
}

func (c *Child) loveLetterDetails(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, at time.Time) (map[string]any, error) {
	privileges, err := c.Privileges.SnapshotTx(ctx, q, playerID, at)
	if err != nil {
		return nil, err
	}
	draws, _, err := c.ClaimCounts.ClaimChoiceCountsTx(ctx, q, int64(playerID), occurrence.ID, loveLetterDrawPeriod)
	if err != nil {
		return nil, err
	}
	reset, err := c.ClaimResets.ClaimMaxTierWithMinChoiceTx(ctx, q, int64(playerID), occurrence.ID,
		loveLetterDrawPeriod, int(d.LoveLetterResetRarity(privileges.VIPLevel)))
	if err != nil {
		return nil, err
	}
	return d.LoveLetterDetails(d.LoveLetterAwardTimes(draws, reset)), nil
}

func (c *Child) sakuraFestivalDetails(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence) (map[string]any, error) {
	_, compose, err := c.ClaimCounts.ClaimChoiceCountsTx(ctx, q, int64(playerID), occurrence.ID, sakuraComposePeriod)
	if err != nil {
		return nil, err
	}
	_, byShop, err := c.ClaimCounts.ClaimChoiceCountsTx(ctx, q, int64(playerID), occurrence.ID, sakuraExchangePeriod)
	if err != nil {
		return nil, err
	}
	return d.SakuraDetails(compose, byShop), nil
}

// Raffle serves MID 2725.
func (c *Child) Raffle(ctx context.Context, actor identity.ActorContext, request RaffleRequest, current operation.Context) (map[string]any, error) {
	if !c.loveLetterReady() || request.Times == 0 || request.RaffleType == 0 {
		return nil, appevents.ErrClaimMalformed
	}
	parameters, err := json.Marshal(request)
	if err != nil {
		return nil, err
	}
	return c.run(ctx, actor, current, actionRaffle, raffleSchema, parameters, func(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
		return c.raffleBody(ctx, scope, request)
	})
}

// Guarantee serves MID 2727.
func (c *Child) Guarantee(ctx context.Context, actor identity.ActorContext, current operation.Context) (map[string]any, error) {
	if !c.loveLetterReady() {
		return nil, appevents.ErrUnavailable
	}
	return c.run(ctx, actor, current, actionGuarantee, guaranteeSchema, json.RawMessage(`{}`), func(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
		return c.guaranteeBody(ctx, scope)
	})
}

// Change serves MID 2726.
func (c *Child) Change(ctx context.Context, actor identity.ActorContext, request ChangeRequest, current operation.Context) (map[string]any, error) {
	if !c.loveLetterReady() || request.CostItem <= 0 || request.GetItem <= 0 || request.Num <= 0 {
		return nil, appevents.ErrClaimMalformed
	}
	parameters, err := json.Marshal(request)
	if err != nil {
		return nil, err
	}
	return c.run(ctx, actor, current, actionChange, changeSchema, parameters, func(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
		return c.changeBody(ctx, scope, request)
	})
}

// Compose serves MID 2562.
func (c *Child) Compose(ctx context.Context, actor identity.ActorContext, itemID int64, current operation.Context) (map[string]any, error) {
	if !c.sakuraReady() || itemID <= 0 {
		return nil, appevents.ErrClaimMalformed
	}
	parameters, err := json.Marshal(map[string]any{"item_id": itemID})
	if err != nil {
		return nil, err
	}
	return c.run(ctx, actor, current, actionCompose, composeSchema, parameters, func(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
		return c.composeBody(ctx, scope, itemID)
	})
}

func (c *Child) run(ctx context.Context, actor identity.ActorContext, current operation.Context, action, schema string, parameters json.RawMessage, body appevents.MutationBody) (map[string]any, error) {
	raw, err := c.Mutations.Run(ctx, actor, current, appevents.MutationRequest{
		ActivityID: c.ActivityID, Action: action, Parameters: parameters, ResultSchema: schema, PolicyVersion: d.PolicyID,
	}, body)
	if err != nil {
		return nil, err
	}
	var reply map[string]any
	if err := json.Unmarshal(raw, &reply); err != nil {
		return nil, err
	}
	return reply, nil
}

func (c *Child) raffleBody(ctx context.Context, scope appevents.MutationScope, request RaffleRequest) (json.RawMessage, error) {
	at := scope.TimedOperation.DecisionAt()
	if at.IsZero() || !scope.Occurrence.Active(at) {
		return nil, refused("the activity is not running")
	}
	cost, err := loveLetterCost(request.RaffleType, request.Times)
	if err != nil {
		return nil, ruleError(err)
	}
	privileges, err := c.Privileges.SnapshotTx(ctx, scope.Tx, scope.Actor.PlayerID, at)
	if err != nil {
		return nil, err
	}
	pool := d.LoveLetterPool(privileges.VIPLevel)
	total, _, err := c.ClaimCounts.ClaimChoiceCountsTx(ctx, scope.Tx, int64(scope.Actor.PlayerID), scope.Occurrence.ID, loveLetterDrawPeriod)
	if err != nil {
		return nil, err
	}
	lines := make([]events.RewardLine, 0, request.Times)
	for offset := int64(0); offset < request.Times; offset++ {
		row, err := d.LoveLetterPick(pool, drawValue(scope.TimedOperation.Operation(), "events.wavee10e.raffle/draw/v1", uint64(offset)))
		if err != nil {
			return nil, ruleError(err)
		}
		tier := total + offset + 1
		if err := c.insertClaimRow(ctx, scope, tier, loveLetterDrawPeriod, int(row.Rarity), "raffle"); err != nil {
			return nil, err
		}
		lines = append(lines, loveLetterLine(row))
	}
	awards, err := c.settlePurchase(ctx, scope, lines, cost, claimBusinessKey(scope, "raffle", 0))
	if err != nil {
		return nil, err
	}
	reset, err := c.ClaimResets.ClaimMaxTierWithMinChoiceTx(ctx, scope.Tx, int64(scope.Actor.PlayerID), scope.Occurrence.ID,
		loveLetterDrawPeriod, int(d.LoveLetterResetRarity(privileges.VIPLevel)))
	if err != nil {
		return nil, err
	}
	awardTimes := d.LoveLetterAwardTimes(total+request.Times, reset)
	return json.Marshal(map[string]any{"awards": awards, "award_times": awardTimes})
}

func (c *Child) guaranteeBody(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
	at := scope.TimedOperation.DecisionAt()
	if at.IsZero() || !scope.Occurrence.Active(at) {
		return nil, refused("the activity is not running")
	}
	privileges, err := c.Privileges.SnapshotTx(ctx, scope.Tx, scope.Actor.PlayerID, at)
	if err != nil {
		return nil, err
	}
	rarity := d.LoveLetterResetRarity(privileges.VIPLevel)
	draws, _, err := c.ClaimCounts.ClaimChoiceCountsTx(ctx, scope.Tx, int64(scope.Actor.PlayerID), scope.Occurrence.ID, loveLetterDrawPeriod)
	if err != nil {
		return nil, err
	}
	reset, err := c.ClaimResets.ClaimMaxTierWithMinChoiceTx(ctx, scope.Tx, int64(scope.Actor.PlayerID), scope.Occurrence.ID,
		loveLetterDrawPeriod, int(rarity))
	if err != nil {
		return nil, err
	}
	if d.LoveLetterAwardTimes(draws, reset) < d.LoveLetterPityTimes {
		return nil, refused("the guarantee reward is not due")
	}
	row, err := d.LoveLetterPick(d.LoveLetterGuaranteePool(privileges.VIPLevel),
		drawValue(scope.TimedOperation.Operation(), "events.wavee10e.guarantee/v1", 0))
	if err != nil {
		return nil, ruleError(err)
	}
	if err := c.insertClaimRow(ctx, scope, draws+1, loveLetterDrawPeriod, int(row.Rarity), "guarantee"); err != nil {
		return nil, err
	}
	awards, err := c.Entitlements.Grant.GrantLines(ctx, scope.Tx, scope.Actor, scope.GrantOperation, &scope.Occurrence,
		[]events.RewardLine{loveLetterLine(row)}, scope.ContentRevision, claimBusinessKey(scope, "guarantee", draws+1))
	if err != nil {
		return nil, err
	}
	return json.Marshal(map[string]any{"awards": awards, "award_times": int64(0)})
}

func (c *Child) changeBody(ctx context.Context, scope appevents.MutationScope, request ChangeRequest) (json.RawMessage, error) {
	at := scope.TimedOperation.DecisionAt()
	if at.IsZero() || !scope.Occurrence.Active(at) {
		return nil, refused("the activity is not running")
	}
	privileges, err := c.Privileges.SnapshotTx(ctx, scope.Tx, scope.Actor.PlayerID, at)
	if err != nil {
		return nil, err
	}
	if privileges.VIPLevel < d.LoveLetterVIPLevel {
		return nil, refused("the scroll exchange requires VIP 9")
	}
	if !d.IsLoveLetterExchangeItem(request.CostItem) || !d.IsLoveLetterExchangeItem(request.GetItem) || request.CostItem == request.GetItem {
		return nil, appevents.ErrClaimMalformed
	}
	sourceCount, err := d.LoveLetterChangeCost(request.Num)
	if err != nil {
		return nil, ruleError(err)
	}
	lines := []events.RewardLine{{Kind: events.RewardKindItem, ItemID: request.GetItem, Amount: request.Num}}
	cost := appi5.MaterialCost{Stacks: []appi5.StackMaterialCost{{ItemID: request.CostItem, Amount: sourceCount}}}
	awards, err := c.Entitlements.Grant.SettlePurchaseTx(ctx, scope.Tx, scope.Actor, scope.GrantOperation, &scope.Occurrence,
		lines, cost, scope.ContentRevision, claimBusinessKey(scope, "change", 0), false)
	if err != nil {
		return nil, err
	}
	return json.Marshal(map[string]any{"awards": awards})
}

func (c *Child) composeBody(ctx context.Context, scope appevents.MutationScope, itemID int64) (json.RawMessage, error) {
	at := scope.TimedOperation.DecisionAt()
	if at.IsZero() || !scope.Occurrence.Active(at) {
		return nil, refused("the activity is not running")
	}
	recipe, found := d.SakuraRecipeOf(itemID)
	if !found {
		return nil, appevents.ErrClaimMalformed
	}
	total, _, err := c.ClaimCounts.ClaimChoiceCountsTx(ctx, scope.Tx, int64(scope.Actor.PlayerID), scope.Occurrence.ID, sakuraComposePeriod)
	if err != nil {
		return nil, err
	}
	if err := c.insertClaimRow(ctx, scope, total+1, sakuraComposePeriod, int(recipe.ID), "compose"); err != nil {
		return nil, err
	}
	cost := appi5.MaterialCost{Stacks: make([]appi5.StackMaterialCost, 0, len(recipe.Materials))}
	for _, material := range recipe.Materials {
		cost.Stacks = append(cost.Stacks, appi5.StackMaterialCost{ItemID: material, Amount: 1})
	}
	if _, err := c.Costs.DebitMaterialCostTx(ctx, scope.Tx, scope.Actor.PlayerID, cost, scope.GrantOperation); err != nil {
		return nil, err
	}
	_, compose, err := c.ClaimCounts.ClaimChoiceCountsTx(ctx, scope.Tx, int64(scope.Actor.PlayerID), scope.Occurrence.ID, sakuraComposePeriod)
	if err != nil {
		return nil, err
	}
	_, byShop, err := c.ClaimCounts.ClaimChoiceCountsTx(ctx, scope.Tx, int64(scope.Actor.PlayerID), scope.Occurrence.ID, sakuraExchangePeriod)
	if err != nil {
		return nil, err
	}
	base := d.SakuraBaseInfo(d.SakuraSatisfactionBalance(compose, byShop), d.SakuraUsedItems(compose))
	return json.Marshal(map[string]any{"base_info": base})
}

// ClaimRewardTx serves event 1144's MID 231 shop exchange.
func (c *Child) ClaimRewardTx(ctx context.Context, scope appevents.MutationScope, request appevents.RewardRequest) (appevents.ClaimResult, error) {
	if !c.sakuraReady() || c.ActivityID != d.SakuraFestivalActivityID || scope.Tx == nil || scope.Occurrence.ID <= 0 ||
		request.ActivityID != c.ActivityID {
		return appevents.ClaimResult{}, appevents.ErrUnavailable
	}
	if !request.HasAward || request.Choice != 0 || request.SubAwardID != 0 || len(request.ChoiceIDs) != 0 {
		return appevents.ClaimResult{}, appevents.ErrClaimMalformed
	}
	row, found := d.SakuraShopRowOf(request.AwardID)
	if !found {
		return appevents.ClaimResult{}, appevents.ErrClaimMalformed
	}
	at := scope.TimedOperation.DecisionAt()
	if at.IsZero() || !scope.Occurrence.Active(at) {
		return appevents.ClaimResult{}, refused("the activity is not running")
	}
	_, compose, err := c.ClaimCounts.ClaimChoiceCountsTx(ctx, scope.Tx, int64(scope.Actor.PlayerID), scope.Occurrence.ID, sakuraComposePeriod)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	exchange, byShop, err := c.ClaimCounts.ClaimChoiceCountsTx(ctx, scope.Tx, int64(scope.Actor.PlayerID), scope.Occurrence.ID, sakuraExchangePeriod)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	if !d.SakuraBuyAllowed(row, byShop[int(row.ID)]) {
		return appevents.ClaimResult{}, refused("the purchase limit is reached")
	}
	if d.SakuraSatisfactionBalance(compose, byShop) < row.Cost {
		return appevents.ClaimResult{}, refused("not enough satisfaction")
	}
	if err := c.insertClaimRow(ctx, scope, exchange+1, sakuraExchangePeriod, int(row.ID), "exchange"); err != nil {
		return appevents.ClaimResult{}, err
	}
	awards, err := c.Entitlements.Grant.GrantLines(ctx, scope.Tx, scope.Actor, scope.GrantOperation, &scope.Occurrence,
		[]events.RewardLine{sakuraShopLine(row)}, scope.ContentRevision, claimBusinessKey(scope, "exchange", exchange+1))
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	_, compose, err = c.ClaimCounts.ClaimChoiceCountsTx(ctx, scope.Tx, int64(scope.Actor.PlayerID), scope.Occurrence.ID, sakuraComposePeriod)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	_, byShop, err = c.ClaimCounts.ClaimChoiceCountsTx(ctx, scope.Tx, int64(scope.Actor.PlayerID), scope.Occurrence.ID, sakuraExchangePeriod)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	return appevents.ClaimResult{
		Awards:   awards,
		BaseInfo: d.SakuraBaseInfo(d.SakuraSatisfactionBalance(compose, byShop), d.SakuraUsedItems(compose)),
		BuyTimes: d.SakuraBuyTimes(byShop),
	}, nil
}

// insertClaimRow writes one aggregate-friendly marker row. The tier is the
// period's running count plus one, and Choice carries the rarity or row id the
// details projection groups by; the operation receipt owns exact replay.
func (c *Child) insertClaimRow(ctx context.Context, scope appevents.MutationScope, tier int64, period string, choice int, label string) error {
	claim := appevents.Claim{
		PlayerID: int64(scope.Actor.PlayerID), OccurrenceID: scope.Occurrence.ID, Tier: tier,
		Period: period, Choice: choice, ClaimedAt: scope.TimedOperation.DecisionAt().UTC(),
		GrantReceipt: claimBusinessKey(scope, label, tier),
	}
	_, won, err := c.Entitlements.Claims.InsertClaimTx(ctx, scope.Tx, claim)
	if err != nil {
		return err
	}
	if !won {
		return refused("the reward row was already recorded")
	}
	return nil
}

// settlePurchase closes the debit and grant locks through i5's union whenever
// the reward carries a fungible line; a hero-only draw debits after the roster
// lock (rank 400 -> 700/722).
func (c *Child) settlePurchase(ctx context.Context, scope appevents.MutationScope, lines []events.RewardLine, cost appi5.MaterialCost, businessKey string) ([]map[string]any, error) {
	if c.Entitlements.Grant.Exchange == nil || c.Costs == nil {
		return nil, appevents.ErrUnavailable
	}
	awards, fungible, err := c.Entitlements.Grant.ResolveLinesTx(ctx, scope.Tx, scope.Actor, scope.GrantOperation, lines, scope.ContentRevision)
	if err != nil {
		return nil, err
	}
	if len(fungible) == 0 {
		if _, err := c.Costs.DebitMaterialCostTx(ctx, scope.Tx, scope.Actor.PlayerID, cost, scope.GrantOperation); err != nil {
			return nil, err
		}
		return awards, nil
	}
	prepared, err := c.Entitlements.Grant.Exchange.PrepareMaterialExchangeGrantTx(ctx, scope.Tx, scope.Actor, appi5.MaterialExchangeRequest{
		Cost: cost,
		Restoration: grant.Plan{
			PlayerID: scope.Actor.PlayerID,
			Source: grant.SourceIdentity{
				Domain: "events", Operation: "claim", BusinessKey: businessKey,
				Occurrence: fmt.Sprintf("%d", scope.Occurrence.ID), PolicyVersion: appevents.ClaimPolicyVersion,
			},
			Lines: fungible,
		},
	}, scope.GrantOperation)
	if err != nil {
		return nil, err
	}
	if _, err := c.Entitlements.Grant.Exchange.ApplyMaterialExchangeTx(ctx, scope.Tx, prepared); err != nil {
		return nil, err
	}
	return awards, nil
}

func loveLetterCost(raffleType, times int64) (appi5.MaterialCost, error) {
	itemID, itemCount, crystals, err := d.LoveLetterCost(raffleType, times)
	if err != nil {
		return appi5.MaterialCost{}, err
	}
	cost := appi5.MaterialCost{}
	if crystals > 0 {
		cost.Scalars = []appi5.ScalarMaterialCost{{ResourceKey: "crystal", Amount: crystals}}
	}
	if itemCount > 0 {
		cost.Stacks = []appi5.StackMaterialCost{{ItemID: itemID, Amount: itemCount}}
	}
	return cost, nil
}

func loveLetterLine(row d.LoveLetterRow) events.RewardLine {
	kind := events.RewardKindItem
	if d.IsHeroItem(row.ItemID) {
		kind = events.RewardKindHero
	}
	return events.RewardLine{Kind: kind, ItemID: row.ItemID, Amount: row.Amount}
}

func sakuraShopLine(row d.SakuraShopRow) events.RewardLine {
	kind := events.RewardKindItem
	if d.IsHeroItem(row.ItemID) {
		kind = events.RewardKindHero
	}
	return events.RewardLine{Kind: kind, ItemID: row.ItemID, Amount: row.ItemNum}
}

// catalogueLines lists every distinct item the activity can grant or spend.
func catalogueLines(activityID int64) []events.RewardLine {
	seen := make(map[rewardKey]bool)
	lines := make([]events.RewardLine, 0)
	add := func(line events.RewardLine) {
		key := rewardKey{kind: line.Kind, itemID: line.ItemID}
		if line.ItemID <= 0 || seen[key] {
			return
		}
		seen[key] = true
		lines = append(lines, line)
	}
	switch activityID {
	case d.LoveLetterActivityID:
		for _, row := range d.LoveLetterRows {
			kind := events.RewardKindItem
			if d.IsHeroItem(row.ItemID) {
				kind = events.RewardKindHero
			}
			add(events.RewardLine{Kind: kind, ItemID: row.ItemID, Amount: 1})
		}
		for _, itemID := range d.LoveLetterExchangeItems {
			add(events.RewardLine{Kind: events.RewardKindItem, ItemID: itemID, Amount: 1})
		}
		add(events.RewardLine{Kind: events.RewardKindItem, ItemID: d.LoveLetterLetterItemID, Amount: 1})
	case d.SakuraFestivalActivityID:
		for _, recipe := range d.SakuraRecipes {
			for _, material := range recipe.Materials {
				add(events.RewardLine{Kind: events.RewardKindItem, ItemID: material, Amount: 1})
			}
		}
		for _, row := range d.SakuraShopRows {
			kind := events.RewardKindItem
			if d.IsHeroItem(row.ItemID) {
				kind = events.RewardKindHero
			}
			add(events.RewardLine{Kind: kind, ItemID: row.ItemID, Amount: row.ItemNum})
		}
	}
	return lines
}

type rewardKey struct {
	kind   string
	itemID int64
}

func claimBusinessKey(scope appevents.MutationScope, label string, tier int64) string {
	return fmt.Sprintf("event:%d:%d:%s:%d:%s", scope.Occurrence.ID, int64(scope.Actor.PlayerID), label, tier,
		scope.TimedOperation.Operation().ID.String())
}

func drawValue(operationContext operation.Context, label string, ordinal uint64) uint64 {
	derived := operationContext.Derive(label, ordinal)
	return binary.BigEndian.Uint64(derived[:8])
}

func ruleError(err error) error {
	switch {
	case errors.Is(err, d.ErrInvalid):
		return appevents.ErrClaimMalformed
	case errors.Is(err, d.ErrRefused):
		return fmt.Errorf("%w: %v", appevents.ErrClaimRejected, err)
	default:
		return err
	}
}

func refused(reason string) error {
	return fmt.Errorf("%w: %s", appevents.ErrClaimRejected, reason)
}

// SettleMinigameTx settles nothing: every award is a per-player claim.
func (*Child) SettleMinigameTx(context.Context, tx.Tx, events.Occurrence, time.Time) error {
	return nil
}

// PurgeMinigameTx deletes nothing: the activities keep no state of their own.
func (*Child) PurgeMinigameTx(context.Context, tx.Tx, time.Time, int) (int64, error) {
	return 0, nil
}

// Module is one activity's EA-17 registration. Only 1144 owns MID 231.
func Module(child *Child) appevents.Module {
	module := appevents.Module{
		ActivityID: child.ActivityID,
		Archetype:  events.ArchetypeMinigame,
		Details:    child,
		Minigame:   child,
		Catalogue:  child,
	}
	if child.ActivityID == d.SakuraFestivalActivityID {
		module.TransactionalClaims = child
	}
	return module
}

var (
	_ appevents.ActivityDetailBuilder      = (*Child)(nil)
	_ appevents.ExactActivityDetailBuilder = (*Child)(nil)
	_ appevents.TransactionalClaims        = (*Child)(nil)
	_ appevents.MinigameChild              = (*Child)(nil)
	_ appevents.CatalogueReadiness         = (*Child)(nil)
)
