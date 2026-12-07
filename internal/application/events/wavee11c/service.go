// Package wavee11c applies the three Wave E11C activities on the shared event
// foundation: 1125 Snow Fight (dedicated MIDs 2466/2467 and the MID 231 hit),
// 1129 Da Call (dedicated MID 2544 and the MID 231 personal rows) and 1152
// Party Star Award (dedicated MID 2572, the MID 231 missions and the star
// boxes). Every mutation runs through the shared MutationRunner, so the
// operation receipt, the exact definition revision and the pinned catalogue
// answer a replay before any rule runs. All progress lives in the shared claim
// ledger and every count is a period-filtered aggregate; the wave adds no
// migration and no state table.
package wavee11c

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
	"gxb.local/backend/v2/internal/application/playerdirectory"
	"gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/wavee11c"
	"gxb.local/backend/v2/internal/domain/grant"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/domain/itemsenergy"
	"gxb.local/backend/v2/internal/domain/modes"
	"gxb.local/backend/v2/internal/domain/objective"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

const (
	snowBallHitPeriod  = "snowball"
	snowBallHitChoice  = 1
	snowBallMissChoice = 2
	snowBallBuyAction  = "snowball-buy"
	snowBallBuySchema  = "gxb.events.wavee11c.snowball_buy.v1"
	snowBallHitAction  = "snowball-hit"
	snowBallHitSchema  = "gxb.events.wavee11c.snowball_hit.v1"
	snowBallRankLimit  = int(d.SnowBallRankRange)
	supportPeriod      = "support"
	supportAction      = "da-call"
	supportSchema      = "gxb.events.wavee11c.da_call.v1"
	supportClaimAction = "da-call-claim"
	supportClaimSchema = "gxb.events.wavee11c.da_call_claim.v1"
	partyExtraPeriod   = "party-star-extra"
	partyMissionAction = "party-mission"
	partyMissionSchema = "gxb.events.wavee11c.party_mission.v1"
	partyStarAction    = "party-star-award"
	partyStarSchema    = "gxb.events.wavee11c.party_star_award.v1"
)

// Claims reads the shared claim ledger counts and rows of one occurrence.
type Claims interface {
	ClaimChoiceCountsTx(context.Context, tx.Queryer, int64, int64, string) (int64, map[int]int64, error)
	ClaimsForPlayerTx(context.Context, tx.Queryer, int64, int64, int) ([]appevents.Claim, error)
}

// SupportReads reads the two aggregates 1129 needs: the player's calls inside
// one game day and the server-wide popularity of the occurrence.
type SupportReads interface {
	ClaimCountSinceTx(context.Context, tx.Queryer, int64, int64, string, time.Time) (int64, error)
	CountOccurrenceChoiceClaimsTx(context.Context, tx.Queryer, int64, string, int) (int64, error)
}

// SnowScores reads the bounded 1125 board from the claim ledger.
type SnowScores interface {
	TopOccurrenceChoiceScoresTx(context.Context, tx.Queryer, int64, string, int, int) ([]appevents.OccurrenceScore, error)
}

// Profiles reads the canonical player directory cards of the board rows.
type Profiles interface {
	ProfilesTx(context.Context, tx.Queryer, []identity.PlayerID) (map[identity.PlayerID]playerdirectory.Profile, error)
}

// Gifts expands one gift row of the caller-pinned content revision.
type Gifts interface {
	GiftTxAtRevision(context.Context, tx.Queryer, string, int64) ([]events.RewardLine, bool, error)
	GiftLinesTxAtRevision(context.Context, tx.Queryer, string, int64, itemsenergy.UniformSource) ([]events.RewardLine, bool, error)
}

// Rankings reads the player's current combat force, 1152's attack-power
// missions. The force board is the existing events RankSource bridge.
type Rankings interface {
	MyRankTx(context.Context, tx.Queryer, string, identity.LogicalServerID, identity.PlayerID) (appevents.RankEntry, bool, error)
}

// Occurrences reads the active occurrence the 2467 rank read scopes to.
type Occurrences interface {
	ClaimOccurrenceTx(context.Context, tx.Queryer, int64, int64, time.Time) (*events.Occurrence, error)
}

// Child is one Wave E11C activity. Mutations is a pointer so composition can
// attach the shared runner after the module list exists.
type Child struct {
	ActivityID   int64
	Claims       Claims
	Support      SupportReads
	Scores       SnowScores
	Profiles     Profiles
	Gifts        Gifts
	Charges      appevents.ChargeReads
	Facts        appevents.FactReads
	Rankings     Rankings
	BoardPolicy  string
	Costs        appi5.TxMaterialCostDebiter
	Entitlements appevents.Entitlements
	Occurrences  Occurrences
	Reader       tx.Runner
	Mutations    *appevents.MutationRunner
}

func (c *Child) detailsReady() bool {
	if c == nil || c.Claims == nil {
		return false
	}
	switch c.ActivityID {
	case d.Activity1125ID:
		return true
	case d.Activity1129ID:
		return c.Support != nil
	case d.Activity1152ID:
		return c.Charges != nil && c.Rankings != nil && c.BoardPolicy != ""
	default:
		return false
	}
}

func (c *Child) claimReady() bool {
	if c == nil || !c.detailsReady() || c.Entitlements.Claims == nil || c.Entitlements.Grant.Grants == nil ||
		c.Gifts == nil || c.Mutations == nil {
		return false
	}
	if c.ActivityID == d.Activity1125ID {
		return c.Costs != nil
	}
	return c.ActivityID == d.Activity1129ID || c.ActivityID == d.Activity1152ID
}

// DetailsTx builds the MID 234 details object from indexed reads only.
func (c *Child) DetailsTx(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, at time.Time) (map[string]any, error) {
	if !c.detailsReady() || q == nil || !playerID.Valid() || occurrence.ID <= 0 || at.IsZero() ||
		occurrence.ActivityID != c.ActivityID {
		return nil, appevents.ErrUnavailable
	}
	switch c.ActivityID {
	case d.Activity1125ID:
		return d.SnowBallDetails(snowBallModels(occurrence, playerID)), nil
	case d.Activity1129ID:
		return c.supportDetails(ctx, q, playerID, occurrence, at)
	case d.Activity1152ID:
		return c.partyDetails(ctx, q, playerID, occurrence, at)
	default:
		return nil, appevents.ErrUnavailable
	}
}

// ExactDetailsTx pins the details projection to the occurrence's exact
// definition revision and content. A definition without a content pin is
// refused; there is no ActiveRevision fallback (X3).
func (c *Child) ExactDetailsTx(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, definition appevents.DefinitionRecord, at time.Time) (map[string]any, error) {
	if definition.ContentRevision == "" {
		return nil, appevents.ErrCatalogueMissing
	}
	if err := c.CheckCatalogueTx(ctx, q, occurrence.ActivityID, definition.ContentRevision); err != nil {
		return nil, err
	}
	return c.DetailsTx(ctx, q, playerID, occurrence, at)
}

// CheckCatalogueTx is the pinned-catalogue gate: every gift the activity can
// grant must expand from the caller's exact content revision.
func (c *Child) CheckCatalogueTx(ctx context.Context, q tx.Queryer, activityID int64, revision string) error {
	if c == nil || q == nil || activityID != c.ActivityID || revision == "" {
		return appevents.ErrCatalogueMissing
	}
	if c.Gifts == nil {
		return appevents.ErrUnavailable
	}
	var giftIDs []int64
	switch activityID {
	case d.Activity1125ID:
		giftIDs = d.SnowGiftIDs()
	case d.Activity1129ID:
		giftIDs = d.SupportGiftIDs()
	case d.Activity1152ID:
		giftIDs = d.PartyGiftIDs()
	default:
		return appevents.ErrUnavailable
	}
	for _, giftID := range giftIDs {
		lines, found, err := c.Gifts.GiftLinesTxAtRevision(ctx, q, revision, giftID, zeroStream{})
		if err != nil {
			return err
		}
		if !found || len(lines) == 0 {
			return appevents.ErrCatalogueMissing
		}
	}
	return nil
}

// BuySnowBall serves MID 2466 ACTIVITY_BUY_SNOW_BALL: ten normal snow balls for
// one hundred crystal, the exact cost and count the client's confirmation shows
// (SnowBallWindow.lua:420-430, misc.lua activity_snowball_buy_cost/_num).
func (c *Child) BuySnowBall(ctx context.Context, actor identity.ActorContext, op operation.Context) (map[string]any, error) {
	if c == nil || c.ActivityID != d.Activity1125ID || !c.claimReady() {
		return nil, appevents.ErrUnavailable
	}
	parameters, err := json.Marshal(struct{}{})
	if err != nil {
		return nil, err
	}
	return c.run(ctx, actor, op, appevents.MutationRequest{
		ActivityID: c.ActivityID, Action: snowBallBuyAction, Parameters: parameters,
		ResultSchema: snowBallBuySchema, PolicyVersion: d.PolicyID,
	}, c.buySnowBallBody)
}

func (c *Child) buySnowBallBody(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
	if !scope.Occurrence.Active(scope.TimedOperation.DecisionAt()) {
		return nil, refused("the activity is not running")
	}
	lines := []events.RewardLine{{Kind: events.RewardKindItem, ItemID: d.SnowBallItemID, Amount: d.SnowBallBuyNum}}
	awards, err := c.settlePriced(ctx, scope, lines, appi5.MaterialCost{
		Scalars: []appi5.ScalarMaterialCost{{ResourceKey: "crystal", Amount: d.SnowBallBuyCost}},
	}, snowBallBuyAction, 0)
	if err != nil {
		return nil, err
	}
	return json.Marshal(map[string]any{"awards": awards})
}

// SnowBallRank serves MID 2467 GET_SNOW_BALL_RANK. It never writes and never
// advances shared state; the board is the occurrence's successful-hit count.
func (c *Child) SnowBallRank(ctx context.Context, actor identity.ActorContext, op operation.Context) (map[string]any, error) {
	if c == nil || c.ActivityID != d.Activity1125ID || c.Reader.DB == nil || c.Occurrences == nil ||
		c.Claims == nil || c.Scores == nil || c.Profiles == nil {
		return nil, appevents.ErrUnavailable
	}
	reply := map[string]any{}
	_, err := c.Reader.Run(ctx, op, appi5.DefaultProfile(), tx.Options{Isolation: tx.RepeatableRead, ReadOnly: true},
		tx.RetryPolicy{MaxAttempts: 1}, nil, func(readContext context.Context, scope tx.Scope) error {
			occurrence, err := c.Occurrences.ClaimOccurrenceTx(readContext, scope.Tx, int64(actor.LogicalServerID), c.ActivityID, op.StartedAt)
			if err != nil {
				return err
			}
			if occurrence == nil {
				return refused("the activity is not running on this server")
			}
			scores, err := c.Scores.TopOccurrenceChoiceScoresTx(readContext, scope.Tx, occurrence.ID, snowBallHitPeriod, snowBallHitChoice, snowBallRankLimit)
			if err != nil {
				return err
			}
			playerIDs := make([]identity.PlayerID, 0, len(scores))
			for _, score := range scores {
				playerIDs = append(playerIDs, score.PlayerID)
			}
			profiles, err := c.Profiles.ProfilesTx(readContext, scope.Tx, playerIDs)
			if err != nil {
				return err
			}
			_, byChoice, err := c.Claims.ClaimChoiceCountsTx(readContext, scope.Tx, int64(actor.PlayerID), occurrence.ID, snowBallHitPeriod)
			if err != nil {
				return err
			}
			selfScore := byChoice[snowBallHitChoice]
			selfRank := int64(0)
			rows := make([]any, 0, len(scores))
			for index, score := range scores {
				if score.PlayerID == actor.PlayerID {
					selfRank = int64(index) + 1
				}
				rows = append(rows, snowBallRankRow(score, index+1, profiles[score.PlayerID]))
			}
			reply["list"] = rows
			reply["self_rank"] = selfRank
			reply["self_score"] = selfScore
			return nil
		})
	if err != nil {
		return nil, err
	}
	return reply, nil
}

func snowBallRankRow(score appevents.OccurrenceScore, rank int, profile playerdirectory.Profile) map[string]any {
	return map[string]any{
		"player_id":       int64(score.PlayerID),
		"player_name":     profile.Name,
		"rank":            int64(rank),
		"score":           score.Score,
		"avatar_id":       profile.AvatarID,
		"avatar_frame_id": profile.AvatarFrameID,
		"lev":             profile.Level,
		"conquer_lev":     profile.ConquerLevel,
		"conquer_loop_id": profile.ConquerLoopID,
	}
}

// Call serves MID 2544 ACTIVITY_DA_CALL: one support point for赵云, free once
// per game day and 100 crystal afterwards (translation.lua
// ACTIVITY_SKIN_WARMUP_RULE_TEXT, Activity1129.lua:304-337). The reply is the
// refreshed details object the client assigns to its model.
func (c *Child) Call(ctx context.Context, actor identity.ActorContext, op operation.Context) (map[string]any, error) {
	if c == nil || c.ActivityID != d.Activity1129ID || !c.claimReady() {
		return nil, appevents.ErrUnavailable
	}
	parameters, err := json.Marshal(struct{}{})
	if err != nil {
		return nil, err
	}
	return c.run(ctx, actor, op, appevents.MutationRequest{
		ActivityID: c.ActivityID, Action: supportAction, Parameters: parameters,
		ResultSchema: supportSchema, PolicyVersion: d.PolicyID,
	}, c.callBody)
}

func (c *Child) callBody(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
	at := scope.TimedOperation.DecisionAt()
	if !scope.Occurrence.Active(at) {
		return nil, refused("the activity is not running")
	}
	personSupport, _, err := c.Claims.ClaimChoiceCountsTx(ctx, scope.Tx, int64(scope.Actor.PlayerID), scope.Occurrence.ID, supportPeriod)
	if err != nil {
		return nil, err
	}
	callsToday, err := c.Support.ClaimCountSinceTx(ctx, scope.Tx, int64(scope.Actor.PlayerID), scope.Occurrence.ID, supportPeriod, gameDayStart(at))
	if err != nil {
		return nil, err
	}
	price, err := d.SupportPrice(callsToday)
	if err != nil {
		return nil, ruleError(err)
	}
	claim := appevents.Claim{
		PlayerID: int64(scope.Actor.PlayerID), OccurrenceID: scope.Occurrence.ID, Tier: personSupport + 1,
		Period: supportPeriod, Choice: snowBallHitChoice, ClaimedAt: at.UTC(),
		GrantReceipt: claimBusinessKey(scope, supportAction, personSupport+1),
	}
	if _, inserted, err := c.Entitlements.Claims.InsertClaimTx(ctx, scope.Tx, claim); err != nil {
		return nil, err
	} else if !inserted {
		return nil, refused("the support is already recorded")
	}
	if price > 0 {
		if _, err := c.Costs.DebitMaterialCostTx(ctx, scope.Tx, scope.Actor.PlayerID,
			appi5.MaterialCost{Scalars: []appi5.ScalarMaterialCost{{ResourceKey: "crystal", Amount: price}}},
			scope.GrantOperation); err != nil {
			return nil, err
		}
	}
	claim.PayloadVersion = 1
	if err := c.Entitlements.Claims.UpdateClaimReplyTx(ctx, scope.Tx, claim, json.RawMessage(`{}`)); err != nil {
		return nil, err
	}
	details, err := c.supportDetails(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence, at)
	if err != nil {
		return nil, err
	}
	return json.Marshal(details)
}

// ClaimRewardTx serves the MID 231 arm of the three activities.
func (c *Child) ClaimRewardTx(ctx context.Context, scope appevents.MutationScope, request appevents.RewardRequest) (appevents.ClaimResult, error) {
	if c == nil || scope.Tx == nil || request.ActivityID != c.ActivityID || !c.claimReady() {
		return appevents.ClaimResult{}, appevents.ErrClaimMalformed
	}
	if len(request.ChoiceIDs) != 0 {
		return appevents.ClaimResult{}, appevents.ErrClaimMalformed
	}
	switch c.ActivityID {
	case d.Activity1125ID:
		// The Snow Fight client sends sub_award_id = snow type: on the award arm
		// it arrives as Choice, on the background swing (award_id 0) as
		// SubAwardID (SnowBallWindow.lua:412,659).
		awardID, snowType := request.AwardID, request.Choice
		if !request.HasAward {
			awardID, snowType = 0, int(request.SubAwardID)
		}
		return c.snowBallHit(ctx, scope, awardID, snowType)
	case d.Activity1129ID:
		if !request.HasAward || request.SubAwardID != 0 || request.Choice != 0 {
			return appevents.ClaimResult{}, appevents.ErrClaimMalformed
		}
		return c.supportClaim(ctx, scope, request.AwardID, request.Choice)
	case d.Activity1152ID:
		if !request.HasAward || request.SubAwardID != 0 || request.Choice != 0 {
			return appevents.ClaimResult{}, appevents.ErrClaimMalformed
		}
		return c.partyClaim(ctx, scope, request.AwardID, request.Choice)
	default:
		return appevents.ClaimResult{}, appevents.ErrClaimMalformed
	}
}

// AllowsNoAwardClaim admits the Snow Fight background swing: the stock client
// sends award_id 0 with sub_award_id = snow type (SnowBallWindow.lua:412). The
// other two activities always name an award row.
func (c *Child) AllowsNoAwardClaim() bool {
	return c != nil && c.ActivityID == d.Activity1125ID
}

func (c *Child) snowBallHit(ctx context.Context, scope appevents.MutationScope, awardID int64, snowType int) (appevents.ClaimResult, error) {
	if awardID < 0 || snowType < 0 || int64(snowType) > d.SnowBallSuperType {
		return appevents.ClaimResult{}, appevents.ErrClaimMalformed
	}
	models := snowBallModels(scope.Occurrence, scope.Actor.PlayerID)
	var model d.SnowModel
	hasModel := false
	if awardID > 0 {
		if awardID > int64(len(models)) {
			return appevents.ClaimResult{}, appevents.ErrClaimMalformed
		}
		model, hasModel = d.SnowBallModelOf(models[awardID-1])
		if !hasModel {
			return appevents.ClaimResult{}, appevents.ErrClaimMalformed
		}
	}
	at := scope.TimedOperation.DecisionAt()
	if !scope.Occurrence.Active(at) {
		return appevents.ClaimResult{}, refused("the activity is not running")
	}
	total, _, err := c.Claims.ClaimChoiceCountsTx(ctx, scope.Tx, int64(scope.Actor.PlayerID), scope.Occurrence.ID, snowBallHitPeriod)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	var dailyCount int64
	limitPeriod := ""
	if hasModel && model.DailyLimit > 0 {
		limitPeriod = fmt.Sprintf("sb-%d-%d", model.ModelID, modes.Day(at))
		dailyCount, _, err = c.Claims.ClaimChoiceCountsTx(ctx, scope.Tx, int64(scope.Actor.PlayerID), scope.Occurrence.ID, limitPeriod)
		if err != nil {
			return appevents.ClaimResult{}, err
		}
		if dailyCount >= model.DailyLimit {
			return appevents.ClaimResult{}, refused("daily limit reached for this target")
		}
	}
	hit := false
	if hasModel {
		hit = d.SnowBallHit(model, snowType == int(d.SnowBallSuperType), drawValue(scope.GrantOperation, "events.wavee11c.snowball.hit/v1", uint64(total+1)))
	}
	choice := snowBallMissChoice
	if hit {
		choice = snowBallHitChoice
	}
	claim := appevents.Claim{
		PlayerID: int64(scope.Actor.PlayerID), OccurrenceID: scope.Occurrence.ID, Tier: total + 1,
		Period: snowBallHitPeriod, Choice: choice, ClaimedAt: at.UTC(),
		GrantReceipt: claimBusinessKey(scope, snowBallHitAction, total+1),
	}
	stored, inserted, err := c.Entitlements.Claims.InsertClaimTx(ctx, scope.Tx, claim)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	if !inserted {
		return snowBallStored(stored)
	}
	if hit && model.DailyLimit > 0 {
		limitClaim := appevents.Claim{
			PlayerID: int64(scope.Actor.PlayerID), OccurrenceID: scope.Occurrence.ID, Tier: dailyCount + 1,
			Period: limitPeriod, Choice: snowBallHitChoice, ClaimedAt: at.UTC(),
			GrantReceipt: claimBusinessKey(scope, "snowball-daily", total+1),
		}
		if _, _, err := c.Entitlements.Claims.InsertClaimTx(ctx, scope.Tx, limitClaim); err != nil {
			return appevents.ClaimResult{}, err
		}
	}
	cost := appi5.MaterialCost{Stacks: []appi5.StackMaterialCost{{ItemID: d.SnowBallItem(snowType == int(d.SnowBallSuperType)), Amount: 1}}}
	lines := []events.RewardLine{}
	if hit {
		lines, err = c.snowBallLines(ctx, scope, model, total+1)
		if err != nil {
			return appevents.ClaimResult{}, err
		}
	}
	awards, err := c.settleLines(ctx, scope, lines, cost, snowBallHitAction, total+1)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	if awards == nil {
		awards = []map[string]any{}
	}
	body, err := json.Marshal(map[string]any{"awards": awards, "is_hit": flagValue(hit)})
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	stored.PayloadVersion = 1
	if err := c.Entitlements.Claims.UpdateClaimReplyTx(ctx, scope.Tx, stored, body); err != nil {
		return appevents.ClaimResult{}, err
	}
	return appevents.ClaimResult{Awards: awards, Counters: map[string]int64{"is_hit": flagValue(hit)}}, nil
}

func snowBallStored(stored appevents.Claim) (appevents.ClaimResult, error) {
	var reply struct {
		Awards []map[string]any `json:"awards"`
		IsHit  int64            `json:"is_hit"`
	}
	if len(stored.AwardBody) == 0 {
		return appevents.ClaimResult{}, refused("the hit is already recorded")
	}
	if err := json.Unmarshal(stored.AwardBody, &reply); err != nil {
		return appevents.ClaimResult{}, err
	}
	return appevents.ClaimResult{Awards: reply.Awards, Counters: map[string]int64{"is_hit": reply.IsHit}}, nil
}

func (c *Child) snowBallLines(ctx context.Context, scope appevents.MutationScope, model d.SnowModel, key int64) ([]events.RewardLine, error) {
	if model.RewardType == 1 {
		return []events.RewardLine{{Kind: events.RewardKindItem, ItemID: model.RewardID, Amount: 1}}, nil
	}
	lines, found, err := c.Gifts.GiftLinesTxAtRevision(ctx, scope.Tx, scope.ContentRevision, model.RewardID,
		combatStream(scope.GrantOperation, "events.wavee11c.snowball.gift/v1", uint64(key)))
	if err != nil {
		return nil, err
	}
	if !found || len(lines) == 0 {
		return nil, appevents.ErrCatalogueMissing
	}
	return lines, nil
}

func (c *Child) supportClaim(ctx context.Context, scope appevents.MutationScope, awardID int64, choice int) (appevents.ClaimResult, error) {
	row, found := d.SupportRowOf(awardID)
	if !found || (choice != 0 && choice != 1) {
		return appevents.ClaimResult{}, appevents.ErrClaimMalformed
	}
	if !scope.Occurrence.Active(scope.TimedOperation.DecisionAt()) {
		return appevents.ClaimResult{}, refused("the activity is not running")
	}
	personSupport, _, err := c.Claims.ClaimChoiceCountsTx(ctx, scope.Tx, int64(scope.Actor.PlayerID), scope.Occurrence.ID, supportPeriod)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	if err := d.SupportClaimAllowed(row, personSupport); err != nil {
		return appevents.ClaimResult{}, ruleError(err)
	}
	result, err := c.Entitlements.ClaimTx(ctx, scope,
		appevents.Entitlement{RowID: awardID, Period: appevents.ClaimPeriodPermanent, Choice: 1},
		func(ctx context.Context, read appevents.RewardReadScope) ([]events.RewardLine, error) {
			if !read.Occurrence.Active(read.DecisionAt) {
				return nil, refused("the activity is not running")
			}
			return c.giftLines(ctx, read, row.GiftID)
		})
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	return appevents.ClaimResult{Awards: result.Awards}, nil
}

func (c *Child) partyClaim(ctx context.Context, scope appevents.MutationScope, awardID int64, choice int) (appevents.ClaimResult, error) {
	mission, found := d.PartyMissionOf(awardID)
	if !found || (choice != 0 && choice != 1) {
		return appevents.ClaimResult{}, appevents.ErrClaimMalformed
	}
	at := scope.TimedOperation.DecisionAt()
	if !scope.Occurrence.Active(at) {
		return appevents.ClaimResult{}, refused("the activity is not running")
	}
	dayCount := partyDayCount(scope.Occurrence, at)
	stage := d.PartyStage(dayCount)
	if !containsMission(d.PartyStageMissions(stage), awardID) {
		return appevents.ClaimResult{}, refused("the mission is not in the current party stage")
	}
	period := partyStagePeriod(stage)
	if mission.SubType == 6 {
		return c.partyPurchase(ctx, scope, mission, period, dayCount)
	}
	progress, err := c.partyProgress(ctx, scope.Tx, scope.Actor, scope.Occurrence, at, mission)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	if !d.PartyMissionComplete(mission, progress) {
		return appevents.ClaimResult{}, refused("the mission is not complete")
	}
	result, err := c.Entitlements.ClaimTx(ctx, scope,
		appevents.Entitlement{RowID: awardID, Period: period, Choice: 1},
		func(ctx context.Context, read appevents.RewardReadScope) ([]events.RewardLine, error) {
			if !read.Occurrence.Active(read.DecisionAt) {
				return nil, refused("the activity is not running")
			}
			return c.giftLines(ctx, read, mission.GiftID)
		})
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	baseInfo, err := c.partyBaseInfo(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence, stage)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	return appevents.ClaimResult{Awards: result.Awards, BaseInfo: baseInfo}, nil
}

func (c *Child) partyPurchase(ctx context.Context, scope appevents.MutationScope, mission d.PartyMission, period string, dayCount int64) (appevents.ClaimResult, error) {
	cost := appi5.MaterialCost{Scalars: []appi5.ScalarMaterialCost{{ResourceKey: "crystal", Amount: mission.Condition}}}
	result, err := c.Entitlements.ClaimPurchaseTx(ctx, scope,
		appevents.Entitlement{RowID: mission.ID, Period: period, Choice: 1}, cost,
		func(ctx context.Context, read appevents.RewardReadScope) ([]events.RewardLine, error) {
			if !read.Occurrence.Active(read.DecisionAt) {
				return nil, refused("the activity is not running")
			}
			return c.giftLines(ctx, read, mission.GiftID)
		})
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	baseInfo, err := c.partyBaseInfo(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence, d.PartyStage(dayCount))
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	return appevents.ClaimResult{Awards: result.Awards, BaseInfo: baseInfo}, nil
}

// StarAward serves MID 2572 ACTIVITY_PARTY_STAR_AWARD: one of the three star
// thresholds of misc.lua activity_party_extra_num.
func (c *Child) StarAward(ctx context.Context, actor identity.ActorContext, awardID int64, op operation.Context) (map[string]any, error) {
	if c == nil || c.ActivityID != d.Activity1152ID || !c.claimReady() {
		return nil, appevents.ErrUnavailable
	}
	if _, ok := partyExtraGift(awardID); !ok {
		return nil, appevents.ErrClaimMalformed
	}
	parameters, err := json.Marshal(map[string]int64{"award_id": awardID})
	if err != nil {
		return nil, err
	}
	return c.run(ctx, actor, op, appevents.MutationRequest{
		ActivityID: c.ActivityID, Action: partyStarAction, Parameters: parameters,
		ResultSchema: partyStarSchema, PolicyVersion: d.PolicyID,
	}, func(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
		return c.starAwardBody(ctx, scope, awardID)
	})
}

func (c *Child) starAwardBody(ctx context.Context, scope appevents.MutationScope, awardID int64) (json.RawMessage, error) {
	at := scope.TimedOperation.DecisionAt()
	if !scope.Occurrence.Active(at) {
		return nil, refused("the activity is not running")
	}
	giftID, _ := partyExtraGift(awardID)
	claims, err := c.Claims.ClaimsForPlayerTx(ctx, scope.Tx, int64(scope.Actor.PlayerID), scope.Occurrence.ID, appevents.MaxClaimsLimit)
	if err != nil {
		return nil, err
	}
	stars := partyStars(claims)
	awarded := partyExtraAwarded(claims)
	if err := d.PartyExtraAllowed(awardID, stars, awarded[awardID-1]); err != nil {
		return nil, ruleError(err)
	}
	result, err := c.Entitlements.ClaimTx(ctx, scope,
		appevents.Entitlement{RowID: awardID, Period: partyExtraPeriod, Choice: 1},
		func(ctx context.Context, read appevents.RewardReadScope) ([]events.RewardLine, error) {
			if !read.Occurrence.Active(read.DecisionAt) {
				return nil, refused("the activity is not running")
			}
			return c.giftLines(ctx, read, giftID)
		})
	if err != nil {
		return nil, err
	}
	reply := map[string]any{"awards": result.Awards, "is_extra_awards": flagList(partyExtraAwarded(claims), len(d.PartyExtraNums))}
	return json.Marshal(reply)
}

func (c *Child) supportDetails(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, at time.Time) (map[string]any, error) {
	personSupport, _, err := c.Claims.ClaimChoiceCountsTx(ctx, q, int64(playerID), occurrence.ID, supportPeriod)
	if err != nil {
		return nil, err
	}
	serverSupport, err := c.Support.CountOccurrenceChoiceClaimsTx(ctx, q, occurrence.ID, supportPeriod, snowBallHitChoice)
	if err != nil {
		return nil, err
	}
	callsToday, err := c.Support.ClaimCountSinceTx(ctx, q, int64(playerID), occurrence.ID, supportPeriod, gameDayStart(at))
	if err != nil {
		return nil, err
	}
	claims, err := c.Claims.ClaimsForPlayerTx(ctx, q, int64(playerID), occurrence.ID, appevents.MaxClaimsLimit)
	if err != nil {
		return nil, err
	}
	awarded := make([]bool, len(d.SupportRows))
	for _, claim := range claims {
		if claim.Period == appevents.ClaimPeriodPermanent && claim.Tier >= 1 && claim.Tier <= int64(len(awarded)) && len(claim.AwardBody) > 0 {
			awarded[claim.Tier-1] = true
		}
	}
	return d.SupportDetails(serverSupport, personSupport, d.FreeSupportAvailable(callsToday), awarded), nil
}

func (c *Child) partyDetails(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, at time.Time) (map[string]any, error) {
	dayCount := partyDayCount(occurrence, at)
	stage := d.PartyStage(dayCount)
	claims, err := c.Claims.ClaimsForPlayerTx(ctx, q, int64(playerID), occurrence.ID, appevents.MaxClaimsLimit)
	if err != nil {
		return nil, err
	}
	heroStars := partyHeroStars(claims)
	stars := partyStars(claims)
	extraAwarded := partyExtraAwarded(claims)
	missions, err := c.partyMissions(ctx, q, playerID, occurrence, at, stage, claims)
	if err != nil {
		return nil, err
	}
	return d.PartyDetails(dayCount, stage, stars, heroStars, extraAwarded, missions), nil
}

func (c *Child) partyMissions(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, at time.Time, stage int64, claims []appevents.Claim) ([]d.PartyMissionView, error) {
	ids := d.PartyStageMissions(stage)
	views := make([]d.PartyMissionView, 0, len(ids))
	period := partyStagePeriod(stage)
	for _, id := range ids {
		mission, found := d.PartyMissionOf(id)
		if !found {
			continue
		}
		progress, err := c.partyProgress(ctx, q, identity.ActorContext{PlayerID: playerID}, occurrence, at, mission)
		if err != nil {
			return nil, err
		}
		views = append(views, d.PartyMissionView{
			ID: mission.ID, Count: progress, Complete: mission.SubType == 6 || d.PartyMissionComplete(mission, progress),
			Awarded: claimAwarded(claims, period, mission.ID),
		})
	}
	return views, nil
}

func (c *Child) partyProgress(ctx context.Context, q tx.Queryer, actor identity.ActorContext, occurrence events.Occurrence, at time.Time, mission d.PartyMission) (int64, error) {
	switch mission.SubType {
	case 1:
		// Log in during the party: the active occurrence implies the login.
		return 1, nil
	case 3:
		stage := d.PartyStage(partyDayCount(occurrence, at))
		if stage < 1 || stage > int64(len(d.PartyStages)) || c.Facts == nil {
			return 0, nil
		}
		from := occurrence.StartsAt.UTC().Add(time.Duration(stage-1) * 48 * time.Hour)
		to := at.UTC()
		if stageEnd := from.Add(48 * time.Hour); stageEnd.Before(to) {
			to = stageEnd
		}
		if !to.After(from) {
			return 0, nil
		}
		kind := objective.ScopedKind(objective.CampaignWinPartnerKind, d.PartyStages[stage-1])
		return c.Facts.CountFactsTx(ctx, q, actor.PlayerID, kind, from, to)
	case 4:
		entry, found, err := c.Rankings.MyRankTx(ctx, q, c.BoardPolicy, identity.LogicalServerID(occurrence.LogicalServerID), actor.PlayerID)
		if err != nil || !found {
			return 0, err
		}
		return entry.Score, nil
	case 5:
		from, to := occurrenceWindow(occurrence, at)
		if !to.After(from) {
			return 0, nil
		}
		return c.Charges.PlayerChargeTx(ctx, q, actor.PlayerID, from, to)
	case 6:
		return 0, nil
	default:
		return 0, nil
	}
}

func (c *Child) partyBaseInfo(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, stage int64) (map[string]any, error) {
	claims, err := c.Claims.ClaimsForPlayerTx(ctx, q, int64(playerID), occurrence.ID, appevents.MaxClaimsLimit)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"stars":           partyStars(claims),
		"is_extra_awards": flagList(partyExtraAwarded(claims), len(d.PartyExtraNums)),
	}, nil
}

// giftLines expands one gift of the caller's pinned revision.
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

// settleLines debits a material cost and grants lines in one transaction.
func (c *Child) settleLines(ctx context.Context, scope appevents.MutationScope, lines []events.RewardLine, cost appi5.MaterialCost, label string, key int64) ([]map[string]any, error) {
	if len(lines) == 0 {
		if _, err := c.Costs.DebitMaterialCostTx(ctx, scope.Tx, scope.Actor.PlayerID, cost, scope.GrantOperation); err != nil {
			return nil, err
		}
		return []map[string]any{}, nil
	}
	return c.settlePriced(ctx, scope, lines, cost, label, key)
}

// settlePriced resolves the hero lines first and settles the non-empty cost
// with one debit or one i5 debit+grant union (the E10D composition).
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

func partyDayCount(occurrence events.Occurrence, at time.Time) int64 {
	elapsed := int64(at.UTC().Sub(occurrence.StartsAt.UTC()) / (24 * time.Hour))
	return d.PartyDayCount(elapsed + 1)
}

func partyStagePeriod(stage int64) string {
	return fmt.Sprintf("party-stage-%d", stage)
}

func partyHeroStars(claims []appevents.Claim) map[int64]int64 {
	stars := map[int64]int64{}
	for stage := int64(1); stage <= int64(len(d.PartyStages)); stage++ {
		period := partyStagePeriod(stage)
		for _, claim := range claims {
			if claim.Period != period || !isStarMission(claim.Tier) || len(claim.AwardBody) == 0 {
				continue
			}
			stars[d.PartyStages[stage-1]]++
		}
	}
	return stars
}

func partyStars(claims []appevents.Claim) int64 {
	total := int64(0)
	for _, claim := range claims {
		if isPartyStagePeriod(claim.Period) && isStarMission(claim.Tier) && len(claim.AwardBody) > 0 {
			total++
		}
	}
	return total
}

func partyExtraAwarded(claims []appevents.Claim) []bool {
	awarded := make([]bool, len(d.PartyExtraNums))
	for _, claim := range claims {
		if claim.Period == partyExtraPeriod && claim.Tier >= 1 && claim.Tier <= int64(len(awarded)) && len(claim.AwardBody) > 0 {
			awarded[claim.Tier-1] = true
		}
	}
	return awarded
}

func claimAwarded(claims []appevents.Claim, period string, tier int64) bool {
	for _, claim := range claims {
		if claim.Period == period && claim.Tier == tier && len(claim.AwardBody) > 0 {
			return true
		}
	}
	return false
}

func isStarMission(id int64) bool {
	mission, found := d.PartyMissionOf(id)
	return found && mission.Type == 1
}

func isPartyStagePeriod(period string) bool {
	for stage := int64(1); stage <= int64(len(d.PartyStages)); stage++ {
		if period == partyStagePeriod(stage) {
			return true
		}
	}
	return false
}

func containsMission(ids []int64, id int64) bool {
	for _, candidate := range ids {
		if candidate == id {
			return true
		}
	}
	return false
}

func partyExtraGift(id int64) (int64, bool) {
	if id < 1 || id > int64(len(d.PartyExtraGifts)) {
		return 0, false
	}
	return d.PartyExtraGifts[id-1], true
}

func flagList(flags []bool, size int) []any {
	out := make([]any, 0, size)
	for index := 0; index < size; index++ {
		value := int64(0)
		if index < len(flags) && flags[index] {
			value = 1
		}
		out = append(out, value)
	}
	return out
}

func flagValue(flag bool) int64 {
	if flag {
		return 1
	}
	return 0
}

func snowBallModels(occurrence events.Occurrence, playerID identity.PlayerID) []int64 {
	seed := uint64(occurrence.ID)*0x9e3779b97f4a7c15 ^ uint64(playerID)*0xbf58476d1ce4e5b9
	return d.SnowBallModels(seed)
}

func gameDayStart(at time.Time) time.Time {
	return modes.DayBegins(modes.Day(at))
}

func occurrenceWindow(occurrence events.Occurrence, at time.Time) (time.Time, time.Time) {
	from := occurrence.StartsAt.UTC()
	to := at.UTC()
	if occurrence.EndsAt != nil && occurrence.EndsAt.Before(to) {
		to = occurrence.EndsAt.UTC()
	}
	return from, to
}

func claimBusinessKey(scope appevents.MutationScope, label string, key int64) string {
	return fmt.Sprintf("event:%d:%d:%s:%d:%s", scope.Occurrence.ID, int64(scope.Actor.PlayerID), label, key,
		scope.TimedOperation.Operation().ID.String())
}

func drawValue(operationContext operation.Context, label string, ordinal uint64) uint64 {
	derived := operationContext.Derive(label, ordinal)
	return binary.BigEndian.Uint64(derived[:8])
}

func combatStream(operationContext operation.Context, label string, ordinal uint64) itemsenergy.UniformSource {
	return streamSource{value: drawValue(operationContext, label, ordinal)}
}

// streamSource is a minimal uniform source for one gift roll; the operation
// derivation makes an exact replay roll the same lines.
type streamSource struct{ value uint64 }

func (s streamSource) Uniform(n uint64) uint64 {
	if n == 0 {
		return 0
	}
	return s.value % n
}

// zeroStream expands a dropbox gift during the catalogue probe; the claim path
// always passes the operation stream.
type zeroStream struct{}

func (zeroStream) Uniform(uint64) uint64 { return 0 }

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

// SettleMinigameTx settles nothing: every hit, support and party award grants
// at once, so the occurrence-end hook has no work. The 1125 rank reward has no
// server-visible quantity in this wave and stays UNKNOWN.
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
	module := appevents.Module{
		ActivityID:          child.ActivityID,
		Archetype:           events.ArchetypeMinigame,
		Details:             child,
		Minigame:            child,
		Catalogue:           child,
		TransactionalClaims: child,
	}
	if child.ActivityID == d.Activity1125ID {
		module.RewardCounters = []string{"is_hit"}
	}
	return module
}

var (
	_ appevents.ActivityDetailBuilder      = (*Child)(nil)
	_ appevents.ExactActivityDetailBuilder = (*Child)(nil)
	_ appevents.MinigameChild              = (*Child)(nil)
	_ appevents.CatalogueReadiness         = (*Child)(nil)
	_ appevents.TransactionalClaims        = (*Child)(nil)
	_ appevents.TransactionalDailyClaims   = (*Child)(nil)
)
