package httpedge

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	d "gxb.local/backend/v2/internal/domain/combat"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/observability"
)

func clientBattleTestJob(t *testing.T, attempt, prepared, deadline string) (d.ClientJob, json.RawMessage) {
	t.Helper()
	id, err := ids.ParseUUID(attempt)
	if err != nil {
		t.Fatal(err)
	}
	at, err := time.Parse(time.RFC3339, deadline)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte(prepared))
	job := d.ClientJob{
		AttemptID: id, Mode: "TOP_FLOOR", EngineABI: "GXB_CLIENT_ENGINE_V1",
		CorpusID:    "abcdef0123456789abcdef0123456789abcdef0123456789abcdef0123456789",
		TransformID: "TOP_FLOOR_CLIENT_V1", SnapshotHash: strings.Repeat("a", 64),
		PreparedInputHash: hex.EncodeToString(sum[:]), StreamPolicy: d.ClientEntropyPolicyVersion,
		Seed: [6]uint32{1, 2, 3, 4, 5, 6}, Deadline: at,
	}
	return job, json.RawMessage(prepared)
}

func clientBattleDeferral(t *testing.T, jobs ...struct {
	attempt, prepared, deadline string
}) *d.ClientBattleRequiredError {
	t.Helper()
	required := &d.ClientBattleRequiredError{}
	for _, row := range jobs {
		job, prepared := clientBattleTestJob(t, row.attempt, row.prepared, row.deadline)
		required.Jobs = append(required.Jobs, job)
		required.PreparedInputs = append(required.PreparedInputs, prepared)
	}
	return required
}

func TestClientBattleRequiredReplyExactBytesAndDeterministicOrder(t *testing.T) {
	required := clientBattleDeferral(t,
		struct{ attempt, prepared, deadline string }{"22222222-2222-4222-8222-222222222222", `{"b":2}`, "2026-11-30T12:34:56Z"},
		struct{ attempt, prepared, deadline string }{"11111111-1111-4111-8111-111111111111", `{"a":1}`, "2026-11-30T12:34:56Z"},
		struct{ attempt, prepared, deadline string }{"22222222-2222-4222-8222-222222222222", `{"b":2}`, "2026-11-30T12:34:56Z"},
	)
	response, matched, overflow := clientBattleRequiredReply(required)
	if !matched || overflow {
		t.Fatalf("matched=%v overflow=%v", matched, overflow)
	}
	if response.HTTPStatus != http.StatusOK || response.Body["error_code"] != ClientBattleRequiredCode {
		t.Fatalf("response=%d %#v", response.HTTPStatus, response.Body)
	}
	encoded, err := json.Marshal(response.JSON)
	if err != nil {
		t.Fatal(err)
	}
	corpus := "abcdef0123456789abcdef0123456789abcdef0123456789abcdef0123456789"
	want := `{"error_code":39901,"jobs":[` +
		`{"attempt_id":"11111111-1111-4111-8111-111111111111","mode":"TOP_FLOOR","engine_abi":"GXB_CLIENT_ENGINE_V1","corpus_id":"` + corpus + `","transform_id":"TOP_FLOOR_CLIENT_V1","snapshot_hash":"` + strings.Repeat("a", 64) + `","prepared_input_hash":"` + clientBattlePreparedHash(`{"a":1}`) + `","prepared_input":{"a":1},"stream":{"policy":"MRG32K3A_CLIENT_V1","seed":[1,2,3,4,5,6]},"deadline_unix":1796042096},` +
		`{"attempt_id":"22222222-2222-4222-8222-222222222222","mode":"TOP_FLOOR","engine_abi":"GXB_CLIENT_ENGINE_V1","corpus_id":"` + corpus + `","transform_id":"TOP_FLOOR_CLIENT_V1","snapshot_hash":"` + strings.Repeat("a", 64) + `","prepared_input_hash":"` + clientBattlePreparedHash(`{"b":2}`) + `","prepared_input":{"b":2},"stream":{"policy":"MRG32K3A_CLIENT_V1","seed":[1,2,3,4,5,6]},"deadline_unix":1796042096}]}`
	if string(encoded) != want {
		t.Fatalf("encoded %s\nwant    %s", encoded, want)
	}
}

func clientBattlePreparedHash(prepared string) string {
	sum := sha256.Sum256([]byte(prepared))
	return hex.EncodeToString(sum[:])
}

func TestClientBattleRequiredReplyRefusesMoreThanTheBatch(t *testing.T) {
	jobs := make([]struct{ attempt, prepared, deadline string }, 0, MaxClientBattleJobsPerReply+1)
	for index := 0; index <= MaxClientBattleJobsPerReply; index++ {
		attempt := strings.Repeat(string(rune('1'+index)), 8) + "-1111-4111-8111-111111111111"
		jobs = append(jobs, struct{ attempt, prepared, deadline string }{attempt, `{"a":1}`, "2026-11-30T12:34:56Z"})
	}
	response, matched, overflow := clientBattleRequiredReply(clientBattleDeferral(t, jobs...))
	if !matched || !overflow || response.HTTPStatus != 0 {
		t.Fatalf("matched=%v overflow=%v response=%#v", matched, overflow, response)
	}
}

func TestClientBattleRequiredReplyIgnoresOtherErrors(t *testing.T) {
	if _, matched, overflow := clientBattleRequiredReply(errors.New("other")); matched || overflow {
		t.Fatalf("matched=%v overflow=%v", matched, overflow)
	}
	if _, matched, overflow := clientBattleRequiredReply(nil); matched || overflow {
		t.Fatalf("nil matched=%v overflow=%v", matched, overflow)
	}
}

func TestClientBattleRequiredReplyFindsWrappedAndJoinedDeferrals(t *testing.T) {
	required := clientBattleDeferral(t,
		struct{ attempt, prepared, deadline string }{"11111111-1111-4111-8111-111111111111", "{\"a\":1}", "2026-11-30T12:34:56Z"},
	)
	cases := map[string]error{
		"wrapped": fmt.Errorf("mode resolve: %w", required),
		"joined":  errors.Join(errors.New("sibling failure"), required),
	}
	for name, cause := range cases {
		t.Run(name, func(t *testing.T) {
			response, matched, overflow := clientBattleRequiredReply(cause)
			if !matched || overflow {
				t.Fatalf("matched=%v overflow=%v", matched, overflow)
			}
			wire, ok := response.JSON.(clientBattleRequiredWire)
			if !ok || len(wire.Jobs) != 1 || wire.Jobs[0].AttemptID != "11111111-1111-4111-8111-111111111111" {
				t.Fatalf("reply=%#v", response.JSON)
			}
		})
	}
}

func TestClientBattleRequiredReplyRefusesAnEmptyOrMisalignedDeferral(t *testing.T) {
	aligned := clientBattleDeferral(t,
		struct{ attempt, prepared, deadline string }{"11111111-1111-4111-8111-111111111111", "{\"a\":1}", "2026-11-30T12:34:56Z"},
	)
	misaligned := *aligned
	misaligned.PreparedInputs = nil
	cases := map[string]*d.ClientBattleRequiredError{
		"no jobs":                 {},
		"prepared inputs missing": &misaligned,
	}
	for name, required := range cases {
		t.Run(name, func(t *testing.T) {
			if _, matched, overflow := clientBattleRequiredReply(required); !matched || !overflow {
				t.Fatalf("matched=%v overflow=%v", matched, overflow)
			}
		})
	}
}

func TestEdgeRejectsDuplicateClientBattleMembersAsInvalid(t *testing.T) {
	called := false
	router := NewRouter()
	if err := router.Register(9901, DispatcherFunc(func(context.Context, DispatchRequest) Response {
		called = true
		return Response{HTTPStatus: http.StatusOK, Body: map[string]any{"state": "STORED"}}
	})); err != nil {
		t.Fatal(err)
	}
	response := post(conformanceHandler(t, router, &countingMetrics{}, nil), `{"mid":9901,"attempt_id":"a","attempt_id":"b"}`)
	if called {
		t.Fatal("a duplicate-member upload reached the dispatcher")
	}
	if response.Code != http.StatusBadRequest || !strings.Contains(response.Body.String(), `"error":"CLIENT_BATTLE_INVALID"`) ||
		!strings.Contains(response.Body.String(), `"error_code":35028`) {
		t.Fatalf("status=%d body=%s", response.Code, response.Body)
	}
}

func TestEdgeAnswersTheClientBattleDeferralAs39901(t *testing.T) {
	required := clientBattleDeferral(t,
		struct{ attempt, prepared, deadline string }{"11111111-1111-4111-8111-111111111111", `{"a":1}`, "2026-11-30T12:34:56Z"},
	)
	router := NewRouter()
	if err := router.Register(18, DispatcherFunc(func(context.Context, DispatchRequest) Response {
		return Response{HTTPStatus: http.StatusInternalServerError, Cause: required}
	})); err != nil {
		t.Fatal(err)
	}
	response := post(conformanceHandler(t, router, &countingMetrics{}, nil), `{"mid":18,"token":"bearer"}`)
	if response.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", response.Code, response.Body)
	}
	corpus := "abcdef0123456789abcdef0123456789abcdef0123456789abcdef0123456789"
	want := `{"error_code":39901,"jobs":[{"attempt_id":"11111111-1111-4111-8111-111111111111","mode":"TOP_FLOOR","engine_abi":"GXB_CLIENT_ENGINE_V1","corpus_id":"` + corpus + `","transform_id":"TOP_FLOOR_CLIENT_V1","snapshot_hash":"` + strings.Repeat("a", 64) + `","prepared_input_hash":"` + clientBattlePreparedHash(`{"a":1}`) + `","prepared_input":{"a":1},"stream":{"policy":"MRG32K3A_CLIENT_V1","seed":[1,2,3,4,5,6]},"deadline_unix":1796042096}]}`
	if got := strings.TrimSuffix(response.Body.String(), "\n"); got != want {
		t.Fatalf("body %s\nwant %s", got, want)
	}
}

func TestEdgeRefusesAnOverflowingClientBattleBatch(t *testing.T) {
	jobs := make([]struct{ attempt, prepared, deadline string }, 0, MaxClientBattleJobsPerReply+1)
	for index := 0; index <= MaxClientBattleJobsPerReply; index++ {
		attempt := strings.Repeat(string(rune('1'+index)), 8) + "-1111-4111-8111-111111111111"
		jobs = append(jobs, struct{ attempt, prepared, deadline string }{attempt, `{"a":1}`, "2026-11-30T12:34:56Z"})
	}
	required := clientBattleDeferral(t, jobs...)
	router := NewRouter()
	if err := router.Register(18, DispatcherFunc(func(context.Context, DispatchRequest) Response {
		return Response{HTTPStatus: http.StatusInternalServerError, Cause: required}
	})); err != nil {
		t.Fatal(err)
	}
	response := post(conformanceHandler(t, router, &countingMetrics{}, nil), `{"mid":18,"token":"bearer"}`)
	if response.Code != http.StatusInternalServerError || !strings.Contains(response.Body.String(), `"error_code":35028`) {
		t.Fatalf("status=%d body=%s", response.Code, response.Body)
	}
	if strings.Contains(response.Body.String(), "39901") {
		t.Fatalf("an overflowing batch was delivered: %s", response.Body)
	}
}

func newClientBattleFormRequest(t *testing.T, payload string) *http.Request {
	t.Helper()
	request := httptest.NewRequest(http.MethodPost, "/", strings.NewReader("payload="+url.QueryEscape(payload)))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return request
}

func TestEdgeNeverCachesA39901ReplyAsUndelivered(t *testing.T) {
	required := clientBattleDeferral(t,
		struct{ attempt, prepared, deadline string }{"11111111-1111-4111-8111-111111111111", `{"a":1}`, "2026-11-30T12:34:56Z"},
	)
	actor := observability.RequestActor{AccountUID: "7", PlayerID: 100001, SessionID: "session-a"}
	router := NewRouter()
	if err := router.Register(18, DispatcherFunc(func(ctx context.Context, _ DispatchRequest) Response {
		observability.NoteActor(ctx, actor)
		observability.NoteParamsFingerprint(ctx, [32]byte{1, 2, 3})
		observability.NoteClaim(ctx, 41)
		return Response{HTTPStatus: http.StatusInternalServerError, Cause: required}
	})); err != nil {
		t.Fatal(err)
	}
	marker := &recordingMarker{}
	handler := conformanceHandler(t, router, &countingMetrics{}, nil)
	handler.Undelivered = marker
	writer := &failingWriter{err: errors.New("client disconnected")}
	request := newClientBattleFormRequest(t, `{"mid":18,"token":"bearer","region":1}`)
	handler.ServeHTTP(writer, request)
	if len(marker.marks) != 0 {
		t.Fatalf("a 39901 reply was marked undelivered: %+v", marker.marks)
	}
}
