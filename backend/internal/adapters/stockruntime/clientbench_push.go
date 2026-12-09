package stockruntime

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	d "gxb.local/backend/v2/internal/domain/combat"
	"gxb.local/backend/v2/internal/domain/identity"
	domainrt "gxb.local/backend/v2/internal/domain/realtimeauth"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/protocol/mids"
	rt "gxb.local/backend/v2/internal/protocol/realtime"
)

// The harness's push half (CLIENT_BATTLE_ROUTE_V3 L2 phase-timing harness): the
// API process builds a bench run; this process owns the realtime poll, so the
// bench command hands each batch here over a loopback, token-authenticated
// channel and the frame goes out MID 9902 on the account's live World session.
// It is harness-only surface, closed unless the channel is configured.

// BenchPushPath is the harness channel's one route.
const BenchPushPath = "/internal/v1/combat/bench/push"

// DefaultBenchPushBodyBytes bounds one push request; eight ruling-7 jobs with
// their prepared inputs stay far below it.
const DefaultBenchPushBodyBytes int64 = 1 << 20

// BenchPushTokenHeader carries the channel token in constant time.
const BenchPushTokenHeader = "X-GXB-Bench-Token"

// BenchPushRequest is one delivery call: an account, a run and at most eight
// wire jobs. A probe carries no jobs and only asks whether the account is live.
type BenchPushRequest struct {
	AccountID string            `json:"account_id,omitempty"`
	PlayerID  int64             `json:"player_id,omitempty"`
	ServerID  int64             `json:"server_id,omitempty"`
	BenchID   string            `json:"bench_id"`
	JIT       string            `json:"jit"`
	Total     int               `json:"total_jobs"`
	Probe     bool              `json:"probe"`
	Jobs      []json.RawMessage `json:"jobs"`
}

// BenchPushReply reports the resolved live session, its account (needed to
// fence the run) and how many jobs went out.
type BenchPushReply struct {
	Online          bool   `json:"online"`
	AccountID       string `json:"account_id,omitempty"`
	PlayerID        int64  `json:"player_id,omitempty"`
	LogicalServerID int64  `json:"logical_server_id,omitempty"`
	ContextID       string `json:"context_id,omitempty"`
	Pushed          int    `json:"pushed,omitempty"`
	Error           string `json:"error,omitempty"`
}

// BenchPushHandler serves the harness channel from the realtime process.
type BenchPushHandler struct {
	Token     string
	Registry  *ConnectionRegistry
	Publisher RealtimePublisher
}

// Handler mounts the one route.
func (handler BenchPushHandler) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc(BenchPushPath, handler.serve)
	return mux
}

func (handler BenchPushHandler) serve(w http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if handler.Token == "" || !benchTokenEqual(request.Header.Get(BenchPushTokenHeader), handler.Token) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if handler.Registry == nil {
		http.Error(w, "bench channel is not composed", http.StatusServiceUnavailable)
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, request.Body, DefaultBenchPushBodyBytes))
	if err != nil {
		http.Error(w, "body", http.StatusRequestEntityTooLarge)
		return
	}
	call, err := decodeBenchPush(body)
	if err != nil {
		http.Error(w, "invalid bench push", http.StatusBadRequest)
		return
	}
	session, live := handler.benchSession(call)
	if !live {
		log.Printf("combat bench push: bench_id=%s jobs=%d result=offline", call.BenchID, len(call.Jobs))
		writeBenchReply(w, BenchPushReply{Online: false})
		return
	}
	metadata, ok := session.Metadata()
	if !ok {
		log.Printf("combat bench push: bench_id=%s jobs=%d result=no_session_metadata", call.BenchID, len(call.Jobs))
		writeBenchReply(w, BenchPushReply{Online: false})
		return
	}
	accountLabel := metadata.AccountID.UUID().String()
	reply := BenchPushReply{Online: true, AccountID: accountLabel, PlayerID: int64(metadata.PlayerID), LogicalServerID: int64(metadata.LogicalServerID), ContextID: metadata.ContextID.UUID().String()}
	if call.Probe {
		log.Printf("combat bench push: bench_id=%s account=%s jobs=0 result=probe generation=%d role=%s room=%d", call.BenchID, accountLabel, metadata.RegistryGeneration, metadata.PhysicalRole, metadata.RoomID)
		writeBenchReply(w, reply)
		return
	}
	payload, err := benchPushFrame(call)
	if err != nil {
		log.Printf("combat bench push: bench_id=%s account=%s jobs=%d result=invalid error=%v", call.BenchID, accountLabel, len(call.Jobs), err)
		reply.Error = err.Error()
		writeBenchReply(w, reply)
		return
	}
	// The channel is harness delivery, not a durable notice: it waits for the
	// writer like every direct push so the caller records what went out.
	pushContext, cancel := context.WithTimeout(request.Context(), 5*time.Second)
	defer cancel()
	if err = handler.Publisher.PublishDirect(pushContext, session, mids.MIDClientBenchPush, payload); err != nil {
		log.Printf("combat bench push: bench_id=%s account=%s jobs=%d result=refused generation=%d error=%v", call.BenchID, accountLabel, len(call.Jobs), metadata.RegistryGeneration, err)
		reply.Error = err.Error()
		writeBenchReply(w, reply)
		return
	}
	log.Printf("combat bench push: bench_id=%s account=%s jobs=%d result=delivered generation=%d role=%s room=%d", call.BenchID, accountLabel, len(call.Jobs), metadata.RegistryGeneration, metadata.PhysicalRole, metadata.RoomID)
	reply.Pushed = len(call.Jobs)
	writeBenchReply(w, reply)
}

// benchSession resolves the live World session by the account id the old form
// carried or by the player the shared picker returns.
func (handler BenchPushHandler) benchSession(call BenchPushRequest) (SessionHandle, bool) {
	if call.AccountID != "" {
		account, err := identity.AccountIDFrom(mustParseUUID(call.AccountID))
		if err != nil {
			return SessionHandle{}, false
		}
		return newestBenchSession(handler.Registry.ByAccountRole(account, domainrt.World))
	}
	if call.PlayerID <= 0 || handler.Registry == nil {
		return SessionHandle{}, false
	}
	matched := make([]SessionHandle, 0)
	for _, handle := range handler.Registry.ByPlayerRole(identity.PlayerID(call.PlayerID), domainrt.World) {
		metadata, ok := handle.Metadata()
		if !ok {
			continue
		}
		if call.ServerID > 0 && int64(metadata.LogicalServerID) != call.ServerID {
			continue
		}
		matched = append(matched, handle)
	}
	return newestBenchSession(matched)
}

// newestBenchSession picks the newest admitted generation: the bench belongs
// to the socket a reconnecting client is actually reading.
func newestBenchSession(handles []SessionHandle) (SessionHandle, bool) {
	if len(handles) == 0 {
		return SessionHandle{}, false
	}
	return handles[len(handles)-1], true
}

func writeBenchReply(w http.ResponseWriter, reply BenchPushReply) {
	body, err := json.Marshal(reply)
	if err != nil {
		http.Error(w, "reply", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
}

func benchTokenEqual(given, expected string) bool {
	if len(given) != len(expected) || expected == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(given), []byte(expected)) == 1
}

func mustParseUUID(value string) ids.UUID {
	parsed, err := ids.ParseUUID(value)
	if err != nil || parsed.String() != value {
		return ids.UUID{}
	}
	return parsed
}

// decodeBenchPush refuses unknown fields, duplicate members and a probe that
// carries jobs (or a delivery that carries none).
func decodeBenchPush(raw []byte) (BenchPushRequest, error) {
	if len(raw) == 0 {
		return BenchPushRequest{}, errors.New("empty")
	}
	if err := validateClientBattlePayload(raw); err != nil {
		return BenchPushRequest{}, err
	}
	decoder := json.NewDecoder(strings.NewReader(string(raw)))
	decoder.DisallowUnknownFields()
	var call BenchPushRequest
	if err := decoder.Decode(&call); err != nil {
		return BenchPushRequest{}, err
	}
	if call.Probe && len(call.Jobs) != 0 {
		return BenchPushRequest{}, errors.New("probe carries jobs")
	}
	if !call.Probe && (!d.ValidBenchID(call.BenchID) || !d.BenchJIT(call.JIT).Valid() ||
		len(call.Jobs) < 1 || len(call.Jobs) > d.BenchBatchSize) {
		return BenchPushRequest{}, errors.New("bench id, jit or batch size")
	}
	if call.AccountID != "" {
		if mustParseUUID(call.AccountID).IsZero() {
			return BenchPushRequest{}, errors.New("account")
		}
	} else if call.PlayerID <= 0 || call.ServerID <= 0 {
		return BenchPushRequest{}, errors.New("player and server")
	}
	return call, nil
}

// benchPushFrame builds the exact MID 9902 value tree: the run id, the JIT
// switch and the ruling-7 jobs with their bench id and index.
func benchPushFrame(call BenchPushRequest) (map[string]any, error) {
	jobs := make([]any, 0, len(call.Jobs))
	for _, raw := range call.Jobs {
		value, err := normalBenchJSON(raw)
		if err != nil {
			return nil, err
		}
		job, ok := value.(map[string]any)
		if !ok {
			return nil, errors.New("job is not an object")
		}
		if job["bench_id"] != call.BenchID {
			return nil, errors.New("job bench id")
		}
		jobs = append(jobs, job)
	}
	frame := map[string]any{"bench_id": call.BenchID, "jit": call.JIT, "jobs": jobs}
	if call.Total > 0 {
		frame["total_jobs"] = int64(call.Total)
	}
	return frame, nil
}

// normalBenchJSON converts one job's JSON into the value tree both the AMF3 and
// the JSON frame encoders accept: exact integers become int64, other numbers
// float64, objects map[string]any and arrays []any.
func normalBenchJSON(raw json.RawMessage) (any, error) {
	decoder := json.NewDecoder(strings.NewReader(string(raw)))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return nil, err
	}
	return normalBenchValue(value)
}

func normalBenchValue(value any) (any, error) {
	switch typed := value.(type) {
	case json.Number:
		if integer, err := strconv.ParseInt(typed.String(), 10, 64); err == nil {
			return integer, nil
		}
		fraction, err := strconv.ParseFloat(typed.String(), 64)
		if err != nil {
			return nil, errors.New("number")
		}
		return fraction, nil
	case map[string]any:
		out := make(map[string]any, len(typed))
		for key, item := range typed {
			converted, err := normalBenchValue(item)
			if err != nil {
				return nil, err
			}
			out[key] = converted
		}
		return out, nil
	case []any:
		out := make([]any, len(typed))
		for index, item := range typed {
			converted, err := normalBenchValue(item)
			if err != nil {
				return nil, err
			}
			out[index] = converted
		}
		return out, nil
	default:
		return value, nil
	}
}

// NewClientBenchPushRegistry registers MID 9902 as a World direct push with the
// harness payload schema frozen at construction.
func NewClientBenchPushRegistry() (rt.EventRegistry, error) {
	return rt.NewEventRegistry([]rt.DirectRegistration{{
		MID: mids.MIDClientBenchPush, Roles: []rt.Role{rt.World}, Validate: validateClientBenchPush,
	}}, nil)
}

// validateClientBenchPush proves the frame carries only a well-formed harness
// batch; a malformed payload never reaches a phone.
func validateClientBenchPush(payload any) error {
	object, ok := payload.(map[string]any)
	if !ok {
		return errors.New("bench push payload is not an object")
	}
	benchID, _ := object["bench_id"].(string)
	jit, _ := object["jit"].(string)
	if !d.ValidBenchID(benchID) || !d.BenchJIT(jit).Valid() {
		return errors.New("bench push run fields")
	}
	if total, present := object["total_jobs"]; present {
		value, ok := total.(int64)
		if !ok || value < 1 || value > d.BenchMaxJobs {
			return errors.New("bench push total jobs")
		}
	}
	jobs, ok := object["jobs"].([]any)
	if !ok || len(jobs) < 1 || len(jobs) > d.BenchBatchSize {
		return errors.New("bench push batch")
	}
	for _, item := range jobs {
		job, ok := item.(map[string]any)
		if !ok {
			return errors.New("bench push job is not an object")
		}
		if err := validateClientBenchJob(job, benchID); err != nil {
			return err
		}
	}
	return nil
}

func validateClientBenchJob(job map[string]any, benchID string) error {
	attemptID, _ := job["attempt_id"].(string)
	mode, _ := job["mode"].(string)
	engineABI, _ := job["engine_abi"].(string)
	corpusID, _ := job["corpus_id"].(string)
	transformID, _ := job["transform_id"].(string)
	snapshotHash, _ := job["snapshot_hash"].(string)
	inputHash, _ := job["prepared_input_hash"].(string)
	jobBenchID, _ := job["bench_id"].(string)
	if mustParseUUID(attemptID).IsZero() || mode == "" || !d.ValidEngineABI(engineABI) || !d.ValidHash(corpusID) ||
		transformID == "" || len(transformID) > 128 || !d.ValidHash(snapshotHash) || !d.ValidHash(inputHash) || jobBenchID != benchID {
		return errors.New("bench push job identity")
	}
	if _, ok := job["prepared_input"].(map[string]any); !ok {
		return errors.New("bench push job input")
	}
	deadline, ok := job["deadline_unix"].(int64)
	if !ok || deadline <= 0 {
		return errors.New("bench push job deadline")
	}
	if _, ok := job["job_index"].(int64); !ok {
		return errors.New("bench push job index")
	}
	stream, ok := job["stream"].(map[string]any)
	if !ok || stream["policy"] != d.ClientEntropyPolicyVersion {
		return errors.New("bench push job stream")
	}
	seed, ok := stream["seed"].([]any)
	if !ok || len(seed) != 6 {
		return errors.New("bench push job seed")
	}
	for _, word := range seed {
		value, ok := word.(int64)
		if !ok || value < 0 || value > 4294967295 {
			return errors.New("bench push job seed word")
		}
	}
	return nil
}
