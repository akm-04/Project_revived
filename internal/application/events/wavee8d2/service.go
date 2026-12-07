// Package wavee8d2 applies the Wave E8D2 charge events 1063 Pet Growth Gift
// Pack, 1098 Barley Bank, 1205 Mi Zhu's Treasure Vault and 1213 Xiao Qiao
// Supply Box on the shared event foundation. 1063, 1098 and 1205 are MID 231
// claims reserved in the shared player_event_claims ledger and granted through
// ChoiceGrant; 1213 is an item-only IAP pack resolved on the commerceprivilege
// tap. No activity keeps state of its own.
package wavee8d2

import (
	"context"
	"fmt"
	"time"

	appevents "gxb.local/backend/v2/internal/application/events"
	"gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/wavee8d2"
	"gxb.local/backend/v2/internal/domain/grant"
	"gxb.local/backend/v2/internal/domain/identity"
	dp "gxb.local/backend/v2/internal/domain/privilege"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// Claims reads the shared claim ledger rows of one occurrence.
type Claims interface {
	ClaimsForPlayerTx(context.Context, tx.Queryer, int64, int64, int) ([]appevents.Claim, error)
}

// Gifts expands one gift row of the caller-pinned content revision.
type Gifts interface {
	GiftTxAtRevision(context.Context, tx.Queryer, string, int64) ([]events.RewardLine, bool, error)
}

// Purchases is the shared commerceprivilege per-product read port. The
// 1213 boxes carry no crystal, so their tap leaves no charge-ledger row and the
// one-purchase limit reads the per-product last-buy counter instead.
type Purchases interface {
	PlayerProductLastBuysTx(context.Context, tx.Queryer, identity.PlayerID, []int64) (map[int64]int64, error)
}

// Occurrences is the events owner's active-occurrence read.
type Occurrences interface {
	ActiveOccurrenceTx(context.Context, tx.Queryer, int64, int64, time.Time) (*events.Occurrence, error)
}

// Child is one Wave E8D2 activity. A charge-claim activity reads the shared
// claim ledger; 1213 also reads its own purchase rows from the charge ledger.
type Child struct {
	ActivityID   int64
	Entitlements appevents.Entitlements
	Claims       Claims
	Charges      appevents.ChargeReads
	Levels       appevents.LevelReader
	Gifts        Gifts
	Occurrences  Occurrences
	Purchases    Purchases
}

func (c Child) detailsReady() bool {
	if c.Claims == nil {
		return false
	}
	switch c.ActivityID {
	case d.PetGrowthActivityID, d.BarleyBankActivityID, d.MizhuVaultActivityID:
		return c.Charges != nil
	case d.SupplyBoxActivityID:
		return c.Charges != nil && c.Levels != nil && c.Purchases != nil
	default:
		return false
	}
}

func (c Child) claimReady() bool {
	return c.detailsReady() && c.Gifts != nil && c.Entitlements.Claims != nil && c.Entitlements.Grant.Grants != nil
}

func (c Child) purchaseReady() bool {
	return c.ActivityID == d.SupplyBoxActivityID && c.Occurrences != nil && c.Purchases != nil &&
		c.Levels != nil && c.Gifts != nil && c.Entitlements.Grant.Grants != nil
}

// DetailsTx builds the MID 229 details object from indexed reads. It never
// writes and never advances shared state.
func (c Child) DetailsTx(ctx context.Context, query tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, at time.Time) (map[string]any, error) {
	if !c.detailsReady() || query == nil || !playerID.Valid() || occurrence.ID <= 0 || at.IsZero() || occurrence.ActivityID != c.ActivityID {
		return nil, appevents.ErrUnavailable
	}
	claims, err := c.Claims.ClaimsForPlayerTx(ctx, query, int64(playerID), occurrence.ID, appevents.MaxClaimsLimit)
	if err != nil {
		return nil, err
	}
	switch c.ActivityID {
	case d.PetGrowthActivityID:
		charge, err := c.dayCharge(ctx, query, playerID, occurrence, at)
		if err != nil {
			return nil, err
		}
		period := appevents.GameDayPeriod(at)
		return d.PetGrowthDetails(charge, claimedToday(claims, period)), nil
	case d.BarleyBankActivityID:
		charges, err := c.phaseCharges(ctx, query, playerID, occurrence, at)
		if err != nil {
			return nil, err
		}
		return d.BarleyBankDetails(occurrence.StartsAt, charges, claimedTiers(claims)), nil
	case d.MizhuVaultActivityID:
		charge, err := c.windowCharge(ctx, query, playerID, occurrence, at)
		if err != nil {
			return nil, err
		}
		return d.MizhuVaultDetails(charge, claimedChoices(claims)), nil
	case d.SupplyBoxActivityID:
		level, known, err := c.Levels.PlayerLevelTx(ctx, query, playerID)
		if err != nil {
			return nil, err
		}
		if !known {
			level = 0
		}
		purchased, err := c.purchasedRows(ctx, query, playerID, occurrence, at)
		if err != nil {
			return nil, err
		}
		awarded := make(map[int64]bool, len(d.SupplyBoxRows()))
		for _, row := range d.SupplyBoxRows() {
			awarded[row.ID] = purchased[row.ChargeID] || purchased[row.DiscountChargeID]
		}
		return d.SupplyBoxDetails(level, awarded, occurrence.StartsAt), nil
	default:
		return nil, appevents.ErrUnavailable
	}
}

// ClaimRewardTx grants one claim inside the shared MutationRunner transaction.
// Reservation comes first; only the winning reservation reads the fresh
// progress and expands the selected gift.
func (c Child) ClaimRewardTx(ctx context.Context, scope appevents.MutationScope, request appevents.RewardRequest) (appevents.ClaimResult, error) {
	if !c.claimReady() || request.ActivityID != c.ActivityID || scope.Tx == nil || scope.Occurrence.ID <= 0 {
		return appevents.ClaimResult{}, appevents.ErrUnavailable
	}
	if !request.HasAward {
		return appevents.ClaimResult{}, appevents.ErrClaimMalformed
	}
	at := scope.TimedOperation.DecisionAt()
	if at.IsZero() || !scope.Occurrence.Active(at) {
		return appevents.ClaimResult{}, refused("the activity is not running")
	}
	switch c.ActivityID {
	case d.PetGrowthActivityID:
		return c.claimPetGrowth(ctx, scope, request, at)
	case d.BarleyBankActivityID:
		return c.claimBarleyBank(ctx, scope, request, at)
	case d.MizhuVaultActivityID:
		return c.claimMizhuVault(ctx, scope, request, at)
	default:
		return appevents.ClaimResult{}, appevents.ErrUnavailable
	}
}

// claimPetGrowth serves event 1063: the row is today's charge threshold and
// the client sends the chosen gift id as sub_award_id
// (SelectGiftBagWindow.lua:154).
func (c Child) claimPetGrowth(ctx context.Context, scope appevents.MutationScope, request appevents.RewardRequest, at time.Time) (appevents.ClaimResult, error) {
	if len(request.ChoiceIDs) > 0 {
		return appevents.ClaimResult{}, appevents.ErrClaimMalformed
	}
	row, found := d.PetGrowthRowOf(request.AwardID)
	if !found {
		return appevents.ClaimResult{}, refused("the award does not exist")
	}
	choice, giftID, err := d.PetGrowthChoice(row, int64(request.Choice))
	if err != nil {
		return appevents.ClaimResult{}, appevents.ErrClaimMalformed
	}
	period := appevents.GameDayPeriod(at)
	result, err := c.Entitlements.ClaimTx(ctx, scope,
		appevents.Entitlement{RowID: row.ID, Period: period, Choice: choice},
		func(ctx context.Context, read appevents.RewardReadScope) ([]events.RewardLine, error) {
			charge, err := c.dayCharge(ctx, read.Query, read.Actor.PlayerID, read.Occurrence, read.DecisionAt)
			if err != nil {
				return nil, err
			}
			if charge < row.Threshold {
				return nil, refused("today's charge threshold is not met")
			}
			return c.giftLines(ctx, read, giftID)
		})
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	return appevents.ClaimResult{Awards: result.Awards}, nil
}

// claimBarleyBank serves event 1098: the row is the phase and the reward is the
// phase's rebate in crystals (Activity1098.lua:104,144-148).
func (c Child) claimBarleyBank(ctx context.Context, scope appevents.MutationScope, request appevents.RewardRequest, at time.Time) (appevents.ClaimResult, error) {
	if request.Choice != 0 || len(request.ChoiceIDs) > 0 {
		return appevents.ClaimResult{}, appevents.ErrClaimMalformed
	}
	phase, found := d.BarleyBankPhaseOf(request.AwardID)
	if !found {
		return appevents.ClaimResult{}, refused("the award does not exist")
	}
	result, err := c.Entitlements.ClaimTx(ctx, scope,
		appevents.Entitlement{RowID: phase.ID, Period: d.BarleyBankPhasePeriod(phase.ID), Choice: 1},
		func(ctx context.Context, read appevents.RewardReadScope) ([]events.RewardLine, error) {
			charge, found, err := c.phaseCharge(ctx, read.Query, read.Actor.PlayerID, read.Occurrence, read.DecisionAt, phase.ID)
			if err != nil {
				return nil, err
			}
			if !found {
				return nil, refused("the bank phase is not open")
			}
			if err := d.BarleyBankClaimAllowed(phase.ID, charge, read.DecisionAt, read.Occurrence.StartsAt); err != nil {
				return nil, refused("the bank phase is not claimable")
			}
			amount := d.BarleyBankRebate(phase, charge)
			if amount <= 0 {
				return nil, refused("the bank rebate rounds to zero")
			}
			return []events.RewardLine{{Kind: events.RewardKindCurrency, ResourceKey: "crystal", Amount: amount}}, nil
		})
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	return appevents.ClaimResult{Awards: result.Awards}, nil
}

// claimMizhuVault serves event 1205: the row is the charge threshold and the
// client sends the chest position as sub_award_id
// (MizhuChestDetailNewWindow.lua:77).
func (c Child) claimMizhuVault(ctx context.Context, scope appevents.MutationScope, request appevents.RewardRequest, at time.Time) (appevents.ClaimResult, error) {
	if len(request.ChoiceIDs) > 0 {
		return appevents.ClaimResult{}, appevents.ErrClaimMalformed
	}
	row, found := d.MizhuVaultRowOf(request.AwardID)
	if !found {
		return appevents.ClaimResult{}, refused("the award does not exist")
	}
	choice, giftID, err := d.MizhuVaultChoice(row, int64(request.Choice))
	if err != nil {
		return appevents.ClaimResult{}, appevents.ErrClaimMalformed
	}
	result, err := c.Entitlements.ClaimTx(ctx, scope,
		appevents.Entitlement{RowID: row.ID, Period: appevents.PermanentPeriod(), Choice: choice},
		func(ctx context.Context, read appevents.RewardReadScope) ([]events.RewardLine, error) {
			charge, err := c.windowCharge(ctx, read.Query, read.Actor.PlayerID, read.Occurrence, read.DecisionAt)
			if err != nil {
				return nil, err
			}
			if charge < row.Threshold {
				return nil, refused("the vault charge threshold is not met")
			}
			return c.giftLines(ctx, read, giftID)
		})
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	return appevents.ClaimResult{Awards: result.Awards}, nil
}

// OwnsCharge reports whether 1213 owns one event charge id.
func (c Child) OwnsCharge(chargeID int64) bool {
	if c.ActivityID != d.SupplyBoxActivityID {
		return false
	}
	_, found := d.SupplyBoxRowOfCharge(chargeID)
	return found
}

// ResolveEventPackTx answers the commerceprivilege tap for one 1213 supply box.
// The box is item-only, so its product carries no crystal and the tap grants
// only the gift lines.
func (c Child) ResolveEventPackTx(ctx context.Context, transaction tx.Tx, actor identity.ActorContext, chargeID int64, revision string, at time.Time, op operation.Context) (dp.ChargeProduct, []grant.Line, error) {
	row, found := d.SupplyBoxRowOfCharge(chargeID)
	if !c.purchaseReady() || !found || transaction == nil || revision == "" || at.IsZero() || !actor.PlayerID.Valid() || !actor.LogicalServerID.Valid() {
		return dp.ChargeProduct{}, nil, dp.ErrChargeRefused
	}
	occurrence, err := c.Occurrences.ActiveOccurrenceTx(ctx, transaction, int64(actor.LogicalServerID), d.SupplyBoxActivityID, at)
	if err != nil {
		return dp.ChargeProduct{}, nil, err
	}
	if occurrence == nil || occurrence.State(at) != events.PhaseRunning {
		return dp.ChargeProduct{}, nil, dp.ErrChargeRefused
	}
	if d.SupplyBoxDiscountExpired(row, chargeID, occurrence.StartsAt, at) {
		return dp.ChargeProduct{}, nil, dp.ErrChargeRefused
	}
	level, known, err := c.Levels.PlayerLevelTx(ctx, transaction, actor.PlayerID)
	if err != nil {
		return dp.ChargeProduct{}, nil, err
	}
	if !known {
		return dp.ChargeProduct{}, nil, dp.ErrChargeRefused
	}
	purchased, err := c.purchasedRows(ctx, transaction, actor.PlayerID, *occurrence, at)
	if err != nil {
		return dp.ChargeProduct{}, nil, err
	}
	if err := d.SupplyBoxPurchaseAllowed(row, level, purchased); err != nil {
		return dp.ChargeProduct{}, nil, dp.ErrChargeRefused
	}
	return c.packGrant(ctx, transaction, actor, op, revision, row.GiftID, chargeID)
}

// CheckCatalogueTx is the pinned-catalogue gate: every gift the activity can
// grant must expand from the caller's exact content revision.
func (c Child) CheckCatalogueTx(ctx context.Context, query tx.Queryer, activityID int64, revision string) error {
	if query == nil || activityID != c.ActivityID {
		return appevents.ErrCatalogueMissing
	}
	if c.Gifts == nil || revision == "" {
		return appevents.ErrUnavailable
	}
	for _, giftID := range d.GiftIDs(activityID) {
		lines, found, err := c.Gifts.GiftTxAtRevision(ctx, query, revision, giftID)
		if err != nil {
			return err
		}
		if !found || len(lines) == 0 {
			return appevents.ErrCatalogueMissing
		}
	}
	return nil
}

// SettleMinigameTx settles nothing: every award is a per-player claim.
func (Child) SettleMinigameTx(context.Context, tx.Tx, events.Occurrence, time.Time) error {
	return nil
}

// PurgeMinigameTx deletes nothing: the activities keep no state of their own.
func (Child) PurgeMinigameTx(context.Context, tx.Tx, time.Time, int) (int64, error) {
	return 0, nil
}

func (c Child) giftLines(ctx context.Context, read appevents.RewardReadScope, giftID int64) ([]events.RewardLine, error) {
	lines, found, err := c.Gifts.GiftTxAtRevision(ctx, read.Query, read.ContentRevision, giftID)
	if err != nil {
		return nil, err
	}
	if !found || len(lines) == 0 {
		return nil, appevents.ErrUnavailable
	}
	return lines, nil
}

// packGrant expands a 1213 box into its crystal value and fungible lines,
// routing any hero line through ChoiceGrant. It never requires a crystal line:
// the box gift is item-only.
func (c Child) packGrant(ctx context.Context, transaction tx.Tx, actor identity.ActorContext, op operation.Context, revision string, giftID, chargeID int64) (dp.ChargeProduct, []grant.Line, error) {
	lines, found, err := c.Gifts.GiftTxAtRevision(ctx, transaction, revision, giftID)
	if err != nil {
		return dp.ChargeProduct{}, nil, err
	}
	if !found || len(lines) == 0 {
		return dp.ChargeProduct{}, nil, appevents.ErrCatalogueMissing
	}
	crystal := int64(0)
	fungible := make([]events.RewardLine, 0, len(lines))
	hasHero := false
	for _, line := range lines {
		switch line.Kind {
		case events.RewardKindCurrency:
			if line.ResourceKey == "crystal" {
				crystal += line.Amount
				continue
			}
			fungible = append(fungible, line)
		case events.RewardKindItem:
			fungible = append(fungible, line)
		case events.RewardKindHero:
			hasHero = true
			fungible = append(fungible, line)
		default:
			return dp.ChargeProduct{}, nil, appevents.ErrUnavailable
		}
	}
	if len(fungible) == 0 {
		return dp.ChargeProduct{}, nil, appevents.ErrUnavailable
	}
	var linesOut []grant.Line
	if hasHero {
		_, linesOut, err = c.Entitlements.Grant.ResolveLinesTx(ctx, transaction, actor, op, fungible, revision)
		if err != nil {
			return dp.ChargeProduct{}, nil, err
		}
	} else {
		linesOut, err = fungibleLines(fungible)
		if err != nil {
			return dp.ChargeProduct{}, nil, err
		}
	}
	return dp.ChargeProduct{ID: chargeID, Diamond: crystal}, linesOut, nil
}

func fungibleLines(rewards []events.RewardLine) ([]grant.Line, error) {
	lines := make([]grant.Line, 0, len(rewards))
	for _, line := range rewards {
		switch line.Kind {
		case events.RewardKindCurrency:
			lines = append(lines, grant.Line{Kind: grant.ScalarCurrency, ResourceKey: line.ResourceKey, Amount: line.Amount})
		case events.RewardKindItem:
			lines = append(lines, grant.Line{Kind: grant.StackItem, ItemID: line.ItemID, Amount: line.Amount})
		default:
			return nil, appevents.ErrUnavailable
		}
	}
	return lines, nil
}

// dayCharge sums the current game day's qualifying charge inside the
// occurrence window.
func (c Child) dayCharge(ctx context.Context, query tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, at time.Time) (int64, error) {
	from, to := d.DayWindow(occurrence.StartsAt, at)
	if occurrence.EndsAt != nil && occurrence.EndsAt.Before(to) {
		to = *occurrence.EndsAt
	}
	if !to.After(from) {
		return 0, nil
	}
	return c.Charges.PlayerChargeTx(ctx, query, playerID, from, to)
}

// windowCharge sums the qualifying charge over the occurrence window.
func (c Child) windowCharge(ctx context.Context, query tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, at time.Time) (int64, error) {
	from, to, ok := d.OccurrenceWindow(occurrence.StartsAt, occurrence.EndsAt, at)
	if !ok {
		return 0, nil
	}
	return c.Charges.PlayerChargeTx(ctx, query, playerID, from, to)
}

func (c Child) phaseCharges(ctx context.Context, query tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, at time.Time) ([2]int64, error) {
	var charges [2]int64
	for _, phase := range d.BarleyBankPhases() {
		charge, found, err := c.phaseCharge(ctx, query, playerID, occurrence, at, phase.ID)
		if err != nil {
			return charges, err
		}
		if found {
			charges[phase.ID-1] = charge
		}
	}
	return charges, nil
}

func (c Child) phaseCharge(ctx context.Context, query tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, at time.Time, phaseID int64) (int64, bool, error) {
	from, to, ok := d.BarleyBankPhaseWindow(phaseID, occurrence.StartsAt, occurrence.EndsAt)
	if !ok {
		return 0, false, nil
	}
	charge, err := c.Charges.PlayerChargeTx(ctx, query, playerID, from, to)
	if err != nil {
		return 0, false, err
	}
	return charge, true, nil
}

// purchasedRows reports which 1213 charge ids the player already bought
// inside the occurrence window.
func (c Child) purchasedRows(ctx context.Context, query tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, at time.Time) (map[int64]bool, error) {
	to := at
	if occurrence.EndsAt != nil && occurrence.EndsAt.Before(to) {
		to = *occurrence.EndsAt
	}
	purchased := make(map[int64]bool, len(d.SupplyBoxChargeIDs()))
	if !to.After(occurrence.StartsAt) {
		return purchased, nil
	}
	lastBuys, err := c.Purchases.PlayerProductLastBuysTx(ctx, query, playerID, d.SupplyBoxChargeIDs())
	if err != nil {
		return nil, err
	}
	from, until := occurrence.StartsAt.Unix(), to.Unix()
	for chargeID, boughtAt := range lastBuys {
		if boughtAt >= from && boughtAt <= until {
			purchased[chargeID] = true
		}
	}
	return purchased, nil
}

func claimedToday(claims []appevents.Claim, period string) map[int64]bool {
	claimed := make(map[int64]bool, len(claims))
	for _, claim := range claims {
		if claim.Period == period {
			claimed[claim.Tier] = true
		}
	}
	return claimed
}

func claimedTiers(claims []appevents.Claim) map[int64]bool {
	claimed := make(map[int64]bool, len(claims))
	for _, claim := range claims {
		claimed[claim.Tier] = true
	}
	return claimed
}

func claimedChoices(claims []appevents.Claim) map[int64]int64 {
	choices := make(map[int64]int64, len(claims))
	for _, claim := range claims {
		choices[claim.Tier] = int64(claim.Choice)
	}
	return choices
}

func refused(reason string) error {
	return fmt.Errorf("%w: %s", appevents.ErrClaimRejected, reason)
}

// Module is one activity's EA-17 registration. 1213 is a purchase pack with no
// MID 231 arm; the three charge-claim activities are transactional children.
func Module(child Child) appevents.Module {
	module := appevents.Module{
		ActivityID: child.ActivityID,
		Archetype:  events.ArchetypeMinigame,
		Details:    child,
		Minigame:   child,
		Catalogue:  child,
	}
	if child.ActivityID != d.SupplyBoxActivityID {
		module.TransactionalClaims = child
	}
	return module
}

// Router dispatches an event charge id to 1213 and leaves every other id to
// the composition's existing resolver.
type Router struct {
	Resolvers []PackResolver
	Fallback  EventPackResolver
}

// PackResolver is one child's tap arm: it owns a disjoint charge-id set.
type PackResolver interface {
	OwnsCharge(int64) bool
	ResolveEventPackTx(context.Context, tx.Tx, identity.ActorContext, int64, string, time.Time, operation.Context) (dp.ChargeProduct, []grant.Line, error)
}

// EventPackResolver is the commerceprivilege tap seam.
type EventPackResolver interface {
	ResolveEventPackTx(context.Context, tx.Tx, identity.ActorContext, int64, string, time.Time, operation.Context) (dp.ChargeProduct, []grant.Line, error)
}

func (r Router) ResolveEventPackTx(ctx context.Context, transaction tx.Tx, actor identity.ActorContext, chargeID int64, revision string, at time.Time, op operation.Context) (dp.ChargeProduct, []grant.Line, error) {
	for _, resolver := range r.Resolvers {
		if resolver != nil && resolver.OwnsCharge(chargeID) {
			return resolver.ResolveEventPackTx(ctx, transaction, actor, chargeID, revision, at, op)
		}
	}
	if r.Fallback != nil {
		return r.Fallback.ResolveEventPackTx(ctx, transaction, actor, chargeID, revision, at, op)
	}
	return dp.ChargeProduct{}, nil, dp.ErrChargeRefused
}

var (
	_ appevents.ActivityDetailBuilder = Child{}
	_ appevents.TransactionalClaims   = Child{}
	_ appevents.MinigameChild         = Child{}
	_ appevents.CatalogueReadiness    = Child{}
	_ PackResolver                    = Child{}
)
