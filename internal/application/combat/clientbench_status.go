package combat

import (
	"time"

	d "gxb.local/backend/v2/internal/domain/combat"
)

// Client bench status is the operator read's reply (CLIENT_BATTLE_ROUTE_V3 L2
// phase-timing harness, item 3): per mode and overall client and server
// timings, the sequential rates they imply, the client/server ratio and the
// outcome/report/draws/reseeds comparison against the server references.

// BenchServerCPUClock labels the reference CPU scope: the API process's own
// user plus system time, so unrelated work in this process is included. Isolated
// engine CPU would need a dedicated process.
const BenchServerCPUClock = "process (RUSAGE_SELF, includes other API work)"

// ClientBenchAggregate is one client/server timing view. Every row names the
// phase and the clock it measures: ClientEngine is the phone's battle run only,
// ClientWall the whole device call, Server the reference's battle run only on a
// warm VM, and ServerProcessCPU the API process CPU over that same run phase.
type ClientBenchAggregate struct {
	ClientEngine d.BenchLatency `json:"client_engine"`
	// ClientClock names the clock behind the phone's rows: "socket.gettime"
	// (wall), "os.clock" (phone process CPU), "unknown" without a label, or
	// "mixed" when the rows were measured with more than one clock.
	ClientClock string         `json:"client_clock"`
	ClientWall  d.BenchLatency `json:"client_wall"`
	Server      d.BenchLatency `json:"server"`
	// ServerProcessCPU is the reference run phase's process CPU and
	// ServerCPUClock says so; it is not a phone/server CPU comparison.
	ServerProcessCPU d.BenchLatency `json:"server_process_cpu"`
	ServerCPUClock   string         `json:"server_cpu_clock"`
	// Ratio is the median client engine duration over the median server run
	// duration; zero when the server has no sample. RatioBasis names both clocks
	// so a ratio between unlike clocks is never read as a CPU comparison.
	Ratio      float64 `json:"ratio"`
	RatioBasis string  `json:"ratio_basis"`
	Matches    int     `json:"matches"`
	Mismatches int     `json:"mismatches"`
}

// ClientBenchModeStatus is one mode's slice of a run.
type ClientBenchModeStatus struct {
	Mode             d.ModeKey      `json:"mode"`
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
// share. A run lives in process memory and resets at restart.
type ClientBenchStatus struct {
	BenchID        string    `json:"bench_id"`
	AccountID      string    `json:"account_id"`
	PlayerID       int64     `json:"player_id"`
	LogicalServer  int64     `json:"logical_server_id"`
	State          string    `json:"state"`
	ProcessLocal   bool      `json:"process_local"`
	ResetAtRestart time.Time `json:"reset_at_restart"`
	StartedAt      time.Time `json:"started_at"`
	PerMode        int       `json:"per_mode"`
	// JIT is the JIT state the start command requested from the phone.
	JIT string `json:"jit"`
	// DeviceJIT, JITVersion and Arch are what the phone's runtime actually
	// reported on its first upload: the observed jit.status(), jit.version and
	// jit.arch. They are empty until an upload arrives, and an old client sends
	// no version or architecture.
	DeviceJIT   string                  `json:"device_jit"`
	JITVersion  string                  `json:"jit_version"`
	Arch        string                  `json:"arch"`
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
	MismatchIndexes []int                 `json:"mismatch_indexes"`
	MismatchDetail  []ClientBenchMismatch `json:"mismatch_detail"`
	// EvidenceDir and Evidence name the mismatch evidence persisted outside the
	// process, so a restart does not lose the replay inputs.
	EvidenceDir string             `json:"evidence_dir,omitempty"`
	Evidence    []BenchEvidenceRef `json:"evidence"`
	// Delivery is present for a delivery-throughput run and absent for the
	// settled timing bench.
	Delivery *BenchDeliveryStatus `json:"delivery,omitempty"`
}

// ClientBenchMismatch shows one diverged job side by side, so a divergence can
// be traced to the outcome, the draw counters or only the report bytes.
type ClientBenchMismatch struct {
	Index         int       `json:"index"`
	ClientOutcome d.Outcome `json:"client_outcome"`
	ServerOutcome d.Outcome `json:"server_outcome"`
	ClientDraws   uint64    `json:"client_draws"`
	ServerDraws   uint64    `json:"server_draws"`
	ClientReseeds uint64    `json:"client_reseeds"`
	ServerReseeds uint64    `json:"server_reseeds"`
	ReportEqual   bool      `json:"report_equal"`
	// The report probe locates a report divergence: the client's optional
	// diagnostic chunks against the server's canonical bytes. Probe is false
	// for an old client that sent no diagnostic.
	Probe           bool   `json:"probe"`
	ClientBytes     int64  `json:"client_bytes"`
	ServerBytes     int64  `json:"server_bytes"`
	SelfTestOK      bool   `json:"self_test_ok"`
	FirstDiffChunk  int    `json:"first_diff_chunk"`
	FirstDiffOffset int64  `json:"first_diff_offset"`
	ServerExcerpt   string `json:"server_excerpt,omitempty"`
}

// Status answers one run's status read. Unknown process-local runs are
// refused, never invented.
func (service ClientBenchService) Status(benchID string) (ClientBenchStatus, error) {
	run, found := service.Runs.Get(benchID)
	if !found {
		return ClientBenchStatus{}, d.ErrBenchUnknownRun
	}
	status := buildClientBenchStatus(run, service.Runs.StartedAt())
	if service.Evidence.Configured() {
		status.EvidenceDir = service.Evidence.Directory(benchID)
	}
	status.Evidence = service.evidenceRefs(benchID)
	return status, nil
}

// buildClientBenchStatus is pure over one copied run, so CLI, GUI and tests
// share one implementation.
func buildClientBenchStatus(run BenchRun, resetAtRestart time.Time) ClientBenchStatus {
	status := ClientBenchStatus{
		BenchID: run.ID, AccountID: run.Target.AccountID, PlayerID: run.Target.PlayerID,
		LogicalServer: run.Target.LogicalServerID, State: string(run.State), ProcessLocal: true,
		ResetAtRestart: resetAtRestart, StartedAt: run.StartedAt, PerMode: run.PerMode, JIT: string(run.JIT),
		JobCount: len(run.Jobs), Sent: run.Sent, Truncated: run.Truncated, Failure: run.Failure, PushFailure: run.PushFailure,
		Modes: make([]ClientBenchModeStatus, 0, len(run.Modes)),
	}
	status.DeviceJIT, status.JITVersion, status.Arch = observedRuntimeLabels(run)
	for _, mode := range run.Modes {
		status.Modes = append(status.Modes, ClientBenchModeStatus{
			Mode: mode.Mode, NoSample: mode.NoSample, Jobs: len(mode.JobIndexes),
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
			accumulator.add(index, run)
			overall.add(index, run)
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
	status.MismatchDetail = make([]ClientBenchMismatch, 0, len(status.MismatchIndexes))
	for _, index := range status.MismatchIndexes {
		upload, reference := run.Results[index], run.References[index]
		diff := d.DiffBenchReport(reference, upload.ReportProbe)
		status.MismatchDetail = append(status.MismatchDetail, ClientBenchMismatch{
			Index: index, ClientOutcome: upload.Outcome, ServerOutcome: reference.Outcome,
			ClientDraws: upload.Draws, ServerDraws: reference.Draws, ClientReseeds: upload.Reseeds, ServerReseeds: reference.Reseeds,
			ReportEqual: upload.ReportSHA256 == reference.ReportSHA256,
			Probe:       diff.Probe, ClientBytes: diff.ClientBytes, ServerBytes: diff.ServerBytes, SelfTestOK: diff.SelfTestOK,
			FirstDiffChunk: diff.FirstDiffChunk, FirstDiffOffset: diff.FirstDiffOffset, ServerExcerpt: diff.ServerExcerpt,
		})
	}
	status.Done, status.Declined = overall.done, overall.declined
	status.Pending = max(min(run.Sent, len(run.Jobs))-overall.done, 0)
	status.Delivery = buildDeliveryStatus(run)
	if status.Delivery != nil {
		status.Done, status.Declined = status.Delivery.Stored, status.Delivery.Refusals
		status.Pending = status.Delivery.Pending
	}
	return status
}

// observedRuntimeLabels reports what the phone's runtime said on the first
// upload that arrived. One run runs on one device, so the first answer stands;
// an old client that sends no version or architecture answers empty strings.
func observedRuntimeLabels(run BenchRun) (string, string, string) {
	for index := 0; index < len(run.Jobs); index++ {
		upload, found := run.Results[index]
		if !found {
			continue
		}
		return string(upload.JIT), upload.JITVersion, upload.Arch
	}
	return "", "", ""
}

// benchAccumulator folds job indexes into one timing view.
type benchAccumulator struct {
	clientEngine []time.Duration
	clientWall   []time.Duration
	server       []time.Duration
	serverCPU    []time.Duration
	clientClocks map[d.BenchClockSource]bool
	matches      int
	mismatches   []int
	declined     int
	done         int
	reasons      map[string]int
}

func newBenchAccumulator() benchAccumulator {
	return benchAccumulator{reasons: map[string]int{}, clientClocks: map[d.BenchClockSource]bool{}}
}

func (accumulator *benchAccumulator) add(index int, run BenchRun) {
	if index < 0 || index >= len(run.Jobs) || index >= len(run.References) {
		return
	}
	upload, found := run.Results[index]
	if !found {
		return
	}
	accumulator.done++
	if upload.Result == d.BenchDeclined {
		accumulator.declined++
		accumulator.reasons[string(upload.DeclineReason)]++
		return
	}
	// A diverged battle still measured the phone and the server, so its
	// durations feed the distributions while the comparison records the
	// mismatch separately.
	if run.References[index].Matches(upload) {
		accumulator.matches++
	} else {
		accumulator.mismatches = append(accumulator.mismatches, index)
	}
	accumulator.clientClocks[upload.ClockSource] = true
	accumulator.clientEngine = append(accumulator.clientEngine, time.Duration(upload.EngineMS)*time.Millisecond)
	accumulator.clientWall = append(accumulator.clientWall, time.Duration(upload.WallMS)*time.Millisecond)
	accumulator.server = append(accumulator.server, time.Duration(run.References[index].WallMS)*time.Millisecond)
	accumulator.serverCPU = append(accumulator.serverCPU, time.Duration(run.References[index].ProcessCPUS)*time.Millisecond)
}

func (accumulator *benchAccumulator) fill(target *ClientBenchAggregate) {
	target.ClientEngine = d.BenchLatencyOf(accumulator.clientEngine)
	target.ClientWall = d.BenchLatencyOf(accumulator.clientWall)
	target.Server = d.BenchLatencyOf(accumulator.server)
	target.ServerProcessCPU = d.BenchLatencyOf(accumulator.serverCPU)
	target.ServerCPUClock = BenchServerCPUClock
	clock, mixed := accumulator.clientClockLabel()
	target.ClientClock = clock
	target.Matches = accumulator.matches
	target.Mismatches = len(accumulator.mismatches)
	if target.Server.MedianMS > 0 {
		target.RatioBasis = benchRatioBasis(target.ClientClock, mixed)
		if !mixed {
			target.Ratio = float64(target.ClientEngine.MedianMS) / float64(target.Server.MedianMS)
		}
	}
}

// clientClockLabel names the one clock behind the included uploads. Durations
// measured with different clocks are not one distribution, so they are
// "mixed" rather than borrowing the first sample's label.
func (accumulator *benchAccumulator) clientClockLabel() (string, bool) {
	if len(accumulator.clientClocks) > 1 {
		return "mixed", true
	}
	for source := range accumulator.clientClocks {
		if source == d.BenchClockUnknown {
			return "unknown", false
		}
		return string(source), false
	}
	return "unknown", false
}

// benchRatioBasis names the two clocks a ratio divides. os.clock is phone
// process CPU while the server row is run wall time, so that ratio is unlike;
// mixed uploads have no like-for-like ratio at all.
func benchRatioBasis(clock string, mixed bool) string {
	if mixed {
		return "unlike clocks: client clock mixed / server run wall"
	}
	switch d.BenchClockSource(clock) {
	case d.BenchClockWall:
		return "client socket.gettime wall / server run wall"
	case d.BenchClockCPU:
		return "unlike clocks: client os.clock CPU / server run wall"
	default:
		return "unlike clocks: client clock unknown / server run wall"
	}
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
