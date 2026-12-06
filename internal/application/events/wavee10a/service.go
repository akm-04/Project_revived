// Package wavee10a applies the six Wave E10A activities on the shared event
// foundation: 1037 Spring Dial, 1068 Gashapon, 1086 VIP Box Draw, 1160 Pet Grow
// Up, 1175 Magic Vending Machine and 1227 Alice Box 2. Every mutation runs
// through the shared MutationRunner; progress lives in the shared claim ledger
// and the shared spend, charge, login and medal reads, so the package keeps no
// state table of its own.
package wavee10a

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
	d "gxb.local/backend/v2/internal/domain/events/wavee10a"
	"gxb.local/backend/v2/internal/domain/grant"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/domain/modes"
	"gxb.local/backend/v2/internal/domain/objective"
	domainsummon "gxb.local/backend/v2/internal/domain/summon"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

const (
	springDialDrawPeriod = "spin"
	gashaponDrawPeriod   = "draw"
	gashaponPityPeriod   = "pity"
	vipBoxDrawPeriod     = "box"
	permanentPeriod      = "permanent"
)

// Claims reads the shared claim ledger rows of one occurrence.
type Claims interface {
	ClaimsForPlayerTx(context.Context, tx.Queryer, int64, int64, int) ([]appevents.Claim, error)
}

// ClaimCounts counts one player's claim rows of one occurrence and period.
type ClaimCounts interface {
	ClaimChoiceCountsTx(context.Context, tx.Queryer, int64, int64, string) (int64, map[int]int64, error)
}

// Gifts expands one gift row of the caller-pinned content revision.
type Gifts interface {
	GiftTxAtRevision(context.Context, tx.Queryer, string, int64) ([]events.RewardLine, bool, error)
}

// Logins reads the shared distinct-login-day count of one occurrence.
type Logins interface {
	LoginDaysTx(context.Context, tx.Queryer, identity.PlayerID, int64) (int64, error)
}

// Facts reads the shared event fact stream.
type Facts interface {
	SumFactDeltaTx(context.Context, tx.Queryer, identity.PlayerID, string, time.Time, time.Time) (int64, error)
}

// ChargeCoins counts a player's separate paid diamond rows in a window.
type ChargeCoins interface {
	PlayerChargeCoinCountTx(context.Context, tx.Queryer, identity.PlayerID, time.Time, time.Time, int64) (int64, error)
}

// Spends reads the typed spend ledger.
type Spends interface {
	SpendWindowTx(context.Context, tx.Queryer, identity.PlayerID, string, time.Time, time.Time) (int64, error)
}

// Privileges reads the canonical VIP snapshot.
type Privileges interface {
	SnapshotTx(context.Context, tx.Queryer, identity.PlayerID, time.Time) (appi5.PrivilegeSnapshot, error)
}

// MagicTargets reads the summon owner's stored Magic target.
type MagicTargets interface {
	ReadTx(context.Context, tx.Queryer, identity.PlayerID) (domainsummon.State, bool, error)
}

// TradingCardRateReader reads the summon owner's event gachapon summon_coin
// rate (TRADING_CARD_SUMMON_GRANT_V1); a nil reader pays nothing.
type TradingCardRateReader interface {
	GachaponTradingCardsTx(context.Context, tx.Queryer, string) (int64, error)
}

// Child is one Wave E10A activity. Mutations is a pointer so composition can
// attach the shared runner after the module list exists.
type Child struct {
	ActivityID   int64
	Claims       Claims
	ClaimCounts  ClaimCounts
	Gifts        Gifts
	Logins       Logins
	Facts        Facts
	ChargeCoins  ChargeCoins
	Spends       Spends
	Privileges   Privileges
	MagicTarget  MagicTargets
	TradingCards TradingCardRateReader
	Costs        appi5.TxMaterialCostDebiter
	Entitlements appevents.Entitlements
	Mutations    *appevents.MutationRunner
}

func (c *Child) detailsReady() bool {
	if c == nil {
		return false
	}
	switch c.ActivityID {
	case d.SpringDialActivityID:
		return c.ClaimCounts != nil && c.Logins != nil && c.ChargeCoins != nil
	case d.GashaponActivityID:
		return c.ClaimCounts != nil && c.Logins != nil && c.Facts != nil && c.ChargeCoins != nil
	case d.VIPBoxDrawActivityID:
		return true
	case d.PetGrowUpActivityID:
		return c.Claims != nil
	case d.MagicVendingActivityID:
		return c.MagicTarget != nil
	case d.AliceBox2ActivityID:
		return c.ClaimCounts != nil && c.Spends != nil
	default:
		return false
	}
}

func (c *Child) grantReady() bool {
	return c != nil && c.Entitlements.Grant.Grants != nil
}

func (c *Child) claimReady() bool {
	if c == nil || !c.detailsReady() || c.Entitlements.Claims == nil {
		return false
	}
	switch c.ActivityID {
	case d.SpringDialActivityID:
		return c.Gifts != nil && c.grantReady()
	case d.GashaponActivityID:
		return c.grantReady()
	case d.VIPBoxDrawActivityID:
		return c.grantReady() && c.Costs != nil && c.Privileges != nil
	case d.PetGrowUpActivityID:
		return c.Gifts != nil && c.grantReady()
	case d.AliceBox2ActivityID:
		return c.Gifts != nil && c.grantReady()
	default:
		return false
	}
}

// DetailsTx builds the MID 229 details object from indexed reads only.
func (c *Child) DetailsTx(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, at time.Time) (map[string]any, error) {
	if !c.detailsReady() || q == nil || !playerID.Valid() || occurrence.ID <= 0 || at.IsZero() ||
		occurrence.ActivityID != c.ActivityID {
		return nil, appevents.ErrUnavailable
	}
	switch c.ActivityID {
	case d.SpringDialActivityID:
		return c.springDialDetails(ctx, q, playerID, occurrence, at)
	case d.GashaponActivityID:
		return c.gashaponDetails(ctx, q, playerID, occurrence, at)
	case d.VIPBoxDrawActivityID:
		return map[string]any{}, nil
	case d.PetGrowUpActivityID:
		return c.petGrowUpDetails(ctx, q, playerID, occurrence)
	case d.MagicVendingActivityID:
		state, found, err := c.MagicTarget.ReadTx(ctx, q, playerID)
		if err != nil {
			return nil, err
		}
		target := int64(0)
		if found {
			target = state.MagicTarget
		}
		return d.MagicVendingDetails(target), nil
	case d.AliceBox2ActivityID:
		return c.aliceBox2Details(ctx, q, playerID, occurrence, at)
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

// CheckCatalogueTx is the pinned-catalogue gate. 1068, 1086 and 1175 grant from
// compiled tables, so a non-empty deploy-pinned revision is their whole gate.
func (c *Child) CheckCatalogueTx(ctx context.Context, q tx.Queryer, activityID int64, revision string) error {
	if c == nil || q == nil || activityID != c.ActivityID || revision == "" {
		return appevents.ErrCatalogueMissing
	}
	var giftIDs []int64
	switch activityID {
	case d.SpringDialActivityID:
		giftIDs = d.SpringDialGiftIDs()
	case d.GashaponActivityID, d.VIPBoxDrawActivityID, d.MagicVendingActivityID:
		return nil
	case d.PetGrowUpActivityID:
		giftIDs = d.PetGrowUpGiftIDs()
	case d.AliceBox2ActivityID:
		giftIDs = d.AliceBox2GiftIDs()
	default:
		return appevents.ErrCatalogueMissing
	}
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

// ClaimRewardTx serves one MID 231 claim of any of the five claiming children.
func (c *Child) ClaimRewardTx(ctx context.Context, scope appevents.MutationScope, request appevents.RewardRequest) (appevents.ClaimResult, error) {
	if c == nil || !c.claimReady() || scope.Tx == nil || scope.Occurrence.ID <= 0 ||
		request.ActivityID != c.ActivityID || len(request.ChoiceIDs) > 0 {
		return appevents.ClaimResult{}, appevents.ErrUnavailable
	}
	switch c.ActivityID {
	case d.SpringDialActivityID:
		return c.claimSpringDial(ctx, scope, request)
	case d.GashaponActivityID:
		return c.claimGashapon(ctx, scope, request)
	case d.VIPBoxDrawActivityID:
		return c.claimVIPBox(ctx, scope, request)
	case d.PetGrowUpActivityID:
		return c.claimPetGrowUp(ctx, scope, request)
	case d.AliceBox2ActivityID:
		return c.claimAliceBox2(ctx, scope, request)
	default:
		return appevents.ClaimResult{}, appevents.ErrUnavailable
	}
}

func (c *Child) springDialDetails(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, at time.Time) (map[string]any, error) {
	to := cappedEnd(occurrence, at)
	draws, byChoice, err := c.ClaimCounts.ClaimChoiceCountsTx(ctx, q, int64(playerID), occurrence.ID, springDialDrawPeriod)
	if err != nil {
		return nil, err
	}
	loginDays, err := c.Logins.LoginDaysTx(ctx, q, playerID, occurrence.ID)
	if err != nil {
		return nil, err
	}
	free := int64(0)
	if loginDays > 0 {
		free = d.SpringDialFreeChances
	}
	paid, err := c.paidRows(ctx, q, playerID, occurrence, to, d.SpringDialDiamondsPerChance)
	if err != nil {
		return nil, err
	}
	stars := byChoice[2] + byChoice[5] + byChoice[9]
	times := d.SpringDialTimes(free, paid, draws, byChoice[7])
	return d.SpringDialDetails(times, stars), nil
}

func (c *Child) gashaponDetails(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, at time.Time) (map[string]any, error) {
	draws, pities, err := c.gashaponCounts(ctx, q, playerID, occurrence.ID)
	if err != nil {
		return nil, err
	}
	coins, err := c.gashaponCoins(ctx, q, playerID, occurrence, at, draws)
	if err != nil {
		return nil, err
	}
	return d.GashaponDetails(at.Unix(), coins, draws, pities), nil
}

func (c *Child) petGrowUpDetails(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence) (map[string]any, error) {
	rows, err := c.Claims.ClaimsForPlayerTx(ctx, q, int64(playerID), occurrence.ID, appevents.MaxClaimsLimit)
	if err != nil {
		return nil, err
	}
	return d.PetGrowUpDetails(claimedBags(rows)), nil
}

func (c *Child) aliceBox2Details(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, at time.Time) (map[string]any, error) {
	period := appevents.GameDayPeriod(at)
	_, byChoice, err := c.ClaimCounts.ClaimChoiceCountsTx(ctx, q, int64(playerID), occurrence.ID, period)
	if err != nil {
		return nil, err
	}
	points, err := c.aliceBox2Points(ctx, q, playerID, occurrence, at, byChoice)
	if err != nil {
		return nil, err
	}
	return d.AliceBox2Details(points, byChoiceInt64(byChoice)), nil
}

func (c *Child) claimSpringDial(ctx context.Context, scope appevents.MutationScope, request appevents.RewardRequest) (appevents.ClaimResult, error) {
	if request.HasAward || request.Choice != 0 || request.SubAwardID != 0 {
		return appevents.ClaimResult{}, appevents.ErrClaimMalformed
	}
	at := scope.TimedOperation.DecisionAt()
	if at.IsZero() {
		return appevents.ClaimResult{}, refused("the activity is not running")
	}
	draws, byChoice, err := c.ClaimCounts.ClaimChoiceCountsTx(ctx, scope.Tx, int64(scope.Actor.PlayerID), scope.Occurrence.ID, springDialDrawPeriod)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	row, err := d.SpringDialPick(drawValue(scope.TimedOperation.Operation(), "events.wavee10a.springdial/v1", 0))
	if err != nil {
		return appevents.ClaimResult{}, ruleError(err)
	}
	tier := draws + 1
	loginDays, err := c.Logins.LoginDaysTx(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence.ID)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	free := int64(0)
	if loginDays > 0 {
		free = d.SpringDialFreeChances
	}
	paid, err := c.paidRows(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence, cappedEnd(scope.Occurrence, at), d.SpringDialDiamondsPerChance)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	if row.GiftID > 0 {
		result, err := c.Entitlements.ClaimTx(ctx, scope,
			appevents.Entitlement{RowID: tier, Period: springDialDrawPeriod, Choice: int(row.Index)},
			func(ctx context.Context, read appevents.RewardReadScope) ([]events.RewardLine, error) {
				if !read.Occurrence.Active(read.DecisionAt) {
					return nil, refused("the activity is not running")
				}
				if d.SpringDialTimes(free, paid, draws, byChoice[7]) <= 0 {
					return nil, refused("no spins left")
				}
				return c.giftLines(ctx, read.Query, read.ContentRevision, row.GiftID)
			})
		if err != nil {
			return appevents.ClaimResult{}, err
		}
		return c.springDialResult(ctx, scope, int(row.Index), result.Awards, at)
	}
	// shortcut: Entitlements.ClaimTx refuses an empty reward (GrantLines
	// requires a line), so the no-grant wheel rows stay on the local claim
	// ledger. They store a lucky-star notice or an empty award list and never
	// call the shared grant; upgrade if ClaimTx gains an empty-grant arm.
	stored, inserted, err := c.reserveClaim(ctx, scope, tier, springDialDrawPeriod, int(row.Index), "spring-dial")
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	if !inserted {
		awards, err := decodeAwards(stored.AwardBody)
		if err != nil {
			return appevents.ClaimResult{}, err
		}
		return c.springDialResult(ctx, scope, stored.Choice, awards, at)
	}
	if !scope.Occurrence.Active(at) {
		return appevents.ClaimResult{}, refused("the activity is not running")
	}
	if d.SpringDialTimes(free, paid, draws, byChoice[7]) <= 0 {
		return appevents.ClaimResult{}, refused("no spins left")
	}
	var awards []map[string]any
	if row.LuckyStar {
		awards = []map[string]any{d.SpringDialStarAward()}
	}
	if err := c.finishClaim(ctx, scope, stored, awards); err != nil {
		return appevents.ClaimResult{}, err
	}
	return c.springDialResult(ctx, scope, int(row.Index), awards, at)
}

// springDialResult refreshes the spin counter from the committed rows.
func (c *Child) springDialResult(ctx context.Context, scope appevents.MutationScope, giftIndex int, awards []map[string]any, at time.Time) (appevents.ClaimResult, error) {
	if !scope.Occurrence.Active(at) {
		return appevents.ClaimResult{}, refused("the activity is not running")
	}
	to := cappedEnd(scope.Occurrence, at)
	draws, byChoice, err := c.ClaimCounts.ClaimChoiceCountsTx(ctx, scope.Tx, int64(scope.Actor.PlayerID), scope.Occurrence.ID, springDialDrawPeriod)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	loginDays, err := c.Logins.LoginDaysTx(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence.ID)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	free := int64(0)
	if loginDays > 0 {
		free = d.SpringDialFreeChances
	}
	paid, err := c.paidRows(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence, to, d.SpringDialDiamondsPerChance)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	times := d.SpringDialTimes(free, paid, draws, byChoice[7])
	return appevents.ClaimResult{Awards: awards, Counters: map[string]int64{"gift_index": int64(giftIndex), "times": times}}, nil
}

func (c *Child) claimGashapon(ctx context.Context, scope appevents.MutationScope, request appevents.RewardRequest) (appevents.ClaimResult, error) {
	if request.HasAward {
		return c.claimGashaponPity(ctx, scope, request)
	}
	if request.Choice != 0 || request.SubAwardID < 1 || request.SubAwardID > 2 {
		return appevents.ClaimResult{}, appevents.ErrClaimMalformed
	}
	at := scope.TimedOperation.DecisionAt()
	if at.IsZero() {
		return appevents.ClaimResult{}, refused("the activity is not running")
	}
	draws, pities, err := c.gashaponCounts(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence.ID)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	coins, err := c.gashaponCoins(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence, at, draws)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	count, err := d.GashaponDrawCount(request.SubAwardID, coins)
	if err != nil {
		return appevents.ClaimResult{}, ruleError(err)
	}
	tokens, err := c.tradingCardTokens(ctx, scope.Tx, scope.ContentRevision, count)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	firstTier := draws + 1
	awards := make([]map[string]any, 0, count)
	for offset := int64(0); offset < count; offset++ {
		ordinal := uint64(offset)
		result, err := c.Entitlements.ClaimTx(ctx, scope,
			appevents.Entitlement{RowID: firstTier + offset, Period: gashaponDrawPeriod, Choice: 1},
			func(ctx context.Context, read appevents.RewardReadScope) ([]events.RewardLine, error) {
				if !read.Occurrence.Active(read.DecisionAt) {
					return nil, refused("the activity is not running")
				}
				lines, err := gashaponLines(scope, ordinal, tokens)
				if err != nil {
					return nil, err
				}
				return lines, nil
			})
		if err != nil {
			return appevents.ClaimResult{}, err
		}
		awards = append(awards, result.Awards...)
	}
	draws, pities, err = c.gashaponCounts(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence.ID)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	return gashaponResult(awards, draws, pities), nil
}

func (c *Child) claimGashaponPity(ctx context.Context, scope appevents.MutationScope, request appevents.RewardRequest) (appevents.ClaimResult, error) {
	if request.AwardID != 1 || request.Choice != 0 || request.SubAwardID != 0 {
		return appevents.ClaimResult{}, appevents.ErrClaimMalformed
	}
	at := scope.TimedOperation.DecisionAt()
	if at.IsZero() {
		return appevents.ClaimResult{}, refused("the activity is not running")
	}
	draws, pities, err := c.gashaponCounts(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence.ID)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	tier := pities + 1
	result, err := c.Entitlements.ClaimTx(ctx, scope,
		appevents.Entitlement{RowID: tier, Period: gashaponPityPeriod, Choice: 1},
		func(ctx context.Context, read appevents.RewardReadScope) ([]events.RewardLine, error) {
			if !read.Occurrence.Active(read.DecisionAt) {
				return nil, refused("the activity is not running")
			}
			if draws/d.GashaponPityThreshold <= pities {
				return nil, refused("no guarantee gift is due")
			}
			drop, err := d.PickDrop(d.GashaponPityPool, drawValue(scope.TimedOperation.Operation(), "events.wavee10a.gashapon/pity/v1", 0))
			if err != nil {
				return nil, ruleError(err)
			}
			return []events.RewardLine{dropLine(drop)}, nil
		})
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	draws, pities, err = c.gashaponCounts(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence.ID)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	return gashaponResult(result.Awards, draws, pities), nil
}

func gashaponResult(awards []map[string]any, draws, pities int64) appevents.ClaimResult {
	curNum, record := d.GashaponRecordInfo(draws, pities)
	return appevents.ClaimResult{Awards: awards, RecordInfo: &appevents.RecordInfo{CurNum: curNum, Record: record}}
}

// gashaponLines is one pull's drop and, on the request's first pull, the
// summon_coin the whole request pays (TRADING_CARD_SUMMON_GRANT_V1), so both
// settle in the same pull transaction.
func gashaponLines(scope appevents.MutationScope, ordinal uint64, tokens int64) ([]events.RewardLine, error) {
	drop, err := d.PickDrop(d.GashaponNormalPool, drawValue(scope.TimedOperation.Operation(), "events.wavee10a.gashapon/draw/v1", ordinal))
	if err != nil {
		return nil, ruleError(err)
	}
	lines := []events.RewardLine{dropLine(drop)}
	if ordinal == 0 && tokens > 0 {
		lines = append(lines, events.RewardLine{Kind: events.RewardKindCurrency, ResourceKey: domainsummon.TradingCardResourceKey, Amount: tokens})
	}
	return lines, nil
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

func dropLine(drop d.Drop) events.RewardLine {
	if drop.Hero {
		return events.RewardLine{Kind: events.RewardKindHero, ItemID: drop.ItemID, Amount: drop.Amount}
	}
	return events.RewardLine{Kind: events.RewardKindItem, ItemID: drop.ItemID, Amount: drop.Amount}
}

func (c *Child) claimVIPBox(ctx context.Context, scope appevents.MutationScope, request appevents.RewardRequest) (appevents.ClaimResult, error) {
	if !request.HasAward || request.Choice != 0 || request.SubAwardID != 0 {
		return appevents.ClaimResult{}, appevents.ErrClaimMalformed
	}
	pool, requiredLevel, err := d.VIPBoxPool(request.AwardID)
	if err != nil {
		return appevents.ClaimResult{}, appevents.ErrClaimMalformed
	}
	at := scope.TimedOperation.DecisionAt()
	if at.IsZero() {
		return appevents.ClaimResult{}, refused("the activity is not running")
	}
	draws, _, err := c.ClaimCounts.ClaimChoiceCountsTx(ctx, scope.Tx, int64(scope.Actor.PlayerID), scope.Occurrence.ID, vipBoxDrawPeriod)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	tier := draws + 1
	stored, inserted, err := c.reserveClaim(ctx, scope, tier, vipBoxDrawPeriod, 1, "vip-box")
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	if !inserted {
		awards, err := decodeAwards(stored.AwardBody)
		if err != nil {
			return appevents.ClaimResult{}, err
		}
		return appevents.ClaimResult{Awards: awards, Counters: map[string]int64{"multiple": cardFromAwards(awards)}}, nil
	}
	if !scope.Occurrence.Active(at) {
		return appevents.ClaimResult{}, refused("the activity is not running")
	}
	privileges, err := c.Privileges.SnapshotTx(ctx, scope.Tx, scope.Actor.PlayerID, at)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	if privileges.VIPLevel < requiredLevel {
		return appevents.ClaimResult{}, refused("the VIP level requirement is not met")
	}
	hero, err := d.VIPBoxHeroAt(pool, drawValue(scope.TimedOperation.Operation(), "events.wavee10a.vipbox/hero/v1", 0))
	if err != nil {
		return appevents.ClaimResult{}, ruleError(err)
	}
	card := d.VIPBoxMagicCard(drawValue(scope.TimedOperation.Operation(), "events.wavee10a.vipbox/card/v1", 0))
	lines := []events.RewardLine{{Kind: events.RewardKindHero, ItemID: hero.HeroID, Amount: 1}}
	scrolls := d.VIPBoxBonusScrolls(card)
	if scrolls > 0 {
		lines = append(lines, events.RewardLine{Kind: events.RewardKindItem, ItemID: d.VIPBoxScrollItem(hero.HeroID), Amount: scrolls})
	}
	// Roster first, then the i5 crystal rank, so a new hero never lands below
	// the debit lock.
	awards, fungible, err := c.Entitlements.Grant.ResolveLinesTx(ctx, scope.Tx, scope.Actor, scope.GrantOperation, lines, scope.ContentRevision)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	cost := appi5.MaterialCost{Scalars: []appi5.ScalarMaterialCost{{ResourceKey: "crystal", Amount: d.VIPBoxCrystalCost}}}
	if _, err := c.Costs.DebitMaterialCostTx(ctx, scope.Tx, scope.Actor.PlayerID, cost, scope.GrantOperation); err != nil {
		return appevents.ClaimResult{}, err
	}
	// A duplicate hero becomes a stone and the magic card adds scrolls; both
	// arrive as fungible lines ResolveLinesTx did not write.
	if len(fungible) > 0 {
		bonus, err := fungibleRewardLines(fungible)
		if err != nil {
			return appevents.ClaimResult{}, err
		}
		if _, err := c.Entitlements.Grant.GrantLines(ctx, scope.Tx, scope.Actor, scope.GrantOperation, &scope.Occurrence,
			bonus, scope.ContentRevision, claimBusinessKey(scope, "vip-box-bonus", tier)); err != nil {
			return appevents.ClaimResult{}, err
		}
	}
	if err := c.finishClaim(ctx, scope, stored, awards); err != nil {
		return appevents.ClaimResult{}, err
	}
	return appevents.ClaimResult{Awards: awards, Counters: map[string]int64{"multiple": card}}, nil
}

// cardFromAwards recovers the replied magic-card number from the stored scroll
// amount: 2*card, so the transport counter survives a replay unchanged.
func cardFromAwards(awards []map[string]any) int64 {
	for _, award := range awards {
		tableID, ok := award["table_id"].(int64)
		if !ok {
			continue
		}
		if tableID < d.VIPBoxScrollItemOffset {
			continue
		}
		if amount, ok := award["item_num"].(int64); ok {
			return amount / 2
		}
	}
	return 0
}

func fungibleRewardLines(lines []grant.Line) ([]events.RewardLine, error) {
	out := make([]events.RewardLine, 0, len(lines))
	for _, line := range lines {
		switch line.Kind {
		case grant.StackItem:
			out = append(out, events.RewardLine{Kind: events.RewardKindItem, ItemID: line.ItemID, Amount: line.Amount})
		case grant.ScalarCurrency:
			out = append(out, events.RewardLine{Kind: events.RewardKindCurrency, ResourceKey: line.ResourceKey, Amount: line.Amount})
		default:
			return nil, appevents.ErrUnavailable
		}
	}
	return out, nil
}

func (c *Child) claimPetGrowUp(ctx context.Context, scope appevents.MutationScope, request appevents.RewardRequest) (appevents.ClaimResult, error) {
	if !request.HasAward || request.AwardID <= 0 || request.Choice <= 0 || request.SubAwardID != 0 {
		return appevents.ClaimResult{}, appevents.ErrClaimMalformed
	}
	bag, found := d.PetGrowUpBagOf(request.AwardID)
	if !found {
		return appevents.ClaimResult{}, appevents.ErrClaimMalformed
	}
	choiceIndex, _, err := d.PetGrowUpChoice(bag, int64(request.Choice))
	if err != nil {
		return appevents.ClaimResult{}, ruleError(err)
	}
	at := scope.TimedOperation.DecisionAt()
	if at.IsZero() {
		return appevents.ClaimResult{}, refused("the activity is not running")
	}
	cost := appi5.MaterialCost{Scalars: []appi5.ScalarMaterialCost{{ResourceKey: d.PetGrowUpCrystalResource, Amount: bag.Price}}}
	result, err := c.Entitlements.ClaimPurchaseTx(ctx, scope,
		appevents.Entitlement{RowID: bag.ID, Period: permanentPeriod, Choice: choiceIndex}, cost,
		func(ctx context.Context, read appevents.RewardReadScope) ([]events.RewardLine, error) {
			if !read.Occurrence.Active(read.DecisionAt) {
				return nil, refused("the activity is not running")
			}
			rows, err := c.Claims.ClaimsForPlayerTx(ctx, read.Query, int64(read.Actor.PlayerID), read.Occurrence.ID, appevents.MaxClaimsLimit)
			if err != nil {
				return nil, err
			}
			claimed := claimedBags(rows)
			// ClaimPurchaseTx reserved this bag before prepare runs, so the
			// earlier-bag count is taken without the bag being opened.
			delete(claimed, bag.ID)
			if len(claimed) != int(bag.ID-1) {
				return nil, refused("the previous bag is not claimed")
			}
			return c.giftLines(ctx, read.Query, read.ContentRevision, bag.GiftIDs[choiceIndex-1])
		})
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	rows, err := c.Claims.ClaimsForPlayerTx(ctx, scope.Tx, int64(scope.Actor.PlayerID), scope.Occurrence.ID, appevents.MaxClaimsLimit)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	return appevents.ClaimResult{Awards: result.Awards, BaseInfo: detailsBase(d.PetGrowUpDetails(claimedBags(rows)))}, nil
}

func (c *Child) claimAliceBox2(ctx context.Context, scope appevents.MutationScope, request appevents.RewardRequest) (appevents.ClaimResult, error) {
	if !request.HasAward || request.Choice != 0 || request.SubAwardID != 0 {
		return appevents.ClaimResult{}, appevents.ErrClaimMalformed
	}
	row, found := d.AliceBox2RowOf(request.AwardID)
	if !found {
		return appevents.ClaimResult{}, appevents.ErrClaimMalformed
	}
	at := scope.TimedOperation.DecisionAt()
	if at.IsZero() {
		return appevents.ClaimResult{}, refused("the activity is not running")
	}
	period := appevents.GameDayPeriod(at)
	total, byChoice, err := c.ClaimCounts.ClaimChoiceCountsTx(ctx, scope.Tx, int64(scope.Actor.PlayerID), scope.Occurrence.ID, period)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	if byChoice[int(row.ID)] >= row.Limit {
		return appevents.ClaimResult{}, refused("the daily limit is reached")
	}
	points, err := c.aliceBox2Points(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence, at, byChoice)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	if points < row.Cost {
		return appevents.ClaimResult{}, refused("not enough points")
	}
	tier := total + 1
	result, err := c.Entitlements.ClaimTx(ctx, scope,
		appevents.Entitlement{RowID: tier, Period: period, Choice: int(row.ID)},
		func(ctx context.Context, read appevents.RewardReadScope) ([]events.RewardLine, error) {
			if !read.Occurrence.Active(read.DecisionAt) {
				return nil, refused("the activity is not running")
			}
			return c.giftLines(ctx, read.Query, read.ContentRevision, row.GiftID)
		})
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	return c.aliceBox2Result(ctx, scope, result.Awards, at)
}

func (c *Child) aliceBox2Result(ctx context.Context, scope appevents.MutationScope, awards []map[string]any, at time.Time) (appevents.ClaimResult, error) {
	period := appevents.GameDayPeriod(at)
	_, byChoice, err := c.ClaimCounts.ClaimChoiceCountsTx(ctx, scope.Tx, int64(scope.Actor.PlayerID), scope.Occurrence.ID, period)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	points, err := c.aliceBox2Points(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence, at, byChoice)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	return appevents.ClaimResult{Awards: awards, BaseInfo: detailsBase(d.AliceBox2Details(points, byChoiceInt64(byChoice)))}, nil
}

func (c *Child) aliceBox2Points(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, at time.Time, byChoice map[int]int64) (int64, error) {
	to := cappedEnd(occurrence, at)
	from := modes.DayBegins(modes.Day(at))
	if from.Before(occurrence.StartsAt) {
		from = occurrence.StartsAt
	}
	if !to.After(from) {
		return d.AliceBox2Points(0, byChoiceInt64(byChoice)), nil
	}
	spent, err := c.Spends.SpendWindowTx(ctx, q, playerID, appevents.ScalarSpendResource("crystal"), from, to)
	if err != nil {
		return 0, err
	}
	return d.AliceBox2Points(spent, byChoiceInt64(byChoice)), nil
}

func (c *Child) gashaponCounts(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrenceID int64) (draws, pities int64, err error) {
	draws, _, err = c.ClaimCounts.ClaimChoiceCountsTx(ctx, q, int64(playerID), occurrenceID, gashaponDrawPeriod)
	if err != nil {
		return 0, 0, err
	}
	pities, _, err = c.ClaimCounts.ClaimChoiceCountsTx(ctx, q, int64(playerID), occurrenceID, gashaponPityPeriod)
	if err != nil {
		return 0, 0, err
	}
	return draws, pities, nil
}

// gashaponCoins sums the three rule sources inside the capped occurrence
// window. Daily-quest active medals are evaluated per 05:00 GMT+8 game day.
func (c *Child) gashaponCoins(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, at time.Time, draws int64) (int64, error) {
	to := cappedEnd(occurrence, at)
	if !to.After(occurrence.StartsAt) {
		return d.GashaponCoins(0, 0, 0, draws), nil
	}
	loginDays, err := c.Logins.LoginDaysTx(ctx, q, playerID, occurrence.ID)
	if err != nil {
		return 0, err
	}
	var medalDays int64
	firstDay := modes.Day(occurrence.StartsAt)
	lastDay := modes.Day(to.Add(-time.Nanosecond))
	for day := firstDay; day <= lastDay; day++ {
		from := modes.DayBegins(day)
		if from.Before(occurrence.StartsAt) {
			from = occurrence.StartsAt
		}
		until := modes.DayBegins(day + 1)
		if until.After(to) {
			until = to
		}
		if !until.After(from) {
			continue
		}
		medals, err := c.Facts.SumFactDeltaTx(ctx, q, playerID, objective.DailyQuestMedalKind, from, until)
		if err != nil {
			return 0, err
		}
		if medals >= d.GashaponMedalPerCoin {
			medalDays++
		}
	}
	chargeCoins, err := c.paidRows(ctx, q, playerID, occurrence, to, d.GashaponDiamondsPerCoin)
	if err != nil {
		return 0, err
	}
	return d.GashaponCoins(loginDays, medalDays, chargeCoins, draws), nil
}

func (c *Child) paidRows(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, to time.Time, perCoin int64) (int64, error) {
	if !to.After(occurrence.StartsAt) {
		return 0, nil
	}
	return c.ChargeCoins.PlayerChargeCoinCountTx(ctx, q, playerID, occurrence.StartsAt, to, perCoin)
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

// reserveClaim is the reservation half of Entitlements.ClaimTx for the two
// flows that cannot use the whole method: 1037's no-grant rows (GrantLines
// refuses an empty grant) and 1086 (a fresh hero-only draw has no fungible
// restoration for ClaimPurchaseTx, and the hero lock must precede the i5
// crystal debit). It keeps the shared full-key duplicate read and choice
// validation; the caller writes the awards body itself.
func (c *Child) reserveClaim(ctx context.Context, scope appevents.MutationScope, tier int64, period string, choice int, label string) (appevents.Claim, bool, error) {
	playerID := int64(scope.Actor.PlayerID)
	stored, err := c.Entitlements.Claims.ClaimTx(ctx, scope.Tx, playerID, scope.Occurrence.ID, tier, period)
	if err != nil {
		return appevents.Claim{}, false, err
	}
	if stored != nil {
		if stored.Choice != choice {
			return appevents.Claim{}, false, refused("the reward row is already claimed with another choice")
		}
		return *stored, false, nil
	}
	claim := appevents.Claim{
		PlayerID: playerID, OccurrenceID: scope.Occurrence.ID, Tier: tier,
		Period: period, Choice: choice, ClaimedAt: scope.TimedOperation.DecisionAt().UTC(),
		GrantReceipt: claimBusinessKey(scope, label, tier),
	}
	inserted, won, err := c.Entitlements.Claims.InsertClaimTx(ctx, scope.Tx, claim)
	if err != nil {
		return appevents.Claim{}, false, err
	}
	if !won && inserted.Choice != choice {
		return appevents.Claim{}, false, refused("the reward row is already claimed with another choice")
	}
	return inserted, won, nil
}

func (c *Child) finishClaim(ctx context.Context, scope appevents.MutationScope, claim appevents.Claim, awards []map[string]any) error {
	if awards == nil {
		awards = []map[string]any{}
	}
	body, err := json.Marshal(map[string]any{"awards": awards})
	if err != nil {
		return err
	}
	claim.PayloadVersion = 1
	return c.Entitlements.Claims.UpdateClaimReplyTx(ctx, scope.Tx, claim, body)
}

type storedAwards struct {
	Awards []map[string]any
}

func decodeAwards(raw []byte) ([]map[string]any, error) {
	if len(raw) == 0 {
		return nil, errors.New("wave e10a: the stored claim has no award body")
	}
	var body storedAwards
	if err := json.Unmarshal(raw, &body); err != nil {
		return nil, err
	}
	return body.Awards, nil
}

// detailsBase unwraps an activity details object to the base_info block a
// MID 231 claim reply carries.
func detailsBase(details map[string]any) map[string]any {
	base, _ := details["base_info"].(map[string]any)
	return base
}

func claimedBags(rows []appevents.Claim) map[int64]bool {
	claimed := make(map[int64]bool, len(rows))
	for _, row := range rows {
		if row.Period != permanentPeriod || row.Tier < 1 || row.Tier > d.PetGrowUpBagCount {
			continue
		}
		claimed[row.Tier] = true
	}
	return claimed
}

func byChoiceInt64(byChoice map[int]int64) map[int64]int64 {
	out := make(map[int64]int64, len(byChoice))
	for choice, count := range byChoice {
		out[int64(choice)] = count
	}
	return out
}

func cappedEnd(occurrence events.Occurrence, at time.Time) time.Time {
	if occurrence.EndsAt != nil && occurrence.EndsAt.Before(at) {
		return *occurrence.EndsAt
	}
	return at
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

// AllowsNoAwardClaim reports the stock award-less MID 231 request shape of
// 1037 and 1068.
func (c *Child) AllowsNoAwardClaim() bool {
	return c != nil && (c.ActivityID == d.SpringDialActivityID || c.ActivityID == d.GashaponActivityID)
}

// SettleMinigameTx settles nothing: every award is granted per player.
func (c *Child) SettleMinigameTx(ctx context.Context, t tx.Tx, occurrence events.Occurrence, at time.Time) error {
	if c == nil || !c.detailsReady() || t == nil || occurrence.ID <= 0 || at.IsZero() || occurrence.ActivityID != c.ActivityID {
		return appevents.ErrUnavailable
	}
	return nil
}

// PurgeMinigameTx deletes no rows: the activities keep no state table.
func (c *Child) PurgeMinigameTx(context.Context, tx.Tx, time.Time, int) (int64, error) {
	return 0, nil
}

// Module is one activity's EA-17 registration. 1175 is display-only; the other
// five own the MID 231 claim.
func Module(child *Child) appevents.Module {
	module := appevents.Module{
		ActivityID: child.ActivityID,
		Archetype:  events.ArchetypeMinigame,
		Details:    child,
		Minigame:   child,
		Catalogue:  child,
	}
	switch child.ActivityID {
	case d.SpringDialActivityID:
		module.TransactionalClaims = child
		module.RewardCounters = []string{"gift_index", "times"}
	case d.GashaponActivityID:
		module.TransactionalClaims = child
	case d.VIPBoxDrawActivityID:
		module.TransactionalClaims = child
		module.RewardCounters = []string{"multiple"}
	case d.PetGrowUpActivityID:
		module.TransactionalClaims = child
	case d.AliceBox2ActivityID:
		module.TransactionalClaims = child
	}
	return module
}

var (
	_ appevents.ActivityDetailBuilder      = (*Child)(nil)
	_ appevents.ExactActivityDetailBuilder = (*Child)(nil)
	_ appevents.TransactionalClaims        = (*Child)(nil)
	_ appevents.TransactionalDailyClaims   = (*Child)(nil)
	_ appevents.MinigameChild              = (*Child)(nil)
	_ appevents.CatalogueReadiness         = (*Child)(nil)
)
