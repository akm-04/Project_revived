// Package cardmatch applies event 1161 Lucky Card Match: MID 229/234 details,
// the dedicated MIDs 2580 CARD_MATCH_NEW_TURN and 2581 CARD_MATCH_FLIP, the
// MID 231 score shop and the settlement/purge arm. Every mutation runs through
// the shared MutationRunner and ChoiceGrant seams.
package cardmatch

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
	d "gxb.local/backend/v2/internal/domain/events/cardmatch"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

const (
	flipAction    = "flip"
	flipSchema    = "gxb.events.cardmatch.flip.v1"
	newTurnAction = "new_turn"
	newTurnSchema = "gxb.events.cardmatch.new_turn.v1"
)

// Store is the event 1161 state port.
type Store interface {
	ReadCardMatchStateTx(context.Context, tx.Queryer, int64, identity.PlayerID) (d.State, bool, error)
	LockCardMatchStateTx(context.Context, tx.Tx, int64, identity.PlayerID, d.State, time.Time) (d.State, error)
	SaveCardMatchStateTx(context.Context, tx.Tx, int64, identity.PlayerID, d.State, time.Time) error
	PurgeCardMatchSettledTx(context.Context, tx.Tx, time.Time, int) (int64, error)
}

// Costs is the canonical crystal debit for a flip or reset that has no reward
// to settle with it.
type Costs interface {
	DebitMaterialCostTx(context.Context, tx.Tx, identity.PlayerID, appi5.MaterialCost, operation.Context) (appi5.MaterialDebitResult, error)
}

// FlipRequest is the parsed MID 2581 request.
type FlipRequest struct {
	Pos int64 `json:"pos"`
}

// Child is event 1161's module. Mutations is a pointer so composition can
// attach the shared runner after the module list exists.
type Child struct {
	Store     Store
	Costs     Costs
	Grant     appevents.ChoiceGrant
	Mutations *appevents.MutationRunner
}

func (c *Child) detailsReady() bool {
	return c != nil && c.Store != nil
}

func (c *Child) mutationReady() bool {
	return c.detailsReady() && c.Grant.Grants != nil && c.Costs != nil
}

func (c *Child) claimReady() bool {
	return c.mutationReady() && c.Mutations != nil
}

// CheckCatalogueTx is the pinned-catalogue gate: the card and shop tables are
// compiled, so a deploy-pinned revision is the whole requirement.
func (c *Child) CheckCatalogueTx(_ context.Context, q tx.Queryer, activityID int64, revision string) error {
	if c == nil || q == nil || activityID != d.ActivityID || revision == "" {
		return appevents.ErrCatalogueMissing
	}
	return nil
}

// DetailsTx builds the MID 229/234 object from indexed reads only. A player
// who has not flipped yet sees an empty board and an all-zero record.
func (c *Child) DetailsTx(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, at time.Time) (map[string]any, error) {
	if !c.detailsReady() || q == nil || !playerID.Valid() || occurrence.ID <= 0 || at.IsZero() ||
		occurrence.ActivityID != d.ActivityID {
		return nil, d.ErrInvalid
	}
	state, found, err := c.Store.ReadCardMatchStateTx(ctx, q, occurrence.ID, playerID)
	if err != nil {
		return nil, err
	}
	if !found {
		state = d.NewState()
	}
	return state.Object(), nil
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

// Flip serves MID 2581 CARD_MATCH_FLIP. The reply is the receipt-frozen
// snapshot and always carries get_card and base_info (Activity1161.lua:216-238).
func (c *Child) Flip(ctx context.Context, actor identity.ActorContext, request FlipRequest, op operation.Context) (map[string]any, error) {
	if request.Pos < 1 || request.Pos > d.BoardSlots {
		return nil, appevents.ErrClaimMalformed
	}
	if !c.claimReady() {
		return nil, appevents.ErrUnavailable
	}
	parameters, err := json.Marshal(request)
	if err != nil {
		return nil, err
	}
	mutation := appevents.MutationRequest{ActivityID: d.ActivityID, Action: flipAction,
		Parameters: parameters, ResultSchema: flipSchema, PolicyVersion: d.PolicyID}
	raw, err := c.Mutations.Run(ctx, actor, op, mutation, func(cctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
		return c.flip(cctx, scope, request)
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

func (c *Child) flip(ctx context.Context, scope appevents.MutationScope, request FlipRequest) (json.RawMessage, error) {
	at := scope.TimedOperation.DecisionAt()
	if at.IsZero() || scope.Occurrence.State(at) != events.PhaseRunning {
		return nil, fmt.Errorf("%w: the activity is not running", appevents.ErrClaimRejected)
	}
	state, err := c.Store.LockCardMatchStateTx(ctx, scope.Tx, scope.Occurrence.ID, scope.Actor.PlayerID, d.NewState(), at)
	if err != nil {
		return nil, err
	}
	result, err := d.Flip(state, request.Pos, drawFrom(scope.TimedOperation.Operation()))
	if err != nil {
		return nil, ruleError(err)
	}
	businessKey := fmt.Sprintf("event:%d:%d:cardmatch-flip:%s", scope.Occurrence.ID, int64(scope.Actor.PlayerID), scope.TimedOperation.Operation().ID.String())
	awards, err := c.settle(ctx, scope, result.Awards, result.Cost, businessKey)
	if err != nil {
		return nil, err
	}
	if err := c.Store.SaveCardMatchStateTx(ctx, scope.Tx, scope.Occurrence.ID, scope.Actor.PlayerID, result.State, at); err != nil {
		return nil, err
	}
	reply := map[string]any{"get_card": result.GetCard, "base_info": result.State.Object()}
	if len(awards) > 0 {
		reply["awards"] = awards
	}
	return json.Marshal(reply)
}

// NewTurn serves MID 2580 CARD_MATCH_NEW_TURN: a fresh board, charging the
// reset cost only when a card is still open (Activity1161.lua:275-300).
func (c *Child) NewTurn(ctx context.Context, actor identity.ActorContext, op operation.Context) (map[string]any, error) {
	if !c.claimReady() {
		return nil, appevents.ErrUnavailable
	}
	mutation := appevents.MutationRequest{ActivityID: d.ActivityID, Action: newTurnAction,
		Parameters: json.RawMessage(`{}`), ResultSchema: newTurnSchema, PolicyVersion: d.PolicyID}
	raw, err := c.Mutations.Run(ctx, actor, op, mutation, func(cctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
		return c.newTurn(cctx, scope)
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

func (c *Child) newTurn(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
	at := scope.TimedOperation.DecisionAt()
	if at.IsZero() || scope.Occurrence.State(at) != events.PhaseRunning {
		return nil, fmt.Errorf("%w: the activity is not running", appevents.ErrClaimRejected)
	}
	state, err := c.Store.LockCardMatchStateTx(ctx, scope.Tx, scope.Occurrence.ID, scope.Actor.PlayerID, d.NewState(), at)
	if err != nil {
		return nil, err
	}
	next, cost, err := d.Reset(state, drawFrom(scope.TimedOperation.Operation()))
	if err != nil {
		return nil, ruleError(err)
	}
	businessKey := fmt.Sprintf("event:%d:%d:cardmatch-turn:%s", scope.Occurrence.ID, int64(scope.Actor.PlayerID), scope.TimedOperation.Operation().ID.String())
	if err := c.debit(ctx, scope, cost, businessKey); err != nil {
		return nil, err
	}
	if err := c.Store.SaveCardMatchStateTx(ctx, scope.Tx, scope.Occurrence.ID, scope.Actor.PlayerID, next, at); err != nil {
		return nil, err
	}
	object := next.Object()
	return json.Marshal(map[string]any{"cards": object["cards"], "nums": object["nums"], "record": object["record"]})
}

// ClaimRewardTx serves the MID 231 score shop. The client reads awards and the
// refreshed scores (ActivityCardMatchShopWindow.lua:142-152).
func (c *Child) ClaimRewardTx(ctx context.Context, scope appevents.MutationScope, request appevents.RewardRequest) (appevents.ClaimResult, error) {
	if !c.mutationReady() {
		return appevents.ClaimResult{}, appevents.ErrUnavailable
	}
	if request.ActivityID != d.ActivityID || !request.HasAward || request.AwardID < 1 || request.AwardID > d.ShopRows ||
		request.Choice != 0 || len(request.ChoiceIDs) > 0 {
		return appevents.ClaimResult{}, appevents.ErrClaimMalformed
	}
	at := scope.TimedOperation.DecisionAt()
	if at.IsZero() || !scope.Occurrence.Active(at) {
		return appevents.ClaimResult{}, fmt.Errorf("%w: the activity is not open for claims", appevents.ErrClaimRejected)
	}
	state, err := c.Store.LockCardMatchStateTx(ctx, scope.Tx, scope.Occurrence.ID, scope.Actor.PlayerID, d.NewState(), at)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	result, err := d.Buy(state, request.AwardID)
	if err != nil {
		return appevents.ClaimResult{}, ruleError(err)
	}
	businessKey := fmt.Sprintf("event:%d:%d:cardmatch-shop:%d:%s", scope.Occurrence.ID, int64(scope.Actor.PlayerID), request.AwardID, scope.TimedOperation.Operation().ID.String())
	awards, err := c.Grant.SettlePurchaseTx(ctx, scope.Tx, scope.Actor, scope.GrantOperation, &scope.Occurrence, result.Awards, appi5.MaterialCost{}, scope.ContentRevision, businessKey, false)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	if err := c.Store.SaveCardMatchStateTx(ctx, scope.Tx, scope.Occurrence.ID, scope.Actor.PlayerID, result.State, at); err != nil {
		return appevents.ClaimResult{}, err
	}
	return appevents.ClaimResult{Awards: awards, Counters: map[string]int64{"scores": result.State.Scores}}, nil
}

// settle prices one flip: a matching flip goes through the shared purchase
// settler so its crystal cost and its item land atomically; a miss with a cost
// has no reward to pair with, so it debits alone.
func (c *Child) settle(ctx context.Context, scope appevents.MutationScope, lines []events.RewardLine, cost int64, businessKey string) ([]map[string]any, error) {
	if len(lines) > 0 {
		return c.Grant.SettlePurchaseTx(ctx, scope.Tx, scope.Actor, scope.GrantOperation, &scope.Occurrence, lines, materialCost(cost), scope.ContentRevision, businessKey, false)
	}
	if err := c.debit(ctx, scope, cost, businessKey); err != nil {
		return nil, err
	}
	return nil, nil
}

func (c *Child) debit(ctx context.Context, scope appevents.MutationScope, cost int64, _ string) error {
	if cost <= 0 {
		return nil
	}
	_, err := c.Costs.DebitMaterialCostTx(ctx, scope.Tx, scope.Actor.PlayerID, materialCost(cost), scope.GrantOperation)
	return err
}

func materialCost(cost int64) appi5.MaterialCost {
	if cost <= 0 {
		return appi5.MaterialCost{}
	}
	return appi5.MaterialCost{Scalars: []appi5.ScalarMaterialCost{{ResourceKey: "crystal", Amount: cost}}}
}

// SettleMinigameTx settles nothing: each flip and purchase grants at once.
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
	return c.Store.PurgeCardMatchSettledTx(ctx, t, settledBefore, limit)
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
