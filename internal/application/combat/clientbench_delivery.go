package combat

import (
	"context"
	"fmt"
	"time"

	d "gxb.local/backend/v2/internal/domain/combat"
	"gxb.local/backend/v2/internal/foundation/ids"
)

// The delivery-throughput bench (owner request 2026-12-08). The server issues
// synthetic MID 9901 jobs to one idle phone and measures the real upload path.
// A job exists only in this process store: UploadClientResult records its
// delivery here and never locks, stores or settles a combat row, so a bench run
// cannot award anything or move player progress. The store is dropped at
// restart and cleared by CleanupDelivery.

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
// resends (IDEMPOTENT).
type BenchDeliveryJob struct {
	Index      int
	AttemptID  ids.UUID
	Mode       d.ModeKey
	EngineABI  string
	CorpusID   string
	EngineMS   int64
	State      ClientUploadState
	Result     ClientUploadResult
	ReceivedAt time.Time
	StoredAt   time.Time
	Duplicates int
	report     []byte
}

func (job BenchDeliveryJob) reportHash() string { return d.ReportHash(job.report) }

// BenchDeliveryRequest is one MID 9901 request the server served for the run.
// RawBytes is the inflated JSON envelope, RequestBytes the HTTP body (the
// journal's request_bytes), LatencyMS the dispatch duration.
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
	IssuedAt time.Time
	Faults   d.BenchFaults
	Jobs     []BenchDeliveryJob
	Requests []BenchDeliveryRequest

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

// PlanClientBattleDelivery asks the delivery bench store for this chunk's
// fault plan. A service without the bench store serves the request normally.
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

// prepareDelivery is the delivery run's background half: read the settled
// samples, rebuild each job's prepared input and deliver the real MID 9901
// jobs. References are never resolved: a delivery run measures transport, not
// the engine's result.
func (service ClientBenchService) prepareDelivery(ctx context.Context, run *BenchRun, modes []d.ModeKey, jobs int) {
	perMode := (jobs + len(modes) - 1) / max(len(modes), 1)
	if perMode > d.BenchMaxPerMode {
		perMode = d.BenchMaxPerMode
	}
	samples, err := service.readSamples(ctx, run.Target.LogicalServerID, modes, perMode)
	if err != nil {
		service.failDeliveryPreparation(run.ID, err)
		return
	}
	snapshots, err := service.readSnapshots(ctx, samples)
	if err != nil {
		service.failDeliveryPreparation(run.ID, err)
		return
	}
	built, wire, truncated, failure := service.buildDeliveryJobs(run, modes, jobs, samples, snapshots)
	if failure != nil {
		service.failDeliveryPreparation(run.ID, failure)
		return
	}
	if len(built) == 0 {
		service.failDeliveryPreparation(run.ID, fmt.Errorf("%w: no settled sample serves a delivery job", d.ErrBenchInvalidRequest))
		return
	}
	issuedAt := service.now()
	if err = service.Runs.RegisterDelivery(run.ID, built, run.Delivery.Faults, issuedAt); err != nil {
		service.failDeliveryPreparation(run.ID, err)
		return
	}
	service.Runs.Update(run.ID, func(current *BenchRun) {
		current.Jobs, current.Wire, current.Truncated = built, wire, truncated
		current.State = d.BenchReady
		if current.Delivery != nil {
			current.Delivery.IssuedAt = issuedAt
		}
		for index := range current.Modes {
			current.Modes[index].NoSample = len(current.Modes[index].JobIndexes) == 0
		}
	})
	service.push(ctx, run.ID, run.Target, run.JIT, d.BenchKindDelivery, wire)
}

func (service ClientBenchService) failDeliveryPreparation(runID string, cause error) {
	service.Runs.Update(runID, func(current *BenchRun) {
		current.State, current.Failure = d.BenchFailed, cause.Error()
	})
}

// buildDeliveryJobs cycles the requested modes and their samples until it has
// the wanted count, minting one fresh synthetic attempt per job so no settled
// attempt is ever re-addressed. The prepared
// input is the server's canonical bytes, exactly as the timing bench sends it.
func (service ClientBenchService) buildDeliveryJobs(run *BenchRun, modes []d.ModeKey, wanted int, samples map[d.ModeKey][]BenchSample, snapshots map[string][]byte) ([]d.BenchJob, []BenchJobWire, bool, error) {
	jobs := make([]d.BenchJob, 0, wanted)
	wire := make([]BenchJobWire, 0, wanted)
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
			// a sample is reused with a fresh seed once a mode's settled samples run out
			sample := modeSamples[cursor%len(modeSamples)]
			payload, ok := snapshots[sample.SnapshotHash]
			if !ok {
				return nil, nil, false, fmt.Errorf("%w: snapshot %s", d.ErrIntegrity, sample.SnapshotHash)
			}
			snapshot, err := d.DecodeSnapshot(payload, sample.SnapshotHash)
			if err != nil {
				return nil, nil, false, err
			}
			prepared, err := service.Prepare.PrepareInput(snapshot)
			if err != nil {
				return nil, nil, false, err
			}
			seed, err := service.newSeed()
			if err != nil {
				return nil, nil, false, err
			}
			attemptID, err := ids.NewUUID()
			if err != nil {
				return nil, nil, false, err
			}
			index := len(jobs)
			job := d.BenchJob{
				AttemptID: attemptID, Mode: mode, EngineABI: d.ClientEngineABI, CorpusID: sample.RulesCorpusID,
				TransformID: prepared.TransformID, SnapshotHash: sample.SnapshotHash, PreparedInputHash: prepared.Hash,
				Seed: seed, DeadlineUnix: run.StartedAt.Add(time.Duration(BenchJobDeadlineSeconds) * time.Second).Unix(),
				BenchID: run.ID, Index: index,
			}
			if err = job.Validate(); err != nil {
				return nil, nil, false, err
			}
			jobs = append(jobs, job)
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
	return jobs, wire, len(jobs) < wanted, nil
}

// RegisterDelivery fills one run's delivery state and its attempt index. It
// refuses an unknown run or a job repeated across the run.
func (runs *ClientBenchRuns) RegisterDelivery(runID string, jobs []d.BenchJob, faults d.BenchFaults, issuedAt time.Time) error {
	runs.mutex.Lock()
	defer runs.mutex.Unlock()
	run, ok := runs.runs[runID]
	if !ok {
		return d.ErrBenchUnknownRun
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
// records its measurement. handled is false for an attempt that is not a
// delivery-bench job, so the caller takes the normal combat fence. A registered
// attempt is fenced to the run's target account, player and gameplay context;
// an identical resend answers IDEMPOTENT and a changed result conflicts.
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
	job.Result = upload.Result
	job.ReceivedAt = now.UTC()
	if upload.Result == ClientUploadDeclined {
		job.State = ClientUploadStateDeclined
		run.Delivery.refusals++
		return ClientUploadStateDeclined, true, nil
	}
	job.report = append(job.report[:0], upload.Report...)
	job.State = ClientUploadStored
	job.StoredAt = now.UTC()
	run.Delivery.stored++
	run.Delivery.lastStoredAt = now.UTC()
	return ClientUploadStored, true, nil
}

// PlanDeliveryRequest decides one chunk's fault for the run the attempts
// belong to. Bench is false when no attempt is a delivery-bench job or the
// attempts span runs.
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

// SetDeliveryOutboxDepth records the phone-reported maximum outbox depth, if a
// future phone reports it.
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

// BenchDeliveryStatus is the delivery mode's status block.
type BenchDeliveryStatus struct {
	IssuedAt              time.Time                    `json:"issued_at"`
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
	MaxOutboxDepth        *int64                       `json:"max_outbox_depth"`
	Complete              bool                         `json:"complete"`
}

// BenchDeliveryJobStatus is one job's row.
type BenchDeliveryJobStatus struct {
	Index           int       `json:"index"`
	AttemptID       string    `json:"attempt_id"`
	Mode            d.ModeKey `json:"mode"`
	EngineMS        int64     `json:"engine_ms"`
	State           string    `json:"state"`
	Result          string    `json:"result"`
	ReceivedAt      time.Time `json:"received_at"`
	TimeToArrivalMS int64     `json:"time_to_arrival_ms"`
	Duplicates      int       `json:"duplicates"`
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
		IssuedAt: state.IssuedAt, Faults: state.Faults, JobCount: len(state.Jobs), Stored: state.stored,
		Refusals: state.refusals, Duplicates: state.duplicates, Resends: state.resends,
		Pending: len(state.Jobs) - state.stored - state.refusals, RequestCount: len(state.Requests),
		MaxOutboxDepth: state.maxOutboxDepth, Jobs: make([]BenchDeliveryJobStatus, 0, len(state.Jobs)),
		Requests: make([]BenchDeliveryRequestStatus, 0, len(state.Requests)),
	}
	arrivals := make([]time.Duration, 0, len(state.Jobs))
	for index, job := range state.Jobs {
		row := BenchDeliveryJobStatus{
			Index: index, AttemptID: job.AttemptID.String(), Mode: job.Mode, EngineMS: job.EngineMS,
			State: string(job.State), Result: string(job.Result), ReceivedAt: job.ReceivedAt, Duplicates: job.Duplicates,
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
	if !state.IssuedAt.IsZero() && !state.lastStoredAt.IsZero() && state.lastStoredAt.After(state.IssuedAt) {
		wall := state.lastStoredAt.Sub(state.IssuedAt)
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
