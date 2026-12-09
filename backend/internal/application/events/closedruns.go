package events

import (
	"context"
	"errors"
	"log"
	"time"

	gen "gxb.local/backend/v2/internal/application/generation"
	cd "gxb.local/backend/v2/internal/domain/combat"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// closedBattleRunBatch bounds one reconciler tick: every run may replay the
// whole server resolver, so a tick stays small.
const closedBattleRunBatch = 16

// PendingBattleRun is one run a closed occurrence left unfinished.
type PendingBattleRun struct {
	RunID        ids.UUID
	OccurrenceID int64
	PlayerID     identity.PlayerID
}

// PendingBattleRuns is the H5 seam a family implements when a run can outlive
// its occurrence. The shared reconciler owns the scan/skip/log/count loop.
// A family that is not composed returns ErrUnavailable so one uncomposed family
// never blocks the others.
type PendingBattleRuns interface {
	ListPendingBattleRuns(context.Context, time.Time, int) ([]PendingBattleRun, error)
	CompletePendingBattleRun(context.Context, operation.Context, PendingBattleRun) (bool, error)
}

// PendingBattlePurgeGate holds a MINIGAME child's purge while an unfinished
// run still needs its rows.
type PendingBattlePurgeGate interface {
	PurgeBlockedTx(context.Context, tx.Queryer, time.Time) (bool, error)
}

// ClosedBattleRunReconciler completes the battle runs an event close left
// pending (EVENT_BATTLE_BRIDGE_V1 H5; CLIENT_BATTLE_ROUTE_V3 wave 2a). A run
// whose ticket was already debited is never voided: it plays out on the server
// and settles once for the occurrence it started in.
type ClosedBattleRunReconciler struct{ Modules Modules }

func (r ClosedBattleRunReconciler) Name() string { return "events-closed-battle-runs" }

func (r ClosedBattleRunReconciler) Reconcile(ctx context.Context, timed gen.TimedOperation, limit int) (gen.ReconcileResult, error) {
	out := gen.ReconcileResult{Provider: r.Name()}
	if limit < 1 || limit > gen.MaxReconcileBatch {
		return out, ErrUnavailable
	}
	for _, module := range r.Modules.PendingBattleRunModules() {
		if out.Scanned >= limit {
			break
		}
		if err := ctx.Err(); err != nil {
			return out, err
		}
		page := min(limit-out.Scanned, closedBattleRunBatch)
		runs, err := module.PendingBattleRuns.ListPendingBattleRuns(ctx, timed.DecisionAt(), page)
		if err != nil {
			if errors.Is(err, ErrUnavailable) {
				log.Printf("events: activity %d closed battle runs unavailable: %v", module.ActivityID, err)
				continue
			}
			return out, err
		}
		if len(runs) > page {
			runs = runs[:page]
		}
		for _, run := range runs {
			if out.Scanned >= limit {
				break
			}
			if err := ctx.Err(); err != nil {
				return out, err
			}
			out.Scanned++
			settled, err := module.PendingBattleRuns.CompletePendingBattleRun(ctx, timed.Operation(), run)
			if err != nil {
				// An issued job is still the client's until its deadline; the
				// next tick takes the server fallback (CLIENT_BATTLE_ROUTE_V3
				// ruling 5). Any other failure must not block the runs behind it.
				if !errors.Is(err, cd.ErrNotReady) && !errors.Is(err, cd.ErrResolverRetryable) {
					log.Printf("events: closed battle run %s of activity %d skipped: %v", run.RunID, module.ActivityID, err)
				}
				out.Noops++
				continue
			}
			if settled {
				out.Settled++
				continue
			}
			out.Noops++
		}
	}
	return out, nil
}
