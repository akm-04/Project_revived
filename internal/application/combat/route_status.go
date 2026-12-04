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

// reasonClientEngineNotQualified is the status reason of a server-resolved mode
// whose client route is not qualified yet (CLIENT_BATTLE_ROUTE_V3 ruling 9).
const reasonClientEngineNotQualified = "client engine not qualified for this mode yet"

// reasonServerScheduledByDesign is the status reason of a mode that can never
// join the client route: its attempts are staged and resolved by the tournament
// scheduler, whose actor is fixed to side 0, so no player request waits on the
// battle (CLIENT_BATTLE_ROUTE_V3 ruling 9).
const reasonServerScheduledByDesign = "server-only by design: the tournament scheduler stages and resolves the battle with no requesting device"

// RouteModeStatus is one status row: the mode's player-facing name, who runs
// its battle, the document's route for the mode, the route ruling 4 gives it
// now, and whether the mode can ever take CLIENT.
type RouteModeStatus struct {
	Mode       d.ModeKey `json:"mode"`
	Name       string    `json:"name"`
	Simulation string    `json:"simulation"`
	// Reason explains why a server-resolved mode cannot be switched to CLIENT.
	Reason        string  `json:"reason,omitempty"`
	ClientCapable bool    `json:"client_capable"`
	Configured    d.Route `json:"configured"`
	Effective     d.Route `json:"effective"`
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

// jobRetentionNote is ruling 4's label: the counts cover the jobs the durable
// table still retains, not lifetime totals.
const jobRetentionNote = "within job retention"

// RouteJobCounts is one aggregate read of the durable job table.
type RouteJobCounts struct {
	Issued   int64
	Uploaded int64
	Declined int64
	Expired  int64
	Fallback int64
}

// RouteJobCounter reads the durable job counts in the status transaction.
// combatstore.Store implements it; nil keeps the status unavailable.
type RouteJobCounter interface {
	ClientJobCountsTx(context.Context, tx.Queryer) (RouteJobCounts, error)
}

// RouteJobCount is one status row. Producer is the producer the state implies:
// PENDING for ISSUED, CLIENT_ENGINE_V1 for UPLOADED and SERVER_WORKER_V1 for
// DECLINED, EXPIRED and FALLBACK.
type RouteJobCount struct {
	State    string `json:"state"`
	Producer string `json:"producer"`
	Count    int64  `json:"count"`
}

// RouteJobStatus is ruling 4's job view, labelled within job retention.
type RouteJobStatus struct {
	Available bool            `json:"available"`
	Note      string          `json:"note"`
	Counts    []RouteJobCount `json:"counts,omitempty"`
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
	// Devices is ruling 6's process-local failure cache view; it is labelled
	// process-local and resets on every process start.
	Devices DeviceFailureSnapshot `json:"devices"`
}

// RouteStatusService answers the status read in one read-only transaction and
// then joins the process-local samples.
type RouteStatusService struct {
	Runner     tx.Runner
	Operations operation.Factory
	Store      RouteTuningStore
	Samples    *RouteSamples
	// Jobs reads the durable job counts in the same transaction; nil reports
	// the job view as not installed.
	Jobs RouteJobCounter
	// Devices is the same process-local ruling-6 cache the issue gate reads;
	// nil reports the labelled empty view.
	Devices *DeviceFailureCache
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
	var counts RouteJobCounts
	jobCounts := service.Jobs != nil
	_, err = service.Runner.Run(ctx, current, routeStatusProfile(), tx.Options{Isolation: tx.RepeatableRead, ReadOnly: true}, tx.RetryPolicy{MaxAttempts: 1}, nil, func(ctx context.Context, scope tx.Scope) error {
		row, found, readErr := service.Store.RouteTuningCurrentTx(ctx, scope.Tx, false)
		if readErr != nil {
			return readErr
		}
		if !found {
			return operator.ErrUnavailable
		}
		stored = row
		if jobCounts {
			counts, readErr = service.Jobs.ClientJobCountsTx(ctx, scope.Tx)
			if readErr != nil {
				return readErr
			}
		}
		return nil
	})
	if err != nil {
		return RouteStatus{}, err
	}
	now := time.Now().UTC()
	if service.Now != nil {
		now = service.Now().UTC()
	}
	status := buildRouteStatus(stored, service.Samples, now)
	status.Devices = service.Devices.Snapshot()
	if jobCounts {
		status.Jobs = routeJobStatus(counts)
	}
	return status, nil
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
		registration, _ := d.LookupMode(key)
		row := RouteModeStatus{
			Mode:          key,
			Name:          d.ModeDisplayName(key),
			Simulation:    registration.Simulation(),
			ClientCapable: registration.ClientCapable,
			Configured:    d.DocumentRoute(stored.Tuning, key),
			Effective:     d.EffectiveRoute(stored.Tuning, key, snapshot),
		}
		if row.Simulation == d.SimulationServer && !row.ClientCapable {
			row.Reason = reasonClientEngineNotQualified
			if serverScheduledMode(key) {
				row.Reason = reasonServerScheduledByDesign
			}
		}
		status.Modes = append(status.Modes, row)
	}
	return status
}

// serverScheduledMode reports the tournament-room modes whose attempts the
// arena reconciler starts and resolves at schedule time
// (arena/tournament_reconcile.go:76,83); the room freezes side 0 as the attempt
// actor, so only a background caller could ever run them.
func serverScheduledMode(key d.ModeKey) bool {
	return key == d.ModeArenaPlayoffs || key == d.ModeArenaFriendFight
}

// routeJobStatus renders the aggregate in ruling 4's five states, each with the
// producer the state implies. Zero rows stay visible so an operator sees the
// labelled window is empty rather than guessing.
func routeJobStatus(counts RouteJobCounts) RouteJobStatus {
	return RouteJobStatus{
		Available: true,
		Note:      jobRetentionNote,
		Counts: []RouteJobCount{
			{State: "ISSUED", Producer: "PENDING", Count: counts.Issued},
			{State: "UPLOADED", Producer: d.ProducerClientEngineV1, Count: counts.Uploaded},
			{State: "DECLINED", Producer: d.ProducerServerWorkerV1, Count: counts.Declined},
			{State: "EXPIRED", Producer: d.ProducerServerWorkerV1, Count: counts.Expired},
			{State: "FALLBACK", Producer: d.ProducerServerWorkerV1, Count: counts.Fallback},
		},
	}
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
