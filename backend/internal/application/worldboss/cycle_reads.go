package worldboss

import (
	"context"
	"sort"
	"time"

	d "gxb.local/backend/v2/internal/domain/worldboss"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/policy"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// Bounds of the worldboss.cycle.history read.
const (
	DefaultCycleRevisionLimit = 20
	MaxCycleRevisionLimit     = 100
)

// CycleRevisionStore is the owner's append-only cycle history port.
type CycleRevisionStore interface {
	CycleRevisionHistoryTx(context.Context, tx.Queryer, int) ([]d.CycleRevision, error)
}

// CycleHistoryResult is the worldboss.cycle.history reply.
type CycleHistoryResult struct {
	Revisions []d.CycleRevision `json:"revisions"`
}

// CycleReadService answers the history read in a bounded read-only transaction.
type CycleReadService struct {
	Runner     tx.Runner
	Operations operation.Factory
	Store      CycleRevisionStore
}

// History returns the newest revisions first.
func (service CycleReadService) History(ctx context.Context, limit int) (CycleHistoryResult, error) {
	if service.Store == nil || service.Runner.DB == nil {
		return CycleHistoryResult{}, d.ErrUnavailable
	}
	if limit < 1 || limit > MaxCycleRevisionLimit {
		limit = DefaultCycleRevisionLimit
	}
	current, err := service.Operations.New(policy.Set{})
	if err != nil {
		return CycleHistoryResult{}, err
	}
	var revisions []d.CycleRevision
	_, err = service.Runner.Run(ctx, current, cycleReadProfile(), tx.Options{Isolation: tx.RepeatableRead, ReadOnly: true}, tx.RetryPolicy{MaxAttempts: 1}, nil, func(ctx context.Context, scope tx.Scope) error {
		rows, readErr := service.Store.CycleRevisionHistoryTx(ctx, scope.Tx, limit)
		if readErr != nil {
			return readErr
		}
		revisions = rows
		return nil
	})
	if err != nil {
		return CycleHistoryResult{}, err
	}
	sort.Slice(revisions, func(left, right int) bool { return revisions[left].Revision > revisions[right].Revision })
	if len(revisions) > limit {
		revisions = revisions[:limit]
	}
	if revisions == nil {
		revisions = []d.CycleRevision{}
	}
	return CycleHistoryResult{Revisions: revisions}, nil
}

func cycleReadProfile() tx.Profile {
	return tx.Profile{Name: "worldboss-cycle-reads", AcquireTimeout: 500 * time.Millisecond, LockTimeout: 500 * time.Millisecond, StatementTimeout: 1500 * time.Millisecond, TransactionTimeout: 2 * time.Second, CleanupTimeout: 500 * time.Millisecond, ReconcileTimeout: 500 * time.Millisecond, OperationTimeout: 3 * time.Second}
}
