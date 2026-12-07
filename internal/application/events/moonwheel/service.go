// Package moonwheel applies event 1090 Lucky Wheel-Moon
// (I11A_EVENTS_WAVE_E6_V1 section 1.1). It owns MID 229 details, the MID 1554
// summon and the MID 231 Moon Essence shop, all through the shared
// MutationRunner, ChoiceGrant/MaterialSettler and CatalogueReadiness seams.
package moonwheel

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
	"gxb.local/backend/v2/internal/domain/economy"
	"gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/moonwheel"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/eventmoonwheel"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

const (
	// SummonType is the only summon_type the client sends for this wheel.
	SummonType   int64 = 23
	summonAction       = "summon"
	summonSchema       = "gxb.events.moonwheel.summon.v1"
)

// Store is the event 1090 state port.
type Store interface {
	ReadMoonWheelStateTx(context.Context, tx.Queryer, int64, identity.PlayerID) (d.State, bool, error)
	LockMoonWheelStateTx(context.Context, tx.Tx, int64, identity.PlayerID, d.State, time.Time) (d.State, error)
	SaveMoonWheelStateTx(context.Context, tx.Tx, int64, identity.PlayerID, d.State, time.Time) error
	PurgeMoonWheelSettledTx(context.Context, tx.Tx, time.Time, int) (int64, error)
}

// Content reads the pinned immutable catalogue.
type Content interface {
	EventMoonWheelCatalogTx(context.Context, tx.Queryer, string) (eventmoonwheel.Catalog, error)
}

// Privileges is the existing Commerce VIP reader.
type Privileges interface {
	SnapshotTx(context.Context, tx.Queryer, identity.PlayerID, time.Time) (appi5.PrivilegeSnapshot, error)
}

// Stacks reads the player's Moon Essence stack.
type Stacks interface {
	ReadStackTx(context.Context, tx.Queryer, identity.PlayerID, int64) (economy.StackState, bool, error)
}

// SummonRequest is the parsed MID 1554 request.
type SummonRequest struct {
	SummonType  int64 `json:"summon_type"`
	SummonIndex int64 `json:"summon_index"`
}

// Child is event 1090's module: details, MID 1554 summon, MID 231 shop and the
// settlement/purge arm. Mutations is a pointer so composition can attach the
// shared runner after the module list exists.
type Child struct {
	Store      Store
	Content    Content
	Privileges Privileges
	Stacks     Stacks
	Charges    appevents.ChargeReads
	Grant      appevents.ChoiceGrant
	Mutations  *appevents.MutationRunner
}

func (c *Child) detailsReady() bool {
	return c != nil && c.Store != nil && c.Stacks != nil && c.Charges != nil
}

func (c *Child) mutationReady() bool {
	return c != nil && c.Store != nil && c.Content != nil && c.Privileges != nil && c.Stacks != nil &&
		c.Charges != nil && c.Grant.Grants != nil && c.Grant.Exchange != nil
}

func (c *Child) summonReady() bool {
	return c.mutationReady() && c.Mutations != nil
}

func (c *Child) loadCatalog(ctx context.Context, q tx.Queryer, revision string) (eventmoonwheel.Catalog, error) {
	if c.Content == nil {
		return eventmoonwheel.Catalog{}, appevents.ErrUnavailable
	}
	catalog, err := c.Content.EventMoonWheelCatalogTx(ctx, q, revision)
	if err != nil {
		return eventmoonwheel.Catalog{}, err
	}
	if err := catalog.Validate(); err != nil {
		return eventmoonwheel.Catalog{}, err
	}
	return catalog, nil
}

// CheckCatalogueTx is the module's pinned-catalogue readiness gate.
func (c *Child) CheckCatalogueTx(ctx context.Context, q tx.Queryer, activityID int64, revision string) error {
	if c == nil || c.Content == nil || activityID != eventmoonwheel.ActivityID {
		return appevents.ErrCatalogueMissing
	}
	catalog, err := c.Content.EventMoonWheelCatalogTx(ctx, q, revision)
	if err != nil {
		if errors.Is(err, eventmoonwheel.ErrUnavailable) {
			return appevents.ErrCatalogueMissing
		}
		return err
	}
	if err := catalog.Validate(); err != nil {
		return appevents.ErrCatalogueMissing
	}
	return nil
}

// DetailsTx builds the MID 229 projection without writing a state row.
func (c *Child) DetailsTx(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, at time.Time) (map[string]any, error) {
	return c.detailsTx(ctx, q, playerID, occurrence, at, eventmoonwheel.DefaultDays)
}

func (c *Child) detailsTx(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, at time.Time, durationDays int64) (map[string]any, error) {
	if !c.detailsReady() || q == nil || !playerID.Valid() || occurrence.ID <= 0 || at.IsZero() ||
		occurrence.ActivityID != eventmoonwheel.ActivityID {
		return nil, d.ErrInvalid
	}
	state, found, err := c.Store.ReadMoonWheelStateTx(ctx, q, occurrence.ID, playerID)
	if err != nil {
		return nil, err
	}
	if !found {
		state = d.NewState()
	}
	luckyStar, err := c.essence(ctx, q, playerID)
	if err != nil {
		return nil, err
	}
	recharged, err := c.rechargedDiamonds(ctx, q, playerID, occurrence, at)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"free_summon_times": d.FreeSummonTimes(occurrence.StartsAt, at, durationDays, recharged, state.SummonTimes),
		"normal":            state.NormalLuck,
		"super":             state.SuperCount,
		"summon_times":      state.SummonTimes,
		"lucky_star":        luckyStar,
		"is_awards":         "",
		"exchange_times":    d.ExchangeTimes(state),
	}, nil
}

// ExactDetailsTx pins the details projection to the occurrence's exact
// definition revision; the list path calls it instead of DetailsTx for a
// transactional module.
func (c *Child) ExactDetailsTx(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, definition appevents.DefinitionRecord, at time.Time) (map[string]any, error) {
	if definition.ContentRevision == "" {
		return nil, appevents.ErrCatalogueMissing
	}
	if err := c.CheckCatalogueTx(ctx, q, occurrence.ActivityID, definition.ContentRevision); err != nil {
		return nil, err
	}
	return c.detailsTx(ctx, q, playerID, occurrence, at, definition.Body.DefaultDays)
}

// ClaimRewardTx serves the MID 231 Moon Essence shop.
func (c *Child) ClaimRewardTx(ctx context.Context, scope appevents.MutationScope, request appevents.RewardRequest) (appevents.ClaimResult, error) {
	if !c.mutationReady() {
		return appevents.ClaimResult{}, appevents.ErrUnavailable
	}
	if request.ActivityID != eventmoonwheel.ActivityID || !request.HasAward ||
		request.AwardID < 1 || request.AwardID > eventmoonwheel.ShopRows {
		return appevents.ClaimResult{}, appevents.ErrClaimMalformed
	}
	if len(request.ChoiceIDs) > 0 {
		return appevents.ClaimResult{}, appevents.ErrClaimMalformed
	}
	at := scope.TimedOperation.DecisionAt()
	if at.IsZero() || scope.Occurrence.State(at) != events.PhaseRunning {
		return appevents.ClaimResult{}, fmt.Errorf("%w: the activity is not running", appevents.ErrClaimRejected)
	}
	catalog, err := c.loadCatalog(ctx, scope.Tx, scope.ContentRevision)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	state, err := c.Store.LockMoonWheelStateTx(ctx, scope.Tx, scope.Occurrence.ID, scope.Actor.PlayerID, d.NewState(), at)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	privileges, err := c.Privileges.SnapshotTx(ctx, scope.Tx, scope.Actor.PlayerID, at)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	essence, err := c.essence(ctx, scope.Tx, scope.Actor.PlayerID)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	exchange, err := d.Exchange(catalog, state, request.AwardID, privileges.VIPLevel, essence)
	if err != nil {
		return appevents.ClaimResult{}, shopError(err)
	}
	lines := []events.RewardLine{{Kind: events.RewardKindItem, ItemID: exchange.Award.ItemID, Amount: exchange.Award.ItemNum}}
	cost := appi5.MaterialCost{Stacks: []appi5.StackMaterialCost{{ItemID: eventmoonwheel.EssenceItemID, Amount: exchange.Cost}}}
	businessKey := fmt.Sprintf("event:%d:%d:moonwheel-shop:%d:%s", scope.Occurrence.ID, int64(scope.Actor.PlayerID), request.AwardID, scope.TimedOperation.Operation().ID.String())
	awards, err := c.Grant.SettlePurchaseTx(ctx, scope.Tx, scope.Actor, scope.GrantOperation, &scope.Occurrence, lines, cost, scope.ContentRevision, businessKey, false)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	if err := c.Store.SaveMoonWheelStateTx(ctx, scope.Tx, scope.Occurrence.ID, scope.Actor.PlayerID, exchange.State, at); err != nil {
		return appevents.ClaimResult{}, err
	}
	after, err := c.essence(ctx, scope.Tx, scope.Actor.PlayerID)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	return appevents.ClaimResult{Awards: awards, LuckyStar: &after}, nil
}

// Summon serves MID 1554 (SQUARE_TURNTABLE_RAFFLE) through the shared
// mutation runtime. The reply is the receipt-frozen application snapshot.
func (c *Child) Summon(ctx context.Context, actor identity.ActorContext, request SummonRequest, op operation.Context) (map[string]any, error) {
	if !c.summonReady() {
		return nil, appevents.ErrUnavailable
	}
	if request.SummonType != SummonType || request.SummonIndex < 2 || request.SummonIndex > eventmoonwheel.SummonModes {
		return nil, fmt.Errorf("%w: summon request", d.ErrInvalid)
	}
	parameters, err := json.Marshal(request)
	if err != nil {
		return nil, err
	}
	mutation := appevents.MutationRequest{ActivityID: eventmoonwheel.ActivityID, Action: summonAction,
		Parameters: parameters, ResultSchema: summonSchema, PolicyVersion: eventmoonwheel.PolicyID}
	raw, err := c.Mutations.Run(ctx, actor, op, mutation, func(cctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
		return c.summon(cctx, scope, request)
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

func (c *Child) summon(ctx context.Context, scope appevents.MutationScope, request SummonRequest) (json.RawMessage, error) {
	at := scope.TimedOperation.DecisionAt()
	if at.IsZero() || scope.Occurrence.State(at) != events.PhaseRunning {
		return nil, fmt.Errorf("%w: the activity is not running", appevents.ErrClaimRejected)
	}
	catalog, err := c.loadCatalog(ctx, scope.Tx, scope.ContentRevision)
	if err != nil {
		return nil, err
	}
	state, err := c.Store.LockMoonWheelStateTx(ctx, scope.Tx, scope.Occurrence.ID, scope.Actor.PlayerID, d.NewState(), at)
	if err != nil {
		return nil, err
	}
	recharged, err := c.rechargedDiamonds(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence, at)
	if err != nil {
		return nil, err
	}
	operationContext := scope.TimedOperation.Operation()
	draw := func(label string, ordinal uint64) uint64 {
		derived := operationContext.Derive(label, ordinal)
		return binary.BigEndian.Uint64(derived[:8])
	}
	durationDays := scope.Definition.Body.DefaultDays
	result, err := d.Summon(catalog, state, request.SummonIndex, scope.Occurrence.StartsAt, at, durationDays, recharged, draw)
	if err != nil {
		return nil, shopError(err)
	}
	lines := make([]events.RewardLine, 0, len(result.Awards))
	for _, award := range result.Awards {
		lines = append(lines, events.RewardLine{Kind: events.RewardKindItem, ItemID: award.ItemID, Amount: award.ItemNum})
	}
	businessKey := fmt.Sprintf("event:%d:%d:moonwheel-summon:%s", scope.Occurrence.ID, int64(scope.Actor.PlayerID), operationContext.ID.String())
	awards, err := c.Grant.SettlePurchaseTx(ctx, scope.Tx, scope.Actor, scope.GrantOperation, &scope.Occurrence, lines, appi5.MaterialCost{}, scope.ContentRevision, businessKey, false)
	if err != nil {
		return nil, err
	}
	if err := c.Store.SaveMoonWheelStateTx(ctx, scope.Tx, scope.Occurrence.ID, scope.Actor.PlayerID, result.State, at); err != nil {
		return nil, err
	}
	luckyStar, err := c.essence(ctx, scope.Tx, scope.Actor.PlayerID)
	if err != nil {
		return nil, err
	}
	return json.Marshal(map[string]any{
		"awards":            awards,
		"free_summon_times": d.FreeSummonTimes(scope.Occurrence.StartsAt, at, durationDays, recharged, result.State.SummonTimes),
		"normal":            result.State.NormalLuck,
		"super":             result.State.SuperCount,
		"summon_times":      result.State.SummonTimes,
		"lucky_star":        luckyStar,
	})
}

func (c *Child) essence(ctx context.Context, q tx.Queryer, playerID identity.PlayerID) (int64, error) {
	stack, found, err := c.Stacks.ReadStackTx(ctx, q, playerID, eventmoonwheel.EssenceItemID)
	if err != nil {
		return 0, err
	}
	if !found {
		return 0, nil
	}
	return stack.Quantity, nil
}

// rechargedDiamonds is the player's paid qualifying diamonds inside the capped
// occurrence window.
func (c *Child) rechargedDiamonds(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, at time.Time) (int64, error) {
	to := at
	if occurrence.EndsAt != nil && occurrence.EndsAt.Before(to) {
		to = *occurrence.EndsAt
	}
	if !to.After(occurrence.StartsAt) {
		return 0, nil
	}
	return c.Charges.PlayerChargeTx(ctx, q, playerID, occurrence.StartsAt, to)
}

func shopError(err error) error {
	switch {
	case errors.Is(err, eventmoonwheel.ErrUnavailable):
		return appevents.ErrUnavailable
	case errors.Is(err, d.ErrInvalid):
		return appevents.ErrClaimMalformed
	case errors.Is(err, d.ErrInsufficient):
		return economy.InsufficientBalance("item:" + strconv.FormatInt(eventmoonwheel.EssenceItemID, 10))
	case errors.Is(err, d.ErrRefused):
		return fmt.Errorf("%w: %v", appevents.ErrClaimRejected, err)
	default:
		return err
	}
}

// SettleMinigameTx settles nothing: every draw and exchange grants at once and
// no unclaimed reward remains.
func (c *Child) SettleMinigameTx(ctx context.Context, t tx.Tx, occurrence events.Occurrence, at time.Time) error {
	if c == nil || c.Store == nil || t == nil || occurrence.ID <= 0 || at.IsZero() || occurrence.ActivityID != eventmoonwheel.ActivityID {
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
	return c.Store.PurgeMoonWheelSettledTx(ctx, t, settledBefore, limit)
}

var (
	_ appevents.ActivityDetailBuilder = (*Child)(nil)
	_ appevents.TransactionalClaims   = (*Child)(nil)
	_ appevents.MinigameChild         = (*Child)(nil)
	_ appevents.CatalogueReadiness    = (*Child)(nil)
)
