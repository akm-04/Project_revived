package combat

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"regexp"
	"sort"
	"strings"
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
	// BenchMaxRuntimeLabelBytes bounds the optional LuaJIT version and
	// architecture labels the upload may carry.
	BenchMaxRuntimeLabelBytes = 64
	// BenchMaxCounter bounds the engine's draw and reseed counters, the same
	// 2^31-1 the ruling-14 upload bound uses.
	BenchMaxCounter = 1<<31 - 1
	// BenchProbeMaxReportBytes is the ruling-14 canonical report bound; a
	// report probe can never describe more.
	BenchProbeMaxReportBytes = 512 << 10
	// BenchProbeMaxChunk and BenchProbeMaxChunks bound the probe a phone may
	// send: a chunk is at least one byte and at most 64 KiB, and a probe carries
	// at most 4096 digests (a quarter of the escaped body budget).
	BenchProbeMaxChunk  = 64 << 10
	BenchProbeMaxChunks = 4096
	// BenchMaxDeliveryJobs and BenchDefaultDeliveryJobs bound the
	// delivery-throughput mode the owner requested on 2026-12-08.
	BenchMaxDeliveryJobs     = 100
	BenchDefaultDeliveryJobs = 50
	// BenchKindTiming is the settled-input timing bench (T0074); BenchKindDelivery
	// pushes real MID 9901 jobs through the shipped overlay.
	BenchKindTiming   = "timing"
	BenchKindDelivery = "delivery"
	// BenchReportChunkBytes is the fixed chunk size of the full-report upload a
	// mismatched job triggers (CLIENT_BATTLE_DETERMINISTIC_MATH_V1 rule 5). 32
	// KiB keeps one URL-encoded MID 9903 body under the ordinary form cap.
	BenchReportChunkBytes = 32 << 10
	// BenchReportMaxChunks bounds the chunks of one BenchProbeMaxReportBytes
	// report at BenchReportChunkBytes each.
	BenchReportMaxChunks = (BenchProbeMaxReportBytes + BenchReportChunkBytes - 1) / BenchReportChunkBytes
)

// BenchProbeSelfTestInput is the fixed vector the phone hashes with the same
// overlay SHA-256 it applies to the report. It is longer than one SHA block, so
// a broken multi-block loop cannot pass; the server hashes it with Go's SHA-256.
var BenchProbeSelfTestInput = []byte(strings.Repeat("a", 1000))

// BenchReportProbe is the optional MID 9903 diagnostic that locates a report
// divergence: the client's byte length, its chunk size and one digest per
// chunk of its canonical report bytes. It never carries report bytes.
type BenchReportProbe struct {
	Bytes    int64
	Chunk    int64
	Chunks   []string
	SelfTest string
}

// Validate refuses a probe outside the bounds the wire decoder accepts.
func (p BenchReportProbe) Validate() error {
	if p.Bytes < 1 || p.Bytes > BenchProbeMaxReportBytes || p.Chunk < 1 || p.Chunk > BenchProbeMaxChunk {
		return ErrInvalid
	}
	expected := (p.Bytes + p.Chunk - 1) / p.Chunk
	if int64(len(p.Chunks)) != expected || len(p.Chunks) > BenchProbeMaxChunks {
		return ErrInvalid
	}
	for _, chunk := range p.Chunks {
		if !validHash(chunk) {
			return ErrInvalid
		}
	}
	if !validHash(p.SelfTest) {
		return ErrInvalid
	}
	return nil
}

// BenchReportDiff locates one mismatch on the server side. FirstDiffChunk is
// the zero-based chunk index of the first divergence and FirstDiffOffset the
// server report byte where that chunk starts, so a 512-byte chunk pins the
// divergence to one window; ServerExcerpt is that window of the server text.
// All fields are zero (FirstDiffChunk -1) when the probe is absent or the
// reports agree.
type BenchReportDiff struct {
	Probe           bool
	ClientBytes     int64
	ServerBytes     int64
	SelfTestOK      bool
	FirstDiffChunk  int
	FirstDiffOffset int64
	ServerExcerpt   string
}

var benchIDPattern = regexp.MustCompile("^[0-9a-f]{32}$")

// ValidBenchID reports the lowercase hex32 run id the start command mints.
func ValidBenchID(value string) bool { return benchIDPattern.MatchString(value) }

// BenchResultKind is MID 9903's discriminant.
type BenchResultKind string

const (
	BenchUploaded BenchResultKind = "UPLOADED"
	BenchDeclined BenchResultKind = "DECLINED"
	// BenchReportUpload is the MID 9903 discriminator of one full-report chunk.
	// It is never a stored job result.
	BenchReportUpload BenchResultKind = "REPORT"
)

// BenchReportChunk is one piece of a mismatched job's full report. The server
// asks for the report after it records the diverge; the phone uploads the
// chunks in order and the server assembles them before persisting the evidence.
type BenchReportChunk struct {
	BenchID      string
	JobIndex     int
	Bytes        int64
	ChunkIndex   int64
	ChunkCount   int64
	Data         []byte
	ReportSHA256 string
}

// Validate refuses a chunk outside the fixed chunk plan the server expects, so
// a short or reordered upload cannot pass as the report.
func (c BenchReportChunk) Validate() error {
	if !ValidBenchID(c.BenchID) || c.JobIndex < 0 || c.JobIndex >= BenchMaxJobs {
		return ErrInvalid
	}
	if c.Bytes < 1 || c.Bytes > BenchProbeMaxReportBytes || !validHash(c.ReportSHA256) {
		return ErrInvalid
	}
	expected := (c.Bytes + BenchReportChunkBytes - 1) / BenchReportChunkBytes
	if c.ChunkCount != expected || c.ChunkIndex < 0 || c.ChunkIndex >= expected {
		return ErrInvalid
	}
	start := c.ChunkIndex * BenchReportChunkBytes
	want := min(BenchReportChunkBytes, c.Bytes-start)
	if int64(len(c.Data)) != want {
		return ErrInvalid
	}
	return nil
}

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

// BenchFaults is the harness-only fault plan of one delivery run
// (T0137; owner request 2026-12-08). Each k applies to every k-th MID 9901
// request of the run; zero or one disables that fault.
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

// BenchClockSource names the clock a phone measured its durations with: the
// host's socket.gettime wall clock, or os.clock (process CPU) when the runtime
// exposes no socket module. An older client sends none. The server reference
// always measures wall time, so a ratio against os.clock is unlike clocks and
// the status labels it.
type BenchClockSource string

const (
	BenchClockWall    BenchClockSource = "socket.gettime"
	BenchClockCPU     BenchClockSource = "os.clock"
	BenchClockUnknown BenchClockSource = ""
)

func (source BenchClockSource) Valid() bool {
	return source == BenchClockUnknown || source == BenchClockWall || source == BenchClockCPU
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
	// ClockSource names the clock behind EngineMS and WallMS; empty on a client
	// that predates the field.
	ClockSource  BenchClockSource
	Frames       int64
	MemoryBefore int64
	MemoryAfter  int64
	JIT          BenchJIT
	Prefix       BenchPrefix
	Device       string
	// JITVersion and Arch are the optional runtime labels the overlay reads from
	// jit.version and jit.arch. They are empty when the runtime exposes no jit
	// table, and an old client sends neither.
	JITVersion string
	Arch       string
	// ReportProbe belongs only to UPLOADED and is optional: an old client omits it.
	ReportProbe *BenchReportProbe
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
		!u.JIT.Valid() || !u.Prefix.Valid() || !u.ClockSource.Valid() || len(u.Device) > BenchMaxDeviceBytes ||
		len(u.JITVersion) > BenchMaxRuntimeLabelBytes || len(u.Arch) > BenchMaxRuntimeLabelBytes {
		return ErrInvalid
	}
	switch u.Result {
	case BenchUploaded:
		if u.DeclineReason != "" || len(u.ReportSHA256) != 64 || !validHash(u.ReportSHA256) || u.Outcome.Star < 0 || u.Outcome.Star > 3 {
			return ErrInvalid
		}
		if u.ReportProbe != nil {
			return u.ReportProbe.Validate()
		}
		return nil
	case BenchDeclined:
		empty := u.DeclineReason.Valid() && u.ReportSHA256 == "" && u.Outcome == (Outcome{}) && u.Draws == 0 && u.Reseeds == 0 && u.ReportProbe == nil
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
	// Report is the server's canonical report bytes, kept only in the
	// process-local run (bounded by the ruling-14 512 KiB report and
	// BenchMaxJobs) so a mismatch can show where the text diverges. It is freed
	// with the run and never stored.
	Report  []byte
	Draws   uint64
	Reseeds uint64
	WallMS  int64
	// ProcessCPUS is this API process's CPU over the same run phase. It counts
	// every other goroutine in the process; it is not isolated engine CPU.
	ProcessCPUS int64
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

// SameResult reports that two uploads carry exactly the same measurement for
// one job. A phone retries a lost acknowledgement with the body it built once,
// so an identical retry is idempotent; anything else for a stored index is a
// conflicting result.
func (u BenchUpload) SameResult(other BenchUpload) bool {
	if u.BenchID != other.BenchID || u.JobIndex != other.JobIndex || u.Result != other.Result ||
		u.Outcome != other.Outcome || u.ReportSHA256 != other.ReportSHA256 || u.Draws != other.Draws ||
		u.Reseeds != other.Reseeds || u.EngineMS != other.EngineMS || u.WallMS != other.WallMS ||
		u.ClockSource != other.ClockSource || u.Frames != other.Frames ||
		u.MemoryBefore != other.MemoryBefore || u.MemoryAfter != other.MemoryAfter ||
		u.JIT != other.JIT || u.Prefix != other.Prefix || u.Device != other.Device ||
		u.JITVersion != other.JITVersion || u.Arch != other.Arch ||
		u.DeclineReason != other.DeclineReason {
		return false
	}
	if (u.ReportProbe == nil) != (other.ReportProbe == nil) {
		return false
	}
	if u.ReportProbe == nil {
		return true
	}
	left, right := *u.ReportProbe, *other.ReportProbe
	if left.Bytes != right.Bytes || left.Chunk != right.Chunk || left.SelfTest != right.SelfTest ||
		len(left.Chunks) != len(right.Chunks) {
		return false
	}
	for index := range left.Chunks {
		if left.Chunks[index] != right.Chunks[index] {
			return false
		}
	}
	return true
}

// DiffBenchReport compares a phone probe with the server reference report.
// Without a probe it answers only the server's byte length.
func DiffBenchReport(reference BenchReference, probe *BenchReportProbe) BenchReportDiff {
	diff := BenchReportDiff{FirstDiffChunk: -1, ServerBytes: int64(len(reference.Report))}
	if probe == nil {
		return diff
	}
	diff.Probe = true
	diff.ClientBytes = probe.Bytes
	sum := sha256.Sum256(BenchProbeSelfTestInput)
	diff.SelfTestOK = probe.SelfTest == hex.EncodeToString(sum[:])
	chunk := int(probe.Chunk)
	serverChunks := (len(reference.Report) + chunk - 1) / chunk
	total := max(len(probe.Chunks), serverChunks)
	for index := 0; index < total; index++ {
		if index >= len(probe.Chunks) || index >= serverChunks {
			diff.FirstDiffChunk = index
			break
		}
		start := index * chunk
		end := min(start+chunk, len(reference.Report))
		serverSum := sha256.Sum256(reference.Report[start:end])
		if probe.Chunks[index] != hex.EncodeToString(serverSum[:]) {
			diff.FirstDiffChunk = index
			break
		}
	}
	if diff.FirstDiffChunk >= 0 {
		offset := diff.FirstDiffChunk * chunk
		if offset > len(reference.Report) {
			offset = len(reference.Report)
		}
		diff.FirstDiffOffset = int64(offset)
		diff.ServerExcerpt = string(reference.Report[offset:min(offset+chunk, len(reference.Report))])
	}
	return diff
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
