package wavee7

import (
	"context"
	"time"

	appevents "gxb.local/backend/v2/internal/application/events"
	"gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/wavee7"
	"gxb.local/backend/v2/internal/domain/grant"
	"gxb.local/backend/v2/internal/domain/identity"
	dp "gxb.local/backend/v2/internal/domain/privilege"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// LevelCharge is event 1136's module: MID 229 details and the IAP tap resolver
// for its ten charge ids. The client never sends MID 231 for this activity.
type LevelCharge struct {
	Occurrences Occurrences
	Purchases   Purchases
	Levels      Levels
	Gifts       Gifts
	Grant       appevents.ChoiceGrant
}

func (c *LevelCharge) ready() bool {
	return c != nil && c.Occurrences != nil && c.Purchases != nil && c.Levels != nil && c.Gifts != nil && c.Grant.Grants != nil
}

func (c *LevelCharge) DetailsTx(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, at time.Time) (map[string]any, error) {
	return c.ExactDetailsTx(ctx, q, playerID, occurrence, appevents.DefinitionRecord{}, at)
}

// ExactDetailsTx builds the MID 229 object from indexed reads only.
func (c *LevelCharge) ExactDetailsTx(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, _ appevents.DefinitionRecord, at time.Time) (map[string]any, error) {
	if !c.ready() || q == nil || !playerID.Valid() || occurrence.ID <= 0 || at.IsZero() || occurrence.ActivityID != d.LevelChargeActivityID {
		return nil, d.ErrInvalid
	}
	level, found, err := c.Levels.PlayerLevelTx(ctx, q, playerID)
	if err != nil {
		return nil, err
	}
	if !found {
		level = 0
	}
	counts, err := paidCountsTx(ctx, q, c.Purchases, playerID, occurrence, at, d.LevelChargeChargeIDs())
	if err != nil {
		return nil, err
	}
	awarded := make(map[int64]bool, len(d.LevelChargeRows()))
	for _, row := range d.LevelChargeRows() {
		awarded[row.ID] = counts[row.ChargeID] > 0 || counts[row.DiscountChargeID] > 0
	}
	return d.LevelChargeDetails(level, awarded, occurrence.StartsAt), nil
}

func (c *LevelCharge) OwnsCharge(chargeID int64) bool {
	_, found := d.LevelChargeRowOfCharge(chargeID)
	return found
}

// ResolveEventPackTx answers the commerceprivilege tap for one level charge
// gift: the running occurrence, the one-purchase rule and the gift lines.
func (c *LevelCharge) ResolveEventPackTx(ctx context.Context, t tx.Tx, actor identity.ActorContext, chargeID int64, revision string, at time.Time, op operation.Context) (dp.ChargeProduct, []grant.Line, error) {
	row, found := d.LevelChargeRowOfCharge(chargeID)
	if !c.ready() || !found || t == nil || revision == "" || at.IsZero() || !actor.PlayerID.Valid() || !actor.LogicalServerID.Valid() {
		return dp.ChargeProduct{}, nil, dp.ErrChargeRefused
	}
	occurrence, err := c.Occurrences.ActiveOccurrenceTx(ctx, t, int64(actor.LogicalServerID), d.LevelChargeActivityID, at)
	if err != nil {
		return dp.ChargeProduct{}, nil, err
	}
	if !running(occurrence, at) {
		return dp.ChargeProduct{}, nil, dp.ErrChargeRefused
	}
	level, foundLevel, err := c.Levels.PlayerLevelTx(ctx, t, actor.PlayerID)
	if err != nil {
		return dp.ChargeProduct{}, nil, err
	}
	if !foundLevel || level < row.Level {
		return dp.ChargeProduct{}, nil, dp.ErrChargeRefused
	}
	// The discount id is only sold inside the twelve hours MID 229 counts from
	// open_time (Activity1136.lua:94-95).
	if chargeID == row.DiscountChargeID && at.After(occurrence.StartsAt.Add(d.LevelChargeDiscountWindow)) {
		return dp.ChargeProduct{}, nil, dp.ErrChargeRefused
	}
	counts, err := paidCountsTx(ctx, t, c.Purchases, actor.PlayerID, *occurrence, at, []int64{row.ChargeID, row.DiscountChargeID})
	if err != nil {
		return dp.ChargeProduct{}, nil, err
	}
	if counts[row.ChargeID] > 0 || counts[row.DiscountChargeID] > 0 {
		return dp.ChargeProduct{}, nil, dp.ErrChargeRefused
	}
	crystal, lines, err := packGrantTx(ctx, c.Gifts, c.Grant, t, actor, op, revision, row.GiftID)
	if err != nil {
		return dp.ChargeProduct{}, nil, err
	}
	return dp.ChargeProduct{ID: chargeID, Diamond: crystal}, lines, nil
}

// CheckCatalogueTx is the module's pinned-readiness gate.
func (c *LevelCharge) CheckCatalogueTx(ctx context.Context, q tx.Queryer, activityID int64, revision string) error {
	if c == nil || c.Gifts == nil || q == nil || activityID != d.LevelChargeActivityID || revision == "" {
		return appevents.ErrCatalogueMissing
	}
	for _, row := range d.LevelChargeRows() {
		lines, found, err := c.Gifts.GiftTxAtRevision(ctx, q, revision, row.GiftID)
		if err != nil {
			return err
		}
		if !found || len(lines) == 0 {
			return appevents.ErrCatalogueMissing
		}
	}
	return nil
}

// SettleMinigameTx settles nothing: the gift is granted by the tap.
func (c *LevelCharge) SettleMinigameTx(ctx context.Context, t tx.Tx, occurrence events.Occurrence, at time.Time) error {
	if !c.ready() || t == nil || occurrence.ID <= 0 || at.IsZero() || occurrence.ActivityID != d.LevelChargeActivityID {
		return d.ErrInvalid
	}
	return nil
}

// PurgeMinigameTx deletes nothing: the family keeps no state of its own.
func (c *LevelCharge) PurgeMinigameTx(context.Context, tx.Tx, time.Time, int) (int64, error) {
	return 0, nil
}

var (
	_ appevents.ActivityDetailBuilder      = (*LevelCharge)(nil)
	_ appevents.ExactActivityDetailBuilder = (*LevelCharge)(nil)
	_ appevents.MinigameChild              = (*LevelCharge)(nil)
	_ appevents.CatalogueReadiness         = (*LevelCharge)(nil)
	_ PackResolver                         = (*LevelCharge)(nil)
)
