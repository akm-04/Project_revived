package combat

import (
	"context"
	"fmt"
	"time"

	"gxb.local/backend/v2/internal/application/operator"
	d "gxb.local/backend/v2/internal/domain/combat"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/policy"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// lastRouteRefusals bounds the refusal timestamps the status read prints.
const lastRouteRefusals = 10

// jobTableNotInstalled is the exact status text until ruling 11's durable job
// table exists; the read never invents counts.
const jobTableNotInstalled = "job table not yet installed"

// RouteModeStatus is one status row: the document's route for the mode, the
// route ruling 4 gives it now, and whether the mode can ever take CLIENT.
type RouteModeStatus struct {
	Mode          d.ModeKey `json:"mode"`
	ClientCapable bool      `json:"client_capable"`
	Configured    d.Route   `json:"configured"`
	Effective     d.Route   `json:"effective"`
}

// RouteAutoStatus is the process-local AUTO evidence. It resets on every
// process start; nothing here is stored.
type RouteAutoStatus struct {
	ProcessLocal           bool        `json:"process_local"`
	State                  string      `json:"state"`
	Reset                  string      `json:"reset"`
	ResetAtRestart         time.Time   `json:"reset_at_restart"`
	ResolvesClient         bool        `json:"resolves_client"`
	ResolveSamples         int         `json:"resolve_samples"`
	MinSamples             int         `json:"min_samples"`
	P95ResolveMS           int64       `json:"p95_resolve_ms"`
	AdmissionRefusals      int         `json:"admission_refusals"`
	SaturatedThreshold     int         `json:"saturated_threshold"`
	SaturatedWindowSeconds int         `json:"saturated_window_seconds"`
	LastRefusals           []time.Time `json:"last_refusals"`
}

// RouteJobStatus is absent until ruling 11's durable job table ships.
type RouteJobStatus struct {
	Available bool   `json:"available"`
	Note      string `json:"note"`
}

// RouteStatus is the tuning.combat_route.status reply the CLI and GUI share.
type RouteStatus struct {
	Revision       int64             `json:"revision"`
	Document       d.RouteTuning     `json:"document"`
	AppliedCommand string            `json:"applied_command"`
	AppliedAt      time.Time         `json:"applied_at"`
	RestoredFrom   int64             `json:"restored_from,omitempty"`
	Modes          []RouteModeStatus `json:"modes"`
	Auto           RouteAutoStatus   `json:"auto"`
	Jobs           RouteJobStatus    `json:"jobs"`
}

// RouteStatusService answers the status read in one read-only transaction and
// then joins the process-local samples.
type RouteStatusService struct {
	Runner     tx.Runner
	Operations operation.Factory
	Store      RouteTuningStore
	Samples    *RouteSamples
	// Now is the process clock; nil means time.Now.
	Now func() time.Time
}

// Status reads the current document and reports every registered mode.
func (service RouteStatusService) Status(ctx context.Context) (RouteStatus, error) {
	if service.Store == nil || service.Runner.DB == nil {
		return RouteStatus{}, operator.ErrUnavailable
	}
	current, err := service.Operations.New(policy.Set{})
	if err != nil {
		return RouteStatus{}, err
	}
	var stored RouteTuningRevision
	_, err = service.Runner.Run(ctx, current, routeStatusProfile(), tx.Options{Isolation: tx.RepeatableRead, ReadOnly: true}, tx.RetryPolicy{MaxAttempts: 1}, nil, func(ctx context.Context, scope tx.Scope) error {
		row, found, readErr := service.Store.RouteTuningCurrentTx(ctx, scope.Tx, false)
		if readErr != nil {
			return readErr
		}
		if !found {
			return operator.ErrUnavailable
		}
		stored = row
		return nil
	})
	if err != nil {
		return RouteStatus{}, err
	}
	now := time.Now().UTC()
	if service.Now != nil {
		now = service.Now().UTC()
	}
	return buildRouteStatus(stored, service.Samples, now), nil
}

func routeStatusProfile() tx.Profile {
	return tx.Profile{Name: "combat-route-status", AcquireTimeout: 500 * time.Millisecond, LockTimeout: 500 * time.Millisecond, StatementTimeout: 1500 * time.Millisecond, TransactionTimeout: 2 * time.Second, CleanupTimeout: 500 * time.Millisecond, ReconcileTimeout: 500 * time.Millisecond, OperationTimeout: 3 * time.Second}
}

// buildRouteStatus is pure over the stored revision and the sample rings, so
// the status view has one implementation for CLI, GUI and tests.
func buildRouteStatus(stored RouteTuningRevision, samples *RouteSamples, now time.Time) RouteStatus {
	window := time.Duration(stored.Tuning.Auto.SaturatedWindowSeconds) * time.Second
	snapshot := samples.Snapshot(now, window)
	status := RouteStatus{
		Revision:       stored.Revision,
		Document:       stored.Tuning,
		AppliedCommand: stored.Command,
		AppliedAt:      stored.AppliedAt,
		RestoredFrom:   stored.RestoredFrom,
		Modes:          make([]RouteModeStatus, 0, len(d.RegisteredModeKeys())),
		Auto: RouteAutoStatus{
			ProcessLocal:           true,
			ResolveSamples:         len(snapshot.ResolveDurations),
			MinSamples:             stored.Tuning.Auto.MinSamples,
			P95ResolveMS:           d.P95Duration(snapshot.ResolveDurations).Milliseconds(),
			AdmissionRefusals:      len(snapshot.AdmissionRefusals),
			SaturatedThreshold:     stored.Tuning.Auto.SaturatedThreshold,
			SaturatedWindowSeconds: stored.Tuning.Auto.SaturatedWindowSeconds,
			ResolvesClient:         d.AutoResolvesClient(stored.Tuning, snapshot),
			ResetAtRestart:         samples.StartedAt(),
			LastRefusals:           lastRefusalTimestamps(snapshot.AdmissionRefusals),
		},
		Jobs: RouteJobStatus{Available: false, Note: jobTableNotInstalled},
	}
	status.Auto.Reset = "reset at restart " + status.Auto.ResetAtRestart.Format(time.RFC3339)
	status.Auto.State = "ready"
	if status.Auto.ResolveSamples < status.Auto.MinSamples {
		status.Auto.State = fmt.Sprintf("warming up (samples %d/%d)", status.Auto.ResolveSamples, status.Auto.MinSamples)
	}
	for _, key := range d.RegisteredModeKeys() {
		status.Modes = append(status.Modes, RouteModeStatus{
			Mode:          key,
			ClientCapable: d.ModeClientCapable(key),
			Configured:    d.DocumentRoute(stored.Tuning, key),
			Effective:     d.EffectiveRoute(stored.Tuning, key, snapshot),
		})
	}
	return status
}

func lastRefusalTimestamps(refusals []time.Time) []time.Time {
	if len(refusals) == 0 {
		return []time.Time{}
	}
	start := len(refusals) - lastRouteRefusals
	if start < 0 {
		start = 0
	}
	out := make([]time.Time, 0, len(refusals)-start)
	for index := len(refusals) - 1; index >= start; index-- {
		out = append(out, refusals[index])
	}
	return out
}
