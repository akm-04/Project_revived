package stockruntime

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"sort"
	"strconv"
	"strings"

	appcombat "gxb.local/backend/v2/internal/application/combat"
	rt "gxb.local/backend/v2/internal/application/realtimeauth"
	d "gxb.local/backend/v2/internal/domain/combat"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/protocol/httpedge"
)

// Client-bench refusal symbols of the L2 phase-timing harness. MID 9903 is an
// OTA harness wire, so the symbols are the bench's own; the body keeps the
// project's D5 35028 envelope like every other refusal.
const (
	clientBenchForbidden = "CLIENT_BENCH_FORBIDDEN"
	clientBenchUnknown   = "CLIENT_BENCH_UNKNOWN"
	clientBenchInvalid   = "CLIENT_BENCH_INVALID"
)

// ClientBenchUploadPort is the harness's process-local run store.
type ClientBenchUploadPort interface {
	RecordForActor(context.Context, identity.ActorContext, d.BenchUpload) (appcombat.ClientUploadState, error)
	// ReportDiffForActor compares a stored upload with the run's server
	// reference; the upload dispatcher logs one line when it diverges.
	ReportDiffForActor(context.Context, identity.ActorContext, d.BenchUpload) (d.BenchReportDiff, bool)
}

// ClientBenchUploadDispatcher serves MID 9903: one phone job result for the
// bench run the operator started. It authenticates the stock bearer and the
// gameplay context exactly as the stock dispatchers do, decodes the strict
// union from the exact payload bytes and hands the store its upload.
type ClientBenchUploadDispatcher struct {
	Authority rt.GameplayAuthorityPort
	Service   ClientBenchUploadPort
}

func (dispatcher ClientBenchUploadDispatcher) Dispatch(ctx context.Context, req httpedge.DispatchRequest) httpedge.Response {
	actor, failure := (HeroDispatcher{Authority: dispatcher.Authority}).actor(ctx, req)
	if failure != nil {
		// The bearer and the gameplay context are the stock auth path; a refusal
		// here is the same one every gameplay MID gets, logged so a harness run
		// never looks like a phone that stayed silent.
		log.Printf("combat bench upload refused: reason=auth status=%d", failure.HTTPStatus)
		return *failure
	}
	if dispatcher.Service == nil {
		log.Printf("combat bench upload refused: account=%s reason=not_composed", actor.AccountID.UUID().String())
		return failureReply(defect(nil))
	}
	upload, err := decodeClientBenchUpload(req.RawPayload)
	if err != nil {
		log.Printf("combat bench upload refused: account=%s reason=decode error=%v shape=%s", actor.AccountID.UUID().String(), err, benchWireShape(req.RawPayload, 1))
		return failureReply(malformed(clientBenchInvalid))
	}
	state, err := dispatcher.Service.RecordForActor(ctx, actor, upload)
	if err != nil {
		log.Printf("combat bench upload refused: bench_id=%s job=%d account=%s result=%s reason=%v", upload.BenchID, upload.JobIndex, actor.AccountID.UUID().String(), upload.Result, err)
		return failClientBenchUpload(err)
	}
	if state != appcombat.ClientUploadStored && state != appcombat.ClientUploadIdempotent {
		log.Printf("combat bench upload refused: bench_id=%s job=%d account=%s reason=no_acknowledgement", upload.BenchID, upload.JobIndex, actor.AccountID.UUID().String())
		return failureReply(defect(errors.New("client bench upload returned no acknowledgement state")))
	}
	log.Printf("combat bench upload accepted: bench_id=%s job=%d account=%s state=%s result=%s", upload.BenchID, upload.JobIndex, actor.AccountID.UUID().String(), state, upload.Result)
	if diff, mismatch := dispatcher.Service.ReportDiffForActor(ctx, actor, upload); mismatch {
		log.Printf("combat bench upload mismatch: bench_id=%s job=%d account=%s probe=%t client_bytes=%d server_bytes=%d self_test_ok=%t first_diff_chunk=%d first_diff_offset=%d",
			upload.BenchID, upload.JobIndex, actor.AccountID.UUID().String(), diff.Probe, diff.ClientBytes, diff.ServerBytes, diff.SelfTestOK, diff.FirstDiffChunk, diff.FirstDiffOffset)
	}
	return httpedge.Response{HTTPStatus: http.StatusOK, Body: map[string]any{"state": string(state)}}
}

func failClientBenchUpload(err error) httpedge.Response {
	switch {
	case errors.Is(err, d.ErrBenchForbidden):
		return clientBattleRefusal(http.StatusForbidden, clientBenchForbidden, err)
	case errors.Is(err, d.ErrBenchUnknownRun):
		return clientBattleRefusal(http.StatusConflict, clientBenchUnknown, err)
	case errors.Is(err, d.ErrBenchJobUnknown), errors.Is(err, d.ErrInvalid), errors.Is(err, d.ErrBenchInvalidRequest):
		response := failureReply(malformed(clientBenchInvalid))
		response.Cause = err
		return response
	default:
		return failureFromRows(nil, err)
	}
}

// clientBenchUploadEnvelope accepts only the harness fields plus the stock
// request wrapper. DisallowUnknownFields makes an unknown member a decode
// error; the tagged union rules stay explicit on raw members.
type clientBenchUploadEnvelope struct {
	MID        json.RawMessage `json:"mid"`
	Token      json.RawMessage `json:"token"`
	Region     json.RawMessage `json:"region"`
	Version    json.RawMessage `json:"v_"`
	AppVersion json.RawMessage `json:"app_v"`
	Platform   json.RawMessage `json:"platform"`

	BenchID      *string             `json:"bench_id"`
	JobIndex     json.RawMessage     `json:"job_index"`
	Result       *string             `json:"result"`
	Outcome      *clientBenchOutcome `json:"outcome"`
	ReportHash   *string             `json:"report_sha256"`
	Draws        json.RawMessage     `json:"draws"`
	Reseeds      json.RawMessage     `json:"reseeds"`
	EngineMS     json.RawMessage     `json:"engine_ms"`
	WallMS       json.RawMessage     `json:"wall_ms"`
	ClockSource  *string             `json:"clock_source"`
	Frames       json.RawMessage     `json:"frames"`
	MemoryBefore json.RawMessage     `json:"memory_kb_before"`
	MemoryAfter  json.RawMessage     `json:"memory_kb_after"`
	JIT          *string             `json:"jit"`
	Prefix       *string             `json:"prefix"`
	Device       *string             `json:"device"`
	JITVersion   *string             `json:"jit_version"`
	Arch         *string             `json:"arch"`
	ReportProbe  *clientBenchProbe   `json:"report_probe"`
	Decline      *string             `json:"decline_reason"`
}

// clientBenchProbe is the optional report diagnostic. report_probe carries the
// client's report length, its chunk size, one digest per chunk and a self-test
// digest of a fixed vector; the report bytes never travel.
type clientBenchProbe struct {
	Bytes    json.RawMessage `json:"bytes"`
	Chunk    json.RawMessage `json:"chunk"`
	Chunks   []string        `json:"chunks"`
	SelfTest *string         `json:"self_test"`
}

type clientBenchOutcome struct {
	Star        json.RawMessage `json:"star"`
	TimedOut    *bool           `json:"timed_out"`
	Frames      json.RawMessage `json:"frames"`
	ReportError *bool           `json:"report_error"`
}

var errClientBenchDecode = errors.New("client bench upload: invalid wire")

// decodeClientBenchUpload is MID 9903's strict decoder: duplicate keys, unknown
// fields, non-integer or out-of-range numbers and a non-canonical hash are
// refused before the store sees the upload.
func decodeClientBenchUpload(raw []byte) (d.BenchUpload, error) {
	if len(raw) == 0 || len(raw) > 1<<20 {
		return d.BenchUpload{}, errClientBenchDecode
	}
	if err := validateClientBattlePayload(raw); err != nil {
		return d.BenchUpload{}, errClientBenchDecode
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	decoder.DisallowUnknownFields()
	var envelope clientBenchUploadEnvelope
	if err := decoder.Decode(&envelope); err != nil {
		return d.BenchUpload{}, errClientBenchDecode
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return d.BenchUpload{}, errClientBenchDecode
	}
	upload, err := decodeClientBenchUnion(envelope)
	if err != nil {
		return d.BenchUpload{}, err
	}
	if err = upload.Validate(); err != nil {
		return d.BenchUpload{}, errClientBenchDecode
	}
	return upload, nil
}

// optionalLabel keeps an absent optional label empty; BenchUpload.Validate
// bounds the length of a present one.
func optionalLabel(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

func decodeClientBenchUnion(envelope clientBenchUploadEnvelope) (d.BenchUpload, error) {
	if envelope.BenchID == nil || envelope.Result == nil || envelope.JIT == nil || envelope.Prefix == nil || envelope.Device == nil {
		return d.BenchUpload{}, errClientBenchDecode
	}
	index, ok := exactInteger(envelope.JobIndex, 0, d.BenchMaxJobs-1)
	if !ok {
		return d.BenchUpload{}, errClientBenchDecode
	}
	engineMS, ok := exactInteger(envelope.EngineMS, 0, d.BenchMaxEngineMS)
	if !ok {
		return d.BenchUpload{}, errClientBenchDecode
	}
	wallMS, ok := exactInteger(envelope.WallMS, 0, d.BenchMaxWallMS)
	if !ok {
		return d.BenchUpload{}, errClientBenchDecode
	}
	frames, ok := exactInteger(envelope.Frames, 0, maxClientBattleCounter)
	if !ok {
		return d.BenchUpload{}, errClientBenchDecode
	}
	before, ok := exactInteger(envelope.MemoryBefore, 0, d.BenchMaxMemoryKB)
	if !ok {
		return d.BenchUpload{}, errClientBenchDecode
	}
	after, ok := exactInteger(envelope.MemoryAfter, 0, d.BenchMaxMemoryKB)
	if !ok {
		return d.BenchUpload{}, errClientBenchDecode
	}
	upload := d.BenchUpload{
		BenchID: *envelope.BenchID, JobIndex: int(index), EngineMS: engineMS, WallMS: wallMS, Frames: frames,
		MemoryBefore: before, MemoryAfter: after, JIT: d.BenchJIT(*envelope.JIT), Prefix: d.BenchPrefix(*envelope.Prefix),
		Device: *envelope.Device, JITVersion: optionalLabel(envelope.JITVersion), Arch: optionalLabel(envelope.Arch),
		ClockSource: d.BenchClockSource(optionalLabel(envelope.ClockSource)),
	}
	switch d.BenchResultKind(*envelope.Result) {
	case d.BenchUploaded:
		return decodeClientBenchUploaded(upload, envelope)
	case d.BenchDeclined:
		return decodeClientBenchDeclined(upload, envelope)
	default:
		return d.BenchUpload{}, errClientBenchDecode
	}
}

func decodeClientBenchUploaded(upload d.BenchUpload, envelope clientBenchUploadEnvelope) (d.BenchUpload, error) {
	if envelope.Decline != nil || envelope.Outcome == nil || envelope.ReportHash == nil || !d.ValidHash(*envelope.ReportHash) {
		return d.BenchUpload{}, errClientBenchDecode
	}
	probe, ok := decodeClientBenchProbe(envelope.ReportProbe)
	if !ok {
		return d.BenchUpload{}, errClientBenchDecode
	}
	outcome, ok := decodeClientBenchOutcome(envelope.Outcome)
	if !ok || outcome.Frames != upload.Frames {
		return d.BenchUpload{}, errClientBenchDecode
	}
	draws, ok := exactInteger(envelope.Draws, 0, d.BenchMaxCounter)
	if !ok {
		return d.BenchUpload{}, errClientBenchDecode
	}
	reseeds, ok := exactInteger(envelope.Reseeds, 0, d.BenchMaxCounter)
	if !ok {
		return d.BenchUpload{}, errClientBenchDecode
	}
	upload.Result = d.BenchUploaded
	upload.Outcome = outcome
	upload.ReportSHA256 = *envelope.ReportHash
	upload.ReportProbe = probe
	upload.Draws = uint64(draws)
	upload.Reseeds = uint64(reseeds)
	return upload, nil
}

// decodeClientBenchProbe validates the optional probe's own bounds: the report
// length, a chunk size that divides it into at most BenchProbeMaxChunks
// digests, one canonical digest per chunk and the self-test digest.
func decodeClientBenchProbe(raw *clientBenchProbe) (*d.BenchReportProbe, bool) {
	if raw == nil {
		return nil, true
	}
	if raw.SelfTest == nil || raw.Chunks == nil {
		return nil, false
	}
	bytesCount, ok := exactInteger(raw.Bytes, 1, d.BenchProbeMaxReportBytes)
	if !ok {
		return nil, false
	}
	chunk, ok := exactInteger(raw.Chunk, 1, d.BenchProbeMaxChunk)
	if !ok {
		return nil, false
	}
	if int64(len(raw.Chunks)) != (bytesCount+chunk-1)/chunk || len(raw.Chunks) > d.BenchProbeMaxChunks {
		return nil, false
	}
	for _, digest := range raw.Chunks {
		if !d.ValidHash(digest) {
			return nil, false
		}
	}
	if !d.ValidHash(*raw.SelfTest) {
		return nil, false
	}
	probe := d.BenchReportProbe{Bytes: bytesCount, Chunk: chunk, Chunks: raw.Chunks, SelfTest: *raw.SelfTest}
	if err := probe.Validate(); err != nil {
		return nil, false
	}
	return &probe, true
}

func decodeClientBenchDeclined(upload d.BenchUpload, envelope clientBenchUploadEnvelope) (d.BenchUpload, error) {
	if envelope.Decline == nil || envelope.Outcome != nil || envelope.ReportHash != nil || envelope.ReportProbe != nil ||
		len(envelope.Draws) != 0 || len(envelope.Reseeds) != 0 || upload.Frames != 0 {
		return d.BenchUpload{}, errClientBenchDecode
	}
	reason := d.DeclineReason(*envelope.Decline)
	if !reason.Valid() {
		return d.BenchUpload{}, errClientBenchDecode
	}
	upload.Result = d.BenchDeclined
	upload.DeclineReason = reason
	return upload, nil
}

func decodeClientBenchOutcome(outcome *clientBenchOutcome) (d.Outcome, bool) {
	star, ok := exactInteger(outcome.Star, 0, 3)
	if !ok {
		return d.Outcome{}, false
	}
	frames, ok := exactInteger(outcome.Frames, 0, maxClientBattleCounter)
	if !ok || outcome.TimedOut == nil || outcome.ReportError == nil {
		return d.Outcome{}, false
	}
	return d.Outcome{Star: star, TimedOut: *outcome.TimedOut, Frames: frames, ReportError: *outcome.ReportError}, true
}

// benchWireShape names a refused upload's keys with their JSON kinds so a decode
// refusal can be traced to one field: numbers are shown literally (counters and
// timings only), strings by length, nested objects one level deep.
func benchWireShape(raw []byte, depth int) string {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return "not_an_object(" + strconv.Itoa(len(raw)) + "B)"
	}
	keys := make([]string, 0, len(fields))
	for key := range fields {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, key := range keys {
		value := bytes.TrimSpace(fields[key])
		kind := "?"
		switch {
		case len(value) == 0:
		case value[0] == '{' && depth > 0:
			kind = benchWireShape(value, depth-1)
		case value[0] == '{':
			kind = "object"
		case value[0] == '[':
			kind = "array"
		case value[0] == '"':
			kind = "string(" + strconv.Itoa(len(value)-2) + ")"
		default:
			kind = string(value)
		}
		parts = append(parts, key+"="+kind)
	}
	return "{" + strings.Join(parts, " ") + "}"
}
