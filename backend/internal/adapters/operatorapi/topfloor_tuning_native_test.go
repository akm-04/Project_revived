//go:build postgres

package operatorapi_test

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"slices"
	"testing"
	"time"

	"gxb.local/backend/v2/internal/adapters/operatorapi"
	pg "gxb.local/backend/v2/internal/adapters/postgres"
	"gxb.local/backend/v2/internal/adapters/postgres/topfloorstore"
	"gxb.local/backend/v2/internal/application/operator"
	"gxb.local/backend/v2/internal/application/topfloortuning"
	"gxb.local/backend/v2/internal/foundation/clock"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

func topfloorTuningPool(t *testing.T) *pg.Pool {
	t.Helper()
	dsn := os.Getenv("GXB_T0109_DSN")
	if dsn == "" {
		t.Skip("GXB_T0109_DSN required (createdb + goose -dir migrations <dsn> up)")
	}
	pool, err := pg.Open(context.Background(), dsn, pg.PoolSettings{MaxConns: 4, MaxConnLifetime: time.Hour, MaxConnIdleTime: time.Minute, HealthCheckPeriod: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

// preserveTaskModeBans restores the hand-set overlay rows after the test, so a
// following native on the shared database sees the rows it started with.
func preserveTaskModeBans(t *testing.T, pool *pg.Pool) {
	t.Helper()
	ctx := context.Background()
	var snapshot string
	if err := pool.Raw().QueryRow(ctx, `SELECT COALESCE(jsonb_agg(to_jsonb(ban)),'[]'::jsonb)::text FROM top_floor_task_bans ban`).Scan(&snapshot); err != nil {
		t.Fatalf("snapshot top_floor_task_bans: %v", err)
	}
	t.Cleanup(func() {
		cleanup := context.Background()
		if _, err := pool.Raw().Exec(cleanup, `DELETE FROM top_floor_task_bans`); err != nil {
			t.Errorf("clear top_floor_task_bans: %v", err)
			return
		}
		if _, err := pool.Raw().Exec(cleanup, `INSERT INTO top_floor_task_bans SELECT * FROM jsonb_populate_recordset(NULL::top_floor_task_bans, $1::jsonb)`, snapshot); err != nil {
			t.Errorf("restore top_floor_task_bans: %v", err)
		}
	})
}

func topfloorSeededDocument(t *testing.T, pool *pg.Pool) topfloortuning.TuningDocument {
	t.Helper()
	var raw string
	if err := pool.Raw().QueryRow(context.Background(), `SELECT payload::text FROM operator_tuning_history WHERE overlay='topfloor' AND revision=1`).Scan(&raw); err != nil {
		t.Fatalf("seeded Top Floor revision 1: %v", err)
	}
	var document topfloortuning.TuningDocument
	if err := json.Unmarshal([]byte(raw), &document); err != nil {
		t.Fatalf("seeded Top Floor revision 1 payload: %v", err)
	}
	return document
}

func topfloorTuningHandler(t *testing.T, pool *pg.Pool) operatorapi.Handler {
	t.Helper()
	commands := topfloortuning.TuningCommands{Store: topfloorstore.Store{}}
	reads := topfloortuning.TuningReadService{Runner: tx.Runner{DB: pool}, Operations: operation.Factory{Clock: clock.System{}}, Store: topfloorstore.Store{}}
	return overlayTuningHandler(t, pool, commands.Module(), commands.Handlers(), map[string]operator.ReadHandler{
		topfloortuning.ReadTuningGet:       operatorapi.TopFloorTuningCurrent(reads),
		topfloortuning.ReadTuningStatus:    operatorapi.TopFloorTuningCurrent(reads),
		topfloortuning.ReadTuningRevisions: operatorapi.TopFloorTuningRevisions(reads),
	})
}

func topfloorHistoryCount(t *testing.T, pool *pg.Pool) int64 {
	t.Helper()
	var count int64
	if err := pool.Raw().QueryRow(context.Background(), `SELECT count(*) FROM operator_tuning_history WHERE overlay='topfloor'`).Scan(&count); err != nil {
		t.Fatalf("Top Floor history count: %v", err)
	}
	return count
}

func topfloorBanRows(t *testing.T, pool *pg.Pool) int64 {
	t.Helper()
	var count int64
	if err := pool.Raw().QueryRow(context.Background(), `SELECT count(*) FROM top_floor_task_bans`).Scan(&count); err != nil {
		t.Fatalf("top_floor_task_bans count: %v", err)
	}
	return count
}

func TestTopFloorTuningNativeSetRestoreReset(t *testing.T) {
	pool := topfloorTuningPool(t)
	preserveTaskModeBans(t, pool)
	handler := topfloorTuningHandler(t, pool)
	store := topfloorstore.Store{}
	seeded := topfloorSeededDocument(t, pool)

	recorder := nativeGet(t, handler, "/operator/v1/reads/"+topfloortuning.ReadTuningGet)
	if recorder.Code != http.StatusOK {
		t.Fatalf("Top Floor get: %d %s", recorder.Code, recorder.Body)
	}
	var status topfloortuning.TuningResult
	if err := json.Unmarshal(recorder.Body.Bytes(), &status); err != nil {
		t.Fatal(err)
	}
	if status.Revision != 1 {
		t.Fatalf("fresh Top Floor revision = %d, want the seeded revision 1", status.Revision)
	}
	if rawStatus, rawSeed := mustMarshal(t, status.Document), mustMarshal(t, seeded); rawStatus != rawSeed {
		t.Fatalf("Top Floor get document = %s, seeded = %s", rawStatus, rawSeed)
	}
	before := topfloorHistoryCount(t, pool)

	firstRevision := status.Revision
	firstKey := newKey(t)
	document := map[string]any{"version": 1, "bans": []any{
		map[string]any{"mode_id": 2, "rotation_number": 1, "banned_table_ids": []any{int64(30002), int64(10005)}},
		map[string]any{"mode_id": 1, "rotation_number": 1, "banned_table_ids": []any{int64(20002), int64(20001)}},
	}}
	response := nativePost(t, handler, topfloortuning.CommandTuningSet, nativeBody(t, nativeEnvelope{Principal: "root", Role: "root", Scope: "global", Reason: "native set", SemanticKey: firstKey, ExpectedRevision: &firstRevision}, document))
	if response.Code != http.StatusOK {
		t.Fatalf("Top Floor set: %d %s", response.Code, response.Body)
	}
	modeOne, err := store.TaskModeBanTablesTx(context.Background(), pool, 1, 1)
	if err != nil || !slices.Equal(modeOne, []int64{20001, 20002}) {
		t.Fatalf("mode 1 rotation 1 bans = %v err=%v", modeOne, err)
	}
	modeTwo, err := store.TaskModeBanTablesTx(context.Background(), pool, 2, 1)
	if err != nil || !slices.Equal(modeTwo, []int64{10005, 30002}) {
		t.Fatalf("mode 2 rotation 1 bans = %v err=%v", modeTwo, err)
	}
	other, err := store.TaskModeBanTablesTx(context.Background(), pool, 1, 2)
	if err != nil || len(other) != 0 {
		t.Fatalf("mode 1 rotation 2 bans = %v err=%v, want none", other, err)
	}
	if got := topfloorHistoryCount(t, pool); got != before+1 {
		t.Fatalf("Top Floor history count = %d, want %d", got, before+1)
	}

	staleRevision := firstRevision
	stale := nativePost(t, handler, topfloortuning.CommandTuningSet, nativeBody(t, nativeEnvelope{Principal: "root", Role: "root", Scope: "global", Reason: "native stale", SemanticKey: newKey(t), ExpectedRevision: &staleRevision}, document))
	if stale.Code != http.StatusConflict {
		t.Fatalf("stale Top Floor set = %d %s, want 409", stale.Code, stale.Body)
	}
	if got := topfloorHistoryCount(t, pool); got != before+1 {
		t.Fatalf("a stale set appended a revision: count = %d, want %d", got, before+1)
	}

	restoreRevision := firstRevision + 1
	restoreKey := newKey(t)
	restore := nativePost(t, handler, topfloortuning.CommandTuningRestore, nativeBody(t, nativeEnvelope{Principal: "root", Role: "root", Scope: "global", Reason: "native restore", SemanticKey: restoreKey, ExpectedRevision: &restoreRevision}, map[string]any{"revision": 1}))
	if restore.Code != http.StatusOK {
		t.Fatalf("Top Floor restore: %d %s", restore.Code, restore.Body)
	}
	seededRows := int64(0)
	for _, ban := range seeded.Bans {
		seededRows += int64(len(ban.BannedTableIDs))
		stored, err := store.TaskModeBanTablesTx(context.Background(), pool, ban.ModeID, ban.RotationNumber)
		if err != nil || !slices.Equal(stored, ban.BannedTableIDs) {
			t.Fatalf("restored mode %d rotation %d bans = %v want %v err=%v", ban.ModeID, ban.RotationNumber, stored, ban.BannedTableIDs, err)
		}
	}
	if got := topfloorBanRows(t, pool); got != seededRows {
		t.Fatalf("restored rows = %d, seeded revision 1 holds %d", got, seededRows)
	}

	resetRevision := firstRevision + 2
	resetKey := newKey(t)
	reset := nativePost(t, handler, topfloortuning.CommandTuningReset, nativeBody(t, nativeEnvelope{Principal: "root", Role: "root", Scope: "global", Reason: "native reset", SemanticKey: resetKey, ExpectedRevision: &resetRevision}, map[string]any{}))
	if reset.Code != http.StatusOK {
		t.Fatalf("Top Floor reset: %d %s", reset.Code, reset.Body)
	}
	if got := topfloorBanRows(t, pool); got != 0 {
		t.Fatalf("reset left %d ban rows", got)
	}
	recorder = nativeGet(t, handler, "/operator/v1/reads/"+topfloortuning.ReadTuningGet)
	if recorder.Code != http.StatusOK {
		t.Fatalf("Top Floor get after reset: %d %s", recorder.Code, recorder.Body)
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &status); err != nil {
		t.Fatal(err)
	}
	if status.Revision != firstRevision+3 || len(status.Document.Bans) != 0 {
		t.Fatalf("reset document = %+v", status)
	}
	if got := topfloorHistoryCount(t, pool); got != before+3 {
		t.Fatalf("Top Floor history count = %d, want %d", got, before+3)
	}

	for name, key := range map[string]string{"set": firstKey, "restore": restoreKey, "reset": resetKey} {
		var count int64
		var state string
		if err := pool.Raw().QueryRow(context.Background(), `SELECT count(*), COALESCE(min(state),'') FROM operator_commands WHERE semantic_key=$1`, key).Scan(&count, &state); err != nil {
			t.Fatalf("%s audit row: %v", name, err)
		}
		if count != 1 || state != operator.StateApplied {
			t.Fatalf("%s audit rows = %d state = %q", name, count, state)
		}
	}
}

func mustMarshal(t *testing.T, value any) string {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}
