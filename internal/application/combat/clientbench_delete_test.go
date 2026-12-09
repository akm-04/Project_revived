package combat

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	d "gxb.local/backend/v2/internal/domain/combat"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/tx"

	"gxb.local/backend/v2/internal/application/operator"
)

const (
	benchDeleteTarget = "11111111111111111111111111111111"
	benchDeleteOther  = "22222222222222222222222222222222"
)

// benchDeleteFixture stores two runs, one evidence folder each and one
// process-local delivery row each, so a delete can be checked for scope.
func benchDeleteFixture(t *testing.T, targetState string) (ClientBenchCommands, *ClientBenchRuns, string, string) {
	t.Helper()
	root := t.TempDir()
	runs := NewClientBenchRuns(time.Now().UTC())
	runs.History = BenchHistoryStore{Root: filepath.Join(root, "bench-runs"), EvidenceRoot: filepath.Join(root, "bench-evidence")}
	runs.Evidence = BenchEvidenceStore{Root: filepath.Join(root, "bench-evidence")}
	now := time.Now().UTC()
	for benchID, state := range map[string]string{benchDeleteTarget: targetState, benchDeleteOther: string(d.BenchDone)} {
		record := BenchRunRecord{Summary: BenchHistorySummary{BenchID: benchID, State: state, StartedAt: now, FinishedAt: now}}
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
	targetAttempt, otherAttempt := ids.UUID{1}, ids.UUID{2}
	runs.delivery[targetAttempt] = BenchDeliveryBinding{runID: benchDeleteTarget, index: 0}
	runs.delivery[otherAttempt] = BenchDeliveryBinding{runID: benchDeleteOther, index: 0}
	runs.Create(&BenchRun{ID: benchDeleteTarget, State: d.BenchRunState(targetState), Delivery: &BenchDeliveryState{Jobs: []BenchDeliveryJob{{AttemptID: targetAttempt}}}})
	runs.Create(&BenchRun{ID: benchDeleteOther, State: d.BenchDone, Delivery: &BenchDeliveryState{Jobs: []BenchDeliveryJob{{AttemptID: otherAttempt}}}})
	return ClientBenchCommands{Service: ClientBenchService{Runs: runs}}, runs, benchDeleteTarget, benchDeleteOther
}

func benchDeleteCommand(t *testing.T, benchID string) operator.Command {
	t.Helper()
	payload, err := json.Marshal(map[string]string{"bench_id": benchID})
	if err != nil {
		t.Fatal(err)
	}
	return operator.Command{ModuleCommand: CommandClientBenchDelete, Payload: payload}
}

// TestClientBenchDeleteCommandRemovesOnlyItsRun proves the new operator command
// is registered, audited at the bus and deletes one run's history, evidence and
// delivery row without touching another run.
func TestClientBenchDeleteCommandRemovesOnlyItsRun(t *testing.T) {
	commands, runs, target, other := benchDeleteFixture(t, string(d.BenchDone))
	module := commands.Module()
	found := false
	for _, spec := range module.Commands {
		if spec.Name == CommandClientBenchDelete && spec.Class == operator.ClassLive && module.Role == operator.RoleRoot {
			found = true
		}
	}
	if !found {
		t.Fatal("the delete command is not registered as a root live command")
	}
	handlers := commands.Handlers()
	if handlers[CommandClientBenchDelete] == nil {
		t.Fatal("the delete command has no handler")
	}
	result, err := handlers[CommandClientBenchDelete](context.Background(), tx.Scope{}, benchDeleteCommand(t, target))
	if err != nil {
		t.Fatalf("delete: %v", err)
	}
	deleted, ok := result.(map[string]any)
	if !ok || deleted["deleted"] != true || deleted["bench_id"] != target {
		t.Fatalf("delete result %#v", result)
	}
	if _, err = os.Stat(runs.History.Path(target)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("deleted run's history file is still present: %v", err)
	}
	if _, err = os.Stat(runs.Evidence.Directory(target)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("deleted run's evidence folder is still present: %v", err)
	}
	if _, found = runs.Get(target); found {
		t.Fatal("deleted run is still in the process store")
	}
	if len(runs.delivery) != 1 {
		t.Fatalf("delivery bindings left %d rows, want the other run only", len(runs.delivery))
	}
	if _, err = os.Stat(runs.History.Path(other)); err != nil {
		t.Fatalf("the other run's history file was removed: %v", err)
	}
	if _, err = os.Stat(runs.Evidence.Directory(other)); err != nil {
		t.Fatalf("the other run's evidence folder was removed: %v", err)
	}
	if _, found = runs.Get(other); !found {
		t.Fatal("the other run was removed from the process store")
	}
	summaries, err := runs.History.List()
	if err != nil || len(summaries) != 1 || summaries[0].BenchID != other {
		t.Fatalf("history after delete %+v, %v", summaries, err)
	}
}

func benchDeleteRefusalCode(t *testing.T, err error) string {
	t.Helper()
	var refusal *operator.Refusal
	if !errors.As(err, &refusal) {
		t.Fatalf("error %v is not an operator refusal", err)
	}
	return refusal.Code
}

// TestClientBenchDeleteCommandRefusesUnknownAndRunning proves an unknown id and
// a run that is still preparing are refused without removing any row.
func TestClientBenchDeleteCommandRefusesUnknownAndRunning(t *testing.T) {
	commands, runs, _, other := benchDeleteFixture(t, string(d.BenchPreparing))
	for _, testCase := range []struct {
		benchID  string
		wantCode string
	}{
		{"33333333333333333333333333333333", CodeBenchUnknown},
		{benchDeleteTarget, CodeBenchRunning},
	} {
		_, err := commands.deleteHandler(context.Background(), tx.Scope{}, benchDeleteCommand(t, testCase.benchID))
		if code := benchDeleteRefusalCode(t, err); code != testCase.wantCode {
			t.Fatalf("delete %s = %s, want %s", testCase.benchID, code, testCase.wantCode)
		}
	}
	summaries, err := runs.History.List()
	if err != nil || len(summaries) != 2 {
		t.Fatalf("a refusal removed history rows: %+v, %v", summaries, err)
	}
	if _, found := runs.Get(benchDeleteTarget); !found {
		t.Fatal("a refused delete removed the running run")
	}
	if _, err = os.Stat(runs.History.Path(other)); err != nil {
		t.Fatalf("the other run's history file was removed: %v", err)
	}
}

// TestClientBenchDeleteCommandFinishedStates pins which runs are finished:
// TIMED_OUT and FAILED always; READY only once this process no longer holds the
// run (a READY run recorded before DONE existed), never a live READY run.
func TestClientBenchDeleteCommandFinishedStates(t *testing.T) {
	for _, state := range []d.BenchRunState{d.BenchTimedOut, d.BenchFailed} {
		commands, _, target, _ := benchDeleteFixture(t, string(state))
		if _, err := commands.deleteHandler(context.Background(), tx.Scope{}, benchDeleteCommand(t, target)); err != nil {
			t.Fatalf("delete %s: %v", state, err)
		}
	}
	commands, runs, target, _ := benchDeleteFixture(t, string(d.BenchReady))
	_, err := commands.deleteHandler(context.Background(), tx.Scope{}, benchDeleteCommand(t, target))
	if code := benchDeleteRefusalCode(t, err); code != CodeBenchRunning {
		t.Fatalf("delete live READY = %s, want %s", code, CodeBenchRunning)
	}
	if _, err = os.Stat(runs.History.Path(target)); err != nil {
		t.Fatalf("a refused delete removed the live READY run: %v", err)
	}
	runs.Delete(target)
	if _, err = commands.deleteHandler(context.Background(), tx.Scope{}, benchDeleteCommand(t, target)); err != nil {
		t.Fatalf("delete READY from an earlier process: %v", err)
	}
}
