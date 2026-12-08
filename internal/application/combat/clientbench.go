package combat

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	d "gxb.local/backend/v2/internal/domain/combat"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/clock"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/policy"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// The L2 phase-timing harness (CLIENT_BATTLE_ROUTE_V3 L2, owner request
// 2026-12-01). A bench run replays settled inputs on one idle phone and on the
// server and compares the two. It never starts, resolves or settles an attempt.

// BenchMaxRuns bounds the process-local run store; the oldest run leaves when a
// new one arrives. A run is a harness session, not durable evidence.
const BenchMaxRuns = 4

// BenchJobDeadlineSeconds pins the job deadline past the reference warm-up and
// one sequential phone run. The harness never expires a bench job; the field
// keeps ruling 7's job shape, which the device facade forwards to the engine.
const BenchJobDeadlineSeconds int64 = 30 * 60

// BenchSample is one settled attempt the harness replays: the frozen snapshot
// the job's prepared input is rebuilt from.
type BenchSample struct {
	AttemptID     ids.UUID
	SnapshotHash  string
	RulesCorpusID string
}

// BenchSampleStore reads the newest settled attempts of one mode family on one
// logical server and the frozen snapshots they name. combatstore.Store
// implements it; every read is bounded by perMode. An owner-scoped mode reads
// by the logical server that owns the attempt actor (H6); every other mode
// reads by its "server:<id>" authority scope.
type BenchSampleStore interface {
	BenchSettledAttemptsTx(context.Context, tx.Queryer, string, string, int) ([]BenchSample, error)
	BenchSettledAttemptsByOwnerTx(context.Context, tx.Queryer, string, int64, int) ([]BenchSample, error)
	ReadSnapshotTx(context.Context, tx.Queryer, string) ([]byte, error)
}

// BenchReferenceResolver runs the harness's server reference for one prepared
// job. One resolver serves one run so the corpus warm-up is paid once; Close
// drops the warmed VM.
type BenchReferenceResolver interface {
	Resolve(prepared json.RawMessage, seed [6]uint32) (d.BenchReference, error)
	Close()
}

// BenchReferenceFactory opens one reference resolver per run.
type BenchReferenceFactory interface {
	NewRun() (BenchReferenceResolver, error)
}

// BenchTarget is the account a run measures and the live session it pushes to.
type BenchTarget struct {
	AccountID       string
	PlayerID        int64
	LogicalServerID int64
	// ContextID is the live session's gameplay context. The delivery bench's
	// synthetic jobs are fenced to it like any other upload.
	ContextID string
}

// Online reports a target the realtime process resolved to a live session.
func (target BenchTarget) Online() bool {
	return target.AccountID != "" && target.PlayerID > 0 && target.LogicalServerID > 0
}

// BenchStreamWire is ruling 7's pinned stream block.
type BenchStreamWire struct {
	Policy string    `json:"policy"`
	Seed   [6]uint32 `json:"seed"`
}

// BenchJobWire is exactly the job a phone receives: ruling 7's fields plus the
// harness's bench id and index. prepared_input is the canonical transformed
// input, never rebuilt on the phone.
type BenchJobWire struct {
	AttemptID         string          `json:"attempt_id"`
	Mode              string          `json:"mode"`
	EngineABI         string          `json:"engine_abi"`
	CorpusID          string          `json:"corpus_id"`
	TransformID       string          `json:"transform_id"`
	SnapshotHash      string          `json:"snapshot_hash"`
	PreparedInputHash string          `json:"prepared_input_hash"`
	PreparedInput     json.RawMessage `json:"prepared_input"`
	Stream            BenchStreamWire `json:"stream"`
	DeadlineUnix      int64           `json:"deadline_unix"`
	BenchID           string          `json:"bench_id"`
	JobIndex          int             `json:"job_index"`
}

// BenchPush is one delivery batch, at most d.BenchBatchSize jobs. Kind is
// "delivery" for the MID 9901 throughput mode and empty for the timing bench.
type BenchPush struct {
	BenchID string         `json:"bench_id"`
	JIT     d.BenchJIT     `json:"jit"`
	Kind    string         `json:"kind,omitempty"`
	Total   int            `json:"total_jobs,omitempty"`
	Jobs    []BenchJobWire `json:"jobs"`
}

// BenchDelivery is the harness channel to the realtime poll: it reports the
// account's live poll session and publishes one MID 9902 push to it.
type BenchDelivery interface {
	Target(ctx context.Context, accountID string) (BenchTarget, bool, error)
	Push(ctx context.Context, target BenchTarget, push BenchPush) error
}

// BenchModeRun is one requested mode's sample and its job indexes.
type BenchModeRun struct {
	Mode       d.ModeKey
	NoSample   bool
	JobIndexes []int
}

// BenchRun is one process-local run. Results and references are aligned to the
// wire jobs by index.
type BenchRun struct {
	ID          string
	Target      BenchTarget
	PerMode     int
	JIT         d.BenchJIT
	State       d.BenchRunState
	StartedAt   time.Time
	Failure     string
	Truncated   bool
	Modes       []BenchModeRun
	Jobs        []d.BenchJob
	Wire        []BenchJobWire
	References  []d.BenchReference
	Results     map[int]d.BenchUpload
	Sent        int
	PushFailure string
	// Delivery is set for a delivery-throughput run and nil for the settled
	// timing bench.
	Delivery *BenchDeliveryState
}

// ClientBenchRuns is the bounded process-local store. Lost on restart, which
// the status read labels; nothing in a run is durable evidence.
type ClientBenchRuns struct {
	mutex     sync.Mutex
	startedAt time.Time
	runs      map[string]*BenchRun
	order     []string
	reports   map[benchReportKey]*benchReportBuffer
	delivery  map[ids.UUID]BenchDeliveryBinding
}

type benchReportKey struct {
	benchID  string
	jobIndex int
}

type benchReportBuffer struct {
	bytes        int64
	reportSHA256 string
	chunks       [][]byte
	received     []bool
}

// NewClientBenchRuns starts one process's empty store.
func NewClientBenchRuns(startedAt time.Time) *ClientBenchRuns {
	return &ClientBenchRuns{
		startedAt: startedAt.UTC(), runs: make(map[string]*BenchRun, BenchMaxRuns),
		reports: make(map[benchReportKey]*benchReportBuffer), delivery: make(map[ids.UUID]BenchDeliveryBinding),
	}
}

// StartedAt is the process start the status read calls "reset at restart".
func (runs *ClientBenchRuns) StartedAt() time.Time {
	if runs == nil {
		return time.Time{}
	}
	runs.mutex.Lock()
	defer runs.mutex.Unlock()
	return runs.startedAt
}

// Create stores a new run, evicting the oldest when the store is full.
func (runs *ClientBenchRuns) Create(run *BenchRun) {
	if runs == nil || run == nil {
		return
	}
	runs.mutex.Lock()
	defer runs.mutex.Unlock()
	for len(runs.order) >= BenchMaxRuns {
		oldest := runs.order[0]
		runs.order = runs.order[1:]
		if evicted, found := runs.runs[oldest]; found && evicted.Delivery != nil {
			for _, job := range evicted.Delivery.Jobs {
				delete(runs.delivery, job.AttemptID)
			}
		}
		delete(runs.runs, oldest)
	}
	runs.runs[run.ID] = run
	runs.order = append(runs.order, run.ID)
}

// Get returns a deep copy so a reader never races the preparing goroutine.
func (runs *ClientBenchRuns) Get(id string) (BenchRun, bool) {
	if runs == nil {
		return BenchRun{}, false
	}
	runs.mutex.Lock()
	defer runs.mutex.Unlock()
	run, ok := runs.runs[id]
	if !ok {
		return BenchRun{}, false
	}
	return copyBenchRun(run), true
}

// LatestPerMode answers, per mode, the newest process-local run that recorded
// at least one result for it. It is evidence for the operator page, never a
// qualification gate.
// shortcut: the last bench result per mode is process-local and resets at restart, upgrade to a durable bench history when an operator needs it across restarts.
func (runs *ClientBenchRuns) LatestPerMode() []RouteBenchModeResult {
	if runs == nil {
		return []RouteBenchModeResult{}
	}
	runs.mutex.Lock()
	order := append([]string(nil), runs.order...)
	runs.mutex.Unlock()
	results := make([]RouteBenchModeResult, 0, len(order))
	seen := make(map[d.ModeKey]bool, len(order))
	for index := len(order) - 1; index >= 0; index-- {
		run, found := runs.Get(order[index])
		if !found {
			continue
		}
		status := buildClientBenchStatus(run, runs.StartedAt())
		for _, mode := range status.Modes {
			if seen[mode.Mode] || mode.Done == 0 {
				continue
			}
			seen[mode.Mode] = true
			results = append(results, RouteBenchModeResult{
				Mode: mode.Mode, BenchID: status.BenchID,
				ClientMedianMS: mode.ClientEngine.MedianMS, ServerMedianMS: mode.Server.MedianMS,
				Matches: mode.Matches, Mismatches: mode.Mismatches, Samples: mode.Done, At: status.StartedAt,
			})
		}
	}
	sort.Slice(results, func(left, right int) bool { return results[left].Mode < results[right].Mode })
	return results
}

// Update mutates one run under the store lock.
func (runs *ClientBenchRuns) Update(id string, change func(*BenchRun)) bool {
	if runs == nil {
		return false
	}
	runs.mutex.Lock()
	defer runs.mutex.Unlock()
	run, ok := runs.runs[id]
	if !ok {
		return false
	}
	change(run)
	return true
}

// Record stores one job result under the lock. It refuses an unknown run or
// job, a foreign account and a result whose job deadline has passed before any
// state changes. A retry identical to the stored result stays idempotent (the
// phone retries a lost acknowledgement); a different result for a stored index
// is refused instead of being acknowledged, and the first result stands.
func (runs *ClientBenchRuns) Record(accountID string, upload d.BenchUpload, now time.Time) (ClientUploadState, error) {
	if runs == nil {
		return "", d.ErrBenchUnknownRun
	}
	runs.mutex.Lock()
	defer runs.mutex.Unlock()
	run, ok := runs.runs[upload.BenchID]
	if !ok {
		return "", d.ErrBenchUnknownRun
	}
	if run.Target.AccountID != accountID {
		return "", d.ErrBenchForbidden
	}
	if upload.JobIndex < 0 || upload.JobIndex >= len(run.Jobs) {
		return "", d.ErrBenchJobUnknown
	}
	if stored, found := run.Results[upload.JobIndex]; found {
		if stored.SameResult(upload) {
			return ClientUploadIdempotent, nil
		}
		return "", fmt.Errorf("%w: job %d already holds a different result", d.ErrBenchInvalidRequest, upload.JobIndex)
	}
	// The deadline, not the sent counter, is the admission fence: an upload can
	// reach the API before the push acknowledgement the runner counts.
	if now.Unix() > run.Jobs[upload.JobIndex].DeadlineUnix {
		return "", fmt.Errorf("%w: job %d deadline passed at unix %d", d.ErrBenchInvalidRequest, upload.JobIndex, run.Jobs[upload.JobIndex].DeadlineUnix)
	}
	if run.Results == nil {
		run.Results = make(map[int]d.BenchUpload, len(run.Jobs))
	}
	run.Results[upload.JobIndex] = upload
	return ClientUploadStored, nil
}

// AddReportChunk appends one full-report chunk for a mismatched job and
// returns the assembled report once the last chunk arrives. It refuses a
// chunk for a matching job, a foreign account or a run it no longer holds; an
// identical retry of a received chunk stays idempotent.
func (runs *ClientBenchRuns) AddReportChunk(accountID string, chunk d.BenchReportChunk) ([]byte, error) {
	if runs == nil {
		return nil, d.ErrBenchUnknownRun
	}
	runs.mutex.Lock()
	defer runs.mutex.Unlock()
	run, ok := runs.runs[chunk.BenchID]
	if !ok {
		return nil, d.ErrBenchUnknownRun
	}
	if run.Target.AccountID != accountID {
		return nil, d.ErrBenchForbidden
	}
	if chunk.JobIndex < 0 || chunk.JobIndex >= len(run.Jobs) {
		return nil, d.ErrBenchJobUnknown
	}
	upload, found := run.Results[chunk.JobIndex]
	if !found || upload.Result != d.BenchUploaded {
		return nil, fmt.Errorf("%w: job %d has no uploaded result", d.ErrBenchInvalidRequest, chunk.JobIndex)
	}
	if chunk.JobIndex >= len(run.References) || run.References[chunk.JobIndex].Matches(upload) {
		return nil, fmt.Errorf("%w: job %d is not a mismatch", d.ErrBenchInvalidRequest, chunk.JobIndex)
	}
	if upload.ReportSHA256 != chunk.ReportSHA256 {
		return nil, fmt.Errorf("%w: job %d report hash", d.ErrBenchInvalidRequest, chunk.JobIndex)
	}
	if runs.reports == nil {
		runs.reports = make(map[benchReportKey]*benchReportBuffer)
	}
	key := benchReportKey{benchID: chunk.BenchID, jobIndex: chunk.JobIndex}
	buffer, exists := runs.reports[key]
	if !exists {
		buffer = &benchReportBuffer{
			bytes: chunk.Bytes, reportSHA256: chunk.ReportSHA256,
			chunks: make([][]byte, chunk.ChunkCount), received: make([]bool, chunk.ChunkCount),
		}
		runs.reports[key] = buffer
	}
	if buffer.bytes != chunk.Bytes || buffer.reportSHA256 != chunk.ReportSHA256 {
		return nil, fmt.Errorf("%w: job %d chunks disagree on the report", d.ErrBenchInvalidRequest, chunk.JobIndex)
	}
	position := int(chunk.ChunkIndex)
	if buffer.received[position] {
		if !bytes.Equal(buffer.chunks[position], chunk.Data) {
			return nil, fmt.Errorf("%w: job %d chunk %d changed", d.ErrBenchInvalidRequest, chunk.JobIndex, position)
		}
		return nil, nil
	}
	buffer.chunks[position] = append([]byte(nil), chunk.Data...)
	buffer.received[position] = true
	for _, received := range buffer.received {
		if !received {
			return nil, nil
		}
	}
	report := make([]byte, 0, buffer.bytes)
	for _, part := range buffer.chunks {
		report = append(report, part...)
	}
	delete(runs.reports, key)
	if d.ReportHash(report) != buffer.reportSHA256 {
		return nil, fmt.Errorf("%w: the assembled report does not hash to the phone's report hash", d.ErrIntegrity)
	}
	return report, nil
}

// ReportDiff answers one recorded upload's report probe against the run's
// server reference, so the upload dispatcher logs the same ids and offsets the
// status read shows. It reports false for a run, job or account it does not
// hold and for a declined result.
func (runs *ClientBenchRuns) ReportDiff(accountID string, upload d.BenchUpload) (d.BenchReportDiff, bool) {
	if runs == nil {
		return d.BenchReportDiff{}, false
	}
	runs.mutex.Lock()
	defer runs.mutex.Unlock()
	run, ok := runs.runs[upload.BenchID]
	if !ok || run.Target.AccountID != accountID || upload.JobIndex < 0 || upload.JobIndex >= len(run.References) ||
		upload.Result != d.BenchUploaded {
		return d.BenchReportDiff{}, false
	}
	reference := run.References[upload.JobIndex]
	return d.DiffBenchReport(reference, upload.ReportProbe), !reference.Matches(upload)
}

func copyBenchRun(run *BenchRun) BenchRun {
	cloned := *run
	cloned.Modes = append([]BenchModeRun(nil), run.Modes...)
	for index := range cloned.Modes {
		cloned.Modes[index].JobIndexes = append([]int(nil), run.Modes[index].JobIndexes...)
	}
	cloned.Jobs = append([]d.BenchJob(nil), run.Jobs...)
	cloned.Wire = append([]BenchJobWire(nil), run.Wire...)
	cloned.References = append([]d.BenchReference(nil), run.References...)
	cloned.Results = make(map[int]d.BenchUpload, len(run.Results))
	for index, upload := range run.Results {
		cloned.Results[index] = upload
	}
	if run.Delivery != nil {
		delivery := *run.Delivery
		delivery.Jobs = append([]BenchDeliveryJob(nil), run.Delivery.Jobs...)
		for index := range delivery.Jobs {
			delivery.Jobs[index].report = append([]byte(nil), run.Delivery.Jobs[index].report...)
		}
		delivery.Requests = append([]BenchDeliveryRequest(nil), run.Delivery.Requests...)
		for index := range delivery.Requests {
			delivery.Requests[index].States = append([]string(nil), run.Delivery.Requests[index].States...)
		}
		if run.Delivery.maxOutboxDepth != nil {
			depth := *run.Delivery.maxOutboxDepth
			delivery.maxOutboxDepth = &depth
		}
		cloned.Delivery = &delivery
	}
	return cloned
}

// ClientBenchService runs the harness. It records references in process memory
// and never writes an attempt, resolution, reward or counter.
type ClientBenchService struct {
	Runner   tx.Runner
	Store    BenchSampleStore
	Prepare  InputPreparer
	Resolver BenchReferenceFactory
	Delivery BenchDelivery
	Runs     *ClientBenchRuns
	// Evidence persists each mismatched job outside the process so the lead
	// can replay it after a restart. An empty Root disables persistence.
	Evidence BenchEvidenceStore
	Now      func() time.Time
	NewID    func() (string, error)
	NewSeed  func() ([6]uint32, error)
}

// DefaultBenchModeKeys is every server-resolved mode whose registration admits
// the bench. A mode an owner holds back carries Bench.Excluded with its reason
// (EVENT_BATTLE_BRIDGE_V1 B3), not a name hard-coded here.
func DefaultBenchModeKeys() []d.ModeKey {
	keys := make([]d.ModeKey, 0, len(d.RegisteredModeKeys()))
	for _, key := range d.RegisteredModeKeys() {
		registration, ok := d.LookupMode(key)
		if !ok || !registration.Trust.ServerResolution() || registration.Bench.Excluded {
			continue
		}
		keys = append(keys, key)
	}
	return keys
}

// BenchModeSelection validates the requested modes against the default set.
func BenchModeSelection(requested []string) ([]d.ModeKey, error) {
	if len(requested) == 0 {
		return DefaultBenchModeKeys(), nil
	}
	allowed := make(map[d.ModeKey]bool, len(DefaultBenchModeKeys()))
	for _, key := range DefaultBenchModeKeys() {
		allowed[key] = true
	}
	seen := make(map[d.ModeKey]bool, len(requested))
	selected := make([]d.ModeKey, 0, len(requested))
	for _, raw := range requested {
		key := d.ModeKey(strings.TrimSpace(raw))
		if !allowed[key] {
			return nil, fmt.Errorf("%w: mode %q has no server resolver sample source", d.ErrBenchInvalidRequest, raw)
		}
		if seen[key] {
			continue
		}
		seen[key] = true
		selected = append(selected, key)
	}
	return selected, nil
}

// BenchStartRequest is the validated start command.
type BenchStartRequest struct {
	AccountID string
	PerMode   int
	Modes     []d.ModeKey
	JIT       d.BenchJIT
	// Kind selects the timing bench (default) or the delivery-throughput bench.
	Kind   string
	Jobs   int
	Faults d.BenchFaults
}

// BenchStarted is the start reply: the run id the status read asks for.
type BenchStarted struct {
	BenchID      string          `json:"bench_id"`
	State        d.BenchRunState `json:"state"`
	Account      string          `json:"account_id"`
	Player       int64           `json:"player_id"`
	Server       int64           `json:"logical_server_id"`
	PerMode      int             `json:"per_mode"`
	JIT          d.BenchJIT      `json:"jit"`
	Modes        []d.ModeKey     `json:"modes"`
	ProcessLocal bool            `json:"process_local"`
	Kind         string          `json:"kind"`
	Jobs         int             `json:"jobs,omitempty"`
	Faults       d.BenchFaults   `json:"faults,omitempty"`
}

// Start checks the target, records a process-local run and begins the reference
// preparation in the background. It refuses an offline account or a missing
// delivery channel.
func (service ClientBenchService) Start(ctx context.Context, request BenchStartRequest) (BenchStarted, error) {
	if service.Delivery == nil || service.Runs == nil || service.Store == nil || service.Prepare == nil {
		return BenchStarted{}, d.ErrBenchUnavailable
	}
	if request.Kind == "" {
		request.Kind = d.BenchKindTiming
	}
	if request.Kind != d.BenchKindTiming && request.Kind != d.BenchKindDelivery {
		return BenchStarted{}, d.ErrBenchInvalidRequest
	}
	if request.Kind == d.BenchKindTiming && service.Resolver == nil {
		return BenchStarted{}, d.ErrBenchUnavailable
	}
	if !request.JIT.Valid() || !validAccountID(request.AccountID) || request.Faults.Validate() != nil {
		return BenchStarted{}, d.ErrBenchInvalidRequest
	}
	if request.Kind == d.BenchKindDelivery {
		if request.Jobs == 0 {
			request.Jobs = d.BenchDefaultDeliveryJobs
		}
		if request.Jobs < 1 || request.Jobs > d.BenchMaxDeliveryJobs {
			return BenchStarted{}, d.ErrBenchInvalidRequest
		}
		if request.PerMode < 1 {
			request.PerMode = 1
		}
	} else if request.PerMode < 1 || request.PerMode > d.BenchMaxPerMode {
		return BenchStarted{}, d.ErrBenchInvalidRequest
	}
	target, online, err := service.Delivery.Target(ctx, request.AccountID)
	if err != nil {
		return BenchStarted{}, err
	}
	if !online {
		return BenchStarted{}, d.ErrBenchOffline
	}
	if request.Kind == d.BenchKindDelivery && target.ContextID == "" {
		return BenchStarted{}, d.ErrBenchUnavailable
	}
	id, err := service.newID()
	if err != nil {
		return BenchStarted{}, err
	}
	now := service.now()
	modes := make([]BenchModeRun, 0, len(request.Modes))
	for _, mode := range request.Modes {
		modes = append(modes, BenchModeRun{Mode: mode})
	}
	run := &BenchRun{
		ID: id, Target: target, PerMode: request.PerMode, JIT: request.JIT,
		State: d.BenchPreparing, StartedAt: now, Modes: modes, Results: make(map[int]d.BenchUpload),
	}
	if request.Kind == d.BenchKindDelivery {
		run.Delivery = &BenchDeliveryState{Faults: request.Faults, IssuedAt: now}
	}
	service.Runs.Create(run)
	// The references warm the 22 MB corpus and resolve one battle per job, far
	// past the operator bus's transaction. The effects outlive the request.
	go service.prepareAndPush(context.WithoutCancel(ctx), run, request.Modes, request.Jobs)
	return BenchStarted{
		BenchID: id, State: d.BenchPreparing, Account: target.AccountID, Player: target.PlayerID,
		Server: target.LogicalServerID, PerMode: request.PerMode, JIT: request.JIT,
		Modes: request.Modes, ProcessLocal: true, Kind: request.Kind, Jobs: request.Jobs, Faults: request.Faults,
	}, nil
}

func (service ClientBenchService) now() time.Time {
	if service.Now != nil {
		return service.Now().UTC()
	}
	return time.Now().UTC()
}

func (service ClientBenchService) newID() (string, error) {
	if service.NewID != nil {
		return service.NewID()
	}
	raw := make([]byte, d.BenchIDBytes)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return hex.EncodeToString(raw), nil
}

func (service ClientBenchService) newSeed() ([6]uint32, error) {
	if service.NewSeed != nil {
		return service.NewSeed()
	}
	raw := make([]byte, 24)
	if _, err := rand.Read(raw); err != nil {
		return [6]uint32{}, err
	}
	var seed [6]uint32
	for index := 0; index < 6; index++ {
		seed[index] = uint32(raw[index*4])<<24 | uint32(raw[index*4+1])<<16 | uint32(raw[index*4+2])<<8 | uint32(raw[index*4+3])
	}
	return seed, nil
}

// prepareAndPush is the run's background half: read the samples, build every
// job with the clientissue seam, resolve the server reference, then deliver in
// batches of at most d.BenchBatchSize.
func (service ClientBenchService) prepareAndPush(ctx context.Context, run *BenchRun, modes []d.ModeKey, deliveryJobs int) {
	if run.Delivery != nil {
		service.prepareDelivery(ctx, run, modes, deliveryJobs)
		return
	}
	samples, err := service.readSamples(ctx, run.Target.LogicalServerID, modes, run.PerMode)
	if err != nil {
		service.Runs.Update(run.ID, func(current *BenchRun) {
			current.State, current.Failure = d.BenchFailed, err.Error()
		})
		return
	}
	snapshots, err := service.readSnapshots(ctx, samples)
	if err != nil {
		service.Runs.Update(run.ID, func(current *BenchRun) {
			current.State, current.Failure = d.BenchFailed, err.Error()
		})
		return
	}
	resolver, err := service.Resolver.NewRun()
	if err != nil {
		service.Runs.Update(run.ID, func(current *BenchRun) {
			current.State, current.Failure = d.BenchFailed, err.Error()
		})
		return
	}
	defer resolver.Close()
	jobs, wire, references, truncated, failure := service.buildJobs(modes, run, samples, snapshots, resolver)
	service.Runs.Update(run.ID, func(current *BenchRun) {
		current.Jobs, current.Wire, current.References = jobs, wire, references
		current.Truncated = truncated
		if failure != nil {
			current.State, current.Failure = d.BenchFailed, failure.Error()
			return
		}
		current.State = d.BenchReady
		for index := range current.Modes {
			current.Modes[index].NoSample = len(current.Modes[index].JobIndexes) == 0
		}
	})
	if failure != nil || len(jobs) == 0 {
		return
	}
	service.push(ctx, run.ID, run.Target, run.JIT, "", wire)
}

// readSamples selects the newest settled attempt per requested mode in one
// read-only transaction.
func (service ClientBenchService) readSamples(ctx context.Context, server int64, modes []d.ModeKey, perMode int) (map[d.ModeKey][]BenchSample, error) {
	out := make(map[d.ModeKey][]BenchSample, len(modes))
	operationContext, err := (operation.Factory{Clock: clock.System{}}).New(policy.Set{})
	if err != nil {
		return nil, err
	}
	_, err = service.Runner.Run(ctx, operationContext, benchReadProfile(), tx.Options{Isolation: tx.RepeatableRead, ReadOnly: true}, tx.RetryPolicy{MaxAttempts: 1}, nil, func(ctx context.Context, transaction tx.Scope) error {
		for _, mode := range modes {
			registration, ok := d.LookupMode(mode)
			if !ok || !registration.Trust.ServerResolution() {
				continue
			}
			samples, readErr := service.readModeSamples(ctx, transaction.Tx, registration, server, perMode)
			if readErr != nil {
				return readErr
			}
			out[mode] = samples
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// readSnapshots loads the frozen snapshot of every selected sample in one
// bounded read-only transaction.
func (service ClientBenchService) readSnapshots(ctx context.Context, samples map[d.ModeKey][]BenchSample) (map[string][]byte, error) {
	out := make(map[string][]byte)
	operationContext, err := (operation.Factory{Clock: clock.System{}}).New(policy.Set{})
	if err != nil {
		return nil, err
	}
	_, err = service.Runner.Run(ctx, operationContext, benchReadProfile(), tx.Options{Isolation: tx.RepeatableRead, ReadOnly: true}, tx.RetryPolicy{MaxAttempts: 1}, nil, func(ctx context.Context, transaction tx.Scope) error {
		for _, list := range samples {
			for _, sample := range list {
				if _, loaded := out[sample.SnapshotHash]; loaded {
					continue
				}
				payload, readErr := service.Store.ReadSnapshotTx(ctx, transaction.Tx, sample.SnapshotHash)
				if readErr != nil {
					return readErr
				}
				out[sample.SnapshotHash] = payload
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// buildJobs rebuilds one prepared input per sample and resolves the server
// reference of the same input and seed. The job bound is a hard cap; a mode
// with no sample stays visible instead of being invented.
func (service ClientBenchService) buildJobs(modes []d.ModeKey, run *BenchRun, samples map[d.ModeKey][]BenchSample, snapshots map[string][]byte, resolver BenchReferenceResolver) ([]d.BenchJob, []BenchJobWire, []d.BenchReference, bool, error) {
	jobs := make([]d.BenchJob, 0, len(modes)*run.PerMode)
	wire := make([]BenchJobWire, 0, len(modes)*run.PerMode)
	references := make([]d.BenchReference, 0, len(modes)*run.PerMode)
	byMode := make(map[d.ModeKey][]int, len(modes))
	truncated := false
	for _, mode := range modes {
		for _, sample := range samples[mode] {
			if len(jobs) >= d.BenchMaxJobs {
				truncated = true
				break
			}
			payload, ok := snapshots[sample.SnapshotHash]
			if !ok {
				return nil, nil, nil, truncated, fmt.Errorf("%w: snapshot %s", d.ErrIntegrity, sample.SnapshotHash)
			}
			snapshot, err := d.DecodeSnapshot(payload, sample.SnapshotHash)
			if err != nil {
				return nil, nil, nil, truncated, err
			}
			prepared, err := service.Prepare.PrepareInput(snapshot)
			if err != nil {
				return nil, nil, nil, truncated, err
			}
			seed, err := service.newSeed()
			if err != nil {
				return nil, nil, nil, truncated, err
			}
			index := len(jobs)
			job := d.BenchJob{
				AttemptID: sample.AttemptID, Mode: mode, EngineABI: d.ClientEngineABI, CorpusID: sample.RulesCorpusID,
				TransformID: prepared.TransformID, SnapshotHash: sample.SnapshotHash, PreparedInputHash: prepared.Hash,
				Seed: seed, DeadlineUnix: run.StartedAt.Add(time.Duration(BenchJobDeadlineSeconds) * time.Second).Unix(),
				BenchID: run.ID, Index: index,
			}
			if err = job.Validate(); err != nil {
				return nil, nil, nil, truncated, err
			}
			reference, err := resolver.Resolve(prepared.Canonical, seed)
			if err != nil {
				return nil, nil, nil, truncated, fmt.Errorf("%w: reference for %s: %v", d.ErrResolverPermanent, mode, err)
			}
			jobs = append(jobs, job)
			references = append(references, reference)
			wire = append(wire, benchJobWire(job, prepared.Canonical))
			byMode[mode] = append(byMode[mode], index)
		}
	}
	service.Runs.Update(run.ID, func(current *BenchRun) {
		for index := range current.Modes {
			current.Modes[index].JobIndexes = byMode[current.Modes[index].Mode]
		}
	})
	return jobs, wire, references, truncated, nil
}

// benchPushPayloadBudget keeps one MID 9902 frame safely below
// limits.NativeFramePayloadMax after the AMF3 envelope is added. BenchBatchSize
// stays the hard job-count cap.
const benchPushPayloadBudget = 56 * 1024

// push delivers the wire jobs in order, one batch per call, and counts only
// the jobs a successful batch carried. A refused batch fails the run visibly
// instead of leaving it stalled in READY.
func (service ClientBenchService) push(ctx context.Context, id string, target BenchTarget, jit d.BenchJIT, kind string, wire []BenchJobWire) {
	for _, batch := range benchPushBatches(id, jit, kind, wire) {
		pushContext, cancel := context.WithTimeout(ctx, 10*time.Second)
		err := service.Delivery.Push(pushContext, target, batch)
		cancel()
		if err != nil {
			service.Runs.Update(id, func(current *BenchRun) {
				current.PushFailure = err.Error()
				current.State = d.BenchFailed
				current.Failure = err.Error()
			})
			return
		}
		service.Runs.Update(id, func(current *BenchRun) { current.Sent += len(batch.Jobs) })
	}
}

// benchPushBatches splits the wire jobs so every push estimates under the
// payload budget as well as the batch size cap; a single oversized job still
// travels alone so the channel names the refusal instead of dropping it.
func benchPushBatches(id string, jit d.BenchJIT, kind string, wire []BenchJobWire) []BenchPush {
	estimated := (len(wire) + d.BenchBatchSize - 1) / d.BenchBatchSize
	batches := make([]BenchPush, 0, estimated)
	for start := 0; start < len(wire); {
		end, payloadBytes := start, 0
		for end < len(wire) && end-start < d.BenchBatchSize {
			jobBytes := benchJobWireBytes(wire[end])
			if end > start && payloadBytes+jobBytes > benchPushPayloadBudget {
				break
			}
			payloadBytes += jobBytes
			end++
		}
		if end == start {
			end = start + 1
		}
		batches = append(batches, BenchPush{BenchID: id, JIT: jit, Kind: kind, Total: len(wire), Jobs: append([]BenchJobWire(nil), wire[start:end]...)})
		start = end
	}
	return batches
}

// benchJobWireBytes estimates one job's share of the frame from its JSON
// encoding. The realtime encoder still enforces the hard payload cap.
func benchJobWireBytes(job BenchJobWire) int {
	raw, err := json.Marshal(job)
	if err != nil {
		return len(job.PreparedInput) + 1024
	}
	return len(raw)
}

// Record stores one MID 9903 upload for this process's run.
func (service ClientBenchService) Record(accountID string, upload d.BenchUpload) (ClientUploadState, error) {
	return service.Runs.Record(accountID, upload, service.now())
}

// RecordForActor renders the authenticated account and records its upload; the
// run's target account is the only account that may answer it.
func (service ClientBenchService) RecordForActor(_ context.Context, actor identity.ActorContext, upload d.BenchUpload) (ClientUploadState, error) {
	if actor.AccountID.UUID().IsZero() {
		return "", d.ErrBenchForbidden
	}
	return service.Record(actor.AccountID.UUID().String(), upload)
}

// ReportDiffForActor renders the authenticated account and answers the upload's
// report divergence; a zero account owns no run.
func (service ClientBenchService) ReportDiffForActor(_ context.Context, actor identity.ActorContext, upload d.BenchUpload) (d.BenchReportDiff, bool) {
	if actor.AccountID.UUID().IsZero() {
		return d.BenchReportDiff{}, false
	}
	return service.Runs.ReportDiff(actor.AccountID.UUID().String(), upload)
}

// RecordMismatchForActor persists the evidence of a diverged job after its
// upload is recorded and reports whether the phone must upload its full
// report. It is idempotent: an evidence file that already holds the phone
// report is left untouched. A write failure still requests the report so the
// phone can retry, and the error is returned for the dispatcher log.
func (service ClientBenchService) RecordMismatchForActor(_ context.Context, actor identity.ActorContext, upload d.BenchUpload) (bool, error) {
	if actor.AccountID.UUID().IsZero() {
		return false, d.ErrBenchForbidden
	}
	run, found := service.Runs.Get(upload.BenchID)
	if !found || run.Target.AccountID != actor.AccountID.UUID().String() {
		return false, nil
	}
	if upload.JobIndex < 0 || upload.JobIndex >= len(run.Wire) || upload.JobIndex >= len(run.References) {
		return false, nil
	}
	if run.References[upload.JobIndex].Matches(upload) {
		return false, nil
	}
	if existing, err := service.Evidence.Read(upload.BenchID, upload.JobIndex); err == nil && existing.PhoneReport != nil {
		return true, nil
	}
	if err := service.Evidence.Write(benchEvidenceFrom(run, upload)); err != nil {
		return true, err
	}
	return true, nil
}

// RecordReportChunkForActor appends one full-report chunk and, when the report
// completes, fills it into the persisted evidence. A chunk of a matching job or
// a run this process no longer holds is refused.
func (service ClientBenchService) RecordReportChunkForActor(_ context.Context, actor identity.ActorContext, chunk d.BenchReportChunk) error {
	if actor.AccountID.UUID().IsZero() {
		return d.ErrBenchForbidden
	}
	report, err := service.Runs.AddReportChunk(actor.AccountID.UUID().String(), chunk)
	if err != nil || report == nil || !service.Evidence.Configured() {
		return err
	}
	return service.Evidence.SetPhoneReport(chunk.BenchID, chunk.JobIndex, report, chunk.ReportSHA256)
}

// evidenceRefs names the persisted evidence files of one run for the status
// read. A run whose mismatch files never reached disk answers no refs.
func (service ClientBenchService) evidenceRefs(benchID string) []BenchEvidenceRef {
	if !service.Evidence.Configured() {
		return []BenchEvidenceRef{}
	}
	evidences, err := service.Evidence.List(benchID)
	if err != nil {
		return []BenchEvidenceRef{}
	}
	refs := make([]BenchEvidenceRef, 0, len(evidences))
	for _, evidence := range evidences {
		refs = append(refs, BenchEvidenceRef{JobIndex: evidence.JobIndex, Path: service.Evidence.Path(benchID, evidence.JobIndex)})
	}
	return refs
}

func benchEvidenceFrom(run BenchRun, upload d.BenchUpload) BenchEvidence {
	wire := run.Wire[upload.JobIndex]
	reference := run.References[upload.JobIndex]
	return BenchEvidence{
		BenchID: run.ID, JobIndex: upload.JobIndex, AttemptID: wire.AttemptID,
		Mode: string(wire.Mode), EngineABI: wire.EngineABI, Seed: wire.Stream.Seed,
		PreparedInput:      append(json.RawMessage(nil), wire.PreparedInput...),
		ServerReport:       string(reference.Report),
		ServerReportSHA256: reference.ReportSHA256,
		PhoneReportSHA256:  upload.ReportSHA256,
		ClientOutcome:      upload.Outcome, ServerOutcome: reference.Outcome,
		ClientDraws: upload.Draws, ServerDraws: reference.Draws,
		ClientReseeds: upload.Reseeds, ServerReseeds: reference.Reseeds,
	}
}

// readModeSamples selects one mode's samples on the scope its registration
// names: an owner-scoped mode reads through the logical server that owns the
// attempt actor (H6), every other mode through its "server:<id>" scope.
func (service ClientBenchService) readModeSamples(ctx context.Context, q tx.Queryer, registration d.ModeRegistration, server int64, perMode int) ([]BenchSample, error) {
	if registration.Bench.OwnerScoped {
		return service.Store.BenchSettledAttemptsByOwnerTx(ctx, q, registration.Family, server, perMode)
	}
	return service.Store.BenchSettledAttemptsTx(ctx, q, registration.Family, benchAuthorityScope(server), perMode)
}

func benchAuthorityScope(server int64) string {
	return fmt.Sprintf("server:%d", server)
}

func benchReadProfile() tx.Profile {
	return tx.Profile{Name: "combat-client-bench", AcquireTimeout: 500 * time.Millisecond, LockTimeout: 500 * time.Millisecond, StatementTimeout: 5 * time.Second, TransactionTimeout: 10 * time.Second, CleanupTimeout: 500 * time.Millisecond, ReconcileTimeout: 500 * time.Millisecond, OperationTimeout: 15 * time.Second}
}

// validAccountID accepts only the canonical UUID string an account id renders.
func validAccountID(value string) bool {
	parsed, err := ids.ParseUUID(value)
	return err == nil && parsed.String() == value
}

// benchJobWire renders one job for the phone: ruling 7's shape plus bench id
// and index. The prepared input is the server's canonical bytes.
func benchJobWire(job d.BenchJob, prepared json.RawMessage) BenchJobWire {
	return BenchJobWire{
		AttemptID: job.AttemptID.String(), Mode: string(job.Mode), EngineABI: job.EngineABI, CorpusID: job.CorpusID,
		TransformID: job.TransformID, SnapshotHash: job.SnapshotHash, PreparedInputHash: job.PreparedInputHash,
		PreparedInput: append(json.RawMessage(nil), prepared...),
		Stream:        BenchStreamWire{Policy: d.ClientEntropyPolicyVersion, Seed: job.Seed},
		DeadlineUnix:  job.DeadlineUnix, BenchID: job.BenchID, JobIndex: job.Index,
	}
}
