package lvbu

import (
	"context"
	"errors"
	"fmt"
	"log"

	gen "gxb.local/backend/v2/internal/application/generation"
	cd "gxb.local/backend/v2/internal/domain/combat"
	"gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/lvbu"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// closedRunBatch bounds one reconciler tick: every run may replay the whole
// server resolver, so a tick stays small.
const closedRunBatch = 16

// Reconciler completes the paid tournament runs an event close left pending
// (CLIENT_BATTLE_ROUTE_V3 wave 2a; lead policy 2026-12-04). The ticket was
// debited when the run was admitted, so a closed run is never voided or
// refunded: it plays out on the server against the frozen opponents and
// settles once for the occurrence it started in.
type Reconciler struct{ Service Service }

func (r Reconciler) Name() string { return "events-lvbu-tournament" }

func (r Reconciler) Reconcile(c context.Context, timed gen.TimedOperation, limit int) (gen.ReconcileResult, error) {
	out := gen.ReconcileResult{Provider: r.Name()}
	s := r.Service
	if !s.ready() || s.Combat == nil || limit < 1 || limit > gen.MaxReconcileBatch {
		return out, d.ErrUnavailable
	}
	op, err := s.pin(c, timed.Operation())
	if err != nil {
		return out, err
	}
	records, err := s.Store.ListPendingLvbuRunsTx(c, s.Fresh, timed.DecisionAt(), min(limit, closedRunBatch))
	if err != nil {
		return out, err
	}
	for _, record := range records {
		if err = c.Err(); err != nil {
			return out, err
		}
		out.Scanned++
		settled, err := s.completeClosedRun(c, op, record)
		if err != nil {
			// An issued job is still the client's until its deadline; the next
			// tick takes the server fallback (CLIENT_BATTLE_ROUTE_V3 ruling 5).
			if errors.Is(err, cd.ErrNotReady) || errors.Is(err, cd.ErrResolverRetryable) {
				out.Noops++
				continue
			}
			// A run that cannot complete must not block the oldest-first scan for the runs behind it.
			log.Printf("lvbu: closed run %s skipped: %v", record.ID, err)
			out.Noops++
			continue
		}
		if settled {
			out.Settled++
			continue
		}
		out.Noops++
	}
	return out, nil
}

// completeClosedRun resolves the remaining rounds on the server and settles
// the run in one transaction. A round whose client job is still unexpired
// keeps the run pending for the next tick.
func (s Service) completeClosedRun(c context.Context, op operation.Context, record d.Record) (bool, error) {
	staged, err := s.resumeTournamentRounds(c, s.Fresh, record)
	if err != nil {
		return false, fmt.Errorf("resume closed run %s: %w", record.ID, err)
	}
	played := make([]tournamentRound, 0, len(staged))
	wins, losses := int64(0), int64(0)
	for _, round := range staged {
		if d.TournamentOver(wins, losses) {
			break
		}
		resolved, err := s.Combat.Resolve(c, op, round.attempt)
		if err != nil {
			return false, fmt.Errorf("resolve closed run %s round %s: %w", record.ID, round.attempt, err)
		}
		star := resolved.Resolution.Outcome.Star
		if star > 0 {
			wins++
		} else {
			losses++
		}
		round.row.Star = star
		played = append(played, round)
	}
	if len(played) == 0 {
		return false, d.ErrUnavailable
	}
	settled := false
	actor := identity.ActorContext{PlayerID: record.PlayerID, LogicalServerID: identity.LogicalServerID(int64(record.PlayerID) / 100000)}
	_, _, err = s.Timed.Run(c, op, modeProfile(), tx.Options{Isolation: tx.Serializable}, retry(), nil, func(c context.Context, sc gen.TimedScope) error {
		scope, err := s.closedTournamentScope(c, sc, record)
		if err != nil {
			return fmt.Errorf("closed run %s scope: %w", record.ID, err)
		}
		_, err = s.settleTournamentRun(c, sc, actor, scope, record.ID, played)
		if errors.Is(err, errTournamentSettled) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("closed run %s settle: %w", record.ID, err)
		}
		settled = true
		return nil
	})
	return settled, err
}

// closedTournamentScope reads the settlement side of a run whose occurrence
// already closed: no actor fence and no RUNNING requirement, with the same
// root, occurrence and progress-row locks in the registered order.
func (s Service) closedTournamentScope(c context.Context, sc gen.TimedScope, record d.Record) (tournamentScope, error) {
	server := identity.LogicalServerID(int64(record.PlayerID) / 100000)
	roots, err := s.Players.LockPlayerRootsTx(c, sc.Tx, server, []identity.PlayerID{record.PlayerID})
	if err != nil {
		return tournamentScope{}, err
	}
	if len(roots) != 1 {
		return tournamentScope{}, fmt.Errorf("%w: player root count %d", d.ErrUnavailable, len(roots))
	}
	occurrence, err := s.Events.LockOccurrenceSharedTx(c, sc.Tx, record.OccurrenceID)
	if err != nil {
		return tournamentScope{}, err
	}
	if occurrence == nil {
		return tournamentScope{}, fmt.Errorf("%w: occurrence %d is missing", d.ErrUnavailable, record.OccurrenceID)
	}
	if occurrence.LogicalServerID != int64(server) {
		return tournamentScope{}, fmt.Errorf("%w: occurrence %d belongs to server %d, not %d", d.ErrUnavailable, occurrence.ID, occurrence.LogicalServerID, server)
	}
	if phase := occurrence.State(sc.Operation.DecisionAt()); phase == events.PhaseRunning || phase == events.PhaseScheduled {
		return tournamentScope{}, fmt.Errorf("%w: the activity is still running", d.ErrRefused)
	}
	return s.tournamentCatalogScope(c, sc, occurrence, record.PlayerID)
}
