// Package iappacks applies Wave E4's IAP purchase-pack activities
// (I11A_EVENTS_WAVE_E4_V1 section 1.2). A pack is bought through the store SDK
// with the activity's own charge id, so this package answers two questions: the
// MID 229/234 details object, and the commerceprivilege tap's resolver for a
// charge id the base store catalogue does not list.
package iappacks

import (
	"context"
	"time"

	appevents "gxb.local/backend/v2/internal/application/events"
	"gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/iappacks"
	"gxb.local/backend/v2/internal/domain/grant"
	"gxb.local/backend/v2/internal/domain/identity"
	dp "gxb.local/backend/v2/internal/domain/privilege"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// Occurrences is the events owner's active-occurrence read.
type Occurrences interface {
	ActiveOccurrenceTx(context.Context, tx.Queryer, int64, int64, time.Time) (*events.Occurrence, error)
}

// ProductCharges is the shared commerceprivilege per-product read port under
// this package's name (I11A_EVENTS_SHARED_SEAMS_V1 S1).
type ProductCharges = appevents.ProductChargeReads

// Gifts expands one gift row of the caller-pinned content revision.
type Gifts interface {
	GiftTxAtRevision(context.Context, tx.Queryer, string, int64) ([]events.RewardLine, bool, error)
}

// Definitions is the events owner's exact definition read: the occurrence's
// pinned definition revision answers the content revision its gifts expand
// from, never the tap's active one.
type Definitions interface {
	DefinitionTx(context.Context, tx.Queryer, int64, int64) (*appevents.DefinitionRecord, error)
}

// Resolver is the shared tap resolver of every Wave E4 pack activity: the
// charge id alone picks the activity, so commerceprivilege holds one value.
type Resolver struct {
	Occurrences Occurrences
	Charges     ProductCharges
	Gifts       Gifts
	Definitions Definitions
	Grant       appevents.ChoiceGrant
}

func (r Resolver) ready() bool {
	return r.Occurrences != nil && r.Charges != nil && r.Gifts != nil && r.Definitions != nil
}

// Child is one Wave E4 IAP pack activity: the shared resolver plus the activity
// id its own MID 229 details read is gated on.
type Child struct {
	ActivityID int64
	Resolver
}

func (c Child) ready() bool {
	return c.ActivityID > 0 && c.Resolver.ready()
}

// DetailsTx builds the stock MID 229/234 details object from indexed reads. It
// never writes and never advances shared state.
func (c Child) DetailsTx(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, at time.Time) (map[string]any, error) {
	rule, known := d.RuleOf(c.ActivityID)
	if !c.ready() || !known || q == nil || !playerID.Valid() || occurrence.ID <= 0 || at.IsZero() || occurrence.ActivityID != c.ActivityID {
		return nil, appevents.ErrUnavailable
	}
	counts, err := c.countsTx(ctx, q, playerID, rule, occurrence, at)
	if err != nil {
		return nil, err
	}
	return rule.Details(counts), nil
}

// ResolveEventPackTx answers the commerceprivilege tap for one Wave E4 charge
// id: the active occurrence on the actor's server, the remaining per-occurrence
// limit and the pack's gift lines at the occurrence's pinned content revision.
// It returns dp.ErrChargeRefused for a pack that is not running or already sold
// out.
func (r Resolver) ResolveEventPackTx(ctx context.Context, t tx.Tx, a identity.ActorContext, chargeID int64, revision string, at time.Time, op operation.Context) (dp.ChargeProduct, []grant.Line, error) {
	rule, pack, found := d.RuleOfCharge(chargeID)
	if !r.ready() || !found || t == nil || revision == "" || at.IsZero() || !a.PlayerID.Valid() || !a.LogicalServerID.Valid() {
		return dp.ChargeProduct{}, nil, dp.ErrChargeRefused
	}
	occurrence, err := r.Occurrences.ActiveOccurrenceTx(ctx, t, int64(a.LogicalServerID), rule.ActivityID, at)
	if err != nil {
		return dp.ChargeProduct{}, nil, err
	}
	if occurrence == nil || occurrence.State(at) != events.PhaseRunning {
		return dp.ChargeProduct{}, nil, dp.ErrChargeRefused
	}
	pinned, err := r.pinnedRevision(ctx, t, occurrence)
	if err != nil {
		return dp.ChargeProduct{}, nil, err
	}
	counts, err := r.countsTx(ctx, t, a.PlayerID, rule, *occurrence, at)
	if err != nil {
		return dp.ChargeProduct{}, nil, err
	}
	if !rule.Buyable(counts, chargeID) {
		return dp.ChargeProduct{}, nil, dp.ErrChargeRefused
	}
	rewardLines, expanded, err := r.Gifts.GiftTxAtRevision(ctx, t, pinned, pack.GiftID)
	if err != nil {
		return dp.ChargeProduct{}, nil, err
	}
	if !expanded {
		return dp.ChargeProduct{}, nil, appevents.ErrCatalogueMissing
	}
	nonCrystal, crystal, hasHero, err := splitPackLines(rewardLines)
	if err != nil || crystal != pack.Diamond || len(nonCrystal) == 0 {
		return dp.ChargeProduct{}, nil, appevents.ErrUnavailable
	}
	if hasHero {
		_, fungible, err := r.Grant.ResolveLinesTx(ctx, t, a, op, nonCrystal, pinned)
		if err != nil {
			return dp.ChargeProduct{}, nil, err
		}
		return dp.ChargeProduct{ID: chargeID, Diamond: pack.Diamond, VIPExp: pack.VIPExp}, fungible, nil
	}
	lines, err := fungiblePackLines(nonCrystal)
	if err != nil {
		return dp.ChargeProduct{}, nil, err
	}
	return dp.ChargeProduct{ID: chargeID, Diamond: pack.Diamond, VIPExp: pack.VIPExp}, lines, nil
}

// pinnedRevision is the content revision the occurrence was scheduled with.
// The tap's own content policy is the active revision, so a pack must never
// expand (or grant a hero) from it: the occurrence keeps what it shipped with.
func (r Resolver) pinnedRevision(ctx context.Context, q tx.Queryer, occurrence *events.Occurrence) (string, error) {
	if occurrence.DefinitionRevision <= 0 {
		return "", dp.ErrChargeRefused
	}
	definition, err := r.Definitions.DefinitionTx(ctx, q, occurrence.ActivityID, occurrence.DefinitionRevision)
	if err != nil {
		return "", err
	}
	if definition == nil || definition.ContentRevision == "" {
		return "", dp.ErrChargeRefused
	}
	return definition.ContentRevision, nil
}

// splitPackLines separates crystal (paid by the product's own crystal line)
// from the remaining gift lines so crystal is never granted twice.
func splitPackLines(rewards []events.RewardLine) ([]events.RewardLine, int64, bool, error) {
	out := make([]events.RewardLine, 0, len(rewards))
	crystal := int64(0)
	hasHero := false
	for _, line := range rewards {
		switch line.Kind {
		case events.RewardKindCurrency:
			if line.ResourceKey == "crystal" {
				crystal += line.Amount
				continue
			}
			out = append(out, line)
		case events.RewardKindItem:
			out = append(out, line)
		case events.RewardKindHero:
			hasHero = true
			out = append(out, line)
		default:
			return nil, 0, false, appevents.ErrUnavailable
		}
	}
	return out, crystal, hasHero, nil
}

func fungiblePackLines(rewards []events.RewardLine) ([]grant.Line, error) {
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

// countsTx reads the per-charge purchase counts of one occurrence read window.
// A zero-diamond pack leaves no charge-ledger row, so a last purchase inside the
// window raises that pack's count from 0 to 1: one purchase per occurrence is
// the smallest limit the family ships, and the purchase row is the only durable
// record such a pack can leave.
func (r Resolver) countsTx(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, rule d.Rule, occurrence events.Occurrence, at time.Time) (map[int64]int64, error) {
	counts := make(map[int64]int64, len(rule.Packs))
	from := occurrence.StartsAt
	ended := occurrence.EndsAt != nil && !at.Before(*occurrence.EndsAt)
	to := at
	if occurrence.EndsAt != nil && occurrence.EndsAt.Before(to) {
		to = *occurrence.EndsAt
	}
	if !to.After(from) {
		return counts, nil
	}
	chargeIDs := make([]int64, len(rule.Packs))
	for index, pack := range rule.Packs {
		chargeIDs[index] = pack.ChargeID
	}
	ledger, err := r.Charges.PlayerProductCountsTx(ctx, q, playerID, from, to, chargeIDs)
	if err != nil {
		return nil, err
	}
	lastBuys, err := r.Charges.PlayerProductLastBuysTx(ctx, q, playerID, chargeIDs)
	if err != nil {
		return nil, err
	}
	lower := from.Unix()
	upper := at.Unix()
	for _, chargeID := range chargeIDs {
		count := ledger[chargeID]
		lastBuy := lastBuys[chargeID]
		if count == 0 && lastBuy >= lower {
			if ended {
				if lastBuy < occurrence.EndsAt.Unix() {
					count = 1
				}
			} else if lastBuy <= upper && (occurrence.EndsAt == nil || lastBuy < occurrence.EndsAt.Unix()) {
				count = 1
			}
		}
		counts[chargeID] = count
	}
	return counts, nil
}

// CheckCatalogueTx is the pinned-readiness gate: every gift a pack grants must
// expand from the caller's exact content revision.
func (c Child) CheckCatalogueTx(ctx context.Context, q tx.Queryer, activityID int64, revision string) error {
	if c.Gifts == nil || q == nil || activityID != c.ActivityID || revision == "" {
		return appevents.ErrCatalogueMissing
	}
	rule, known := d.RuleOf(activityID)
	if !known {
		return appevents.ErrCatalogueMissing
	}
	for _, giftID := range rule.GiftIDs() {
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

// SettleMinigameTx settles nothing: the pack is granted by the tap, not by an
// occurrence settlement.
func (Child) SettleMinigameTx(context.Context, tx.Tx, events.Occurrence, time.Time) error {
	return nil
}

// PurgeMinigameTx deletes nothing: the family keeps no state of its own.
func (Child) PurgeMinigameTx(context.Context, tx.Tx, time.Time, int) (int64, error) {
	return 0, nil
}

var (
	_ appevents.ActivityDetailBuilder = Child{}
	_ appevents.CatalogueReadiness    = Child{}
	_ appevents.MinigameChild         = Child{}
	_ EventPackResolver               = Resolver{}
)

// EventPackResolver is the consumer-side shape commerceprivilege declares; the
// compile-time assertion above keeps the two in step.
type EventPackResolver interface {
	ResolveEventPackTx(context.Context, tx.Tx, identity.ActorContext, int64, string, time.Time, operation.Context) (dp.ChargeProduct, []grant.Line, error)
}
