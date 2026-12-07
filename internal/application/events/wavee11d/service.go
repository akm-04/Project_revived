// Package wavee11d applies the two Wave E11D activities on the shared event
// foundation: 1171 Decode (dedicated MIDs 2688/2689/2690) and 1055 Lucky
// Scratch Card (dedicated MIDs 1040/1041/1042/1043). Every mutation runs
// through the shared MutationRunner, and every per-player board lives in one
// mutable row of the shared claim ledger, so the wave adds no migration.
package wavee11d

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	appevents "gxb.local/backend/v2/internal/application/events"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/domain/character"
	"gxb.local/backend/v2/internal/domain/economy"
	"gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/wavee11d"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/domain/modes"
	"gxb.local/backend/v2/internal/domain/objective"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

const (
	decodePickAction   = "decode-pick"
	decodePickSchema   = "gxb.events.wavee11d.decode_pick.v1"
	decodeRandomAction = "decode-random"
	decodeRandomSchema = "gxb.events.wavee11d.decode_random.v1"
	decodeBuyAction    = "decode-buy-score"
	decodeBuySchema    = "gxb.events.wavee11d.decode_buy_score.v1"

	scratchShuffleAction = "scratch-shuffle"
	scratchShuffleSchema = "gxb.events.wavee11d.scratch_shuffle.v1"
	scratchGroupAction   = "scratch-change-group"
	scratchGroupSchema   = "gxb.events.wavee11d.scratch_change_group.v1"
	scratchCoinAction    = "scratch-buy-coins"
	scratchCoinSchema    = "gxb.events.wavee11d.scratch_buy_coins.v1"
	scratchAutoAction    = "scratch-auto"
	scratchAutoSchema    = "gxb.events.wavee11d.scratch_auto.v1"
)

// Claims is the shared claim ledger surface the per-player state row uses.
type Claims interface {
	RecentClaimsTx(context.Context, tx.Queryer, int64, int64, string, int) ([]appevents.Claim, error)
	InsertClaimTx(context.Context, tx.Tx, appevents.Claim) (appevents.Claim, bool, error)
	UpdateClaimReplyTx(context.Context, tx.Tx, appevents.Claim, json.RawMessage) error
}

// Gifts expands one gift row of the caller-pinned content revision.
type Gifts interface {
	GiftTxAtRevision(context.Context, tx.Queryer, string, int64) ([]events.RewardLine, bool, error)
}

// Stacks reads the player's item stacks for the pendant cells.
type Stacks interface {
	ListStacksTx(context.Context, tx.Queryer, identity.PlayerID) ([]economy.StackState, error)
}

// Costs is the canonical debit seam for point purchases and scratch costs.
type Costs interface {
	DebitMaterialCostTx(context.Context, tx.Tx, identity.PlayerID, appi5.MaterialCost, operation.Context) (appi5.MaterialDebitResult, error)
}

// DecodeContent resolves the hero-scroll item set the gain mission sums.
type DecodeContent interface {
	ActiveRevision(context.Context, tx.Queryer) (string, error)
	HeroPieceMappingsTx(context.Context, tx.Queryer, string) ([]character.HeroPieceMapping, error)
}

// Child is one Wave E11D activity. Mutations is a pointer so composition can
// attach the shared runner after the module list exists.
type Child struct {
	ActivityID   int64
	Claims       Claims
	Gifts        Gifts
	Stacks       Stacks
	Costs        Costs
	Facts        appevents.FactReads
	Spends       appevents.SpendReads
	Gains        appevents.GainReads
	Content      DecodeContent
	Levels       appevents.LevelReader
	Entitlements appevents.Entitlements
	Mutations    *appevents.MutationRunner
}

func (c *Child) detailsReady() bool {
	if c == nil || c.Claims == nil {
		return false
	}
	switch c.ActivityID {
	case d.Activity1171ID:
		return c.Stacks != nil && c.Facts != nil && c.Spends != nil && c.Gains != nil && c.Content != nil
	case d.Activity1055ID:
		return c.Levels != nil
	default:
		return false
	}
}

func (c *Child) claimReady() bool {
	if c == nil || !c.detailsReady() || c.Entitlements.Claims == nil || c.Entitlements.Grant.Grants == nil ||
		c.Costs == nil || c.Mutations == nil {
		return false
	}
	if c.ActivityID == d.Activity1171ID {
		return true
	}
	return c.Gifts != nil && c.Entitlements.Grant.Exchange != nil
}

// DetailsTx builds the MID 234 object from indexed reads only.
func (c *Child) DetailsTx(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, at time.Time) (map[string]any, error) {
	if !c.detailsReady() || q == nil || !playerID.Valid() || occurrence.ID <= 0 || at.IsZero() ||
		occurrence.ActivityID != c.ActivityID {
		return nil, appevents.ErrUnavailable
	}
	switch c.ActivityID {
	case d.Activity1171ID:
		return c.decodeDetails(ctx, q, playerID, occurrence, "", at)
	case d.Activity1055ID:
		level, err := c.scratchPlayerLevel(ctx, q, playerID)
		if err != nil {
			return nil, err
		}
		state, _, found, err := c.loadScratchState(ctx, q, playerID, occurrence.ID, level)
		if err != nil {
			return nil, err
		}
		if !found {
			state = d.NewScratchState(scratchSeed(occurrence.ID, playerID), level)
		}
		freeCoin, err := c.freeCoinAvailable(ctx, q, playerID, occurrence.ID, at)
		if err != nil {
			return nil, err
		}
		return d.ScratchDetails(state, freeCoin), nil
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
	if occurrence.ActivityID == d.Activity1171ID {
		return c.decodeDetails(ctx, q, playerID, occurrence, definition.ContentRevision, at)
	}
	return c.DetailsTx(ctx, q, playerID, occurrence, at)
}

// decodeDetails builds the 1171 details projection from indexed reads, pinned
// to revision when the caller has an exact definition.
func (c *Child) decodeDetails(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, revision string, at time.Time) (map[string]any, error) {
	state, _, _, err := c.loadDecodeState(ctx, q, playerID, occurrence.ID)
	if err != nil {
		return nil, err
	}
	owned, err := c.pendantIDs(ctx, q, playerID)
	if err != nil {
		return nil, err
	}
	awarded, err := c.bingoFlags(ctx, q, playerID, occurrence.ID)
	if err != nil {
		return nil, err
	}
	counts, err := c.decodeMissionCounts(ctx, q, playerID, occurrence, revision, at)
	if err != nil {
		return nil, err
	}
	return d.DecodeDetails(state, owned, awarded, counts), nil
}

// pvpMissionDomains are the two lobby modes mission 9 and 12 name ("Top floor
// or 1 on 1"); arena and champion fights of the same fact kinds do not count.
var pvpMissionDomains = []string{"top-floor", "one-on-one"}

// decodeMissionCounts reads every live mission producer once over the
// occurrence window. A producer the server has no fact or ledger for is left
// zero and the mission reports 0 progress.
func (c *Child) decodeMissionCounts(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, revision string, at time.Time) (d.DecodeMissionCounts, error) {
	from, to := eventWindow(occurrence, at)
	if !to.After(from) {
		return d.DecodeMissionCounts{}, nil
	}
	var out d.DecodeMissionCounts
	var err error
	if out.StaminaSpent, err = c.Spends.SpendWindowTx(ctx, q, playerID, appevents.TemporalSpendResource("energy"), from, to); err != nil {
		return d.DecodeMissionCounts{}, err
	}
	if out.DiamondsSpent, err = c.Spends.SpendWindowTx(ctx, q, playerID, appevents.ScalarSpendResource("crystal"), from, to); err != nil {
		return d.DecodeMissionCounts{}, err
	}
	if out.CoinsGained, err = c.Gains.GainWindowTx(ctx, q, playerID, appevents.ScalarGainResource("mana"), from, to); err != nil {
		return d.DecodeMissionCounts{}, err
	}
	if out.DiamondsGained, err = c.Gains.GainWindowTx(ctx, q, playerID, appevents.ScalarGainResource("crystal"), from, to); err != nil {
		return d.DecodeMissionCounts{}, err
	}
	if out.NormalCampaignWins, err = c.Facts.SumFactDeltaTx(ctx, q, playerID, "CAMPAIGN_NORMAL_WIN", from, to); err != nil {
		return d.DecodeMissionCounts{}, err
	}
	if out.EliteCampaignWins, err = c.Facts.SumFactDeltaTx(ctx, q, playerID, "CAMPAIGN_SUPER_WIN", from, to); err != nil {
		return d.DecodeMissionCounts{}, err
	}
	if out.GodsTrailClears, err = c.Facts.SumFactDeltaTx(ctx, q, playerID, "GODS_TRIAL_CLEARED", from, to); err != nil {
		return d.DecodeMissionCounts{}, err
	}
	if out.SkyTowerBattles, err = c.Facts.SumFactDeltaTx(ctx, q, playerID, "SKY_CITY_BATTLE", from, to); err != nil {
		return d.DecodeMissionCounts{}, err
	}
	if out.TopFloorOrOneOnOneFinishes, err = c.Facts.SumFactDeltaByDomainsTx(ctx, q, playerID, objective.PVPFightKind, pvpMissionDomains, from, to); err != nil {
		return d.DecodeMissionCounts{}, err
	}
	if out.StorePurchases, err = c.Facts.CountFactsTx(ctx, q, playerID, objective.ShopPurchaseKind, from, to); err != nil {
		return d.DecodeMissionCounts{}, err
	}
	if out.ChampionBlock, err = c.Facts.MaxFactValueTx(ctx, q, playerID, objective.ChampionStageClearKind, from, to); err != nil {
		return d.DecodeMissionCounts{}, err
	}
	if out.TopFloorOrOneOnOneWins, err = c.Facts.SumFactDeltaByDomainsTx(ctx, q, playerID, objective.PVPWinKind, pvpMissionDomains, from, to); err != nil {
		return d.DecodeMissionCounts{}, err
	}
	if out.ScrollsGained, err = c.scrollGains(ctx, q, playerID, revision, from, to); err != nil {
		return d.DecodeMissionCounts{}, err
	}
	if out.ScrollsSent, err = c.Facts.SumFactDeltaTx(ctx, q, playerID, "TEA_PARTY_DONATED", from, to); err != nil {
		return d.DecodeMissionCounts{}, err
	}
	if out.Voyages, err = c.Facts.SumFactDeltaTx(ctx, q, playerID, objective.VoyageFinishedKind, from, to); err != nil {
		return d.DecodeMissionCounts{}, err
	}
	return out, nil
}

// scrollGains sums every hero scroll the pinned content maps to a partner. It
// is the same mapping wavee8g2 and zhuge/missions.go copy: the shared gain
// ledger exposes the read but not the content mapping.
func (c *Child) scrollGains(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, revision string, from, to time.Time) (int64, error) {
	if revision == "" {
		var err error
		revision, err = c.Content.ActiveRevision(ctx, q)
		if err != nil {
			return 0, err
		}
	}
	if revision == "" {
		return 0, nil
	}
	pieces, err := c.Content.HeroPieceMappingsTx(ctx, q, revision)
	if err != nil {
		return 0, err
	}
	resources := make([]string, 0, len(pieces))
	for _, piece := range pieces {
		if piece.ItemID > 0 {
			resources = append(resources, appevents.ItemGainResource(piece.ItemID))
		}
	}
	if len(resources) == 0 {
		return 0, nil
	}
	return c.Gains.GainResourcesWindowTx(ctx, q, playerID, resources, from, to)
}

// eventWindow clips the occurrence's own run to the decision instant.
func eventWindow(occurrence events.Occurrence, at time.Time) (time.Time, time.Time) {
	from := occurrence.StartsAt.UTC()
	to := at.UTC()
	if occurrence.EndsAt != nil && occurrence.EndsAt.Before(to) {
		to = occurrence.EndsAt.UTC()
	}
	return from, to
}

// CheckCatalogueTx is the pinned-catalogue gate. 1171 grants compiled item rows;
// 1055 grants the card gifts, so every one must expand from the exact revision.
func (c *Child) CheckCatalogueTx(ctx context.Context, q tx.Queryer, activityID int64, revision string) error {
	if c == nil || q == nil || activityID != c.ActivityID || revision == "" {
		return appevents.ErrCatalogueMissing
	}
	if activityID != d.Activity1055ID {
		return nil
	}
	if c.Gifts == nil {
		return appevents.ErrUnavailable
	}
	for _, giftID := range d.ScratchGiftIDs() {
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

// Pick serves MID 2688 DECODE_PICK_NUM.
func (c *Child) Pick(ctx context.Context, actor identity.ActorContext, number int64, op operation.Context) (map[string]any, error) {
	if c == nil || c.ActivityID != d.Activity1171ID || !c.claimReady() || number < 2 || number > d.DecodeCells-1 {
		return nil, appevents.ErrClaimMalformed
	}
	parameters, err := json.Marshal(map[string]int64{"num": number})
	if err != nil {
		return nil, err
	}
	return c.run(ctx, actor, op, appevents.MutationRequest{
		ActivityID: c.ActivityID, Action: decodePickAction, Parameters: parameters,
		ResultSchema: decodePickSchema, PolicyVersion: d.PolicyID,
	}, func(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
		if err := c.active(scope); err != nil {
			return nil, err
		}
		state, stored, found, err := c.loadDecodeState(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence.ID)
		if err != nil {
			return nil, err
		}
		next, err := d.DecodePick(state, number)
		if err != nil {
			return nil, ruleError(err)
		}
		if err := c.saveState(ctx, scope, next, stored, found); err != nil {
			return nil, err
		}
		counts, err := c.decodeMissionCounts(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence, scope.ContentRevision, scope.TimedOperation.DecisionAt())
		if err != nil {
			return nil, err
		}
		return c.decodeReply(ctx, scope, next, counts)
	})
}

// Random serves MID 2689 DECODE_RANDOM_NUM.
func (c *Child) Random(ctx context.Context, actor identity.ActorContext, op operation.Context) (map[string]any, error) {
	if c == nil || c.ActivityID != d.Activity1171ID || !c.claimReady() {
		return nil, appevents.ErrUnavailable
	}
	return c.run(ctx, actor, op, appevents.MutationRequest{
		ActivityID: c.ActivityID, Action: decodeRandomAction, Parameters: json.RawMessage(`{}`),
		ResultSchema: decodeRandomSchema, PolicyVersion: d.PolicyID,
	}, func(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
		if err := c.active(scope); err != nil {
			return nil, err
		}
		state, stored, found, err := c.loadDecodeState(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence.ID)
		if err != nil {
			return nil, err
		}
		counts, err := c.decodeMissionCounts(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence, scope.ContentRevision, scope.TimedOperation.DecisionAt())
		if err != nil {
			return nil, err
		}
		available := d.DecodeAvailableEnergy(counts, state.SpentEnergy)
		next, number, err := d.DecodeRandom(state, available, drawValue(scope.GrantOperation, "events.wavee11d.decode.number/v1", 0))
		if err != nil {
			return nil, ruleError(err)
		}
		if err := c.saveState(ctx, scope, next, stored, found); err != nil {
			return nil, err
		}
		raw, err := c.decodeReply(ctx, scope, next, counts)
		if err != nil {
			return nil, err
		}
		var reply map[string]any
		if err := json.Unmarshal(raw, &reply); err != nil {
			return nil, err
		}
		reply["num"] = number
		return json.Marshal(reply)
	})
}

// BuyScore serves MID 2690 DECODE_BUY_SCORE.
func (c *Child) BuyScore(ctx context.Context, actor identity.ActorContext, op operation.Context) (map[string]any, error) {
	if c == nil || c.ActivityID != d.Activity1171ID || !c.claimReady() {
		return nil, appevents.ErrUnavailable
	}
	return c.run(ctx, actor, op, appevents.MutationRequest{
		ActivityID: c.ActivityID, Action: decodeBuyAction, Parameters: json.RawMessage(`{}`),
		ResultSchema: decodeBuySchema, PolicyVersion: d.PolicyID,
	}, func(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
		if err := c.active(scope); err != nil {
			return nil, err
		}
		state, stored, found, err := c.loadDecodeState(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence.ID)
		if err != nil {
			return nil, err
		}
		cost := appi5.MaterialCost{Scalars: []appi5.ScalarMaterialCost{{ResourceKey: "crystal", Amount: d.DecodeBuyPrice}}}
		if _, err := c.Costs.DebitMaterialCostTx(ctx, scope.Tx, scope.Actor.PlayerID, cost, scope.GrantOperation); err != nil {
			return nil, err
		}
		next := d.DecodeBuyScore(state)
		if err := c.saveState(ctx, scope, next, stored, found); err != nil {
			return nil, err
		}
		counts, err := c.decodeMissionCounts(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence, scope.ContentRevision, scope.TimedOperation.DecisionAt())
		if err != nil {
			return nil, err
		}
		return c.decodeReply(ctx, scope, next, counts)
	})
}

// Shuffle serves MID 1040 SHUFFLE_SCRATCH_CARD. The stock client ignores the
// reply and flips is_wash locally, so the stored board keeps the arrangement
// MID 234 already served.
func (c *Child) Shuffle(ctx context.Context, actor identity.ActorContext, op operation.Context) (map[string]any, error) {
	if c == nil || c.ActivityID != d.Activity1055ID || !c.claimReady() {
		return nil, appevents.ErrUnavailable
	}
	return c.run(ctx, actor, op, appevents.MutationRequest{
		ActivityID: c.ActivityID, Action: scratchShuffleAction, Parameters: json.RawMessage(`{}`),
		ResultSchema: scratchShuffleSchema, PolicyVersion: d.PolicyID,
	}, func(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
		if err := c.active(scope); err != nil {
			return nil, err
		}
		level, err := c.scratchPlayerLevel(ctx, scope.Tx, scope.Actor.PlayerID)
		if err != nil {
			return nil, err
		}
		state, stored, found, err := c.loadScratchState(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence.ID, level)
		if err != nil {
			return nil, err
		}
		if !found {
			state = d.NewScratchState(scratchSeed(scope.Occurrence.ID, scope.Actor.PlayerID), level)
		}
		next := d.ScratchWashed(state)
		if err := c.saveState(ctx, scope, next, stored, found); err != nil {
			return nil, err
		}
		return json.Marshal(map[string]any{})
	})
}

// ChangeGroup serves MID 1041 CHANGE_CARDS_GROUP. Its reply replaces the whole
// client details object.
func (c *Child) ChangeGroup(ctx context.Context, actor identity.ActorContext, op operation.Context) (map[string]any, error) {
	if c == nil || c.ActivityID != d.Activity1055ID || !c.claimReady() {
		return nil, appevents.ErrUnavailable
	}
	return c.run(ctx, actor, op, appevents.MutationRequest{
		ActivityID: c.ActivityID, Action: scratchGroupAction, Parameters: json.RawMessage(`{}`),
		ResultSchema: scratchGroupSchema, PolicyVersion: d.PolicyID,
	}, func(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
		at := scope.TimedOperation.DecisionAt()
		if err := c.active(scope); err != nil {
			return nil, err
		}
		level, err := c.scratchPlayerLevel(ctx, scope.Tx, scope.Actor.PlayerID)
		if err != nil {
			return nil, err
		}
		state, stored, found, err := c.loadScratchState(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence.ID, level)
		if err != nil {
			return nil, err
		}
		if !found {
			state = d.NewScratchState(scratchSeed(scope.Occurrence.ID, scope.Actor.PlayerID), level)
		}
		// free_times has no server source (the client never earns it in the
		// stock tables), so every group change is paid.
		cost := appi5.MaterialCost{Scalars: []appi5.ScalarMaterialCost{{ResourceKey: "crystal", Amount: d.ScratchGroupPrice}}}
		if _, err := c.Costs.DebitMaterialCostTx(ctx, scope.Tx, scope.Actor.PlayerID, cost, scope.GrantOperation); err != nil {
			return nil, err
		}
		next := d.ScratchChangeGroup(state, drawValue(scope.GrantOperation, "events.wavee11d.scratch.group/v1", uint64(state.Serial)), level)
		if err := c.saveState(ctx, scope, next, stored, found); err != nil {
			return nil, err
		}
		freeCoin, err := c.freeCoinAvailable(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence.ID, at)
		if err != nil {
			return nil, err
		}
		return json.Marshal(d.ScratchDetails(next, freeCoin))
	})
}

// BuyLuckyCoins serves MID 1042 BUY_LUCKY_COINS. The reply is the stock
// economy_ block, which the decorator adds from the i5 writes.
func (c *Child) BuyLuckyCoins(ctx context.Context, actor identity.ActorContext, optionID int64, op operation.Context) (map[string]any, error) {
	option, found := d.LuckyCoinOptionOf(optionID)
	if c == nil || c.ActivityID != d.Activity1055ID || !c.claimReady() || !found {
		return nil, appevents.ErrClaimMalformed
	}
	parameters, err := json.Marshal(map[string]int64{"id": optionID})
	if err != nil {
		return nil, err
	}
	return c.run(ctx, actor, op, appevents.MutationRequest{
		ActivityID: c.ActivityID, Action: scratchCoinAction, Parameters: parameters,
		ResultSchema: scratchCoinSchema, PolicyVersion: d.PolicyID,
	}, func(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
		at := scope.TimedOperation.DecisionAt()
		if err := c.active(scope); err != nil {
			return nil, err
		}
		lines := []events.RewardLine{{Kind: events.RewardKindCurrency, ResourceKey: "lucky_coin", Amount: option.Coins}}
		if optionID == d.ScratchFreeCoinOption {
			day := modes.Day(at)
			result, err := c.Entitlements.ClaimTx(ctx, scope,
				appevents.Entitlement{RowID: day, Period: d.ScratchFreeCoinPeriod, Choice: 1},
				func(context.Context, appevents.RewardReadScope) ([]events.RewardLine, error) { return lines, nil })
			if err != nil {
				return nil, err
			}
			if result.Duplicate {
				return nil, refused("today's free lucky coin is already claimed")
			}
			return json.Marshal(map[string]any{})
		}
		tier, err := c.nextCoinTier(ctx, scope)
		if err != nil {
			return nil, err
		}
		cost := appi5.MaterialCost{Scalars: []appi5.ScalarMaterialCost{{ResourceKey: "crystal", Amount: option.Price}}}
		_, err = c.Entitlements.ClaimPurchaseTx(ctx, scope,
			appevents.Entitlement{RowID: tier, Period: d.ScratchCoinPeriod, Choice: int(optionID)}, cost,
			func(context.Context, appevents.RewardReadScope) ([]events.RewardLine, error) { return lines, nil })
		if err != nil {
			return nil, err
		}
		return json.Marshal(map[string]any{})
	})
}

// ChangeAuto serves MID 1043 CHANGE_AUTO_STATUS.
func (c *Child) ChangeAuto(ctx context.Context, actor identity.ActorContext, op operation.Context) (map[string]any, error) {
	if c == nil || c.ActivityID != d.Activity1055ID || !c.claimReady() {
		return nil, appevents.ErrUnavailable
	}
	return c.run(ctx, actor, op, appevents.MutationRequest{
		ActivityID: c.ActivityID, Action: scratchAutoAction, Parameters: json.RawMessage(`{}`),
		ResultSchema: scratchAutoSchema, PolicyVersion: d.PolicyID,
	}, func(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
		if err := c.active(scope); err != nil {
			return nil, err
		}
		level, err := c.scratchPlayerLevel(ctx, scope.Tx, scope.Actor.PlayerID)
		if err != nil {
			return nil, err
		}
		state, stored, found, err := c.loadScratchState(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence.ID, level)
		if err != nil {
			return nil, err
		}
		if !found {
			state = d.NewScratchState(scratchSeed(scope.Occurrence.ID, scope.Actor.PlayerID), level)
		}
		next := state.Normalize()
		next.AutoSwitch = 1 - next.AutoSwitch
		if err := c.saveState(ctx, scope, next, stored, found); err != nil {
			return nil, err
		}
		return json.Marshal(map[string]any{"auto_switch": next.AutoSwitch})
	})
}

// ClaimRewardTx serves the MID 231 claim of both activities.
func (c *Child) ClaimRewardTx(ctx context.Context, scope appevents.MutationScope, request appevents.RewardRequest) (appevents.ClaimResult, error) {
	if c == nil || !c.claimReady() || request.ActivityID != c.ActivityID || !request.HasAward ||
		request.Choice != 0 || len(request.ChoiceIDs) > 0 {
		return appevents.ClaimResult{}, appevents.ErrClaimMalformed
	}
	if err := c.active(scope); err != nil {
		return appevents.ClaimResult{}, err
	}
	switch c.ActivityID {
	case d.Activity1171ID:
		return c.claimDecode(ctx, scope, request)
	case d.Activity1055ID:
		return c.claimScratch(ctx, scope, request)
	default:
		return appevents.ClaimResult{}, appevents.ErrUnavailable
	}
}

func (c *Child) claimDecode(ctx context.Context, scope appevents.MutationScope, request appevents.RewardRequest) (appevents.ClaimResult, error) {
	row, found := d.DecodeRewardOf(request.AwardID)
	if !found {
		return appevents.ClaimResult{}, appevents.ErrClaimMalformed
	}
	state, _, _, err := c.loadDecodeState(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence.ID)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	owned, err := c.pendantIDs(ctx, scope.Tx, scope.Actor.PlayerID)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	awarded, err := c.bingoFlags(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence.ID)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	if awarded[request.AwardID-1] != 0 {
		return appevents.ClaimResult{}, refused("the bingo reward is already claimed")
	}
	numbers := d.DecodeNumberMap(state, int64(len(owned)))
	if !d.DecodeRewardReady(row, numbers) {
		return appevents.ClaimResult{}, refused("the bingo line is not complete")
	}
	lines := make([]events.RewardLine, 0, len(row.Items))
	for index, itemID := range row.Items {
		lines = append(lines, events.RewardLine{Kind: events.RewardKindItem, ItemID: itemID, Amount: row.Amounts[index]})
	}
	result, err := c.Entitlements.ClaimTx(ctx, scope,
		appevents.Entitlement{RowID: row.ID, Period: d.DecodeBingoPeriod, Choice: 1},
		func(context.Context, appevents.RewardReadScope) ([]events.RewardLine, error) { return lines, nil })
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	awarded, err = c.bingoFlags(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence.ID)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	counts, err := c.decodeMissionCounts(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence, scope.ContentRevision, scope.TimedOperation.DecisionAt())
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	return appevents.ClaimResult{
		Awards:    result.Awards,
		Counters:  map[string]int64{"score": state.Score, "energy": d.DecodeAvailableEnergy(counts, state.SpentEnergy)},
		NumMap:    numbers,
		IsAwarded: awarded,
	}, nil
}

func (c *Child) claimScratch(ctx context.Context, scope appevents.MutationScope, request appevents.RewardRequest) (appevents.ClaimResult, error) {
	position := request.AwardID
	if position < 1 || position > d.ScratchPositions {
		return appevents.ClaimResult{}, appevents.ErrClaimMalformed
	}
	level, err := c.scratchPlayerLevel(ctx, scope.Tx, scope.Actor.PlayerID)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	state, stored, found, err := c.loadScratchState(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence.ID, level)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	if !found {
		return appevents.ClaimResult{}, refused("the cards are not dealt")
	}
	cost, err := d.ScratchCost(state.ScratchTimes)
	if err != nil {
		return appevents.ClaimResult{}, ruleError(err)
	}
	next, card, payout, err := d.ScratchReveal(state, position)
	if err != nil {
		return appevents.ClaimResult{}, ruleError(err)
	}
	var awards []map[string]any
	if card.More <= 1 {
		lines, err := c.cardLines(ctx, scope, card.GiftID, payout)
		if err != nil {
			return appevents.ClaimResult{}, err
		}
		entitlement := appevents.Entitlement{RowID: state.ScratchTimes + 1, Period: d.ScratchClaimPeriod(state.Serial), Choice: int(position)}
		prepare := func(context.Context, appevents.RewardReadScope) ([]events.RewardLine, error) { return lines, nil }
		if cost > 0 {
			material := appi5.MaterialCost{Scalars: []appi5.ScalarMaterialCost{{ResourceKey: "lucky_coin", Amount: cost}}}
			result, err := c.Entitlements.ClaimPurchaseTx(ctx, scope, entitlement, material, prepare)
			if err != nil {
				return appevents.ClaimResult{}, err
			}
			awards = result.Awards
		} else {
			result, err := c.Entitlements.ClaimTx(ctx, scope, entitlement, prepare)
			if err != nil {
				return appevents.ClaimResult{}, err
			}
			awards = result.Awards
		}
	} else if cost > 0 {
		material := appi5.MaterialCost{Scalars: []appi5.ScalarMaterialCost{{ResourceKey: "lucky_coin", Amount: cost}}}
		if _, err := c.Costs.DebitMaterialCostTx(ctx, scope.Tx, scope.Actor.PlayerID, material, scope.GrantOperation); err != nil {
			return appevents.ClaimResult{}, err
		}
	}
	if err := c.saveState(ctx, scope, next, stored, found); err != nil {
		return appevents.ClaimResult{}, err
	}
	return appevents.ClaimResult{
		Awards:        awards,
		Counters:      map[string]int64{"scratch_times": next.ScratchTimes, "more_num": next.MoreNum},
		ScratchStatus: next.Steps,
		CardPos:       next.Revealed,
	}, nil
}

// cardLines expands one card gift and repeats it for the pending multiplier.
func (c *Child) cardLines(ctx context.Context, scope appevents.MutationScope, giftID, multiplier int64) ([]events.RewardLine, error) {
	lines, found, err := c.Gifts.GiftTxAtRevision(ctx, scope.Tx, scope.ContentRevision, giftID)
	if err != nil {
		return nil, err
	}
	if !found || len(lines) == 0 {
		return nil, appevents.ErrCatalogueMissing
	}
	if multiplier < 1 {
		multiplier = 1
	}
	out := make([]events.RewardLine, 0, int64(len(lines))*multiplier)
	for ; multiplier > 0; multiplier-- {
		out = append(out, lines...)
	}
	return out, nil
}

func (c *Child) decodeReply(ctx context.Context, scope appevents.MutationScope, state d.DecodeState, counts d.DecodeMissionCounts) (json.RawMessage, error) {
	owned, err := c.pendantIDs(ctx, scope.Tx, scope.Actor.PlayerID)
	if err != nil {
		return nil, err
	}
	awarded, err := c.bingoFlags(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence.ID)
	if err != nil {
		return nil, err
	}
	return json.Marshal(d.DecodeDetails(state, owned, awarded, counts))
}

func (c *Child) active(scope appevents.MutationScope) error {
	at := scope.TimedOperation.DecisionAt()
	if at.IsZero() || !scope.Occurrence.Active(at) {
		return refused("the activity is not running")
	}
	return nil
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

func (c *Child) pendantIDs(ctx context.Context, q tx.Queryer, playerID identity.PlayerID) ([]int64, error) {
	stacks, err := c.Stacks.ListStacksTx(ctx, q, playerID)
	if err != nil {
		return nil, err
	}
	owned := make(map[int64]struct{}, len(stacks))
	for _, stack := range stacks {
		if stack.Quantity > 0 {
			owned[stack.ItemID] = struct{}{}
		}
	}
	out := make([]int64, 0, len(d.DecodePendantIDs))
	for _, itemID := range d.DecodePendantIDs {
		if _, found := owned[itemID]; found {
			out = append(out, itemID)
		}
	}
	return out, nil
}

func (c *Child) bingoFlags(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrenceID int64) ([]int64, error) {
	rows, err := c.Claims.RecentClaimsTx(ctx, q, int64(playerID), occurrenceID, d.DecodeBingoPeriod, d.DecodeRewardRows)
	if err != nil {
		return nil, err
	}
	flags := make([]int64, d.DecodeRewardRows)
	for _, row := range rows {
		if row.Tier >= 1 && row.Tier <= d.DecodeRewardRows {
			flags[row.Tier-1] = 1
		}
	}
	return flags, nil
}

func (c *Child) loadDecodeState(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrenceID int64) (d.DecodeState, appevents.Claim, bool, error) {
	stored, body, found, err := c.loadState(ctx, q, playerID, occurrenceID)
	if err != nil {
		return d.DecodeState{}, appevents.Claim{}, false, err
	}
	if !found || len(body) == 0 {
		return d.NewDecodeState(), stored, false, nil
	}
	var state d.DecodeState
	if err := json.Unmarshal(body, &state); err != nil {
		return d.DecodeState{}, appevents.Claim{}, false, err
	}
	return state.Normalize(), stored, true, nil
}

// scratchPlayerLevel reads the authoritative level that gates the scratch
// groups; an absent directory row counts as level 0 (ungated groups only).
func (c *Child) scratchPlayerLevel(ctx context.Context, q tx.Queryer, playerID identity.PlayerID) (int64, error) {
	level, found, err := c.Levels.PlayerLevelTx(ctx, q, playerID)
	if err != nil {
		return 0, err
	}
	if !found {
		return 0, nil
	}
	return level, nil
}

func (c *Child) loadScratchState(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrenceID, playerLevel int64) (d.ScratchState, appevents.Claim, bool, error) {
	stored, body, found, err := c.loadState(ctx, q, playerID, occurrenceID)
	if err != nil {
		return d.ScratchState{}, appevents.Claim{}, false, err
	}
	if !found || len(body) == 0 {
		return d.NewScratchState(scratchSeed(occurrenceID, playerID), playerLevel), stored, false, nil
	}
	var state d.ScratchState
	if err := json.Unmarshal(body, &state); err != nil {
		return d.ScratchState{}, appevents.Claim{}, false, err
	}
	return state.Normalize(), stored, true, nil
}

func (c *Child) loadState(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrenceID int64) (appevents.Claim, []byte, bool, error) {
	rows, err := c.Claims.RecentClaimsTx(ctx, q, int64(playerID), occurrenceID, d.StatePeriod, 1)
	if err != nil {
		return appevents.Claim{}, nil, false, err
	}
	if len(rows) == 0 {
		return appevents.Claim{}, nil, false, nil
	}
	return rows[0], rows[0].AwardBody, true, nil
}

// saveState stores the whole mutable board in one claim row. The MutationRunner
// holds the player root lock, so the read-update pair cannot interleave.
func (c *Child) saveState(ctx context.Context, scope appevents.MutationScope, state any, stored appevents.Claim, found bool) error {
	body, err := json.Marshal(state)
	if err != nil {
		return err
	}
	if !found {
		claim := appevents.Claim{
			PlayerID: int64(scope.Actor.PlayerID), OccurrenceID: scope.Occurrence.ID, Tier: 1,
			Period: d.StatePeriod, Choice: 1, ClaimedAt: scope.TimedOperation.DecisionAt().UTC(),
			GrantReceipt: fmt.Sprintf("event:%d:%d:state", scope.Occurrence.ID, int64(scope.Actor.PlayerID)),
			AwardBody:    body, PayloadVersion: 1,
		}
		inserted, won, err := c.Claims.InsertClaimTx(ctx, scope.Tx, claim)
		if err != nil {
			return err
		}
		if won {
			return nil
		}
		stored = inserted
	}
	stored.PayloadVersion = 1
	return c.Claims.UpdateClaimReplyTx(ctx, scope.Tx, stored, body)
}

func (c *Child) freeCoinAvailable(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrenceID int64, at time.Time) (bool, error) {
	day := modes.Day(at)
	rows, err := c.Claims.RecentClaimsTx(ctx, q, int64(playerID), occurrenceID, d.ScratchFreeCoinPeriod, 1)
	if err != nil {
		return false, err
	}
	if len(rows) == 0 {
		return true, nil
	}
	return rows[0].Tier != day, nil
}

func (c *Child) nextCoinTier(ctx context.Context, scope appevents.MutationScope) (int64, error) {
	rows, err := c.Claims.RecentClaimsTx(ctx, scope.Tx, int64(scope.Actor.PlayerID), scope.Occurrence.ID, d.ScratchCoinPeriod, 1)
	if err != nil {
		return 0, err
	}
	if len(rows) == 0 {
		return 1, nil
	}
	return rows[0].Tier + 1, nil
}

// SettleMinigameTx settles nothing: every reward grants in its own mutation.
func (c *Child) SettleMinigameTx(ctx context.Context, t tx.Tx, occurrence events.Occurrence, at time.Time) error {
	if c == nil || !c.detailsReady() || t == nil || occurrence.ID <= 0 || at.IsZero() || occurrence.ActivityID != c.ActivityID {
		return appevents.ErrUnavailable
	}
	return nil
}

// PurgeMinigameTx deletes nothing: the board row follows the claim ledger and
// is kept with it.
func (c *Child) PurgeMinigameTx(context.Context, tx.Tx, time.Time, int) (int64, error) {
	return 0, nil
}

// Module is one activity's EA-17 registration.
func Module(child *Child) appevents.Module {
	counters := []string{"score", "energy"}
	if child.ActivityID == d.Activity1055ID {
		counters = []string{"scratch_times", "more_num"}
	}
	return appevents.Module{
		ActivityID: child.ActivityID, Archetype: events.ArchetypeMinigame,
		Details: child, Minigame: child, Catalogue: child, TransactionalClaims: child,
		RewardCounters: counters,
	}
}

func scratchSeed(occurrenceID int64, playerID identity.PlayerID) uint64 {
	sum := sha256.Sum256([]byte(fmt.Sprintf("%d:%d", occurrenceID, int64(playerID))))
	return binary.BigEndian.Uint64(sum[:8])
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

var (
	_ appevents.ActivityDetailBuilder      = (*Child)(nil)
	_ appevents.ExactActivityDetailBuilder = (*Child)(nil)
	_ appevents.TransactionalClaims        = (*Child)(nil)
	_ appevents.MinigameChild              = (*Child)(nil)
	_ appevents.CatalogueReadiness         = (*Child)(nil)
)
