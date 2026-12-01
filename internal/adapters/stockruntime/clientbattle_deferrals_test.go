package stockruntime

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	d "gxb.local/backend/v2/internal/domain/combat"
	"gxb.local/backend/v2/internal/foundation/clock"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/protocol/httpedge"
	"gxb.local/backend/v2/internal/protocol/limits"
)

const clientBattleAdapterCorpus = "abcdef0123456789abcdef0123456789abcdef0123456789abcdef0123456789"

func clientBattleDomainJob(t *testing.T, attempt, prepared string) (d.ClientJob, []byte) {
	t.Helper()
	id, err := ids.ParseUUID(attempt)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte(prepared))
	return d.ClientJob{
		AttemptID: id, Mode: "TOP_FLOOR", EngineABI: d.ClientEngineABI,
		CorpusID:    clientBattleAdapterCorpus,
		TransformID: "TOP_FLOOR_CLIENT_V1", SnapshotHash: strings.Repeat("a", 64),
		PreparedInputHash: hex.EncodeToString(sum[:]), StreamPolicy: d.ClientEntropyPolicyVersion,
		Seed: [6]uint32{1, 2, 3, 4, 5, 6}, Deadline: time.Unix(1796042096, 0).UTC(),
	}, []byte(prepared)
}

func clientBattleDomainDeferral(t *testing.T, jobs ...struct{ attempt, prepared string }) *d.ClientBattleRequiredError {
	t.Helper()
	required := &d.ClientBattleRequiredError{}
	for _, row := range jobs {
		job, prepared := clientBattleDomainJob(t, row.attempt, row.prepared)
		required.Jobs = append(required.Jobs, job)
		required.PreparedInputs = append(required.PreparedInputs, prepared)
	}
	return required
}

func clientBattleTranslatedDispatch(t *testing.T, cause error) httpedge.Response {
	t.Helper()
	adapter := ClientBattleDeferrals{Next: httpedge.DispatcherFunc(func(context.Context, httpedge.DispatchRequest) httpedge.Response {
		return httpedge.Response{HTTPStatus: http.StatusInternalServerError, Cause: cause}
	})}
	return adapter.Dispatch(context.Background(), httpedge.DispatchRequest{})
}

func TestClientBattleDeferralsTranslatesWrappedAndJoinedDomainErrors(t *testing.T) {
	required := clientBattleDomainDeferral(t,
		struct{ attempt, prepared string }{"11111111-1111-4111-8111-111111111111", `{"a":1}`},
	)
	cases := map[string]error{
		"wrapped": fmt.Errorf("mode resolve: %w", required),
		"joined":  errors.Join(errors.New("sibling failure"), required),
	}
	for name, cause := range cases {
		t.Run(name, func(t *testing.T) {
			response := clientBattleTranslatedDispatch(t, cause)
			if response.ClientBattle == nil || response.ClientBattle.Malformed || len(response.ClientBattle.Jobs) != 1 {
				t.Fatalf("translated deferral = %+v", response.ClientBattle)
			}
			if response.ClientBattle.Jobs[0].AttemptID != "11111111-1111-4111-8111-111111111111" {
				t.Fatalf("translated job = %+v", response.ClientBattle.Jobs[0])
			}
		})
	}
}

func TestClientBattleDeferralsIgnoresANonDeferralCause(t *testing.T) {
	if response := clientBattleTranslatedDispatch(t, errors.New("other")); response.ClientBattle != nil {
		t.Fatalf("translated deferral = %+v", response.ClientBattle)
	}
}

func TestClientBattleDeferralsMarksAMisalignedDeferralMalformed(t *testing.T) {
	required := clientBattleDomainDeferral(t,
		struct{ attempt, prepared string }{"11111111-1111-4111-8111-111111111111", `{"a":1}`},
	)
	required.PreparedInputs = nil
	response := clientBattleTranslatedDispatch(t, required)
	if response.ClientBattle == nil || !response.ClientBattle.Malformed {
		t.Fatalf("translated deferral = %+v", response.ClientBattle)
	}
}

func clientBattleHandler(t *testing.T, router *httpedge.Router) httpedge.Handler {
	t.Helper()
	admission, err := httpedge.NewAdmission(4)
	if err != nil {
		t.Fatal(err)
	}
	return httpedge.Handler{Limits: limits.Default(), Admission: admission, Operations: operation.Factory{Clock: clock.System{}}, Router: router}
}

func clientBattlePost(t *testing.T, handler httpedge.Handler, payload string) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(http.MethodPost, "/", strings.NewReader("payload="+url.QueryEscape(payload)))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	return response
}

// TestClientBattleDeferralsAnswer39901ThroughTheEdge proves the composition
// adapter carries a real typed domain deferral through the production edge to
// the exact wire bytes the hook decodes (CLIENT_BATTLE_ROUTE_V3 ruling 14).
func TestClientBattleDeferralsAnswer39901ThroughTheEdge(t *testing.T) {
	required := clientBattleDomainDeferral(t,
		struct{ attempt, prepared string }{"11111111-1111-4111-8111-111111111111", `{"a":1}`},
	)
	router := httpedge.NewRouter()
	dispatcher := ClientBattleDeferrals{Next: httpedge.DispatcherFunc(func(context.Context, httpedge.DispatchRequest) httpedge.Response {
		return httpedge.Response{HTTPStatus: http.StatusInternalServerError, Cause: required}
	})}
	if err := router.Register(18, dispatcher); err != nil {
		t.Fatal(err)
	}
	response := clientBattlePost(t, clientBattleHandler(t, router), `{"mid":18,"token":"bearer"}`)
	if response.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", response.Code, response.Body)
	}
	sum := sha256.Sum256([]byte(`{"a":1}`))
	want := `{"error_code":39901,"jobs":[{"attempt_id":"11111111-1111-4111-8111-111111111111","mode":"TOP_FLOOR","engine_abi":"` + d.ClientEngineABI + `","corpus_id":"` + clientBattleAdapterCorpus + `","transform_id":"TOP_FLOOR_CLIENT_V1","snapshot_hash":"` + strings.Repeat("a", 64) + `","prepared_input_hash":"` + hex.EncodeToString(sum[:]) + `","prepared_input":{"a":1},"stream":{"policy":"MRG32K3A_CLIENT_V1","seed":[1,2,3,4,5,6]},"deadline_unix":1796042096}]}`
	if got := strings.TrimSuffix(response.Body.String(), "\n"); got != want {
		t.Fatalf("body %s\nwant %s", got, want)
	}
}

func TestClientBattleDeferralsOverflowIsRefusedThroughTheEdge(t *testing.T) {
	required := clientBattleDomainDeferral(t,
		struct{ attempt, prepared string }{"11111111-1111-4111-8111-111111111111", `{"a":1}`},
	)
	required.PreparedInputs = nil
	router := httpedge.NewRouter()
	dispatcher := ClientBattleDeferrals{Next: httpedge.DispatcherFunc(func(context.Context, httpedge.DispatchRequest) httpedge.Response {
		return httpedge.Response{HTTPStatus: http.StatusInternalServerError, Cause: required}
	})}
	if err := router.Register(18, dispatcher); err != nil {
		t.Fatal(err)
	}
	response := clientBattlePost(t, clientBattleHandler(t, router), `{"mid":18,"token":"bearer"}`)
	if response.Code != http.StatusInternalServerError || !strings.Contains(response.Body.String(), `"error_code":35028`) {
		t.Fatalf("status=%d body=%s", response.Code, response.Body)
	}
	if strings.Contains(response.Body.String(), "39901") {
		t.Fatalf("a misaligned deferral was delivered: %s", response.Body)
	}
}
