package adventure

import (
	"context"

	cb "gxb.local/backend/v2/internal/application/combat"
	gen "gxb.local/backend/v2/internal/application/generation"
	d "gxb.local/backend/v2/internal/domain/adventure"
	cd "gxb.local/backend/v2/internal/domain/combat"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/domain/sharedroom"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// Reconciler purges finished occurrences and expired co-op reports in bounded
// batches. It never advances an occurrence; a read only repairs delivery.
type Reconciler struct{ Service Mode }

func (Reconciler) Name() string { return "adventure" }

func (r Reconciler) Reconcile(c context.Context, timed gen.TimedOperation, limit int) (gen.ReconcileResult, error) {
	out := gen.ReconcileResult{Provider: r.Name()}
	s := r.Service
	if !s.ready() || limit < 1 || limit > gen.MaxReconcileBatch {
		return out, d.ErrUnavailable
	}
	var purged int64
	_, _, err := s.Timed.Run(c, timed.Operation(), profile(), tx.Options{Isolation: tx.Serializable}, retry(), nil, func(c context.Context, sc gen.TimedScope) error {
		at := sc.Operation.DecisionAt()
		var err error
		purged, err = s.Store.PurgeOccurrencesTx(c, sc.Tx, at.Add(-occurrenceRetention), int64(limit))
		if err != nil || purged >= int64(limit) {
			return err
		}
		reports, err := s.Store.PurgeExpiredReportsTx(c, sc.Tx, at, s.RetentionDays, int64(limit)-purged)
		purged += reports
		return err
	})
	if err != nil {
		return out, err
	}
	out.Scanned, out.Settled = int(purged), int(purged)
	scanned, settled, skipped, err := s.completeRoomAttempts(c, timed.Operation(), max(limit-out.Scanned, 0))
	out.Scanned += scanned
	out.Settled += settled
	out.Noops += skipped
	return out, err
}

// completeRoomAttempts resolves and settles the due co-op client battle
// attempts outside room membership (A-270): a closed room has no request path
// left, so the reconciler owns the terminal SERVER fallback and the frozen
// roster's settlement and mail.
func (s Mode) completeRoomAttempts(c context.Context, op operation.Context, limit int) (scanned, settled, skipped int, err error) {
	if limit < 1 {
		return 0, 0, 0, nil
	}
	now, err := s.Timed.Binder.Time.Now(c)
	if err != nil {
		return 0, 0, 0, err
	}
	return s.Combat.CompleteRoomAttempts(c, "ADVENTURE_ILLUSION", now, limit, func(attempt cd.Attempt) error {
		return s.completeRoomAttempt(c, op, attempt)
	})
}

func (s Mode) completeRoomAttempt(c context.Context, op operation.Context, attempt cd.Attempt) error {
	server, roomID, err := cb.RoomRef(attempt.Locator)
	if err != nil {
		return err
	}
	if _, err = s.Combat.Resolve(c, op, attempt.ID); err != nil {
		return err
	}
	room, found, err := s.RoomStore.ReadRoomTx(c, s.Fresh, roomID)
	if err != nil {
		return err
	}
	if !found {
		return s.settleDetachedCoopAttempt(c, op, attempt, server, roomID)
	}
	actor := identity.ActorContext{PlayerID: identity.PlayerID(attempt.ActorPlayer), LogicalServerID: room.LogicalServerID}
	_, _, err = s.Timed.Run(c, op, profile(), tx.Options{Isolation: tx.Serializable}, retry(), nil, func(c context.Context, sc gen.TimedScope) error {
		locked, found, err := s.RoomStore.LockRoomTx(c, sc.Tx, roomID)
		if err != nil || !found {
			return err
		}
		members, err := s.Combat.AttemptMembersTx(c, sc.Tx, attempt.ID)
		if err != nil {
			return err
		}
		if s.Rooms.Players != nil {
			if _, err = s.Rooms.Players.LockPlayerRootsTx(c, sc.Tx, locked.LogicalServerID, members); err != nil {
				return err
			}
		}
		_, err = s.settleCoopAttempt(c, sc, &locked, attempt.ID, actor, sc.Operation.DecisionAt(), nil)
		return err
	})
	return err
}

// settleDetachedCoopAttempt finishes a due attempt whose room row was purged.
// The frozen locator and roster are enough: the room contributes only its id
// and server, and the TerminalTx receipt keeps each member's fan-out once.
func (s Mode) settleDetachedCoopAttempt(c context.Context, op operation.Context, attempt cd.Attempt, server identity.LogicalServerID, roomID int64) error {
	room := sharedroom.Room{ID: roomID, LogicalServerID: server}
	actor := identity.ActorContext{PlayerID: identity.PlayerID(attempt.ActorPlayer), LogicalServerID: server}
	_, _, err := s.Timed.Run(c, op, profile(), tx.Options{Isolation: tx.Serializable}, retry(), nil, func(c context.Context, sc gen.TimedScope) error {
		members, err := s.Combat.AttemptMembersTx(c, sc.Tx, attempt.ID)
		if err != nil {
			return err
		}
		if s.Rooms.Players != nil {
			if _, err = s.Rooms.Players.LockPlayerRootsTx(c, sc.Tx, server, members); err != nil {
				return err
			}
		}
		_, err = s.settleCoopAttempt(c, sc, &room, attempt.ID, actor, sc.Operation.DecisionAt(), nil)
		return err
	})
	return err
}
