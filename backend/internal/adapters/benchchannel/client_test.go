package benchchannel

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"gxb.local/backend/v2/internal/adapters/stockruntime"
	app "gxb.local/backend/v2/internal/application/combat"
	d "gxb.local/backend/v2/internal/domain/combat"
)

func benchChannelServer(t *testing.T, token string, answer func(request map[string]any) any) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		if request.URL.Path != stockruntime.BenchPushPath {
			t.Errorf("path %q", request.URL.Path)
			http.Error(w, "path", http.StatusNotFound)
			return
		}
		if request.Header.Get(stockruntime.BenchPushTokenHeader) != token {
			t.Errorf("token %q", request.Header.Get(stockruntime.BenchPushTokenHeader))
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		body, err := io.ReadAll(request.Body)
		if err != nil || json.Unmarshal(body, &map[string]any{}) != nil {
			t.Errorf("body %q err %v", body, err)
			http.Error(w, "body", http.StatusBadRequest)
			return
		}
		var decoded map[string]any
		_ = json.Unmarshal(body, &decoded)
		_ = json.NewEncoder(w).Encode(answer(decoded))
	}))
	t.Cleanup(server.Close)
	return server
}

func TestClientProbesAndPushesOverTheBenchChannel(t *testing.T) {
	token := "bench-token"
	server := benchChannelServer(t, token, func(request map[string]any) any {
		if request["probe"] == true {
			return map[string]any{"online": true, "account_id": "aaaaaaaa-1111-4111-8111-aaaaaaaaaaaa", "player_id": 7, "logical_server_id": 3}
		}
		jobs, _ := request["jobs"].([]any)
		return map[string]any{"online": true, "pushed": len(jobs)}
	})
	client := Client{URL: server.URL, Token: token}
	target, online, err := client.Target(context.Background(), app.BenchTargetQuery{AccountID: "aaaaaaaa-1111-4111-8111-aaaaaaaaaaaa"})
	if err != nil || !online || target.PlayerID != 7 || target.LogicalServerID != 3 {
		t.Fatalf("target %+v online %v err %v", target, online, err)
	}
	batch := app.BenchPush{BenchID: "0123456789abcdef0123456789abcdef", JIT: d.BenchJITOn, Jobs: []app.BenchJobWire{{JobIndex: 0}, {JobIndex: 1}}}
	if err = client.Push(context.Background(), target, batch); err != nil {
		t.Fatalf("push: %v", err)
	}
}

func TestClientRefusesAnIncompleteOrRefusedChannelReply(t *testing.T) {
	server := benchChannelServer(t, "t", func(request map[string]any) any {
		if request["probe"] == true {
			return map[string]any{"online": true, "account_id": "aaaaaaaa-1111-4111-8111-aaaaaaaaaaaa", "player_id": 7, "logical_server_id": 3}
		}
		if request["bench_id"] == "error" {
			return map[string]any{"online": true, "error": "session gone"}
		}
		return map[string]any{"online": true, "pushed": 1}
	})
	client := Client{URL: server.URL, Token: "t"}
	target := app.BenchTarget{AccountID: "aaaaaaaa-1111-4111-8111-aaaaaaaaaaaa", PlayerID: 7, LogicalServerID: 3}
	if err := client.Push(context.Background(), target, app.BenchPush{BenchID: "error", JIT: d.BenchJITOn, Jobs: []app.BenchJobWire{{JobIndex: 0}}}); err == nil || !strings.Contains(err.Error(), "refused") {
		t.Fatalf("refused push error %v", err)
	}
	if err := client.Push(context.Background(), target, app.BenchPush{BenchID: "short", JIT: d.BenchJITOn, Jobs: []app.BenchJobWire{{JobIndex: 0}, {JobIndex: 1}}}); err == nil || !strings.Contains(err.Error(), "wrote 1 of 2") {
		t.Fatalf("short push error %v", err)
	}
	if _, online, err := client.Target(context.Background(), app.BenchTargetQuery{AccountID: target.AccountID}); err != nil || !online {
		t.Fatalf("offline-shaped probe online %v err %v", online, err)
	}
	server.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { http.Error(w, "boom", http.StatusInternalServerError) })
	if _, _, err := client.Target(context.Background(), app.BenchTargetQuery{AccountID: target.AccountID}); err == nil || !strings.Contains(err.Error(), "status 500") {
		t.Fatalf("status error %v", err)
	}
}

func TestClientIsUnavailableWithoutConfiguration(t *testing.T) {
	if _, _, err := (Client{}).Target(context.Background(), app.BenchTargetQuery{AccountID: "aaaaaaaa-1111-4111-8111-aaaaaaaaaaaa"}); err == nil {
		t.Fatal("an unconfigured client probed")
	}
	target := app.BenchTarget{AccountID: "aaaaaaaa-1111-4111-8111-aaaaaaaaaaaa", PlayerID: 7, LogicalServerID: 3}
	if err := (Client{}).Push(context.Background(), target, app.BenchPush{BenchID: "0123456789abcdef0123456789abcdef", JIT: d.BenchJITOn, Jobs: []app.BenchJobWire{{JobIndex: 0}}}); err == nil {
		t.Fatal("an unconfigured client pushed")
	}
}

// auditBenchTransport answers every request in memory and records what the
// channel sent, so a refusal is proved without a network or a real token.
type auditBenchTransport struct {
	calls        int
	carriedToken bool
}

func (transport *auditBenchTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	transport.calls++
	transport.carriedToken = request.Header.Get(stockruntime.BenchPushTokenHeader) != ""
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(`{"online":false}`)), Header: make(http.Header), Request: request}, nil
}

// auditBenchRedirectTransport answers the first call with a redirect to an
// external host and records whether the token reached it.
type auditBenchRedirectTransport struct {
	calls   int
	escaped bool
}

func (transport *auditBenchRedirectTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	transport.calls++
	header := make(http.Header)
	status := http.StatusOK
	if transport.calls == 1 {
		status = http.StatusTemporaryRedirect
		header.Set("Location", "http://example.invalid:8765/redirected")
	} else {
		transport.escaped = request.URL.Hostname() == "example.invalid" && request.Header.Get(stockruntime.BenchPushTokenHeader) != ""
	}
	return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(`{"online":false}`)), Header: header, Request: request}, nil
}

// TestClientRefusesANonLoopbackChannelBeforeSending is T51 A-259: a configured
// destination outside loopback must be refused before the token is attached,
// and a redirect off loopback must not be followed.
func TestClientRefusesANonLoopbackChannelBeforeSending(t *testing.T) {
	transport := &auditBenchTransport{}
	client := Client{URL: "http://example.invalid:8765", Token: "synthetic-audit-marker", HTTP: &http.Client{Transport: transport}}
	if _, _, err := client.Target(context.Background(), app.BenchTargetQuery{AccountID: "aaaaaaaa-1111-4111-8111-aaaaaaaaaaaa"}); err == nil || transport.calls != 0 || transport.carriedToken {
		t.Fatalf("non-loopback accepted: calls=%d carried_header=%v err=%v (no network used)", transport.calls, transport.carriedToken, err)
	}
}

func TestClientRefusesAnExternalRedirect(t *testing.T) {
	transport := &auditBenchRedirectTransport{}
	client := Client{URL: "http://127.0.0.1:8765", Token: "synthetic-audit-marker", HTTP: &http.Client{Transport: transport}}
	if _, _, err := client.Target(context.Background(), app.BenchTargetQuery{AccountID: "aaaaaaaa-1111-4111-8111-aaaaaaaaaaaa"}); err == nil || transport.calls != 1 || transport.escaped {
		t.Fatalf("external redirect followed: calls=%d escaped=%v err=%v (no network used)", transport.calls, transport.escaped, err)
	}
}

// TestValidateURLConfinesTheChannelToLoopbackHTTP keeps the positive cases and
// refuses a scheme, a name, a userinfo or a host the check cannot prove local.
func TestValidateURLConfinesTheChannelToLoopbackHTTP(t *testing.T) {
	accepted := []string{"http://127.0.0.1:8765", "http://127.4.5.6:1", "http://[::1]:8765", "http://localhost:8765"}
	for _, raw := range accepted {
		if err := ValidateURL(raw); err != nil {
			t.Fatalf("%s refused: %v", raw, err)
		}
	}
	refused := []string{
		"",
		"https://127.0.0.1:8765",
		"unix:///tmp/bench.sock",
		"http://example.invalid:8765",
		"http://10.0.0.1:8765",
		"http://user:pass@127.0.0.1:8765",
		"http://127.0.0.1.example.invalid:8765",
		"http://0.0.0.0:8765",
	}
	for _, raw := range refused {
		if err := ValidateURL(raw); err == nil {
			t.Fatalf("%q accepted as a bench channel", raw)
		}
	}
}
