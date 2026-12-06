package agentapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"

	"gxb.local/backend/v2/internal/application/operatoragent"
)

type recordingBackend struct {
	actions  []string
	startErr error
	running  bool
}

func (backend *recordingBackend) Start(bool, string) error {
	backend.actions = append(backend.actions, "start")
	if backend.startErr != nil {
		return backend.startErr
	}
	backend.running = true
	return nil
}

func (backend *recordingBackend) Stop() error {
	backend.actions = append(backend.actions, "stop")
	backend.running = false
	return nil
}

func (backend *recordingBackend) Status() operatoragent.BackendStatus {
	return operatoragent.BackendStatus{Running: backend.running}
}

// recordingOperator records the commands the restart's logout step sends.
type recordingOperator struct {
	staticOperator
	commands []string
}

func (recorder *recordingOperator) Command(_ context.Context, request operatoragent.OperatorRequest) (operatoragent.BackendResponse, error) {
	recorder.commands = append(recorder.commands, request.Name)
	return operatoragent.BackendResponse{Status: http.StatusOK, Body: []byte(`{}`)}, nil
}

func wireBackendRoutes(handler *Handler, backend operatoragent.BackendControl, guard *operatoragent.BackendGuard) *recordingOperator {
	commands := &recordingOperator{}
	handler.Backend = backend
	handler.Maintenance.Backend = backend
	handler.Maintenance.Operator = commands
	handler.Maintenance.Tokens = &operatoragent.TokenHolder{}
	handler.Maintenance.Guard = guard
	return commands
}

func TestBackendRestartStopsThenStarts(t *testing.T) {
	handler, _, session := newForwardingHandler(t)
	backend := &recordingBackend{running: true}
	commands := wireBackendRoutes(&handler, backend, &operatoragent.BackendGuard{})

	recorder := serveAgent(handler, http.MethodPost, backendRestartPath, session, `{}`)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body)
	}
	if strings.Join(backend.actions, ",") != "stop,start" {
		t.Fatalf("actions = %v", backend.actions)
	}
	if strings.Join(commands.commands, ",") != "session.logout_all" {
		t.Fatalf("commands = %v", commands.commands)
	}
	var status operatoragent.BackendStatus
	if err := json.Unmarshal(recorder.Body.Bytes(), &status); err != nil || !status.Running {
		t.Fatalf("status = %+v (%v)", status, err)
	}
}

func TestBackendRestartFailureSaysTheBackendIsStopped(t *testing.T) {
	handler, _, session := newForwardingHandler(t)
	backend := &recordingBackend{running: true, startErr: errors.New("binary missing")}
	wireBackendRoutes(&handler, backend, &operatoragent.BackendGuard{})

	recorder := serveAgent(handler, http.MethodPost, backendRestartPath, session, `{}`)
	if recorder.Code != http.StatusConflict {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body)
	}
	var refusal operatoragent.Refusal
	if err := json.Unmarshal(recorder.Body.Bytes(), &refusal); err != nil {
		t.Fatal(err)
	}
	if refusal.Code != operatoragent.CodeBackendRestartFailed || !strings.Contains(refusal.Message, "now stopped") {
		t.Fatalf("refusal = %+v", refusal)
	}
	if strings.Join(backend.actions, ",") != "stop,start" {
		t.Fatalf("actions = %v", backend.actions)
	}
}

func TestBackendRestartRefusedWhileAnotherActionRuns(t *testing.T) {
	handler, _, session := newForwardingHandler(t)
	backend := &recordingBackend{running: true}
	guard := &operatoragent.BackendGuard{}
	if !guard.TryLock() {
		t.Fatal("the guard was not free")
	}
	defer guard.Unlock()
	wireBackendRoutes(&handler, backend, guard)

	recorder := serveAgent(handler, http.MethodPost, backendRestartPath, session, `{}`)
	if recorder.Code != http.StatusConflict {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body)
	}
	var refusal operatoragent.Refusal
	if err := json.Unmarshal(recorder.Body.Bytes(), &refusal); err != nil || refusal.Code != operatoragent.CodeBackendBusy {
		t.Fatalf("refusal = %+v (%v)", refusal, err)
	}
	if len(backend.actions) != 0 {
		t.Fatalf("a busy restart touched the backend: %v", backend.actions)
	}
}
