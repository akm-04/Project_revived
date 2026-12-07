package combat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	d "gxb.local/backend/v2/internal/domain/combat"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// ResolveBatchForClientBattle is ResolveForClientBattle for one request that
// owns several attempts of the same mode (a wave of rounds or due missions).
// The attempts are processed in the caller's order with duplicates dropped.
// Every attempt passes the same ruling-3 gate as issueClientJobTx; at most
// d.ClientBatchMax new or re-delivered ISSUED jobs leave in one deferral, and
// an attempt past that bound is not gated and gets no job row (it is issued on
// the client's re-send, partial-job resume).
//
// When at least one job is outstanding the call answers that one deferral and
// resolves nothing else in the wave. When no job is outstanding it resolves
// every attempt exactly as Resolve does and returns one entry per attempt, in
// the caller's order. A per-attempt failure is carried as an
// AttemptResolveError in the joined error, so a caller whose attempts are
// independent (due missions) can act on each.
func (s Service) ResolveBatchForClientBattle(ctx context.Context, op operation.Context, attemptIDs []ids.UUID, decision ClientBattleDecision) ([]Resolved, error) {
	ordered := orderedAttempts(attemptIDs)
	if len(ordered) == 0 {
		return nil, d.ErrInvalid
	}
	deferred, err := s.issueClientBatch(ctx, op, ordered, decision)
	if err != nil {
		return nil, err
	}
	if deferred != nil {
		return nil, deferred
	}
	return s.resolveClientBatch(ctx, op, ordered)
}

// orderedAttempts drops zero and duplicate attempt ids without reordering the
// caller's round or slot order.
func orderedAttempts(attemptIDs []ids.UUID) []ids.UUID {
	out := make([]ids.UUID, 0, len(attemptIDs))
	seen := make(map[ids.UUID]bool, len(attemptIDs))
	for _, attemptID := range attemptIDs {
		if attemptID.IsZero() || seen[attemptID] {
			continue
		}
		seen[attemptID] = true
		out = append(out, attemptID)
	}
	return out
}

// issueClientBatch runs the gate of every attempt in one transaction and joins
// the deferrals it produced into the bounded batch the reply carries. Under
// fallback NONE a refusing attempt is recorded permanently in the same
// transaction; the failures are returned only when the wave produced no job
// (CLIENT_BATTLE_DEFAULT_NO_SILENT_FALLBACK_V1 ruling 5).
func (s Service) issueClientBatch(ctx context.Context, op operation.Context, ordered []ids.UUID, decision ClientBattleDecision) (*d.ClientBattleRequiredError, error) {
	jobs := make([]d.ClientJob, 0, d.ClientBatchMax)
	inputs := make([]json.RawMessage, 0, d.ClientBatchMax)
	failures := make([]error, 0)
	_, err := s.Runner.Run(ctx, op, resolveProfile(), tx.Options{Isolation: tx.RepeatableRead}, tx.RetryPolicy{MaxAttempts: 3, RetryDefiniteAbort: true}, nil, func(ctx context.Context, scope tx.Scope) error {
		jobs = jobs[:0]
		inputs = inputs[:0]
		failures = failures[:0]
		for _, attemptID := range ordered {
			if len(jobs) >= d.ClientBatchMax {
				break
			}
			issued, failed, err := s.issueClientJobTx(ctx, scope.Tx, attemptID, decision, len(jobs))
			if err != nil {
				return err
			}
			if failed != nil {
				failures = append(failures, &AttemptResolveError{AttemptID: failed.AttemptID, Err: failed.permanentError()})
				continue
			}
			if issued == nil {
				continue
			}
			jobs = append(jobs, issued.Jobs...)
			inputs = append(inputs, issued.PreparedInputs...)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if len(jobs) == 0 {
		if len(failures) > 0 {
			return nil, errors.Join(failures...)
		}
		return nil, nil
	}
	return &d.ClientBattleRequiredError{Jobs: jobs, PreparedInputs: inputs}, nil
}

// resolveClientBatch runs the server path for a wave that has no outstanding
// job. It never builds a decision: the request already passed one, and a
// second gate would re-read the same persisted job state.
func (s Service) resolveClientBatch(ctx context.Context, op operation.Context, ordered []ids.UUID) ([]Resolved, error) {
	resolved := make([]Resolved, 0, len(ordered))
	failures := make([]error, 0)
	for _, attemptID := range ordered {
		current, err := s.resolve(ctx, op, attemptID, nil)
		resolved = append(resolved, current)
		if err != nil {
			failures = append(failures, &AttemptResolveError{AttemptID: attemptID, Err: err})
		}
	}
	return resolved, errors.Join(failures...)
}

// AttemptResolveError names the attempt one batch resolution failed for
// (CLIENT_BATTLE_ROUTE_V3 rule 9, wave 2a). It unwraps to the resolver error so
// errors.Is still finds a permanent failure, a deferral or a retryable one.
type AttemptResolveError struct {
	AttemptID ids.UUID
	Err       error
}

func (e *AttemptResolveError) Error() string {
	return fmt.Sprintf("combat: attempt %s: %v", e.AttemptID, e.Err)
}

func (e *AttemptResolveError) Unwrap() error { return e.Err }

// AttemptResolveErrors lists every per-attempt failure a batch resolution
// returned, so a caller of independent attempts can act on each one.
func AttemptResolveErrors(err error) []*AttemptResolveError {
	var found []*AttemptResolveError
	var visit func(error)
	visit = func(current error) {
		if current == nil {
			return
		}
		if failure, ok := current.(*AttemptResolveError); ok {
			found = append(found, failure)
			return
		}
		if joined, ok := current.(interface{ Unwrap() []error }); ok {
			for _, child := range joined.Unwrap() {
				visit(child)
			}
			return
		}
		if wrapped, ok := current.(interface{ Unwrap() error }); ok {
			visit(wrapped.Unwrap())
		}
	}
	visit(err)
	return found
}
