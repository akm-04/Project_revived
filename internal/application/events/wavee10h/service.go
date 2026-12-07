// Package wavee10h applies the two Wave E10H activities on the shared event
// foundation: 1075 Firework Display (dedicated MIDs 1328 send and 1329 photo)
// and 1089 Lantern Festival Yuanxiao Cooking (dedicated MIDs 1552 start and
// 1553 finish). Every mutation runs through the shared MutationRunner, so the
// operation receipt, the exact definition revision and the pinned catalogue
// answer a replay before any rule runs. Progress and the small mutable pot and
// firework queues live in the shared claim ledger, so the package adds no
// table of its own.
package wavee10h

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"time"

	appevents "gxb.local/backend/v2/internal/application/events"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/domain/combat"
	"gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/wavee10h"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/domain/itemsenergy"
	"gxb.local/backend/v2/internal/domain/modes"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/payload"
	"gxb.local/backend/v2/internal/foundation/tx"
)

const (
	fireworkSendAction   = "firework-send"
	fireworkSendSchema   = "gxb.events.wavee10h.firework_send.v1"
	fireworkPhotoAction  = "firework-photo"
	fireworkPhotoSchema  = "gxb.events.wavee10h.firework_photo.v1"
	yuanxiaoStartAction  = "yuanxiao-start"
	yuanxiaoStartSchema  = "gxb.events.wavee10h.yuanxiao_start.v1"
	yuanxiaoFinishAction = "yuanxiao-finish"
	yuanxiaoFinishSchema = "gxb.events.wavee10h.yuanxiao_finish.v1"

	yuanxiaoPotTier             int64 = 1
	fireworkStateTier           int64 = 1
	fireworkStateChoice               = 1
	yuanxiaoPotChoice                 = 1
	fireworkSuccessChoiceOffset       = 5
)

// Claims reads and writes the shared claim ledger of one occurrence and period.
type Claims interface {
	ClaimTx(context.Context, tx.Queryer, int64, int64, int64, string) (*appevents.Claim, error)
	InsertClaimTx(context.Context, tx.Tx, appevents.Claim) (appevents.Claim, bool, error)
	UpdateClaimReplyTx(context.Context, tx.Tx, appevents.Claim, json.RawMessage) error
	PlayerPeriodClaimCountsTx(context.Context, tx.Queryer, int64, int64, string, int) (map[int64]int64, error)
	ClaimCountsByAwardTx(context.Context, tx.Queryer, int64, int64) (map[int64]int64, error)
	RecentOccurrencePeriodClaimsTx(context.Context, tx.Queryer, int64, string, int) ([]appevents.Claim, error)
	OccurrencePeriodChoiceCountsTx(context.Context, tx.Queryer, int64, string) (map[int64]int64, error)
	OccurrencePeriodPlayersTx(context.Context, tx.Queryer, int64, string) ([]int64, error)
}

// Gifts expands one gift row of the caller-pinned content revision. Lines rolls
// the gift's random drop groups from the caller's deterministic stream.
type Gifts interface {
	GiftTxAtRevision(context.Context, tx.Queryer, string, int64) ([]events.RewardLine, bool, error)
	GiftLinesTxAtRevision(context.Context, tx.Queryer, string, int64, itemsenergy.UniformSource) ([]events.RewardLine, bool, error)
}

// Names reads the player display name the firework announcement formats.
type Names interface {
	PlayerNamesTx(context.Context, tx.Queryer, []int64) (map[int64]string, error)
}

// Child is one Wave E10H activity. Mutations is a pointer so composition can
// attach the shared runner after the module list exists.
type Child struct {
	ActivityID   int64
	Claims       Claims
	Gifts        Gifts
	Names        Names
	Costs        appi5.TxMaterialCostDebiter
	Entitlements appevents.Entitlements
	Mutations    *appevents.MutationRunner
}

func (c *Child) detailsReady() bool {
	if c == nil || c.Claims == nil {
		return false
	}
	if c.ActivityID == d.ActivityFireworkID {
		return c.Names != nil
	}
	return c.ActivityID == d.ActivityYuanxiaoID
}

func (c *Child) claimReady() bool {
	return c != nil && c.detailsReady() && c.Gifts != nil && c.Entitlements.Claims != nil &&
		c.Entitlements.Grant.Grants != nil && c.Mutations != nil
}

func (c *Child) sendReady() bool {
	return c != nil && c.ActivityID == d.ActivityFireworkID && c.Claims != nil && c.Names != nil &&
		c.Gifts != nil && c.Entitlements.Claims != nil && c.Entitlements.Grant.Grants != nil &&
		c.Costs != nil && c.Mutations != nil
}

func (c *Child) cookReady() bool {
	return c != nil && c.ActivityID == d.ActivityYuanxiaoID && c.Claims != nil &&
		c.Entitlements.Claims != nil && c.Entitlements.Grant.Grants != nil && c.Mutations != nil
}

// DetailsTx builds the MID 229 details object from indexed reads only.
func (c *Child) DetailsTx(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, at time.Time) (map[string]any, error) {
	if !c.detailsReady() || q == nil || !playerID.Valid() || occurrence.ID <= 0 || at.IsZero() || occurrence.ActivityID != c.ActivityID {
		return nil, appevents.ErrUnavailable
	}
	if c.ActivityID == d.ActivityFireworkID {
		return c.fireworkDetails(ctx, q, playerID, occurrence, at)
	}
	return c.yuanxiaoDetails(ctx, q, playerID, occurrence, at)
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

// CheckCatalogueTx is the pinned-catalogue gate. Every gift the activity can
// pay must expand from the caller's exact content revision; the yuanxiao gifts
// carry random drop groups, so a fixed presence stream proves the row and its
// dropbox exist without freezing the reward.
func (c *Child) CheckCatalogueTx(ctx context.Context, q tx.Queryer, activityID int64, revision string) error {
	if c == nil || q == nil || activityID != c.ActivityID || revision == "" || c.Gifts == nil {
		return appevents.ErrCatalogueMissing
	}
	switch activityID {
	case d.ActivityFireworkID:
		for _, giftID := range append(d.FireworkShopGiftIDs(), d.FireworkFeverGiftIDs()...) {
			lines, found, err := c.Gifts.GiftTxAtRevision(ctx, q, revision, giftID)
			if err != nil {
				return err
			}
			if !found || len(lines) == 0 {
				return appevents.ErrCatalogueMissing
			}
		}
		return nil
	case d.ActivityYuanxiaoID:
		for _, giftID := range d.YuanxiaoGiftIDs() {
			lines, found, err := c.Gifts.GiftLinesTxAtRevision(ctx, q, revision, giftID, combat.NewStream([32]byte{}))
			if err != nil {
				return err
			}
			if !found || len(lines) == 0 {
				return appevents.ErrCatalogueMissing
			}
		}
		return nil
	default:
		return appevents.ErrCatalogueMissing
	}
}

// FireworkSend serves MID 1328 FIREWORK_SEND. The request is
// {fire_type, fire_num}; the reply is {details}.
func (c *Child) FireworkSend(ctx context.Context, actor identity.ActorContext, fireworkType, amount int64, op operation.Context) (map[string]any, error) {
	if !c.sendReady() || !actor.PlayerID.Valid() {
		return nil, appevents.ErrUnavailable
	}
	if _, err := d.FireworkSendAllowed(fireworkType, amount); err != nil {
		return nil, ruleError(err)
	}
	parameters, err := json.Marshal(map[string]int64{"fire_type": fireworkType, "fire_num": amount})
	if err != nil {
		return nil, err
	}
	raw, err := c.Mutations.Run(ctx, actor, op, appevents.MutationRequest{
		ActivityID: c.ActivityID, Action: fireworkSendAction, Parameters: parameters,
		ResultSchema: fireworkSendSchema, PolicyVersion: d.PolicyID,
	}, func(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
		return c.fireworkSendBody(ctx, scope, fireworkType, amount)
	})
	if err != nil {
		return nil, err
	}
	return decodeReply(raw)
}

// FireworkTakePhoto serves MID 1329 FIREWORK_TAKE_PHOTO. The request is
// {fire_id, fire_times}; the reply is {details, is_succ}.
func (c *Child) FireworkTakePhoto(ctx context.Context, actor identity.ActorContext, fireID int64, times []float64, op operation.Context) (map[string]any, error) {
	if !c.sendReady() || !actor.PlayerID.Valid() {
		return nil, appevents.ErrUnavailable
	}
	if fireID <= 0 || len(times) == 0 || len(times) > 5 {
		return nil, appevents.ErrClaimMalformed
	}
	parameters, err := json.Marshal(map[string]any{"fire_id": fireID, "fire_times": times})
	if err != nil {
		return nil, err
	}
	raw, err := c.Mutations.Run(ctx, actor, op, appevents.MutationRequest{
		ActivityID: c.ActivityID, Action: fireworkPhotoAction, Parameters: parameters,
		ResultSchema: fireworkPhotoSchema, PolicyVersion: d.PolicyID,
	}, func(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
		return c.fireworkPhotoBody(ctx, scope, fireID, times)
	})
	if err != nil {
		return nil, err
	}
	return decodeReply(raw)
}

// YuanxiaoStartCook serves MID 1552 YUANXIAO_START_COOK. The request is
// {index}; the reply is {times, pots}.
func (c *Child) YuanxiaoStartCook(ctx context.Context, actor identity.ActorContext, index int64, op operation.Context) (map[string]any, error) {
	if !c.cookReady() || !actor.PlayerID.Valid() {
		return nil, appevents.ErrUnavailable
	}
	if err := d.YuanxiaoPotIndex(index); err != nil {
		return nil, ruleError(err)
	}
	parameters, err := json.Marshal(map[string]int64{"index": index})
	if err != nil {
		return nil, err
	}
	raw, err := c.Mutations.Run(ctx, actor, op, appevents.MutationRequest{
		ActivityID: c.ActivityID, Action: yuanxiaoStartAction, Parameters: parameters,
		ResultSchema: yuanxiaoStartSchema, PolicyVersion: d.PolicyID,
	}, func(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
		return c.yuanxiaoStartBody(ctx, scope, index)
	})
	if err != nil {
		return nil, err
	}
	return decodeReply(raw)
}

// YuanxiaoFinishCook serves MID 1553 YUANXIAO_FINISH_COOK. The request is
// {index}; the reply is {pots}.
func (c *Child) YuanxiaoFinishCook(ctx context.Context, actor identity.ActorContext, index int64, op operation.Context) (map[string]any, error) {
	if !c.cookReady() || !actor.PlayerID.Valid() {
		return nil, appevents.ErrUnavailable
	}
	if err := d.YuanxiaoPotIndex(index); err != nil {
		return nil, ruleError(err)
	}
	parameters, err := json.Marshal(map[string]int64{"index": index})
	if err != nil {
		return nil, err
	}
	raw, err := c.Mutations.Run(ctx, actor, op, appevents.MutationRequest{
		ActivityID: c.ActivityID, Action: yuanxiaoFinishAction, Parameters: parameters,
		ResultSchema: yuanxiaoFinishSchema, PolicyVersion: d.PolicyID,
	}, func(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
		return c.yuanxiaoFinishBody(ctx, scope, index)
	})
	if err != nil {
		return nil, err
	}
	return decodeReply(raw)
}

func (c *Child) fireworkSendBody(ctx context.Context, scope appevents.MutationScope, fireworkType, amount int64) (json.RawMessage, error) {
	at := scope.TimedOperation.DecisionAt()
	if !scope.Occurrence.Active(at) {
		return nil, refused("the activity is not running")
	}
	firework, err := d.FireworkSendAllowed(fireworkType, amount)
	if err != nil {
		return nil, ruleError(err)
	}
	state, err := c.readFireworkState(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence.ID)
	if err != nil {
		return nil, err
	}
	heatBefore, err := c.fireworkHeat(ctx, scope.Tx, scope.Occurrence.ID)
	if err != nil {
		return nil, err
	}
	sentToday := state.sentToday(at)
	if _, err := c.Costs.DebitMaterialCostTx(ctx, scope.Tx, scope.Actor.PlayerID,
		appi5.MaterialCost{Stacks: []appi5.StackMaterialCost{{ItemID: firework.ItemID, Amount: amount}}}, scope.GrantOperation); err != nil {
		return nil, err
	}
	sendCounts, err := c.periodCounts(ctx, scope.Tx, int64(scope.Actor.PlayerID), scope.Occurrence.ID, d.FireworkSendPeriod, 64)
	if err != nil {
		return nil, err
	}
	ordinal := sumCounts(sendCounts)
	for index := int64(0); index < amount; index++ {
		tier := ordinal + index + 1
		if _, _, err := c.Claims.InsertClaimTx(ctx, scope.Tx, appevents.Claim{
			PlayerID: int64(scope.Actor.PlayerID), OccurrenceID: scope.Occurrence.ID, Tier: tier,
			Period: d.FireworkSendPeriod, Choice: int(firework.ID), ClaimedAt: at.UTC(),
			GrantReceipt: claimReceipt(scope.Occurrence.ID, int64(scope.Actor.PlayerID), d.FireworkSendPeriod, tier),
		}); err != nil {
			return nil, err
		}
	}
	state.Day = modes.Day(at)
	state.SentUnitsToday = sentToday + amount
	if err := c.saveFireworkState(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence.ID, at, state); err != nil {
		return nil, err
	}
	if err := c.grantFeverLevels(ctx, scope, heatBefore, heatBefore+firework.Fever*amount); err != nil {
		return nil, err
	}
	details, err := c.fireworkDetails(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence, at)
	if err != nil {
		return nil, err
	}
	return json.Marshal(map[string]any{"details": details})
}

// fireworkHeat is the server-wide heat: every player's send claims in the
// occurrence, weighted by firework type.
func (c *Child) fireworkHeat(ctx context.Context, q tx.Queryer, occurrenceID int64) (int64, error) {
	units, err := c.Claims.OccurrencePeriodChoiceCountsTx(ctx, q, occurrenceID, d.FireworkSendPeriod)
	if err != nil {
		return 0, err
	}
	return d.FireworkFever(units), nil
}

// grantFeverLevels pays the heat packs of every level this send crossed to
// every player who has launched in the occurrence (FIREWORK_RULE_TEXT rule 5).
// The per-recipient business key makes each level at-most-once. The client
// shows only the next level's pack and sends no claim for it.
func (c *Child) grantFeverLevels(ctx context.Context, scope appevents.MutationScope, before, after int64) error {
	oldLevel, newLevel := d.FireworkLevel(before), d.FireworkLevel(after)
	if newLevel <= oldLevel {
		return nil
	}
	participants, err := c.Claims.OccurrencePeriodPlayersTx(ctx, scope.Tx, scope.Occurrence.ID, d.FireworkSendPeriod)
	if err != nil {
		return err
	}
	for _, row := range d.FireworkFeverLevels {
		if row.GiftID <= 0 || row.ID <= oldLevel || row.ID > newLevel {
			continue
		}
		lines, found, err := c.Gifts.GiftTxAtRevision(ctx, scope.Tx, scope.ContentRevision, row.GiftID)
		if err != nil {
			return err
		}
		if !found || len(lines) == 0 {
			return appevents.ErrCatalogueMissing
		}
		for _, participantID := range participants {
			recipient := identity.ActorContext{PlayerID: identity.PlayerID(participantID), LogicalServerID: scope.Actor.LogicalServerID}
			businessKey := fmt.Sprintf("events:e10h:%d:%d:firework-level:%d", scope.Occurrence.ID, participantID, row.ID)
			if _, err := c.Entitlements.Grant.GrantLines(ctx, scope.Tx, recipient, scope.GrantOperation, &scope.Occurrence, lines, scope.ContentRevision, businessKey); err != nil {
				return err
			}
		}
	}
	return nil
}

func (c *Child) fireworkPhotoBody(ctx context.Context, scope appevents.MutationScope, fireID int64, times []float64) (json.RawMessage, error) {
	at := scope.TimedOperation.DecisionAt()
	if !scope.Occurrence.Active(at) {
		return nil, refused("the activity is not running")
	}
	state, err := c.readFireworkState(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence.ID)
	if err != nil {
		return nil, err
	}
	fire, found, err := c.sharedFirework(ctx, scope.Tx, scope.Occurrence.ID, fireID, at)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, refused("the firework is no longer in the sky")
	}
	firework, known := d.FireworkTypeOf(fire.fireType)
	if !known {
		return nil, appevents.ErrUnavailable
	}
	dayPeriod := appevents.GameDayPeriod(at)
	attempts, err := c.periodCounts(ctx, scope.Tx, int64(scope.Actor.PlayerID), scope.Occurrence.ID, dayPeriod, 64)
	if err != nil {
		return nil, err
	}
	attemptCount := sumCounts(attempts)
	if d.FireworkRemainingPhotos(state.sentToday(at), attemptCount) <= 0 {
		return nil, refused("no photo chances are left today")
	}
	success := d.PhotoSucceeded(firework, times)
	attemptTier := attemptCount + 1
	if _, _, err := c.Claims.InsertClaimTx(ctx, scope.Tx, appevents.Claim{
		PlayerID: int64(scope.Actor.PlayerID), OccurrenceID: scope.Occurrence.ID, Tier: attemptTier,
		Period: dayPeriod, Choice: int(firework.ID), ClaimedAt: at.UTC(),
		GrantReceipt: claimReceipt(scope.Occurrence.ID, int64(scope.Actor.PlayerID), dayPeriod, attemptTier),
	}); err != nil {
		return nil, err
	}
	if success {
		successCounts, err := c.periodCounts(ctx, scope.Tx, int64(scope.Actor.PlayerID), scope.Occurrence.ID, d.FireworkPhotoPeriod, 64)
		if err != nil {
			return nil, err
		}
		successTier := sumCounts(successCounts) + 1
		if _, _, err := c.Claims.InsertClaimTx(ctx, scope.Tx, appevents.Claim{
			PlayerID: int64(scope.Actor.PlayerID), OccurrenceID: scope.Occurrence.ID, Tier: successTier,
			Period: d.FireworkPhotoPeriod, Choice: int(firework.ID) + fireworkSuccessChoiceOffset, ClaimedAt: at.UTC(),
			GrantReceipt: claimReceipt(scope.Occurrence.ID, int64(scope.Actor.PlayerID), d.FireworkPhotoPeriod, successTier),
		}); err != nil {
			return nil, err
		}
	}
	details, err := c.fireworkDetails(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence, at)
	if err != nil {
		return nil, err
	}
	return json.Marshal(map[string]any{"details": details, "is_succ": success})
}

func (c *Child) yuanxiaoStartBody(ctx context.Context, scope appevents.MutationScope, index int64) (json.RawMessage, error) {
	at := scope.TimedOperation.DecisionAt()
	if !scope.Occurrence.Active(at) {
		return nil, refused("the activity is not running")
	}
	if err := d.YuanxiaoPotIndex(index); err != nil {
		return nil, ruleError(err)
	}
	pot, err := c.readPotStart(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence.ID, index)
	if err != nil {
		return nil, err
	}
	if pot != 0 {
		return nil, refused("the pot is already cooking")
	}
	dayPeriod := appevents.GameDayPeriod(at)
	starts, err := c.periodCounts(ctx, scope.Tx, int64(scope.Actor.PlayerID), scope.Occurrence.ID, dayPeriod, 64)
	if err != nil {
		return nil, err
	}
	startedToday := sumCounts(starts)
	if startedToday >= d.YuanxiaoDailyTimes {
		return nil, refused("no raw yuanxiao are left today")
	}
	if _, _, err := c.Claims.InsertClaimTx(ctx, scope.Tx, appevents.Claim{
		PlayerID: int64(scope.Actor.PlayerID), OccurrenceID: scope.Occurrence.ID, Tier: startedToday + 1,
		Period: dayPeriod, Choice: int(index), ClaimedAt: at.UTC(),
		GrantReceipt: claimReceipt(scope.Occurrence.ID, int64(scope.Actor.PlayerID), dayPeriod, startedToday+1),
	}); err != nil {
		return nil, err
	}
	if err := c.savePotStart(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence.ID, index, at.Unix(), at); err != nil {
		return nil, err
	}
	pots, err := c.readPotStarts(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence.ID)
	if err != nil {
		return nil, err
	}
	return json.Marshal(map[string]any{"times": d.YuanxiaoTimes(startedToday + 1), "pots": d.YuanxiaoPots(pots)})
}

func (c *Child) yuanxiaoFinishBody(ctx context.Context, scope appevents.MutationScope, index int64) (json.RawMessage, error) {
	at := scope.TimedOperation.DecisionAt()
	if !scope.Occurrence.Active(at) {
		return nil, refused("the activity is not running")
	}
	if err := d.YuanxiaoPotIndex(index); err != nil {
		return nil, ruleError(err)
	}
	start, err := c.readPotStart(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence.ID, index)
	if err != nil {
		return nil, err
	}
	if start == 0 {
		return nil, refused("the pot is empty")
	}
	if !d.YuanxiaoCookReady(start, at.Unix()) {
		return nil, refused("the yuanxiao is not ready yet")
	}
	if err := c.savePotStart(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence.ID, index, 0, at); err != nil {
		return nil, err
	}
	lines := []events.RewardLine{{Kind: events.RewardKindItem, ItemID: d.YuanxiaoItemID, Amount: 1}}
	businessKey := fmt.Sprintf("events:e10h:%d:%d:yuanxiao-finish:%d:%d", scope.Occurrence.ID, int64(scope.Actor.PlayerID), index, start)
	if _, err := c.Entitlements.Grant.GrantLines(ctx, scope.Tx, scope.Actor, scope.GrantOperation, &scope.Occurrence, lines, scope.ContentRevision, businessKey); err != nil {
		return nil, err
	}
	pots, err := c.readPotStarts(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence.ID)
	if err != nil {
		return nil, err
	}
	return json.Marshal(map[string]any{"pots": d.YuanxiaoPots(pots)})
}

// ClaimRewardTx is the MID 231 arm: 1075 redeems one shop row with its
// Firework Tickets and 1089 feeds one cooked yuanxiao to a girl.
func (c *Child) ClaimRewardTx(ctx context.Context, scope appevents.MutationScope, request appevents.RewardRequest) (appevents.ClaimResult, error) {
	if !c.claimReady() || scope.Tx == nil || scope.Occurrence.ID <= 0 || request.ActivityID != c.ActivityID || len(request.ChoiceIDs) > 0 {
		return appevents.ClaimResult{}, appevents.ErrUnavailable
	}
	if c.ActivityID == d.ActivityFireworkID {
		return c.claimFireworkShop(ctx, scope, request)
	}
	return c.claimYuanxiaoAward(ctx, scope, request)
}

func (c *Child) claimFireworkShop(ctx context.Context, scope appevents.MutationScope, request appevents.RewardRequest) (appevents.ClaimResult, error) {
	row, known := d.FireworkShopRowOf(request.AwardID)
	if !known {
		return appevents.ClaimResult{}, appevents.ErrClaimMalformed
	}
	playerID := int64(scope.Actor.PlayerID)
	purchases, err := c.Claims.ClaimCountsByAwardTx(ctx, scope.Tx, playerID, scope.Occurrence.ID)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	purchasedByRow := shopPurchases(purchases)
	tickets, err := c.fireworkTickets(ctx, scope.Tx, playerID, scope.Occurrence.ID, purchasedByRow)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	if err := d.FireworkShopPurchaseAllowed(row, purchasedByRow[row.ID], tickets); err != nil {
		return appevents.ClaimResult{}, ruleError(err)
	}
	ordinal := int64(1)
	for _, count := range purchasedByRow {
		ordinal += count
	}
	entitlement := appevents.Entitlement{
		RowID: d.FireworkShopTierBase + row.ID, Period: d.FireworkShopPeriodPrefix + strconv.FormatInt(ordinal, 10), Choice: 1,
	}
	result, err := c.Entitlements.ClaimTx(ctx, scope, entitlement, func(ctx context.Context, read appevents.RewardReadScope) ([]events.RewardLine, error) {
		lines, found, err := c.Gifts.GiftTxAtRevision(ctx, read.Query, read.ContentRevision, row.GiftID)
		if err != nil {
			return nil, err
		}
		if !found || len(lines) == 0 {
			return nil, appevents.ErrCatalogueMissing
		}
		return lines, nil
	})
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	return appevents.ClaimResult{Awards: result.Awards}, nil
}

func (c *Child) claimYuanxiaoAward(ctx context.Context, scope appevents.MutationScope, request appevents.RewardRequest) (appevents.ClaimResult, error) {
	award, known := d.YuanxiaoAwardOf(request.AwardID)
	if !known {
		return appevents.ClaimResult{}, appevents.ErrClaimMalformed
	}
	playerID := int64(scope.Actor.PlayerID)
	eaten, err := c.periodCounts(ctx, scope.Tx, playerID, scope.Occurrence.ID, d.YuanxiaoEatPeriod, 64)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	entitlement := appevents.Entitlement{
		RowID: d.YuanxiaoEatTierBase + sumCounts(eaten) + 1, Period: d.YuanxiaoEatPeriod, Choice: int(award.ID),
	}
	cost := appi5.MaterialCost{Stacks: []appi5.StackMaterialCost{{ItemID: d.YuanxiaoItemID, Amount: 1}}}
	result, err := c.Entitlements.ClaimPurchaseTx(ctx, scope, entitlement, cost, func(ctx context.Context, read appevents.RewardReadScope) ([]events.RewardLine, error) {
		lines, found, err := c.Gifts.GiftLinesTxAtRevision(ctx, read.Query, read.ContentRevision, award.GiftID, read.Stream)
		if err != nil {
			return nil, err
		}
		if !found || len(lines) == 0 {
			return nil, appevents.ErrCatalogueMissing
		}
		return lines, nil
	})
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	return appevents.ClaimResult{Awards: result.Awards}, nil
}

func (c *Child) fireworkDetails(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, at time.Time) (map[string]any, error) {
	playerKey := int64(playerID)
	state, err := c.readFireworkState(ctx, q, playerID, occurrence.ID)
	if err != nil {
		return nil, err
	}
	units, err := c.periodCounts(ctx, q, playerKey, occurrence.ID, d.FireworkSendPeriod, 64)
	if err != nil {
		return nil, err
	}
	successes, err := c.periodCounts(ctx, q, playerKey, occurrence.ID, d.FireworkPhotoPeriod, 64)
	if err != nil {
		return nil, err
	}
	attempts, err := c.periodCounts(ctx, q, playerKey, occurrence.ID, appevents.GameDayPeriod(at), 64)
	if err != nil {
		return nil, err
	}
	purchases, err := c.Claims.ClaimCountsByAwardTx(ctx, q, playerKey, occurrence.ID)
	if err != nil {
		return nil, err
	}
	purchasedByRow := shopPurchases(purchases)
	successByType := photoSuccesses(successes)
	launches, err := c.sharedFireworks(ctx, q, occurrence.ID, at)
	if err != nil {
		return nil, err
	}
	names := c.fireworkPlayerNames(ctx, q, launches)
	fires := make([]any, 0, len(launches))
	for _, launch := range launches {
		fires = append(fires, map[string]any{
			"fire_id": launch.fireID, "fire_type": launch.fireType, "player_name": names[launch.playerID],
		})
	}
	fever, err := c.fireworkHeat(ctx, q, occurrence.ID)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"exchange_ticket": d.FireworkTicketBalance(units, successByType, purchasedByRow),
		"exchange_times":  d.FireworkExchangeTimes(purchasedByRow),
		"photo_times":     d.FireworkPhotoTimes(state.sentToday(at), sumCounts(attempts)),
		"lev":             d.FireworkLevel(fever),
		"fever":           fever,
		"fires":           fires,
	}, nil
}

func (c *Child) yuanxiaoDetails(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, at time.Time) (map[string]any, error) {
	starts, err := c.readPotStarts(ctx, q, playerID, occurrence.ID)
	if err != nil {
		return nil, err
	}
	started, err := c.periodCounts(ctx, q, int64(playerID), occurrence.ID, appevents.GameDayPeriod(at), 64)
	if err != nil {
		return nil, err
	}
	return map[string]any{"times": d.YuanxiaoTimes(sumCounts(started)), "pots": d.YuanxiaoPots(starts)}, nil
}

// fireworkStateEntry and the two legacy fields below decode state rows that
// an earlier build wrote when one player carried the whole firework queue. The
// sky is now shared, so new rows leave them empty.
type fireworkStateEntry struct {
	FireID   int64 `json:"fire_id"`
	FireType int64 `json:"fire_type"`
}

type fireworkState struct {
	Day            int64                `json:"day"`
	SentUnitsToday int64                `json:"sent_units_today"`
	NextFireID     int64                `json:"next_fire_id,omitempty"`
	Fires          []fireworkStateEntry `json:"fires,omitempty"`
}

func (state fireworkState) sentToday(at time.Time) int64 {
	if state.Day != modes.Day(at) {
		return 0
	}
	return state.SentUnitsToday
}

// fireworkLaunch is one active send claim in the occurrence-wide sky.
type fireworkLaunch struct {
	fireID   int64
	fireType int64
	playerID int64
}

// sharedFireworks projects the send claims of every player that are still in
// the sky at at, newest first. A launch expires after
// FireworkSkyLifetimeSeconds so an old id cannot be photographed again.
func (c *Child) sharedFireworks(ctx context.Context, q tx.Queryer, occurrenceID int64, at time.Time) ([]fireworkLaunch, error) {
	claims, err := c.Claims.RecentOccurrencePeriodClaimsTx(ctx, q, occurrenceID, d.FireworkSendPeriod, d.FireworkFiresLimit)
	if err != nil {
		return nil, err
	}
	cutoff := at.Add(-time.Duration(d.FireworkSkyLifetimeSeconds) * time.Second)
	out := make([]fireworkLaunch, 0, len(claims))
	for _, claim := range claims {
		if claim.ClaimedAt.Before(cutoff) {
			continue
		}
		fireworkType := int64(claim.Choice)
		if _, known := d.FireworkTypeOf(fireworkType); !known {
			continue
		}
		out = append(out, fireworkLaunch{
			fireID: d.FireworkSharedFireID(claim.PlayerID, claim.Tier), fireType: fireworkType, playerID: claim.PlayerID,
		})
	}
	return out, nil
}

func (c *Child) sharedFirework(ctx context.Context, q tx.Queryer, occurrenceID, fireID int64, at time.Time) (fireworkLaunch, bool, error) {
	launches, err := c.sharedFireworks(ctx, q, occurrenceID, at)
	if err != nil {
		return fireworkLaunch{}, false, err
	}
	for _, launch := range launches {
		if launch.fireID == fireID {
			return launch, true, nil
		}
	}
	return fireworkLaunch{}, false, nil
}

func (c *Child) fireworkPlayerNames(ctx context.Context, q tx.Queryer, launches []fireworkLaunch) map[int64]string {
	ids := make([]int64, 0, len(launches))
	seen := make(map[int64]struct{}, len(launches))
	for _, launch := range launches {
		if _, ok := seen[launch.playerID]; ok {
			continue
		}
		seen[launch.playerID] = struct{}{}
		ids = append(ids, launch.playerID)
	}
	return c.playerNames(ctx, q, ids)
}

type potState struct {
	Start int64 `json:"start"`
}

func (c *Child) readFireworkState(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrenceID int64) (fireworkState, error) {
	var state fireworkState
	found, err := c.readClaimBody(ctx, q, playerID, occurrenceID, fireworkStateTier, d.FireworkStatePeriod, &state)
	if err != nil {
		return fireworkState{}, err
	}
	if !found {
		return fireworkState{}, nil
	}
	return state, nil
}

func (c *Child) saveFireworkState(ctx context.Context, transaction tx.Tx, playerID identity.PlayerID, occurrenceID int64, at time.Time, state fireworkState) error {
	return c.saveClaimBody(ctx, transaction, playerID, occurrenceID, fireworkStateTier, d.FireworkStatePeriod, fireworkStateChoice, at, state)
}

func (c *Child) readPotStart(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrenceID, index int64) (int64, error) {
	var state potState
	found, err := c.readClaimBody(ctx, q, playerID, occurrenceID, index, d.YuanxiaoPotPeriod, &state)
	if err != nil {
		return 0, err
	}
	if !found {
		return 0, nil
	}
	return state.Start, nil
}

func (c *Child) readPotStarts(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrenceID int64) ([d.YuanxiaoPotCount]int64, error) {
	var starts [d.YuanxiaoPotCount]int64
	for index := int64(1); index <= d.YuanxiaoPotCount; index++ {
		start, err := c.readPotStart(ctx, q, playerID, occurrenceID, index)
		if err != nil {
			return starts, err
		}
		starts[index-1] = start
	}
	return starts, nil
}

func (c *Child) savePotStart(ctx context.Context, transaction tx.Tx, playerID identity.PlayerID, occurrenceID, index, start int64, at time.Time) error {
	return c.saveClaimBody(ctx, transaction, playerID, occurrenceID, index, d.YuanxiaoPotPeriod, yuanxiaoPotChoice, at, potState{Start: start})
}

func (c *Child) readClaimBody(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrenceID, tier int64, period string, out any) (bool, error) {
	claim, err := c.Claims.ClaimTx(ctx, q, int64(playerID), occurrenceID, tier, period)
	if err != nil {
		return false, err
	}
	if claim == nil || len(claim.AwardBody) == 0 {
		return false, nil
	}
	switch target := out.(type) {
	case *fireworkState:
		if err := payload.Decode("player_event_claims", claim.PayloadVersion, claim.AwardBody, target); err != nil {
			return false, err
		}
	case *potState:
		if err := payload.Decode("player_event_claims", claim.PayloadVersion, claim.AwardBody, target); err != nil {
			return false, err
		}
	default:
		return false, appevents.ErrUnavailable
	}
	return true, nil
}

func (c *Child) saveClaimBody(ctx context.Context, transaction tx.Tx, playerID identity.PlayerID, occurrenceID, tier int64, period string, choice int, at time.Time, value any) error {
	body, version, err := payload.Encode(value)
	if err != nil {
		return err
	}
	existing, err := c.Claims.ClaimTx(ctx, transaction, int64(playerID), occurrenceID, tier, period)
	if err != nil {
		return err
	}
	if existing == nil {
		_, _, err = c.Claims.InsertClaimTx(ctx, transaction, appevents.Claim{
			PlayerID: int64(playerID), OccurrenceID: occurrenceID, Tier: tier, Period: period, Choice: choice,
			ClaimedAt: at.UTC(), GrantReceipt: claimReceipt(occurrenceID, int64(playerID), period, tier),
			AwardBody: body, PayloadVersion: version,
		})
		return err
	}
	existing.PayloadVersion = version
	return c.Claims.UpdateClaimReplyTx(ctx, transaction, *existing, body)
}

func (c *Child) periodCounts(ctx context.Context, q tx.Queryer, playerID, occurrenceID int64, period string, limit int) (map[int64]int64, error) {
	if !appevents.ValidPeriod(period) {
		return nil, appevents.ErrUnavailable
	}
	return c.Claims.PlayerPeriodClaimCountsTx(ctx, q, playerID, occurrenceID, period, limit)
}

func (c *Child) fireworkTickets(ctx context.Context, q tx.Queryer, playerID, occurrenceID int64, purchases map[int64]int64) (int64, error) {
	units, err := c.periodCounts(ctx, q, playerID, occurrenceID, d.FireworkSendPeriod, 64)
	if err != nil {
		return 0, err
	}
	successes, err := c.periodCounts(ctx, q, playerID, occurrenceID, d.FireworkPhotoPeriod, 64)
	if err != nil {
		return 0, err
	}
	return d.FireworkTicketBalance(units, photoSuccesses(successes), purchases), nil
}

func (c *Child) playerNames(ctx context.Context, q tx.Queryer, playerIDs []int64) map[int64]string {
	if c.Names == nil || len(playerIDs) == 0 {
		return map[int64]string{}
	}
	names, err := c.Names.PlayerNamesTx(ctx, q, playerIDs)
	if err != nil {
		return map[int64]string{}
	}
	return names
}

func shopPurchases(counts map[int64]int64) map[int64]int64 {
	out := make(map[int64]int64, len(d.FireworkShopRows))
	for _, row := range d.FireworkShopRows {
		out[row.ID] = counts[d.FireworkShopTierBase+row.ID]
	}
	return out
}

func photoSuccesses(counts map[int64]int64) map[int64]int64 {
	out := make(map[int64]int64, len(d.FireworkTypes))
	for _, firework := range d.FireworkTypes {
		out[firework.ID] = counts[firework.ID+fireworkSuccessChoiceOffset]
	}
	return out
}

func sumCounts(counts map[int64]int64) int64 {
	total := int64(0)
	for _, count := range counts {
		total += count
	}
	return total
}

func claimReceipt(occurrenceID, playerID int64, period string, tier int64) string {
	return fmt.Sprintf("events:e10h:%d:%d:%s:%d", occurrenceID, playerID, period, tier)
}

func decodeReply(raw json.RawMessage) (map[string]any, error) {
	var reply map[string]any
	if err := json.Unmarshal(raw, &reply); err != nil {
		return nil, err
	}
	return reply, nil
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

// SettleMinigameTx settles nothing: every reward grants at the action.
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
		ActivityID: child.ActivityID, Archetype: events.ArchetypeMinigame,
		Details: child, Minigame: child, TransactionalClaims: child, Catalogue: child,
	}
}

var (
	_ appevents.ActivityDetailBuilder      = (*Child)(nil)
	_ appevents.ExactActivityDetailBuilder = (*Child)(nil)
	_ appevents.MinigameChild              = (*Child)(nil)
	_ appevents.CatalogueReadiness         = (*Child)(nil)
	_ appevents.TransactionalClaims        = (*Child)(nil)
)
