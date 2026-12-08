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
	appcombat "gxb.local/backend/v2/internal/application/combat"
	d "gxb.local/backend/v2/internal/domain/combat"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/clock"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/observability"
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
	return t0070HandlerFor(t, f.actor, f.driver)
}

func t0070HandlerFor(t *testing.T, actor identity.ActorContext, driver stockruntime.ClientBattleUploadPort) httpedge.Handler {
	t.Helper()
	admission, err := httpedge.NewAdmission(4)
	if err != nil {
		t.Fatal(err)
	}
	router := httpedge.NewRouter()
	dispatcher := stockruntime.ClientBattleUploadDispatcher{Authority: t0070Authority{actor: actor}, Service: driver}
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

// t0070Refusal asserts rule 3's per-entry REFUSED acknowledgement.
func t0070Refusal(t *testing.T, body map[string]any, code string) map[string]any {
	t.Helper()
	if body["state"] != "REFUSED" {
		t.Fatalf("legacy state=%#v", body["state"])
	}
	results, ok := body["results"].([]any)
	if !ok || len(results) != 1 {
		t.Fatalf("results=%#v", body["results"])
	}
	result, ok := results[0].(map[string]any)
	if !ok || result["state"] != "REFUSED" || result["code"] != code {
		t.Fatalf("result=%#v want REFUSED %s", results[0], code)
	}
	return result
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
		if conflict.Code != http.StatusOK {
			t.Fatalf("conflict status=%d body=%s", conflict.Code, conflict.Body)
		}
		if result := t0070Refusal(t, body, "CLIENT_BATTLE_CONFLICT"); result["attempt_id"] != f.attempt.ID.String() {
			t.Fatalf("conflict result=%#v", result)
		}
	})

	t.Run("expired", func(t *testing.T) {
		attempt := f.newAttempt(t, false)
		job := f.issueJob(t, attempt, time.Now().UTC().Add(-time.Minute))
		expired := t0070Post(t, handler, "bearer", int64(f.actor.LogicalServerID), attempt, job, f.report, 900, false)
		body := t0070Body(t, expired)
		if expired.Code != http.StatusOK {
			t.Fatalf("expired status=%d body=%s", expired.Code, expired.Body)
		}
		t0070Refusal(t, body, "CLIENT_BATTLE_EXPIRED")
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
		if forbidden.Code != http.StatusOK {
			t.Fatalf("forbidden status=%d body=%s", forbidden.Code, forbidden.Body)
		}
		t0070Refusal(t, body, "CLIENT_BATTLE_FORBIDDEN")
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
		if invalid.Code != http.StatusOK {
			t.Fatalf("schema invalid status=%d body=%s", invalid.Code, invalid.Body)
		}
		t0070Refusal(t, body, "CLIENT_BATTLE_INVALID")
		if stored := t0066Job(t, f.pool, attempt.ID); stored.State != d.ClientJobDeclined || stored.Fallback != d.ClientBattleFallbackServer {
			t.Fatalf("job after schema invalid %+v", stored)
		}
	})

	t.Run("declined arm stores the fallback", func(t *testing.T) {
		attempt := f.newAttempt(t, false)
		job := f.issueJob(t, attempt, time.Now().UTC().Add(30*time.Second))
		declined := t0070PostDeclined(t, handler, int64(f.actor.LogicalServerID), attempt, job, d.DeclineTimeout)
		if declined.Code != http.StatusOK || t0070Body(t, declined)["state"] != "DECLINED" {
			t.Fatalf("decline status=%d body=%s", declined.Code, declined.Body)
		}
		stored := t0066Job(t, f.pool, attempt.ID)
		if stored.State != d.ClientJobDeclined || stored.Fallback != d.ClientBattleFallbackServer || stored.DeclineReason != d.DeclineTimeout {
			t.Fatalf("job after decline %+v", stored)
		}
		// CLIENT_BATTLE_DELIVERY_V1 rule 4: the same decline replays DECLINED.
		replay := t0070PostDeclined(t, handler, int64(f.actor.LogicalServerID), attempt, job, d.DeclineTimeout)
		if replay.Code != http.StatusOK || t0070Body(t, replay)["state"] != "DECLINED" {
			t.Fatalf("decline replay status=%d body=%s", replay.Code, replay.Body)
		}
	})

	t.Run("a foreign context malformed upload leaves the issued job", func(t *testing.T) {
		attempt := f.newAttempt(t, false)
		job := f.issueJob(t, attempt, time.Now().UTC().Add(30*time.Second))
		other := t0096SecondContext(t, f.pool, f.actor)
		foreignHandler := t0070HandlerFor(t, other, f.driver)
		payload := map[string]any{
			"mid": 9901, "token": "bearer", "region": int64(f.actor.LogicalServerID), "v_": "1.0", "app_v": "1.0", "platform": 2,
			"attempt_id": attempt.ID.String(), "engine_abi": job.EngineABI, "corpus_id": job.CorpusID, "engine_ms": 250,
			"result":  "UPLOADED",
			"outcome": map[string]any{"star": 1, "timed_out": false, "frames": json.RawMessage("900.0"), "report_error": false},
			"report":  json.RawMessage(f.report), "draws": 7, "reseeds": 1,
		}
		raw, err := json.Marshal(payload)
		if err != nil {
			t.Fatal(err)
		}
		response := t0070PostRaw(t, foreignHandler, string(raw))
		if body := t0070Body(t, response); response.Code != http.StatusBadRequest || body["error"] != "CLIENT_BATTLE_INVALID" {
			t.Fatalf("malformed foreign-context upload status=%d body=%s", response.Code, response.Body)
		}
		if kept := t0066Job(t, f.pool, attempt.ID); kept.State != d.ClientJobIssued {
			t.Fatalf("a foreign-context malformed upload changed the job: %+v", kept)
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

// TestT0115LvbuTournamentOverlayUploadsStored drives the exact body
// overlay.lua gxbBattleUploadBody builds (report as the JSON text inside a
// string, stock form encoding) through the production edge handler and
// dispatcher, then proves a rejected upload names its failing check in the
// request journal.
func TestT0115LvbuTournamentOverlayUploadsStored(t *testing.T) {
	f := newT0089Lvbu(t)
	t0069SlowClientRoute(t, f.pool)
	t.Cleanup(func() { t0069ServerRoute(t, f.pool) })

	_, err := f.service.Battle(t0075HeaderContext(t), f.actor, op())
	jobs := t0069Deferral(t, err).Jobs
	if len(jobs) < 6 {
		t.Fatalf("LVBU issue returned %d jobs, want at least six", len(jobs))
	}
	journal := &t0115Journal{}
	handler := t0115Handler(t, f.actor, f.driver, journal)
	// One real resolver report, reused: six edge transactions must fit the issued-job window.
	resolved := t0089Upload(t, f.pool, jobs[0], 2)
	encodedBytes := int64(0)
	for index, job := range jobs[:6] {
		upload := resolved
		upload.AttemptID, upload.EngineABI, upload.CorpusID = job.AttemptID, job.EngineABI, job.CorpusID
		formBody := t0115OverlayForm(t, f.actor, upload, nil)
		if int64(len(formBody)) > limits.Default().OrdinaryBodyBytes {
			t.Fatalf("upload %d body is %d bytes, edge limit is %d", index, len(formBody), limits.Default().OrdinaryBodyBytes)
		}
		encodedBytes += int64(len(formBody))
		response := t0115Post(t, handler, formBody)
		if body := t0070Body(t, response); response.Code != http.StatusOK || body["state"] != "STORED" {
			t.Fatalf("upload %d status=%d body=%s", index, response.Code, response.Body)
		}
		if stored := t0066Job(t, f.pool, job.AttemptID); stored.State != d.ClientJobUploaded {
			t.Fatalf("upload %d job state=%s", index, stored.State)
		}
	}
	t.Logf("six LVBU overlay uploads encoded to %d bytes total (edge limit %d)", encodedBytes, limits.Default().OrdinaryBodyBytes)

	rejected := t0115Post(t, handler, t0115OverlayForm(t, f.actor, resolved, func(fields map[string]any) {
		fields["attempt_id"] = "99999999-9999-4999-8999-999999999999"
		fields["outcome"].(map[string]any)["frames"] = json.RawMessage("900.0")
	}))
	if body := t0070Body(t, rejected); rejected.Code != http.StatusBadRequest || body["error"] != "CLIENT_BATTLE_INVALID" {
		t.Fatalf("rejected status=%d body=%s", rejected.Code, rejected.Body)
	}
	if len(journal.records) != 7 {
		t.Fatalf("journal has %d records, want seven", len(journal.records))
	}
	last := journal.records[len(journal.records)-1]
	if last.Cause == nil || !strings.Contains(last.Cause.Error(), "outcome.frames must be an exact JSON integer") {
		t.Fatalf("journal cause=%v does not name the failing check", last.Cause)
	}
}

type t0115Journal struct{ records []observability.RequestRecord }

func (j *t0115Journal) Record(record observability.RequestRecord) {
	j.records = append(j.records, record)
}

func t0115Handler(t *testing.T, actor identity.ActorContext, driver stockruntime.ClientBattleUploadPort, journal observability.RequestJournal) httpedge.Handler {
	t.Helper()
	admission, err := httpedge.NewAdmission(4)
	if err != nil {
		t.Fatal(err)
	}
	router := httpedge.NewRouter()
	if err = router.Register(9901, stockruntime.ClientBattleUploadDispatcher{Authority: t0070Authority{actor: actor}, Service: driver}); err != nil {
		t.Fatal(err)
	}
	return httpedge.Handler{
		Limits: limits.Default(), Admission: admission, Operations: operation.Factory{Clock: clock.System{}},
		Router: router, Journal: journal,
	}
}

// t0115OverlayForm is overlay.lua gxbBattleUploadBody followed by the stock
// Backend.lua json.encode and string.urlencode (Backend.lua:611-628).
func t0115OverlayForm(t *testing.T, actor identity.ActorContext, upload appcombat.ClientUpload, mutate func(map[string]any)) string {
	t.Helper()
	fields := map[string]any{
		"mid": 9901, "token": "bearer", "region": int64(actor.LogicalServerID), "v_": "1.631.0", "app_v": "1.631.0", "platform": 0,
		"attempt_id": upload.AttemptID.String(), "engine_abi": upload.EngineABI, "corpus_id": upload.CorpusID,
		"engine_ms": upload.EngineMS, "result": "UPLOADED",
		"outcome": map[string]any{"star": upload.Outcome.Star, "timed_out": upload.Outcome.TimedOut, "frames": upload.Outcome.Frames, "report_error": upload.Outcome.ReportError},
		"report":  string(upload.Report), "draws": upload.Draws, "reseeds": upload.Reseeds,
	}
	if mutate != nil {
		mutate(fields)
	}
	raw, err := json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	return "payload=" + encodeOverlayFormValue(string(raw))
}

func t0115Post(t *testing.T, handler httpedge.Handler, formBody string) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(formBody))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	return response
}

// encodeOverlayFormValue is the stock string.urlencode
// (framework/functions.lua:546-551): newline becomes CRLF, then every byte
// outside [A-Za-z0-9._- ] is %XX, then a space becomes '+'.
func encodeOverlayFormValue(value string) string {
	const hexadecimal = "0123456789ABCDEF"
	var encoded strings.Builder
	for index := 0; index < len(value); index++ {
		character := value[index]
		if character == '\n' {
			encoded.WriteString("%0D%0A")
			continue
		}
		if character >= 'a' && character <= 'z' || character >= 'A' && character <= 'Z' || character >= '0' && character <= '9' || character == '.' || character == '-' {
			encoded.WriteByte(character)
			continue
		}
		if character == ' ' {
			encoded.WriteByte('+')
			continue
		}
		encoded.WriteByte('%')
		encoded.WriteByte(hexadecimal[character>>4])
		encoded.WriteByte(hexadecimal[character&15])
	}
	return encoded.String()
}

func TestT0115OverlayFormEncoding(t *testing.T) {
	if got, want := encodeOverlayFormValue("a_b ~\n"), "a%5Fb+%7E%0D%0A"; got != want {
		t.Fatalf("encoded value=%q, want %q", got, want)
	}
}
