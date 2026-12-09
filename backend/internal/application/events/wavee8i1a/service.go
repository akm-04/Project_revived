// Package wavee8i1a applies the Wave E8I1A windows on the shared event
// foundation: 1024 Server Recharge, 1040 Rare Hero Giveaway, 1108 Skin Charge,
// 1130 Skin Discount, 1133 Moegirls Battle Gift and 1143 Goddess Blessing.
// Every counter is an indexed read of an existing owner ledger (the
// commerceprivilege charge ledger, the shared claim ledger, the i5 spend
// ledger or the privilege root) and every award is one player_event_claims row,
// so the wave keeps no state table of its own and needs no migration.
package wavee8i1a

import (
	"context"
	"fmt"
	"time"

	appevents "gxb.local/backend/v2/internal/application/events"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/wavee8i1a"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/domain/modes"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/payload"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// Claims reads the shared claim ledger rows of one occurrence.
type Claims interface {
	ClaimsForPlayerTx(context.Context, tx.Queryer, int64, int64, int) ([]appevents.Claim, error)
}

// ServerPlayers counts the distinct players who charged on one logical server;
// the commerceprivilege implementation is one indexed statement (event 1024
// player_num).
type ServerPlayers interface {
	ServerChargedPlayerCountTx(context.Context, tx.Queryer, identity.LogicalServerID, time.Time, time.Time) (int64, error)
}

// Privileges reads the player's current VIP (event 1024's second tab needs a
// row vip of 3).
type Privileges interface {
	SnapshotTx(context.Context, tx.Queryer, identity.PlayerID, time.Time) (appi5.PrivilegeSnapshot, error)
}

// Occurrences reads the newest occurrence of one activity that has started,
// excluding cancelled rows: 1130 prices its server discount from the latest
// prior 1129 run.
type Occurrences interface {
	ClaimOccurrenceTx(context.Context, tx.Queryer, int64, int64, time.Time) (*events.Occurrence, error)
}

// Gifts expands a pinned content revision's gift row into reward lines.
type Gifts interface {
	GiftTxAtRevision(context.Context, tx.Queryer, string, int64) ([]events.RewardLine, bool, error)
}

// Child is one window's module: the same child serves exact MID 229 details,
// the pinned catalogue gate and, for the four claim windows, the MID 231 arm.
type Child struct {
	ActivityID    int64
	Entitlements  appevents.Entitlements
	Claims        Claims
	Charges       appevents.ChargeReads
	ServerPlayers ServerPlayers
	Privileges    Privileges
	Spends        appevents.SpendReads
	Occurrences   Occurrences
	Gifts         Gifts
}

// ActivityIDs are the six client activity ids this package serves.
func ActivityIDs() []int64 {
	return []int64{
		d.ServerChargeActivityID, d.HeroSellingActivityID, d.SkinChargeActivityID,
		d.SkinDiscountActivityID, d.MoegirlsGiftActivityID, d.GoddessBlessingActivityID,
	}
}

func (c Child) detailsReady() bool {
	switch c.ActivityID {
	case d.ServerChargeActivityID:
		return c.Claims != nil && c.Charges != nil && c.ServerPlayers != nil && c.Privileges != nil
	case d.HeroSellingActivityID:
		return c.Charges != nil && c.Spends != nil
	case d.SkinChargeActivityID:
		return c.Claims != nil && c.Charges != nil
	case d.SkinDiscountActivityID:
		return c.Claims != nil && c.Charges != nil && c.Occurrences != nil
	case d.MoegirlsGiftActivityID:
		return c.Claims != nil
	case d.GoddessBlessingActivityID:
		return c.Charges != nil
	default:
		return false
	}
}

func (c Child) hasClaim() bool {
	switch c.ActivityID {
	case d.ServerChargeActivityID, d.SkinChargeActivityID, d.SkinDiscountActivityID, d.MoegirlsGiftActivityID:
		return true
	default:
		return false
	}
}

func (c Child) claimReady() bool {
	if !c.detailsReady() || !c.hasClaim() || c.Gifts == nil || c.Entitlements.Claims == nil || c.Entitlements.Grant.Grants == nil {
		return false
	}
	// A priced gift settles through i5's union settler; refuse to start a claim
	// the deployment cannot debit.
	if c.ActivityID == d.MoegirlsGiftActivityID {
		return c.Entitlements.Grant.Exchange != nil
	}
	return true
}

// Module is one activity's entry in the composition root's module list.
func Module(child Child) appevents.Module {
	module := appevents.Module{
		ActivityID: child.ActivityID,
		Archetype:  events.ArchetypeMinigame,
		Details:    child,
		Minigame:   child,
	}
	if child.hasClaim() {
		module.TransactionalClaims = child
		module.Catalogue = child
	}
	return module
}

// DetailsTx delegates to the exact builder: the client needs no definition
// revision, and the directory serves the exact arm when the child has one.
func (c Child) DetailsTx(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, at time.Time) (map[string]any, error) {
	return c.ExactDetailsTx(ctx, q, playerID, occurrence, appevents.DefinitionRecord{}, at)
}

// ExactDetailsTx builds the MID 229 object from indexed reads only. It never
// writes and never advances shared state.
func (c Child) ExactDetailsTx(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, _ appevents.DefinitionRecord, at time.Time) (map[string]any, error) {
	if !c.detailsReady() || q == nil || !playerID.Valid() || occurrence.ID <= 0 || at.IsZero() || occurrence.ActivityID != c.ActivityID {
		return nil, appevents.ErrUnavailable
	}
	facts, err := c.readFacts(ctx, q, playerID, occurrence, at)
	if err != nil {
		return nil, err
	}
	return d.Details(c.ActivityID, facts)
}

// readFacts is the one projection of the six windows.
func (c Child) readFacts(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, at time.Time) (d.Facts, error) {
	facts := d.Facts{}
	switch c.ActivityID {
	case d.ServerChargeActivityID:
		from, to := occurrenceWindow(occurrence, at)
		if to.After(from) {
			count, err := c.ServerPlayers.ServerChargedPlayerCountTx(ctx, q, identity.LogicalServerID(occurrence.LogicalServerID), from, to)
			if err != nil {
				return d.Facts{}, err
			}
			facts.PlayerCount = count
			charged, err := c.Charges.PlayerChargedTx(ctx, q, playerID, from, to)
			if err != nil {
				return d.Facts{}, err
			}
			facts.PlayerCharged = charged
		}
		privileges, err := c.Privileges.SnapshotTx(ctx, q, playerID, at)
		if err != nil {
			return d.Facts{}, err
		}
		facts.VIPLevel = privileges.VIPLevel
	case d.HeroSellingActivityID:
		facts.DayCount = eventDay(occurrence.StartsAt, at, d.HeroSellingDays)
		charge, err := c.eventDayCharge(ctx, q, playerID, occurrence, at)
		if err != nil {
			return d.Facts{}, err
		}
		facts.ChargeCount = charge
		awardCount, awarded, err := c.heroSellingAwards(ctx, q, playerID, occurrence, at, facts.DayCount)
		if err != nil {
			return d.Facts{}, err
		}
		facts.AwardCount, facts.DayAwarded = awardCount, awarded
	case d.SkinChargeActivityID, d.SkinDiscountActivityID:
		charge, _, err := c.Charges.LifetimeChargeTx(ctx, q, playerID)
		if err != nil {
			return d.Facts{}, err
		}
		facts.LifetimeCharge = charge
		if c.ActivityID == d.SkinDiscountActivityID {
			discount, err := c.serverDiscount(ctx, q, occurrence, at)
			if err != nil {
				return d.Facts{}, err
			}
			facts.ServerDiscountPoints = discount
		}
	case d.GoddessBlessingActivityID:
		from, to := occurrenceWindow(occurrence, at)
		if to.After(from) {
			charge, err := c.Charges.PlayerChargeTx(ctx, q, playerID, from, to)
			if err != nil {
				return d.Facts{}, err
			}
			facts.ChargeCount = charge
		}
	}
	if c.hasClaim() && c.Claims != nil {
		claims, err := c.Claims.ClaimsForPlayerTx(ctx, q, int64(playerID), occurrence.ID, appevents.MaxClaimsLimit)
		if err != nil {
			return d.Facts{}, err
		}
		facts.Claimed = permanentTiers(claims)
	}
	return facts, nil
}

// heroSellingAwards counts the packs the player spent over the occurrence and
// marks each started game day that took at least one. MID 1051 debits one pack
// per award, so the spend ledger is the award record.
func (c Child) heroSellingAwards(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, at time.Time, dayCount int64) (int64, []bool, error) {
	awarded := make([]bool, d.HeroSellingDays)
	from, to := occurrenceWindow(occurrence, at)
	var total int64
	if to.After(from) {
		count, err := c.Spends.SpendWindowTx(ctx, q, playerID, appevents.ItemSpendResource(d.HeroSellingPackItemID), from, to)
		if err != nil {
			return 0, nil, err
		}
		total = count
		for day := int64(1); day <= dayCount; day++ {
			dayFrom, dayTo := gameDayWindow(day, occurrence.StartsAt, at)
			if !dayTo.After(dayFrom) {
				continue
			}
			count, err := c.Spends.SpendWindowTx(ctx, q, playerID, appevents.ItemSpendResource(d.HeroSellingPackItemID), dayFrom, dayTo)
			if err != nil {
				return 0, nil, err
			}
			awarded[day-1] = count > 0
		}
	}
	return total, awarded, nil
}

// serverDiscount prices 1130's server discount from the latest prior 1129
// occurrence's charge; without one there is no discount.
func (c Child) serverDiscount(ctx context.Context, q tx.Queryer, occurrence events.Occurrence, at time.Time) (int64, error) {
	previous, err := c.Occurrences.ClaimOccurrenceTx(ctx, q, occurrence.LogicalServerID, d.SkinDiscountFromActivityID, occurrence.StartsAt)
	if err != nil {
		return 0, err
	}
	if previous == nil {
		return d.ServerDiscountPoints(0), nil
	}
	from, to := occurrenceWindow(*previous, at)
	if !to.After(from) {
		return d.ServerDiscountPoints(0), nil
	}
	charge, err := c.Charges.ServerChargeTx(ctx, q, identity.LogicalServerID(occurrence.LogicalServerID), from, to)
	if err != nil {
		return 0, err
	}
	return d.ServerDiscountPoints(charge), nil
}

func (c Child) eventDayCharge(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, at time.Time) (int64, error) {
	from, to := gameDayWindow(0, occurrence.StartsAt, at)
	if !to.After(from) {
		return 0, nil
	}
	return c.Charges.PlayerChargeTx(ctx, q, playerID, from, to)
}

// ClaimRewardTx serves the MID 231 arm. The client sends award_id for every
// window: the 1024 row, row 1 for 1108/1130 and the 1133 gift.
func (c Child) ClaimRewardTx(ctx context.Context, scope appevents.MutationScope, request appevents.RewardRequest) (appevents.ClaimResult, error) {
	if !c.claimReady() || scope.Tx == nil || request.ActivityID != c.ActivityID {
		return appevents.ClaimResult{}, appevents.ErrClaimMalformed
	}
	if !request.HasAward || request.AwardID <= 0 || request.Choice != 0 || request.SubAwardID != 0 || len(request.ChoiceIDs) != 0 {
		return appevents.ClaimResult{}, appevents.ErrClaimMalformed
	}
	if c.ActivityID == d.MoegirlsGiftActivityID {
		return c.claimMoegirlsGift(ctx, scope, request.AwardID)
	}
	return c.claimFree(ctx, scope, request.AwardID)
}

// claimFree reserves one free award; 1024, 1108 and 1130 grant their gift once
// the activity's own gate passes.
func (c Child) claimFree(ctx context.Context, scope appevents.MutationScope, awardID int64) (appevents.ClaimResult, error) {
	giftID, err := claimGiftID(c.ActivityID, awardID)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	result, err := c.Entitlements.ClaimTx(ctx, scope,
		appevents.Entitlement{RowID: awardID, Period: appevents.PermanentPeriod(), Choice: 1},
		func(ctx context.Context, read appevents.RewardReadScope) ([]events.RewardLine, error) {
			if !read.Occurrence.Active(read.DecisionAt) {
				return nil, refused("the activity is not running")
			}
			facts, err := c.readFacts(ctx, read.Query, read.Actor.PlayerID, read.Occurrence, read.DecisionAt)
			if err != nil {
				return nil, err
			}
			if err := d.Eligible(c.ActivityID, awardID, facts); err != nil {
				return nil, refused(err.Error())
			}
			return c.giftLines(ctx, read, giftID)
		})
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	return appevents.ClaimResult{Awards: result.Awards}, nil
}

// claimMoegirlsGift buys one 1133 gift for MoegirlsGiftCost crystals. The
// reservation, the debit, the grant and the stored reply share one transaction.
func (c Child) claimMoegirlsGift(ctx context.Context, scope appevents.MutationScope, awardID int64) (appevents.ClaimResult, error) {
	gift, found := d.MoegirlsGiftOf(awardID)
	if !found {
		return appevents.ClaimResult{}, appevents.ErrClaimMalformed
	}
	cost := appi5.MaterialCost{Scalars: []appi5.ScalarMaterialCost{{ResourceKey: "crystal", Amount: d.MoegirlsGiftCost}}}
	result, err := c.Entitlements.ClaimPurchaseTx(ctx, scope,
		appevents.Entitlement{RowID: awardID, Period: appevents.PermanentPeriod(), Choice: 1}, cost,
		func(ctx context.Context, read appevents.RewardReadScope) ([]events.RewardLine, error) {
			if !read.Occurrence.Active(read.DecisionAt) {
				return nil, refused("the activity is not running")
			}
			return c.giftLines(ctx, read, gift.GiftID)
		})
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	return appevents.ClaimResult{Awards: result.Awards}, nil
}

func (c Child) giftLines(ctx context.Context, read appevents.RewardReadScope, giftID int64) ([]events.RewardLine, error) {
	lines, expanded, err := c.Gifts.GiftTxAtRevision(ctx, read.Query, read.ContentRevision, giftID)
	if err != nil {
		return nil, err
	}
	if !expanded || len(lines) == 0 {
		return nil, appevents.ErrUnavailable
	}
	return lines, nil
}

// CheckCatalogueTx is the pinned-readiness gate: every gift the activity can
// grant must expand from the caller's exact content revision.
func (c Child) CheckCatalogueTx(ctx context.Context, q tx.Queryer, activityID int64, revision string) error {
	if activityID != c.ActivityID || revision == "" {
		return appevents.ErrCatalogueMissing
	}
	if !c.hasClaim() {
		return nil
	}
	if c.Gifts == nil || q == nil {
		return appevents.ErrUnavailable
	}
	for _, giftID := range d.GiftIDs(activityID) {
		lines, expanded, err := c.Gifts.GiftTxAtRevision(ctx, q, revision, giftID)
		if err != nil {
			return err
		}
		if !expanded || len(lines) == 0 {
			return appevents.ErrCatalogueMissing
		}
	}
	return nil
}

// SettleChargeRebateTx grants 1143's rebate for one qualifying charge. The
// charge ledger already holds the row, so the cumulative charge over the
// occurrence is final; the claim row at GoddessRebateRowID stores the rebate
// granted so far and a second charge or a replay grants only the difference.
// It is a no-op for the other five windows and for a charge outside an
// occurrence.
func (c Child) SettleChargeRebateTx(ctx context.Context, t tx.Tx, actor identity.ActorContext, op operation.Context, revision string, at time.Time, diamonds int64) error {
	if c.ActivityID != d.GoddessBlessingActivityID || diamonds <= 0 {
		return nil
	}
	if t == nil || !actor.PlayerID.Valid() || at.IsZero() ||
		c.Occurrences == nil || c.Charges == nil || c.Entitlements.Claims == nil || c.Entitlements.Grant.Grants == nil {
		return appevents.ErrUnavailable
	}
	occurrence, err := c.Occurrences.ClaimOccurrenceTx(ctx, t, int64(actor.LogicalServerID), d.GoddessBlessingActivityID, at)
	if err != nil {
		return err
	}
	if occurrence == nil {
		return nil
	}
	from, to := occurrenceWindow(*occurrence, at)
	// The window is half-open and the tap inserted this charge at at, so extend
	// by the ledger's microsecond resolution to include it.
	if to.Equal(at) {
		to = to.Add(time.Microsecond)
	}
	total, err := c.Charges.PlayerChargeTx(ctx, t, actor.PlayerID, from, to)
	if err != nil {
		return err
	}
	target := d.GoddessRebate(total)
	claim, err := rebateClaim(*occurrence, actor, at)
	if err != nil {
		return err
	}
	stored, won, err := c.Entitlements.Claims.InsertClaimTx(ctx, t, claim)
	if err != nil {
		return err
	}
	previous := int64(0)
	if !won {
		var body goddessRebateBody
		if err := payload.Decode("player_event_claims", stored.PayloadVersion, stored.AwardBody, &body); err != nil {
			return err
		}
		previous = body.Granted
	}
	if target <= previous {
		return nil
	}
	lines := []events.RewardLine{{Kind: events.RewardKindCurrency, ResourceKey: "crystal", Amount: target - previous}}
	if _, err := c.Entitlements.Grant.GrantLines(ctx, t, actor, op, occurrence, lines, revision, rebateBusinessKey(target)); err != nil {
		return err
	}
	body, version, err := payload.Encode(goddessRebateBody{Granted: target})
	if err != nil {
		return err
	}
	stored.PayloadVersion = version
	return c.Entitlements.Claims.UpdateClaimReplyTx(ctx, t, stored, body)
}

// goddessRebateBody is the stored cumulative rebate of the one 1143 claim row.
type goddessRebateBody struct {
	Granted int64 `json:"granted"`
}

func rebateClaim(occurrence events.Occurrence, actor identity.ActorContext, at time.Time) (appevents.Claim, error) {
	body, version, err := payload.Encode(goddessRebateBody{})
	if err != nil {
		return appevents.Claim{}, err
	}
	return appevents.Claim{
		PlayerID: int64(actor.PlayerID), OccurrenceID: occurrence.ID,
		Tier: d.GoddessRebateRowID, Period: appevents.PermanentPeriod(), Choice: 1,
		ClaimedAt: at.UTC(), GrantReceipt: fmt.Sprintf("1143-rebate:%d:%d", occurrence.ID, actor.PlayerID),
		AwardBody: body, PayloadVersion: version,
	}, nil
}

// rebateBusinessKey makes the i5 grant at-most-once for one cumulative total.
func rebateBusinessKey(target int64) string {
	return fmt.Sprintf("1143-rebate:%d", target)
}

// SettleMinigameTx settles nothing: an unclaimed window gift expires with the
// occurrence.
func (c Child) SettleMinigameTx(ctx context.Context, t tx.Tx, occurrence events.Occurrence, at time.Time) error {
	if !c.detailsReady() || t == nil || occurrence.ID <= 0 || at.IsZero() || occurrence.ActivityID != c.ActivityID {
		return appevents.ErrUnavailable
	}
	return nil
}

// PurgeMinigameTx deletes nothing: the windows keep no state of their own.
func (Child) PurgeMinigameTx(context.Context, tx.Tx, time.Time, int) (int64, error) {
	return 0, nil
}

// AllowsNoAwardClaim reports the stock MID 231 shape: all six windows send an
// award id, so none accepts an award-less request.
func (Child) AllowsNoAwardClaim() bool { return false }

// claimGiftID maps a free claim's award id to the gift it grants.
func claimGiftID(activityID, awardID int64) (int64, error) {
	switch activityID {
	case d.ServerChargeActivityID:
		row, found := d.ServerChargeRowOf(awardID)
		if !found {
			return 0, appevents.ErrClaimMalformed
		}
		return row.GiftID, nil
	case d.SkinChargeActivityID:
		return d.SkinChargeGiftID, nil
	case d.SkinDiscountActivityID:
		return d.SkinDiscountGiftID, nil
	default:
		return 0, appevents.ErrClaimMalformed
	}
}

// occurrenceWindow clips the occurrence's own run to the decision instant.
func occurrenceWindow(occurrence events.Occurrence, at time.Time) (time.Time, time.Time) {
	from := occurrence.StartsAt.UTC()
	to := at.UTC()
	if occurrence.EndsAt != nil && occurrence.EndsAt.Before(to) {
		to = occurrence.EndsAt.UTC()
	}
	return from, to
}

// gameDayWindow is one 1-based game day of the occurrence (0 is the day
// containing at), clipped to the occurrence start and the decision instant.
// The 05:00 GMT+8 boundary is modes.Day's.
func gameDayWindow(day int64, startsAt, at time.Time) (time.Time, time.Time) {
	dayNumber := modes.Day(startsAt) + day - 1
	if day == 0 {
		dayNumber = modes.Day(at)
	}
	from := modes.DayBegins(dayNumber)
	if startsAt.After(from) {
		from = startsAt.UTC()
	}
	to := modes.DayBegins(dayNumber + 1)
	if at.Before(to) {
		to = at.UTC()
	}
	return from, to
}

// eventDay is the 1-based game day since the occurrence began, clamped to the
// activity's table rows.
func eventDay(startsAt, at time.Time, maxDays int64) int64 {
	day := modes.Day(at) - modes.Day(startsAt) + 1
	if day < 1 {
		return 1
	}
	if maxDays > 0 && day > maxDays {
		return maxDays
	}
	return day
}

func permanentTiers(claims []appevents.Claim) []int64 {
	tiers := make([]int64, 0, len(claims))
	for _, claim := range claims {
		if claim.Period != appevents.PermanentPeriod() {
			continue
		}
		tiers = append(tiers, claim.Tier)
	}
	return tiers
}

func refused(reason string) error {
	return fmt.Errorf("%w: %s", appevents.ErrClaimRejected, reason)
}

var (
	_ appevents.ActivityDetailBuilder      = Child{}
	_ appevents.ExactActivityDetailBuilder = Child{}
	_ appevents.MinigameChild              = Child{}
	_ appevents.TransactionalClaims        = Child{}
	_ appevents.TransactionalDailyClaims   = Child{}
	_ appevents.CatalogueReadiness         = Child{}
)
