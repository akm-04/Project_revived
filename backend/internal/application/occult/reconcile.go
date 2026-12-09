package occult

import (
	"context"
	"log"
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
	scanned, settled, skipped, err := s.completeRoomAttempts(c, timed.Operation(), max(limit-out.Scanned, 0))
	out.Scanned += scanned
	out.Settled += settled
	out.Noops += skipped
	return out, err
}

// completeRoomAttempts resolves and settles the due team-fight client battle
// attempts outside room membership (A-270): the start player's departure
// leaves no request path, so the reconciler owns the terminal SERVER fallback
// and the frozen roster's settlement.
func (s Mode) completeRoomAttempts(c context.Context, op operation.Context, limit int) (scanned, settled, skipped int, err error) {
	if limit < 1 {
		return 0, 0, 0, nil
	}
	now, err := s.Timed.Binder.Time.Now(c)
	if err != nil {
		return 0, 0, 0, err
	}
	return s.Combat.CompleteRoomAttempts(c, "OCCULT", now, limit, func(attempt cd.Attempt) error {
		return s.completeRoomAttempt(c, op, attempt)
	})
}

func (s Mode) completeRoomAttempt(c context.Context, op operation.Context, attempt cd.Attempt) error {
	_, roomID, err := cb.RoomRef(attempt.Locator)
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
		return s.terminatePurgedTeamAttempt(c, op, attempt)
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

// teamPurgedKind ends a team attempt whose room row was purged: the room state
// that defines the roster, campaign and clear result is gone, so no member
// settlement can be derived.
const teamPurgedKind = "OCCULT_TEAM_ROOM_PURGED"

// terminatePurgedTeamAttempt records the terminal of a due attempt whose room
// row was purged. Unlike co-op and Fantasy, the occult settlement reads its
// team, catalog and scores from the room payload, so without the room only the
// terminal is durable and members are left unsettled.
func (s Mode) terminatePurgedTeamAttempt(c context.Context, op operation.Context, attempt cd.Attempt) error {
	_, _, err := s.Timed.Run(c, op, profile(), tx.Options{Isolation: tx.Serializable}, retry(), nil, func(c context.Context, sc gen.TimedScope) error {
		_, err := s.Combat.TerminalTx(c, sc.Tx, cb.TerminalRequest{Locator: attempt.Locator, GenerationRef: attempt.GenerationRef,
			TerminalKind: teamPurgedKind, SemanticReceiptID: "occult-team-room-purged:" + attempt.ID.String(), At: sc.Operation.DecisionAt()})
		return err
	})
	if err != nil {
		return err
	}
	log.Printf("occult: team attempt %s ended %s: the room row is gone, so no member settlement is derivable", attempt.ID, teamPurgedKind)
	return nil
}
