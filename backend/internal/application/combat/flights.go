package combat

import (
	"context"
	"log"
	"sync"

	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/operation"
)

// Flight is one in-process resolution of an attempt; repeated mode requests
// and reconcile providers wait on it instead of launching another worker.
// Resolved and Err are readable once Done is closed.
type Flight struct {
	Done     chan struct{}
	Resolved Resolved
	Err      error
}

var flights sync.Map

// ResolveDetached resolves an attempt on a context detached from the caller,
// so the work survives the request that started it.
func (s Service) ResolveDetached(ctx context.Context, op operation.Context, attemptID ids.UUID) *Flight {
	f := &Flight{Done: make(chan struct{})}
	if running, loaded := flights.LoadOrStore(attemptID, f); loaded {
		return running.(*Flight)
	}
	detached := context.WithoutCancel(ctx)
	go func() {
		f.Resolved, f.Err = s.Resolve(detached, op, attemptID)
		logDeferredFlight(f.Err, attemptID)
		flights.Delete(attemptID)
		close(f.Done)
	}()
	return f
}

// ResolveDetachedForClientBattle is ResolveDetached for one authenticated stock
// request whose finish runs through a shared flight (CLIENT_BATTLE_ROUTE_V3
// ruling 3, A241). The eligibility gate runs synchronously on the caller before
// any flight is entered, so an eligible request answers the typed deferral
// instead of joining a worker. When no job is issued (an ineligible request or
// a job that is already terminal) it joins or launches the shared detached
// flight exactly as ResolveDetached does.
func (s Service) ResolveDetachedForClientBattle(ctx context.Context, op operation.Context, attemptID ids.UUID, decision ClientBattleDecision) (*Flight, error) {
	deferred, err := s.issueClientJob(ctx, op, attemptID, decision)
	if err != nil {
		return nil, err
	}
	if deferred != nil {
		return nil, deferred
	}
	return s.ResolveDetached(ctx, op, attemptID), nil
}

// logDeferredFlight marks a client battle deferral on a detached flight: the
// eligibility decision runs on the request before any flight is entered
// (CLIENT_BATTLE_ROUTE_V3 ruling 3), so receiving one here is a programming
// error. The error itself is stored verbatim, never converted.
func logDeferredFlight(err error, attemptID ids.UUID) {
	if !IsClientBattleRequired(err) {
		return
	}
	log.Printf("combat: detached flight for attempt %s received a client battle deferral: programming error", attemptID)
}
