package combat

import (
	"fmt"
	"time"

	d "gxb.local/backend/v2/internal/domain/combat"
	"gxb.local/backend/v2/internal/foundation/ids"
)

// The one client bench (CLIENT_BENCH_V2, owner requirement 2026-12-08). The
// server issues synthetic MID 9901 jobs to one idle phone and measures the real
// upload path. A job exists only in this process store: UploadClientResult
// records its delivery here and never locks, stores or settles a combat row, so
// a bench run cannot award anything or move player progress. Finished runs are
// persisted as history by the run store.

const (
	// DeliveryFaultDropReply stores a chunk and answers a retryable failure so
	// the phone must resend it.
	DeliveryFaultDropReply = "drop_reply"
	// DeliveryFaultPartialAck acknowledges only the first half of a chunk.
	DeliveryFaultPartialAck = "partial_ack"
	// DeliveryFaultRetryableError refuses the whole chunk without storing it.
	DeliveryFaultRetryableError = "retryable_error"
)

// BenchDeliveryJob is one job's delivery measurement. ReceivedAt is the first
// STORED acknowledgement's server time; Duplicates counts later identical
// resends (IDEMPOTENT). Matches is the server reference comparison.
type BenchDeliveryJob struct {
	Index         int
	AttemptID     ids.UUID
	Mode          d.ModeKey
	EngineABI     string
	CorpusID      string
	EngineMS      int64
	WallMS        int64
	SetupMS       int64
	State         ClientUploadState
	Result        ClientUploadResult
	ReceivedAt    time.Time
	StoredAt      time.Time
	Duplicates    int
	Runs          int
	Matches       bool
	Outcome       d.Outcome
	Draws         uint64
	Reseeds       uint64
	ReportSHA256  string
	DeclineReason d.DeclineReason
	Reference     d.BenchReference
	report        []byte
}

func (job BenchDeliveryJob) reportHash() string { return d.ReportHash(job.report) }

// BenchDeliveryRequest is one MID 9901 request the server served for the run.
type BenchDeliveryRequest struct {
	Sequence     int
	ReceivedAt   time.Time
	Results      int
	RawBytes     int64
	RequestBytes int64
	LatencyMS    int64
	States       []string
	Fault        string
}

// BenchDeliveryState is one delivery run's process-local evidence.
type BenchDeliveryState struct {
	IssuedAt   time.Time
	FinishedAt time.Time
	Faults     d.BenchFaults
	Jobs       []BenchDeliveryJob
	Requests   []BenchDeliveryRequest

	requestIndex   int
	lastStoredAt   time.Time
	stored         int
	duplicates     int
	refusals       int
	resends        int
	maxOutboxDepth *int64
}

// BenchDeliveryBinding is the attempt-id index of the registered job.
type BenchDeliveryBinding struct {
	runID string
	index int
}

// DeliveryRequestPlan is the dispatcher's per-request fault decision.
type DeliveryRequestPlan struct {
	RunID    string
	Bench    bool
	Fault    string
	AckLimit int
}

// DeliveryRequestObservation is the request-level measurement the dispatcher
// reports after serving one MID 9901 chunk.
type DeliveryRequestObservation struct {
	ReceivedAt   time.Time
	RawBytes     int64
	RequestBytes int64
	Latency      time.Duration
	Results      int
	States       []string
	Fault        string
}

// PlanClientBattleDelivery asks the bench store for this chunk's fault plan. A
// service without the bench store serves the request normally.
func (s Service) PlanClientBattleDelivery(attemptIDs []ids.UUID) (DeliveryRequestPlan, bool) {
	if s.Bench == nil {
		return DeliveryRequestPlan{}, false
	}
	return s.Bench.PlanDeliveryRequest(attemptIDs)
}

// RecordClientBattleDelivery files one served chunk's measurement.
func (s Service) RecordClientBattleDelivery(plan DeliveryRequestPlan, observation DeliveryRequestObservation) {
	if s.Bench == nil {
		return
	}
	s.Bench.RecordDeliveryRequest(plan, observation)
}

// buildDeliveryJobs cycles the requested modes, minting one fresh synthetic
// attempt per job so no settled attempt is ever re-addressed, and resolves the
// server reference of the same prepared input and seed. A mode with fewer
// samples than jobs repeats its sample; the attempt id is fresh each time.
func (service ClientBenchService) buildDeliveryJobs(run *BenchRun, modes []d.ModeKey, wanted int, samples map[d.ModeKey][]BenchSample, snapshots map[string][]byte, resolver BenchReferenceResolver) ([]d.BenchJob, []BenchJobWire, []d.BenchReference, bool, error) {
	jobs := make([]d.BenchJob, 0, wanted)
	wire := make([]BenchJobWire, 0, wanted)
	references := make([]d.BenchReference, 0, wanted)
	byMode := make(map[d.ModeKey][]int, len(modes))
	cursors := make(map[d.ModeKey]int, len(modes))
	for len(jobs) < wanted {
		added := false
		for _, mode := range modes {
			if len(jobs) >= wanted {
				break
			}
			modeSamples := samples[mode]
			if len(modeSamples) == 0 {
				continue
			}
			cursor := cursors[mode]
			cursors[mode] = cursor + 1
			sample := modeSamples[cursor%len(modeSamples)]
			payload, ok := snapshots[sample.SnapshotHash]
			if !ok {
				return nil, nil, nil, false, fmt.Errorf("%w: snapshot %s", d.ErrIntegrity, sample.SnapshotHash)
			}
			snapshot, err := d.DecodeSnapshot(payload, sample.SnapshotHash)
			if err != nil {
				return nil, nil, nil, false, err
			}
			prepared, err := service.Prepare.PrepareInput(snapshot)
			if err != nil {
				return nil, nil, nil, false, err
			}
			seed, err := service.newSeed()
			if err != nil {
				return nil, nil, nil, false, err
			}
			attemptID, err := ids.NewUUID()
			if err != nil {
				return nil, nil, nil, false, err
			}
			index := len(jobs)
			job := d.BenchJob{
				AttemptID: attemptID, Mode: mode, EngineABI: d.ClientEngineABI, CorpusID: sample.RulesCorpusID,
				TransformID: prepared.TransformID, SnapshotHash: sample.SnapshotHash, PreparedInputHash: prepared.Hash,
				Seed: seed, DeadlineUnix: run.StartedAt.Add(time.Duration(BenchJobDeadlineSeconds) * time.Second).Unix(),
				BenchID: run.ID, Index: index,
			}
			if err = job.Validate(); err != nil {
				return nil, nil, nil, false, err
			}
			reference, err := resolver.Resolve(prepared.Canonical, seed)
			if err != nil {
				return nil, nil, nil, false, fmt.Errorf("%w: reference for %s: %v", d.ErrResolverPermanent, mode, err)
			}
			jobs = append(jobs, job)
			references = append(references, reference)
			wire = append(wire, benchJobWire(job, prepared.Canonical))
			byMode[mode] = append(byMode[mode], index)
			added = true
		}
		if !added {
			break
		}
	}
	service.Runs.Update(run.ID, func(current *BenchRun) {
		for index := range current.Modes {
			current.Modes[index].JobIndexes = byMode[current.Modes[index].Mode]
		}
	})
	return jobs, wire, references, len(jobs) < wanted, nil
}

// RegisterDelivery fills one run's delivery state, its attempt index and each
// job's server reference. It refuses an unknown run or a job repeated across
// the run.
func (runs *ClientBenchRuns) RegisterDelivery(runID string, jobs []d.BenchJob, references []d.BenchReference, faults d.BenchFaults, issuedAt time.Time) error {
	runs.mutex.Lock()
	defer runs.mutex.Unlock()
	run, ok := runs.runs[runID]
	if !ok {
		return d.ErrBenchUnknownRun
	}
	if len(references) != len(jobs) {
		return d.ErrInvalid
	}
	if run.Delivery == nil {
		run.Delivery = &BenchDeliveryState{}
	}
	state := run.Delivery
	state.Faults = faults
	state.IssuedAt = issuedAt.UTC()
	state.Jobs = make([]BenchDeliveryJob, len(jobs))
	if runs.delivery == nil {
		runs.delivery = make(map[ids.UUID]BenchDeliveryBinding, len(jobs))
	}
	for index, job := range jobs {
		if _, seen := runs.delivery[job.AttemptID]; seen {
			return fmt.Errorf("%w: attempt %s repeats", d.ErrBenchInvalidRequest, job.AttemptID)
		}
		state.Jobs[index] = BenchDeliveryJob{
			Index: index, AttemptID: job.AttemptID, Mode: job.Mode, EngineABI: job.EngineABI, CorpusID: job.CorpusID,
			Reference: references[index],
		}
		runs.delivery[job.AttemptID] = BenchDeliveryBinding{runID: runID, index: index}
	}
	return nil
}

// deliveryBinding finds the run a registered bench attempt belongs to.
func (runs *ClientBenchRuns) deliveryBinding(attemptID ids.UUID) (string, int, bool) {
	binding, found := runs.delivery[attemptID]
	return binding.runID, binding.index, found
}

// RecordDelivery accepts one MID 9901 entry for a registered bench attempt and
// records its measurement. handled is false for an attempt that is not a bench
// job, so the caller takes the normal combat fence. A registered attempt is
// fenced to the run's target account, player and gameplay context; an identical
// resend answers IDEMPOTENT and a changed result conflicts. A diverged result
// keeps its replay evidence, and the last result persists the run's history.
func (runs *ClientBenchRuns) RecordDelivery(accountID string, playerID int64, contextID string, upload ClientUpload, now time.Time) (ClientUploadState, bool, error) {
	if runs == nil {
		return "", false, nil
	}
	runs.mutex.Lock()
	defer runs.mutex.Unlock()
	runID, index, found := runs.deliveryBinding(upload.AttemptID)
	if !found {
		return "", false, nil
	}
	run, ok := runs.runs[runID]
	if !ok || run.Delivery == nil {
		return "", true, d.ErrBenchUnknownRun
	}
	if run.Target.AccountID != accountID || run.Target.PlayerID != playerID || run.Target.ContextID != contextID {
		return "", true, d.ErrBenchForbidden
	}
	if index < 0 || index >= len(run.Delivery.Jobs) {
		return "", true, d.ErrBenchJobUnknown
	}
	job := &run.Delivery.Jobs[index]
	if job.State == ClientUploadStored || job.State == ClientUploadIdempotent {
		if upload.Result != ClientUploadUploaded || upload.EngineABI != job.EngineABI ||
			upload.CorpusID != job.CorpusID || d.ReportHash(upload.Report) != job.reportHash() {
			return "", true, fmt.Errorf("%w: attempt %s already holds a different result", ErrClientBattleConflict, upload.AttemptID)
		}
		job.Duplicates++
		run.Delivery.duplicates++
		return ClientUploadIdempotent, true, nil
	}
	if upload.EngineABI != job.EngineABI || upload.CorpusID != job.CorpusID {
		return "", true, fmt.Errorf("%w: engine_abi or corpus_id does not match the issued bench job", ErrClientBattleInvalid)
	}
	job.EngineMS = upload.EngineMS
	job.WallMS = upload.WallMS
	job.SetupMS = upload.SetupMS
	job.Result = upload.Result
	job.ReceivedAt = now.UTC()
	if upload.Result == ClientUploadDeclined {
		job.State = ClientUploadStateDeclined
		job.DeclineReason = upload.DeclineReason
		run.Delivery.refusals++
		runs.finishDeliveryLocked(run, now)
		return ClientUploadStateDeclined, true, nil
	}
	job.report = append(job.report[:0], upload.Report...)
	job.ReportSHA256 = d.ReportHash(upload.Report)
	job.Outcome = upload.Outcome
	job.Draws = upload.Draws
	job.Reseeds = upload.Reseeds
	job.State = ClientUploadStored
	job.StoredAt = now.UTC()
	job.Matches = job.Reference.Matches(upload.Outcome, job.ReportSHA256, upload.Draws, upload.Reseeds, true)
	run.Delivery.stored++
	run.Delivery.lastStoredAt = now.UTC()
	if !job.Matches {
		runs.writeEvidenceLocked(run, index)
	}
	runs.finishDeliveryLocked(run, now)
	return ClientUploadStored, true, nil
}

// writeEvidenceLocked persists one diverged job's replay inputs and both
// reports. A write failure is visible to the operator as a missing evidence
// file, never as a failed delivery (the result itself is stored).
func (runs *ClientBenchRuns) writeEvidenceLocked(run *BenchRun, index int) {
	if !runs.Evidence.Configured() || index < 0 || index >= len(run.Wire) {
		return
	}
	job := run.Delivery.Jobs[index]
	wire := run.Wire[index]
	phoneReport := string(job.report)
	_ = runs.Evidence.Write(BenchEvidence{
		BenchID: run.ID, JobIndex: index, AttemptID: wire.AttemptID, Mode: string(wire.Mode),
		EngineABI: wire.EngineABI, Seed: wire.Stream.Seed,
		PreparedInput: append([]byte(nil), wire.PreparedInput...),
		ServerReport:  string(job.Reference.Report), ServerReportSHA256: job.Reference.ReportSHA256,
		PhoneReport: &phoneReport, PhoneReportSHA256: job.ReportSHA256,
		ClientOutcome: job.Outcome, ServerOutcome: job.Reference.Outcome,
		ClientDraws: job.Draws, ServerDraws: job.Reference.Draws,
		ClientReseeds: job.Reseeds, ServerReseeds: job.Reference.Reseeds,
	})
}

// finishDeliveryLocked marks a run complete once every issued job has a stored
// or declined result and persists its history record.
func (runs *ClientBenchRuns) finishDeliveryLocked(run *BenchRun, now time.Time) {
	state := run.Delivery
	if state == nil || len(state.Jobs) == 0 {
		return
	}
	if state.stored+state.refusals < len(state.Jobs) {
		return
	}
	if state.FinishedAt.IsZero() {
		state.FinishedAt = now.UTC()
		run.FinishedAt = state.FinishedAt
	}
	run.State = d.BenchDone
	runs.persistLocked(run)
}

// RecordSummary stores the phone's run counts and outbox depth.
func (runs *ClientBenchRuns) RecordSummary(accountID string, summary d.BenchSummary) error {
	if runs == nil {
		return d.ErrBenchUnknownRun
	}
	if err := summary.Validate(); err != nil {
		return err
	}
	runs.mutex.Lock()
	defer runs.mutex.Unlock()
	run, ok := runs.runs[summary.BenchID]
	if !ok || run.Delivery == nil {
		return d.ErrBenchUnknownRun
	}
	if run.Target.AccountID != accountID {
		return d.ErrBenchForbidden
	}
	depth := summary.MaxOutboxDepth
	run.Delivery.maxOutboxDepth = &depth
	for _, row := range summary.Runs {
		runID, index, found := runs.deliveryBinding(row.AttemptID)
		if !found || runID != run.ID || index < 0 || index >= len(run.Delivery.Jobs) {
			continue
		}
		run.Delivery.Jobs[index].Runs = row.Runs
	}
	if !run.FinishedAt.IsZero() {
		runs.persistLocked(run)
	}
	return nil
}

// PlanDeliveryRequest decides one chunk's fault for the run the attempts
// belong to. Bench is false when no attempt is a bench job or the attempts
// span runs.
func (runs *ClientBenchRuns) PlanDeliveryRequest(attemptIDs []ids.UUID) (DeliveryRequestPlan, bool) {
	if runs == nil || len(attemptIDs) == 0 {
		return DeliveryRequestPlan{}, false
	}
	runs.mutex.Lock()
	defer runs.mutex.Unlock()
	runID, _, found := runs.deliveryBinding(attemptIDs[0])
	if !found {
		return DeliveryRequestPlan{}, false
	}
	for _, attemptID := range attemptIDs[1:] {
		otherRun, _, ok := runs.deliveryBinding(attemptID)
		if !ok || otherRun != runID {
			return DeliveryRequestPlan{}, false
		}
	}
	run, ok := runs.runs[runID]
	if !ok || run.Delivery == nil {
		return DeliveryRequestPlan{}, false
	}
	run.Delivery.requestIndex++
	sequence := run.Delivery.requestIndex
	faults := run.Delivery.Faults
	plan := DeliveryRequestPlan{RunID: runID, Bench: true}
	switch {
	case faults.RetryableErrorEvery > 0 && sequence%faults.RetryableErrorEvery == 0:
		plan.Fault = DeliveryFaultRetryableError
	case faults.PartialAckEvery > 0 && sequence%faults.PartialAckEvery == 0:
		plan.Fault = DeliveryFaultPartialAck
		plan.AckLimit = max(1, (len(attemptIDs)+1)/2)
	case faults.DropReplyEvery > 0 && sequence%faults.DropReplyEvery == 0:
		plan.Fault = DeliveryFaultDropReply
	}
	return plan, true
}

// RecordDeliveryRequest appends one served chunk's measurement to its run.
func (runs *ClientBenchRuns) RecordDeliveryRequest(plan DeliveryRequestPlan, observation DeliveryRequestObservation) {
	if runs == nil || !plan.Bench || plan.RunID == "" {
		return
	}
	runs.mutex.Lock()
	defer runs.mutex.Unlock()
	run, ok := runs.runs[plan.RunID]
	if !ok || run.Delivery == nil {
		return
	}
	state := run.Delivery
	state.Requests = append(state.Requests, BenchDeliveryRequest{
		Sequence: len(state.Requests) + 1, ReceivedAt: observation.ReceivedAt.UTC(), Results: observation.Results,
		RawBytes: observation.RawBytes, RequestBytes: observation.RequestBytes, LatencyMS: observation.Latency.Milliseconds(),
		States: append([]string(nil), observation.States...), Fault: plan.Fault,
	})
	for _, entryState := range observation.States {
		if entryState == string(ClientUploadIdempotent) {
			state.resends++
			return
		}
	}
}

// SetDeliveryOutboxDepth records the phone-reported maximum outbox depth.
func (runs *ClientBenchRuns) SetDeliveryOutboxDepth(runID string, depth int64) bool {
	if runs == nil || depth < 0 {
		return false
	}
	runs.mutex.Lock()
	defer runs.mutex.Unlock()
	run, ok := runs.runs[runID]
	if !ok || run.Delivery == nil {
		return false
	}
	value := depth
	run.Delivery.maxOutboxDepth = &value
	return true
}

// CleanupDelivery drops one run's delivery rows, so a finished bench leaves no
// attempt binding behind. It reports whether the run was known.
func (runs *ClientBenchRuns) CleanupDelivery(runID string) bool {
	if runs == nil {
		return false
	}
	runs.mutex.Lock()
	defer runs.mutex.Unlock()
	run, ok := runs.runs[runID]
	if !ok || run.Delivery == nil {
		return false
	}
	for _, job := range run.Delivery.Jobs {
		delete(runs.delivery, job.AttemptID)
	}
	run.Delivery = nil
	return true
}

// ExpireIfTimedOut fails a ready run whose last job deadline passed with
// results still missing, and persists it, so a phone that never answered is a
// finished history row instead of a forever-pending run.
func (runs *ClientBenchRuns) ExpireIfTimedOut(runID string, now time.Time) {
	if runs == nil {
		return
	}
	runs.mutex.Lock()
	defer runs.mutex.Unlock()
	run, ok := runs.runs[runID]
	if !ok || run.Delivery == nil || run.State != d.BenchReady {
		return
	}
	if run.Delivery.stored+run.Delivery.refusals >= len(run.Delivery.Jobs) {
		return
	}
	latest := int64(0)
	for _, job := range run.Jobs {
		if job.DeadlineUnix > latest {
			latest = job.DeadlineUnix
		}
	}
	if latest == 0 || now.Unix() <= latest {
		return
	}
	run.State = d.BenchTimedOut
	run.Failure = "timed out waiting for the phone"
	run.FinishedAt = now.UTC()
	runs.persistLocked(run)
}

// BenchDeliveryStatus is the delivery mode's status block.
type BenchDeliveryStatus struct {
	IssuedAt              time.Time                    `json:"issued_at"`
	FinishedAt            time.Time                    `json:"finished_at"`
	Faults                d.BenchFaults                `json:"faults"`
	Jobs                  []BenchDeliveryJobStatus     `json:"jobs"`
	Requests              []BenchDeliveryRequestStatus `json:"requests"`
	JobCount              int                          `json:"job_count"`
	Stored                int                          `json:"stored"`
	Refusals              int                          `json:"refusals"`
	Duplicates            int                          `json:"duplicates"`
	Resends               int                          `json:"resends"`
	Pending               int                          `json:"pending"`
	RequestCount          int                          `json:"request_count"`
	MeanResultsPerRequest float64                      `json:"mean_results_per_request"`
	TotalWallMS           int64                        `json:"total_wall_ms"`
	ResultsPerSecond      float64                      `json:"results_per_second"`
	TimeToArrival         d.BenchLatency               `json:"time_to_arrival"`
	// PhoneWall, PhoneSetup, OutsideEngine and Gap are the V6 timing view the
	// run summary reads. Each is empty when the phone sent no wall_ms.
	PhoneWall      d.BenchLatency `json:"phone_wall"`
	PhoneSetup     d.BenchLatency `json:"phone_setup"`
	OutsideEngine  d.BenchLatency `json:"outside_engine"`
	Gap            d.BenchLatency `json:"gap"`
	MaxOutboxDepth *int64         `json:"max_outbox_depth"`
	Matches        int            `json:"matches"`
	Diverged       int            `json:"diverged"`
	Complete       bool           `json:"complete"`
}

// BenchDeliveryJobStatus is one job's row.
type BenchDeliveryJobStatus struct {
	Index           int             `json:"index"`
	AttemptID       string          `json:"attempt_id"`
	Mode            d.ModeKey       `json:"mode"`
	EngineABI       string          `json:"engine_abi"`
	EngineMS        int64           `json:"engine_ms"`
	WallMS          int64           `json:"wall_ms"`
	SetupMS         int64           `json:"setup_ms"`
	ServerMS        int64           `json:"server_ms"`
	GapMS           int64           `json:"gap_ms"`
	State           string          `json:"state"`
	Result          string          `json:"result"`
	ReceivedAt      time.Time       `json:"received_at"`
	TimeToArrivalMS int64           `json:"time_to_arrival_ms"`
	Duplicates      int             `json:"duplicates"`
	Runs            int             `json:"runs"`
	Matches         bool            `json:"matches"`
	Outcome         d.Outcome       `json:"outcome"`
	Draws           uint64          `json:"draws"`
	Reseeds         uint64          `json:"reseeds"`
	ReportSHA256    string          `json:"report_sha256"`
	DeclineReason   d.DeclineReason `json:"decline_reason,omitempty"`
}

// BenchDeliveryRequestStatus is one 9901 request's row.
type BenchDeliveryRequestStatus struct {
	Sequence     int       `json:"sequence"`
	ReceivedAt   time.Time `json:"received_at"`
	Results      int       `json:"results"`
	RawBytes     int64     `json:"raw_bytes"`
	RequestBytes int64     `json:"request_bytes"`
	LatencyMS    int64     `json:"latency_ms"`
	States       []string  `json:"states"`
	Fault        string    `json:"fault,omitempty"`
}

// buildDeliveryStatus is pure over one copied run's delivery state.
func buildDeliveryStatus(run BenchRun) *BenchDeliveryStatus {
	state := run.Delivery
	if state == nil {
		return nil
	}
	status := &BenchDeliveryStatus{
		IssuedAt: state.IssuedAt, FinishedAt: state.FinishedAt, Faults: state.Faults,
		JobCount: len(state.Jobs), Stored: state.stored,
		Refusals: state.refusals, Duplicates: state.duplicates, Resends: state.resends,
		Pending: len(state.Jobs) - state.stored - state.refusals, RequestCount: len(state.Requests),
		MaxOutboxDepth: state.maxOutboxDepth, Jobs: make([]BenchDeliveryJobStatus, 0, len(state.Jobs)),
		Requests: make([]BenchDeliveryRequestStatus, 0, len(state.Requests)),
	}
	arrivals := make([]time.Duration, 0, len(state.Jobs))
	phoneWall := make([]time.Duration, 0, len(state.Jobs))
	phoneSetup := make([]time.Duration, 0, len(state.Jobs))
	outsideEngine := make([]time.Duration, 0, len(state.Jobs))
	gaps := make([]time.Duration, 0, len(state.Jobs))
	var previousStoredAt time.Time
	for index, job := range state.Jobs {
		row := BenchDeliveryJobStatus{
			Index: index, AttemptID: job.AttemptID.String(), Mode: job.Mode, EngineABI: job.EngineABI,
			EngineMS: job.EngineMS, WallMS: job.WallMS, SetupMS: job.SetupMS, ServerMS: job.Reference.WallMS,
			State: string(job.State), Result: string(job.Result), ReceivedAt: job.ReceivedAt,
			Duplicates: job.Duplicates, Runs: job.Runs, Matches: job.Matches, Outcome: job.Outcome,
			Draws: job.Draws, Reseeds: job.Reseeds, ReportSHA256: job.ReportSHA256, DeclineReason: job.DeclineReason,
		}
		if job.State == ClientUploadStored || job.State == ClientUploadIdempotent {
			row.Matches = job.Matches
			if job.Matches {
				status.Matches++
			} else {
				status.Diverged++
			}
			if !previousStoredAt.IsZero() && job.ReceivedAt.After(previousStoredAt) {
				gap := job.ReceivedAt.Sub(previousStoredAt)
				row.GapMS = gap.Milliseconds()
				gaps = append(gaps, gap)
			}
			previousStoredAt = job.StoredAt
			if previousStoredAt.IsZero() {
				previousStoredAt = job.ReceivedAt
			}
			if job.WallMS > 0 {
				wall := time.Duration(job.WallMS) * time.Millisecond
				setup := time.Duration(job.SetupMS) * time.Millisecond
				outside := wall - time.Duration(job.EngineMS)*time.Millisecond - setup
				phoneWall = append(phoneWall, wall)
				phoneSetup = append(phoneSetup, setup)
				outsideEngine = append(outsideEngine, max(outside, 0))
			}
		}
		if !job.ReceivedAt.IsZero() && job.ReceivedAt.After(state.IssuedAt) {
			arrival := job.ReceivedAt.Sub(state.IssuedAt)
			row.TimeToArrivalMS = arrival.Milliseconds()
			arrivals = append(arrivals, arrival)
		}
		status.Jobs = append(status.Jobs, row)
	}
	if status.Pending < 0 {
		status.Pending = 0
	}
	for _, request := range state.Requests {
		status.Requests = append(status.Requests, BenchDeliveryRequestStatus{
			Sequence: request.Sequence, ReceivedAt: request.ReceivedAt, Results: request.Results,
			RawBytes: request.RawBytes, RequestBytes: request.RequestBytes, LatencyMS: request.LatencyMS,
			States: append([]string(nil), request.States...), Fault: request.Fault,
		})
	}
	if status.RequestCount > 0 {
		status.MeanResultsPerRequest = float64(totalDeliveryResults(state.Requests)) / float64(status.RequestCount)
	}
	status.TimeToArrival = d.BenchLatencyOf(arrivals)
	status.PhoneWall = d.BenchLatencyOf(phoneWall)
	status.PhoneSetup = d.BenchLatencyOf(phoneSetup)
	status.OutsideEngine = d.BenchLatencyOf(outsideEngine)
	status.Gap = d.BenchLatencyOf(gaps)
	end := state.lastStoredAt
	if !state.FinishedAt.IsZero() {
		end = state.FinishedAt
	}
	if !state.IssuedAt.IsZero() && !end.IsZero() && end.After(state.IssuedAt) {
		wall := end.Sub(state.IssuedAt)
		status.TotalWallMS = wall.Milliseconds()
		if wall > 0 {
			status.ResultsPerSecond = float64(state.stored) / wall.Seconds()
		}
	}
	status.Complete = status.Pending == 0 && status.JobCount > 0
	return status
}

func totalDeliveryResults(requests []BenchDeliveryRequest) int {
	total := 0
	for _, request := range requests {
		total += request.Results
	}
	return total
}
