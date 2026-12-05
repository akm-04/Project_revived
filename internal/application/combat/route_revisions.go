package combat

import (
	"context"
	"sort"
	"time"

	"gxb.local/backend/v2/internal/application/operator"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/policy"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// ReadRouteRevisions is the bounded read of the append-only route history the
// GUI lists before a restore (CPO-41 operator gap I.3 item 2).
const (
	ReadRouteRevisions        = "tuning.combat_route.revisions"
	DefaultRouteRevisionLimit = 20
	MaxRouteRevisionLimit     = 100
)

// RouteRevisionSummary is one history row without the document body; the GUI
// needs the number, what wrote it and when.
type RouteRevisionSummary struct {
	Revision     int64     `json:"revision"`
	Command      string    `json:"command"`
	CommandKey   string    `json:"command_key"`
	RestoredFrom int64     `json:"restored_from,omitempty"`
	AppliedAt    time.Time `json:"applied_at"`
	Digest       string    `json:"digest"`
}

// RouteRevisionsResult is the tuning.combat_route.revisions reply, newest first.
type RouteRevisionsResult struct {
	Revisions []RouteRevisionSummary `json:"revisions"`
}

// RouteRevisionsService answers the history read in one bounded read-only
// transaction.
type RouteRevisionsService struct {
	Runner     tx.Runner
	Operations operation.Factory
	Store      RouteTuningStore
}

// List returns the newest revisions first. The read adapter refuses an
// out-of-bounds limit; a direct caller outside the bounds gets the default.
func (service RouteRevisionsService) List(ctx context.Context, limit int) (RouteRevisionsResult, error) {
	if service.Store == nil || service.Runner.DB == nil {
		return RouteRevisionsResult{}, operator.ErrUnavailable
	}
	if limit < 1 || limit > MaxRouteRevisionLimit {
		limit = DefaultRouteRevisionLimit
	}
	current, err := service.Operations.New(policy.Set{})
	if err != nil {
		return RouteRevisionsResult{}, err
	}
	var revisions []RouteTuningRevision
	_, err = service.Runner.Run(ctx, current, routeStatusProfile(), tx.Options{Isolation: tx.RepeatableRead, ReadOnly: true}, tx.RetryPolicy{MaxAttempts: 1}, nil, func(ctx context.Context, scope tx.Scope) error {
		rows, readErr := service.Store.RouteTuningHistoryTx(ctx, scope.Tx, limit)
		if readErr != nil {
			return readErr
		}
		revisions = rows
		return nil
	})
	if err != nil {
		return RouteRevisionsResult{}, err
	}
	return routeRevisionsResult(revisions, limit), nil
}

// routeRevisionsResult orders newest first and bounds the answer, independent
// of a store that returns rows in another order.
func routeRevisionsResult(revisions []RouteTuningRevision, limit int) RouteRevisionsResult {
	ordered := append([]RouteTuningRevision(nil), revisions...)
	sort.Slice(ordered, func(left, right int) bool { return ordered[left].Revision > ordered[right].Revision })
	if limit > 0 && len(ordered) > limit {
		ordered = ordered[:limit]
	}
	result := RouteRevisionsResult{Revisions: make([]RouteRevisionSummary, 0, len(ordered))}
	for _, revision := range ordered {
		result.Revisions = append(result.Revisions, RouteRevisionSummary{
			Revision: revision.Revision, Command: revision.Command, CommandKey: revision.CommandKey,
			RestoredFrom: revision.RestoredFrom, AppliedAt: revision.AppliedAt, Digest: revision.Digest,
		})
	}
	return result
}
