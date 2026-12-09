package combat

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"gxb.local/backend/v2/internal/application/playerdirectory"
	d "gxb.local/backend/v2/internal/domain/combat"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/clock"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/policy"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// CLIENT_BENCH_V2 (owner requirement 2026-12-08). One bench replaces the L2
// phase-timing bench and the T0137 delivery bench: the operator picks one
// player and a battle count, the server issues that many real client jobs at
// the engine ABI it currently serves, and the phone runs and delivers them
// through the shipped runner and the stock MID 9901 path. Every stored result
// is compared with the server reference. The bench never starts, resolves or
// settles an attempt.

// BenchMaxRuns bounds the process-local run store; the oldest run leaves when a
// new one arrives. History lives on disk separately.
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
// implements it; every read is bounded by perMode.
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

// BenchTarget is the player a run measures and the live session it pushes to.
type BenchTarget struct {
	AccountID       string
	PlayerID        int64
	LogicalServerID int64
	PlayerName      string
	// ContextID is the live session's gameplay context. The synthetic jobs are
	// fenced to it like any other upload.
	ContextID string
}

// BenchTargetQuery selects the live session: either the account id the old
// operator form carried, or the player the shared picker returns.
type BenchTargetQuery struct {
	AccountID string
	PlayerID  int64
	ServerID  int64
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

// BenchPush is one delivery batch, at most d.BenchBatchSize jobs.
type BenchPush struct {
	BenchID string         `json:"bench_id"`
	JIT     d.BenchJIT     `json:"jit"`
	Total   int            `json:"total_jobs,omitempty"`
	Jobs    []BenchJobWire `json:"jobs"`
}

// BenchDelivery is the harness channel to the realtime poll: it resolves the
// player's live poll session and publishes one MID 9902 push to it.
type BenchDelivery interface {
	Target(ctx context.Context, query BenchTargetQuery) (BenchTarget, bool, error)
	Push(ctx context.Context, target BenchTarget, push BenchPush) error
}

// BenchModeRun is one requested mode's sample and its job indexes.
type BenchModeRun struct {
	Mode       d.ModeKey
	NoSample   bool
	JobIndexes []int
}

// BenchRun is one process-local run. References are aligned to the wire jobs by
// index.
type BenchRun struct {
	ID          string
	Target      BenchTarget
	Battles     int
	JIT         d.BenchJIT
	State       d.BenchRunState
	StartedAt   time.Time
	FinishedAt  time.Time
	Failure     string
	Truncated   bool
	Modes       []BenchModeRun
	Jobs        []d.BenchJob
	Wire        []BenchJobWire
	References  []d.BenchReference
	Sent        int
	PushFailure string
	Delivery    *BenchDeliveryState
}

// ClientBenchRuns is the bounded process-local store. A run is lost on restart;
// the finished summary and job rows are persisted through History.
type ClientBenchRuns struct {
	mutex     sync.Mutex
	startedAt time.Time
	runs      map[string]*BenchRun
	order     []string
	delivery  map[ids.UUID]BenchDeliveryBinding
	Evidence  BenchEvidenceStore
	History   BenchHistoryStore
}

// NewClientBenchRuns starts one process's empty store.
func NewClientBenchRuns(startedAt time.Time) *ClientBenchRuns {
	return &ClientBenchRuns{
		startedAt: startedAt.UTC(), runs: make(map[string]*BenchRun, BenchMaxRuns),
		delivery: make(map[ids.UUID]BenchDeliveryBinding),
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

// Delete drops one run and its delivery bindings from the process store.
// The persisted history is removed by the caller before this is called.
func (runs *ClientBenchRuns) Delete(runID string) bool {
	if runs == nil {
		return false
	}
	runs.mutex.Lock()
	defer runs.mutex.Unlock()
	run, found := runs.runs[runID]
	if !found {
		return false
	}
	if run.Delivery != nil {
		for _, job := range run.Delivery.Jobs {
			delete(runs.delivery, job.AttemptID)
		}
	}
	delete(runs.runs, runID)
	for index, id := range runs.order {
		if id == runID {
			runs.order = append(runs.order[:index], runs.order[index+1:]...)
			break
		}
	}
	return true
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

// LatestPerMode answers, per mode, the newest run that recorded at least one
// delivered result for it. It feeds the route page's bench evidence.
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

func copyBenchRun(run *BenchRun) BenchRun {
	cloned := *run
	cloned.Modes = append([]BenchModeRun(nil), run.Modes...)
	for index := range cloned.Modes {
		cloned.Modes[index].JobIndexes = append([]int(nil), run.Modes[index].JobIndexes...)
	}
	cloned.Jobs = append([]d.BenchJob(nil), run.Jobs...)
	cloned.Wire = append([]BenchJobWire(nil), run.Wire...)
	cloned.References = append([]d.BenchReference(nil), run.References...)
	for index := range cloned.References {
		cloned.References[index].Report = append([]byte(nil), run.References[index].Report...)
	}
	if run.Delivery != nil {
		delivery := *run.Delivery
		delivery.Jobs = append([]BenchDeliveryJob(nil), run.Delivery.Jobs...)
		for index := range delivery.Jobs {
			delivery.Jobs[index].report = append([]byte(nil), run.Delivery.Jobs[index].report...)
			delivery.Jobs[index].Reference.Report = append([]byte(nil), run.Delivery.Jobs[index].Reference.Report...)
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

// ClientBenchService runs the harness.
type ClientBenchService struct {
	Runner   tx.Runner
	Store    BenchSampleStore
	Prepare  InputPreparer
	Resolver BenchReferenceFactory
	Delivery BenchDelivery
	// Directory is I4's operator player read, the same one the GUI picker
	// uses, so a start by account id still shows the player's name.
	Directory playerdirectory.OperatorReader
	Runs      *ClientBenchRuns
	// Evidence persists each diverged job outside the process so the lead can
	// replay it after a restart. An empty Root disables persistence.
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
	// AccountID is kept for a direct account selection; PlayerID and ServerID
	// are what the shared picker returns.
	AccountID  string
	PlayerID   int64
	ServerID   int64
	PlayerName string
	Battles    int
	Modes      []d.ModeKey
	JIT        d.BenchJIT
	Faults     d.BenchFaults
}

// BenchStarted is the start reply: the run id the status read asks for.
type BenchStarted struct {
	BenchID      string          `json:"bench_id"`
	State        d.BenchRunState `json:"state"`
	Account      string          `json:"account_id"`
	Player       int64           `json:"player_id"`
	PlayerName   string          `json:"player_name"`
	Server       int64           `json:"logical_server_id"`
	Battles      int             `json:"battles"`
	JIT          d.BenchJIT      `json:"jit"`
	Modes        []d.ModeKey     `json:"modes"`
	ProcessLocal bool            `json:"process_local"`
	Faults       d.BenchFaults   `json:"faults,omitempty"`
}

// Start checks the target, records a process-local run and begins the reference
// preparation in the background. It refuses an offline player, an unknown
// account shape or a missing delivery channel.
func (service ClientBenchService) Start(ctx context.Context, request BenchStartRequest) (BenchStarted, error) {
	if service.Delivery == nil || service.Runs == nil || service.Store == nil || service.Prepare == nil || service.Resolver == nil {
		return BenchStarted{}, d.ErrBenchUnavailable
	}
	if !request.JIT.Valid() || request.Faults.Validate() != nil {
		return BenchStarted{}, d.ErrBenchInvalidRequest
	}
	if request.Battles < 1 || request.Battles > d.BenchMaxBattles {
		return BenchStarted{}, d.ErrBenchInvalidRequest
	}
	query := BenchTargetQuery{AccountID: request.AccountID, PlayerID: request.PlayerID, ServerID: request.ServerID}
	if request.AccountID != "" {
		if !validAccountID(request.AccountID) {
			return BenchStarted{}, d.ErrBenchInvalidRequest
		}
	} else if request.PlayerID <= 0 || request.ServerID <= 0 {
		return BenchStarted{}, d.ErrBenchInvalidRequest
	}
	target, online, err := service.Delivery.Target(ctx, query)
	if err != nil {
		return BenchStarted{}, err
	}
	if !online || !target.Online() || target.ContextID == "" {
		return BenchStarted{}, d.ErrBenchOffline
	}
	if request.PlayerName != "" {
		target.PlayerName = request.PlayerName
	}
	if name := service.playerName(ctx, target.PlayerID); name != "" {
		target.PlayerName = name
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
		ID: id, Target: target, Battles: request.Battles, JIT: request.JIT,
		State: d.BenchPreparing, StartedAt: now, Modes: modes,
		Delivery: &BenchDeliveryState{Faults: request.Faults, IssuedAt: now},
	}
	service.Runs.Create(run)
	// The references warm the corpus and resolve one battle per job, far past
	// the operator bus's transaction. The effects outlive the request.
	go service.prepareRun(context.WithoutCancel(ctx), run, request.Modes, request.Battles)
	return BenchStarted{
		BenchID: id, State: d.BenchPreparing, Account: target.AccountID, Player: target.PlayerID,
		PlayerName: target.PlayerName, Server: target.LogicalServerID, Battles: request.Battles, JIT: request.JIT,
		Modes: request.Modes, ProcessLocal: true, Faults: request.Faults,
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

// prepareRun is the run's background half: read samples, rebuild every job,
// resolve the server reference and deliver in batches of at most
// d.BenchBatchSize.
func (service ClientBenchService) prepareRun(ctx context.Context, run *BenchRun, modes []d.ModeKey, battles int) {
	perMode := (battles + len(modes) - 1) / max(len(modes), 1)
	if perMode < 1 {
		perMode = 1
	}
	if perMode > d.BenchMaxPerMode {
		perMode = d.BenchMaxPerMode
	}
	samples, err := service.readSamples(ctx, run.Target.LogicalServerID, modes, perMode)
	if err != nil {
		service.failRun(run.ID, err)
		return
	}
	snapshots, err := service.readSnapshots(ctx, samples)
	if err != nil {
		service.failRun(run.ID, err)
		return
	}
	resolver, err := service.Resolver.NewRun()
	if err != nil {
		service.failRun(run.ID, err)
		return
	}
	defer resolver.Close()
	built, wire, references, truncated, failure := service.buildDeliveryJobs(run, modes, battles, samples, snapshots, resolver)
	if failure != nil {
		service.failRun(run.ID, failure)
		return
	}
	if len(built) == 0 {
		service.failRun(run.ID, fmt.Errorf("%w: no settled sample serves a delivery job", d.ErrBenchInvalidRequest))
		return
	}
	issuedAt := service.now()
	if err = service.Runs.RegisterDelivery(run.ID, built, references, run.Delivery.Faults, issuedAt); err != nil {
		service.failRun(run.ID, err)
		return
	}
	service.Runs.Update(run.ID, func(current *BenchRun) {
		current.Jobs, current.Wire, current.References, current.Truncated = built, wire, references, truncated
		current.State = d.BenchReady
		if current.Delivery != nil {
			current.Delivery.IssuedAt = issuedAt
		}
		for index := range current.Modes {
			current.Modes[index].NoSample = len(current.Modes[index].JobIndexes) == 0
		}
	})
	service.push(ctx, run.ID, run.Target, run.JIT, wire)
}

// failRun marks the run failed and persists its rows, so a preparation failure
// is visible after a restart instead of vanishing with the process.
func (service ClientBenchService) failRun(runID string, cause error) {
	service.Runs.Update(runID, func(current *BenchRun) {
		current.State, current.Failure = d.BenchFailed, cause.Error()
		current.FinishedAt = service.now()
	})
	service.Runs.Persist(runID)
}

// playerName reads the display name from the player directory. A missing
// directory or a failed read keeps whatever name the caller already sent, so a
// bench never fails over a label.
func (service ClientBenchService) playerName(ctx context.Context, playerID int64) string {
	if service.Directory == nil || service.Runner.DB == nil || playerID <= 0 {
		return ""
	}
	operationContext, err := (operation.Factory{Clock: clock.System{}}).New(policy.Set{})
	if err != nil {
		return ""
	}
	name := ""
	_, err = service.Runner.Run(ctx, operationContext, benchReadProfile(), tx.Options{Isolation: tx.RepeatableRead, ReadOnly: true}, tx.RetryPolicy{MaxAttempts: 1}, nil, func(ctx context.Context, transaction tx.Scope) error {
		player, exists, readErr := service.Directory.OperatorPlayerTx(ctx, transaction.Tx, identity.PlayerID(playerID))
		if readErr != nil {
			return readErr
		}
		if exists {
			name = player.Name
		}
		return nil
	})
	if err != nil {
		return ""
	}
	return name
}

// readSamples selects the newest settled attempts per requested mode in one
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

// benchPushPayloadBudget keeps one MID 9902 frame safely below
// limits.NativeFramePayloadMax after the AMF3 envelope is added.
const benchPushPayloadBudget = 56 * 1024

// push delivers the wire jobs in order, one batch per call, and counts only
// the jobs a successful batch carried. A refused batch fails the run visibly
// instead of leaving it stalled in READY.
func (service ClientBenchService) push(ctx context.Context, id string, target BenchTarget, jit d.BenchJIT, wire []BenchJobWire) {
	for _, batch := range benchPushBatches(id, jit, wire) {
		pushContext, cancel := context.WithTimeout(ctx, 10*time.Second)
		err := service.Delivery.Push(pushContext, target, batch)
		cancel()
		if err != nil {
			service.Runs.Update(id, func(current *BenchRun) {
				current.PushFailure = err.Error()
				current.State = d.BenchFailed
				current.Failure = err.Error()
				current.FinishedAt = service.now()
			})
			service.Runs.Persist(id)
			return
		}
		service.Runs.Update(id, func(current *BenchRun) { current.Sent += len(batch.Jobs) })
	}
}

// benchPushBatches splits the wire jobs so every push estimates under the
// payload budget as well as the batch size cap; a single oversized job still
// travels alone so the channel names the refusal instead of dropping it.
func benchPushBatches(id string, jit d.BenchJIT, wire []BenchJobWire) []BenchPush {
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
		batches = append(batches, BenchPush{BenchID: id, JIT: jit, Total: len(wire), Jobs: append([]BenchJobWire(nil), wire[start:end]...)})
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

// RecordSummaryForActor renders the authenticated account and records the
// phone's end-of-run summary; the run's target account is the only account that
// may answer it.
func (service ClientBenchService) RecordSummaryForActor(_ context.Context, actor identity.ActorContext, summary d.BenchSummary) error {
	if actor.AccountID.UUID().IsZero() {
		return d.ErrBenchForbidden
	}
	return service.Runs.RecordSummary(actor.AccountID.UUID().String(), summary)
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
