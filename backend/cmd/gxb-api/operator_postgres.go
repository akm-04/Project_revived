//go:build postgres

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime/debug"
	"time"

	"gxb.local/backend/v2/internal/adapters/operatorapi"
	"gxb.local/backend/v2/internal/adapters/postgres/operatorstore"
	appidentity "gxb.local/backend/v2/internal/application/identitylifecycle"
	"gxb.local/backend/v2/internal/application/operator"
	appotarelease "gxb.local/backend/v2/internal/application/otarelease"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/clock"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/policy"
	"gxb.local/backend/v2/internal/foundation/tx"
)

const defaultOperatorAddress = "127.0.0.1:8091"

// startOperator opens the operator listener (I11A_ARCHITECTURE_V1 ruling 1,
// I11A_OPERATOR_COMMANDS_V1 ruling 7) when the agent passed its per-start
// token in GXB_OPERATOR_TOKEN; without a token there is no operator surface.
func startOperator(ctx context.Context, runner tx.Runner, handlers map[string]operator.Handler, reads map[string]operator.ReadHandler, modules []operator.Module, version func(context.Context) (any, error), committed otaAfterCommit, removeItems removeItemsAfterCommit, tuningResets operator.TuningResetAll) {
	token := os.Getenv("GXB_OPERATOR_TOKEN")
	if token == "" {
		log.Printf("operator listener disabled: GXB_OPERATOR_TOKEN is not set")
		return
	}
	// Keep the secret out of any child process environment.
	_ = os.Unsetenv("GXB_OPERATOR_TOKEN")
	address := os.Getenv("GXB_OPERATOR_ADDR")
	if address == "" {
		address = defaultOperatorAddress
	}
	listener, err := net.Listen("tcp", address)
	if err != nil {
		log.Fatalf("operator listener: %v", err)
	}
	bound, ok := listener.Addr().(*net.TCPAddr)
	if !ok || !bound.IP.IsLoopback() {
		log.Fatalf("operator listener must bind a loopback address, got %s", listener.Addr())
	}
	bus := operator.Bus{Runner: runner, Clock: clock.System{}, Store: operatorstore.Store{}, Handlers: handlers}
	executor := postCommitExecutor{Next: bus, OTA: committed, RemoveItems: removeItems, TuningResets: tuningResets}
	server := &http.Server{Handler: operatorapi.Handler{Bus: executor, Token: token, Reads: reads, Modules: modules, Version: version}, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: time.Minute, WriteTimeout: 5 * time.Minute, IdleTimeout: time.Minute}
	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = server.Shutdown(shutdownCtx)
	}()
	go func() {
		log.Printf("operator listener on %s", listener.Addr())
		if err := server.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("operator listener: %v", err)
		}
	}()
}

// bindModule attaches the declared command and read handlers. The registry
// fails closed, so a declaration left without a handler stops startup instead
// of becoming an uncallable or half-checked command.
func bindModule(module operator.Module, commands map[string]operator.Handler, reads map[string]operator.ReadHandler) operator.Module {
	bound, err := module.BindCommands(commands)
	if err != nil {
		log.Fatalf("operator modules: %v", err)
	}
	bound, err = bound.BindReads(reads)
	if err != nil {
		log.Fatalf("operator modules: %v", err)
	}
	return bound
}

// otaAfterCommit is what an applied OTA command changes outside the database.
// settings.json is written by its own command handler, so there is no settings
// copy here (S1 item 1).
type otaAfterCommit struct {
	Root string
	// RecordSettings writes the ota_settings history row after a committed
	// ota.settings.set. The file is already in force, so a failure only logs.
	RecordSettings func(context.Context, string) error
	Serving        *appotarelease.Serving
}

// postCommitExecutor runs the OTA effects that must not happen inside the bus
// transaction, once the command has committed: the activation history mirror
// (the file stays the record, so a failed mirror only logs) and a serving
// refresh so MID 2/20480 and /res see the change at once instead of after the
// refresh interval.
type postCommitExecutor struct {
	Next         operatorapi.Executor
	OTA          otaAfterCommit
	RemoveItems  removeItemsAfterCommit
	TuningResets operator.TuningResetAll
}

// removeItemsAfterCommit revokes the edited player's live session after the
// inventory command commits. The reply's session_revoked field is updated with
// the actual revocation; a failure is reported there and logged, never returned
// as a command failure because the inventory change already committed.
type removeItemsAfterCommit struct {
	Runner     tx.Runner
	Operations operation.Factory
	Logout     appidentity.LogoutCommands
}

func (after removeItemsAfterCommit) Apply(ctx context.Context, command operator.Command, outcome operator.Outcome) operator.Outcome {
	if after.Runner.DB == nil || after.Logout.Store == nil || command.ModuleCommand != "player.remove_items" {
		return outcome
	}
	var payload struct {
		PlayerID int64 `json:"player_id"`
		Logout   *bool `json:"logout"`
	}
	if err := json.Unmarshal(command.Payload, &payload); err != nil {
		return outcome
	}
	if payload.Logout != nil && !*payload.Logout || payload.PlayerID <= 0 {
		return outcome
	}
	revoked := int64(0)
	var revokeErr error
	current, err := after.Operations.New(policy.Set{})
	if err != nil {
		revokeErr = err
	} else {
		_, revokeErr = after.Runner.Run(ctx, current, removeItemsLogoutProfile(), tx.Options{Isolation: tx.Serializable}, tx.RetryPolicy{MaxAttempts: 3, RetryDefiniteAbort: true}, nil, func(ctx context.Context, scope tx.Scope) error {
			result, logoutErr := after.Logout.Logout(ctx, scope.Tx, []identity.PlayerID{identity.PlayerID(payload.PlayerID)}, nil, scope.Operation.StartedAt, 0, command.Envelope.SemanticKey)
			if logoutErr != nil {
				return logoutErr
			}
			revoked = result.Revoked
			return nil
		})
	}
	var result map[string]json.RawMessage
	if err := json.Unmarshal(outcome.Result, &result); err != nil {
		return outcome
	}
	encodedRevoked, err := json.Marshal(revoked > 0)
	if err != nil {
		return outcome
	}
	result["session_revoked"] = encodedRevoked
	if revokeErr != nil {
		log.Printf("player.remove_items logout: %v", revokeErr)
		encodedError, encodeErr := json.Marshal(revokeErr.Error())
		if encodeErr == nil {
			result["session_revoke_error"] = encodedError
		}
	}
	merged, err := json.Marshal(result)
	if err != nil {
		return outcome
	}
	outcome.Result = merged
	return outcome
}

func removeItemsLogoutProfile() tx.Profile {
	return tx.Profile{Name: "operator-remove-items-logout", AcquireTimeout: 2 * time.Second, LockTimeout: 5 * time.Second, StatementTimeout: 10 * time.Second, TransactionTimeout: 30 * time.Second, CleanupTimeout: time.Second, ReconcileTimeout: 5 * time.Second, OperationTimeout: 60 * time.Second}
}

func (executor postCommitExecutor) Execute(ctx context.Context, command operator.Command) (operator.Outcome, error) {
	outcome, err := executor.Next.Execute(ctx, command)
	if err != nil || outcome.State != operator.StateApplied {
		return outcome, err
	}
	// The effects outlive the request: a disconnected operator must not cut them.
	detached := context.WithoutCancel(ctx)
	switch command.ModuleCommand {
	case "ota.settings.set":
		if executor.OTA.RecordSettings != nil {
			if recordErr := executor.OTA.RecordSettings(detached, command.Envelope.SemanticKey); recordErr != nil {
				log.Printf("ota settings audit row: %v", recordErr)
			}
		}
		return outcome, nil
	case "ota.publish":
		if !outcome.Replayed {
			if writeErr := mirrorActivation(executor.OTA.Root, command.Envelope.SemanticKey, outcome.Result); writeErr != nil {
				log.Printf("ota history mirror: %v", writeErr)
			}
		}
		// The agent announces the forced relog only after this reply, so a
		// publish whose serving view did not adopt the release must fail and
		// be retried with the same key; the replay refreshes again.
		if refreshErr := refreshServing(detached, executor.OTA.Serving, command.ModuleCommand); refreshErr != nil {
			return outcome, refreshErr
		}
		return outcome, nil
	case "player.remove_items":
		if outcome.Replayed {
			return outcome, nil
		}
		return executor.RemoveItems.Apply(detached, command, outcome), nil
	case operator.CommandTuningResetAll:
		if outcome.Replayed {
			return outcome, nil
		}
		overlays, decodeErr := tuningResetAllOverlays(outcome.Result)
		if decodeErr != nil {
			log.Printf("tuning reset_all after-commit: %v", decodeErr)
			return outcome, nil
		}
		if hookErr := executor.TuningResets.AfterCommit(detached, overlays); hookErr != nil {
			log.Printf("tuning reset_all after-commit: %v", hookErr)
		}
		return outcome, nil
	case "ota.withdraw":
		if outcome.Replayed {
			return outcome, nil
		}
		if writeErr := mirrorActivation(executor.OTA.Root, command.Envelope.SemanticKey, outcome.Result); writeErr != nil {
			log.Printf("ota history mirror: %v", writeErr)
		}
		if refreshErr := refreshServing(detached, executor.OTA.Serving, command.ModuleCommand); refreshErr != nil {
			log.Printf("%v", refreshErr)
		}
		return outcome, nil
	default:
		return outcome, nil
	}
}

// tuningResetAllOverlays names the overlays an applied reset_all changed, so
// each overlay's own post-commit hook runs once.
func tuningResetAllOverlays(result json.RawMessage) ([]string, error) {
	var reply struct {
		Overlays []struct {
			Overlay string `json:"overlay"`
		} `json:"overlays"`
	}
	if err := json.Unmarshal(result, &reply); err != nil {
		return nil, err
	}
	overlays := make([]string, 0, len(reply.Overlays))
	for _, row := range reply.Overlays {
		overlays = append(overlays, row.Overlay)
	}
	return overlays, nil
}

// refreshServing replaces the in-process serving snapshot so MID 2/20480 and
// /res agree with the committed activation before any relog is announced.
func refreshServing(ctx context.Context, serving *appotarelease.Serving, command string) error {
	if serving == nil {
		return nil
	}
	if err := serving.Refresh(ctx); err != nil {
		return fmt.Errorf("ota serving refresh after %s: %w", command, err)
	}
	return nil
}

type activationMirror struct {
	ID         int64     `json:"id"`
	Version    string    `json:"version"`
	Action     string    `json:"action"`
	CommandKey string    `json:"command_key"`
	At         time.Time `json:"at"`
}

func mirrorActivation(root, commandKey string, result json.RawMessage) error {
	if root == "" {
		return nil
	}
	var activation struct {
		ActivationID int64     `json:"activation_id"`
		Version      string    `json:"version"`
		Action       string    `json:"action"`
		At           time.Time `json:"at"`
	}
	if err := json.Unmarshal(result, &activation); err != nil {
		return err
	}
	if activation.ActivationID == 0 {
		return nil
	}
	document, err := json.Marshal(activationMirror{ID: activation.ActivationID, Version: activation.Version, Action: activation.Action, CommandKey: commandKey, At: activation.At})
	if err != nil {
		return err
	}
	directory := filepath.Join(root, "updates", "history")
	if err := os.MkdirAll(directory, 0o755); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(directory, fmt.Sprintf("%d.json", activation.ActivationID)), document, 0o644)
}

// buildIdentity reports what the binary itself knows: the module version for a
// released build and the VCS revision Go embeds when built with buildvcs on.
// A source build embeds neither, so the value is null rather than invented.
func buildIdentity() (*string, *string) {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return nil, nil
	}
	var version *string
	if info.Main.Version != "" && info.Main.Version != "(devel)" {
		value := info.Main.Version
		version = &value
	}
	var commit *string
	for _, setting := range info.Settings {
		if setting.Key == "vcs.revision" && setting.Value != "" {
			value := setting.Value
			commit = &value
		}
	}
	return version, commit
}
