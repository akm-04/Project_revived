package stockruntime

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	domainrt "gxb.local/backend/v2/internal/domain/realtimeauth"
	"gxb.local/backend/v2/internal/protocol/limits"
)

// A poll client closes a logical socket locally (closeChatRoom, or the stock
// room refresh that closes the existing socket before re-entering). The TCP
// transport ends the server session with the connection; the poll transport
// must say so, or the closed World socket stays admitted as the newest bench
// target and a direct push is enqueued to a tag the phone dropped.
func TestPollClientCloseEndsTheWorldSession(t *testing.T) {
	server := newRealtimeTestServer(t)
	pollServer, err := NewHTTPPollServer(t.Context(), server, 5*time.Second, 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer pollServer.Close()
	handler := pollServer.Handler()
	sessionID, _ := loginSocket(t, handler, "alpha", "socket1", 1)
	actor := realtimeTestActor(t, "1", 100001)

	events, err := NewClientBenchPushRegistry()
	if err != nil {
		t.Fatal(err)
	}
	bench := httptest.NewServer(BenchPushHandler{Token: "bench-token", Registry: server.Registry, Publisher: RealtimePublisher{Registry: events, Limits: limits.Default()}}.Handler())
	defer bench.Close()
	account := actor.AccountID.UUID().String()

	status, reply := benchPushPost(t, bench.URL, "bench-token", map[string]any{"account_id": account, "probe": true})
	if status != http.StatusOK || reply["online"] != true {
		t.Fatalf("probe status %d reply %v", status, reply)
	}

	status, _ = sendPollRequest(t, handler, pollRequest{SessionID: sessionID, Closes: []string{"socket1"}})
	if status != http.StatusOK {
		t.Fatalf("close status %d", status)
	}

	deadline := time.Now().Add(2 * time.Second)
	for len(server.Registry.ByAccountRole(actor.AccountID, domainrt.World)) != 0 {
		if time.Now().After(deadline) {
			t.Fatal("the closed World socket stayed in the registry")
		}
		time.Sleep(10 * time.Millisecond)
	}

	ready := awaitPollResult(t, startPollRequest(t, handler, pollRequest{SessionID: sessionID, Hold: true}), 2*time.Second)
	if ready.status != http.StatusOK {
		t.Fatalf("poll status %d", ready.status)
	}
	closed := false
	for _, frame := range ready.reply.Frames {
		if frame.Socket == "socket1" && frame.Closed {
			closed = true
		}
	}
	if !closed {
		t.Fatalf("no closed marker for socket1: %+v", ready.reply.Frames)
	}

	status, reply = benchPushPost(t, bench.URL, "bench-token", map[string]any{
		"account_id": account, "bench_id": benchPushTestID, "jit": "on",
		"jobs": []any{benchPushTestJob(benchPushTestID, 0)},
	})
	if status != http.StatusOK || reply["online"] != false {
		t.Fatalf("a push after the close must refuse, status %d reply %v", status, reply)
	}
}

// A close for a tag the session never created is ignored: a close can race the
// login that would have created it, and the poll must not fail.
func TestPollCloseOfAnUnknownTagIsIgnored(t *testing.T) {
	server := newRealtimeTestServer(t)
	pollServer, err := NewHTTPPollServer(t.Context(), server, 5*time.Second, 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer pollServer.Close()
	handler := pollServer.Handler()
	sessionID, _ := loginSocket(t, handler, "alpha", "socket1", 1)
	actor := realtimeTestActor(t, "1", 100001)

	status, _ := sendPollRequest(t, handler, pollRequest{SessionID: sessionID, Closes: []string{"socket9"}})
	if status != http.StatusOK {
		t.Fatalf("unknown close status %d", status)
	}
	if len(server.Registry.ByAccountRole(actor.AccountID, domainrt.World)) != 1 {
		t.Fatal("an unknown close must not end the live World socket")
	}
}
