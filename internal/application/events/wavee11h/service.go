// Package wavee11h applies the Wave E11H Sakura Wishes events on the shared
// event foundation: 1151 Prayer Tree (MIDs 3035/2569) and 1198 Sakura Wishes 2
// (MIDs 3003/2848), both reading their MID 229/234 details from the shared
// claim ledger. Every mutation runs through the shared MutationRunner, so the
// operation receipt, the exact definition revision and the pinned catalogue
// answer a replay before any rule runs. The wave adds no migration and no
// state table.
package wavee11h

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
	"gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/wavee11h"
	"gxb.local/backend/v2/internal/domain/grant"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

const (
	summonAction = "sakura-summon"
	summonSchema = "gxb.events.wavee11h.sakura_summon.v1"
	superAction  = "sakura-super"
	superSchema  = "gxb.events.wavee11h.sakura_super.v1"
	rareRarity   = int64(3)
)

// Claims reads the draw streak the details projection and both mutations need.
type Claims interface {
	ClaimChoiceCountsTx(context.Context, tx.Queryer, int64, int64, string) (int64, map[int]int64, error)
	LastClaimTierTx(context.Context, tx.Queryer, int64, int64, string, int) (int64, error)
}

// Privileges is the existing Commerce VIP reader.
type Privileges interface {
	SnapshotTx(context.Context, tx.Queryer, identity.PlayerID, time.Time) (appi5.PrivilegeSnapshot, error)
}

// Child is one Wave E11H activity. Mutations is a pointer so composition can
// attach the shared runner after the module list exists.
type Child struct {
	ActivityID   int64
	Claims       Claims
	Privileges   Privileges
	Costs        appi5.TxMaterialCostDebiter
	Entitlements appevents.Entitlements
	Mutations    *appevents.MutationRunner
}

func (c *Child) detailsReady() bool {
	return c != nil && c.Claims != nil
}

func (c *Child) claimReady() bool {
	return c.detailsReady() && c.Privileges != nil && c.Costs != nil &&
		c.Entitlements.Claims != nil && c.Entitlements.Grant.Grants != nil && c.Mutations != nil
}

// DetailsTx builds the MID 229/234 object from indexed reads only.
func (c *Child) DetailsTx(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, at time.Time) (map[string]any, error) {
	if !c.detailsReady() || q == nil || !playerID.Valid() || occurrence.ID <= 0 || at.IsZero() ||
		occurrence.ActivityID != c.ActivityID {
		return nil, appevents.ErrUnavailable
	}
	progress, err := c.progressTx(ctx, q, playerID, occurrence.ID)
	if err != nil {
		return nil, err
	}
	return d.Details(progress), nil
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

// CheckCatalogueTx is the pinned-catalogue gate. Both collections are compiled
// tables rather than stored catalogue rows, so a non-empty revision the deploy
// pinned is the whole requirement (as in anniversarygacha).
func (c *Child) CheckCatalogueTx(_ context.Context, q tx.Queryer, activityID int64, revision string) error {
	if c == nil || q == nil || activityID != c.ActivityID || revision == "" {
		return appevents.ErrCatalogueMissing
	}
	if _, found := d.TableOf(activityID); !found {
		return appevents.ErrUnavailable
	}
	return nil
}

// Summon serves MID 3035 ACTIVITY_1151_AWARD and MID 3003 CHEST_US2_AWARD. The
// client's award_id selects one, ten, one ticket or ten ticket draws
// (SakuraWishes.lua:24-75, SakuraWishes2.lua:20-99).
func (c *Child) Summon(ctx context.Context, actor identity.ActorContext, activityID, awardID int64, op operation.Context) (map[string]any, error) {
	if c == nil || activityID != c.ActivityID || !c.claimReady() {
		return nil, appevents.ErrUnavailable
	}
	table, found := d.TableOf(c.ActivityID)
	if !found {
		return nil, appevents.ErrUnavailable
	}
	if _, err := table.Method(awardID); err != nil {
		return nil, appevents.ErrClaimMalformed
	}
	parameters, err := json.Marshal(struct {
		ActivityID int64 `json:"activity_id"`
		AwardID    int64 `json:"award_id"`
	}{activityID, awardID})
	if err != nil {
		return nil, err
	}
	return c.run(ctx, actor, op, appevents.MutationRequest{
		ActivityID: c.ActivityID, Action: summonAction, Parameters: parameters,
		ResultSchema: summonSchema, PolicyVersion: d.PolicyID,
	}, func(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
		return c.summonBody(ctx, scope, awardID)
	})
}

func (c *Child) summonBody(ctx context.Context, scope appevents.MutationScope, awardID int64) (json.RawMessage, error) {
	table, found := d.TableOf(c.ActivityID)
	if !found {
		return nil, appevents.ErrUnavailable
	}
	method, err := table.Method(awardID)
	if err != nil {
		return nil, ruleError(err)
	}
	at := scope.TimedOperation.DecisionAt()
	if !scope.Occurrence.Active(at) {
		return nil, refused("the activity is not running")
	}
	snapshot, err := c.Privileges.SnapshotTx(ctx, scope.Tx, scope.Actor.PlayerID, at)
	if err != nil {
		return nil, err
	}
	drops, err := d.Draw(table.Drops, snapshot.VIPLevel, method.Count, func(offset uint64) uint64 {
		return drawValue(scope.GrantOperation, "events.wavee11h.draw/v1", offset)
	})
	if err != nil {
		return nil, ruleError(err)
	}
	draws, _, err := c.Claims.ClaimChoiceCountsTx(ctx, scope.Tx, int64(scope.Actor.PlayerID), scope.Occurrence.ID, d.DrawPeriod)
	if err != nil {
		return nil, err
	}
	for index, drop := range drops {
		tier := draws + int64(index) + 1
		claim := appevents.Claim{
			PlayerID: int64(scope.Actor.PlayerID), OccurrenceID: scope.Occurrence.ID, Tier: tier,
			Period: d.DrawPeriod, Choice: int(drop.Rarity), ClaimedAt: at.UTC(),
			GrantReceipt: claimBusinessKey(scope, summonAction, tier),
		}
		if _, inserted, err := c.Entitlements.Claims.InsertClaimTx(ctx, scope.Tx, claim); err != nil {
			return nil, err
		} else if !inserted {
			return nil, refused("the summon is already recorded")
		}
	}
	lines := make([]events.RewardLine, 0, len(drops))
	for _, drop := range drops {
		lines = append(lines, drop.Line())
	}
	awards, err := c.settlePriced(ctx, scope, lines, costOf(method), summonAction, draws+1)
	if err != nil {
		return nil, err
	}
	progress, err := c.progressTx(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence.ID)
	if err != nil {
		return nil, err
	}
	if awards == nil {
		awards = []map[string]any{}
	}
	return json.Marshal(map[string]any{
		"awards": awards,
		"items":  []map[string]any{},
		"extra":  progress,
	})
}

// SuperBonus serves MID 2569 SAKURA_WISHES_SUPER_BONUS and MID 2848
// SAKURA_WISHES2_SUPER_BONUS: the shining chest after the pity threshold.
func (c *Child) SuperBonus(ctx context.Context, actor identity.ActorContext, activityID int64, op operation.Context) (map[string]any, error) {
	if c == nil || activityID != c.ActivityID || !c.claimReady() {
		return nil, appevents.ErrUnavailable
	}
	parameters, err := json.Marshal(struct {
		ActivityID int64 `json:"activity_id"`
	}{activityID})
	if err != nil {
		return nil, err
	}
	return c.run(ctx, actor, op, appevents.MutationRequest{
		ActivityID: c.ActivityID, Action: superAction, Parameters: parameters,
		ResultSchema: superSchema, PolicyVersion: d.PolicyID,
	}, func(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
		return c.superBody(ctx, scope)
	})
}

func (c *Child) superBody(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
	table, found := d.TableOf(c.ActivityID)
	if !found {
		return nil, appevents.ErrUnavailable
	}
	at := scope.TimedOperation.DecisionAt()
	if !scope.Occurrence.Active(at) {
		return nil, refused("the activity is not running")
	}
	snapshot, err := c.Privileges.SnapshotTx(ctx, scope.Tx, scope.Actor.PlayerID, at)
	if err != nil {
		return nil, err
	}
	draws, _, err := c.Claims.ClaimChoiceCountsTx(ctx, scope.Tx, int64(scope.Actor.PlayerID), scope.Occurrence.ID, d.DrawPeriod)
	if err != nil {
		return nil, err
	}
	progress, err := c.progressTx(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence.ID)
	if err != nil {
		return nil, err
	}
	if err := d.SuperAllowed(table, snapshot.VIPLevel, progress); err != nil {
		return nil, ruleError(err)
	}
	drop, err := d.SuperDrop(table.Drops, snapshot.VIPLevel, drawValue(scope.GrantOperation, "events.wavee11h.super/v1", 0))
	if err != nil {
		return nil, ruleError(err)
	}
	if draws < 1 {
		return nil, refused("the chest has no draw count")
	}
	claim := appevents.Claim{
		PlayerID: int64(scope.Actor.PlayerID), OccurrenceID: scope.Occurrence.ID, Tier: draws,
		Period: d.SuperPeriod, Choice: 1, ClaimedAt: at.UTC(),
		GrantReceipt: claimBusinessKey(scope, superAction, draws),
	}
	if _, inserted, err := c.Entitlements.Claims.InsertClaimTx(ctx, scope.Tx, claim); err != nil {
		return nil, err
	} else if !inserted {
		return nil, refused("the super chest is already recorded")
	}
	awards, err := c.Entitlements.Grant.GrantLines(ctx, scope.Tx, scope.Actor, scope.GrantOperation, &scope.Occurrence,
		[]events.RewardLine{drop.Line()}, scope.ContentRevision, claimBusinessKey(scope, superAction, draws))
	if err != nil {
		return nil, err
	}
	progress, err = c.progressTx(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence.ID)
	if err != nil {
		return nil, err
	}
	if awards == nil {
		awards = []map[string]any{}
	}
	return json.Marshal(map[string]any{"awards": awards, "extra": progress})
}

// progressTx is the one pity projection: draws since the last rarity-3 drop or
// super-chest claim.
func (c *Child) progressTx(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrenceID int64) (int64, error) {
	draws, _, err := c.Claims.ClaimChoiceCountsTx(ctx, q, int64(playerID), occurrenceID, d.DrawPeriod)
	if err != nil {
		return 0, err
	}
	lastRare, err := c.Claims.LastClaimTierTx(ctx, q, int64(playerID), occurrenceID, d.DrawPeriod, int(rareRarity))
	if err != nil {
		return 0, err
	}
	lastSuper, err := c.Claims.LastClaimTierTx(ctx, q, int64(playerID), occurrenceID, d.SuperPeriod, 0)
	if err != nil {
		return 0, err
	}
	return d.Progress(draws, lastRare, lastSuper), nil
}

func costOf(method d.Method) appi5.MaterialCost {
	if method.Ticket {
		return appi5.MaterialCost{Stacks: []appi5.StackMaterialCost{{ItemID: d.TicketItemID, Amount: method.Count}}}
	}
	return appi5.MaterialCost{Scalars: []appi5.ScalarMaterialCost{{ResourceKey: "crystal", Amount: method.CrystalPrice}}}
}

// settlePriced resolves the hero lines first and settles the cost with one
// debit or one i5 debit+grant union (the E10D composition).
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
	businessKey := claimBusinessKey(scope, label, key)
	prepared, err := exchange.PrepareMaterialExchangeGrantTx(ctx, scope.Tx, scope.Actor, appi5.MaterialExchangeRequest{
		Cost: cost,
		Restoration: grant.Plan{
			PlayerID: scope.Actor.PlayerID,
			Source: grant.SourceIdentity{
				Domain: "events", Operation: label, BusinessKey: businessKey,
				Occurrence: strconv.FormatInt(scope.Occurrence.ID, 10), PolicyVersion: d.PolicyID,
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

func claimBusinessKey(scope appevents.MutationScope, label string, key int64) string {
	return fmt.Sprintf("event:%d:%d:%s:%d:%s", scope.Occurrence.ID, int64(scope.Actor.PlayerID), label, key,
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

// SettleMinigameTx settles nothing: every draw and chest grants at once, so
// the occurrence-end hook has no work.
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
	return appevents.Module{
		ActivityID: child.ActivityID,
		Archetype:  events.ArchetypeMinigame,
		Details:    child,
		Minigame:   child,
		Catalogue:  child,
	}
}

var (
	_ appevents.ActivityDetailBuilder      = (*Child)(nil)
	_ appevents.ExactActivityDetailBuilder = (*Child)(nil)
	_ appevents.MinigameChild              = (*Child)(nil)
	_ appevents.CatalogueReadiness         = (*Child)(nil)
)
