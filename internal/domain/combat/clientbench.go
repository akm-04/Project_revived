package combat

import (
	"errors"
	"regexp"
	"sort"
	"time"

	"gxb.local/backend/v2/internal/foundation/ids"
)

// CLIENT_BATTLE_ROUTE_V3 L2 phase-timing harness (owner request 2026-12-01).
// The bench never settles, never touches attempts, rewards or counters: it
// replays settled inputs on the client and on the server and compares the two.
const (
	// BenchMaxJobs bounds one run so an idle phone is never handed an
	// unbounded queue.
	BenchMaxJobs = 256
	// BenchMaxPerMode is the per-mode sample bound the operator command accepts.
	BenchMaxPerMode = 32
	// BenchBatchSize is the largest push one delivery carries (ruling 9's batch
	// bound reused for the harness channel).
	BenchBatchSize = 8
	// BenchIDBytes is the hex length of a run id.
	BenchIDBytes = 16
	// BenchMaxDeviceBytes bounds the device label an upload may carry.
	BenchMaxDeviceBytes = 128
	// BenchMaxCounter bounds the engine's draw and reseed counters, the same
	// 2^31-1 the ruling-14 upload bound uses.
	BenchMaxCounter = 1<<31 - 1
)

var benchIDPattern = regexp.MustCompile("^[0-9a-f]{32}$")

// ValidBenchID reports the lowercase hex32 run id the start command mints.
func ValidBenchID(value string) bool { return benchIDPattern.MatchString(value) }

// BenchResultKind is MID 9903's discriminant.
type BenchResultKind string

const (
	BenchUploaded BenchResultKind = "UPLOADED"
	BenchDeclined BenchResultKind = "DECLINED"
)

// BenchPrefix names the client source tree that ran the job (ruling 8): each
// prefix is qualified separately.
type BenchPrefix string

const (
	BenchPrefixSRC32 BenchPrefix = "src_32"
	BenchPrefixSRC64 BenchPrefix = "src_64"
)

func (p BenchPrefix) Valid() bool { return p == BenchPrefixSRC32 || p == BenchPrefixSRC64 }

// BenchJIT records the LuaJIT state the job ran under; "unknown" is honest when
// the runtime exposes no status (ruling 8 qualifies both states).
type BenchJIT string

const (
	BenchJITOn      BenchJIT = "on"
	BenchJITOff     BenchJIT = "off"
	BenchJITUnknown BenchJIT = "unknown"
)

func (j BenchJIT) Valid() bool {
	return j == BenchJITOn || j == BenchJITOff || j == BenchJITUnknown
}

// BenchRunState is the process-local lifecycle of one bench run.
type BenchRunState string

const (
	BenchPreparing BenchRunState = "PREPARING"
	BenchReady     BenchRunState = "READY"
	BenchFailed    BenchRunState = "FAILED"
)

// BenchMaxEngineMS and BenchMaxWallMS bound the client-reported durations; a
// job that runs longer than the engine budget is declined, so wall stays under
// a multiple of it.
const (
	BenchMaxEngineMS = MaxClientJobEngineMS
	BenchMaxWallMS   = 4 * MaxClientJobEngineMS
	BenchMaxMemoryKB = 64 << 20
)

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

// BenchUpload is one MID 9903 job result as the server validates it. The report
// itself is never uploaded; ReportSHA256 is the client's hash of the canonical
// report string.
type BenchUpload struct {
	BenchID      string
	JobIndex     int
	Result       BenchResultKind
	Outcome      Outcome
	ReportSHA256 string
	Draws        uint64
	Reseeds      uint64
	EngineMS     int64
	WallMS       int64
	Frames       int64
	MemoryBefore int64
	MemoryAfter  int64
	JIT          BenchJIT
	Prefix       BenchPrefix
	Device       string
	// DeclineReason belongs only to DECLINED.
	DeclineReason DeclineReason
}

// Validate refuses an upload the bench service must not record: the tagged
// fields are mutually exclusive, every counter is in range and the prefix and
// JIT values are registered.
func (u BenchUpload) Validate() error {
	if !ValidBenchID(u.BenchID) || u.JobIndex < 0 || u.JobIndex >= BenchMaxJobs ||
		u.EngineMS < 0 || u.EngineMS > BenchMaxEngineMS || u.WallMS < 0 || u.WallMS > BenchMaxWallMS ||
		u.Frames < 0 || u.MemoryBefore < 0 || u.MemoryAfter < 0 || u.MemoryBefore > BenchMaxMemoryKB || u.MemoryAfter > BenchMaxMemoryKB ||
		u.Draws > BenchMaxCounter || u.Reseeds > BenchMaxCounter ||
		!u.JIT.Valid() || !u.Prefix.Valid() || len(u.Device) > BenchMaxDeviceBytes {
		return ErrInvalid
	}
	switch u.Result {
	case BenchUploaded:
		if u.DeclineReason != "" || len(u.ReportSHA256) != 64 || !validHash(u.ReportSHA256) || u.Outcome.Star < 0 || u.Outcome.Star > 3 {
			return ErrInvalid
		}
		return nil
	case BenchDeclined:
		empty := u.DeclineReason.Valid() && u.ReportSHA256 == "" && u.Outcome == (Outcome{}) && u.Draws == 0 && u.Reseeds == 0
		if !empty {
			return ErrInvalid
		}
		return nil
	default:
		return ErrInvalid
	}
}

// BenchReference is the server's own resolution of the same prepared input and
// seed the job carries. It is the comparison baseline; it never becomes an
// attempt resolution.
type BenchReference struct {
	Outcome      Outcome
	ReportSHA256 string
	Draws        uint64
	Reseeds      uint64
	WallMS       int64
	CPUS         int64
}

// Matches reports the ruling-14 outcome identity plus the report hash, draws
// and reseeds of one client upload against the server reference.
func (r BenchReference) Matches(upload BenchUpload) bool {
	if upload.Result != BenchUploaded {
		return false
	}
	return upload.Outcome == r.Outcome && upload.ReportSHA256 == r.ReportSHA256 &&
		upload.Draws == r.Draws && upload.Reseeds == r.Reseeds
}

// BenchLatency is one duration distribution. Median is the true middle of the
// samples, P95 is nearest-rank, and PerSecond is the sequential rate the total
// duration implies.
type BenchLatency struct {
	Samples   int     `json:"samples"`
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
		latency.PerSecond = float64(len(ordered)) / total.Seconds()
	}
	return latency
}

// BenchErrs guards callers that mis-shape a run: the service refuses before a
// job is built or pushed.
var (
	ErrBenchUnknownRun     = errors.New("combat: unknown client bench run")
	ErrBenchForbidden      = errors.New("combat: client bench upload is not the run's target account")
	ErrBenchJobUnknown     = errors.New("combat: client bench job index is not part of the run")
	ErrBenchUnavailable    = errors.New("combat: client bench delivery channel is not configured")
	ErrBenchOffline        = errors.New("combat: client bench target account is not online on the realtime poll")
	ErrBenchInvalidRequest = errors.New("combat: invalid client bench request")
)
