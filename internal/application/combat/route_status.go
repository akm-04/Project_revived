package combat

import (
	"context"
	"fmt"
	"sort"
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

// RouteModeStatus is one status row: the mode's player-facing name, who runs
// its battle, where its registration came from, the document's route for the
// mode, the route ruling 4 gives it now, and whether the mode can ever take
// CLIENT.
type RouteModeStatus struct {
	Mode       d.ModeKey `json:"mode"`
	Name       string    `json:"name"`
	Simulation string    `json:"simulation"`
	// Source is "builtin" for the compiled table or "event:<activity id>" for a
	// runtime registration (EVENT_BATTLE_BRIDGE_V1 B7).
	Source string `json:"source"`
	// Bench says whether the server-resolver bench admits this mode and, when it
	// does not, why.
	Bench d.BenchPolicy `json:"bench"`
	// ServerOnlyReason explains why a mode can never be switched to CLIENT.
	// Reason says why a server-resolved mode cannot take CLIENT yet.
	ServerOnlyReason string  `json:"server_only_reason,omitempty"`
	Reason           string  `json:"reason,omitempty"`
	ClientCapable    bool    `json:"client_capable"`
	Configured       d.Route `json:"configured"`
	Effective        d.Route `json:"effective"`
}

// RouteUnregisteredMode is one stored document entry whose mode is no longer
// registered. The entry is ignored for routing and reported here, never treated
// as a startup failure (EVENT_BATTLE_BRIDGE_V1 B5).
type RouteUnregisteredMode struct {
	Mode  d.ModeKey `json:"mode"`
	Route d.Route   `json:"route"`
}

// RouteBenchModeResult is the newest process-local bench result for one mode.
// The GUI shows it beside the route switch; it is evidence, not a gate.
type RouteBenchModeResult struct {
	Mode           d.ModeKey `json:"mode"`
	BenchID        string    `json:"bench_id"`
	ClientMedianMS int64     `json:"client_median_ms"`
	ServerMedianMS int64     `json:"server_median_ms"`
	Matches        int       `json:"matches"`
	Mismatches     int       `json:"mismatches"`
	Samples        int       `json:"samples"`
	At             time.Time `json:"at"`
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

// MaxRouteJobReasons bounds the last-reason list of the job health view
// (CLIENT_BATTLE_DEFAULT_NO_SILENT_FALLBACK_V1 ruling 8).
const MaxRouteJobReasons = 10

// RouteJobCounts is one aggregate read of the durable job table.
type RouteJobCounts struct {
	Issued       int64
	Uploaded     int64
	Declined     int64
	Expired      int64
	Fallback     int64
	FallbackNone int64
}

// RouteJobReason is one recent decline or expiry with the fallback and reason
// it recorded. At is the job deadline for an expiry, its issue time otherwise.
type RouteJobReason struct {
	Mode     string    `json:"mode"`
	State    string    `json:"state"`
	Fallback string    `json:"fallback"`
	Reason   string    `json:"reason"`
	At       time.Time `json:"at"`
}

// RouteJobCounter reads the durable job counts and recent reasons in the
// status transaction. combatstore.Store implements it; nil keeps the status
// unavailable.
type RouteJobCounter interface {
	ClientJobCountsTx(context.Context, tx.Queryer) (RouteJobCounts, error)
	ClientJobRecentFailuresTx(context.Context, tx.Queryer, int) ([]RouteJobReason, error)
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
// ClientFailuresNone and ServerFallbacks split the failed jobs by the fallback
// each recorded; LastReasons names the newest ones (ruling 8).
type RouteJobStatus struct {
	Available          bool             `json:"available"`
	Note               string           `json:"note"`
	Counts             []RouteJobCount  `json:"counts,omitempty"`
	ClientFailuresNone int64            `json:"client_failures_none"`
	ServerFallbacks    int64            `json:"server_fallbacks"`
	LastReasons        []RouteJobReason `json:"last_reasons"`
}

// RouteStatus is the tuning.combat_route.status reply the CLI and GUI share.
type RouteStatus struct {
	Revision       int64             `json:"revision"`
	Document       d.RouteTuning     `json:"document"`
	AppliedCommand string            `json:"applied_command"`
	AppliedAt      time.Time         `json:"applied_at"`
	RestoredFrom   int64             `json:"restored_from,omitempty"`
	Modes          []RouteModeStatus `json:"modes"`
	// Unregistered lists stored document entries this process no longer
	// registers; they are ignored for routing (EVENT_BATTLE_BRIDGE_V1 B5).
	Unregistered []RouteUnregisteredMode `json:"unregistered"`
	// Bench is the newest process-local bench result per mode; it resets at
	// restart like the AUTO samples.
	Bench []RouteBenchModeResult `json:"bench"`
	Auto  RouteAutoStatus        `json:"auto"`
	Jobs  RouteJobStatus         `json:"jobs"`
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
	// Bench is the same process-local run store the harness writes; nil reports
	// no bench evidence.
	Bench *ClientBenchRuns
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
	var reasons []RouteJobReason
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
			reasons, readErr = service.Jobs.ClientJobRecentFailuresTx(ctx, scope.Tx, MaxRouteJobReasons)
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
	status.Bench = service.Bench.LatestPerMode()
	status.Devices = service.Devices.Snapshot()
	if jobCounts {
		status.Jobs = routeJobStatus(counts, reasons)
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
		Unregistered:   unregisteredModes(stored.Tuning),
		Bench:          []RouteBenchModeResult{},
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
			Mode:             key,
			Name:             d.ModeDisplayName(key),
			Simulation:       registration.Simulation(),
			Source:           registration.Source,
			Bench:            registration.Bench,
			ServerOnlyReason: registration.ServerOnlyReason,
			ClientCapable:    registration.ClientCapable,
			Configured:       d.DocumentRoute(stored.Tuning, key),
			Effective:        d.EffectiveRoute(stored.Tuning, key, snapshot),
		}
		if row.Simulation == d.SimulationServer && !row.ClientCapable {
			row.Reason = reasonClientEngineNotQualified
			if row.ServerOnlyReason != "" {
				row.Reason = row.ServerOnlyReason
			}
			if row.Bench.Excluded && row.Bench.Reason != "" {
				row.Reason = row.Bench.Reason
			}
		}
		status.Modes = append(status.Modes, row)
	}
	return status
}

// unregisteredModes reports stored document entries whose mode left the
// registry. Sorted so the status answer is deterministic; the entries never
// affect a route decision (EVENT_BATTLE_BRIDGE_V1 B5).
func unregisteredModes(tuning d.RouteTuning) []RouteUnregisteredMode {
	rows := make([]RouteUnregisteredMode, 0)
	for key, route := range tuning.Modes {
		if _, found := d.LookupMode(key); found {
			continue
		}
		rows = append(rows, RouteUnregisteredMode{Mode: key, Route: route})
	}
	sort.Slice(rows, func(left, right int) bool { return rows[left].Mode < rows[right].Mode })
	return rows
}

// routeJobStatus renders the aggregate in ruling 4's five states, each with the
// producer the state implies. Zero rows stay visible so an operator sees the
// labelled window is empty rather than guessing.
func routeJobStatus(counts RouteJobCounts, reasons []RouteJobReason) RouteJobStatus {
	if reasons == nil {
		reasons = []RouteJobReason{}
	}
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
		ClientFailuresNone: counts.FallbackNone,
		ServerFallbacks:    counts.Fallback,
		LastReasons:        reasons,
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
