package combat

import (
	"time"

	d "gxb.local/backend/v2/internal/domain/combat"
)

// Client bench status is the operator read's reply (CLIENT_BENCH_V2 rules 3-5):
// per mode and overall engine timings, the delivery measurements, the
// MATCH/DIVERGED comparison against the server references, and the history
// evidence paths.

// ClientBenchAggregate is one mode's or the run's timing and comparison view.
type ClientBenchAggregate struct {
	ClientEngine d.BenchLatency `json:"client_engine"`
	Server       d.BenchLatency `json:"server"`
	Matches      int            `json:"matches"`
	Mismatches   int            `json:"mismatches"`
}

// ClientBenchModeStatus is one mode's slice of a run.
type ClientBenchModeStatus struct {
	Mode             d.ModeKey      `json:"mode"`
	Name             string         `json:"name"`
	NoSample         bool           `json:"no_sample"`
	Jobs             int            `json:"jobs"`
	Sent             int            `json:"sent"`
	Done             int            `json:"done"`
	Declined         int            `json:"declined"`
	Pending          int            `json:"pending"`
	DeclinedByReason map[string]int `json:"declined_by_reason"`
	ClientBenchAggregate
	MismatchIndexes []int `json:"mismatch_indexes"`
}

// ClientBenchStatus is the combat.client_bench.status reply the CLI and GUI
// share. A live run lives in process memory; a finished one is also persisted
// and answers this same shape after a restart.
type ClientBenchStatus struct {
	BenchID        string    `json:"bench_id"`
	AccountID      string    `json:"account_id"`
	PlayerID       int64     `json:"player_id"`
	PlayerName     string    `json:"player_name"`
	LogicalServer  int64     `json:"logical_server_id"`
	State          string    `json:"state"`
	ProcessLocal   bool      `json:"process_local"`
	ResetAtRestart time.Time `json:"reset_at_restart"`
	StartedAt      time.Time `json:"started_at"`
	FinishedAt     time.Time `json:"finished_at"`
	Battles        int       `json:"battles"`
	// JIT is the JIT state the start command requested from the phone.
	JIT         string                  `json:"jit"`
	EngineABI   string                  `json:"engine_abi"`
	JobCount    int                     `json:"job_count"`
	Sent        int                     `json:"sent"`
	Done        int                     `json:"done"`
	Declined    int                     `json:"declined"`
	Pending     int                     `json:"pending"`
	Truncated   bool                    `json:"truncated"`
	Failure     string                  `json:"failure,omitempty"`
	PushFailure string                  `json:"push_failure,omitempty"`
	Modes       []ClientBenchModeStatus `json:"modes"`
	ClientBenchAggregate
	MismatchIndexes []int `json:"mismatch_indexes"`
	// EvidenceDir and Evidence name the mismatch evidence persisted outside
	// the process, so a restart does not lose the replay inputs.
	EvidenceDir string             `json:"evidence_dir,omitempty"`
	Evidence    []BenchEvidenceRef `json:"evidence"`
	// Delivery carries the upload-path measurements of every run.
	Delivery *BenchDeliveryStatus `json:"delivery,omitempty"`
}

// Status answers one run's status read. A finished run that left the process
// store is served from disk instead of being reported unknown.
func (service ClientBenchService) Status(benchID string) (ClientBenchStatus, error) {
	now := service.now()
	service.Runs.ExpireIfTimedOut(benchID, now)
	if run, found := service.Runs.Get(benchID); found {
		status := buildClientBenchStatus(run, service.Runs.StartedAt())
		if service.Evidence.Configured() {
			status.EvidenceDir = service.Evidence.Directory(benchID)
		}
		status.Evidence = service.evidenceRefs(benchID)
		return status, nil
	}
	if record, err := service.Runs.History.Read(benchID); err == nil {
		record.Status.ProcessLocal = false
		return record.Status, nil
	}
	return ClientBenchStatus{}, d.ErrBenchUnknownRun
}

// History lists the newest persisted runs, newest first.
func (service ClientBenchService) History() ([]BenchHistorySummary, error) {
	return service.Runs.History.List()
}

// buildClientBenchStatus is pure over one copied run, so CLI, GUI and tests
// share one implementation.
func buildClientBenchStatus(run BenchRun, resetAtRestart time.Time) ClientBenchStatus {
	status := ClientBenchStatus{
		BenchID: run.ID, AccountID: run.Target.AccountID, PlayerID: run.Target.PlayerID,
		PlayerName: run.Target.PlayerName, LogicalServer: run.Target.LogicalServerID, State: string(run.State),
		ProcessLocal: true, ResetAtRestart: resetAtRestart, StartedAt: run.StartedAt, FinishedAt: run.FinishedAt,
		Battles: run.Battles, JIT: string(run.JIT), EngineABI: engineABIOf(run),
		JobCount: len(run.Jobs), Sent: run.Sent, Truncated: run.Truncated, Failure: run.Failure,
		PushFailure: run.PushFailure, Modes: make([]ClientBenchModeStatus, 0, len(run.Modes)),
	}
	for _, mode := range run.Modes {
		status.Modes = append(status.Modes, ClientBenchModeStatus{
			Mode: mode.Mode, Name: d.ModeDisplayName(mode.Mode), NoSample: mode.NoSample, Jobs: len(mode.JobIndexes),
			DeclinedByReason: map[string]int{}, MismatchIndexes: []int{},
		})
	}
	overall := newBenchAccumulator()
	for position, mode := range run.Modes {
		accumulator := newBenchAccumulator()
		sent := 0
		for _, index := range mode.JobIndexes {
			if index < run.Sent {
				sent++
			}
			accumulator.addDelivery(index, run)
			overall.addDelivery(index, run)
		}
		row := &status.Modes[position]
		accumulator.fill(&row.ClientBenchAggregate)
		row.MismatchIndexes = accumulator.mismatchIndexes()
		row.Sent = sent
		row.Done, row.Declined = accumulator.done, accumulator.declined
		row.Pending = max(sent-accumulator.done, 0)
		row.DeclinedByReason = accumulator.declinedReasons()
	}
	overall.fill(&status.ClientBenchAggregate)
	status.MismatchIndexes = overall.mismatchIndexes()
	status.Done, status.Declined = overall.done, overall.declined
	status.Pending = max(min(run.Sent, len(run.Jobs))-overall.done, 0)
	status.Delivery = buildDeliveryStatus(run)
	if status.Delivery != nil {
		status.Done, status.Declined = status.Delivery.Stored, status.Delivery.Refusals
		status.Pending = status.Delivery.Pending
	}
	return status
}

// engineABIOf names the one ABI the run issued. Every job carries the domain
// constant the server currently serves.
func engineABIOf(run BenchRun) string {
	for _, job := range run.Jobs {
		if job.EngineABI != "" {
			return job.EngineABI
		}
	}
	return d.ClientEngineABI
}

// benchAccumulator folds job indexes into one timing view.
type benchAccumulator struct {
	clientEngine []time.Duration
	server       []time.Duration
	matches      int
	mismatches   []int
	declined     int
	done         int
	reasons      map[string]int
}

func newBenchAccumulator() benchAccumulator {
	return benchAccumulator{reasons: map[string]int{}}
}

func (accumulator *benchAccumulator) addDelivery(index int, run BenchRun) {
	if run.Delivery == nil || index < 0 || index >= len(run.Delivery.Jobs) {
		return
	}
	job := run.Delivery.Jobs[index]
	if job.State == ClientUploadStateDeclined {
		accumulator.done++
		accumulator.declined++
		accumulator.reasons[string(job.DeclineReason)]++
		return
	}
	if job.State != ClientUploadStored && job.State != ClientUploadIdempotent {
		return
	}
	accumulator.done++
	if job.Matches {
		accumulator.matches++
	} else {
		accumulator.mismatches = append(accumulator.mismatches, index)
	}
	accumulator.clientEngine = append(accumulator.clientEngine, time.Duration(job.EngineMS)*time.Millisecond)
	accumulator.server = append(accumulator.server, time.Duration(job.Reference.WallMS)*time.Millisecond)
}

func (accumulator *benchAccumulator) fill(target *ClientBenchAggregate) {
	target.ClientEngine = d.BenchLatencyOf(accumulator.clientEngine)
	target.Server = d.BenchLatencyOf(accumulator.server)
	target.Matches = accumulator.matches
	target.Mismatches = len(accumulator.mismatches)
}

func (accumulator *benchAccumulator) mismatchIndexes() []int {
	if len(accumulator.mismatches) == 0 {
		return []int{}
	}
	return append([]int(nil), accumulator.mismatches...)
}

func (accumulator *benchAccumulator) declinedReasons() map[string]int {
	if len(accumulator.reasons) == 0 {
		return map[string]int{}
	}
	copied := make(map[string]int, len(accumulator.reasons))
	for reason, count := range accumulator.reasons {
		copied[reason] = count
	}
	return copied
}
