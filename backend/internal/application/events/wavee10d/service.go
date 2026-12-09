// Package wavee10d applies the three Wave E10D activities on the shared event
// foundation: 1207 Lukang's paper-card house (dedicated MIDs 2976/2977), 1220
// Girls' Treasure (dedicated MID 2992) and 1223 the Contract shop and summon
// (dedicated MIDs 3004/3005). Every mutation runs through the shared MutationRunner,
// so the operation receipt, the exact definition revision and the pinned
// catalogue answer a replay before any rule runs. All progress lives in the
// shared claim ledger and every count is a period-filtered aggregate.
package wavee10d

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"time"

	appevents "gxb.local/backend/v2/internal/application/events"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/wavee10d"
	"gxb.local/backend/v2/internal/domain/grant"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/payload"
	"gxb.local/backend/v2/internal/foundation/tx"
)

const (
	lukangSummonAction   = "lukang-summon"
	lukangSummonSchema   = "gxb.events.wavee10d.lukang_summon.v1"
	lukangExtraAction    = "lukang-extra"
	lukangExtraSchema    = "gxb.events.wavee10d.lukang_extra.v1"
	treasureAction       = "treasure-summon"
	treasureSchema       = "gxb.events.wavee10d.treasure_summon.v1"
	contractAction       = "contract-ticket"
	contractSchema       = "gxb.events.wavee10d.contract_ticket.v1"
	contractSummonAction = "contract-summon"
	contractSummonSchema = "gxb.events.wavee10d.contract_summon.v1"

	// contractStatePeriod and contractStateTier are the one claim row holding
	// the summon pity pair; a ten pull is not a claim row per draw.
	contractStatePeriod = "contract_state"
	contractStateTier   = int64(1)

	// treasureRecordLimit is the newest draw rows details.record serves; the
	// client says "Only show the last 10 records".
	treasureRecordLimit = 10
	// treasurePityReadLimit is the trailing draw window the SX count needs.
	treasurePityReadLimit = 50
)

// Claims reads the shared claim ledger counts and the one contract state row
// of one occurrence and period.
type Claims interface {
	ClaimChoiceCountsTx(context.Context, tx.Queryer, int64, int64, string) (int64, map[int]int64, error)
	RecentClaimsTx(context.Context, tx.Queryer, int64, int64, string, int) ([]appevents.Claim, error)
	ClaimTx(context.Context, tx.Queryer, int64, int64, int64, string) (*appevents.Claim, error)
}

// Gifts expands one gift row of the caller-pinned content revision.
type Gifts interface {
	GiftTxAtRevision(context.Context, tx.Queryer, string, int64) ([]events.RewardLine, bool, error)
}

// Child is one Wave E10D activity. Mutations is a pointer so composition can
// attach the shared runner after the module list exists.
type Child struct {
	ActivityID   int64
	Claims       Claims
	Gifts        Gifts
	Costs        appi5.TxMaterialCostDebiter
	Entitlements appevents.Entitlements
	Mutations    *appevents.MutationRunner
}

func (c *Child) detailsReady() bool {
	return c != nil && c.Claims != nil &&
		(c.ActivityID == d.Activity1207ID || c.ActivityID == d.Activity1220ID || c.ActivityID == d.Activity1223ID)
}

func (c *Child) claimReady() bool {
	if c == nil || !c.detailsReady() || c.Entitlements.Claims == nil || c.Entitlements.Grant.Grants == nil ||
		c.Entitlements.Grant.Exchange == nil || c.Costs == nil || c.Mutations == nil {
		return false
	}
	return c.ActivityID != d.Activity1207ID || c.Gifts != nil
}

// DetailsTx builds the MID 234 details object from indexed reads only.
func (c *Child) DetailsTx(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, at time.Time) (map[string]any, error) {
	if !c.detailsReady() || q == nil || !playerID.Valid() || occurrence.ID <= 0 || at.IsZero() ||
		occurrence.ActivityID != c.ActivityID {
		return nil, appevents.ErrUnavailable
	}
	switch c.ActivityID {
	case d.Activity1207ID:
		progress, awarded, err := c.choiceCounts(ctx, q, playerID, occurrence.ID, d.LukangDrawPeriod)
		if err != nil {
			return nil, err
		}
		_, extras, err := c.choiceCounts(ctx, q, playerID, occurrence.ID, d.LukangExtraPeriod)
		if err != nil {
			return nil, err
		}
		return d.LukangDetails(progress, choiceFlags(awarded, int(d.LukangDrawCount)), choiceFlags(extras, int(d.LukangExtraCount))), nil
	case d.Activity1220ID:
		claims, err := c.recentClaims(ctx, q, playerID, occurrence.ID, d.TreasureDrawPeriod, treasurePityReadLimit)
		if err != nil {
			return nil, err
		}
		record, err := recordEntries(claims, treasureRecordLimit)
		if err != nil {
			return nil, err
		}
		return d.TreasureDetails(record, d.TreasureSXCount(drawChoices(claims))), nil
	case d.Activity1223ID:
		bought, _, err := c.choiceCounts(ctx, q, playerID, occurrence.ID, d.ContractBuyPeriod)
		if err != nil {
			return nil, err
		}
		pity, err := c.loadContractState(ctx, q, playerID, occurrence.ID)
		if err != nil {
			return nil, err
		}
		return d.ContractDetails(bought, pity.UpCount), nil
	default:
		return nil, appevents.ErrUnavailable
	}
}

// ExactDetailsTx pins the details projection to the occurrence's exact
// definition revision and content.
func (c *Child) ExactDetailsTx(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, definition appevents.DefinitionRecord, at time.Time) (map[string]any, error) {
	if definition.ContentRevision == "" {
		return nil, appevents.ErrCatalogueMissing
	}
	if err := c.CheckCatalogueTx(ctx, q, occurrence.ActivityID, definition.ContentRevision); err != nil {
		return nil, err
	}
	return c.DetailsTx(ctx, q, playerID, occurrence, at)
}

// CheckCatalogueTx is the pinned-catalogue gate. 1207's fourteen gifts must
// expand from the caller's exact content revision; 1220 and 1223 award
// compiled dropbox rows and the ticket item.
func (c *Child) CheckCatalogueTx(ctx context.Context, q tx.Queryer, activityID int64, revision string) error {
	if c == nil || q == nil || activityID != c.ActivityID || revision == "" {
		return appevents.ErrCatalogueMissing
	}
	if activityID != d.Activity1207ID {
		return nil
	}
	if c.Gifts == nil {
		return appevents.ErrUnavailable
	}
	for _, giftID := range d.LukangGiftIDs() {
		lines, found, err := c.Gifts.GiftTxAtRevision(ctx, q, revision, giftID)
		if err != nil {
			return err
		}
		if !found || len(lines) == 0 {
			return appevents.ErrCatalogueMissing
		}
	}
	return nil
}

// Summon serves MID 2976 LUKANG_SUMMON.
func (c *Child) Summon(ctx context.Context, actor identity.ActorContext, op operation.Context) (map[string]any, error) {
	if c == nil || c.ActivityID != d.Activity1207ID || !c.claimReady() {
		return nil, appevents.ErrUnavailable
	}
	parameters, err := json.Marshal(struct{}{})
	if err != nil {
		return nil, err
	}
	return c.run(ctx, actor, op, appevents.MutationRequest{
		ActivityID: c.ActivityID, Action: lukangSummonAction, Parameters: parameters,
		ResultSchema: lukangSummonSchema, PolicyVersion: d.PolicyID,
	}, c.summonBody)
}

func (c *Child) summonBody(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
	at := scope.TimedOperation.DecisionAt()
	if !scope.Occurrence.Active(at) {
		return nil, refused("the activity is not running")
	}
	progress, awarded, err := c.choiceCounts(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence.ID, d.LukangDrawPeriod)
	if err != nil {
		return nil, err
	}
	if err := d.LukangDrawAllowed(progress); err != nil {
		return nil, ruleError(err)
	}
	drawNumber := progress + 1
	cost, err := d.LukangCost(drawNumber)
	if err != nil {
		return nil, ruleError(err)
	}
	reward, err := d.LukangPick(drawNumber, drawValue(scope.GrantOperation, "events.wavee10d.lukang.reward/v1", 0))
	if err != nil {
		return nil, ruleError(err)
	}
	stored, inserted, err := c.reserve(ctx, scope, drawNumber, d.LukangDrawPeriod, int(reward.ID), "lukang-draw")
	if err != nil {
		return nil, err
	}
	if !inserted {
		return nil, refused("the draw is already recorded")
	}
	lines, found, err := c.Gifts.GiftTxAtRevision(ctx, scope.Tx, scope.ContentRevision, reward.GiftID)
	if err != nil {
		return nil, err
	}
	if !found || len(lines) == 0 {
		return nil, appevents.ErrCatalogueMissing
	}
	awards, err := c.settleLukang(ctx, scope, lines, cost, "lukang-draw", drawNumber)
	if err != nil {
		return nil, err
	}
	flags := choiceFlags(awarded, int(d.LukangDrawCount))
	flags[reward.ID-1] = 1
	reply := map[string]any{
		"progress":   drawNumber,
		"is_awarded": flags,
		"awards":     [][]map[string]any{awards},
	}
	if err := c.finishClaim(ctx, scope, stored, reply); err != nil {
		return nil, err
	}
	return json.Marshal(reply)
}

// Extra serves MID 2977 LUKANG_EXTRA. A repeated gift answers its stored
// awards instead of granting twice.
func (c *Child) Extra(ctx context.Context, actor identity.ActorContext, extraID int64, op operation.Context) (map[string]any, error) {
	if c == nil || c.ActivityID != d.Activity1207ID || !c.claimReady() {
		return nil, appevents.ErrUnavailable
	}
	if _, found := d.LukangExtraOf(extraID); !found {
		return nil, appevents.ErrClaimMalformed
	}
	parameters, err := json.Marshal(map[string]int64{"id": extraID})
	if err != nil {
		return nil, err
	}
	return c.run(ctx, actor, op, appevents.MutationRequest{
		ActivityID: c.ActivityID, Action: lukangExtraAction, Parameters: parameters,
		ResultSchema: lukangExtraSchema, PolicyVersion: d.PolicyID,
	}, func(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
		return c.extraBody(ctx, scope, extraID)
	})
}

func (c *Child) extraBody(ctx context.Context, scope appevents.MutationScope, extraID int64) (json.RawMessage, error) {
	at := scope.TimedOperation.DecisionAt()
	if !scope.Occurrence.Active(at) {
		return nil, refused("the activity is not running")
	}
	extra, _ := d.LukangExtraOf(extraID)
	progress, _, err := c.choiceCounts(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence.ID, d.LukangDrawPeriod)
	if err != nil {
		return nil, err
	}
	_, extras, err := c.choiceCounts(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence.ID, d.LukangExtraPeriod)
	if err != nil {
		return nil, err
	}
	if err := d.LukangExtraAllowed(extra, progress, extras[int(extra.ID)] > 0); err != nil {
		return nil, ruleError(err)
	}
	stored, inserted, err := c.reserve(ctx, scope, extra.ID, d.LukangExtraPeriod, int(extra.ID), "lukang-extra")
	if err != nil {
		return nil, err
	}
	if !inserted {
		var reply lukangExtraReply
		if err := json.Unmarshal(stored.AwardBody, &reply); err != nil {
			return nil, err
		}
		return c.extraReply(ctx, scope, reply.Awards)
	}
	lines, found, err := c.Gifts.GiftTxAtRevision(ctx, scope.Tx, scope.ContentRevision, extra.GiftID)
	if err != nil {
		return nil, err
	}
	if !found || len(lines) == 0 {
		return nil, appevents.ErrCatalogueMissing
	}
	awards, err := c.Entitlements.Grant.GrantLines(ctx, scope.Tx, scope.Actor, scope.GrantOperation, &scope.Occurrence,
		lines, scope.ContentRevision, claimBusinessKey(scope, "lukang-extra", extra.ID))
	if err != nil {
		return nil, err
	}
	extras[int(extra.ID)]++
	reply := map[string]any{"awards": [][]map[string]any{awards}, "extra_awarded": choiceFlags(extras, int(d.LukangExtraCount))}
	if err := c.finishClaim(ctx, scope, stored, reply); err != nil {
		return nil, err
	}
	return json.Marshal(reply)
}

type lukangExtraReply struct {
	Awards [][]map[string]any `json:"awards"`
}

func (c *Child) extraReply(ctx context.Context, scope appevents.MutationScope, awards [][]map[string]any) (json.RawMessage, error) {
	_, extras, err := c.choiceCounts(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence.ID, d.LukangExtraPeriod)
	if err != nil {
		return nil, err
	}
	if awards == nil {
		awards = [][]map[string]any{}
	}
	return json.Marshal(map[string]any{"awards": awards, "extra_awarded": choiceFlags(extras, int(d.LukangExtraCount))})
}

// Treasure serves MID 2992 ACTIVITY_1220_SUMMON. The reply replaces the whole
// details object, so it carries awards, items, record and sx_count.
func (c *Child) Treasure(ctx context.Context, actor identity.ActorContext, times, subType int64, op operation.Context) (map[string]any, error) {
	if c == nil || c.ActivityID != d.Activity1220ID || !c.claimReady() {
		return nil, appevents.ErrUnavailable
	}
	card := false
	switch subType {
	case d.TreasureCrystalSubType:
	case d.TreasureCardSubType:
		card = true
	default:
		return nil, appevents.ErrClaimMalformed
	}
	if times != d.TreasureDrawOne && times != d.TreasureDrawTen {
		return nil, appevents.ErrClaimMalformed
	}
	parameters, err := json.Marshal(map[string]int64{"times": times, "sub_type": subType})
	if err != nil {
		return nil, err
	}
	return c.run(ctx, actor, op, appevents.MutationRequest{
		ActivityID: c.ActivityID, Action: treasureAction, Parameters: parameters,
		ResultSchema: treasureSchema, PolicyVersion: d.PolicyID,
	}, func(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
		return c.treasureBody(ctx, scope, times, card)
	})
}

type treasurePick struct {
	group d.TreasureGroup
	drop  d.TreasureDrop
}

func (c *Child) treasureBody(ctx context.Context, scope appevents.MutationScope, times int64, card bool) (json.RawMessage, error) {
	at := scope.TimedOperation.DecisionAt()
	if !scope.Occurrence.Active(at) {
		return nil, refused("the activity is not running")
	}
	crystal, tickets, err := d.TreasureCost(times, card)
	if err != nil {
		return nil, ruleError(err)
	}
	cost := appi5.MaterialCost{}
	if crystal > 0 {
		cost.Scalars = []appi5.ScalarMaterialCost{{ResourceKey: "crystal", Amount: crystal}}
	}
	if tickets > 0 {
		cost.Stacks = []appi5.StackMaterialCost{{ItemID: d.TreasureTicketItemID, Amount: tickets}}
	}
	total, _, err := c.choiceCounts(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence.ID, d.TreasureDrawPeriod)
	if err != nil {
		return nil, err
	}
	claims, err := c.recentClaims(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence.ID, d.TreasureDrawPeriod, treasurePityReadLimit)
	if err != nil {
		return nil, err
	}
	sxCount := d.TreasureSXCount(drawChoices(claims))
	girlDrawn := false
	picks := make([]treasurePick, 0, times)
	lines := make([]events.RewardLine, 0, times)
	for index := int64(0); index < times; index++ {
		group, err := c.pickTreasureGroup(scope, index, times, sxCount, girlDrawn)
		if err != nil {
			return nil, err
		}
		drop, err := d.TreasurePickDrop(group, drawValue(scope.GrantOperation, "events.wavee10d.treasure.drop/v1", uint64(index)))
		if err != nil {
			return nil, ruleError(err)
		}
		switch group.ID {
		case d.TreasureSXGroup:
			sxCount = 0
			girlDrawn = true
		case d.TreasureNormalGroup:
			sxCount++
			girlDrawn = true
		default:
			sxCount++
		}
		picks = append(picks, treasurePick{group: group, drop: drop})
		if drop.Hero {
			lines = append(lines, events.RewardLine{Kind: events.RewardKindHero, ItemID: drop.ItemID, Amount: 1})
		} else {
			lines = append(lines, events.RewardLine{Kind: events.RewardKindItem, ItemID: drop.ItemID, Amount: drop.Amount})
		}
	}
	stored := make([]appevents.Claim, 0, times)
	for index, pick := range picks {
		claim, inserted, err := c.reserve(ctx, scope, total+int64(index)+1, d.TreasureDrawPeriod, int(pick.group.ID), "treasure-draw")
		if err != nil {
			return nil, err
		}
		if !inserted {
			return nil, refused("the draw is already recorded")
		}
		stored = append(stored, claim)
	}
	awards, err := c.settlePriced(ctx, scope, lines, cost, "treasure-draw", total+1)
	if err != nil {
		return nil, err
	}
	for index, claim := range stored {
		if err := c.finishClaim(ctx, scope, claim, map[string]any{"awards": []map[string]any{awards[index]}}); err != nil {
			return nil, err
		}
	}
	return c.treasureReply(ctx, scope, awards, sxCount)
}

func (c *Child) pickTreasureGroup(scope appevents.MutationScope, ordinal, times, sxCount int64, girlDrawn bool) (d.TreasureGroup, error) {
	if groupID, forced := d.TreasureForcedGroup(ordinal, times, sxCount, girlDrawn); forced {
		group, found := d.TreasureGroupOf(groupID)
		if !found {
			return d.TreasureGroup{}, appevents.ErrClaimMalformed
		}
		return group, nil
	}
	group, err := d.TreasurePickGroup(drawValue(scope.GrantOperation, "events.wavee10d.treasure.group/v1", uint64(ordinal)))
	if err != nil {
		return d.TreasureGroup{}, ruleError(err)
	}
	return group, nil
}

func (c *Child) treasureReply(ctx context.Context, scope appevents.MutationScope, awards []map[string]any, sxCount int64) (json.RawMessage, error) {
	claims, err := c.recentClaims(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence.ID, d.TreasureDrawPeriod, treasurePityReadLimit)
	if err != nil {
		return nil, err
	}
	record, err := recordEntries(claims, treasureRecordLimit)
	if err != nil {
		return nil, err
	}
	if awards == nil {
		awards = []map[string]any{}
	}
	return json.Marshal(map[string]any{
		"awards":   awards,
		"items":    []map[string]any{},
		"record":   record,
		"sx_count": sxCount,
	})
}

// BuyTicket serves MID 3004 ACTIVITY_CONTRACT_BUG_TICKET.
func (c *Child) BuyTicket(ctx context.Context, actor identity.ActorContext, num int64, op operation.Context) (map[string]any, error) {
	if c == nil || c.ActivityID != d.Activity1223ID || !c.claimReady() {
		return nil, appevents.ErrUnavailable
	}
	parameters, err := json.Marshal(map[string]int64{"num": num})
	if err != nil {
		return nil, err
	}
	return c.run(ctx, actor, op, appevents.MutationRequest{
		ActivityID: c.ActivityID, Action: contractAction, Parameters: parameters,
		ResultSchema: contractSchema, PolicyVersion: d.PolicyID,
	}, func(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
		return c.buyTicketBody(ctx, scope, num)
	})
}

func (c *Child) buyTicketBody(ctx context.Context, scope appevents.MutationScope, num int64) (json.RawMessage, error) {
	at := scope.TimedOperation.DecisionAt()
	if !scope.Occurrence.Active(at) {
		return nil, refused("the activity is not running")
	}
	bought, _, err := c.choiceCounts(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence.ID, d.ContractBuyPeriod)
	if err != nil {
		return nil, err
	}
	if err := d.ContractPurchaseAllowed(num, bought); err != nil {
		return nil, ruleError(err)
	}
	for index := int64(0); index < num; index++ {
		_, inserted, err := c.reserve(ctx, scope, bought+index+1, d.ContractBuyPeriod, 1, "contract-ticket")
		if err != nil {
			return nil, err
		}
		if !inserted {
			return nil, refused("the ticket is already recorded")
		}
	}
	lines := []events.RewardLine{{Kind: events.RewardKindItem, ItemID: d.ContractTicketItemID, Amount: num}}
	cost := appi5.MaterialCost{Scalars: []appi5.ScalarMaterialCost{{ResourceKey: "crystal", Amount: d.ContractTicketPrice * num}}}
	awards, err := c.settlePriced(ctx, scope, lines, cost, "contract-ticket", bought+1)
	if err != nil {
		return nil, err
	}
	return json.Marshal(map[string]any{"awards": awards, "buy_times": bought + num})
}

// ContractSummon serves MID 3005 ACTIVITY_CONTRACT_SUMMON: id 1 is one V-Card
// pull outside the guarantees, id 2 is a ten pull that advances them.
func (c *Child) ContractSummon(ctx context.Context, actor identity.ActorContext, summonID int64, op operation.Context) (map[string]any, error) {
	if c == nil || c.ActivityID != d.Activity1223ID || !c.claimReady() {
		return nil, appevents.ErrUnavailable
	}
	if _, err := d.ContractSummonDraws(summonID); err != nil {
		return nil, appevents.ErrClaimMalformed
	}
	parameters, err := json.Marshal(map[string]int64{"id": summonID})
	if err != nil {
		return nil, err
	}
	return c.run(ctx, actor, op, appevents.MutationRequest{
		ActivityID: c.ActivityID, Action: contractSummonAction, Parameters: parameters,
		ResultSchema: contractSummonSchema, PolicyVersion: d.PolicyID,
	}, func(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
		return c.summonContractBody(ctx, scope, summonID)
	})
}

func (c *Child) summonContractBody(ctx context.Context, scope appevents.MutationScope, summonID int64) (json.RawMessage, error) {
	at := scope.TimedOperation.DecisionAt()
	if !scope.Occurrence.Active(at) {
		return nil, refused("the activity is not running")
	}
	draws, err := d.ContractSummonDraws(summonID)
	if err != nil {
		return nil, ruleError(err)
	}
	pity, err := c.loadContractState(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence.ID)
	if err != nil {
		return nil, err
	}
	var picks []d.ContractRow
	if draws == d.ContractSingleDraws {
		row, err := d.ContractSingle(drawValue(scope.GrantOperation, "events.wavee10d.contract.draw/v1", 0))
		if err != nil {
			return nil, ruleError(err)
		}
		picks = []d.ContractRow{row}
	} else {
		var values [d.ContractTenDraws]uint64
		for ordinal := int64(0); ordinal < d.ContractTenDraws; ordinal++ {
			values[ordinal] = drawValue(scope.GrantOperation, "events.wavee10d.contract.draw/v1", uint64(ordinal))
		}
		rows, advanced, err := d.ContractTenDraw(pity, values)
		if err != nil {
			return nil, ruleError(err)
		}
		picks = rows
		pity = advanced
	}
	if err := c.saveContractState(ctx, scope, pity); err != nil {
		return nil, err
	}
	lines := make([]events.RewardLine, 0, len(picks))
	for _, row := range picks {
		kind := events.RewardKindItem
		if row.Rarity <= 3 {
			kind = events.RewardKindHero
		}
		lines = append(lines, events.RewardLine{Kind: kind, ItemID: row.ItemID, Amount: row.Num})
	}
	cost := appi5.MaterialCost{Stacks: []appi5.StackMaterialCost{{ItemID: d.ContractTicketItemID, Amount: draws}}}
	awards, err := c.settlePriced(ctx, scope, lines, cost, contractSummonAction, summonID)
	if err != nil {
		return nil, err
	}
	if awards == nil {
		awards = []map[string]any{}
	}
	bought, _, err := c.choiceCounts(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence.ID, d.ContractBuyPeriod)
	if err != nil {
		return nil, err
	}
	return json.Marshal(map[string]any{
		"awards":    awards,
		"items":     []map[string]any{},
		"base_info": d.ContractDetails(bought, pity.UpCount),
	})
}

// loadContractState reads the one pity row of the occurrence; an absent row is
// the fresh pair.
func (c *Child) loadContractState(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrenceID int64) (d.ContractPity, error) {
	var pity d.ContractPity
	claim, err := c.Claims.ClaimTx(ctx, q, int64(playerID), occurrenceID, contractStateTier, contractStatePeriod)
	if err != nil {
		return d.ContractPity{}, err
	}
	if claim == nil || len(claim.AwardBody) == 0 {
		return d.ContractPity{}, nil
	}
	if err := payload.Decode("player_event_claims", claim.PayloadVersion, claim.AwardBody, &pity); err != nil {
		return d.ContractPity{}, err
	}
	return d.ContractNormalized(pity), nil
}

// saveContractState writes the pity pair before the ticket debit and the
// awards, so the row lock is taken ahead of every i5 write.
func (c *Child) saveContractState(ctx context.Context, scope appevents.MutationScope, pity d.ContractPity) error {
	body, version, err := payload.Encode(d.ContractNormalized(pity))
	if err != nil {
		return err
	}
	claim, err := c.Claims.ClaimTx(ctx, scope.Tx, int64(scope.Actor.PlayerID), scope.Occurrence.ID, contractStateTier, contractStatePeriod)
	if err != nil {
		return err
	}
	if claim == nil {
		_, _, err = c.Entitlements.Claims.InsertClaimTx(ctx, scope.Tx, appevents.Claim{
			PlayerID: int64(scope.Actor.PlayerID), OccurrenceID: scope.Occurrence.ID, Tier: contractStateTier,
			Period: contractStatePeriod, Choice: 1, ClaimedAt: scope.TimedOperation.DecisionAt().UTC(),
			GrantReceipt: claimBusinessKey(scope, "contract-state", contractStateTier),
			AwardBody:    body, PayloadVersion: version,
		})
		return err
	}
	claim.PayloadVersion = version
	return c.Entitlements.Claims.UpdateClaimReplyTx(ctx, scope.Tx, *claim, body)
}

// settleLukang prices one 1207 draw. The first draw is free, so it takes the
// free GrantLines path; a priced draw follows the E10C composition: roster
// first, then either a plain debit when no fungible line remains or one i5
// union that closes the crystal debit and the fungible grant locks together.
func (c *Child) settleLukang(ctx context.Context, scope appevents.MutationScope, lines []events.RewardLine, cost int64, label string, key int64) ([]map[string]any, error) {
	if cost == 0 {
		return c.Entitlements.Grant.GrantLines(ctx, scope.Tx, scope.Actor, scope.GrantOperation, &scope.Occurrence,
			lines, scope.ContentRevision, claimBusinessKey(scope, label, key))
	}
	return c.settlePriced(ctx, scope, lines, appi5.MaterialCost{
		Scalars: []appi5.ScalarMaterialCost{{ResourceKey: "crystal", Amount: cost}},
	}, label, key)
}

// settlePriced resolves the hero lines first and settles the non-empty cost
// with one debit or one i5 debit+grant union.
func (c *Child) settlePriced(ctx context.Context, scope appevents.MutationScope, lines []events.RewardLine, cost appi5.MaterialCost, label string, key int64) ([]map[string]any, error) {
	if len(cost.Scalars) == 0 && len(cost.Stacks) == 0 {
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
	exchange := c.Entitlements.Grant.Exchange
	if exchange == nil {
		return nil, appevents.ErrUnavailable
	}
	prepared, err := exchange.PrepareMaterialExchangeGrantTx(ctx, scope.Tx, scope.Actor, appi5.MaterialExchangeRequest{
		Cost: cost,
		Restoration: grant.Plan{
			PlayerID: scope.Actor.PlayerID,
			Source: grant.SourceIdentity{
				Domain: "events", Operation: label, BusinessKey: claimBusinessKey(scope, label, key),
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

func (c *Child) run(ctx context.Context, actor identity.ActorContext, op operation.Context, request appevents.MutationRequest, body appevents.MutationBody) (map[string]any, error) {
	raw, err := c.Mutations.Run(ctx, actor, op, request, body)
	if err != nil {
		return nil, err
	}
	var reply map[string]any
	if err := json.Unmarshal(raw, &reply); err != nil {
		return nil, err
	}
	return reply, nil
}

// choiceCounts counts the claims of one period: the total and per-choice
// rows. The period-filtered aggregate never walks the player's earlier claim
// history, so a long history cannot truncate a count at a page boundary.
func (c *Child) choiceCounts(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrenceID int64, period string) (int64, map[int]int64, error) {
	return c.Claims.ClaimChoiceCountsTx(ctx, q, int64(playerID), occurrenceID, period)
}

func (c *Child) recentClaims(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrenceID int64, period string, limit int) ([]appevents.Claim, error) {
	return c.Claims.RecentClaimsTx(ctx, q, int64(playerID), occurrenceID, period, limit)
}

// reserve inserts one new claim row with no body yet. An existing row is
// returned so an idempotent action answers its stored reply.
func (c *Child) reserve(ctx context.Context, scope appevents.MutationScope, tier int64, period string, choice int, label string) (appevents.Claim, bool, error) {
	claim := appevents.Claim{
		PlayerID: int64(scope.Actor.PlayerID), OccurrenceID: scope.Occurrence.ID, Tier: tier,
		Period: period, Choice: choice, ClaimedAt: scope.TimedOperation.DecisionAt().UTC(),
		GrantReceipt: claimBusinessKey(scope, label, tier),
	}
	return c.Entitlements.Claims.InsertClaimTx(ctx, scope.Tx, claim)
}

func (c *Child) finishClaim(ctx context.Context, scope appevents.MutationScope, claim appevents.Claim, reply map[string]any) error {
	body, err := json.Marshal(reply)
	if err != nil {
		return err
	}
	claim.PayloadVersion = 1
	return c.Entitlements.Claims.UpdateClaimReplyTx(ctx, scope.Tx, claim, body)
}

func choiceFlags(byChoice map[int]int64, size int) []int64 {
	flags := make([]int64, size)
	if byChoice == nil {
		return flags
	}
	for choice := range byChoice {
		if choice >= 1 && choice <= size {
			flags[choice-1] = 1
		}
	}
	return flags
}

func drawChoices(claims []appevents.Claim) []int64 {
	choices := make([]int64, 0, len(claims))
	for _, claim := range claims {
		choices = append(choices, int64(claim.Choice))
	}
	return choices
}

func recordEntries(claims []appevents.Claim, limit int) ([]map[string]any, error) {
	entries := make([]map[string]any, 0, limit)
	for _, claim := range claims {
		if len(entries) >= limit {
			break
		}
		if len(claim.AwardBody) == 0 {
			continue
		}
		var body struct {
			Awards []map[string]any `json:"awards"`
		}
		if err := json.Unmarshal(claim.AwardBody, &body); err != nil {
			return nil, err
		}
		for _, award := range body.Awards {
			if len(entries) >= limit {
				break
			}
			entries = append(entries, map[string]any{"time": claim.ClaimedAt.Unix(), "award": award})
		}
	}
	return entries, nil
}

func claimBusinessKey(scope appevents.MutationScope, label string, key int64) string {
	return fmt.Sprintf("event:%d:%d:%s:%d:%s", scope.Occurrence.ID, int64(scope.Actor.PlayerID), label, key,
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

// SettleMinigameTx settles nothing: every draw and purchase grants at once.
func (c *Child) SettleMinigameTx(ctx context.Context, t tx.Tx, occurrence events.Occurrence, at time.Time) error {
	if c == nil || !c.detailsReady() || t == nil || occurrence.ID <= 0 || at.IsZero() || occurrence.ActivityID != c.ActivityID {
		return appevents.ErrUnavailable
	}
	return nil
}

// PurgeMinigameTx deletes nothing: the activities keep no state table.
func (c *Child) PurgeMinigameTx(context.Context, tx.Tx, time.Time, int) (int64, error) {
	return 0, nil
}

// Module is one activity's EA-17 registration.
func Module(child *Child) appevents.Module {
	return appevents.Module{
		ActivityID: child.ActivityID,
		Archetype:  events.ArchetypeMinigame,
		Details:    child,
		Minigame:   child,
		Catalogue:  child,
	}
}

var (
	_ appevents.ActivityDetailBuilder      = (*Child)(nil)
	_ appevents.ExactActivityDetailBuilder = (*Child)(nil)
	_ appevents.MinigameChild              = (*Child)(nil)
	_ appevents.CatalogueReadiness         = (*Child)(nil)
)
