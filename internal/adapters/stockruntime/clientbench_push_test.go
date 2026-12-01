package stockruntime

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	domainrt "gxb.local/backend/v2/internal/domain/realtimeauth"
	"gxb.local/backend/v2/internal/protocol/amf3"
	"gxb.local/backend/v2/internal/protocol/limits"
	"gxb.local/backend/v2/internal/protocol/mids"
	wireRT "gxb.local/backend/v2/internal/protocol/realtime"
)

const benchPushTestID = "0123456789abcdef0123456789abcdef"

func benchPushTestJob(benchID string, index int) map[string]any {
	return map[string]any{
		"attempt_id": "12345678-1234-4234-9234-123456789abc", "mode": "TOP_FLOOR",
		"engine_abi": "GXB_CLIENT_ENGINE_V1", "corpus_id": strings.Repeat("a", 64), "transform_id": "NONE",
		"snapshot_hash": strings.Repeat("b", 64), "prepared_input_hash": strings.Repeat("c", 64),
		"prepared_input": map[string]any{"os_time": 1700000000}, "deadline_unix": 1800000000,
		"bench_id": benchID, "job_index": index,
		"stream": map[string]any{"policy": "MRG32K3A_CLIENT_V1", "seed": []any{1, 2, 3, 4, 5, 6}},
	}
}

func benchPushPost(t *testing.T, url, token string, body map[string]any) (int, map[string]any) {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	request, err := http.NewRequest(http.MethodPost, url+BenchPushPath, bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set(BenchPushTokenHeader, token)
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	payload, err := io.ReadAll(io.LimitReader(response.Body, 1<<20))
	if err != nil {
		t.Fatal(err)
	}
	var reply map[string]any
	if len(payload) > 0 {
		_ = json.Unmarshal(payload, &reply)
	}
	return response.StatusCode, reply
}

func TestBenchPushHandlerProbesPushesAndRefuses(t *testing.T) {
	registry := NewConnectionRegistry()
	admission := registryAdmission(t, "77777777-7777-4777-8777-777777777777", 100004, domainrt.World, 1)
	writer, _, client := newRegistryPipeWriter(t)
	defer client.Close()
	if _, err := registry.Replace(admission, writer); err != nil {
		t.Fatal(err)
	}
	events, err := NewClientBenchPushRegistry()
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(BenchPushHandler{Token: "bench-token", Registry: registry, Publisher: RealtimePublisher{Registry: events, Limits: limits.Default()}}.Handler())
	defer server.Close()
	account := admission.Actor.AccountID.UUID().String()

	if status, _ := benchPushPost(t, server.URL, "wrong", map[string]any{"account_id": account, "probe": true}); status != http.StatusForbidden {
		t.Fatalf("wrong token status %d", status)
	}
	status, reply := benchPushPost(t, server.URL, "bench-token", map[string]any{"account_id": account, "probe": true})
	if status != http.StatusOK || reply["online"] != true || reply["player_id"].(float64) != 100004 || reply["logical_server_id"].(float64) != 1 {
		t.Fatalf("probe status %d reply %v", status, reply)
	}
	offline := "aaaaaaaa-1111-4111-8111-aaaaaaaaaaaa"
	if status, reply = benchPushPost(t, server.URL, "bench-token", map[string]any{"account_id": offline, "probe": true}); status != http.StatusOK || reply["online"] != false {
		t.Fatalf("offline probe status %d reply %v", status, reply)
	}

	decoder, err := wireRT.NewStreamDecoder(limits.Default())
	if err != nil {
		t.Fatal(err)
	}
	frames := make(chan wireRT.Frame, 1)
	go func() {
		buffer := make([]byte, 64<<10)
		_ = client.SetReadDeadline(time.Now().Add(5 * time.Second))
		count, readErr := client.Read(buffer)
		if readErr != nil {
			return
		}
		decoded, decodeErr := decoder.Feed(buffer[:count])
		if decodeErr == nil && len(decoded) > 0 {
			frames <- decoded[0]
		}
	}()
	status, reply = benchPushPost(t, server.URL, "bench-token", map[string]any{
		"account_id": account, "bench_id": benchPushTestID, "jit": "on",
		"jobs": []any{benchPushTestJob(benchPushTestID, 0)},
	})
	if status != http.StatusOK || reply["pushed"].(float64) != 1 {
		t.Fatalf("push status %d reply %v", status, reply)
	}
	select {
	case frame := <-frames:
		if frame.MID != mids.MIDClientBenchPush {
			t.Fatalf("frame mid %d", frame.MID)
		}
		object, ok := frame.Params.(*amf3.Object)
		if !ok {
			t.Fatalf("frame params %T", frame.Params)
		}
		benchID, _ := object.Get("bench_id")
		jobs, _ := object.Get("jobs")
		if benchID != benchPushTestID || jobs == nil {
			t.Fatalf("frame params bench %v jobs %v", benchID, jobs)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no frame reached the session")
	}
}
