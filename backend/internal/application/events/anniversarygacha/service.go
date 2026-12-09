// Package anniversarygacha applies event 1187 Anniversary Gacha 2: MID 229/234
// details, the award-less MID 231 1x/10x pull, the dedicated MID 3107
// ACTIVITY_1187_AWARD guarantee claim and the settlement/purge arm. Every
// mutation runs through the shared MutationRunner and ChoiceGrant seams.
package anniversarygacha

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	appevents "gxb.local/backend/v2/internal/application/events"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/anniversarygacha"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/domain/modes"
	"gxb.local/backend/v2/internal/domain/objective"
	domainsummon "gxb.local/backend/v2/internal/domain/summon"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

const (
	claimGiftAction = "claim_gift"
	claimGiftSchema = "gxb.events.anniversarygacha.claim_gift.v1"
)

// Store is the event 1187 state port.
type Store interface {
	ReadAnniversaryGachaStateTx(context.Context, tx.Queryer, int64, identity.PlayerID) (d.State, bool, error)
	LockAnniversaryGachaStateTx(context.Context, tx.Tx, int64, identity.PlayerID, d.State, time.Time) (d.State, error)
	SaveAnniversaryGachaStateTx(context.Context, tx.Tx, int64, identity.PlayerID, d.State, time.Time) error
	PurgeAnniversaryGachaSettledTx(context.Context, tx.Tx, time.Time, int) (int64, error)
}

// Logins is the shared login-day read (the seven-login occurrence state the
// login reconciler advances once per distinct game day).
type Logins interface {
	LoginDaysTx(context.Context, tx.Queryer, identity.PlayerID, int64) (int64, error)
}

// Facts is the shared event fact read.
type Facts interface {
	SumFactDeltaTx(context.Context, tx.Queryer, identity.PlayerID, string, time.Time, time.Time) (int64, error)
}

// ChargeCoins counts event coins earned by separate paid rows (rule 4).
type ChargeCoins interface {
	PlayerChargeCoinCountTx(context.Context, tx.Queryer, identity.PlayerID, time.Time, time.Time, int64) (int64, error)
}

// TradingCardRateReader reads the summon owner's event gachapon summon_coin
// rate (TRADING_CARD_SUMMON_GRANT_V1); a nil reader pays nothing.
type TradingCardRateReader interface {
	GachaponTradingCardsTx(context.Context, tx.Queryer, string) (int64, error)
}

// GiftRequest is the parsed MID 3107 request.
type GiftRequest struct {
	ActivityID int64 `json:"activity_id"`
	AwardID    int64 `json:"award_id"`
}

// Child is event 1187's module. Mutations is a pointer so composition can
// attach the shared runner after the module list exists.
type Child struct {
	Store        Store
	Logins       Logins
	Facts        Facts
	ChargeCoins  ChargeCoins
	TradingCards TradingCardRateReader
	Grant        appevents.ChoiceGrant
	Mutations    *appevents.MutationRunner
}

func (c *Child) detailsReady() bool {
	return c != nil && c.Store != nil && c.Logins != nil && c.Facts != nil && c.ChargeCoins != nil
}

func (c *Child) mutationReady() bool {
	return c.detailsReady() && c.Grant.Grants != nil
}

func (c *Child) claimReady() bool {
	return c.mutationReady() && c.Mutations != nil
}

// CheckCatalogueTx is the pinned-catalogue gate. The two drop pools are
// compiled tables rather than a stored catalogue row, so a non-empty revision
// the deploy pinned is the whole requirement (as in flipgift).
func (c *Child) CheckCatalogueTx(_ context.Context, q tx.Queryer, activityID int64, revision string) error {
	if c == nil || q == nil || activityID != d.ActivityID || revision == "" {
		return appevents.ErrCatalogueMissing
	}
	return nil
}

// DetailsTx builds the MID 229/234 object from indexed reads only.
func (c *Child) DetailsTx(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, at time.Time) (map[string]any, error) {
	if !c.detailsReady() || q == nil || !playerID.Valid() || occurrence.ID <= 0 || at.IsZero() ||
		occurrence.ActivityID != d.ActivityID {
		return nil, d.ErrInvalid
	}
	state, found, err := c.Store.ReadAnniversaryGachaStateTx(ctx, q, occurrence.ID, playerID)
	if err != nil {
		return nil, err
	}
	if !found {
		state = d.NewState()
	}
	coins, err := c.coins(ctx, q, playerID, occurrence, at, state)
	if err != nil {
		return nil, err
	}
	curNum, record := d.RecordInfo(state.Draws, state.Claimed)
	return d.Details{ServerTime: at.Unix(), Times: coins, CurNum: curNum, Record: record}.Object(), nil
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

// ClaimRewardTx serves the award-less MID 231 pull. The client's sub_award_id
// 1 pulls once and 2 pulls ten (or the remaining coins).
func (c *Child) ClaimRewardTx(ctx context.Context, scope appevents.MutationScope, request appevents.RewardRequest) (appevents.ClaimResult, error) {
	if !c.mutationReady() {
		return appevents.ClaimResult{}, appevents.ErrUnavailable
	}
	if request.ActivityID != d.ActivityID || request.HasAward || request.Choice != 0 ||
		len(request.ChoiceIDs) > 0 || request.SubAwardID < 1 || request.SubAwardID > 2 {
		return appevents.ClaimResult{}, appevents.ErrClaimMalformed
	}
	at := scope.TimedOperation.DecisionAt()
	if at.IsZero() || scope.Occurrence.State(at) != events.PhaseRunning {
		return appevents.ClaimResult{}, fmt.Errorf("%w: the activity is not running", appevents.ErrClaimRejected)
	}
	state, err := c.Store.LockAnniversaryGachaStateTx(ctx, scope.Tx, scope.Occurrence.ID, scope.Actor.PlayerID, d.NewState(), at)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	coins, err := c.coins(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence, at, state)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	count, err := d.DrawCount(request.SubAwardID, coins)
	if err != nil {
		return appevents.ClaimResult{}, ruleError(err)
	}
	result, err := d.Pull(state, count, drawFrom(scope.TimedOperation.Operation()))
	if err != nil {
		return appevents.ClaimResult{}, ruleError(err)
	}
	tokens, err := c.tradingCardTokens(ctx, scope.Tx, scope.ContentRevision, count)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	if tokens > 0 {
		// The summon_coin settles with the pull's drops in the same transaction.
		result.Awards = append(result.Awards, events.RewardLine{Kind: events.RewardKindCurrency, ResourceKey: domainsummon.TradingCardResourceKey, Amount: tokens})
	}
	businessKey := fmt.Sprintf("event:%d:%d:anniversarygacha-pull:%s", scope.Occurrence.ID, int64(scope.Actor.PlayerID), scope.TimedOperation.Operation().ID.String())
	awards, err := c.Grant.SettlePurchaseTx(ctx, scope.Tx, scope.Actor, scope.GrantOperation, &scope.Occurrence, result.Awards, appi5.MaterialCost{}, scope.ContentRevision, businessKey, false)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	if err := c.Store.SaveAnniversaryGachaStateTx(ctx, scope.Tx, scope.Occurrence.ID, scope.Actor.PlayerID, result.State, at); err != nil {
		return appevents.ClaimResult{}, err
	}
	curNum, record := d.RecordInfo(result.State.Draws, result.State.Claimed)
	return appevents.ClaimResult{Awards: awards, RecordInfo: &appevents.RecordInfo{CurNum: curNum, Record: record}}, nil
}

// AllowsNoAwardClaim keeps the stock award-less MID 231 request shape.
func (*Child) AllowsNoAwardClaim() bool { return true }

// ClaimGift serves MID 3107 ACTIVITY_1187_AWARD: one due guarantee gift.
func (c *Child) ClaimGift(ctx context.Context, actor identity.ActorContext, request GiftRequest, op operation.Context) (map[string]any, error) {
	if !c.claimReady() {
		return nil, appevents.ErrUnavailable
	}
	if request.ActivityID != d.ActivityID || request.AwardID != 1 {
		return nil, appevents.ErrClaimMalformed
	}
	parameters, err := json.Marshal(request)
	if err != nil {
		return nil, err
	}
	mutation := appevents.MutationRequest{ActivityID: d.ActivityID, Action: claimGiftAction,
		Parameters: parameters, ResultSchema: claimGiftSchema, PolicyVersion: d.PolicyID}
	raw, err := c.Mutations.Run(ctx, actor, op, mutation, func(cctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
		return c.claimGift(cctx, scope)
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

func (c *Child) claimGift(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
	at := scope.TimedOperation.DecisionAt()
	if at.IsZero() || scope.Occurrence.State(at) != events.PhaseRunning {
		return nil, fmt.Errorf("%w: the activity is not running", appevents.ErrClaimRejected)
	}
	state, err := c.Store.LockAnniversaryGachaStateTx(ctx, scope.Tx, scope.Occurrence.ID, scope.Actor.PlayerID, d.NewState(), at)
	if err != nil {
		return nil, err
	}
	result, err := d.Claim(state, drawFrom(scope.TimedOperation.Operation()))
	if err != nil {
		return nil, ruleError(err)
	}
	businessKey := fmt.Sprintf("event:%d:%d:anniversarygacha-gift:%s", scope.Occurrence.ID, int64(scope.Actor.PlayerID), scope.TimedOperation.Operation().ID.String())
	awards, err := c.Grant.SettlePurchaseTx(ctx, scope.Tx, scope.Actor, scope.GrantOperation, &scope.Occurrence, result.Awards, appi5.MaterialCost{}, scope.ContentRevision, businessKey, false)
	if err != nil {
		return nil, err
	}
	if err := c.Store.SaveAnniversaryGachaStateTx(ctx, scope.Tx, scope.Occurrence.ID, scope.Actor.PlayerID, result.State, at); err != nil {
		return nil, err
	}
	curNum, record := d.RecordInfo(result.State.Draws, result.State.Claimed)
	return json.Marshal(map[string]any{
		"awards":      awards,
		"record_info": map[string]any{"cur_num": curNum, "record": record},
	})
}

// coins sums the three rule-3/rule-4 sources inside the capped occurrence
// window. Daily-quest active medals are evaluated per canonical 05:00 GMT+8
// game day so partial medals never carry across days and each qualifying day
// awards at most one coin (translation.lua:20121).
func (c *Child) coins(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, at time.Time, state d.State) (int64, error) {
	to := at
	if occurrence.EndsAt != nil && occurrence.EndsAt.Before(to) {
		to = *occurrence.EndsAt
	}
	if !to.After(occurrence.StartsAt) {
		return d.Coins(0, 0, 0, state.Draws), nil
	}
	loginDays, err := c.Logins.LoginDaysTx(ctx, q, playerID, occurrence.ID)
	if err != nil {
		return 0, err
	}
	var medalDays int64
	firstDay := modes.Day(occurrence.StartsAt)
	lastDay := modes.Day(to.Add(-time.Nanosecond))
	for day := firstDay; day <= lastDay; day++ {
		winFrom := modes.DayBegins(day)
		if winFrom.Before(occurrence.StartsAt) {
			winFrom = occurrence.StartsAt
		}
		winTo := modes.DayBegins(day + 1)
		if winTo.After(to) {
			winTo = to
		}
		if !winTo.After(winFrom) {
			continue
		}
		dayMedals, err := c.Facts.SumFactDeltaTx(ctx, q, playerID, objective.DailyQuestMedalKind, winFrom, winTo)
		if err != nil {
			return 0, err
		}
		if dayMedals >= d.MedalPerCoin {
			medalDays++
		}
	}
	chargeCoins, err := c.ChargeCoins.PlayerChargeCoinCountTx(ctx, q, playerID, occurrence.StartsAt, to, d.DiamondsPerCoin)
	if err != nil {
		return 0, err
	}
	return d.Coins(loginDays, medalDays, chargeCoins, state.Draws), nil
}

// SettleMinigameTx settles nothing: every pull and guarantee gift grants at
// once, so no unclaimed reward remains.
func (c *Child) SettleMinigameTx(ctx context.Context, t tx.Tx, occurrence events.Occurrence, at time.Time) error {
	if c == nil || c.Store == nil || t == nil || occurrence.ID <= 0 || at.IsZero() || occurrence.ActivityID != d.ActivityID {
		return d.ErrInvalid
	}
	return nil
}

// PurgeMinigameTx deletes one bounded batch of state rows 15 days after their
// occurrence settled.
func (c *Child) PurgeMinigameTx(ctx context.Context, t tx.Tx, settledBefore time.Time, limit int) (int64, error) {
	if c == nil || c.Store == nil || t == nil || settledBefore.IsZero() || limit <= 0 {
		return 0, d.ErrInvalid
	}
	return c.Store.PurgeAnniversaryGachaSettledTx(ctx, t, settledBefore, limit)
}

// tradingCardTokens is the summon_coin one request of pulls pays; a nil reader
// and a zero rate both pay nothing.
func (c *Child) tradingCardTokens(ctx context.Context, q tx.Queryer, revision string, pulls int64) (int64, error) {
	if c.TradingCards == nil {
		return 0, nil
	}
	rate, err := c.TradingCards.GachaponTradingCardsTx(ctx, q, revision)
	if err != nil {
		return 0, err
	}
	return rate * pulls, nil
}

func drawFrom(operationContext operation.Context) d.Draw {
	return func(label string, ordinal uint64) uint64 {
		derived := operationContext.Derive(label, ordinal)
		return binary.BigEndian.Uint64(derived[:8])
	}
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

var (
	_ appevents.ActivityDetailBuilder = (*Child)(nil)
	_ appevents.TransactionalClaims   = (*Child)(nil)
	_ appevents.MinigameChild         = (*Child)(nil)
	_ appevents.CatalogueReadiness    = (*Child)(nil)
)
