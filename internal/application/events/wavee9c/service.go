// Package wavee9c applies Wave E9C's two dedicated-MID exchange activities on
// the shared event foundation: 1076 Element Fusion Exchange (MID 1330) and 1168
// Consume Pool / College Consume (MID 2656). Both keep their whole state in the
// shared player_event_claims ledger and grant through the shared ChoiceGrant
// seams, so the wave adds no migration and no state table.
package wavee9c

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	appevents "gxb.local/backend/v2/internal/application/events"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/domain/combat"
	"gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/wavee9c"
	"gxb.local/backend/v2/internal/domain/identity"
	itemsenergy "gxb.local/backend/v2/internal/domain/itemsenergy"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

const (
	fusionAction = "fusion_exchange"
	fusionSchema = "gxb.events.wavee9c.fusion_exchange.v1"
	poolAction   = "pool_exchange"
	poolSchema   = "gxb.events.wavee9c.pool_exchange.v1"
)

// Claims reads the shared claim ledger of one occurrence: the unbounded
// per-award counts that fix the draw and exchange ordinals, the per-family
// counts that rebuild the pool ledger, and the bounded page that only the rare
// draw bodies need.
type Claims interface {
	ClaimCountsByAwardTx(context.Context, tx.Queryer, int64, int64) (map[int64]int64, error)
	ClaimCountsByAwardPrefixTx(context.Context, tx.Queryer, int64, int64, string) (map[int64]int64, error)
	ClaimsForPlayerTx(context.Context, tx.Queryer, int64, int64, int) ([]appevents.Claim, error)
}

// Gifts expands one gift row of the caller-pinned content revision, rolling any
// random drop group from the supplied stream.
type Gifts interface {
	GiftLinesTxAtRevision(context.Context, tx.Queryer, string, int64, itemsenergy.UniformSource) ([]events.RewardLine, bool, error)
}

// Costs debits one material cost inside the caller's transaction. Fusion has no
// fungible reward line the material-exchange union could restore, so it debits
// directly after the claim row is reserved.
type Costs interface {
	DebitMaterialCostTx(context.Context, tx.Tx, identity.PlayerID, appi5.MaterialCost, operation.Context) (appi5.MaterialDebitResult, error)
}

// Child is one Wave E9C activity: MID 229/1330/2656 details, the pinned
// catalogue gate, the MID 231 claim and the two dedicated-MID mutations all
// read the same rule table.
type Child struct {
	ActivityID   int64
	Claims       Claims
	Gifts        Gifts
	Costs        Costs
	Entitlements appevents.Entitlements
	Mutations    *appevents.MutationRunner
}

func (c *Child) detailsReady() bool {
	return c != nil && c.Claims != nil &&
		(c.ActivityID == d.ElementFusionActivityID || c.ActivityID == d.ConsumePoolActivityID)
}

func (c *Child) claimReady() bool {
	return c.detailsReady() && c.Gifts != nil && c.Entitlements.Claims != nil && c.Entitlements.Grant.Grants != nil
}

func (c *Child) mutationReady() bool {
	return c.claimReady() && c.Costs != nil && c.Mutations != nil
}

// DetailsTx builds the MID 229 details object from indexed reads only. It
// never writes and never advances shared state.
func (c *Child) DetailsTx(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, at time.Time) (map[string]any, error) {
	if !c.detailsReady() || q == nil || !playerID.Valid() || occurrence.ID <= 0 || at.IsZero() || occurrence.ActivityID != c.ActivityID {
		return nil, appevents.ErrUnavailable
	}
	if c.ActivityID == d.ElementFusionActivityID {
		claims, err := c.Claims.ClaimsForPlayerTx(ctx, q, int64(playerID), occurrence.ID, appevents.MaxClaimsLimit)
		if err != nil {
			return nil, err
		}
		return d.FusionDetails(d.FusionProgressOf(recordsOf(claims))), nil
	}
	baseInfo, err := c.poolBaseInfo(ctx, q, playerID, occurrence.ID, at)
	if err != nil {
		return nil, err
	}
	return d.PoolDetails(baseInfo), nil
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

// ClaimRewardTx serves MID 231: 1076 claims the next fusion award, 1168 buys
// one, eleven or one ticket draw.
func (c *Child) ClaimRewardTx(ctx context.Context, scope appevents.MutationScope, request appevents.RewardRequest) (appevents.ClaimResult, error) {
	if !c.claimReady() || request.ActivityID != c.ActivityID || scope.Tx == nil || scope.Occurrence.ID <= 0 {
		return appevents.ClaimResult{}, appevents.ErrUnavailable
	}
	switch c.ActivityID {
	case d.ElementFusionActivityID:
		return c.claimFusionReward(ctx, scope, request)
	case d.ConsumePoolActivityID:
		return c.claimPoolDraw(ctx, scope, request)
	default:
		return appevents.ClaimResult{}, appevents.ErrUnavailable
	}
}

// claimFusionReward grants the next activity_fusion_reward row. The client
// sends award_id = award_count + 1 and sub_award_id = 1
// (Activity1076.lua:229-236, Activities.lua:145-157).
func (c *Child) claimFusionReward(ctx context.Context, scope appevents.MutationScope, request appevents.RewardRequest) (appevents.ClaimResult, error) {
	if !request.HasAward || request.Choice != 1 || len(request.ChoiceIDs) != 0 {
		return appevents.ClaimResult{}, appevents.ErrClaimMalformed
	}
	if _, err := c.runningAt(scope); err != nil {
		return appevents.ClaimResult{}, err
	}
	claims, err := c.Claims.ClaimsForPlayerTx(ctx, scope.Tx, int64(scope.Actor.PlayerID), scope.Occurrence.ID, appevents.MaxClaimsLimit)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	if err := d.CheckFusionAward(request.AwardID, d.FusionProgressOf(recordsOf(claims))); err != nil {
		return appevents.ClaimResult{}, refused(err.Error())
	}
	giftID, found := d.RewardGiftID(request.AwardID)
	if !found {
		return appevents.ClaimResult{}, appevents.ErrClaimMalformed
	}
	dropIDs := d.RewardDropIDs(request.AwardID)
	stream := combat.NewStream(scope.GrantOperation.Derive("events.wavee9c.fusion_reward/v1", uint64(request.AwardID)))
	result, err := c.Entitlements.ClaimTx(ctx, scope,
		appevents.Entitlement{RowID: request.AwardID, Period: d.RewardPeriod(request.AwardID), Choice: 1},
		func(ctx context.Context, read appevents.RewardReadScope) ([]events.RewardLine, error) {
			if read.Occurrence.State(read.DecisionAt) != events.PhaseRunning {
				return nil, refused("the activity is not running")
			}
			if len(dropIDs) > 0 {
				lines := make([]events.RewardLine, 0, len(dropIDs))
				for _, itemID := range dropIDs {
					lines = append(lines, events.RewardLine{Kind: events.RewardKindItem, ItemID: itemID, Amount: 1})
				}
				return lines, nil
			}
			return c.giftLines(ctx, read, giftID, stream)
		})
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	return appevents.ClaimResult{Awards: result.Awards}, nil
}

// claimPoolDraw buys one award's draws. Award 1 is free while the game day's
// purchase is unspent and otherwise costs PoolSinglePrice diamonds; award 2 is
// eleven draws for PoolElevenPrice; award 3 spends one ticket
// (Activity1168.lua:96-157).
func (c *Child) claimPoolDraw(ctx context.Context, scope appevents.MutationScope, request appevents.RewardRequest) (appevents.ClaimResult, error) {
	if !request.HasAward || request.Choice != 0 || len(request.ChoiceIDs) != 0 {
		return appevents.ClaimResult{}, appevents.ErrClaimMalformed
	}
	draws, found := d.DrawCount(request.AwardID)
	if !found {
		return appevents.ClaimResult{}, appevents.ErrClaimMalformed
	}
	at, err := c.runningAt(scope)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	counts, err := c.Claims.ClaimCountsByAwardTx(ctx, scope.Tx, int64(scope.Actor.PlayerID), scope.Occurrence.ID)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	freePeriod := appevents.GameDayPeriod(at)
	freeUsed, err := c.freeDrawUsed(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence.ID, freePeriod)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	ordinal := claimTotal(counts) + 1
	stream := combat.NewStream(scope.GrantOperation.Derive("events.wavee9c.pool/v1", uint64(ordinal)))
	draw := func(ctx context.Context, read appevents.RewardReadScope) ([]events.RewardLine, error) {
		if read.Occurrence.State(read.DecisionAt) != events.PhaseRunning {
			return nil, refused("the activity is not running")
		}
		return c.rollPoolDraws(ctx, read, draws, stream)
	}
	entitlement := appevents.Entitlement{RowID: request.AwardID, Period: d.DrawPeriod(ordinal), Choice: 1}
	var result appevents.EntitlementResult
	if request.AwardID == 1 && !freeUsed {
		entitlement.Period = freePeriod
		result, err = c.Entitlements.ClaimTx(ctx, scope, entitlement, draw)
	} else {
		result, err = c.Entitlements.ClaimPurchaseTx(ctx, scope, entitlement, poolDrawCost(request.AwardID), draw)
	}
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	baseInfo, err := c.poolBaseInfo(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence.ID, at)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	return appevents.ClaimResult{Awards: result.Awards, BaseInfo: baseInfo}, nil
}

// rollPoolDraws rolls the award's draws and appends every drawn gift's lines.
func (c *Child) rollPoolDraws(ctx context.Context, read appevents.RewardReadScope, draws int64, stream itemsenergy.UniformSource) ([]events.RewardLine, error) {
	lines := make([]events.RewardLine, 0, draws*4)
	for index := int64(0); index < draws; index++ {
		row, found := d.DrawRow(stream)
		if !found {
			return nil, refused("the pool has no drawable row")
		}
		var err error
		lines, err = c.appendGift(ctx, read, lines, row.GiftID, stream)
		if err != nil {
			return nil, err
		}
	}
	return lines, nil
}

func (c *Child) appendGift(ctx context.Context, read appevents.RewardReadScope, lines []events.RewardLine, giftID int64, stream itemsenergy.UniformSource) ([]events.RewardLine, error) {
	giftLines, found, err := c.Gifts.GiftLinesTxAtRevision(ctx, read.Query, read.ContentRevision, giftID, stream)
	if err != nil {
		return nil, err
	}
	if !found || len(giftLines) == 0 {
		return nil, appevents.ErrCatalogueMissing
	}
	return append(lines, giftLines...), nil
}

func poolDrawCost(awardID int64) appi5.MaterialCost {
	switch awardID {
	case 1:
		return appi5.MaterialCost{Scalars: []appi5.ScalarMaterialCost{{ResourceKey: "crystal", Amount: d.PoolSinglePrice}}}
	case 2:
		return appi5.MaterialCost{Scalars: []appi5.ScalarMaterialCost{{ResourceKey: "crystal", Amount: d.PoolElevenPrice}}}
	default:
		return appi5.MaterialCost{Stacks: []appi5.StackMaterialCost{{ItemID: d.PoolTicketID, Amount: 1}}}
	}
}

// ExchangeFusion runs MID 1330: one activity_fusion.lua recipe consumes its
// materials and adds its elements, atomically with the claim row that proves it.
// It returns the refreshed details object.
func (c *Child) ExchangeFusion(ctx context.Context, actor identity.ActorContext, fusionID int64, current operation.Context) (map[string]any, error) {
	if !c.mutationReady() {
		return nil, appevents.ErrUnavailable
	}
	parameters, err := json.Marshal(map[string]any{"fusion_id": fusionID})
	if err != nil {
		return nil, err
	}
	raw, err := c.Mutations.Run(ctx, actor, current, appevents.MutationRequest{
		ActivityID: d.ElementFusionActivityID, Action: fusionAction, Parameters: parameters,
		ResultSchema: fusionSchema, PolicyVersion: d.PolicyID,
	}, func(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
		if _, err := c.runningAt(scope); err != nil {
			return nil, err
		}
		row, found := d.FusionRowOf(fusionID)
		if !found {
			return nil, appevents.ErrClaimMalformed
		}
		claims, err := c.Claims.ClaimsForPlayerTx(ctx, scope.Tx, int64(scope.Actor.PlayerID), scope.Occurrence.ID, appevents.MaxClaimsLimit)
		if err != nil {
			return nil, err
		}
		ordinal := d.FusionProgressOf(recordsOf(claims)).Fusions + 1
		receipt := fusionReceipt(scope.Occurrence.ID, int64(scope.Actor.PlayerID), fusionID, ordinal)
		claim := appevents.Claim{
			PlayerID: int64(scope.Actor.PlayerID), OccurrenceID: scope.Occurrence.ID, Tier: fusionID,
			Period: d.FusionPeriod(ordinal), Choice: 1, ClaimedAt: scope.TimedOperation.DecisionAt().UTC(), GrantReceipt: receipt,
		}
		if _, inserted, err := c.Entitlements.Claims.InsertClaimTx(ctx, scope.Tx, claim); err != nil {
			return nil, err
		} else if !inserted {
			return nil, refused("that fusion was already settled")
		}
		cost := appi5.MaterialCost{Stacks: make([]appi5.StackMaterialCost, 0, len(row.MaterialIDs))}
		for index, itemID := range row.MaterialIDs {
			cost.Stacks = append(cost.Stacks, appi5.StackMaterialCost{ItemID: itemID, Amount: row.MaterialNums[index]})
		}
		if _, err := c.Costs.DebitMaterialCostTx(ctx, scope.Tx, scope.Actor.PlayerID, cost, scope.GrantOperation); err != nil {
			return nil, err
		}
		refreshed, err := c.Claims.ClaimsForPlayerTx(ctx, scope.Tx, int64(scope.Actor.PlayerID), scope.Occurrence.ID, appevents.MaxClaimsLimit)
		if err != nil {
			return nil, err
		}
		return json.Marshal(d.FusionDetails(d.FusionProgressOf(recordsOf(refreshed))))
	})
	if err != nil {
		return nil, err
	}
	var details map[string]any
	if err := json.Unmarshal(raw, &details); err != nil {
		return nil, err
	}
	return details, nil
}

// ExchangeConsume runs MID 2656: one activity_consume_pool_exchange.lua row
// spends its derived points and grants its gift.
func (c *Child) ExchangeConsume(ctx context.Context, actor identity.ActorContext, rowID int64, current operation.Context) (map[string]any, error) {
	if !c.mutationReady() {
		return nil, appevents.ErrUnavailable
	}
	parameters, err := json.Marshal(map[string]any{"id": rowID})
	if err != nil {
		return nil, err
	}
	raw, err := c.Mutations.Run(ctx, actor, current, appevents.MutationRequest{
		ActivityID: d.ConsumePoolActivityID, Action: poolAction, Parameters: parameters,
		ResultSchema: poolSchema, PolicyVersion: d.PolicyID,
	}, func(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
		at, err := c.runningAt(scope)
		if err != nil {
			return nil, err
		}
		row, found := d.ExchangeRowOf(rowID)
		if !found {
			return nil, appevents.ErrClaimMalformed
		}
		ledger, err := c.poolLedger(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence.ID)
		if err != nil {
			return nil, err
		}
		claims, err := c.Claims.ClaimsForPlayerTx(ctx, scope.Tx, int64(scope.Actor.PlayerID), scope.Occurrence.ID, appevents.MaxClaimsLimit)
		if err != nil {
			return nil, err
		}
		if err := d.CheckExchange(row, ledger.Bought[row.ID-1], ledger.Balance(), rareWins(claims)); err != nil {
			return nil, refused(err.Error())
		}
		ordinal := ledger.Bought[row.ID-1] + 1
		stream := combat.NewStream(scope.GrantOperation.Derive("events.wavee9c.exchange/v1", uint64(row.ID*1000+ordinal)))
		result, err := c.Entitlements.ClaimTx(ctx, scope,
			appevents.Entitlement{RowID: row.ID, Period: d.ExchangePeriod(ordinal), Choice: 1},
			func(ctx context.Context, read appevents.RewardReadScope) ([]events.RewardLine, error) {
				if read.Occurrence.State(read.DecisionAt) != events.PhaseRunning {
					return nil, refused("the activity is not running")
				}
				lines, found, err := c.Gifts.GiftLinesTxAtRevision(ctx, read.Query, read.ContentRevision, row.GiftID, stream)
				if err != nil {
					return nil, err
				}
				if !found || len(lines) == 0 {
					return nil, appevents.ErrCatalogueMissing
				}
				return lines, nil
			})
		if err != nil {
			return nil, err
		}
		baseInfo, err := c.poolBaseInfo(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence.ID, at)
		if err != nil {
			return nil, err
		}
		return json.Marshal(map[string]any{"awards": result.Awards, "base_info": baseInfo})
	})
	if err != nil {
		return nil, err
	}
	var reply map[string]any
	if err := json.Unmarshal(raw, &reply); err != nil {
		return nil, err
	}
	return reply, nil
}

// CheckCatalogueTx is the pinned-catalogue gate: every gift one activity can
// grant must expand from the caller's exact content revision.
func (c *Child) CheckCatalogueTx(ctx context.Context, q tx.Queryer, activityID int64, revision string) error {
	if c == nil || c.Gifts == nil || q == nil || activityID != c.ActivityID || revision == "" {
		return appevents.ErrCatalogueMissing
	}
	for index, giftID := range d.GiftIDs(activityID) {
		lines, found, err := c.Gifts.GiftLinesTxAtRevision(ctx, q, revision, giftID, combat.NewStream([32]byte{byte(index + 1)}))
		if err != nil {
			return err
		}
		if !found || len(lines) == 0 {
			return appevents.ErrCatalogueMissing
		}
	}
	return nil
}

// SettleMinigameTx settles nothing: unclaimed awards and exchanges simply end
// with the occurrence and their claim rows are kept forever.
func (c *Child) SettleMinigameTx(ctx context.Context, t tx.Tx, occurrence events.Occurrence, at time.Time) error {
	if !c.detailsReady() || t == nil || occurrence.ID <= 0 || at.IsZero() || occurrence.ActivityID != c.ActivityID {
		return d.ErrInvalid
	}
	return nil
}

// PurgeMinigameTx keeps claim rows forever (I11A_EVENTS_V1 ruling 13).
func (c *Child) PurgeMinigameTx(ctx context.Context, t tx.Tx, settledBefore time.Time, limit int) (int64, error) {
	if !c.detailsReady() || t == nil || settledBefore.IsZero() || limit <= 0 {
		return 0, d.ErrInvalid
	}
	return 0, nil
}

// Module is one Wave E9C activity's EA-17 registration.
func Module(child *Child) appevents.Module {
	return appevents.Module{
		ActivityID: child.ActivityID, Archetype: events.ArchetypeMinigame,
		Details: child, Minigame: child, TransactionalClaims: child, Catalogue: child,
	}
}

// poolBaseInfo rebuilds the MID 229/2656 counters from unbounded per-family
// claim counts, so a player past the 1000-row page still sees every draw and
// exchange. Only the rare award bodies come from the bounded page.
func (c *Child) poolBaseInfo(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrenceID int64, at time.Time) (map[string]any, error) {
	ledger, err := c.poolLedger(ctx, q, playerID, occurrenceID)
	if err != nil {
		return nil, err
	}
	freeUsed, err := c.freeDrawUsed(ctx, q, playerID, occurrenceID, appevents.GameDayPeriod(at))
	if err != nil {
		return nil, err
	}
	claims, err := c.Claims.ClaimsForPlayerTx(ctx, q, int64(playerID), occurrenceID, appevents.MaxClaimsLimit)
	if err != nil {
		return nil, err
	}
	freeTimes := int64(1)
	if freeUsed {
		freeTimes = 0
	}
	return d.BaseInfo(freeTimes, ledger.Balance(), ledger.Bought, rareWins(claims)), nil
}

// poolLedger reads the pool's three claim families under their own period
// prefixes; draw and exchange rows reuse tier ids, so one mixed count would
// inflate both.
func (c *Child) poolLedger(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrenceID int64) (d.PoolLedger, error) {
	freeDraws, err := c.Claims.ClaimCountsByAwardPrefixTx(ctx, q, int64(playerID), occurrenceID, d.GameDayPeriodPrefix)
	if err != nil {
		return d.PoolLedger{}, err
	}
	draws, err := c.Claims.ClaimCountsByAwardPrefixTx(ctx, q, int64(playerID), occurrenceID, d.DrawPeriodPrefix)
	if err != nil {
		return d.PoolLedger{}, err
	}
	exchanges, err := c.Claims.ClaimCountsByAwardPrefixTx(ctx, q, int64(playerID), occurrenceID, d.ExchangePeriodPrefix)
	if err != nil {
		return d.PoolLedger{}, err
	}
	return d.PoolLedgerOfCounts(freeDraws, draws, exchanges), nil
}

// freeDrawUsed reports whether the game day's one free purchase is spent. The
// claim's period is the day itself, so a period-prefixed count at that exact
// value is a point read of the (tier, period) key.
func (c *Child) freeDrawUsed(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrenceID int64, freePeriod string) (bool, error) {
	counts, err := c.Claims.ClaimCountsByAwardPrefixTx(ctx, q, int64(playerID), occurrenceID, freePeriod)
	if err != nil {
		return false, err
	}
	return len(counts) > 0, nil
}

func claimTotal(counts map[int64]int64) int64 {
	total := int64(0)
	for _, count := range counts {
		total += count
	}
	return total
}

// rareWins counts the draw claims whose stored award body carries the pool's
// super-rare item; the rare exchange closes after the first win
// (ACTIVITY_CONSUME_POOL_RULE text 3).
func rareWins(claims []appevents.Claim) int64 {
	wins := int64(0)
	for _, claim := range claims {
		if !d.IsDrawClaim(claim.Period) || len(claim.AwardBody) == 0 {
			continue
		}
		var body struct {
			Awards []struct {
				TableID int64 `json:"table_id"`
			} `json:"awards"`
		}
		if json.Unmarshal(claim.AwardBody, &body) != nil {
			continue
		}
		for _, award := range body.Awards {
			if award.TableID == d.PoolRareItemID {
				wins++
				break
			}
		}
	}
	return wins
}

func recordsOf(claims []appevents.Claim) []d.Record {
	records := make([]d.Record, 0, len(claims))
	for _, claim := range claims {
		records = append(records, d.Record{Tier: claim.Tier, Period: claim.Period, Choice: claim.Choice})
	}
	return records
}

func (c *Child) runningAt(scope appevents.MutationScope) (time.Time, error) {
	at := scope.TimedOperation.DecisionAt()
	if at.IsZero() || scope.Occurrence.ID <= 0 || scope.Occurrence.ActivityID != c.ActivityID {
		return time.Time{}, appevents.ErrUnavailable
	}
	if scope.Occurrence.State(at) != events.PhaseRunning {
		return time.Time{}, refused("the activity is not running")
	}
	return at, nil
}

func (c *Child) giftLines(ctx context.Context, read appevents.RewardReadScope, giftID int64, stream itemsenergy.UniformSource) ([]events.RewardLine, error) {
	lines, found, err := c.Gifts.GiftLinesTxAtRevision(ctx, read.Query, read.ContentRevision, giftID, stream)
	if err != nil {
		return nil, err
	}
	if !found || len(lines) == 0 {
		return nil, appevents.ErrCatalogueMissing
	}
	return lines, nil
}

func refused(reason string) error {
	return fmt.Errorf("%w: %s", appevents.ErrClaimRejected, reason)
}

func fusionReceipt(occurrenceID, playerID, fusionID, ordinal int64) string {
	return fmt.Sprintf("waveE9C:fusion:%d:%d:%d:%d", occurrenceID, playerID, fusionID, ordinal)
}
