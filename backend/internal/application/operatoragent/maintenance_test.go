package operatoragent_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"gxb.local/backend/v2/internal/adapters/operatorclient"
	"gxb.local/backend/v2/internal/application/operatoragent"
)

type callRecorder struct {
	mutex sync.Mutex
	calls []string
}

func (recorder *callRecorder) add(call string) {
	recorder.mutex.Lock()
	defer recorder.mutex.Unlock()
	recorder.calls = append(recorder.calls, call)
}

func (recorder *callRecorder) snapshot() []string {
	recorder.mutex.Lock()
	defer recorder.mutex.Unlock()
	return append([]string(nil), recorder.calls...)
}

type fakeBackend struct {
	recorder *callRecorder
	tokens   []string
	running  bool
}

func (backend *fakeBackend) Start(closed bool, token string) error {
	name := "start:open"
	if closed {
		name = "start:closed"
	}
	backend.recorder.add(name)
	backend.tokens = append(backend.tokens, token)
	backend.running = true
	return nil
}

func (backend *fakeBackend) Stop() error {
	backend.recorder.add("stop")
	backend.running = false
	return nil
}

func (backend *fakeBackend) Status() operatoragent.BackendStatus {
	return operatoragent.BackendStatus{Running: backend.running}
}

type fakeOperatorAPI struct {
	recorder      *callRecorder
	mutex         sync.Mutex
	applies       int
	logoutApplies int
	logoutReasons []string
	logoutKeys    []string
	logoutScopes  []string
	seen          map[string]bool
	refusal       bool
	publishFault  bool
	logoutFault   bool
}

func (api *fakeOperatorAPI) ServeHTTP(writer http.ResponseWriter, request *http.Request) {
	switch {
	case request.URL.Path == "/operator/v1/version":
		api.recorder.add("version")
		writer.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(writer, `{"migration":244}`)
	case request.URL.Path == "/operator/v1/reads/ota.status":
		api.recorder.add("read:ota.status")
		writer.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(writer, `{"revision":7}`)
	case request.URL.Path == "/operator/v1/commands/ota.publish" || request.URL.Path == "/operator/v1/commands/ota.withdraw":
		api.recorder.add("command:" + strings.TrimPrefix(request.URL.Path, "/operator/v1/commands/"))
		body, _ := io.ReadAll(request.Body)
		var submitted struct {
			Envelope struct {
				SemanticKey string `json:"semantic_key"`
			} `json:"envelope"`
		}
		_ = json.Unmarshal(body, &submitted)
		if api.refusal {
			writer.Header().Set("Content-Type", "application/json")
			writer.WriteHeader(http.StatusConflict)
			_, _ = io.WriteString(writer, `{"error_code":"OTA_STATE_INVALID","message":"not built"}`)
			return
		}
		if api.publishFault {
			writer.Header().Set("Content-Type", "application/json")
			writer.WriteHeader(http.StatusInternalServerError)
			_, _ = io.WriteString(writer, `{"error_code":"OPERATOR_FAILED","message":"serving refresh failed"}`)
			return
		}
		api.mutex.Lock()
		defer api.mutex.Unlock()
		writer.Header().Set("Content-Type", "application/json")
		if api.seen[submitted.Envelope.SemanticKey] {
			_, _ = io.WriteString(writer, `{"replayed":true}`)
			return
		}
		api.seen[submitted.Envelope.SemanticKey] = true
		api.applies++
		_, _ = io.WriteString(writer, `{"activation_id":1,"version":"1.631.2","action":"PUBLISH"}`)
	case request.URL.Path == "/operator/v1/commands/session.logout_all":
		api.recorder.add("command:session.logout_all")
		body, _ := io.ReadAll(request.Body)
		var submitted struct {
			Envelope struct {
				SemanticKey string `json:"semantic_key"`
				Reason      string `json:"reason"`
				Scope       string `json:"scope"`
			} `json:"envelope"`
		}
		_ = json.Unmarshal(body, &submitted)
		if api.logoutFault {
			writer.Header().Set("Content-Type", "application/json")
			writer.WriteHeader(http.StatusInternalServerError)
			_, _ = io.WriteString(writer, `{"error_code":"OPERATOR_FAILED","message":"database is unavailable"}`)
			return
		}
		api.mutex.Lock()
		defer api.mutex.Unlock()
		writer.Header().Set("Content-Type", "application/json")
		if api.seen[submitted.Envelope.SemanticKey] {
			api.logoutKeys = append(api.logoutKeys, submitted.Envelope.SemanticKey)
			_, _ = io.WriteString(writer, `{"replayed":true}`)
			return
		}
		api.seen[submitted.Envelope.SemanticKey] = true
		api.logoutApplies++
		api.logoutKeys = append(api.logoutKeys, submitted.Envelope.SemanticKey)
		api.logoutReasons = append(api.logoutReasons, submitted.Envelope.Reason)
		api.logoutScopes = append(api.logoutScopes, submitted.Envelope.Scope)
		_, _ = io.WriteString(writer, `{"revoked":2}`)
	default:
		http.NotFound(writer, request)
	}
}

// validSetupRoot lays out the P1/P2 setup the gates need: an executable
// backend path, an OTA root with settings.json, and a non-empty res folder.
func validSetupRoot(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	binary := filepath.Join(root, "gxb-api")
	if err := os.WriteFile(binary, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	otaRoot := filepath.Join(root, "ota")
	resPath := filepath.Join(root, "res")
	for _, directory := range []string{otaRoot, resPath} {
		if err := os.MkdirAll(directory, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(resPath, "placeholder.png"), []byte("res\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	settings, err := json.Marshal(map[string]any{"lazy_fetch": "auto", "res_path": resPath})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(otaRoot, "settings.json"), settings, 0o644); err != nil {
		t.Fatal(err)
	}
	toolchain := writeSetupToolchain(t, root)
	config, err := json.Marshal(map[string]any{
		"listen":         "127.0.0.1:8090",
		"ota_root":       otaRoot,
		"toolchain_path": toolchain,
		"backend":        map[string]any{"binary": binary, "operator_addr": "127.0.0.1:8091"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "agent.json"), config, 0o600); err != nil {
		t.Fatal(err)
	}
	return root
}

// writeSetupToolchain lays out the portable P2 tools the start gate runs, so a
// test never depends on the host PATH.
func writeSetupToolchain(t *testing.T, root string) string {
	t.Helper()
	toolchain := filepath.Join(root, "tools")
	if err := os.MkdirAll(toolchain, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, output := range map[string]string{
		"go":         "go version go1.99.0 linux/amd64",
		"pg_dump":    "pg_dump (PostgreSQL) 17.0",
		"pg_restore": "pg_restore (PostgreSQL) 17.0",
		"psql":       "psql (PostgreSQL) 17.0",
	} {
		script := "#!/bin/sh\nprintf '%s\\n' '" + output + "'\n"
		if err := os.WriteFile(filepath.Join(toolchain, name), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return toolchain
}

func newMaintenance(t *testing.T) (operatoragent.Maintenance, *fakeBackend, *fakeOperatorAPI, *httptest.Server) {
	t.Helper()
	recorder := &callRecorder{}
	api := &fakeOperatorAPI{recorder: recorder, seen: map[string]bool{}}
	server := httptest.NewServer(api)
	t.Cleanup(server.Close)
	backend := &fakeBackend{recorder: recorder}
	tokens := &operatoragent.TokenHolder{}
	tokens.Set("agent-token")
	operations := operatoragent.NewOperations(t.TempDir(), nil, time.Now)
	return operatoragent.Maintenance{
		Backend:    backend,
		Operator:   operatorclient.New(server.URL, tokens),
		Tokens:     tokens,
		Operations: operations,
		Guard:      &operatoragent.BackendGuard{},
		Root:       validSetupRoot(t),
	}, backend, api, server
}

func TestPublishActivatesThenForcesRelogWithoutRestart(t *testing.T) {
	maintenance, backend, api, _ := newMaintenance(t)
	operation, err := maintenance.Publish(context.Background(), "1.631.2", "release", "same-key")
	if err != nil {
		t.Fatal(err)
	}
	if operation.State != operatoragent.OperationDone {
		t.Fatalf("operation = %+v", operation)
	}
	want := []string{"read:ota.status", "command:ota.publish", "command:session.logout_all"}
	if got := api.recorder.snapshot(); !reflect.DeepEqual(got, want) {
		t.Fatalf("call order = %v, want %v", got, want)
	}
	if len(backend.tokens) != 0 {
		t.Fatalf("publish started the backend: %v", backend.tokens)
	}
	wantSteps := []string{"read active revision", "ota.publish", "session.logout_all"}
	stepNames := make([]string, len(operation.Steps))
	for index, step := range operation.Steps {
		stepNames[index] = step.Name
	}
	if !reflect.DeepEqual(stepNames, wantSteps) {
		t.Fatalf("publish steps = %v, want %v", stepNames, wantSteps)
	}
	if api.applies != 1 || api.logoutApplies != 1 {
		t.Fatalf("applies publish=%d logout=%d", api.applies, api.logoutApplies)
	}
	if len(api.logoutReasons) != 1 || api.logoutReasons[0] != "ota publish 1.631.2" {
		t.Fatalf("logout reasons = %v", api.logoutReasons)
	}
	if len(api.logoutKeys) != 1 || api.logoutKeys[0] == "" {
		t.Fatalf("logout keys = %v", api.logoutKeys)
	}

	if _, err := maintenance.Publish(context.Background(), "1.631.2", "release", "same-key"); err != nil {
		t.Fatal(err)
	}
	if api.applies != 1 || api.logoutApplies != 1 {
		t.Fatalf("a replayed semantic key applied twice: publish=%d logout=%d", api.applies, api.logoutApplies)
	}
	if len(api.logoutKeys) != 2 || api.logoutKeys[0] != api.logoutKeys[1] {
		t.Fatalf("the replay changed the logout key: %v", api.logoutKeys)
	}
}

func TestPublishRefusalStopsBeforeLogout(t *testing.T) {
	maintenance, _, api, _ := newMaintenance(t)
	api.refusal = true
	operation, err := maintenance.Publish(context.Background(), "1.631.2", "release", "refused-key")
	var backendRefusal *operatoragent.BackendRefusal
	if !errors.As(err, &backendRefusal) || backendRefusal.Status != http.StatusConflict {
		t.Fatalf("want the backend 409 passed through, got %v", err)
	}
	if string(backendRefusal.Body) != `{"error_code":"OTA_STATE_INVALID","message":"not built"}` {
		t.Fatalf("body = %s", backendRefusal.Body)
	}
	if operation.State != operatoragent.OperationFailed || operation.FailedStep != "ota.publish" {
		t.Fatalf("operation = %+v", operation)
	}
	want := []string{"read:ota.status", "command:ota.publish"}
	if got := api.recorder.snapshot(); !reflect.DeepEqual(got, want) {
		t.Fatalf("call order = %v, want %v", got, want)
	}
}

// A publish reply that reports a failed serving refresh stops the flow, so the
// forced relog is never announced against a stale serving view.
func TestPublishRefreshFailureBlocksLogout(t *testing.T) {
	maintenance, _, api, _ := newMaintenance(t)
	api.publishFault = true
	operation, err := maintenance.Publish(context.Background(), "1.631.2", "release", "refresh-failed-key")
	var backendRefusal *operatoragent.BackendRefusal
	if !errors.As(err, &backendRefusal) || backendRefusal.Status != http.StatusInternalServerError {
		t.Fatalf("want the backend 500 passed through, got %v", err)
	}
	if operation.State != operatoragent.OperationFailed || operation.FailedStep != "ota.publish" {
		t.Fatalf("operation = %+v", operation)
	}
	want := []string{"read:ota.status", "command:ota.publish"}
	if got := api.recorder.snapshot(); !reflect.DeepEqual(got, want) {
		t.Fatalf("call order = %v, want %v", got, want)
	}
}

// A failed logout keeps the committed publish recorded; the same key replays
// the publish and resumes only the logout.
func TestPublishLogoutFailureKeepsResultAndResumesLogout(t *testing.T) {
	maintenance, _, api, _ := newMaintenance(t)
	api.logoutFault = true
	operation, err := maintenance.Publish(context.Background(), "1.631.2", "release", "logout-failed-key")
	var backendRefusal *operatoragent.BackendRefusal
	if !errors.As(err, &backendRefusal) || backendRefusal.Status != http.StatusInternalServerError {
		t.Fatalf("want the backend 500 passed through, got %v", err)
	}
	if operation.State != operatoragent.OperationFailed || operation.FailedStep != "session.logout_all" {
		t.Fatalf("operation = %+v", operation)
	}
	if !strings.Contains(string(operation.Result), "activation_id") {
		t.Fatalf("the publish result was not kept: %s", operation.Result)
	}
	want := []string{"read:ota.status", "command:ota.publish", "command:session.logout_all"}
	if got := api.recorder.snapshot(); !reflect.DeepEqual(got, want) {
		t.Fatalf("call order = %v, want %v", got, want)
	}

	api.logoutFault = false
	if _, err := maintenance.Publish(context.Background(), "1.631.2", "release", "logout-failed-key"); err != nil {
		t.Fatal(err)
	}
	if api.applies != 1 {
		t.Fatalf("the retry activated again: publish applies = %d", api.applies)
	}
	if api.logoutApplies != 1 {
		t.Fatalf("the retry did not resume the logout: logout applies = %d", api.logoutApplies)
	}
}

func TestWithdrawKeepsTheMaintenanceWindow(t *testing.T) {
	maintenance, backend, api, _ := newMaintenance(t)
	operation, err := maintenance.Withdraw(context.Background(), "1.631.2", "release", "withdraw-key")
	if err != nil {
		t.Fatal(err)
	}
	if operation.State != operatoragent.OperationDone {
		t.Fatalf("operation = %+v", operation)
	}
	want := []string{"stop", "start:closed", "read:ota.status", "command:ota.withdraw", "command:session.logout_all", "stop", "start:open"}
	if got := api.recorder.snapshot(); !reflect.DeepEqual(got, want) {
		t.Fatalf("call order = %v, want %v", got, want)
	}
	if len(backend.tokens) != 2 || backend.tokens[0] == "" || backend.tokens[0] == backend.tokens[1] {
		t.Fatalf("per-start tokens = %v", backend.tokens)
	}
	if api.applies != 1 || api.logoutApplies != 1 {
		t.Fatalf("applies withdraw=%d logout=%d", api.applies, api.logoutApplies)
	}
	if len(api.logoutReasons) != 1 || api.logoutReasons[0] != "ota withdraw 1.631.2" {
		t.Fatalf("logout reasons = %v", api.logoutReasons)
	}
}

type liveBackend struct {
	running bool
}

func (backend *liveBackend) Start(bool, string) error {
	if backend.running {
		return operatoragent.Refuse(operatoragent.CodeBackendRunning, "one backend child at a time")
	}
	backend.running = true
	return nil
}

func (backend *liveBackend) Stop() error {
	backend.running = false
	return nil
}

func (backend *liveBackend) Status() operatoragent.BackendStatus {
	return operatoragent.BackendStatus{Running: backend.running}
}

func TestRefusedStartKeepsPreviousToken(t *testing.T) {
	tokens := &operatoragent.TokenHolder{}
	tokens.Set("previous-token")
	backend := &liveBackend{running: true}
	err := operatoragent.StartBackend(backend, tokens, false)
	var refusal *operatoragent.Refusal
	if !errors.As(err, &refusal) || refusal.Code != operatoragent.CodeBackendRunning {
		t.Fatalf("want a backend-running refusal, got %v", err)
	}
	if tokens.Get() != "previous-token" {
		t.Fatalf("the refused start replaced the live token with %q", tokens.Get())
	}

	authorization := make(chan string, 1)
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		authorization <- request.Header.Get("Authorization")
		_, _ = io.WriteString(writer, `{"revision":1}`)
	}))
	t.Cleanup(server.Close)
	response, err := operatorclient.New(server.URL, tokens).Read(context.Background(), "ota.status", "")
	if err != nil {
		t.Fatal(err)
	}
	if response.Status != http.StatusOK {
		t.Fatalf("forwarded call: status = %d", response.Status)
	}
	if got := <-authorization; got != "Bearer previous-token" {
		t.Fatalf("the forwarded call carried %q", got)
	}
}

type refusingOpenBackend struct {
	closed bool
}

func (backend *refusingOpenBackend) Start(closed bool, _ string) error {
	if closed {
		backend.closed = true
		return nil
	}
	return operatoragent.Refuse(operatoragent.CodeBackendNoAssetsRelease, "no ACTIVE assets release is published; start closed, publish an assets release, then open")
}

func (backend *refusingOpenBackend) Stop() error { return nil }

func (backend *refusingOpenBackend) Status() operatoragent.BackendStatus {
	return operatoragent.BackendStatus{}
}

// TestRestartKeepsTheNoAssetsRefusal proves a GUI restart reports the guard's
// own code and remedy instead of a generic restart failure.
func TestRestartStopsStartsThenLogsOut(t *testing.T) {
	maintenance, backend, api, _ := newMaintenance(t)
	backend.running = true
	operation, err := maintenance.Restart(context.Background(), false, "backend restart")
	if err != nil {
		t.Fatal(err)
	}
	if operation.State != operatoragent.OperationDone {
		t.Fatalf("operation = %+v", operation)
	}
	want := []string{"stop", "start:open", "command:session.logout_all"}
	if got := api.recorder.snapshot(); !reflect.DeepEqual(got, want) {
		t.Fatalf("call order = %v, want %v", got, want)
	}
	wantSteps := []string{"stop backend", "start backend", "session.logout_all"}
	stepNames := make([]string, len(operation.Steps))
	for index, step := range operation.Steps {
		stepNames[index] = step.Name
	}
	if !reflect.DeepEqual(stepNames, wantSteps) {
		t.Fatalf("restart steps = %v, want %v", stepNames, wantSteps)
	}
	if api.logoutApplies != 1 {
		t.Fatalf("logout applies = %d", api.logoutApplies)
	}
	if len(api.logoutReasons) != 1 || api.logoutReasons[0] != "backend restart" {
		t.Fatalf("logout reasons = %v", api.logoutReasons)
	}
	if len(api.logoutScopes) != 1 || api.logoutScopes[0] != "global" {
		t.Fatalf("logout scopes = %v", api.logoutScopes)
	}
	if len(api.logoutKeys) != 1 || api.logoutKeys[0] == "" {
		t.Fatalf("logout keys = %v", api.logoutKeys)
	}
}

func TestStopLogsOutBeforeStopping(t *testing.T) {
	maintenance, backend, api, _ := newMaintenance(t)
	backend.running = true
	operation, err := maintenance.Stop(context.Background(), "backend stop")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"command:session.logout_all", "stop"}
	if got := api.recorder.snapshot(); !reflect.DeepEqual(got, want) {
		t.Fatalf("call order = %v, want %v", got, want)
	}
	wantSteps := []string{"session.logout_all", "stop backend"}
	stepNames := make([]string, len(operation.Steps))
	for index, step := range operation.Steps {
		stepNames[index] = step.Name
	}
	if !reflect.DeepEqual(stepNames, wantSteps) {
		t.Fatalf("stop steps = %v, want %v", stepNames, wantSteps)
	}
	if len(api.logoutReasons) != 1 || api.logoutReasons[0] != "backend stop" {
		t.Fatalf("logout reasons = %v", api.logoutReasons)
	}
}

func TestStopWithoutRunningBackendSkipsTheLogout(t *testing.T) {
	maintenance, _, api, _ := newMaintenance(t)
	operation, err := maintenance.Stop(context.Background(), "backend stop")
	if err != nil {
		t.Fatal(err)
	}
	if operation.State != operatoragent.OperationDone {
		t.Fatalf("operation = %+v", operation)
	}
	want := []string{"stop"}
	if got := api.recorder.snapshot(); !reflect.DeepEqual(got, want) {
		t.Fatalf("call order = %v, want %v", got, want)
	}
	if api.logoutApplies != 0 {
		t.Fatalf("a stopped backend logged out: %d", api.logoutApplies)
	}
	if !strings.Contains(string(operation.Result), "skipped") {
		t.Fatalf("the skip was not recorded: %s", operation.Result)
	}
}

func TestStartLogsOutAfterLaunching(t *testing.T) {
	maintenance, backend, api, _ := newMaintenance(t)
	operation, err := maintenance.Start(context.Background(), true, "backend start")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"start:closed", "command:session.logout_all"}
	if got := api.recorder.snapshot(); !reflect.DeepEqual(got, want) {
		t.Fatalf("call order = %v, want %v", got, want)
	}
	wantSteps := []string{"start backend", "session.logout_all"}
	stepNames := make([]string, len(operation.Steps))
	for index, step := range operation.Steps {
		stepNames[index] = step.Name
	}
	if !reflect.DeepEqual(stepNames, wantSteps) {
		t.Fatalf("start steps = %v, want %v", stepNames, wantSteps)
	}
	if len(api.logoutReasons) != 1 || api.logoutReasons[0] != "backend start" {
		t.Fatalf("logout reasons = %v", api.logoutReasons)
	}
	if !backend.running {
		t.Fatal("the started backend is not running")
	}
}

func TestStopGoesAheadWhenTheLogoutFails(t *testing.T) {
	maintenance, backend, api, _ := newMaintenance(t)
	backend.running = true
	api.logoutFault = true
	operation, err := maintenance.Stop(context.Background(), "backend stop")
	if err != nil {
		t.Fatal(err)
	}
	if operation.State != operatoragent.OperationDone {
		t.Fatalf("operation = %+v", operation)
	}
	want := []string{"command:session.logout_all", "stop"}
	if got := api.recorder.snapshot(); !reflect.DeepEqual(got, want) {
		t.Fatalf("call order = %v, want %v", got, want)
	}
	if backend.running {
		t.Fatal("a failed logout kept the backend running")
	}
}

func TestStartLogoutFailureKeepsTheBackendRunning(t *testing.T) {
	maintenance, backend, api, _ := newMaintenance(t)
	api.logoutFault = true
	operation, err := maintenance.Start(context.Background(), false, "backend start")
	var backendRefusal *operatoragent.BackendRefusal
	if !errors.As(err, &backendRefusal) || backendRefusal.Status != http.StatusInternalServerError {
		t.Fatalf("want the logout refusal passed through, got %v", err)
	}
	if operation.State != operatoragent.OperationFailed || operation.FailedStep != "session.logout_all" {
		t.Fatalf("operation = %+v", operation)
	}
	if !backend.running {
		t.Fatal("a failed logout stopped the backend")
	}
}

func TestTwoRestartsUseDifferentLogoutKeys(t *testing.T) {
	maintenance, backend, api, _ := newMaintenance(t)
	backend.running = true
	for range 2 {
		if _, err := maintenance.Restart(context.Background(), false, "backend restart"); err != nil {
			t.Fatal(err)
		}
	}
	if api.logoutApplies != 2 {
		t.Fatalf("logout applies = %d", api.logoutApplies)
	}
	if len(api.logoutKeys) != 2 || api.logoutKeys[0] == api.logoutKeys[1] {
		t.Fatalf("logout keys = %v", api.logoutKeys)
	}
}

func TestRestartKeepsTheNoAssetsRefusal(t *testing.T) {
	backend := &refusingOpenBackend{}
	maintenance := operatoragent.Maintenance{
		Backend:    backend,
		Operations: operatoragent.NewOperations(t.TempDir(), nil, time.Now),
		Guard:      &operatoragent.BackendGuard{},
		Root:       validSetupRoot(t),
	}
	operation, err := maintenance.Restart(context.Background(), false, "backend restart")
	var refusal *operatoragent.Refusal
	if !errors.As(err, &refusal) || refusal.Code != operatoragent.CodeBackendNoAssetsRelease {
		t.Fatalf("want the no-assets refusal, got %v", err)
	}
	if !strings.Contains(refusal.Message, "now stopped") {
		t.Fatalf("the refusal does not say the backend is stopped: %v", err)
	}
	if operation.State != operatoragent.OperationFailed || operation.FailedStep != "start backend" {
		t.Fatalf("operation = %+v", operation)
	}
}

// TestSetupGateRefusesEveryMaintenanceEntryPoint proves P1: start, restart and
// publish refuse with one code before any step runs when agent.json has no
// readable setup.
func TestSetupGateRefusesEveryMaintenanceEntryPoint(t *testing.T) {
	actions := []struct {
		name string
		run  func(operatoragent.Maintenance) (operatoragent.Operation, error)
	}{
		{"start", func(maintenance operatoragent.Maintenance) (operatoragent.Operation, error) {
			return maintenance.Start(context.Background(), false, "backend start")
		}},
		{"restart", func(maintenance operatoragent.Maintenance) (operatoragent.Operation, error) {
			return maintenance.Restart(context.Background(), false, "backend restart")
		}},
		{"publish", func(maintenance operatoragent.Maintenance) (operatoragent.Operation, error) {
			return maintenance.Publish(context.Background(), "1.631.2", "release", "setup-gate-key")
		}},
	}
	for _, action := range actions {
		t.Run(action.name, func(t *testing.T) {
			maintenance, backend, api, _ := newMaintenance(t)
			maintenance.Root = t.TempDir()
			operation, err := action.run(maintenance)
			var refusal *operatoragent.Refusal
			if !errors.As(err, &refusal) || refusal.Code != operatoragent.CodeSetupIncomplete {
				t.Fatalf("refusal = %v", err)
			}
			if operation.State != "" {
				t.Fatalf("a refused %s started an operation: %+v", action.name, operation)
			}
			if calls := api.recorder.snapshot(); len(calls) != 0 {
				t.Fatalf("a refused %s ran steps: %v", action.name, calls)
			}
			if len(backend.tokens) != 0 {
				t.Fatalf("a refused %s started the backend", action.name)
			}
		})
	}
}

// TestRestartAllStopsBackendRestartsTheDatabaseThenChecksHealth proves S4 runs
// its steps in order and records the step a failure stops at.
func TestRestartAllStopsBackendRestartsTheDatabaseThenChecksHealth(t *testing.T) {
	maintenance, backend, api, _ := newMaintenance(t)
	backend.running = true
	root := t.TempDir()
	dataDir := filepath.Join(root, "data")
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		t.Fatal(err)
	}
	pgCtl, argvFile := restartFakePgCtl(t, root)
	maintenance.Database = &operatoragent.DatabaseControl{
		Config:            &operatoragent.DatabaseConfig{DataDir: dataDir, PgCtl: pgCtl},
		Root:              root,
		LookupEnvironment: func(string) string { return "" },
		Now:               time.Now,
	}
	operation, err := maintenance.RestartAll(context.Background(), "recover")
	if err != nil {
		t.Fatal(err)
	}
	if operation.State != operatoragent.OperationDone {
		t.Fatalf("operation = %+v", operation)
	}
	wantSteps := []string{"stop backend", "restart database", "start backend", "health check"}
	stepNames := make([]string, len(operation.Steps))
	for index, step := range operation.Steps {
		stepNames[index] = step.Name
	}
	if !reflect.DeepEqual(stepNames, wantSteps) {
		t.Fatalf("steps = %v, want %v", stepNames, wantSteps)
	}
	wantCalls := []string{"stop", "start:open", "version"}
	if got := api.recorder.snapshot(); !reflect.DeepEqual(got, wantCalls) {
		t.Fatalf("calls = %v, want %v", got, wantCalls)
	}
	lines := recordedArgv(t, argvFile)
	wantRestart := "restart -D " + dataDir + " -l " + filepath.Join(root, operatoragent.LogsDirectoryName, operatoragent.DatabaseLogFileName) + " -m fast -w -t 60"
	if len(lines) != 1 || lines[0] != wantRestart {
		t.Fatalf("pg_ctl argv = %v", lines)
	}
	if !strings.Contains(string(operation.Result), `"migration":244`) {
		t.Fatalf("health result = %s", operation.Result)
	}
}

func TestRestartAllSkipsAnUnmanagedDatabase(t *testing.T) {
	maintenance, backend, api, _ := newMaintenance(t)
	backend.running = true
	operation, err := maintenance.RestartAll(context.Background(), "recover")
	if err != nil {
		t.Fatal(err)
	}
	wantCalls := []string{"stop", "start:open", "version"}
	if got := api.recorder.snapshot(); !reflect.DeepEqual(got, wantCalls) {
		t.Fatalf("calls = %v, want %v", got, wantCalls)
	}
	databaseStep := ""
	for _, step := range operation.Steps {
		if step.Name == "restart database" {
			databaseStep = step.State
		}
	}
	if databaseStep != operatoragent.OperationDone {
		t.Fatalf("the unmanaged database step state = %q", databaseStep)
	}
}

func TestRestartAllStopsAtTheFailedStep(t *testing.T) {
	maintenance, backend, api, _ := newMaintenance(t)
	backend.running = true
	root := t.TempDir()
	dataDir := filepath.Join(root, "data")
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		t.Fatal(err)
	}
	failing := filepath.Join(root, "pg_ctl")
	if err := os.WriteFile(failing, []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	maintenance.Database = &operatoragent.DatabaseControl{Config: &operatoragent.DatabaseConfig{DataDir: dataDir, PgCtl: failing}, Root: root, LookupEnvironment: func(string) string { return "" }}
	operation, err := maintenance.RestartAll(context.Background(), "recover")
	var refusal *operatoragent.Refusal
	if !errors.As(err, &refusal) || refusal.Code != operatoragent.CodeDatabaseFailed {
		t.Fatalf("restart all = %v", err)
	}
	if operation.State != operatoragent.OperationFailed || operation.FailedStep != "restart database" {
		t.Fatalf("operation = %+v", operation)
	}
	if backend.running {
		t.Fatal("the backend was restarted after the database step failed")
	}
	if got := api.recorder.snapshot(); !reflect.DeepEqual(got, []string{"stop"}) {
		t.Fatalf("steps after the failure = %v", got)
	}
}

// TestStartAndRestartRefuseOnAToolchainProblem proves P2: the diagnostic runs
// before every start and restart, and a missing tool refuses before any step.
func TestStartAndRestartRefuseOnAToolchainProblem(t *testing.T) {
	actions := map[string]func(operatoragent.Maintenance) error{
		"start": func(maintenance operatoragent.Maintenance) error {
			_, err := maintenance.Start(context.Background(), false, "backend start")
			return err
		},
		"restart": func(maintenance operatoragent.Maintenance) error {
			_, err := maintenance.Restart(context.Background(), false, "backend restart")
			return err
		},
		"restart_all": func(maintenance operatoragent.Maintenance) error {
			_, err := maintenance.RestartAll(context.Background(), "recover")
			return err
		},
	}
	for name, action := range actions {
		t.Run(name, func(t *testing.T) {
			maintenance, backend, api, _ := newMaintenance(t)
			config, err := operatoragent.ReadConfig(maintenance.Root)
			if err != nil {
				t.Fatal(err)
			}
			config.ToolchainPath = t.TempDir()
			if err := operatoragent.SaveConfig(maintenance.Root, config); err != nil {
				t.Fatal(err)
			}
			err = action(maintenance)
			var refusal *operatoragent.Refusal
			if !errors.As(err, &refusal) || refusal.Code != operatoragent.CodeSetupIncomplete || !strings.Contains(refusal.Message, "Toolchain") {
				t.Fatalf("%s = %v", name, err)
			}
			if calls := api.recorder.snapshot(); len(calls) != 0 {
				t.Fatalf("a refused %s ran steps: %v", name, calls)
			}
			if len(backend.tokens) != 0 {
				t.Fatalf("a refused %s started the backend", name)
			}
		})
	}
}

// restartFakePgCtl writes a POSIX pg_ctl stand-in that records its argv.
func restartFakePgCtl(t *testing.T, root string) (string, string) {
	t.Helper()
	argvFile := filepath.Join(root, "pg-ctl-restart-argv.log")
	path := filepath.Join(root, "pg_ctl")
	script := "#!/bin/sh\nprintf '%s\\n' \"$*\" >> '" + argvFile + "'\nexit 0\n"
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return path, argvFile
}

func recordedArgv(t *testing.T, path string) []string {
	t.Helper()
	contents, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		t.Fatal(err)
	}
	text := strings.TrimSpace(string(contents))
	if text == "" {
		return nil
	}
	return strings.Split(text, "\n")
}
