package httpedge

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"gxb.local/backend/v2/internal/foundation/observability"
)

const clientBattleTestCorpus = "abcdef0123456789abcdef0123456789abcdef0123456789abcdef0123456789"

const clientBattleTestDeadline int64 = 1796042096

func clientBattleTestJob(t *testing.T, attempt, prepared string) ClientBattleJob {
	t.Helper()
	sum := sha256.Sum256([]byte(prepared))
	return ClientBattleJob{
		AttemptID: attempt, Mode: "TOP_FLOOR", EngineABI: "GXB_CLIENT_ENGINE_V1",
		CorpusID:    clientBattleTestCorpus,
		TransformID: "TOP_FLOOR_CLIENT_V1", SnapshotHash: strings.Repeat("a", 64),
		PreparedInputHash: hex.EncodeToString(sum[:]), StreamPolicy: clientBattleStreamPolicy,
		PreparedInput: json.RawMessage(prepared),
		Seed:          [6]uint32{1, 2, 3, 4, 5, 6}, DeadlineUnix: clientBattleTestDeadline,
	}
}

func clientBattleDeferral(t *testing.T, jobs ...struct{ attempt, prepared string }) *ClientBattleDeferral {
	t.Helper()
	deferral := &ClientBattleDeferral{}
	for _, row := range jobs {
		deferral.Jobs = append(deferral.Jobs, clientBattleTestJob(t, row.attempt, row.prepared))
	}
	return deferral
}

func TestClientBattleRequiredReplyExactBytesAndDeterministicOrder(t *testing.T) {
	required := clientBattleDeferral(t,
		struct{ attempt, prepared string }{"22222222-2222-4222-8222-222222222222", `{"b":2}`},
		struct{ attempt, prepared string }{"11111111-1111-4111-8111-111111111111", `{"a":1}`},
		struct{ attempt, prepared string }{"22222222-2222-4222-8222-222222222222", `{"b":2}`},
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
	want := `{"error_code":39901,"jobs":[` +
		`{"attempt_id":"11111111-1111-4111-8111-111111111111","mode":"TOP_FLOOR","engine_abi":"GXB_CLIENT_ENGINE_V1","corpus_id":"` + clientBattleTestCorpus + `","transform_id":"TOP_FLOOR_CLIENT_V1","snapshot_hash":"` + strings.Repeat("a", 64) + `","prepared_input_hash":"` + clientBattlePreparedHash(`{"a":1}`) + `","prepared_input":{"a":1},"stream":{"policy":"MRG32K3A_CLIENT_V1","seed":[1,2,3,4,5,6]},"deadline_unix":1796042096},` +
		`{"attempt_id":"22222222-2222-4222-8222-222222222222","mode":"TOP_FLOOR","engine_abi":"GXB_CLIENT_ENGINE_V1","corpus_id":"` + clientBattleTestCorpus + `","transform_id":"TOP_FLOOR_CLIENT_V1","snapshot_hash":"` + strings.Repeat("a", 64) + `","prepared_input_hash":"` + clientBattlePreparedHash(`{"b":2}`) + `","prepared_input":{"b":2},"stream":{"policy":"MRG32K3A_CLIENT_V1","seed":[1,2,3,4,5,6]},"deadline_unix":1796042096}]}`
	if string(encoded) != want {
		t.Fatalf("encoded %s\nwant    %s", encoded, want)
	}
}

func clientBattlePreparedHash(prepared string) string {
	sum := sha256.Sum256([]byte(prepared))
	return hex.EncodeToString(sum[:])
}

func TestClientBattleRequiredReplyRefusesMoreThanTheBatch(t *testing.T) {
	jobs := make([]struct{ attempt, prepared string }, 0, MaxClientBattleJobsPerReply+1)
	for index := 0; index <= MaxClientBattleJobsPerReply; index++ {
		attempt := strings.Repeat(string(rune('1'+index)), 8) + "-1111-4111-8111-111111111111"
		jobs = append(jobs, struct{ attempt, prepared string }{attempt, `{"a":1}`})
	}
	response, matched, overflow := clientBattleRequiredReply(clientBattleDeferral(t, jobs...))
	if !matched || !overflow || response.HTTPStatus != 0 {
		t.Fatalf("matched=%v overflow=%v response=%#v", matched, overflow, response)
	}
}

func TestClientBattleRequiredReplyIgnoresANonDeferralResponse(t *testing.T) {
	if _, matched, overflow := clientBattleRequiredReply(nil); matched || overflow {
		t.Fatalf("matched=%v overflow=%v", matched, overflow)
	}
}

func TestClientBattleRequiredReplyRefusesAnEmptyOrMalformedDeferral(t *testing.T) {
	malformed := clientBattleDeferral(t,
		struct{ attempt, prepared string }{"11111111-1111-4111-8111-111111111111", `{"a":1}`},
	)
	malformed.Malformed = true
	cases := map[string]*ClientBattleDeferral{
		"no jobs":   {},
		"malformed": malformed,
	}
	for name, required := range cases {
		t.Run(name, func(t *testing.T) {
			if _, matched, overflow := clientBattleRequiredReply(required); !matched || !overflow {
				t.Fatalf("matched=%v overflow=%v", matched, overflow)
			}
		})
	}
}

func TestClientBattleRequiredReplyRefusesAnUnpairedDescriptor(t *testing.T) {
	required := clientBattleDeferral(t,
		struct{ attempt, prepared string }{"11111111-1111-4111-8111-111111111111", `{"a":1}`},
	)
	required.Jobs[0].PreparedInputHash = strings.Repeat("b", 64)
	if _, matched, overflow := clientBattleRequiredReply(required); !matched || !overflow {
		t.Fatalf("matched=%v overflow=%v", matched, overflow)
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
		struct{ attempt, prepared string }{"11111111-1111-4111-8111-111111111111", `{"a":1}`},
	)
	router := NewRouter()
	if err := router.Register(18, DispatcherFunc(func(context.Context, DispatchRequest) Response {
		return Response{HTTPStatus: http.StatusInternalServerError, ClientBattle: required}
	})); err != nil {
		t.Fatal(err)
	}
	response := post(conformanceHandler(t, router, &countingMetrics{}, nil), `{"mid":18,"token":"bearer"}`)
	if response.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", response.Code, response.Body)
	}
	want := `{"error_code":39901,"jobs":[{"attempt_id":"11111111-1111-4111-8111-111111111111","mode":"TOP_FLOOR","engine_abi":"GXB_CLIENT_ENGINE_V1","corpus_id":"` + clientBattleTestCorpus + `","transform_id":"TOP_FLOOR_CLIENT_V1","snapshot_hash":"` + strings.Repeat("a", 64) + `","prepared_input_hash":"` + clientBattlePreparedHash(`{"a":1}`) + `","prepared_input":{"a":1},"stream":{"policy":"MRG32K3A_CLIENT_V1","seed":[1,2,3,4,5,6]},"deadline_unix":1796042096}]}`
	if got := strings.TrimSuffix(response.Body.String(), "\n"); got != want {
		t.Fatalf("body %s\nwant %s", got, want)
	}
}

func TestEdgeRefusesAnOverflowingClientBattleBatch(t *testing.T) {
	jobs := make([]struct{ attempt, prepared string }, 0, MaxClientBattleJobsPerReply+1)
	for index := 0; index <= MaxClientBattleJobsPerReply; index++ {
		attempt := strings.Repeat(string(rune('1'+index)), 8) + "-1111-4111-8111-111111111111"
		jobs = append(jobs, struct{ attempt, prepared string }{attempt, `{"a":1}`})
	}
	required := clientBattleDeferral(t, jobs...)
	router := NewRouter()
	if err := router.Register(18, DispatcherFunc(func(context.Context, DispatchRequest) Response {
		return Response{HTTPStatus: http.StatusInternalServerError, ClientBattle: required}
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
		struct{ attempt, prepared string }{"11111111-1111-4111-8111-111111111111", `{"a":1}`},
	)
	actor := observability.RequestActor{AccountUID: "7", PlayerID: 100001, SessionID: "session-a"}
	router := NewRouter()
	if err := router.Register(18, DispatcherFunc(func(ctx context.Context, _ DispatchRequest) Response {
		observability.NoteActor(ctx, actor)
		observability.NoteParamsFingerprint(ctx, [32]byte{1, 2, 3})
		observability.NoteClaim(ctx, 41)
		return Response{HTTPStatus: http.StatusInternalServerError, ClientBattle: required}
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
