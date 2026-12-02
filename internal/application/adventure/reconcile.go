package adventure

import (
	"context"
	"errors"
	"fmt"

	cb "gxb.local/backend/v2/internal/application/combat"
	gen "gxb.local/backend/v2/internal/application/generation"
	d "gxb.local/backend/v2/internal/domain/adventure"
	cd "gxb.local/backend/v2/internal/domain/combat"
	"gxb.local/backend/v2/internal/domain/identity"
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
	scanned, settled, err := s.completeRoomAttempts(c, timed.Operation(), max(limit-out.Scanned, 0))
	out.Scanned += scanned
	out.Settled += settled
	return out, err
}

// completeRoomAttempts resolves and settles the due co-op client battle
// attempts outside room membership (A-270): a closed room has no request path
// left, so the reconciler owns the terminal SERVER fallback and the frozen
// roster's settlement and mail.
func (s Mode) completeRoomAttempts(c context.Context, op operation.Context, limit int) (scanned, settled int, err error) {
	if limit < 1 {
		return 0, 0, nil
	}
	now, err := s.Timed.Binder.Time.Now(c)
	if err != nil {
		return 0, 0, err
	}
	attempts, err := s.Combat.PendingRoomAttempts(c, s.Fresh, "ADVENTURE_ILLUSION", now, min(limit, cb.MaxPendingRoomAttempts))
	if err != nil {
		return 0, 0, err
	}
	for _, attempt := range attempts {
		scanned++
		if err = s.completeRoomAttempt(c, op, attempt); err != nil {
			if errors.Is(err, cd.ErrNotReady) || errors.Is(err, cd.ErrResolverRetryable) {
				continue
			}
			return scanned, settled, err
		}
		settled++
	}
	return scanned, settled, nil
}

func (s Mode) completeRoomAttempt(c context.Context, op operation.Context, attempt cd.Attempt) error {
	roomID, err := coopRoomIDOf(attempt.Locator)
	if err != nil {
		return err
	}
	if _, err = s.Combat.Resolve(c, op, attempt.ID); err != nil {
		return err
	}
	room, found, err := s.RoomStore.ReadRoomTx(c, s.Fresh, roomID)
	if err != nil || !found {
		return err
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

// coopRoomIDOf reads the room id a co-op locator froze.
func coopRoomIDOf(locator cd.Locator) (int64, error) {
	var roomID int64
	if _, err := fmt.Sscanf(locator.DomainLocator, "room:%d", &roomID); err != nil || roomID <= 0 {
		return 0, cd.ErrInvalid
	}
	return roomID, nil
}
