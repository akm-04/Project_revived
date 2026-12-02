package occult

import (
	"context"
	"errors"
	"fmt"
	"time"

	cb "gxb.local/backend/v2/internal/application/combat"
	gen "gxb.local/backend/v2/internal/application/generation"
	"gxb.local/backend/v2/internal/application/playerroot"
	cd "gxb.local/backend/v2/internal/domain/combat"
	"gxb.local/backend/v2/internal/domain/identity"
	d "gxb.local/backend/v2/internal/domain/occult"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// Reconciler purges the report rows past their retention window in bounded
// batches; every other write belongs to a command.
type Reconciler struct{ Service Mode }

func (Reconciler) Name() string { return "occult" }

func (r Reconciler) Reconcile(c context.Context, timed gen.TimedOperation, limit int) (gen.ReconcileResult, error) {
	out := gen.ReconcileResult{Provider: r.Name()}
	s := r.Service
	if !s.ready() || limit < 1 || limit > gen.MaxReconcileBatch {
		return out, d.ErrUnavailable
	}
	var purged int64
	_, _, err := s.Timed.Run(c, timed.Operation(), profile(), tx.Options{Isolation: tx.Serializable}, retry(), nil, func(c context.Context, sc gen.TimedScope) error {
		var err error
		purged, err = s.Store.PurgeExpiredReportsTx(c, sc.Tx, sc.Operation.DecisionAt(), s.RetentionDays, int64(limit))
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

// completeRoomAttempts resolves and settles the due team-fight client battle
// attempts outside room membership (A-270): the start player's departure
// leaves no request path, so the reconciler owns the terminal SERVER fallback
// and the frozen roster's settlement.
func (s Mode) completeRoomAttempts(c context.Context, op operation.Context, limit int) (scanned, settled int, err error) {
	if limit < 1 {
		return 0, 0, nil
	}
	now, err := s.Timed.Binder.Time.Now(c)
	if err != nil {
		return 0, 0, err
	}
	attempts, err := s.Combat.PendingRoomAttempts(c, s.Fresh, "OCCULT", now, min(limit, cb.MaxPendingRoomAttempts))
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
	roomID, err := occultRoomIDOf(attempt.Locator)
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
	op, err = s.pin(c, op)
	if err != nil {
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
		if _, err = s.Players.LockPlayerRootsTx(c, sc.Tx, locked.LogicalServerID, members); err != nil {
			return err
		}
		state, err := d.LoadRunState(locked.Payload)
		if err != nil {
			return err
		}
		catalog, err := s.readCatalog(c, sc.Tx, op)
		if err != nil {
			return err
		}
		scores, err := s.lockRosterScores(c, sc.Tx, int64(locked.LogicalServerID), members, identity.PlayerID(attempt.ActorPlayer), sc.Operation.DecisionAt())
		if err != nil {
			return err
		}
		view := &roomView{room: locked, state: state, catalog: catalog, scores: scores, at: sc.Operation.DecisionAt(), members: members}
		_, err = s.settleAttempt(c, sc, actor, view, attempt.ID)
		return err
	})
	return err
}

// lockRosterScores locks every frozen member's player row in canonical order
// and returns the initiator's scores, which the clear settlement reads.
func (s Mode) lockRosterScores(c context.Context, t tx.Tx, server int64, members []identity.PlayerID, actor identity.PlayerID, at time.Time) (d.Scores, error) {
	canonical, err := playerroot.CanonicalPlayerIDs(members)
	if err != nil {
		return nil, err
	}
	var actorScores d.Scores
	for _, member := range canonical {
		scores, err := s.Store.LockPlayerTx(c, t, server, member, at)
		if err != nil {
			return nil, err
		}
		if member == actor {
			actorScores = scores
		}
	}
	return actorScores, nil
}

// occultRoomIDOf reads the room id an occult locator froze.
func occultRoomIDOf(locator cd.Locator) (int64, error) {
	var roomID int64
	if _, err := fmt.Sscanf(locator.DomainLocator, "room:%d", &roomID); err != nil || roomID <= 0 {
		return 0, cd.ErrInvalid
	}
	return roomID, nil
}
