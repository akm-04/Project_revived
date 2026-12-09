//go:build postgres

package clientbench_test

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"gxb.local/backend/v2/internal/adapters/postgres/combatstore"
	"gxb.local/backend/v2/internal/adapters/postgres/operatorstore"
	app "gxb.local/backend/v2/internal/application/combat"
	"gxb.local/backend/v2/internal/application/operator"
	d "gxb.local/backend/v2/internal/domain/combat"
	"gxb.local/backend/v2/internal/foundation/clock"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// TestClientBenchDeleteNative drives the new delete command through the real
// operator bus on a fresh database: the audit row is written by the bus, a
// finished run and its evidence folder are removed, a running run is refused,
// and no combat attempt is touched.
func TestClientBenchDeleteNative(t *testing.T) {
	pool, ctx := benchPool(t)
	var attemptsBefore int64
	if err := pool.Raw().QueryRow(ctx, "SELECT count(*) FROM combat_attempts").Scan(&attemptsBefore); err != nil {
		t.Fatal(err)
	}
	const doneID = "aaaabbbbccccddddeeeeffff00001111"
	const runningID = "11112222333344445555666677778888"
	root := t.TempDir()
	runs := app.NewClientBenchRuns(time.Now().UTC())
	runs.History = app.BenchHistoryStore{Root: filepath.Join(root, "bench-runs"), EvidenceRoot: filepath.Join(root, "bench-evidence")}
	runs.Evidence = app.BenchEvidenceStore{Root: filepath.Join(root, "bench-evidence")}
	service := app.ClientBenchService{Runner: tx.Runner{DB: pool}, Store: combatstore.Store{}, Runs: runs, Evidence: runs.Evidence}
	commands := app.ClientBenchCommands{Service: service}
	module := commands.Module()
	registered := false
	for _, spec := range module.Commands {
		if spec.Name == app.CommandClientBenchDelete && spec.Class == operator.ClassLive && module.Role == operator.RoleRoot {
			registered = true
		}
	}
	if !registered {
		t.Fatal("the native module does not register the root delete command")
	}
	bus := operator.Bus{Runner: tx.Runner{DB: pool}, Clock: clock.System{}, Store: operatorstore.Store{}, Handlers: commands.Handlers()}
	now := time.Now().UTC()
	for benchID, state := range map[string]string{doneID: string(d.BenchDone), runningID: string(d.BenchPreparing)} {
		record := app.BenchRunRecord{Summary: app.BenchHistorySummary{BenchID: benchID, State: state, StartedAt: now, FinishedAt: now}}
		if err := runs.History.Write(record); err != nil {
			t.Fatal(err)
		}
		directory := runs.Evidence.Directory(benchID)
		if err := os.MkdirAll(directory, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(directory, "job-0.json"), []byte(`{}`), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	nativeDelete := func(benchID string) operator.Outcome {
		t.Helper()
		raw, err := json.Marshal(map[string]string{"bench_id": benchID})
		if err != nil {
			t.Fatal(err)
		}
		command, err := operator.NewCommand(app.CommandClientBenchDelete, operator.Envelope{
			Principal: "root", Role: operator.RoleRoot, Scope: "global",
			Reason: "native bench delete proof", SemanticKey: benchUUID(t).String(),
		}, raw)
		if err != nil {
			t.Fatal(err)
		}
		outcome, err := bus.Execute(ctx, command)
		if err != nil {
			t.Fatalf("delete %s: %v", benchID, err)
		}
		return outcome
	}
	applied := nativeDelete(doneID)
	if applied.State != operator.StateApplied {
		t.Fatalf("delete outcome %+v", applied)
	}
	if _, err := os.Stat(runs.History.Path(doneID)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("deleted run's history file remains: %v", err)
	}
	if _, err := os.Stat(runs.Evidence.Directory(doneID)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("deleted run's evidence folder remains: %v", err)
	}
	history, err := service.History()
	if err != nil || len(history) != 1 || history[0].BenchID != runningID {
		t.Fatalf("history after delete %+v, err %v", history, err)
	}
	refused := nativeDelete(runningID)
	var failure struct {
		Code string `json:"error_code"`
	}
	if refused.State != operator.StateRefused || json.Unmarshal(refused.Result, &failure) != nil || failure.Code != "CLIENT_BENCH_RUNNING" {
		t.Fatalf("running run refusal %+v", refused)
	}
	if _, err := os.Stat(runs.History.Path(runningID)); err != nil {
		t.Fatalf("refused delete removed the running run: %v", err)
	}
	unknown := nativeDelete("ffffffffffffffffffffffffffffffff")
	if unknown.State != operator.StateRefused {
		t.Fatalf("unknown run outcome %+v", unknown)
	}
	var attemptsAfter int64
	if err = pool.Raw().QueryRow(ctx, "SELECT count(*) FROM combat_attempts").Scan(&attemptsAfter); err != nil {
		t.Fatal(err)
	}
	if attemptsAfter != attemptsBefore {
		t.Fatalf("combat_attempts changed from %d to %d", attemptsBefore, attemptsAfter)
	}
}
