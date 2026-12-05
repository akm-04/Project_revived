// Package flipgift applies events 1121 Consume Gift and 1122 Charge Gift
// (I11A_EVENTS_WAVE_E6_V1 section 1.2). One Child parameterised by activity id
// serves MID 229 details, the summon MID (2464 or 2465) and the MID 231 cat
// claim through the shared MutationRunner and ChoiceGrant seams.
package flipgift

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
	d "gxb.local/backend/v2/internal/domain/events/flipgift"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/domain/modes"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

const (
	summonAction = "summon"
	summonSchema = "gxb.events.flipgift.summon.v1"
)

// Store is the flip gift state port.
type Store interface {
	ReadFlipGiftStateTx(context.Context, tx.Queryer, int64, identity.PlayerID) (d.State, bool, error)
	LockFlipGiftStateTx(context.Context, tx.Tx, int64, identity.PlayerID, d.State, time.Time) (d.State, error)
	SaveFlipGiftStateTx(context.Context, tx.Tx, int64, identity.PlayerID, d.State, time.Time) error
	PurgeFlipGiftSettledTx(context.Context, tx.Tx, int64, time.Time, int) (int64, error)
}

// summonRequest is the exact client body of either summon MID.
type summonRequest struct {
	SummonType  int64 `json:"summon_type"`
	SummonIndex int64 `json:"summon_index"`
}

// Child is one activity's module. ActivityID selects the consume gift rules or
// the charge gift rules; Charges is read only by the charge gift.
type Child struct {
	ActivityID int64
	Store      Store
	Charges    appevents.ChargeReads
	Grant      appevents.ChoiceGrant
	Mutations  *appevents.MutationRunner
}

func knownActivity(activityID int64) bool {
	return activityID == d.ConsumeGiftActivityID || activityID == d.ChargeGiftActivityID
}

func (c *Child) detailsReady() bool {
	if c == nil || c.Store == nil || !knownActivity(c.ActivityID) {
		return false
	}
	if c.ActivityID == d.ChargeGiftActivityID {
		return c.Charges != nil
	}
	return true
}

func (c *Child) mutationReady() bool {
	if !c.detailsReady() || c.Grant.Grants == nil {
		return false
	}
	if c.ActivityID == d.ConsumeGiftActivityID {
		return c.Grant.Exchange != nil
	}
	return true
}

func (c *Child) summonReady() bool {
	return c.mutationReady() && c.Mutations != nil
}

// CheckCatalogueTx is the pinned-catalogue gate. Both activities' dropboxes are
// compiled from the client tables, so the gate proves the deploy pinned a
// content revision the grant path resolves under.
func (c *Child) CheckCatalogueTx(_ context.Context, q tx.Queryer, activityID int64, revision string) error {
	if c == nil || q == nil || activityID != c.ActivityID || !knownActivity(activityID) || revision == "" {
		return appevents.ErrCatalogueMissing
	}
	return nil
}

// DetailsTx builds the MID 229 projection without writing a state row.
func (c *Child) DetailsTx(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, at time.Time) (map[string]any, error) {
	if !c.detailsReady() || q == nil || !playerID.Valid() || occurrence.ID <= 0 || at.IsZero() ||
		occurrence.ActivityID != c.ActivityID {
		return nil, d.ErrInvalid
	}
	state, found, err := c.Store.ReadFlipGiftStateTx(ctx, q, occurrence.ID, playerID)
	if err != nil {
		return nil, err
	}
	if !found {
		state = d.NewState()
	}
	switch c.ActivityID {
	case d.ConsumeGiftActivityID:
		return d.ConsumeGiftDetails(state, modes.Day(at)), nil
	case d.ChargeGiftActivityID:
		recharged, err := c.chargeCount(ctx, q, playerID, occurrence, at)
		if err != nil {
			return nil, err
		}
		return d.ChargeGiftDetails(state, recharged), nil
	default:
		return nil, d.ErrInvalid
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

// Summon serves MID 2464 (activity 1121) or MID 2465 (activity 1122) through
// the shared mutation runtime. The reply is the receipt-frozen snapshot.
func (c *Child) Summon(ctx context.Context, actor identity.ActorContext, summonType, summonIndex int64, op operation.Context) (map[string]any, error) {
	if c == nil {
		return nil, appevents.ErrUnavailable
	}
	expected, known := d.SummonType(c.ActivityID)
	if !known || summonType != expected || summonIndex < 1 || summonIndex > maxSummonIndex(c.ActivityID) {
		return nil, fmt.Errorf("%w: summon request", d.ErrInvalid)
	}
	if !c.summonReady() {
		return nil, appevents.ErrUnavailable
	}
	parameters, err := json.Marshal(summonRequest{SummonType: summonType, SummonIndex: summonIndex})
	if err != nil {
		return nil, err
	}
	mutation := appevents.MutationRequest{ActivityID: c.ActivityID, Action: summonAction,
		Parameters: parameters, ResultSchema: summonSchema, PolicyVersion: d.PolicyID}
	raw, err := c.Mutations.Run(ctx, actor, op, mutation, func(cctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
		return c.summon(cctx, scope, summonIndex)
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

func (c *Child) summon(ctx context.Context, scope appevents.MutationScope, index int64) (json.RawMessage, error) {
	at := scope.TimedOperation.DecisionAt()
	if at.IsZero() || scope.Occurrence.State(at) != events.PhaseRunning {
		return nil, fmt.Errorf("%w: the activity is not running", appevents.ErrClaimRejected)
	}
	state, err := c.Store.LockFlipGiftStateTx(ctx, scope.Tx, scope.Occurrence.ID, scope.Actor.PlayerID, d.NewState(), at)
	if err != nil {
		return nil, err
	}
	operationContext := scope.TimedOperation.Operation()
	draw := func(label string, ordinal uint64) uint64 {
		derived := operationContext.Derive(label, ordinal)
		return binary.BigEndian.Uint64(derived[:8])
	}
	var result d.SummonResult
	switch c.ActivityID {
	case d.ConsumeGiftActivityID:
		result, err = d.ConsumeGift(state, modes.Day(at), index, draw)
	case d.ChargeGiftActivityID:
		recharged, chargeErr := c.chargeCount(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence, at)
		if chargeErr != nil {
			return nil, chargeErr
		}
		result, err = d.ChargeGift(state, recharged, index, draw)
	default:
		return nil, appevents.ErrUnavailable
	}
	if err != nil {
		return nil, ruleError(err)
	}
	cost := appi5.MaterialCost{}
	if result.Cost.Crystal > 0 {
		cost.Scalars = []appi5.ScalarMaterialCost{{ResourceKey: "crystal", Amount: result.Cost.Crystal}}
	}
	if result.Cost.Ticket > 0 {
		cost.Stacks = []appi5.StackMaterialCost{{ItemID: d.ConsumeTicketItemID, Amount: result.Cost.Ticket}}
	}
	businessKey := fmt.Sprintf("event:%d:%d:flipgift-summon:%s", scope.Occurrence.ID, int64(scope.Actor.PlayerID), scope.TimedOperation.Operation().ID.String())
	awards, err := c.Grant.SettlePurchaseTx(ctx, scope.Tx, scope.Actor, scope.GrantOperation, &scope.Occurrence, result.Awards, cost, scope.ContentRevision, businessKey, false)
	if err != nil {
		return nil, err
	}
	if err := c.Store.SaveFlipGiftStateTx(ctx, scope.Tx, scope.Occurrence.ID, scope.Actor.PlayerID, result.State, at); err != nil {
		return nil, err
	}
	reply := map[string]any{"awards": awards}
	if c.ActivityID == d.ConsumeGiftActivityID {
		curNum, record := d.RecordInfo(result.State.FlipCount, result.State.CatClaimed)
		reply["record_info"] = map[string]any{"cur_num": curNum, "record": record}
	}
	return json.Marshal(reply)
}

// ClaimRewardTx serves the MID 231 cat claim. The client sends no award_id, so
// only an absent award (or the zero value) is accepted.
func (c *Child) ClaimRewardTx(ctx context.Context, scope appevents.MutationScope, request appevents.RewardRequest) (appevents.ClaimResult, error) {
	if !c.mutationReady() {
		return appevents.ClaimResult{}, appevents.ErrUnavailable
	}
	if request.ActivityID != c.ActivityID || (request.HasAward && request.AwardID != 0) ||
		request.Choice != 0 || len(request.ChoiceIDs) > 0 {
		return appevents.ClaimResult{}, appevents.ErrClaimMalformed
	}
	at := scope.TimedOperation.DecisionAt()
	if at.IsZero() || !scope.Occurrence.Active(at) {
		return appevents.ClaimResult{}, fmt.Errorf("%w: the activity is not open for claims", appevents.ErrClaimRejected)
	}
	state, err := c.Store.LockFlipGiftStateTx(ctx, scope.Tx, scope.Occurrence.ID, scope.Actor.PlayerID, d.NewState(), at)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	next, lines, err := d.CatClaim(c.ActivityID, state)
	if err != nil {
		return appevents.ClaimResult{}, ruleError(err)
	}
	businessKey := fmt.Sprintf("event:%d:%d:flipgift-cat:%s", scope.Occurrence.ID, int64(scope.Actor.PlayerID), scope.TimedOperation.Operation().ID.String())
	awards, err := c.Grant.SettlePurchaseTx(ctx, scope.Tx, scope.Actor, scope.GrantOperation, &scope.Occurrence, lines, appi5.MaterialCost{}, scope.ContentRevision, businessKey, false)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	if err := c.Store.SaveFlipGiftStateTx(ctx, scope.Tx, scope.Occurrence.ID, scope.Actor.PlayerID, next, at); err != nil {
		return appevents.ClaimResult{}, err
	}
	return appevents.ClaimResult{Awards: awards}, nil
}

// AllowsNoAwardClaim routes the client's award-less MID 231 request to the cat
// claim.
func (c *Child) AllowsNoAwardClaim() bool { return true }

// SettleMinigameTx settles nothing: both draws grant at once and the only
// unclaimed reward is the manual 30-flip cat, which is not mailed.
func (c *Child) SettleMinigameTx(ctx context.Context, t tx.Tx, occurrence events.Occurrence, at time.Time) error {
	if c == nil || c.Store == nil || t == nil || occurrence.ID <= 0 || at.IsZero() || occurrence.ActivityID != c.ActivityID {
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
	return c.Store.PurgeFlipGiftSettledTx(ctx, t, c.ActivityID, settledBefore, limit)
}

// chargeCount sums the player's qualifying charge over the occurrence window,
// capped at the decision instant.
func (c *Child) chargeCount(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, at time.Time) (int64, error) {
	if c.Charges == nil {
		return 0, appevents.ErrUnavailable
	}
	to := at
	if occurrence.EndsAt != nil && occurrence.EndsAt.Before(to) {
		to = *occurrence.EndsAt
	}
	if !to.After(occurrence.StartsAt) {
		return 0, nil
	}
	return c.Charges.PlayerChargeTx(ctx, q, playerID, occurrence.StartsAt, to)
}

func maxSummonIndex(activityID int64) int64 {
	if activityID == d.ConsumeGiftActivityID {
		return 4
	}
	return 2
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
	_ appevents.ActivityDetailBuilder    = (*Child)(nil)
	_ appevents.TransactionalClaims      = (*Child)(nil)
	_ appevents.TransactionalDailyClaims = (*Child)(nil)
	_ appevents.MinigameChild            = (*Child)(nil)
	_ appevents.CatalogueReadiness       = (*Child)(nil)
)
