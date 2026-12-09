//go:build postgres

package eventstore_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"testing"
	"time"

	pg "gxb.local/backend/v2/internal/adapters/postgres"
	"gxb.local/backend/v2/internal/adapters/postgres/eventstore"
	"gxb.local/backend/v2/internal/adapters/postgres/operatorstore"
	appevents "gxb.local/backend/v2/internal/application/events"
	"gxb.local/backend/v2/internal/application/events/runbuilder"
	appeventsskinconsume "gxb.local/backend/v2/internal/application/events/skinconsume"
	"gxb.local/backend/v2/internal/application/operator"
	domainevents "gxb.local/backend/v2/internal/domain/events"
	"gxb.local/backend/v2/internal/domain/events/skinrun"
	otadomain "gxb.local/backend/v2/internal/domain/otarelease"
	"gxb.local/backend/v2/internal/foundation/clock"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/policy"
	"gxb.local/backend/v2/internal/foundation/tx"
)

func runNativeTx(t *testing.T, pool tx.Beginner, body func(context.Context, tx.Tx) error) {
	t.Helper()
	op, err := (operation.Factory{Clock: clock.System{}}).New(policy.Set{})
	if err != nil {
		t.Fatal(err)
	}
	profile := tx.Profile{Name: "skin-run-native", AcquireTimeout: time.Second, LockTimeout: 5 * time.Second, StatementTimeout: 20 * time.Second, TransactionTimeout: 60 * time.Second, CleanupTimeout: time.Second, ReconcileTimeout: 5 * time.Second, OperationTimeout: 120 * time.Second}
	_, err = (tx.Runner{DB: pool}).Run(context.Background(), op, profile, tx.Options{Isolation: tx.Serializable}, tx.RetryPolicy{MaxAttempts: 1}, nil, func(ctx context.Context, scope tx.Scope) error {
		return body(ctx, scope.Tx)
	})
	if err != nil {
		t.Fatal(err)
	}
}

func loadNativeRun(t *testing.T) (skinrun.Definition, []byte) {
	t.Helper()
	raw, err := os.ReadFile("../../../domain/events/skinrun/testdata/snow_elf_run.json")
	if err != nil {
		t.Fatalf("fixture: %v", err)
	}
	definition, err := skinrun.ParseDefinition(raw)
	if err != nil {
		t.Fatal(err)
	}
	if err := skinrun.Validate(definition); err != nil {
		t.Fatalf("fixture validation: %v", err)
	}
	return definition, raw
}

func TestSkinRunStoreRoundTripsAndRefusesEdit(t *testing.T) {
	pool := e1Pool(t)
	definition, _ := loadNativeRun(t)
	canonical, err := skinrun.DefinitionBytes(definition)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(canonical)
	digest := hex.EncodeToString(sum[:])
	now := time.Now().UTC().Truncate(time.Microsecond)
	stored := skinrun.Stored{
		Template: definition.Template, ActivityID: definition.ActivityID, Name: definition.Name,
		Definition: definition, DefinitionBytes: canonical, SHA256: digest, CreatedAt: now, StagedBy: "native",
	}
	var runID int64
	runNativeTx(t, pool, func(ctx context.Context, transaction tx.Tx) error {
		id, err := eventstore.Store{}.InsertSkinRunTx(ctx, transaction, stored)
		if err != nil {
			return err
		}
		runID = id
		return nil
	})
	if runID <= 0 {
		t.Fatalf("run id = %d", runID)
	}
	loaded, err := eventstore.Store{}.SkinRunTx(context.Background(), pool, runID)
	if err != nil || loaded == nil {
		t.Fatalf("read run: %+v, %v", loaded, err)
	}
	if loaded.SHA256 != digest || loaded.Name != definition.Name || string(loaded.DefinitionBytes) != string(canonical) {
		t.Fatalf("loaded run = %+v", loaded)
	}
	runs, err := eventstore.Store{}.ListSkinRunsTx(context.Background(), pool, 10, 0)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, run := range runs {
		if run.RunID == runID {
			found = true
		}
	}
	if !found {
		t.Fatalf("list lacks run %d", runID)
	}
	if _, err := pool.Raw().Exec(context.Background(), "UPDATE event_skin_runs SET name='changed' WHERE run_id=$1", runID); err == nil {
		t.Fatal("an immutable run row was updated")
	}
	broken := stored
	broken.SHA256 = hex.EncodeToString(make([]byte, 32))
	if _, err := (eventstore.Store{}).InsertSkinRunTx(context.Background(), nil, broken); err == nil {
		t.Fatal("a nil transaction was accepted")
	}
}

type nativeRunCoverage struct{ status string }

func (coverage nativeRunCoverage) CoversRun(context.Context, otadomain.RunStamp) (otadomain.RunCoversResult, error) {
	return otadomain.RunCoversResult{Status: coverage.status}, nil
}

func nativeSkinconsumeCommands(t *testing.T, runCoverage appevents.RunCoverage) appevents.Commands {
	t.Helper()
	hooks, err := appevents.NewHookRegistry()
	if err != nil {
		t.Fatal(err)
	}
	modules, err := appevents.NewModules(append(appevents.CoreModules(), appeventsskinconsume.Module(appeventsskinconsume.Child{}))...)
	if err != nil {
		t.Fatal(err)
	}
	return appevents.Commands{
		Store: eventstore.Store{}, Coverage: fakeCoverage{}, Gifts: fakeGifts{}, Catalogue: fakeCatalogue{},
		Hooks: hooks, Modules: modules, DisplayUnsafe: e1DisplayUnsafe(t), Audit: operatorstore.Store{},
		Runs: runbuilder.Service{Store: eventstore.Store{}}, RunCoverage: runCoverage,
	}
}

func nativeBus(t *testing.T, pool tx.Beginner, commands appevents.Commands) operator.Bus {
	t.Helper()
	return operator.Bus{Runner: tx.Runner{DB: pool}, Clock: clock.System{}, Store: operatorstore.Store{}, Handlers: commands.Handlers()}
}

func clearNative1149(t *testing.T, pool *pg.Pool) {
	t.Helper()
	if _, err := pool.Raw().Exec(context.Background(), "DELETE FROM event_occurrences WHERE activity_id=1149"); err != nil {
		t.Fatalf("clear 1149 occurrences: %v", err)
	}
}

func deployNative1149(t *testing.T, pool tx.Beginner) {
	t.Helper()
	shipped, err := os.ReadFile("../../../content/events/definitions/1149.json")
	if err != nil {
		t.Fatalf("1149 definition: %v", err)
	}
	bus := nativeBus(t, pool, nativeSkinconsumeCommands(t, nil))
	outcome := e1Execute(t, bus, e1Command(t, "events.definition.deploy", nil, "global", json.RawMessage(shipped)))
	if outcome.State != operator.StateApplied {
		t.Fatalf("deploy 1149: %s %s", outcome.State, outcome.Result)
	}
}

func insertNativeRun(t *testing.T, pool tx.Beginner) int64 {
	t.Helper()
	definition, _ := loadNativeRun(t)
	canonical, err := skinrun.DefinitionBytes(definition)
	if err != nil {
		t.Fatal(err)
	}
	stored := skinrun.Stored{
		Template: definition.Template, ActivityID: definition.ActivityID, Name: definition.Name,
		Definition: definition, DefinitionBytes: canonical, CreatedAt: time.Now().UTC().Truncate(time.Microsecond), StagedBy: "native",
	}
	var runID int64
	runNativeTx(t, pool, func(ctx context.Context, transaction tx.Tx) error {
		id, err := eventstore.Store{}.InsertSkinRunTx(ctx, transaction, stored)
		runID = id
		return err
	})
	if runID <= 0 {
		t.Fatalf("run id = %d", runID)
	}
	return runID
}

func TestActiveRunPinsReadsTheOccurrencePin(t *testing.T) {
	pool := e1Pool(t)
	deployNative1149(t, pool)
	clearNative1149(t, pool)
	definition, _ := loadNativeRun(t)
	canonical, err := skinrun.DefinitionBytes(definition)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Microsecond)
	stored := skinrun.Stored{
		Template: definition.Template, ActivityID: definition.ActivityID, Name: definition.Name,
		Definition: definition, DefinitionBytes: canonical, CreatedAt: now, StagedBy: "native",
	}
	var runID int64
	runNativeTx(t, pool, func(ctx context.Context, transaction tx.Tx) error {
		id, err := eventstore.Store{}.InsertSkinRunTx(ctx, transaction, stored)
		if err != nil {
			return fmt.Errorf("insert run: %w", err)
		}
		runID = id
		loaded, err := eventstore.Store{}.SkinRunTx(ctx, transaction, runID)
		if err != nil || loaded == nil {
			return fmt.Errorf("read run: %w", err)
		}
		runID64, digest := runID, loaded.SHA256
		_, err = eventstore.Store{}.InsertOccurrenceTx(ctx, transaction, domainevents.Occurrence{
			LogicalServerID: 1, ActivityID: 1149, DefinitionRevision: 1, StartsAt: now.Add(-time.Hour),
			EndsAt: timePtr(now.Add(time.Hour)), ClaimUntil: timePtr(now.Add(2 * time.Hour)), Source: "OPERATOR", Revision: 1,
			CreatedAt: now, RunID: &runID64, RunSHA256: &digest,
		}, "", now)
		if err != nil {
			return fmt.Errorf("insert occurrence: %w", err)
		}
		return nil
	})
	pins, err := eventstore.Store{}.ActiveRunPinsTx(context.Background(), pool, 1149, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(pins) != 1 {
		t.Fatalf("pins = %+v", pins)
	}
	pinnedRun, pinnedSHA, pinned := pins[0].RunPin()
	if !pinned || pinnedRun != runID || len(pinnedSHA) != 64 {
		t.Fatalf("pin = %d %q %v", pinnedRun, pinnedSHA, pinned)
	}
}

func TestScheduleWithRunPinPersistsAndRefusesCoverageGap(t *testing.T) {
	pool := e1Pool(t)
	deployNative1149(t, pool)
	clearNative1149(t, pool)
	runID := insertNativeRun(t, pool)
	start := time.Now().UTC().Truncate(time.Second).Add(48 * time.Hour)
	payload := map[string]any{
		"activity_id": 1149, "logical_server_ids": []int64{1},
		"start": start.Format(time.RFC3339), "duration": "3d", "run_id": runID,
	}
	missing := nativeBus(t, pool, nativeSkinconsumeCommands(t, nativeRunCoverage{status: otadomain.CoversMissing}))
	refused := e1Execute(t, missing, e1Command(t, "events.schedule", nil, "global", payload))
	if refused.State != operator.StateRefused || e1Code(t, refused) != appevents.CodeClientContentMissed {
		t.Fatalf("a run without both active releases must refuse: %s %s", refused.State, refused.Result)
	}
	covered := nativeBus(t, pool, nativeSkinconsumeCommands(t, nativeRunCoverage{status: otadomain.CoversCovered}))
	applied := e1Execute(t, covered, e1Command(t, "events.schedule", nil, "global", payload))
	if applied.State != operator.StateApplied {
		t.Fatalf("schedule with a carried run: %s %s", applied.State, applied.Result)
	}
	pins, err := eventstore.Store{}.ActiveRunPinsTx(context.Background(), pool, 1149, start.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if len(pins) != 1 {
		t.Fatalf("pins = %+v", pins)
	}
	pinnedRun, pinnedSHA, pinned := pins[0].RunPin()
	if !pinned || pinnedRun != runID || len(pinnedSHA) != 64 {
		t.Fatalf("pin = %d %q %v", pinnedRun, pinnedSHA, pinned)
	}
}

func timePtr(value time.Time) *time.Time {
	return &value
}
