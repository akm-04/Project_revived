// Package wavee10b applies Wave E10B's seven stock activities on the shared
// event foundation: 1050 Sakura Outing (weighted board roll), 1069 Junior Date
// (six priced dates), 1182 New Server Seven-Day Login, 1201 New First Charge,
// 1214 Spring Festival Five Blessings, and the display-only 1110 Proposal
// Battle and 1215 Heavenly Blessings. Every mutation runs through the shared
// MutationRunner and the shared claim ledger; no activity keeps a state table
// of its own, so the wave adds no migration and no MID.
package wavee10b

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	appevents "gxb.local/backend/v2/internal/application/events"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/domain/economy"
	"gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/wavee10b"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/domain/objective"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// Claims reads the shared claim ledger rows of one occurrence: the bounded
// page other windows need and the lossless roll history 1050's board walk
// rebuilds from.
type Claims interface {
	ClaimsForPlayerTx(context.Context, tx.Queryer, int64, int64, int) ([]appevents.Claim, error)
	ClaimsForPlayerPeriodPrefixTx(context.Context, tx.Queryer, int64, int64, string) ([]appevents.Claim, error)
}

// Gifts expands one gift row of the caller-pinned content revision.
type Gifts interface {
	GiftTxAtRevision(context.Context, tx.Queryer, string, int64) ([]events.RewardLine, bool, error)
}

// Charges reads the commerce charge ledger: 1050's per-row roll grants and
// 1201's lifetime first-charge flag.
type Charges interface {
	PlayerChargeCoinCountTx(context.Context, tx.Queryer, identity.PlayerID, time.Time, time.Time, int64) (int64, error)
	LifetimeChargeTx(context.Context, tx.Queryer, identity.PlayerID) (int64, bool, error)
}

// Logins is the shared event login-day state (1003/1200 table), reused by 1050,
// 1182 and 1214 through the same occurrence-keyed row.
type Logins interface {
	LoginDaysTx(context.Context, tx.Queryer, identity.PlayerID, int64) (int64, error)
	PurgeSevenLoginSettledTx(context.Context, tx.Tx, time.Time, int) (int64, error)
}

// Stacks reads the player's canonical item stacks (1214's special blessing).
type Stacks interface {
	ListStacksTx(context.Context, tx.Queryer, identity.PlayerID) ([]economy.StackState, error)
}

// Facts reads the append-only event fact ledger (1214 mission row 2).
type Facts interface {
	SumFactDeltaTx(context.Context, tx.Queryer, identity.PlayerID, string, time.Time, time.Time) (int64, error)
	CountFactDaysTx(context.Context, tx.Queryer, identity.PlayerID, string, int64, time.Time, time.Time) (int64, error)
}

// Spends reads the append-only spend ledger (1214 mission row 4).
type Spends interface {
	SpendWindowTx(context.Context, tx.Queryer, identity.PlayerID, string, time.Time, time.Time) (int64, error)
}

// Gains reads the append-only gain ledger (1214 mission row 3).
type Gains interface {
	GainWindowTx(context.Context, tx.Queryer, identity.PlayerID, string, time.Time, time.Time) (int64, error)
}

// Rewards validates reward lines against the caller's exact content revision.
type Rewards interface {
	CheckRewardsTxAtRevision(context.Context, tx.Queryer, string, []events.RewardLine) error
}

// Child is one Wave E10B activity: MID 229/234 details, the pinned catalogue
// gate and the MID 231 claim all read the same rule table.
type Child struct {
	ActivityID int64
	Claims     Claims
	Gifts      Gifts
	Charges    Charges
	Logins     Logins
	Stacks     Stacks
	Facts      Facts
	Spends     Spends
	Gains      Gains
	Rewards    Rewards
	// Entitlements reserves the shared claim rows and settles the rewards.
	Entitlements appevents.Entitlements
}

func (c *Child) detailsReady() bool {
	if c == nil || c.Claims == nil || c.Gifts == nil {
		return false
	}
	switch c.ActivityID {
	case d.SakuraOutingActivityID:
		return c.Charges != nil && c.Logins != nil
	case d.JuniorDateActivityID:
		return true
	case d.NewServerLoginActivityID:
		return c.Logins != nil
	case d.NewFirstChargeActivityID:
		return c.Charges != nil
	case d.WufuActivityID:
		return c.Logins != nil && c.Stacks != nil && c.Facts != nil && c.Spends != nil && c.Gains != nil
	default:
		return false
	}
}

func (c *Child) claimReady() bool {
	return c != nil && c.detailsReady() && c.Entitlements.Claims != nil &&
		c.Entitlements.Grant.Grants != nil
}

// DetailsTx builds the MID 229/234 details object from indexed reads only. It
// never writes and never advances shared state.
func (c *Child) DetailsTx(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, at time.Time) (map[string]any, error) {
	if !c.detailsReady() || q == nil || !playerID.Valid() || occurrence.ID <= 0 || at.IsZero() ||
		occurrence.ActivityID != c.ActivityID {
		return nil, appevents.ErrUnavailable
	}
	claims, err := c.Claims.ClaimsForPlayerTx(ctx, q, int64(playerID), occurrence.ID, appevents.MaxClaimsLimit)
	if err != nil {
		return nil, err
	}
	switch c.ActivityID {
	case d.SakuraOutingActivityID:
		return c.sakuraDetails(ctx, q, playerID, occurrence, at, claims)
	case d.JuniorDateActivityID:
		return d.JuniorDateDetails(claimedTiers(claims, d.JuniorDateSteps)), nil
	case d.NewServerLoginActivityID:
		return c.loginDetails(ctx, q, playerID, occurrence, claims)
	case d.NewFirstChargeActivityID:
		return c.firstChargeDetails(ctx, q, playerID, claims)
	case d.WufuActivityID:
		return c.wufuDetails(ctx, q, playerID, occurrence, at, claims)
	default:
		return nil, appevents.ErrUnavailable
	}
}

// ExactDetailsTx pins the details projection to the occurrence's exact
// definition revision; the caller already checked that revision.
func (c *Child) ExactDetailsTx(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, definition appevents.DefinitionRecord, at time.Time) (map[string]any, error) {
	if definition.ContentRevision == "" {
		return nil, appevents.ErrCatalogueMissing
	}
	return c.DetailsTx(ctx, q, playerID, occurrence, at)
}

func (c *Child) sakuraDetails(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, at time.Time, _ []appevents.Claim) (map[string]any, error) {
	rolls, err := c.sakuraRolls(ctx, q, playerID, occurrence.ID)
	if err != nil {
		return nil, err
	}
	grants, err := c.sakuraRollGrants(ctx, q, playerID, occurrence, at)
	if err != nil {
		return nil, err
	}
	progress, err := d.SakuraProgressOf(grants, rolls)
	if err != nil {
		return nil, err
	}
	return d.SakuraDetails(progress), nil
}

func (c *Child) loginDetails(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, claims []appevents.Claim) (map[string]any, error) {
	loginDays, err := c.Logins.LoginDaysTx(ctx, q, playerID, occurrence.ID)
	if err != nil {
		return nil, err
	}
	return d.NewServerLoginDetails(loginDays, claimedTiers(claims, d.NewServerLoginDays))
}

func (c *Child) firstChargeDetails(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, claims []appevents.Claim) (map[string]any, error) {
	charge, rooted, err := c.Charges.LifetimeChargeTx(ctx, q, playerID)
	if err != nil {
		return nil, err
	}
	return d.NewFirstChargeDetails(hasClaim(claims, 1), charge > 0 || rooted), nil
}

func (c *Child) wufuDetails(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, at time.Time, claims []appevents.Claim) (map[string]any, error) {
	counts, err := c.wufuCounts(ctx, q, playerID, occurrence, at)
	if err != nil {
		return nil, err
	}
	special, err := c.specialFuCount(ctx, q, playerID)
	if err != nil {
		return nil, err
	}
	return d.WufuDetails(counts, claimedTiers(claims, d.WufuFinalTier), special)
}

// wufuCounts fills the five mission counters from the shared ledgers over the
// occurrence window. The medal-day scan walks at most the 14-day occurrence
// length plus one boundary day.
func (c *Child) wufuCounts(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, at time.Time) ([]int64, error) {
	from, to := occurrenceWindow(occurrence, at)
	if !to.After(from) {
		return d.WufuCounts(0, 0, 0, 0), nil
	}
	loginDays, err := c.Logins.LoginDaysTx(ctx, q, playerID, occurrence.ID)
	if err != nil {
		return nil, err
	}
	medalDays, err := c.medalDays(ctx, q, playerID, from, to)
	if err != nil {
		return nil, err
	}
	bagGains, err := c.Gains.GainWindowTx(ctx, q, playerID, appevents.ItemGainResource(d.WufuBagItemID), from, to)
	if err != nil {
		return nil, err
	}
	crystalSpend, err := c.Spends.SpendWindowTx(ctx, q, playerID, appevents.ScalarSpendResource("crystal"), from, to)
	if err != nil {
		return nil, err
	}
	return d.WufuCounts(loginDays, medalDays, bagGains, crystalSpend), nil
}

// medalDays counts the game days in [from, to) that earned at least
// d.WufuMedalThreshold daily activity medals. The fact owner's day bucket is
// uncapped, so a permanent occurrence never stops counting after 400 days.
func (c *Child) medalDays(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, from, to time.Time) (int64, error) {
	return c.Facts.CountFactDaysTx(ctx, q, playerID, objective.DailyQuestMedalKind, d.WufuMedalThreshold, from, to)
}

// sakuraRolls reads the complete ordinal history of one occurrence; the
// bounded claim page cannot rebuild a walk longer than 1000 rolls.
func (c *Child) sakuraRolls(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrenceID int64) ([]d.SakuraRoll, error) {
	claims, err := c.Claims.ClaimsForPlayerPeriodPrefixTx(ctx, q, int64(playerID), occurrenceID, d.SakuraRollPeriodPrefix)
	if err != nil {
		return nil, err
	}
	return d.SakuraRollsOf(recordsOf(claims))
}

func (c *Child) specialFuCount(ctx context.Context, q tx.Queryer, playerID identity.PlayerID) (int64, error) {
	stacks, err := c.Stacks.ListStacksTx(ctx, q, playerID)
	if err != nil {
		return 0, err
	}
	for _, stack := range stacks {
		if stack.ItemID == d.WufuSpecialItemID {
			return stack.Quantity, nil
		}
	}
	return 0, nil
}

// CheckCatalogueTx is the pinned-catalogue gate: every gift and item the
// activity can grant must resolve from the caller's exact content revision.
func (c *Child) CheckCatalogueTx(ctx context.Context, q tx.Queryer, activityID int64, revision string) error {
	if c == nil || q == nil || activityID != c.ActivityID || revision == "" {
		return appevents.ErrCatalogueMissing
	}
	switch activityID {
	case d.SakuraOutingActivityID:
		return c.checkGifts(ctx, q, revision, d.SakuraGiftIDs())
	case d.JuniorDateActivityID:
		return c.checkGifts(ctx, q, revision, d.JuniorDateGiftIDs())
	case d.NewServerLoginActivityID:
		return c.checkGifts(ctx, q, revision, d.NewServerLoginGiftIDs())
	case d.NewFirstChargeActivityID:
		return c.checkGifts(ctx, q, revision, []int64{d.NewFirstChargeGiftID})
	case d.WufuActivityID:
		if err := c.checkGifts(ctx, q, revision, d.WufuGiftIDs()); err != nil {
			return err
		}
		return c.checkRewards(ctx, q, revision, []events.RewardLine{
			{Kind: events.RewardKindItem, ItemID: d.WufuBagItemID, Amount: 1},
			{Kind: events.RewardKindItem, ItemID: d.WufuSpecialItemID, Amount: 1},
		})
	default:
		return appevents.ErrCatalogueMissing
	}
}

func (c *Child) checkGifts(ctx context.Context, q tx.Queryer, revision string, giftIDs []int64) error {
	if c.Gifts == nil {
		return appevents.ErrUnavailable
	}
	for _, giftID := range giftIDs {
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
// answered an exact receipt replay before this body runs.
func (c *Child) ClaimRewardTx(ctx context.Context, scope appevents.MutationScope, request appevents.RewardRequest) (appevents.ClaimResult, error) {
	if !c.claimReady() || request.ActivityID != c.ActivityID || scope.Tx == nil || scope.Occurrence.ID <= 0 {
		return appevents.ClaimResult{}, appevents.ErrUnavailable
	}
	switch c.ActivityID {
	case d.SakuraOutingActivityID:
		return c.claimSakura(ctx, scope, request)
	case d.JuniorDateActivityID:
		return c.claimJuniorDate(ctx, scope, request)
	case d.NewServerLoginActivityID:
		return c.claimLoginDay(ctx, scope, request)
	case d.NewFirstChargeActivityID:
		return c.claimFirstCharge(ctx, scope, request)
	case d.WufuActivityID:
		return c.claimWufu(ctx, scope, request)
	default:
		return appevents.ClaimResult{}, appevents.ErrUnavailable
	}
}

// claimSakura spends one roll. The window calls getActivityReward(1050, nil)
// and reads current_index, offset_index, times and rounds from the reply
// (Activity1050.lua:131-196).
func (c *Child) claimSakura(ctx context.Context, scope appevents.MutationScope, request appevents.RewardRequest) (appevents.ClaimResult, error) {
	if request.HasAward || request.Choice != 0 || len(request.ChoiceIDs) != 0 || request.SubAwardID != 0 {
		return appevents.ClaimResult{}, appevents.ErrClaimMalformed
	}
	at := scope.TimedOperation.DecisionAt()
	if at.IsZero() || !scope.Occurrence.Active(at) {
		return appevents.ClaimResult{}, refused("the activity is not running")
	}
	rolls, err := c.sakuraRolls(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence.ID)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	grants, err := c.sakuraRollGrants(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence, at)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	progress, err := d.SakuraProgressOf(grants, rolls)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	if progress.Times <= 0 {
		return appevents.ClaimResult{}, refused("no roll is available")
	}
	ordinal := int64(len(rolls)) + 1
	seed := scope.GrantOperation.Derive("events.wavee10b.1050/v1", uint64(ordinal))
	target, err := d.SakuraDraw(seed, d.SakuraCells())
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	offset, err := d.SakuraOffset(progress.CurrentIndex, target)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	period := d.SakuraRollPeriod(ordinal)
	receipt := sakuraReceipt(scope, period)
	// Choice stays 1: the shared ledger column holds 1..10, and the landed
	// cells already carry the whole walk.
	_, inserted, err := c.Entitlements.Claims.InsertClaimTx(ctx, scope.Tx, appevents.Claim{
		PlayerID: int64(scope.Actor.PlayerID), OccurrenceID: scope.Occurrence.ID, Tier: target, Period: period,
		Choice: 1, ClaimedAt: at.UTC(), GrantReceipt: receipt,
	})
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	if !inserted {
		return appevents.ClaimResult{}, refused("that roll was already settled")
	}
	lines, err := c.sakuraRewardLines(ctx, scope, target, progress.TotalSteps, offset)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	awards := []map[string]any{}
	if len(lines) != 0 {
		if awards, err = c.Entitlements.Grant.GrantLines(ctx, scope.Tx, scope.Actor, scope.GrantOperation,
			&scope.Occurrence, lines, scope.ContentRevision, receipt); err != nil {
			return appevents.ClaimResult{}, err
		}
	}
	nextRolls, err := c.sakuraRolls(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence.ID)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	next, err := d.SakuraProgressOf(grants, nextRolls)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	return appevents.ClaimResult{
		Awards: awards,
		Counters: map[string]int64{
			"current_index": target,
			"offset_index":  offset,
			"times":         next.Times,
			"rounds":        next.Rounds,
		},
	}, nil
}

// sakuraRewardLines is the landed cell's gift plus one lap gift for each lap
// this move completed.
func (c *Child) sakuraRewardLines(ctx context.Context, scope appevents.MutationScope, cell, previousSteps, offset int64) ([]events.RewardLine, error) {
	lines := make([]events.RewardLine, 0, 2)
	if giftID, servable := d.SakuraCellGift(cell); servable {
		gift, err := c.giftLines(ctx, scope.Tx, scope.ContentRevision, giftID)
		if err != nil {
			return nil, err
		}
		lines = append(lines, gift...)
	}
	totalSteps := previousSteps + offset
	lapsBefore := previousSteps / d.SakuraBoardSize
	lapsAfter := totalSteps / d.SakuraBoardSize
	for lap := lapsBefore + 1; lap <= lapsAfter; lap++ {
		giftID, found := d.SakuraLapGift(lap)
		if !found {
			continue
		}
		gift, err := c.giftLines(ctx, scope.Tx, scope.ContentRevision, giftID)
		if err != nil {
			return nil, err
		}
		lines = append(lines, gift...)
	}
	return lines, nil
}

// claimJuniorDate buys the next date step with diamonds (Activity1069.lua:184).
func (c *Child) claimJuniorDate(ctx context.Context, scope appevents.MutationScope, request appevents.RewardRequest) (appevents.ClaimResult, error) {
	if !request.HasAward || request.Choice != 0 || len(request.ChoiceIDs) != 0 {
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
	step := d.JuniorDateNextStep(claimedTiers(claims, d.JuniorDateSteps))
	if step == 0 || request.AwardID != step {
		return appevents.ClaimResult{}, refused("the date step is out of order")
	}
	row, found := d.JuniorDateStepOf(step)
	if !found {
		return appevents.ClaimResult{}, appevents.ErrClaimMalformed
	}
	cost := appi5.MaterialCost{Scalars: []appi5.ScalarMaterialCost{{ResourceKey: "crystal", Amount: row.Cost}}}
	result, err := c.Entitlements.ClaimPurchaseTx(ctx, scope,
		appevents.Entitlement{RowID: step, Period: appevents.PermanentPeriod(), Choice: 1}, cost,
		func(ctx context.Context, read appevents.RewardReadScope) ([]events.RewardLine, error) {
			if !read.Occurrence.Active(read.DecisionAt) {
				return nil, refused("the activity is not running")
			}
			return c.giftLines(ctx, read.Query, read.ContentRevision, row.GiftID)
		})
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	refreshed, err := c.Claims.ClaimsForPlayerTx(ctx, scope.Tx, int64(scope.Actor.PlayerID), scope.Occurrence.ID, appevents.MaxClaimsLimit)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	return appevents.ClaimResult{Awards: result.Awards,
		Counters: map[string]int64{"step": d.JuniorDateNextStep(claimedTiers(refreshed, d.JuniorDateSteps))}}, nil
}

// claimLoginDay serves 1182's next counted login day. The stock window calls
// getActivityReward(1182, nil) and omits award_id (SevenDayLoginWindow.lua:170);
// an explicit award_id is still accepted for the counted day.
func (c *Child) claimLoginDay(ctx context.Context, scope appevents.MutationScope, request appevents.RewardRequest) (appevents.ClaimResult, error) {
	if request.Choice != 0 || len(request.ChoiceIDs) != 0 {
		return appevents.ClaimResult{}, appevents.ErrClaimMalformed
	}
	at := scope.TimedOperation.DecisionAt()
	if at.IsZero() || scope.Occurrence.State(at) != events.PhaseRunning {
		return appevents.ClaimResult{}, refused("the activity is not running")
	}
	claims, err := c.Claims.ClaimsForPlayerTx(ctx, scope.Tx, int64(scope.Actor.PlayerID), scope.Occurrence.ID, appevents.MaxClaimsLimit)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	loginDays, err := c.Logins.LoginDaysTx(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence.ID)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	claimed := claimedTiers(claims, d.NewServerLoginDays)
	awardID := request.AwardID
	if !request.HasAward {
		day, claimable, err := d.NewServerLoginUnclaimedDay(loginDays, claimed)
		if err != nil {
			return appevents.ClaimResult{}, claimError(err)
		}
		if !claimable {
			return appevents.ClaimResult{}, refused("no login day is claimable")
		}
		awardID = day
	}
	if err := d.NewServerLoginNextDay(loginDays, claimed, awardID); err != nil {
		return appevents.ClaimResult{}, claimError(err)
	}
	giftID, _ := d.NewServerLoginGift(awardID)
	result, err := c.Entitlements.ClaimTx(ctx, scope,
		appevents.Entitlement{RowID: awardID, Period: appevents.PermanentPeriod(), Choice: 1},
		func(ctx context.Context, read appevents.RewardReadScope) ([]events.RewardLine, error) {
			return c.giftLines(ctx, read.Query, read.ContentRevision, giftID)
		})
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	return appevents.ClaimResult{Awards: result.Awards}, nil
}

// claimFirstCharge serves 1201's single gift once a charge qualifies it
// (FirstChargeNewWindow.lua:177-190).
func (c *Child) claimFirstCharge(ctx context.Context, scope appevents.MutationScope, request appevents.RewardRequest) (appevents.ClaimResult, error) {
	if !request.HasAward || request.AwardID != 1 || request.Choice != 0 || len(request.ChoiceIDs) != 0 {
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
	if hasClaim(claims, 1) {
		return appevents.ClaimResult{}, refused("the first charge was already claimed")
	}
	result, err := c.Entitlements.ClaimTx(ctx, scope,
		appevents.Entitlement{RowID: 1, Period: appevents.PermanentPeriod(), Choice: 1},
		func(ctx context.Context, read appevents.RewardReadScope) ([]events.RewardLine, error) {
			charge, rooted, err := c.Charges.LifetimeChargeTx(ctx, read.Query, read.Actor.PlayerID)
			if err != nil {
				return nil, err
			}
			if charge <= 0 && !rooted {
				return nil, refused("the first charge is not met")
			}
			return c.giftLines(ctx, read.Query, read.ContentRevision, d.NewFirstChargeGiftID)
		})
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	return appevents.ClaimResult{Awards: result.Awards}, nil
}

// claimWufu serves one mission reward or the final reward
// (ActivityWufuMainWindow.lua:174-190).
func (c *Child) claimWufu(ctx context.Context, scope appevents.MutationScope, request appevents.RewardRequest) (appevents.ClaimResult, error) {
	if !request.HasAward || request.Choice != 0 || len(request.ChoiceIDs) != 0 {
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
	counts, err := c.wufuCounts(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence, at)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	if err := d.WufuClaim(counts, claimedTiers(claims, d.WufuFinalTier), request.AwardID); err != nil {
		return appevents.ClaimResult{}, claimError(err)
	}
	giftID := d.WufuFinalGiftID
	if request.AwardID != d.WufuFinalTier {
		mission, _ := d.WufuMissionOf(request.AwardID)
		giftID = mission.GiftID
	}
	result, err := c.Entitlements.ClaimTx(ctx, scope,
		appevents.Entitlement{RowID: request.AwardID, Period: appevents.PermanentPeriod(), Choice: 1},
		func(ctx context.Context, read appevents.RewardReadScope) ([]events.RewardLine, error) {
			return c.giftLines(ctx, read.Query, read.ContentRevision, giftID)
		})
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	return appevents.ClaimResult{Awards: result.Awards}, nil
}

func (c *Child) sakuraRollGrants(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, at time.Time) (int64, error) {
	loginDays, err := c.Logins.LoginDaysTx(ctx, q, playerID, occurrence.ID)
	if err != nil {
		return 0, err
	}
	from, to := occurrenceWindow(occurrence, at)
	chargeRolls := int64(0)
	if to.After(from) && c.Charges != nil {
		chargeRolls, err = c.Charges.PlayerChargeCoinCountTx(ctx, q, playerID, from, to, d.SakuraChargePerRoll)
		if err != nil {
			return 0, err
		}
	}
	return loginDays + chargeRolls, nil
}

func (c *Child) giftLines(ctx context.Context, q tx.Queryer, revision string, giftID int64) ([]events.RewardLine, error) {
	lines, found, err := c.Gifts.GiftTxAtRevision(ctx, q, revision, giftID)
	if err != nil {
		return nil, err
	}
	if !found || len(lines) == 0 {
		return nil, appevents.ErrCatalogueMissing
	}
	return lines, nil
}

// SettleMinigameTx settles nothing: every award is a per-player claim.
func (*Child) SettleMinigameTx(context.Context, tx.Tx, events.Occurrence, time.Time) error {
	return nil
}

// PurgeMinigameTx deletes one bounded batch of shared login-day rows 15 days
// after their occurrence settled; 1182 and 1214 both key that table.
func (c *Child) PurgeMinigameTx(ctx context.Context, t tx.Tx, settledBefore time.Time, limit int) (int64, error) {
	if c == nil || c.Logins == nil || t == nil || settledBefore.IsZero() || limit <= 0 {
		return 0, nil
	}
	switch c.ActivityID {
	case d.NewServerLoginActivityID, d.WufuActivityID, d.SakuraOutingActivityID:
		return c.Logins.PurgeSevenLoginSettledTx(ctx, t, settledBefore, limit)
	default:
		return 0, nil
	}
}

// AllowsNoAwardClaim reports the stock MID 231 shape: 1050 and 1182 call
// getActivityReward with no award id (Activity1050.lua:131,
// SevenDayLoginWindow.lua:170).
func (c *Child) AllowsNoAwardClaim() bool {
	return c != nil &&
		(c.ActivityID == d.SakuraOutingActivityID || c.ActivityID == d.NewServerLoginActivityID)
}

// Module is one activity's EA-17 registration.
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
	switch child.ActivityID {
	case d.SakuraOutingActivityID:
		module.RewardCounters = []string{"current_index", "offset_index", "times", "rounds"}
	case d.JuniorDateActivityID:
		module.RewardCounters = []string{"step"}
	}
	return module
}

func recordsOf(claims []appevents.Claim) []d.Record {
	out := make([]d.Record, 0, len(claims))
	for _, claim := range claims {
		out = append(out, d.Record{Tier: claim.Tier, Period: claim.Period})
	}
	return out
}

// claimedTiers keeps the permanent claim tiers within 1..maximum.
func claimedTiers(claims []appevents.Claim, maximum int64) []int64 {
	out := make([]int64, 0, len(claims))
	for _, claim := range claims {
		if claim.Period != appevents.ClaimPeriodPermanent || claim.Tier < 1 || claim.Tier > maximum {
			continue
		}
		out = append(out, claim.Tier)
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

// occurrenceWindow is [starts_at, min(at, ends_at)) for the ledger reads.
func occurrenceWindow(occurrence events.Occurrence, at time.Time) (time.Time, time.Time) {
	from := occurrence.StartsAt.UTC()
	to := at.UTC()
	if occurrence.EndsAt != nil && occurrence.EndsAt.Before(to) {
		to = occurrence.EndsAt.UTC()
	}
	return from, to
}

func sakuraReceipt(scope appevents.MutationScope, period string) string {
	return "events:wavee10b:1050:" + strconv.FormatInt(scope.Occurrence.ID, 10) + ":" +
		strconv.FormatInt(int64(scope.Actor.PlayerID), 10) + ":" + period
}

func claimError(err error) error {
	if errors.Is(err, d.ErrInvalid) {
		return appevents.ErrClaimMalformed
	}
	if errors.Is(err, d.ErrRefused) {
		return appevents.ErrClaimRejected
	}
	return err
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
