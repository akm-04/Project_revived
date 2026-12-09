package combat

import (
	"errors"
	"regexp"
	"sort"
	"time"

	"gxb.local/backend/v2/internal/foundation/ids"
)

// CLIENT_BENCH_V2 (owner requirement 2026-12-08). One bench replaces the L2
// phase-timing bench: the operator picks one player and a battle count, and the
// phone runs real client battle jobs through the shipped runner and the stock
// MID 9901 upload path. Nothing settles: no attempt, reward, progress or route
// sample is produced.
const (
	// BenchMaxJobs bounds one run so an idle phone is never handed an
	// unbounded queue.
	BenchMaxJobs = 256
	// BenchMaxPerMode is the per-mode sample bound the sample store accepts.
	BenchMaxPerMode = 32
	// BenchBatchSize is the largest push one MID 9902 frame carries.
	BenchBatchSize = 8
	// BenchIDBytes is the hex length of a run id.
	BenchIDBytes = 16
	// BenchMaxCounter bounds the engine's draw and reseed counters, the same
	// 2^31-1 the ruling-14 upload bound uses.
	BenchMaxCounter = 1<<31 - 1
	// BenchMaxBattles and BenchDefaultBattles bound the operator's battle
	// slider: 1..100, default 20.
	BenchMaxBattles     = 100
	BenchDefaultBattles = 20
	// BenchMaxRunsPerAttempt bounds the phone-reported attempt run count.
	BenchMaxRunsPerAttempt = 1000
	// BenchSummaryKind is the MID 9903 discriminant of the one end-of-run
	// summary the phone sends. The per-job result wire is gone (CLIENT_BENCH_V2
	// rule 3); results travel only over the stock MID 9901 path.
	BenchSummaryKind = "SUMMARY"
)

// benchIDPattern matches the lowercase hex32 run id the start command mints.
var benchIDPattern = regexp.MustCompile("^[0-9a-f]{32}$")

// ValidBenchID reports the lowercase hex32 run id the start command mints.
func ValidBenchID(value string) bool { return benchIDPattern.MatchString(value) }

// BenchJIT records the LuaJIT state the runner was asked for; "unknown" is
// honest when the runtime exposes no status.
type BenchJIT string

const (
	BenchJITOn      BenchJIT = "on"
	BenchJITOff     BenchJIT = "off"
	BenchJITUnknown BenchJIT = "unknown"
)

func (j BenchJIT) Valid() bool {
	return j == BenchJITOn || j == BenchJITOff || j == BenchJITUnknown
}

// BenchFaults is the harness-only fault plan of one run (T0137; owner request
// 2026-12-08). Each k applies to every k-th MID 9901 request of the run; zero
// disables that fault.
type BenchFaults struct {
	DropReplyEvery      int `json:"drop_reply_every,omitempty"`
	PartialAckEvery     int `json:"partial_ack_every,omitempty"`
	RetryableErrorEvery int `json:"retryable_error_every,omitempty"`
}

// Validate refuses a fault period outside the harness bounds.
func (f BenchFaults) Validate() error {
	for _, every := range []int{f.DropReplyEvery, f.PartialAckEvery, f.RetryableErrorEvery} {
		if every < 0 || every > BenchMaxJobs {
			return ErrInvalid
		}
	}
	return nil
}

// Configured reports whether the plan injects anything.
func (f BenchFaults) Configured() bool {
	return f.DropReplyEvery > 0 || f.PartialAckEvery > 0 || f.RetryableErrorEvery > 0
}

// BenchRunState is the process-local lifecycle of one bench run.
type BenchRunState string

const (
	BenchPreparing BenchRunState = "PREPARING"
	BenchReady     BenchRunState = "READY"
	BenchDone      BenchRunState = "DONE"
	BenchFailed    BenchRunState = "FAILED"
	BenchTimedOut  BenchRunState = "TIMED_OUT"
)

// Terminal reports a state no later result can move: the run is finished,
// failed or the phone never answered before the job deadline.
func (state BenchRunState) Terminal() bool {
	return state == BenchDone || state == BenchFailed || state == BenchTimedOut
}

// BenchMaxEngineMS bounds the phone-reported engine duration.
const BenchMaxEngineMS = MaxClientJobEngineMS

// BenchJob is one pushed harness job: ruling 7's frozen identity and pinned
// stream plus the run id and index. prepared_input itself travels in the push
// payload, never in the store.
type BenchJob struct {
	AttemptID         ids.UUID
	Mode              ModeKey
	EngineABI         string
	CorpusID          string
	TransformID       string
	SnapshotHash      string
	PreparedInputHash string
	Seed              [6]uint32
	DeadlineUnix      int64
	BenchID           string
	Index             int
}

// Validate checks one harness job before it is resolved or pushed.
func (j BenchJob) Validate() error {
	if j.AttemptID.IsZero() || j.Mode == "" || !ValidEngineABI(j.EngineABI) || !validHash(j.CorpusID) ||
		j.TransformID == "" || len(j.TransformID) > 128 || !validHash(j.SnapshotHash) || !validHash(j.PreparedInputHash) ||
		j.DeadlineUnix <= 0 || !ValidBenchID(j.BenchID) || j.Index < 0 || j.Index >= BenchMaxJobs {
		return ErrInvalid
	}
	if _, ok := LookupMode(j.Mode); !ok {
		return ErrInvalid
	}
	return nil
}

// BenchReference is the server's own resolution of the same prepared input and
// seed the job carries. It is the comparison baseline; it never becomes an
// attempt resolution.
type BenchReference struct {
	Outcome      Outcome
	ReportSHA256 string
	// Report is the server's canonical report bytes, kept only in the
	// process-local run so a mismatch can be persisted as evidence. It is freed
	// with the run and never stored in a combat table.
	Report  []byte
	Draws   uint64
	Reseeds uint64
	WallMS  int64
}

// Matches reports the ruling-14 outcome identity plus the report hash, draws
// and reseeds of one stored result against this reference.
func (r BenchReference) Matches(outcome Outcome, reportSHA256 string, draws, reseeds uint64, uploaded bool) bool {
	if !uploaded {
		return false
	}
	return outcome == r.Outcome && reportSHA256 == r.ReportSHA256 && draws == r.Draws && reseeds == r.Reseeds
}

// BenchLatency is one duration distribution. Median is the true middle of the
// samples, Mean is the arithmetic mean, P95 is nearest-rank and PerSecond is
// the sequential rate the total duration implies.
type BenchLatency struct {
	Samples   int     `json:"samples"`
	MeanMS    int64   `json:"mean_ms"`
	MedianMS  int64   `json:"median_ms"`
	P95MS     int64   `json:"p95_ms"`
	MaxMS     int64   `json:"max_ms"`
	PerSecond float64 `json:"per_second"`
}

// BenchLatencyOf summarises durations. An empty set answers a zero row rather
// than a percentile of nothing.
func BenchLatencyOf(durations []time.Duration) BenchLatency {
	if len(durations) == 0 {
		return BenchLatency{}
	}
	ordered := make([]int64, 0, len(durations))
	total := time.Duration(0)
	for _, duration := range durations {
		total += duration
		ordered = append(ordered, duration.Milliseconds())
	}
	sort.Slice(ordered, func(left, right int) bool { return ordered[left] < ordered[right] })
	middle := len(ordered) / 2
	median := ordered[middle]
	if len(ordered)%2 == 0 {
		median = (ordered[middle-1] + ordered[middle]) / 2
	}
	rank := func(percent int) int64 {
		index := (percent*len(ordered) + 99) / 100
		if index < 1 {
			index = 1
		}
		return ordered[index-1]
	}
	latency := BenchLatency{Samples: len(ordered), MedianMS: median, P95MS: rank(95), MaxMS: ordered[len(ordered)-1]}
	if total > 0 {
		latency.MeanMS = total.Milliseconds() / int64(len(ordered))
		latency.PerSecond = float64(len(ordered)) / total.Seconds()
	}
	return latency
}

// BenchRunCount is one attempt's phone-reported run count from the end-of-run
// summary: the runner executed a job more than once only when it was retried.
type BenchRunCount struct {
	AttemptID ids.UUID `json:"attempt_id"`
	Runs      int      `json:"runs"`
}

// BenchSummary is the one small MID 9903 message the phone sends when a run's
// outbox is empty: its own run counts and the deepest its outbox grew.
type BenchSummary struct {
	BenchID        string          `json:"bench_id"`
	MaxOutboxDepth int64           `json:"max_outbox_depth"`
	Runs           []BenchRunCount `json:"runs"`
}

// Validate refuses a summary for an unknown run id, a negative depth or more
// attempt rows than one bench can issue.
func (s BenchSummary) Validate() error {
	if !ValidBenchID(s.BenchID) || s.MaxOutboxDepth < 0 || s.MaxOutboxDepth > BenchMaxJobs {
		return ErrInvalid
	}
	if len(s.Runs) > BenchMaxJobs {
		return ErrInvalid
	}
	seen := make(map[ids.UUID]bool, len(s.Runs))
	for _, row := range s.Runs {
		if row.AttemptID.IsZero() || row.Runs < 1 || row.Runs > BenchMaxRunsPerAttempt || seen[row.AttemptID] {
			return ErrInvalid
		}
		seen[row.AttemptID] = true
	}
	return nil
}

// BenchErrs guard callers that mis-shape a run.
var (
	ErrBenchUnknownRun     = errors.New("combat: unknown client bench run")
	ErrBenchForbidden      = errors.New("combat: client bench upload is not the run's target account")
	ErrBenchJobUnknown     = errors.New("combat: client bench job index is not part of the run")
	ErrBenchUnavailable    = errors.New("combat: client bench delivery channel is not configured")
	ErrBenchOffline        = errors.New("combat: client bench target player is not online on the realtime poll")
	ErrBenchInvalidRequest = errors.New("combat: invalid client bench request")
	// ErrBenchSuperseded refuses the old phase-timing start shape (account_id
	// with per_mode and no battles).
	ErrBenchSuperseded = errors.New("combat: the old client bench is superseded; pick a player and a battle count")
)
