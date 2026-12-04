package stockruntime

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	app "gxb.local/backend/v2/internal/application/realtimeauth"
	"gxb.local/backend/v2/internal/domain/identity"
)

type pollActivityRecorder struct {
	touches  atomic.Int64
	sessions chan identity.SessionID
}

func (r *pollActivityRecorder) TouchActivity(_ context.Context, sessionID identity.SessionID) error {
	r.touches.Add(1)
	if r.sessions != nil {
		select {
		case r.sessions <- sessionID:
		default:
		}
	}
	return nil
}

type pollTestClock struct{ nanos atomic.Int64 }

func (c *pollTestClock) now() time.Time { return time.Unix(0, c.nanos.Load()).UTC() }

func (c *pollTestClock) advance(duration time.Duration) { c.nanos.Add(int64(duration)) }

func newPollActivityServer(t *testing.T) (*HTTPPollServer, *pollActivityRecorder, *pollTestClock) {
	t.Helper()
	server, err := NewHTTPPollServer(t.Context(), newRealtimeTestServer(t), 5*time.Second, 20*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(server.Close)
	recorder := &pollActivityRecorder{sessions: make(chan identity.SessionID, 16)}
	clock := &pollTestClock{}
	server.Activity = &SessionActivity{Touch: recorder, Interval: 30 * time.Second, now: clock.now}
	return server, recorder, clock
}

func waitForPollTouches(t *testing.T, recorder *pollActivityRecorder, count int64) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for recorder.touches.Load() < count {
		if time.Now().After(deadline) {
			t.Fatalf("poll activity touches = %d, want at least %d", recorder.touches.Load(), count)
		}
		time.Sleep(time.Millisecond)
	}
}

func requirePollTouches(t *testing.T, recorder *pollActivityRecorder, want int64) {
	t.Helper()
	if got := recorder.touches.Load(); got != want {
		t.Fatalf("poll activity touches = %d, want %d", got, want)
	}
}

func TestHTTPPollThrottlesActivityTouchesPerWindow(t *testing.T) {
	server, recorder, clock := newPollActivityServer(t)
	handler := server.Handler()
	sessionID, sequence := loginSocket(t, handler, "alpha", "world", 1)
	waitForPollTouches(t, recorder, 1)

	for attempt := 0; attempt < 5; attempt++ {
		if status, _ := sendPollRequest(t, handler, pollRequest{SessionID: sessionID, Ack: sequence}); status != http.StatusOK {
			t.Fatalf("poll %d status=%d", attempt, status)
		}
	}
	requirePollTouches(t, recorder, 1)

	clock.advance(29 * time.Second)
	if status, _ := sendPollRequest(t, handler, pollRequest{SessionID: sessionID, Ack: sequence}); status != http.StatusOK {
		t.Fatalf("poll before the window status=%d", status)
	}
	requirePollTouches(t, recorder, 1)

	clock.advance(2 * time.Second)
	if status, _ := sendPollRequest(t, handler, pollRequest{SessionID: sessionID, Ack: sequence}); status != http.StatusOK {
		t.Fatalf("poll after the window status=%d", status)
	}
	waitForPollTouches(t, recorder, 2)
}

func TestHTTPPollConcurrentPollsTouchOncePerWindow(t *testing.T) {
	server, recorder, clock := newPollActivityServer(t)
	handler := server.Handler()
	sessionID, sequence := loginSocket(t, handler, "alpha", "world", 1)
	waitForPollTouches(t, recorder, 1)
	clock.advance(31 * time.Second)

	body, err := json.Marshal(pollRequest{SessionID: sessionID, Ack: sequence})
	if err != nil {
		t.Fatal(err)
	}
	const pollers = 8
	var wait sync.WaitGroup
	failures := make(chan string, pollers)
	for index := 0; index < pollers; index++ {
		wait.Add(1)
		go func() {
			defer wait.Done()
			request := httptest.NewRequest(http.MethodPost, HTTPPollPath, bytes.NewReader(body))
			request.Header.Set("Content-Type", "application/json")
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			if response.Code != http.StatusOK {
				select {
				case failures <- response.Body.String():
				default:
				}
			}
		}()
	}
	wait.Wait()
	close(failures)
	for failure := range failures {
		t.Fatalf("concurrent poll failed: %s", failure)
	}
	requirePollTouches(t, recorder, 2)

	clock.advance(31 * time.Second)
	if status, _ := sendPollRequest(t, handler, pollRequest{SessionID: sessionID, Ack: sequence}); status != http.StatusOK {
		t.Fatalf("poll after the next window status=%d", status)
	}
	waitForPollTouches(t, recorder, 3)
}

func TestHTTPPollRevokedSessionDoesNotTouchActivity(t *testing.T) {
	base := newRealtimeTestServer(t)
	authority := &flippingAuthority{resolvePort: base.Auth.Authority}
	base.Auth = app.Service{Authority: authority, Endpoints: base.Auth.Endpoints}
	base.Policy.LivenessInterval = 10 * time.Millisecond
	base.Policy.LivenessQueryTimeout = time.Second
	server, err := NewHTTPPollServer(t.Context(), base, 5*time.Second, 20*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	recorder := &pollActivityRecorder{sessions: make(chan identity.SessionID, 8)}
	clock := &pollTestClock{}
	server.Activity = &SessionActivity{Touch: recorder, Interval: 30 * time.Second, now: clock.now}
	handler := server.Handler()
	sessionID, sequence := loginSocket(t, handler, "alpha", "world", 1)
	waitForPollTouches(t, recorder, 1)

	authority.revoked.Store(true)
	deadline := time.Now().Add(2 * time.Second)
	for {
		server.mutex.Lock()
		session := server.sessions[sessionID]
		server.mutex.Unlock()
		if session != nil && session.failed() {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the poll never noticed the revocation")
		}
		time.Sleep(time.Millisecond)
	}
	before := recorder.touches.Load()
	for attempt := 0; attempt < 3; attempt++ {
		status, body := pollFailureBody(t, handler, pollRequest{SessionID: sessionID, Ack: sequence})
		if status != http.StatusUnauthorized {
			t.Fatalf("revoked poll %d status=%d, want 401", attempt, status)
		}
		if body["error_code"] != float64(sessionFailureCode) || body["error_msg"] != sessionFailureMessage {
			t.Fatalf("revoked poll %d body=%v", attempt, body)
		}
	}
	if got := recorder.touches.Load(); got != before {
		t.Fatalf("revoked polls touched activity %d times, want none", got-before)
	}
}

func TestHTTPPollExpiredSessionDoesNotTouchActivity(t *testing.T) {
	server, recorder, _ := newPollActivityServer(t)
	handler := server.Handler()
	sessionID, sequence := loginSocket(t, handler, "alpha", "world", 1)
	waitForPollTouches(t, recorder, 1)

	server.mutex.Lock()
	session := server.sessions[sessionID]
	server.mutex.Unlock()
	if session == nil {
		t.Fatalf("poll session %q disappeared before expiry", sessionID)
	}
	session.cancel()
	deadline := time.Now().Add(2 * time.Second)
	for {
		server.mutex.Lock()
		_, present := server.sessions[sessionID]
		server.mutex.Unlock()
		if !present {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("expired poll session stayed registered")
		}
		time.Sleep(time.Millisecond)
	}

	before := recorder.touches.Load()
	status, _ := pollFailureBody(t, handler, pollRequest{SessionID: sessionID, Ack: sequence})
	if status != http.StatusUnauthorized {
		t.Fatalf("expired poll status=%d, want 401", status)
	}
	if got := recorder.touches.Load(); got != before {
		t.Fatalf("expired poll touched activity %d times, want none", got-before)
	}
}

func TestHTTPPollTouchesDistinctSessionsIndependently(t *testing.T) {
	server, recorder, clock := newPollActivityServer(t)
	handler := server.Handler()
	alphaID, alphaSequence := loginSocket(t, handler, "alpha", "world", 1)
	waitForPollTouches(t, recorder, 1)
	betaID, betaSequence := loginSocket(t, handler, "beta", "world", 1)
	waitForPollTouches(t, recorder, 2)
	if alphaID == betaID {
		t.Fatalf("both logins shared poll session %q", alphaID)
	}

	seen := map[identity.SessionID]bool{}
	for index := 0; index < 2; index++ {
		select {
		case sessionID := <-recorder.sessions:
			seen[sessionID] = true
		case <-time.After(time.Second):
			t.Fatal("distinct sessions did not both touch activity")
		}
	}
	alpha := realtimeTestActor(t, "1", 100001).SessionID
	beta := realtimeTestActor(t, "2", 100002).SessionID
	if !seen[alpha] || !seen[beta] {
		t.Fatalf("touched sessions = %v, want %s and %s", seen, alpha.UUID(), beta.UUID())
	}

	clock.advance(31 * time.Second)
	if status, _ := sendPollRequest(t, handler, pollRequest{SessionID: alphaID, Ack: alphaSequence}); status != http.StatusOK {
		t.Fatalf("alpha poll status=%d", status)
	}
	if status, _ := sendPollRequest(t, handler, pollRequest{SessionID: betaID, Ack: betaSequence}); status != http.StatusOK {
		t.Fatalf("beta poll status=%d", status)
	}
	waitForPollTouches(t, recorder, 4)
}
