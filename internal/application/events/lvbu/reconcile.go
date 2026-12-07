package lvbu

import (
	"context"
	"errors"
	"fmt"
	"time"

	"gxb.local/backend/v2/internal/application/combat"
	appevents "gxb.local/backend/v2/internal/application/events"
	gen "gxb.local/backend/v2/internal/application/generation"
	cd "gxb.local/backend/v2/internal/domain/combat"
	"gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/lvbu"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// ListPendingBattleRuns is the H5 seam the shared ClosedBattleRunReconciler
// scans (EVENT_BATTLE_BRIDGE_V1 section 3): the paid runs an event close left
// pending. An uncomposed family reports ErrUnavailable so it never blocks the
// other families' runs.
func (s *Service) ListPendingBattleRuns(c context.Context, at time.Time, limit int) ([]appevents.PendingBattleRun, error) {
	if !s.ready() || s.Combat == nil {
		return nil, appevents.ErrUnavailable
	}
	records, err := s.Store.ListPendingLvbuRunsTx(c, s.Fresh, at, limit)
	if err != nil {
		return nil, err
	}
	runs := make([]appevents.PendingBattleRun, 0, len(records))
	for _, record := range records {
		runs = append(runs, appevents.PendingBattleRun{RunID: record.ID, OccurrenceID: record.OccurrenceID, PlayerID: record.PlayerID})
	}
	return runs, nil
}

// CompletePendingBattleRun settles one run a closed occurrence left unfinished.
// It re-reads the record first, so a run another caller already completed is a
// no-op instead of a second settlement.
func (s *Service) CompletePendingBattleRun(c context.Context, op operation.Context, run appevents.PendingBattleRun) (bool, error) {
	if !s.ready() || s.Combat == nil {
		return false, d.ErrUnavailable
	}
	record, found, err := s.Store.ReadLvbuRecordTx(c, s.Fresh, run.PlayerID, run.RunID)
	if err != nil {
		return false, err
	}
	if !found || record.Wins != 0 || record.Losses != 0 {
		return false, nil
	}
	op, err = s.pin(c, op)
	if err != nil {
		return false, err
	}
	return s.completeClosedRun(c, op, record)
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
		if errors.Is(err, cd.ErrResolverPermanent) {
			return s.retireClosedFailedRun(c, op, record)
		}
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

// retireClosedFailedRun closes a closed occurrence's failed run in one
// serializable transaction and removes its pending row, so the reconciled run
// stops error-looping and no longer blocks the event purge.
func (s Service) retireClosedFailedRun(c context.Context, op operation.Context, record d.Record) (bool, error) {
	retired := false
	_, _, err := s.Timed.Run(c, op, modeProfile(), tx.Options{Isolation: tx.Serializable}, retry(), nil, func(c context.Context, sc gen.TimedScope) error {
		if _, err := s.closedTournamentScope(c, sc, record); err != nil {
			return err
		}
		at := sc.Operation.DecisionAt()
		requests := make([]combat.TerminalRequest, 0, len(record.Rounds))
		for _, row := range record.Rounds {
			current, found, err := s.Combat.CurrentAttemptTx(c, sc.Tx, row.Locator)
			if err != nil {
				return err
			}
			if !found {
				return fmt.Errorf("%w: closed run %s round %s", d.ErrUnavailable, record.ID, row.Locator.DomainLocator)
			}
			if !current.Attempt.Unresolved() {
				continue
			}
			requests = append(requests, combat.TerminalRequest{Locator: current.Attempt.Locator, GenerationRef: current.Attempt.GenerationRef,
				TerminalKind: tournamentExpiredKind, SemanticReceiptID: "lvbu-tournament-expired:" + current.Attempt.ID.String(), At: at})
		}
		if len(requests) > 0 {
			if _, err := s.Combat.CloseFailedRunTx(c, sc.Tx, requests); err != nil {
				return err
			}
		}
		if err := s.Store.DeletePendingLvbuRecordTx(c, sc.Tx, record); err != nil {
			return err
		}
		retired = true
		return nil
	})
	return retired, err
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
