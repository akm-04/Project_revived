//go:build postgres

package playerdisplay_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"gxb.local/backend/v2/internal/adapters/stockruntime"
	d "gxb.local/backend/v2/internal/domain/combat"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/clock"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/protocol/httpedge"
	"gxb.local/backend/v2/internal/protocol/limits"
	"gxb.local/backend/v2/internal/protocol/replyconformance"
)

type t0070Authority struct{ actor identity.ActorContext }

func (a t0070Authority) ResolveGameplayBearer(context.Context, string, time.Time) (identity.ActorContext, error) {
	return a.actor, nil
}

func t0070Handler(t *testing.T, f *t0066Fixture) httpedge.Handler {
	t.Helper()
	admission, err := httpedge.NewAdmission(4)
	if err != nil {
		t.Fatal(err)
	}
	router := httpedge.NewRouter()
	dispatcher := stockruntime.ClientBattleUploadDispatcher{Authority: t0070Authority{actor: f.actor}, Service: f.driver}
	if err = router.Register(9901, dispatcher); err != nil {
		t.Fatal(err)
	}
	return httpedge.Handler{Limits: limits.Default(), Admission: admission, Operations: operation.Factory{Clock: clock.System{}}, Router: router}
}

func t0070Post(t *testing.T, handler httpedge.Handler, token string, region int64, attempt d.Attempt, job d.ClientJob, report []byte, frames int64, reportError bool) *httptest.ResponseRecorder {
	t.Helper()
	fields := map[string]any{
		"mid": 9901, "token": token, "region": region, "v_": "1.0", "app_v": "1.0", "platform": 2,
		"attempt_id": attempt.ID.String(), "engine_abi": job.EngineABI, "corpus_id": job.CorpusID, "engine_ms": 250,
		"result":  "UPLOADED",
		"outcome": map[string]any{"star": 1, "timed_out": false, "frames": frames, "report_error": reportError},
		"report":  json.RawMessage(report), "draws": 7, "reseeds": 1,
	}
	raw, err := json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	return t0070PostRaw(t, handler, string(raw))
}

func t0070PostDeclined(t *testing.T, handler httpedge.Handler, region int64, attempt d.Attempt, job d.ClientJob, reason d.DeclineReason) *httptest.ResponseRecorder {
	t.Helper()
	fields := map[string]any{
		"mid": 9901, "token": "bearer", "region": region, "v_": "1.0", "app_v": "1.0", "platform": 2,
		"attempt_id": attempt.ID.String(), "engine_abi": job.EngineABI, "corpus_id": job.CorpusID, "engine_ms": 90,
		"result": "DECLINED", "decline_reason": string(reason),
	}
	raw, err := json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	return t0070PostRaw(t, handler, string(raw))
}

func t0070PostRaw(t *testing.T, handler httpedge.Handler, payload string) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(http.MethodPost, "/", strings.NewReader("payload="+url.QueryEscape(payload)))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	return response
}

func t0070Body(t *testing.T, response *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var body map[string]any
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatalf("body %q: %v", response.Body, err)
	}
	return body
}

func t0070Attempt(t *testing.T, f *t0066Fixture, id ids.UUID) d.Attempt {
	t.Helper()
	return t0066ReadAttempt(t, f.pool, id)
}

// TestT0070ClientBattleWireNative drives MID 9901 through the production edge
// handler and dispatcher: the issued job is uploaded, stored, replayed
// idempotently, and every ruling-14 refusal keeps its status and symbol.
func TestT0070ClientBattleWireNative(t *testing.T) {
	f := newT0066Fixture(t)
	handler := t0070Handler(t, f)

	t.Run("stored then idempotent", func(t *testing.T) {
		job := f.issueJob(t, f.attempt, time.Now().UTC().Add(30*time.Second))
		body := t0070Post(t, handler, "bearer", int64(f.actor.LogicalServerID), f.attempt, job, f.report, 900, false)
		if body.Code != http.StatusOK {
			t.Fatalf("store status=%d body=%s", body.Code, body.Body)
		}
		storeBody := t0070Body(t, body)
		if state := storeBody["state"]; state != "STORED" {
			t.Fatalf("store body=%s", body.Body)
		}
		replyconformance.Check(t, 9901, storeBody)
		if stored := t0066Job(t, f.pool, f.attempt.ID); stored.State != d.ClientJobUploaded {
			t.Fatalf("job after upload %+v", stored)
		}
		if attempt := t0070Attempt(t, f, f.attempt.ID); attempt.State != d.ResolutionReady || attempt.ResolutionHash == "" {
			t.Fatalf("attempt after upload %+v", attempt)
		}
		replay := t0070Post(t, handler, "bearer", int64(f.actor.LogicalServerID), f.attempt, job, f.report, 900, false)
		if replay.Code != http.StatusOK || t0070Body(t, replay)["state"] != "IDEMPOTENT" {
			t.Fatalf("replay status=%d body=%s", replay.Code, replay.Body)
		}
	})

	t.Run("conflict", func(t *testing.T) {
		job := t0066Job(t, f.pool, f.attempt.ID)
		conflict := t0070Post(t, handler, "bearer", int64(f.actor.LogicalServerID), f.attempt, job, f.report, 901, false)
		body := t0070Body(t, conflict)
		if conflict.Code != http.StatusConflict || body["error"] != "CLIENT_BATTLE_CONFLICT" ||
			body["error_code"] != float64(35028) || body["error_msg"] != "" {
			t.Fatalf("conflict status=%d body=%s", conflict.Code, conflict.Body)
		}
	})

	t.Run("expired", func(t *testing.T) {
		attempt := f.newAttempt(t, false)
		job := f.issueJob(t, attempt, time.Now().UTC().Add(-time.Minute))
		expired := t0070Post(t, handler, "bearer", int64(f.actor.LogicalServerID), attempt, job, f.report, 900, false)
		body := t0070Body(t, expired)
		if expired.Code != http.StatusConflict || body["error"] != "CLIENT_BATTLE_EXPIRED" {
			t.Fatalf("expired status=%d body=%s", expired.Code, expired.Body)
		}
		if stored := t0066Job(t, f.pool, attempt.ID); stored.State != d.ClientJobExpired || stored.Fallback != d.ClientBattleFallbackServer {
			t.Fatalf("job after expiry %+v", stored)
		}
	})

	t.Run("forbidden", func(t *testing.T) {
		job := t0066Job(t, f.pool, f.attempt.ID)
		foreign := f.attempt
		foreign.ID = uuid()
		forbidden := t0070Post(t, handler, "bearer", int64(f.actor.LogicalServerID), foreign, job, f.report, 900, false)
		body := t0070Body(t, forbidden)
		if forbidden.Code != http.StatusForbidden || body["error"] != "CLIENT_BATTLE_FORBIDDEN" {
			t.Fatalf("forbidden status=%d body=%s", forbidden.Code, forbidden.Body)
		}
	})

	t.Run("decode invalid", func(t *testing.T) {
		job := t0066Job(t, f.pool, f.attempt.ID)
		payload := map[string]any{
			"mid": 9901, "token": "bearer", "region": int64(f.actor.LogicalServerID), "v_": "1.0", "app_v": "1.0", "platform": 2,
			"attempt_id": f.attempt.ID.String(), "engine_abi": job.EngineABI, "corpus_id": job.CorpusID, "engine_ms": 250,
			"result":  "UPLOADED",
			"outcome": map[string]any{"star": 4, "timed_out": false, "frames": 900, "report_error": false},
			"report":  json.RawMessage(f.report), "draws": 7, "reseeds": 1,
		}
		raw, err := json.Marshal(payload)
		if err != nil {
			t.Fatal(err)
		}
		invalid := t0070PostRaw(t, handler, string(raw))
		body := t0070Body(t, invalid)
		if invalid.Code != http.StatusBadRequest || body["error"] != "CLIENT_BATTLE_INVALID" {
			t.Fatalf("decode invalid status=%d body=%s", invalid.Code, invalid.Body)
		}
	})

	t.Run("schema invalid falls back", func(t *testing.T) {
		attempt := f.newAttempt(t, false)
		job := f.issueJob(t, attempt, time.Now().UTC().Add(30*time.Second))
		invalid := t0070Post(t, handler, "bearer", int64(f.actor.LogicalServerID), attempt, job, []byte("{}"), 900, false)
		body := t0070Body(t, invalid)
		if invalid.Code != http.StatusBadRequest || body["error"] != "CLIENT_BATTLE_INVALID" {
			t.Fatalf("schema invalid status=%d body=%s", invalid.Code, invalid.Body)
		}
		if stored := t0066Job(t, f.pool, attempt.ID); stored.State != d.ClientJobDeclined || stored.Fallback != d.ClientBattleFallbackServer {
			t.Fatalf("job after schema invalid %+v", stored)
		}
	})

	t.Run("declined arm stores the fallback", func(t *testing.T) {
		attempt := f.newAttempt(t, false)
		job := f.issueJob(t, attempt, time.Now().UTC().Add(30*time.Second))
		declined := t0070PostDeclined(t, handler, int64(f.actor.LogicalServerID), attempt, job, d.DeclineTimeout)
		if declined.Code != http.StatusOK || t0070Body(t, declined)["state"] != "STORED" {
			t.Fatalf("decline status=%d body=%s", declined.Code, declined.Body)
		}
		stored := t0066Job(t, f.pool, attempt.ID)
		if stored.State != d.ClientJobDeclined || stored.Fallback != d.ClientBattleFallbackServer || stored.DeclineReason != d.DeclineTimeout {
			t.Fatalf("job after decline %+v", stored)
		}
		if replay := t0070PostDeclined(t, handler, int64(f.actor.LogicalServerID), attempt, job, d.DeclineTimeout); replay.Code != http.StatusConflict {
			t.Fatalf("decline replay status=%d body=%s", replay.Code, replay.Body)
		}
	})

	t.Run("empty token is a session failure", func(t *testing.T) {
		job := t0066Job(t, f.pool, f.attempt.ID)
		unauthorized := t0070Post(t, handler, "", int64(f.actor.LogicalServerID), f.attempt, job, f.report, 900, false)
		body := t0070Body(t, unauthorized)
		if unauthorized.Code != http.StatusUnauthorized || body["error_code"] != float64(20003) {
			t.Fatalf("empty token status=%d body=%s", unauthorized.Code, unauthorized.Body)
		}
	})
}
