package agentapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"gxb.local/backend/v2/internal/adapters/operatorclient"
	"gxb.local/backend/v2/internal/application/operator"
	"gxb.local/backend/v2/internal/application/operatoragent"
)

type backendRecorder struct {
	authorization string
	bodyBytes     int64
	body          []byte
}

// validSetupRoot lays out the P1/P2 setup the maintenance gates read.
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

func newForwardingHandler(t *testing.T) (Handler, *backendRecorder, string) {
	t.Helper()
	credentials := operatoragent.NewCredentials(t.TempDir())
	if err := credentials.Setup("test password"); err != nil {
		t.Fatal(err)
	}
	sessions := operatoragent.NewSessions(time.Now)
	generation, err := credentials.Generation()
	if err != nil {
		t.Fatal(err)
	}
	session, _, err := sessions.Login(generation)
	if err != nil {
		t.Fatal(err)
	}
	recorder := &backendRecorder{}
	backend := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		recorder.authorization = request.Header.Get("Authorization")
		recorder.bodyBytes = request.ContentLength
		body, readErr := io.ReadAll(request.Body)
		if readErr != nil {
			t.Errorf("read backend request body: %v", readErr)
		}
		recorder.body = body
		writer.Header().Set("Content-Type", "application/json")
		if strings.HasPrefix(request.URL.Path, "/operator/v1/commands/") {
			writer.WriteHeader(http.StatusConflict)
			_, _ = writer.Write([]byte(`{"error_code":"OTA_STATE_INVALID","message":"not built"}`))
			return
		}
		writer.WriteHeader(http.StatusNotFound)
		_, _ = writer.Write([]byte(`{"error_code":"OPERATOR_UNKNOWN_READ","message":"no such read"}`))
	}))
	t.Cleanup(backend.Close)
	tokens := &operatoragent.TokenHolder{}
	tokens.Set("backend-token")
	handler := Handler{
		Credentials: credentials,
		Sessions:    sessions,
		Operator:    operatorclient.New(backend.URL, tokens),
		Maintenance: operatoragent.Maintenance{
			Operator:   operatorclient.New(backend.URL, tokens),
			Tokens:     tokens,
			Operations: operatoragent.NewOperations(t.TempDir(), nil, time.Now),
			Guard:      &operatoragent.BackendGuard{},
			Root:       validSetupRoot(t),
		},
		Listen: testListen,
	}
	return handler, recorder, session
}

const testListen = "127.0.0.1:8090"

func serveAgent(handler Handler, method, path, session, body string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, path, strings.NewReader(body))
	request.Host = handler.Listen
	request.RemoteAddr = "127.0.0.1:5000"
	if method == http.MethodPost {
		request.Header.Set("Content-Type", "application/json")
	}
	if session != "" {
		request.Header.Set("Authorization", "Bearer "+session)
	}
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	return recorder
}

func TestForwardedCommandPassesBackendRefusal(t *testing.T) {
	handler, backend, session := newForwardingHandler(t)
	recorder := serveAgent(handler, http.MethodPost, "/agent/v1/commands/ota.publish", session, `{"reason":"release","semantic_key":"k1","payload":{"version":"1.631.2"}}`)
	if recorder.Code != http.StatusConflict {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body)
	}
	if recorder.Body.String() != `{"error_code":"OTA_STATE_INVALID","message":"not built"}` {
		t.Fatalf("body changed: %s", recorder.Body)
	}
	if backend.authorization != "Bearer backend-token" {
		t.Fatalf("the backend saw %q", backend.authorization)
	}
}

// TestForwardedCommandCarriesTheExpectedRevision proves the envelope field every
// versioned owner reads reaches the backend when the page names it and stays
// absent otherwise (I11A_OPERATOR_COMMANDS_V1 ruling 2).
func TestForwardedCommandCarriesTheExpectedRevision(t *testing.T) {
	handler, backend, session := newForwardingHandler(t)
	recorder := serveAgent(handler, http.MethodPost, "/agent/v1/commands/events.end_now", session, `{"reason":"end","semantic_key":"k2","expected_revision":7,"payload":{"occurrence_id":9}}`)
	if recorder.Code != http.StatusConflict {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body)
	}
	var forwarded struct {
		Envelope struct {
			ExpectedRevision *int64 `json:"expected_revision"`
		} `json:"envelope"`
	}
	if err := json.Unmarshal(backend.body, &forwarded); err != nil {
		t.Fatalf("backend body = %s (%v)", backend.body, err)
	}
	if forwarded.Envelope.ExpectedRevision == nil || *forwarded.Envelope.ExpectedRevision != 7 {
		t.Fatalf("forwarded revision = %+v", forwarded.Envelope.ExpectedRevision)
	}

	serveAgent(handler, http.MethodPost, "/agent/v1/commands/mail.send", session, `{"reason":"mail","semantic_key":"k3","payload":{}}`)
	var withoutRevision struct {
		Envelope map[string]any `json:"envelope"`
	}
	if err := json.Unmarshal(backend.body, &withoutRevision); err != nil {
		t.Fatalf("backend body = %s (%v)", backend.body, err)
	}
	if _, present := withoutRevision.Envelope["expected_revision"]; present {
		t.Fatalf("a create sent expected_revision: %s", backend.body)
	}
}

type handlerDatabaseTools struct {
	dumpErr error
}

func (tools handlerDatabaseTools) Dump(_ context.Context, _ string, destination string) error {
	if tools.dumpErr != nil {
		return tools.dumpErr
	}
	return os.WriteFile(destination, []byte("dump"), 0o600)
}
func (tools handlerDatabaseTools) VerifyDump(context.Context, string) error      { return nil }
func (tools handlerDatabaseTools) Restore(context.Context, string, string) error { return nil }
func (tools handlerDatabaseTools) Execute(context.Context, string, string) error { return nil }
func (tools handlerDatabaseTools) Migrate(context.Context, string, string) error { return nil }
func (tools handlerDatabaseTools) Query(context.Context, string, string) (string, error) {
	return `{"accounts":1,"players":0}`, nil
}

type retireRecordingOperator struct {
	mutex    sync.Mutex
	commands []string
	status   int
	body     string
}

func (client *retireRecordingOperator) Version(context.Context) (operator.VersionInfo, error) {
	return operator.VersionInfo{Migration: 244}, nil
}

func (client *retireRecordingOperator) Command(_ context.Context, request operatoragent.OperatorRequest) (operatoragent.BackendResponse, error) {
	client.mutex.Lock()
	defer client.mutex.Unlock()
	client.commands = append(client.commands, request.Name)
	return operatoragent.BackendResponse{Status: client.status, Body: []byte(client.body)}, nil
}

func (client *retireRecordingOperator) Read(context.Context, string, string) (operatoragent.BackendResponse, error) {
	return operatoragent.BackendResponse{Status: http.StatusNotFound, Body: []byte(`{"error_code":"OPERATOR_UNKNOWN_READ"}`)}, nil
}

func (client *retireRecordingOperator) forwarded() []string {
	client.mutex.Lock()
	defer client.mutex.Unlock()
	return append([]string(nil), client.commands...)
}

func newRetireHandler(t *testing.T, tools operatoragent.DatabaseTools) (Handler, *retireRecordingOperator, *operatoragent.BackupService, string) {
	t.Helper()
	handler, _, session := newForwardingHandler(t)
	environment := filepath.Join(t.TempDir(), "backend.env")
	if err := os.WriteFile(environment, []byte("GXB_POSTGRES_DSN=postgres://postgres@127.0.0.1:5432/gxb\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	client := &retireRecordingOperator{status: http.StatusOK, body: `{"state":"DONE","result":{"server_id":3,"name":"S3","visible_servers":4}}`}
	backup := &operatoragent.BackupService{
		Directory:       t.TempDir(),
		EnvironmentFile: environment,
		Tools:           tools,
		Operator:        client,
		Operations:      operatoragent.NewOperations(t.TempDir(), nil, time.Now),
		Guard:           &operatoragent.BackendGuard{},
		Now:             time.Now,
	}
	handler.Operator = client
	handler.Backup = backup
	return handler, client, backup, session
}

func TestServerRetireTakesAPinnedSnapshotBeforeForwarding(t *testing.T) {
	handler, client, backup, session := newRetireHandler(t, handlerDatabaseTools{})
	recorder := serveAgent(handler, http.MethodPost, "/agent/v1/commands/server.retire", session, `{"reason":"retire","semantic_key":"retire-1","payload":{"server_id":3,"confirm_name":"S3"}}`)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body)
	}
	if forwarded := client.forwarded(); len(forwarded) != 1 || forwarded[0] != "server.retire" {
		t.Fatalf("forwarded = %v", forwarded)
	}
	var reply struct {
		Snapshot struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"snapshot"`
		Result map[string]any `json:"result"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &reply); err != nil {
		t.Fatalf("body = %s (%v)", recorder.Body, err)
	}
	if reply.Snapshot.ID == "" || reply.Snapshot.Name != "pre-retire 3" {
		t.Fatalf("snapshot = %+v", reply.Snapshot)
	}
	if reply.Result["server_id"] != float64(3) {
		t.Fatalf("the backend result was changed: %s", recorder.Body)
	}
	manifestBytes, err := os.ReadFile(filepath.Join(backup.Directory, reply.Snapshot.ID+".json"))
	if err != nil {
		t.Fatal(err)
	}
	var manifest operatoragent.BackupManifest
	if err := json.Unmarshal(manifestBytes, &manifest); err != nil {
		t.Fatal(err)
	}
	if manifest.Name != "pre-retire 3" || !manifest.Pinned || manifest.Kind != operatoragent.BackupKindPreDelete {
		t.Fatalf("manifest = %+v", manifest)
	}
}

func TestServerRetireWithoutTheBackupServiceIsAPermanentRefusal(t *testing.T) {
	handler, client, session := newForwardingHandler(t)
	recorder := serveAgent(handler, http.MethodPost, "/agent/v1/commands/server.retire", session, `{"reason":"retire","semantic_key":"retire-0","payload":{"server_id":3,"confirm_name":"S3"}}`)
	if recorder.Code != http.StatusConflict || refusalCodeOf(t, recorder) != operatoragent.CodeBackupToolsMissing {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body)
	}
	if client.bodyBytes != 0 {
		t.Fatalf("the retire was forwarded without a snapshot service: %s", client.body)
	}
}

func TestServerRetireIsRefusedWhenTheSnapshotFails(t *testing.T) {
	handler, client, _, session := newRetireHandler(t, handlerDatabaseTools{dumpErr: errors.New("pg_dump is broken")})
	recorder := serveAgent(handler, http.MethodPost, "/agent/v1/commands/server.retire", session, `{"reason":"retire","semantic_key":"retire-2","payload":{"server_id":3,"confirm_name":"S3"}}`)
	if recorder.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body)
	}
	if forwarded := client.forwarded(); len(forwarded) != 0 {
		t.Fatalf("the retire was forwarded after a failed snapshot: %v", forwarded)
	}
	if !strings.Contains(recorder.Body.String(), operatoragent.CodeBackupToolFailed) {
		t.Fatalf("body = %s", recorder.Body)
	}
}

func TestDiagnoseReadIsServedLocally(t *testing.T) {
	handler, _, session := newForwardingHandler(t)
	handler.Diagnose = &operatoragent.Diagnostics{Root: t.TempDir(), Now: time.Now}
	recorder := serveAgent(handler, http.MethodGet, "/agent/v1/reads/server.diagnose", session, "")
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body)
	}
	var report operatoragent.DiagnoseReport
	if err := json.Unmarshal(recorder.Body.Bytes(), &report); err != nil {
		t.Fatalf("body = %s (%v)", recorder.Body, err)
	}
	if len(report.Sections) != 6 || report.Sections[0].Name != "setup" {
		t.Fatalf("report = %+v", report)
	}
}

func TestDatabaseCommandsAreServedLocally(t *testing.T) {
	handler, _, session := newForwardingHandler(t)
	root := t.TempDir()
	dataDir := filepath.Join(root, "data")
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		t.Fatal(err)
	}
	pgCtl := filepath.Join(root, "pg_ctl")
	if err := os.WriteFile(pgCtl, []byte("#!/bin/sh\nif [ \"$1\" = status ]; then echo 'pg_ctl: server is running (PID: 4)'; fi\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	handler.Database = &operatoragent.DatabaseControl{
		Config:            &operatoragent.DatabaseConfig{DataDir: dataDir, PgCtl: pgCtl},
		Root:              root,
		LookupEnvironment: func(string) string { return "" },
		Now:               time.Now,
	}
	recorder := serveAgent(handler, http.MethodPost, "/agent/v1/commands/database.status", session, `{"reason":"status","semantic_key":"db-1","payload":{}}`)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status route = %d, body = %s", recorder.Code, recorder.Body)
	}
	var status operatoragent.DatabaseStatus
	if err := json.Unmarshal(recorder.Body.Bytes(), &status); err != nil {
		t.Fatalf("body = %s (%v)", recorder.Body, err)
	}
	if !status.Running || !status.Managed {
		t.Fatalf("status = %+v", status)
	}

	handler.Database = &operatoragent.DatabaseControl{Root: root}
	recorder = serveAgent(handler, http.MethodPost, "/agent/v1/commands/database.start", session, `{"reason":"start","semantic_key":"db-2","payload":{}}`)
	if recorder.Code != http.StatusConflict || refusalCodeOf(t, recorder) != operatoragent.CodeDatabaseUnmanaged {
		t.Fatalf("unmanaged start = %d %s", recorder.Code, recorder.Body)
	}

	handler.Database = nil
	recorder = serveAgent(handler, http.MethodPost, "/agent/v1/commands/database.status", session, `{"reason":"status","semantic_key":"db-3","payload":{}}`)
	if recorder.Code != http.StatusConflict || refusalCodeOf(t, recorder) != operatoragent.CodeDatabaseUnmanaged {
		t.Fatalf("unconfigured status = %d %s", recorder.Code, recorder.Body)
	}
}
func paddedCommandRequest(size int) string {
	head := `{"reason":"r","semantic_key":"k","payload":"`
	tail := `"}`
	return head + strings.Repeat("a", size-len(head)-len(tail)) + tail
}

func paddedBuildRequest(size int) string {
	head := `{"lane":"`
	tail := `","version":"1.631.2"}`
	return head + strings.Repeat("a", size-len(head)-len(tail)) + tail
}

func refusalCodeOf(t *testing.T, recorder *httptest.ResponseRecorder) string {
	t.Helper()
	var refusal operatoragent.Refusal
	if err := json.Unmarshal(recorder.Body.Bytes(), &refusal); err != nil {
		t.Fatalf("body %s: %v", recorder.Body, err)
	}
	return refusal.Code
}

func TestCommandRouteBodyCap(t *testing.T) {
	handler, _, session := newForwardingHandler(t)
	oversized := serveAgent(handler, http.MethodPost, "/agent/v1/commands/ota.register_build", session, paddedCommandRequest(maxCommandBodyBytes+1))
	if oversized.Code != http.StatusRequestEntityTooLarge || refusalCodeOf(t, oversized) != operatoragent.CodeBodyTooLarge {
		t.Fatalf("oversized command: %d %s", oversized.Code, oversized.Body)
	}
	under := serveAgent(handler, http.MethodPost, "/agent/v1/commands/ota.register_build", session, paddedCommandRequest(maxCommandBodyBytes-1024))
	if under.Code != http.StatusConflict {
		t.Fatalf("under-cap command did not reach the backend: %d %s", under.Code, under.Body)
	}
	otherRoute := serveAgent(handler, http.MethodPost, "/agent/v1/ota/build", session, paddedBuildRequest(maxBodyBytes+1))
	if otherRoute.Code != http.StatusRequestEntityTooLarge || refusalCodeOf(t, otherRoute) != operatoragent.CodeBodyTooLarge {
		t.Fatalf("other route cap: %d %s", otherRoute.Code, otherRoute.Body)
	}
}

func TestCommandRouteCapFitsBackendCap(t *testing.T) {
	handler, backend, session := newForwardingHandler(t)
	atCap := serveAgent(handler, http.MethodPost, "/agent/v1/commands/ota.register_build", session, paddedCommandRequest(maxCommandBodyBytes))
	if atCap.Code != http.StatusConflict {
		t.Fatalf("body at the agent cap: %d %s", atCap.Code, atCap.Body)
	}
	if backend.bodyBytes >= operator.MaxCommandBodyBytes {
		t.Fatalf("forwarded %d bytes, backend cap %d", backend.bodyBytes, operator.MaxCommandBodyBytes)
	}
	over := serveAgent(handler, http.MethodPost, "/agent/v1/commands/ota.register_build", session, paddedCommandRequest(maxCommandBodyBytes+1))
	if over.Code != http.StatusRequestEntityTooLarge || refusalCodeOf(t, over) != operatoragent.CodeBodyTooLarge {
		t.Fatalf("one byte over the agent cap: %d %s", over.Code, over.Body)
	}
}

func TestForwardedReadPassesBackendNotFound(t *testing.T) {
	handler, backend, session := newForwardingHandler(t)
	recorder := serveAgent(handler, http.MethodGet, "/agent/v1/reads/gm.list?limit=5", session, "")
	if recorder.Code != http.StatusNotFound {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body)
	}
	if recorder.Body.String() != `{"error_code":"OPERATOR_UNKNOWN_READ","message":"no such read"}` {
		t.Fatalf("body changed: %s", recorder.Body)
	}
	if backend.authorization != "Bearer backend-token" {
		t.Fatalf("the backend saw %q", backend.authorization)
	}
}

func newPasswordHandler(t *testing.T) (Handler, *operatoragent.Credentials, string, *bytes.Buffer) {
	t.Helper()
	credentials := operatoragent.NewCredentials(t.TempDir())
	if err := credentials.Setup("original-password"); err != nil {
		t.Fatal(err)
	}
	sessions := operatoragent.NewSessions(time.Now)
	generation, err := credentials.Generation()
	if err != nil {
		t.Fatal(err)
	}
	session, _, err := sessions.Login(generation)
	if err != nil {
		t.Fatal(err)
	}
	buffer := &bytes.Buffer{}
	handler := Handler{
		Credentials: credentials,
		Sessions:    sessions,
		ToolLog:     operatoragent.NewToolLog(buffer, time.Now),
		Listen:      testListen,
	}
	return handler, credentials, session, buffer
}

func TestPasswordChangeRouteRefusesAndThenEndsSessions(t *testing.T) {
	handler, credentials, session, toolLog := newPasswordHandler(t)
	cases := []struct {
		name string
		body string
		code string
	}{
		{name: "wrong current", body: `{"current":"wrong-password","new":"replacement-password"}`, code: operatoragent.CodeLoginRefused},
		{name: "too short", body: `{"current":"original-password","new":"short"}`, code: operatoragent.CodePasswordTooShort},
		{name: "same", body: `{"current":"original-password","new":"original-password"}`, code: operatoragent.CodePasswordSame},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			recorder := serveAgent(handler, http.MethodPost, "/agent/v1/password", session, testCase.body)
			if recorder.Code != http.StatusConflict || refusalCodeOf(t, recorder) != testCase.code {
				t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body)
			}
		})
	}

	recorder := serveAgent(handler, http.MethodPost, "/agent/v1/password", session, `{"current":"original-password","new":"replacement-password"}`)
	if recorder.Code != http.StatusOK {
		t.Fatalf("change: %d %s", recorder.Code, recorder.Body)
	}
	if strings.Contains(toolLog.String(), "original-password") || strings.Contains(toolLog.String(), "replacement-password") {
		t.Fatalf("the tool log leaked a password: %s", toolLog.String())
	}
	if !strings.Contains(toolLog.String(), `"step":"password changed"`) {
		t.Fatalf("the tool log has no password change line: %s", toolLog.String())
	}

	stale := serveAgent(handler, http.MethodGet, "/agent/v1/modules", session, "")
	if stale.Code != http.StatusUnauthorized {
		t.Fatalf("the pre-change session survived: %d %s", stale.Code, stale.Body)
	}
	oldLogin := serveAgent(handler, http.MethodPost, "/agent/v1/login", "", `{"password":"original-password"}`)
	if oldLogin.Code != http.StatusConflict {
		t.Fatalf("the old password logged in: %d %s", oldLogin.Code, oldLogin.Body)
	}
	newLogin := serveAgent(handler, http.MethodPost, "/agent/v1/login", "", `{"password":"replacement-password"}`)
	if newLogin.Code != http.StatusOK {
		t.Fatalf("the new password did not log in: %d %s", newLogin.Code, newLogin.Body)
	}
	if err := credentials.Verify("replacement-password"); err != nil {
		t.Fatalf("the stored password is not the new one: %v", err)
	}
}

func TestOfflineResetEndsTheSessionOnTheNextRequest(t *testing.T) {
	handler, credentials, session, _ := newPasswordHandler(t)
	if err := credentials.ResetPassword("offline-reset-password"); err != nil {
		t.Fatal(err)
	}
	recorder := serveAgent(handler, http.MethodGet, "/agent/v1/modules", session, "")
	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("an offline reset left the session alive: %d %s", recorder.Code, recorder.Body)
	}
}

func TestPasswordChangeRouteNeedsTheSession(t *testing.T) {
	handler, _, _, _ := newPasswordHandler(t)
	recorder := serveAgent(handler, http.MethodPost, "/agent/v1/password", "", `{"current":"original-password","new":"replacement-password"}`)
	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body)
	}
}

func TestAgentSetupRequiredAndUnauthorized(t *testing.T) {
	handler := Handler{Credentials: operatoragent.NewCredentials(t.TempDir()), Sessions: operatoragent.NewSessions(time.Now), Listen: testListen}
	recorder := serveAgent(handler, http.MethodGet, "/agent/v1/backend/status", "", "")
	var refusal operatoragent.Refusal
	if err := json.Unmarshal(recorder.Body.Bytes(), &refusal); err != nil {
		t.Fatal(err)
	}
	if recorder.Code != http.StatusConflict || refusal.Code != operatoragent.CodeSetupRequired {
		t.Fatalf("status = %d, refusal = %+v", recorder.Code, refusal)
	}

	if err := handler.Credentials.Setup("test password"); err != nil {
		t.Fatal(err)
	}
	recorder = serveAgent(handler, http.MethodGet, "/agent/v1/backend/status", "wrong", "")
	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d", recorder.Code)
	}
}

func TestSetupRunsOnce(t *testing.T) {
	handler := Handler{Credentials: operatoragent.NewCredentials(t.TempDir()), Sessions: operatoragent.NewSessions(time.Now), Listen: testListen}
	first := serveAgent(handler, http.MethodPost, "/agent/v1/setup", "", `{"password":"test password"}`)
	if first.Code != http.StatusOK {
		t.Fatalf("first setup: %d %s", first.Code, first.Body)
	}
	second := serveAgent(handler, http.MethodPost, "/agent/v1/setup", "", `{"password":"again"}`)
	var refusal operatoragent.Refusal
	if err := json.Unmarshal(second.Body.Bytes(), &refusal); err != nil {
		t.Fatal(err)
	}
	if second.Code != http.StatusConflict || refusal.Code != operatoragent.CodeAlreadySetUp {
		t.Fatalf("second setup: %d %+v", second.Code, refusal)
	}
}

func TestAgentAPIBrowserGuard(t *testing.T) {
	handler := Handler{Credentials: operatoragent.NewCredentials(t.TempDir()), Sessions: operatoragent.NewSessions(time.Now), Listen: testListen}
	cases := []struct {
		name        string
		host        string
		origin      string
		contentType string
		wantStatus  int
		wantCode    string
	}{
		{name: "forged host", host: "evil.example:8090", contentType: "application/json", wantStatus: http.StatusForbidden, wantCode: operatoragent.CodeForbidden},
		{name: "localhost host", host: "localhost:8090", contentType: "application/json", wantStatus: http.StatusForbidden, wantCode: operatoragent.CodeForbidden},
		{name: "origin present", host: testListen, origin: "https://evil.example", contentType: "application/json", wantStatus: http.StatusForbidden, wantCode: operatoragent.CodeForbidden},
		{name: "wrong media type", host: testListen, contentType: "text/plain", wantStatus: http.StatusUnsupportedMediaType, wantCode: operatoragent.CodeBodyInvalid},
		{name: "good request", host: testListen, contentType: "application/json; charset=utf-8", wantStatus: http.StatusOK},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodPost, "/agent/v1/setup", strings.NewReader(`{"password":"test password"}`))
			request.Host = testCase.host
			request.RemoteAddr = "127.0.0.1:5000"
			request.Header.Set("Content-Type", testCase.contentType)
			if testCase.origin != "" {
				request.Header.Set("Origin", testCase.origin)
			}
			recorder := httptest.NewRecorder()
			handler.ServeHTTP(recorder, request)
			if recorder.Code != testCase.wantStatus {
				t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body)
			}
			if testCase.wantCode == "" {
				return
			}
			var refusal operatoragent.Refusal
			if err := json.Unmarshal(recorder.Body.Bytes(), &refusal); err != nil {
				t.Fatal(err)
			}
			if refusal.Code != testCase.wantCode {
				t.Fatalf("code = %q, want %q", refusal.Code, testCase.wantCode)
			}
		})
	}
}

func TestAgentAPIRejectsTrailingData(t *testing.T) {
	handler := Handler{Credentials: operatoragent.NewCredentials(t.TempDir()), Sessions: operatoragent.NewSessions(time.Now), Listen: testListen}
	recorder := serveAgent(handler, http.MethodPost, "/agent/v1/setup", "", `{"password":"test password"}{"junk":1}`)
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body)
	}
	var refusal operatoragent.Refusal
	if err := json.Unmarshal(recorder.Body.Bytes(), &refusal); err != nil {
		t.Fatal(err)
	}
	if refusal.Code != operatoragent.CodeBodyInvalid {
		t.Fatalf("code = %q", refusal.Code)
	}
}

type fakeBuildStarter struct {
	operation operatoragent.Operation
	err       error
	calls     int
}

func (starter *fakeBuildStarter) Start(context.Context, operatoragent.BuildRequest) (operatoragent.Operation, error) {
	starter.calls++
	return starter.operation, starter.err
}

func newBuildHandler(t *testing.T) (Handler, *fakeBuildStarter, string) {
	t.Helper()
	credentials := operatoragent.NewCredentials(t.TempDir())
	if err := credentials.Setup("test password"); err != nil {
		t.Fatal(err)
	}
	sessions := operatoragent.NewSessions(time.Now)
	generation, err := credentials.Generation()
	if err != nil {
		t.Fatal(err)
	}
	session, _, err := sessions.Login(generation)
	if err != nil {
		t.Fatal(err)
	}
	starter := &fakeBuildStarter{operation: operatoragent.Operation{ID: "0123456789abcdef0123456789abcdef", State: operatoragent.OperationRunning}}
	return Handler{Credentials: credentials, Sessions: sessions, Build: starter, Listen: testListen}, starter, session
}

func TestBuildRouteAnswers202WithOperationID(t *testing.T) {
	handler, starter, session := newBuildHandler(t)
	recorder := serveAgent(handler, http.MethodPost, "/agent/v1/ota/build", session, `{"lane":"code","version":"1.631.2"}`)
	if recorder.Code != http.StatusAccepted {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body)
	}
	var started struct {
		OperationID string `json:"operation_id"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &started); err != nil || started.OperationID != starter.operation.ID {
		t.Fatalf("body = %s (%v)", recorder.Body, err)
	}
	if starter.calls != 1 {
		t.Fatalf("starts = %d", starter.calls)
	}
}

func TestBuildRouteRefusesWhileAnotherRuns(t *testing.T) {
	handler, starter, session := newBuildHandler(t)
	starter.err = operatoragent.Refuse(operatoragent.CodeOperationRunning, "another ota.build operation is running")
	recorder := serveAgent(handler, http.MethodPost, "/agent/v1/ota/build", session, `{"lane":"code","version":"1.631.2"}`)
	if recorder.Code != http.StatusConflict {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body)
	}
	var refusal operatoragent.Refusal
	if err := json.Unmarshal(recorder.Body.Bytes(), &refusal); err != nil || refusal.Code != operatoragent.CodeOperationRunning {
		t.Fatalf("refusal = %+v (%v)", refusal, err)
	}
}

// blockingOperator holds the maintenance flow open inside its first read, so a
// backend start can be attempted while the guard is taken.
type blockingOperator struct {
	entered chan struct{}
	release chan struct{}
	once    sync.Once
}

func (operator *blockingOperator) Read(context.Context, string, string) (operatoragent.BackendResponse, error) {
	operator.once.Do(func() {
		close(operator.entered)
		<-operator.release
	})
	return operatoragent.BackendResponse{Status: http.StatusOK, Body: []byte(`{"revision":1}`)}, nil
}

func (*blockingOperator) Command(context.Context, operatoragent.OperatorRequest) (operatoragent.BackendResponse, error) {
	return operatoragent.BackendResponse{Status: http.StatusOK, Body: []byte(`{}`)}, nil
}

func (*blockingOperator) Version(context.Context) (operator.VersionInfo, error) {
	return operator.VersionInfo{Migration: 1}, nil
}

type staticOperator struct{}

func (staticOperator) Command(context.Context, operatoragent.OperatorRequest) (operatoragent.BackendResponse, error) {
	return operatoragent.BackendResponse{Status: http.StatusOK, Body: []byte(`{}`)}, nil
}

func (staticOperator) Read(context.Context, string, string) (operatoragent.BackendResponse, error) {
	return operatoragent.BackendResponse{Status: http.StatusOK, Body: []byte(`{"revision":1}`)}, nil
}

func (staticOperator) Version(context.Context) (operator.VersionInfo, error) {
	return operator.VersionInfo{Migration: 1}, nil
}

func TestBackendStartRefusedWhileMaintenanceRuns(t *testing.T) {
	credentials := operatoragent.NewCredentials(t.TempDir())
	if err := credentials.Setup("test password"); err != nil {
		t.Fatal(err)
	}
	sessions := operatoragent.NewSessions(time.Now)
	generation, err := credentials.Generation()
	if err != nil {
		t.Fatal(err)
	}
	session, _, err := sessions.Login(generation)
	if err != nil {
		t.Fatal(err)
	}
	guard := &operatoragent.BackendGuard{}
	tokens := &operatoragent.TokenHolder{}
	operations := operatoragent.NewOperations(t.TempDir(), nil, time.Now)
	blocking := &blockingOperator{entered: make(chan struct{}), release: make(chan struct{})}
	maintenance := operatoragent.Maintenance{Backend: coverageBackend{}, Operator: blocking, Tokens: tokens, Operations: operations, Guard: guard, Root: validSetupRoot(t)}
	handler := Handler{
		Credentials: credentials,
		Sessions:    sessions,
		Backend:     coverageBackend{},
		Operator:    blocking,
		Maintenance: maintenance,
		Operations:  operations,
		Listen:      testListen,
	}

	finished := make(chan error, 1)
	go func() {
		_, runErr := maintenance.Publish(context.Background(), "1.631.2", "release", "guard-key")
		finished <- runErr
	}()
	select {
	case <-blocking.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("the maintenance flow did not start")
	}

	recorder := serveAgent(handler, http.MethodPost, "/agent/v1/backend/start", session, `{}`)
	if recorder.Code != http.StatusConflict {
		t.Fatalf("a start during maintenance: status = %d, body = %s", recorder.Code, recorder.Body)
	}
	var refusal operatoragent.Refusal
	if err := json.Unmarshal(recorder.Body.Bytes(), &refusal); err != nil {
		t.Fatal(err)
	}
	if refusal.Code != operatoragent.CodeBackendBusy {
		t.Fatalf("code = %q, want %q", refusal.Code, operatoragent.CodeBackendBusy)
	}

	close(blocking.release)
	select {
	case runErr := <-finished:
		if runErr != nil {
			t.Fatal(runErr)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the maintenance flow did not finish")
	}

	recorder = serveAgent(handler, http.MethodPost, "/agent/v1/backend/start", session, `{}`)
	if recorder.Code != http.StatusOK {
		t.Fatalf("a start after maintenance: status = %d, body = %s", recorder.Code, recorder.Body)
	}
}

type dashboardBackendState struct{}

func (dashboardBackendState) Start(bool, string) error { return nil }
func (dashboardBackendState) Stop() error              { return nil }
func (dashboardBackendState) Status() operatoragent.BackendStatus {
	return operatoragent.BackendStatus{Running: true, PID: 7, State: "running"}
}

type dashboardVersionState struct{}

func (dashboardVersionState) Version(context.Context) (operator.VersionInfo, error) {
	commit := "abc"
	return operator.VersionInfo{GitCommit: &commit}, nil
}

type dashboardReadState struct {
	mutex sync.Mutex
	reads []string
}

func (state *dashboardReadState) record(name string) {
	state.mutex.Lock()
	defer state.mutex.Unlock()
	state.reads = append(state.reads, name)
}

func (state *dashboardReadState) recorded() []string {
	state.mutex.Lock()
	defer state.mutex.Unlock()
	return append([]string(nil), state.reads...)
}

func (state *dashboardReadState) Command(context.Context, operatoragent.OperatorRequest) (operatoragent.BackendResponse, error) {
	return operatoragent.BackendResponse{}, errors.New("no command expected")
}

func (state *dashboardReadState) Version(context.Context) (operator.VersionInfo, error) {
	return operator.VersionInfo{}, errors.New("no version expected")
}

func (state *dashboardReadState) Read(_ context.Context, name, _ string) (operatoragent.BackendResponse, error) {
	state.record(name)
	switch name {
	case "server.list":
		return operatoragent.BackendResponse{Status: 200, Body: []byte(`{"servers":[{"server_id":1,"name":"Alpha","open":true,"online_count":3}]}`)}, nil
	case "events.list":
		return operatoragent.BackendResponse{Status: 200, Body: []byte(`{"occurrences":[]}`)}, nil
	case "ota.status":
		return operatoragent.BackendResponse{Status: 200, Body: []byte(`{"active":{"code":"1.631.2","assets":null,"catalog":[]},"served":[],"misses":[]}`)}, nil
	default:
		return operatoragent.BackendResponse{Status: 404, Body: []byte(`{}`)}, nil
	}
}

func TestDashboardReadIsComposedByTheAgent(t *testing.T) {
	handler, _, session := newForwardingHandler(t)
	reads := &dashboardReadState{}
	handler.Dashboard = operatoragent.Dashboard{
		Backend:  dashboardBackendState{},
		Operator: reads,
		Version:  dashboardVersionState{},
		Now:      func() time.Time { return time.Unix(10_000, 0).UTC() },
	}
	recorder := serveAgent(handler, http.MethodGet, "/agent/v1/reads/dashboard.summary", session, "")
	if recorder.Code != http.StatusOK {
		t.Fatalf("dashboard: %d %s", recorder.Code, recorder.Body)
	}
	var summary operatoragent.DashboardSummary
	if err := json.Unmarshal(recorder.Body.Bytes(), &summary); err != nil {
		t.Fatal(err)
	}
	if !summary.Backend.Running || len(summary.Servers) != 1 || summary.Servers[0].OnlineCount != 3 || summary.Version == nil {
		t.Fatalf("summary = %+v", summary)
	}
	recorded := reads.recorded()
	if len(recorded) != 3 {
		t.Fatalf("backend reads = %v", recorded)
	}
	for _, name := range []string{"server.list", "events.list", "ota.status"} {
		if !containsString(recorded, name) {
			t.Fatalf("backend reads = %v, missing %s", recorded, name)
		}
	}
}

func TestUpdateBackendRouteRequiresAFolderAndAReason(t *testing.T) {
	handler, _, session := newForwardingHandler(t)
	directory := t.TempDir()
	handler.Backup = &operatoragent.BackupService{
		Directory:  directory,
		Operations: operatoragent.NewOperations(directory+"/ops", nil, time.Now),
		Guard:      &operatoragent.BackendGuard{},
		Now:        time.Now,
	}
	for _, body := range []string{`{"reason":"upgrade"}`, `{"folder":"/srv/backend"}`} {
		recorder := serveAgent(handler, http.MethodPost, "/agent/v1/backup/update-backend", session, body)
		if recorder.Code != http.StatusConflict || refusalCodeOf(t, recorder) != operatoragent.CodeBodyInvalid {
			t.Fatalf("%s: %d %s", body, recorder.Code, recorder.Body)
		}
	}
}

func TestBackupRoutesUseTheAgentService(t *testing.T) {
	credentials := operatoragent.NewCredentials(t.TempDir())
	if err := credentials.Setup("test password"); err != nil {
		t.Fatal(err)
	}
	sessions := operatoragent.NewSessions(time.Now)
	generation, err := credentials.Generation()
	if err != nil {
		t.Fatal(err)
	}
	session, _, err := sessions.Login(generation)
	if err != nil {
		t.Fatal(err)
	}
	directory := t.TempDir()
	guard := &operatoragent.BackendGuard{}
	backup := &operatoragent.BackupService{
		Directory:  directory,
		Keep:       5,
		Operations: operatoragent.NewOperations(directory+"/ops", nil, time.Now),
		Guard:      guard,
		Now:        time.Now,
	}
	handler := Handler{Credentials: credentials, Sessions: sessions, Backup: backup, Listen: testListen}

	listed := serveAgent(handler, http.MethodGet, "/agent/v1/backup/list", session, "")
	if listed.Code != http.StatusOK || !strings.Contains(listed.Body.String(), `"keep":5`) {
		t.Fatalf("list: %d %s", listed.Code, listed.Body)
	}

	folder := serveAgent(handler, http.MethodGet, "/agent/v1/backup/path", session, "")
	if folder.Code != http.StatusOK || !strings.Contains(folder.Body.String(), `"directory":"`+directory+`"`) {
		t.Fatalf("path: %d %s", folder.Code, folder.Body)
	}
	badPath := serveAgent(handler, http.MethodPost, "/agent/v1/backup/path", session, `{"path":""}`)
	if badPath.Code != http.StatusConflict || refusalCodeOf(t, badPath) != operatoragent.CodeBackupPathInvalid {
		t.Fatalf("empty path: %d %s", badPath.Code, badPath.Body)
	}

	missingReason := serveAgent(handler, http.MethodPost, "/agent/v1/backup/snapshot", session, `{"kind":"manual"}`)
	if missingReason.Code != http.StatusConflict || refusalCodeOf(t, missingReason) != operatoragent.CodeBodyInvalid {
		t.Fatalf("missing reason: %d %s", missingReason.Code, missingReason.Body)
	}

	noTools := serveAgent(handler, http.MethodPost, "/agent/v1/backup/snapshot", session, `{"reason":"manual"}`)
	if noTools.Code != http.StatusConflict || refusalCodeOf(t, noTools) != operatoragent.CodeBackupToolsMissing {
		t.Fatalf("no tools: %d %s", noTools.Code, noTools.Body)
	}

	restoreBody := serveAgent(handler, http.MethodPost, "/agent/v1/backup/restore", session, `{"reason":"r"}`)
	if restoreBody.Code != http.StatusConflict || refusalCodeOf(t, restoreBody) != operatoragent.CodeBodyInvalid {
		t.Fatalf("restore without id: %d %s", restoreBody.Code, restoreBody.Body)
	}
	streamRestore := serveAgent(handler, http.MethodPost, "/agent/v1/backup/restore", session, `{"id":"20260101T000000.000000000Z-manual","reason":"r","stream":true}`)
	if streamRestore.Code != http.StatusConflict || refusalCodeOf(t, streamRestore) != operatoragent.CodeBackupToolsMissing {
		t.Fatalf("streaming restore without tools: %d %s", streamRestore.Code, streamRestore.Body)
	}

	restorePlayerMissingFields := serveAgent(handler, http.MethodPost, "/agent/v1/backup/restore-player", session, `{"id":"20260101T000000.000000000Z-manual","reason":"r"}`)
	if restorePlayerMissingFields.Code != http.StatusConflict || refusalCodeOf(t, restorePlayerMissingFields) != operatoragent.CodeBodyInvalid {
		t.Fatalf("player restore without player id: %d %s", restorePlayerMissingFields.Code, restorePlayerMissingFields.Body)
	}
	streamRestorePlayer := serveAgent(handler, http.MethodPost, "/agent/v1/backup/restore-player", session, `{"id":"20260101T000000.000000000Z-manual","player_id":7,"reason":"r","stream":true}`)
	if streamRestorePlayer.Code != http.StatusConflict || refusalCodeOf(t, streamRestorePlayer) != operatoragent.CodeBackupToolsMissing {
		t.Fatalf("streaming player restore without tools: %d %s", streamRestorePlayer.Code, streamRestorePlayer.Body)
	}

	previewWithoutName := serveAgent(handler, http.MethodGet, "/agent/v1/backup/restore-preview", session, "")
	if previewWithoutName.Code != http.StatusConflict || refusalCodeOf(t, previewWithoutName) != operatoragent.CodeBodyInvalid {
		t.Fatalf("preview without name: %d %s", previewWithoutName.Code, previewWithoutName.Body)
	}
	previewWithoutTools := serveAgent(handler, http.MethodGet, "/agent/v1/backup/restore-preview?name=20260101T000000.000000000Z-manual", session, "")
	if previewWithoutTools.Code != http.StatusConflict || refusalCodeOf(t, previewWithoutTools) != operatoragent.CodeBackupToolsMissing {
		t.Fatalf("preview without tools: %d %s", previewWithoutTools.Code, previewWithoutTools.Body)
	}
	previewRead := serveAgent(handler, http.MethodGet, "/agent/v1/reads/backup.restore_preview?name=20260101T000000.000000000Z-manual", session, "")
	if previewRead.Code != http.StatusConflict || refusalCodeOf(t, previewRead) != operatoragent.CodeBackupToolsMissing {
		t.Fatalf("generic preview read: %d %s", previewRead.Code, previewRead.Body)
	}

	snapshotID := "20260101T000000.000000000Z-manual"
	manifest := operatoragent.BackupManifest{ID: snapshotID, Kind: operatoragent.BackupKindManual, CreatedAt: time.Now().UTC(), Database: "gxb_bk", Migration: 183}
	encoded, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(directory, snapshotID+".json"), encoded, 0o600); err != nil {
		t.Fatal(err)
	}
	pinned := serveAgent(handler, http.MethodPost, "/agent/v1/backup/pin", session, `{"id":"`+snapshotID+`","name":"keep me"}`)
	if pinned.Code != http.StatusOK || !strings.Contains(pinned.Body.String(), `"pinned":true`) {
		t.Fatalf("pin: %d %s", pinned.Code, pinned.Body)
	}
	unpinned := serveAgent(handler, http.MethodPost, "/agent/v1/backup/unpin", session, `{"id":"`+snapshotID+`"}`)
	if unpinned.Code != http.StatusOK || !strings.Contains(unpinned.Body.String(), `"name":"keep me"`) {
		t.Fatalf("unpin: %d %s", unpinned.Code, unpinned.Body)
	}
	unknownPin := serveAgent(handler, http.MethodPost, "/agent/v1/backup/pin", session, `{"id":"20260102T000000.000000000Z-manual","name":"x"}`)
	if unknownPin.Code != http.StatusConflict || refusalCodeOf(t, unknownPin) != operatoragent.CodeBackupUnknown {
		t.Fatalf("unknown pin: %d %s", unknownPin.Code, unknownPin.Body)
	}
	pinWithoutName := serveAgent(handler, http.MethodPost, "/agent/v1/backup/pin", session, `{"id":"`+snapshotID+`"}`)
	if pinWithoutName.Code != http.StatusConflict || refusalCodeOf(t, pinWithoutName) != operatoragent.CodeBodyInvalid {
		t.Fatalf("pin without name: %d %s", pinWithoutName.Code, pinWithoutName.Body)
	}
	deleteWithoutReason := serveAgent(handler, http.MethodPost, "/agent/v1/backup/delete", session, `{"ids":["`+snapshotID+`"]}`)
	if deleteWithoutReason.Code != http.StatusConflict || refusalCodeOf(t, deleteWithoutReason) != operatoragent.CodeBodyInvalid {
		t.Fatalf("delete without reason: %d %s", deleteWithoutReason.Code, deleteWithoutReason.Body)
	}

	if _, err := backup.Pin(snapshotID, "keep me"); err != nil {
		t.Fatal(err)
	}
	pinnedDelete := serveAgent(handler, http.MethodPost, "/agent/v1/backup/delete", session, `{"ids":["`+snapshotID+`"],"reason":"forced"}`)
	if pinnedDelete.Code != http.StatusConflict || !strings.Contains(pinnedDelete.Body.String(), `"error_code":"`+operatoragent.CodeBackupPinned+`"`) {
		t.Fatalf("delete pinned: %d %s", pinnedDelete.Code, pinnedDelete.Body)
	}

	badSchedule := serveAgent(handler, http.MethodPost, "/agent/v1/backup/schedule", session, `{"schedule":"2d"}`)
	if badSchedule.Code != http.StatusConflict || refusalCodeOf(t, badSchedule) != operatoragent.CodeSettingsInvalid {
		t.Fatalf("bad schedule: %d %s", badSchedule.Code, badSchedule.Body)
	}
	badKeep := serveAgent(handler, http.MethodPost, "/agent/v1/backup/keep", session, `{"keep":7}`)
	if badKeep.Code != http.StatusConflict || refusalCodeOf(t, badKeep) != operatoragent.CodeSettingsInvalid {
		t.Fatalf("bad keep: %d %s", badKeep.Code, badKeep.Body)
	}

	wrongMethod := serveAgent(handler, http.MethodGet, "/agent/v1/backup/snapshot", session, "")
	if wrongMethod.Code != http.StatusNotFound {
		t.Fatalf("wrong method: %d %s", wrongMethod.Code, wrongMethod.Body)
	}
}

func containsString(values []string, wanted string) bool {
	for _, value := range values {
		if value == wanted {
			return true
		}
	}
	return false
}

// TestSetupStatusRouteAnswersTheReadinessReport proves the GUI-token route the
// dashboard warning and the CLI setup status read.
func TestSetupStatusRouteAnswersTheReadinessReport(t *testing.T) {
	credentials := operatoragent.NewCredentials(t.TempDir())
	if err := credentials.Setup("test password"); err != nil {
		t.Fatal(err)
	}
	sessions := operatoragent.NewSessions(time.Now)
	generation, err := credentials.Generation()
	if err != nil {
		t.Fatal(err)
	}
	session, _, err := sessions.Login(generation)
	if err != nil {
		t.Fatal(err)
	}
	root := validSetupRoot(t)
	handler := Handler{
		Credentials: credentials,
		Sessions:    sessions,
		Settings:    &operatoragent.SettingsService{Root: root},
		Listen:      testListen,
	}
	recorder := serveAgent(handler, http.MethodGet, setupStatusPath, session, "")
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body)
	}
	var report operatoragent.SetupReport
	if err := json.Unmarshal(recorder.Body.Bytes(), &report); err != nil {
		t.Fatal(err)
	}
	if len(report.Items) != 4 {
		t.Fatalf("items = %+v", report.Items)
	}
	for _, key := range []string{operatoragent.SetupKeyBackendPath, operatoragent.SetupKeyOTARoot, operatoragent.SetupKeyResPath} {
		item := operatoragent.SetupItem{}
		for _, candidate := range report.Items {
			if candidate.Key == key {
				item = candidate
			}
		}
		if !item.OK {
			t.Fatalf("item %s = %+v", key, item)
		}
	}
}
