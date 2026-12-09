package sevenlogin

import (
	"context"
	"slices"
	"time"

	"gxb.local/backend/v2/internal/application/bootstrap"
	"gxb.local/backend/v2/internal/application/playerroot"
	"gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/sevenlogin"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/domain/modes"
	"gxb.local/backend/v2/internal/foundation/eventnewsevenlogin"
	"gxb.local/backend/v2/internal/foundation/eventsevenlogin"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// LoginReconciler advances events 1003 and 1200 once per distinct 05:00 GMT+8
// game day inside the MID 1 transaction (D1). ExtraActivityIDs are further
// events that key the same per-occurrence login-day state, such as 1054's kite
// login and 1167's seven login-day tasks. It writes only while a RUNNING
// occurrence exists on the player's own logical server; MID 229/234 reads never
// call it.
type LoginReconciler struct {
	Store            Store
	Events           Occurrences
	Players          playerroot.TxLocker
	ExtraActivityIDs []int64
}

var _ bootstrap.CharacterLoginReconciler = LoginReconciler{}

func (LoginReconciler) Name() string { return "i11a.event-1003.sevenlogin" }

func (r LoginReconciler) ReconcileCharacterLogin(ctx context.Context, transaction tx.Tx, actor identity.ActorContext, current operation.Context, at time.Time) error {
	if r.Store == nil || r.Events == nil || r.Players == nil || transaction == nil || !actor.PlayerID.Valid() ||
		!actor.LogicalServerID.Valid() || current.ID.IsZero() || current.StartedAt.IsZero() || at.IsZero() {
		return d.ErrInvalid
	}
	roots, err := r.Players.LockPlayerRootsTx(ctx, transaction, actor.LogicalServerID, []identity.PlayerID{actor.PlayerID})
	if err != nil {
		return err
	}
	if len(roots) != 1 || roots[0].PlayerID != actor.PlayerID || roots[0].LogicalServerID != actor.LogicalServerID {
		return d.ErrInvalid
	}
	// Two-pass lock ordering (EA-18): lock all active occurrence rows in
	// ascending activity_id order (rank 355) before locking any
	// event_sevenlogin_state row (rank 359).
	activityIDs := append([]int64{eventsevenlogin.ActivityID, eventnewsevenlogin.ActivityID}, r.ExtraActivityIDs...)
	slices.Sort(activityIDs)
	lockedOccurrences := make([]events.Occurrence, 0, len(activityIDs))
	for _, activityID := range activityIDs {
		occurrence, err := r.Events.ActiveOccurrenceTx(ctx, transaction, int64(actor.LogicalServerID), activityID, at)
		if err != nil {
			return err
		}
		if occurrence == nil {
			continue
		}
		locked, err := r.Events.LockOccurrenceSharedTx(ctx, transaction, occurrence.ID)
		if err != nil {
			return err
		}
		if locked == nil || locked.State(at.UTC()) != events.PhaseRunning {
			continue
		}
		lockedOccurrences = append(lockedOccurrences, *locked)
	}
	for _, locked := range lockedOccurrences {
		if err := r.advanceLocked(ctx, transaction, actor, at, locked); err != nil {
			return err
		}
	}
	return nil
}

// advanceLocked counts one distinct game day for one already-locked login occurrence.
func (r LoginReconciler) advanceLocked(ctx context.Context, transaction tx.Tx, actor identity.ActorContext, at time.Time, locked events.Occurrence) error {
	gameDay := modes.Day(at.UTC())
	state, found, err := r.Store.ReadSevenLoginStateTx(ctx, transaction, actor.PlayerID, locked.ID)
	if err != nil {
		return err
	}
	if !found {
		initial, err := d.Initial(gameDay)
		if err != nil {
			return err
		}
		_, err = r.Store.LockSevenLoginStateTx(ctx, transaction, actor.PlayerID, locked.ID, initial, at)
		return err
	}
	lockedState, err := r.Store.LockSevenLoginStateTx(ctx, transaction, actor.PlayerID, locked.ID, state, at)
	if err != nil {
		return err
	}
	next, changed, err := d.Advance(lockedState, gameDay)
	if err != nil || !changed {
		return err
	}
	return r.Store.SaveSevenLoginStateTx(ctx, transaction, actor.PlayerID, locked.ID, next, at)
}
