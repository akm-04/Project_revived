package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"gxb.local/backend/v2/internal/application/operator"
	"gxb.local/backend/v2/internal/application/operatoragent"
)

func TestCombatRouteStatusMapsToTheSharedRead(t *testing.T) {
	name, found := combatReadName([]string{"route", "status"})
	if !found || name != "tuning.combat_route.status" {
		t.Fatalf("read=%q found=%v", name, found)
	}
	if _, found := combatReadName([]string{"route"}); found {
		t.Fatal("an incomplete combat command was accepted")
	}
	if !strings.Contains(operatoragent.CLIUsageText(), "gxb-operator combat route status") {
		t.Fatal("the CLI usage omits combat route status")
	}
}

func TestPrintModuleTableShowsCommandsRoutesAndPlannedRows(t *testing.T) {
	var output bytes.Buffer
	printModuleTable(&output, operatoragent.AgentModules{Modules: []operator.Module{
		{ID: "ota", Title: "OTA", Commands: []operator.CommandSpec{{Name: "ota.build", Class: operator.ClassLive, Route: operator.RouteAgent, Help: "build"}}},
		{ID: "mail", Title: "Mail", Planned: "O3"},
	}})
	table := output.String()
	for _, want := range []string{"MODULE", "ota.build", "live", "agent", "mail", "planned", "O3"} {
		if !strings.Contains(table, want) {
			t.Fatalf("table lacks %q:\n%s", want, table)
		}
	}
}

func TestWaitForOperationRetriesNotFound(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if calls.Add(1) <= 2 {
			http.NotFound(writer, request)
			return
		}
		writer.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(writer, `{"id":"`+strings.Repeat("a", 32)+`","kind":"ota.build","state":"DONE","steps":[]}`)
	}))
	defer server.Close()
	client := &agentClient{baseURL: server.URL, http: server.Client()}
	if _, err := waitForOperation(client, strings.Repeat("a", 32), 5*time.Second); err != nil {
		t.Fatal(err)
	}
}

func TestWaitForOperationHonoursTimeout(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(writer, `{"id":"`+strings.Repeat("a", 32)+`","kind":"ota.build","state":"RUNNING","steps":[]}`)
	}))
	defer server.Close()
	client := &agentClient{baseURL: server.URL, http: server.Client()}
	_, err := waitForOperation(client, strings.Repeat("a", 32), 10*time.Millisecond)
	if err == nil || !strings.Contains(err.Error(), "did not finish") {
		t.Fatalf("error = %v, want the bounded-timeout error", err)
	}
}

func TestRunBackupRestorePrintsPreviewAndNeedsYes(t *testing.T) {
	var requests []string
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		requests = append(requests, request.Method+" "+request.URL.Path)
		writer.Header().Set("Content-Type", "application/json")
		switch {
		case request.Method == http.MethodGet && request.URL.Path == "/agent/v1/backup/restore-preview":
			_, _ = io.WriteString(writer, `{"id":"20260101T000000.000000000Z-manual","lost_accounts":3,"new_accounts":["a"],"new_account_count":1}`)
		case request.Method == http.MethodPost && request.URL.Path == "/agent/v1/backup/restore":
			_, _ = io.WriteString(writer, `{"id":"op","state":"DONE"}`)
		default:
			writer.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	client := &agentClient{baseURL: server.URL, http: server.Client()}
	id := "20260101T000000.000000000Z-manual"
	if err := runBackupRestore(client, []string{id, "--reason", "rollback"}); err == nil || !strings.Contains(err.Error(), "--yes") {
		t.Fatalf("error = %v", err)
	}
	if len(requests) != 1 || requests[0] != "GET /agent/v1/backup/restore-preview" {
		t.Fatalf("requests = %v", requests)
	}
	if err := runBackupRestore(client, []string{id, "--reason", "rollback", "--yes"}); err != nil {
		t.Fatal(err)
	}
	if len(requests) != 3 || requests[1] != "GET /agent/v1/backup/restore-preview" || requests[2] != "POST /agent/v1/backup/restore" {
		t.Fatalf("requests = %v", requests)
	}
}

func TestRunBackupRestorePlayerSendsThePlayerAndReason(t *testing.T) {
	var body map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.Method != http.MethodPost || request.URL.Path != "/agent/v1/backup/restore-player" {
			writer.WriteHeader(http.StatusNotFound)
			return
		}
		if err := json.NewDecoder(request.Body).Decode(&body); err != nil {
			t.Errorf("body: %v", err)
		}
		writer.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(writer, `{"id":"op","state":"DONE"}`)
	}))
	defer server.Close()
	client := &agentClient{baseURL: server.URL, http: server.Client()}
	id := "20260101T000000.000000000Z-manual"
	if err := runBackupRestorePlayer(client, []string{id, "42", "--reason", "give the player back"}); err != nil {
		t.Fatal(err)
	}
	if body["id"] != id || body["player_id"] != float64(42) || body["reason"] != "give the player back" {
		t.Fatalf("body = %v", body)
	}
	if err := runBackupRestorePlayer(client, []string{id, "0", "--reason", "restore"}); err == nil {
		t.Fatal("a zero player id was accepted")
	}
}

// TestParseBenchStartSendsTheInterpretedState is T51 A-261: the bench only
// runs interpreted job slices, so the CLI sends jit=false by default and
// refuses the unsupported request locally instead of advertising a state the
// phone never executes.
func TestParseBenchStartSendsTheInterpretedState(t *testing.T) {
	request, err := parseBenchStartArguments([]string{"--account=aaaaaaaa-1111-4111-8111-aaaaaaaaaaaa", "--reason=qualification", "--key=bench-key"})
	if err != nil {
		t.Fatal(err)
	}
	var payload struct {
		JIT *bool `json:"jit"`
	}
	if err := json.Unmarshal(request["payload"].(json.RawMessage), &payload); err != nil {
		t.Fatal(err)
	}
	if payload.JIT == nil || *payload.JIT {
		t.Fatalf("default payload jit=%v", payload.JIT)
	}
	if _, err := parseBenchStartArguments([]string{"--account=aaaaaaaa-1111-4111-8111-aaaaaaaaaaaa", "--reason=qualification", "--key=bench-key", "--jit=true"}); err == nil || !strings.Contains(err.Error(), "JIT off") {
		t.Fatalf("requested JIT was not refused: %v", err)
	}
}
