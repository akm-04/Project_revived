package operatoragent

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sync"

	"gxb.local/backend/v2/internal/application/operator"
)

// BackendStatus is what `backend status` reports.
type BackendStatus struct {
	Running bool   `json:"running"`
	PID     int    `json:"pid,omitempty"`
	State   string `json:"state,omitempty"`
}

// BackendControl is the agent's process-control port.
type BackendControl interface {
	Start(closed bool, token string) error
	Stop() error
	Status() BackendStatus
}

// BackendGuard admits one backend lifecycle action at a time: a start, a stop
// or a whole maintenance flow. It refuses rather than queues. It also stays
// closed while a restore recovery is pending (A-222), so a failed startup
// recovery cannot be overwritten by a new destructive action.
type BackendGuard struct {
	mutex sync.Mutex

	recoveryMutex sync.Mutex
	recovery      *Refusal
}

// TryLock takes the guard when it is free.
func (guard *BackendGuard) TryLock() bool {
	return guard.mutex.TryLock()
}

// Unlock releases the guard.
func (guard *BackendGuard) Unlock() {
	guard.mutex.Unlock()
}

// Acquire takes the guard for a backend lifecycle or destructive action. While
// a restore recovery is pending it refuses with CodeBackupRecoveryRequired,
// naming the journal the operator must settle.
func (guard *BackendGuard) Acquire() error {
	guard.recoveryMutex.Lock()
	pending := guard.recovery
	guard.recoveryMutex.Unlock()
	if pending != nil {
		return pending
	}
	if !guard.mutex.TryLock() {
		return Refuse(CodeBackendBusy, "a backend operation is already running")
	}
	return nil
}

// RequireRecovery closes admission until ClearRecovery, which only a successful
// RecoverRestore calls.
func (guard *BackendGuard) RequireRecovery() {
	guard.recoveryMutex.Lock()
	defer guard.recoveryMutex.Unlock()
	guard.recovery = Refuse(CodeBackupRecoveryRequired, "a previous restore left "+backupStateFileName+" unresolved: run backup recover before any backend lifecycle or destructive action")
}

// ClearRecovery admits backend actions again.
func (guard *BackendGuard) ClearRecovery() {
	guard.recoveryMutex.Lock()
	defer guard.recoveryMutex.Unlock()
	guard.recovery = nil
}

// OperatorRequest is one forwarded operator command.
type OperatorRequest struct {
	Name     string
	Envelope operator.Envelope
	Payload  json.RawMessage
}

// BackendResponse is a backend operator-API answer, status and body verbatim.
type BackendResponse struct {
	Status int
	Body   []byte
}

// OperatorClient is the agent's outbound operator-API port.
type OperatorClient interface {
	Command(context.Context, OperatorRequest) (BackendResponse, error)
	Read(ctx context.Context, name, query string) (BackendResponse, error)
	Version(context.Context) (operator.VersionInfo, error)
}

// Maintenance is the OTA publish/withdraw flow. Publish activates the release
// in process and then forces every player to log in again (owner ruling Q4);
// withdraw keeps the maintenance window of I11A_OTA_RELEASE_V1 ruling 13. A
// failure names the failed step in the operation record.
type Maintenance struct {
	Backend    BackendControl
	Operator   OperatorClient
	Tokens     *TokenHolder
	Operations *Operations
	Guard      *BackendGuard
	// Root is the agent root holding agent.json; the P1/P2 setup gate reads it.
	Root string
	// Database is the managed PostgreSQL control; nil or unmanaged skips the
	// database step of RestartAll.
	Database *DatabaseControl
}

// StartBackend mints the per-start operator token and launches the backend. The
// holder takes the new token only after the launch succeeds, so a refused start
// keeps the live per-start token in place.
func StartBackend(backend BackendControl, tokens *TokenHolder, closed bool) error {
	token, err := NewToken()
	if err != nil {
		return err
	}
	if err := backend.Start(closed, token); err != nil {
		return err
	}
	tokens.Set(token)
	return nil
}

// Publish activates the release in process; the ota.publish reply returns only
// after serving refreshed, then session.logout_all forces the relog. It never
// stops or restarts the backend.
func (maintenance Maintenance) Publish(ctx context.Context, version, reason, semanticKey string) (Operation, error) {
	return maintenance.run(ctx, "ota.publish", version, reason, semanticKey, false)
}

// Withdraw is not covered by owner ruling Q4 and keeps the maintenance window.
func (maintenance Maintenance) Withdraw(ctx context.Context, version, reason, semanticKey string) (Operation, error) {
	return maintenance.run(ctx, "ota.withdraw", version, reason, semanticKey, true)
}

// Stop forces every player to log in again and then stops the backend. A
// backend that is not running has nothing to log out, so the step records the
// skip instead of sending a command no client can act on.
func (maintenance Maintenance) Stop(ctx context.Context, reason string) (Operation, error) {
	if err := maintenance.Guard.Acquire(); err != nil {
		return Operation{}, err
	}
	defer maintenance.Guard.Unlock()

	steps := make([]Step, 0, 2)
	if maintenance.Backend.Status().Running {
		steps = append(steps, tolerateFailure(maintenance.logoutStep(reason)))
	} else {
		steps = append(steps, Step{Name: "session.logout_all", Run: func(context.Context) (any, error) {
			return map[string]string{"skipped": "the backend is not running"}, nil
		}})
	}
	steps = append(steps, Step{Name: "stop backend", Run: func(context.Context) (any, error) {
		return nil, maintenance.Backend.Stop()
	}})
	return maintenance.Operations.Run(ctx, "backend.stop", steps)
}

// tolerateFailure records a failed step and lets the operation go on. Stop
// uses it for the logout: a hung backend must still stop, and Start logs
// everyone out again anyway.
func tolerateFailure(step Step) Step {
	return Step{Name: step.Name, Run: func(ctx context.Context) (any, error) {
		result, err := step.Run(ctx)
		if err != nil {
			return map[string]string{"failed": err.Error()}, nil
		}
		return result, nil
	}}
}

// Start launches the backend and then forces every player to log in again, so
// a backend stopped outside the tool or after a crash also ends its sessions.
func (maintenance Maintenance) Start(ctx context.Context, closed bool, reason string) (Operation, error) {
	if err := maintenance.Guard.Acquire(); err != nil {
		return Operation{}, err
	}
	defer maintenance.Guard.Unlock()
	if err := requireSetup(CheckSetup(maintenance.Root), setupKeysBackend...); err != nil {
		return Operation{}, err
	}

	steps := []Step{
		{Name: "start backend", Run: func(context.Context) (any, error) {
			return nil, StartBackend(maintenance.Backend, maintenance.Tokens, closed)
		}},
		maintenance.logoutStep(reason),
	}
	return maintenance.Operations.Run(ctx, "backend.start", steps)
}

// Restart stops and starts the backend and then forces every player to log in
// again. A failure after the stop leaves the backend stopped; the refusal says
// so and keeps the release guard's own code.
func (maintenance Maintenance) Restart(ctx context.Context, closed bool, reason string) (Operation, error) {
	if err := maintenance.Guard.Acquire(); err != nil {
		return Operation{}, err
	}
	defer maintenance.Guard.Unlock()
	if err := requireSetup(CheckSetup(maintenance.Root), setupKeysBackend...); err != nil {
		return Operation{}, err
	}

	steps := []Step{
		{Name: "stop backend", Run: func(context.Context) (any, error) {
			return nil, maintenance.Backend.Stop()
		}},
		{Name: "start backend", Run: func(context.Context) (any, error) {
			if err := StartBackend(maintenance.Backend, maintenance.Tokens, closed); err != nil {
				return nil, restartStartRefusal(err)
			}
			return nil, nil
		}},
		maintenance.logoutStep(reason),
	}
	return maintenance.Operations.Run(ctx, "backend.restart", steps)
}

// RestartAll is S4: stop the backend, restart the managed database, start the
// backend, then prove the operator API answers. Each step is recorded, so a
// failure stops at a known step. The database step is skipped when PostgreSQL
// is managed outside the tool.
func (maintenance Maintenance) RestartAll(ctx context.Context, reason string) (Operation, error) {
	if err := maintenance.Guard.Acquire(); err != nil {
		return Operation{}, err
	}
	defer maintenance.Guard.Unlock()
	if err := requireSetup(CheckSetup(maintenance.Root), setupKeysBackend...); err != nil {
		return Operation{}, err
	}

	steps := []Step{
		{Name: "stop backend", Run: func(context.Context) (any, error) {
			return nil, maintenance.Backend.Stop()
		}},
		{Name: "restart database", Run: func(ctx context.Context) (any, error) {
			if maintenance.Database == nil || !maintenance.Database.Managed() {
				return map[string]string{"skipped": "PostgreSQL is managed outside the tool"}, nil
			}
			if err := maintenance.Database.Restart(ctx); err != nil {
				return nil, err
			}
			return map[string]string{"state": "restarted"}, nil
		}},
		{Name: "start backend", Run: func(context.Context) (any, error) {
			return nil, StartBackend(maintenance.Backend, maintenance.Tokens, false)
		}},
		{Name: "health check", Run: func(ctx context.Context) (any, error) {
			if maintenance.Operator == nil {
				return map[string]string{"verified": "false"}, nil
			}
			version, err := maintenance.Operator.Version(ctx)
			if err != nil {
				return nil, err
			}
			return map[string]any{"migration": version.Migration}, nil
		}},
	}
	return maintenance.Operations.Run(ctx, "backend.restart_all", steps)
}

// logoutStep logs every session out with a reason that names what happened; a
// stop, start or restart each mints its own key, so no two commands replay.
func (maintenance Maintenance) logoutStep(reason string) Step {
	key, err := newLogoutSemanticKey()
	if err != nil {
		return Step{Name: "session.logout_all", Run: func(context.Context) (any, error) { return nil, err }}
	}
	return Step{Name: "session.logout_all", Run: func(ctx context.Context) (any, error) {
		return maintenance.logoutAll(ctx, reason, key)
	}}
}

// restartStartRefusal keeps the release guard's code so a GUI restart reports
// "publish an assets release" and also says the backend is now stopped.
func restartStartRefusal(err error) error {
	var refusal *Refusal
	if errors.As(err, &refusal) && refusal.Code == CodeBackendNoAssetsRelease {
		return Refuse(refusal.Code, "the backend is now stopped: "+refusal.Message)
	}
	return Refuse(CodeBackendRestartFailed, "the backend is now stopped: the restart could not start it: "+err.Error())
}

func (maintenance Maintenance) run(ctx context.Context, command, version, reason, semanticKey string, maintenanceWindow bool) (Operation, error) {
	if err := maintenance.Guard.Acquire(); err != nil {
		return Operation{}, err
	}
	defer maintenance.Guard.Unlock()
	if command == "ota.publish" {
		if err := requireSetup(CheckSetup(maintenance.Root), setupKeysPublish...); err != nil {
			return Operation{}, err
		}
	}

	var revision int64
	steps := make([]Step, 0, 7)
	if maintenanceWindow {
		steps = append(steps,
			Step{Name: "stop backend", Run: func(context.Context) (any, error) { return nil, maintenance.Backend.Stop() }},
			Step{Name: "start backend closed", Run: func(context.Context) (any, error) {
				return nil, StartBackend(maintenance.Backend, maintenance.Tokens, true)
			}})
	}
	steps = append(steps,
		Step{Name: "read active revision", Run: func(ctx context.Context) (any, error) {
			response, err := maintenance.Operator.Read(ctx, "ota.status", "")
			if err != nil {
				return nil, err
			}
			if response.Status != 200 {
				return nil, &BackendRefusal{Status: response.Status, Body: response.Body}
			}
			var status struct {
				Revision int64 `json:"revision"`
			}
			if err := json.Unmarshal(response.Body, &status); err != nil {
				return nil, fmt.Errorf("ota.status replied no revision: %w", err)
			}
			revision = status.Revision
			return map[string]any{"revision": revision}, nil
		}},
		Step{Name: command, Run: func(ctx context.Context) (any, error) {
			payload, err := json.Marshal(map[string]string{"version": version})
			if err != nil {
				return nil, err
			}
			response, err := maintenance.Operator.Command(ctx, OperatorRequest{
				Name: command,
				Envelope: operator.Envelope{
					Principal:        "root",
					Role:             operator.RoleRoot,
					Scope:            "global",
					Reason:           reason,
					SemanticKey:      semanticKey,
					ExpectedRevision: &revision,
				},
				Payload: payload,
			})
			if err != nil {
				return nil, err
			}
			if response.Status < 200 || response.Status >= 300 {
				return nil, &BackendRefusal{Status: response.Status, Body: response.Body}
			}
			return json.RawMessage(response.Body), nil
		}},
		Step{Name: "session.logout_all", Run: func(ctx context.Context) (any, error) {
			return maintenance.logoutAll(ctx, logoutAllReason(command, version), logoutAllSemanticKey(semanticKey))
		}})
	if maintenanceWindow {
		steps = append(steps,
			Step{Name: "stop backend", Run: func(context.Context) (any, error) { return nil, maintenance.Backend.Stop() }},
			Step{Name: "start backend open", Run: func(context.Context) (any, error) {
				return nil, StartBackend(maintenance.Backend, maintenance.Tokens, false)
			}})
	}
	return maintenance.Operations.Run(ctx, "maintenance."+command, steps)
}

// logoutAll is the maintenance step that makes every client relogin and take
// MID 2 (I11A_1_PLAN L6 item 3). It runs only after the publish committed.
func (maintenance Maintenance) logoutAll(ctx context.Context, reason, semanticKey string) (any, error) {
	response, err := maintenance.Operator.Command(ctx, OperatorRequest{
		Name: "session.logout_all",
		Envelope: operator.Envelope{
			Principal:   "root",
			Role:        operator.RoleRoot,
			Scope:       "global",
			Reason:      reason,
			SemanticKey: semanticKey,
		},
		Payload: json.RawMessage(`{}`),
	})
	if err != nil {
		return nil, err
	}
	if response.Status < 200 || response.Status >= 300 {
		return nil, &BackendRefusal{Status: response.Status, Body: response.Body}
	}
	return json.RawMessage(response.Body), nil
}

func logoutAllReason(command, version string) string {
	if command == "ota.withdraw" {
		return "ota withdraw " + version
	}
	return "ota publish " + version
}

// logoutAllSemanticKey derives a stable key from the publish key, so a resend
// replays the logout instead of keying a second command (the bus keys are
// unique per command, 1-128 chars).
func logoutAllSemanticKey(semanticKey string) string {
	digest := sha256.Sum256([]byte("session.logout_all\x00" + semanticKey))
	return hex.EncodeToString(digest[:])
}

// newLogoutSemanticKey mints a fresh key for one backend lifecycle logout. The
// bus accepts 1-128 characters, so 16 random bytes encode to a safe 32.
func newLogoutSemanticKey() (string, error) {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(raw[:]), nil
}
