//go:build postgres

package operatorapi_test

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"strconv"
	"testing"
	"time"

	"gxb.local/backend/v2/internal/adapters/operatorapi"
	pg "gxb.local/backend/v2/internal/adapters/postgres"
	"gxb.local/backend/v2/internal/adapters/postgres/i4store"
	"gxb.local/backend/v2/internal/adapters/postgres/operatorstore"
	"gxb.local/backend/v2/internal/adapters/postgres/worldbossstore"
	"gxb.local/backend/v2/internal/application/operator"
	appworldboss "gxb.local/backend/v2/internal/application/worldboss"
	d "gxb.local/backend/v2/internal/domain/worldboss"
	"gxb.local/backend/v2/internal/foundation/clock"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

func worldBossCyclePool(t *testing.T) *pg.Pool {
	t.Helper()
	dsn := os.Getenv("GXB_T0006_DSN")
	if dsn == "" {
		t.Skip("GXB_T0006_DSN required (createdb + goose -dir migrations <dsn> up)")
	}
	pool, err := pg.Open(context.Background(), dsn, pg.PoolSettings{MaxConns: 4, MaxConnLifetime: time.Hour, MaxConnIdleTime: time.Minute, HealthCheckPeriod: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

func worldBossCycleHandler(t *testing.T, pool *pg.Pool) operatorapi.Handler {
	t.Helper()
	mode := appworldboss.Mode{Store: worldbossstore.Store{}}
	reads := appworldboss.CycleReadService{Runner: tx.Runner{DB: pool}, Operations: operation.Factory{Clock: clock.System{}}, Store: worldbossstore.Store{}}
	module, err := operator.WorldBossModule().BindCommands(map[string]operator.Handler{
		operator.CommandWorldBossSetCycle:     operator.WorldBossSetCycleHandler(mode, i4store.ServerDirectoryReader{}, worldbossstore.Store{}),
		operator.CommandWorldBossCycleRestore: operator.WorldBossCycleRestoreHandler(mode, i4store.ServerDirectoryReader{}, worldbossstore.Store{}),
	})
	if err != nil {
		t.Fatal(err)
	}
	module, err = module.BindReads(map[string]operator.ReadHandler{
		operator.ReadWorldBossCycleHistory: operatorapi.WorldBossCycleHistory(reads),
	})
	if err != nil {
		t.Fatal(err)
	}
	registry, err := operator.NewRegistry(module)
	if err != nil {
		t.Fatal(err)
	}
	bus := operator.Bus{Runner: tx.Runner{DB: pool}, Clock: clock.System{}, Store: operatorstore.Store{}, Handlers: registry.Handlers()}
	return operatorapi.Handler{Bus: bus, Token: "secret", Reads: registry.Reads(), Modules: registry.Modules()}
}

func worldBossCycleHistory(t *testing.T, handler operatorapi.Handler, limit int) appworldboss.CycleHistoryResult {
	t.Helper()
	recorder := nativeGet(t, handler, "/operator/v1/reads/"+operator.ReadWorldBossCycleHistory+"?limit="+strconv.Itoa(limit))
	if recorder.Code != http.StatusOK {
		t.Fatalf("history read: %d %s", recorder.Code, recorder.Body)
	}
	var result appworldboss.CycleHistoryResult
	if err := json.Unmarshal(recorder.Body.Bytes(), &result); err != nil {
		t.Fatalf("history body=%s: %v", recorder.Body, err)
	}
	return result
}

// TestWorldBossCycleHistoryAndRestoreNative drives worldboss.set_cycle, the
// history read and worldboss.cycle.restore through the production bus.
func TestWorldBossCycleHistoryAndRestoreNative(t *testing.T) {
	pool := worldBossCyclePool(t)
	handler := worldBossCycleHandler(t, pool)
	ctx := context.Background()

	before := worldBossCycleHistory(t, handler, 5)
	if len(before.Revisions) == 0 || before.Revisions[0].Revision < 1 {
		t.Fatalf("factory revision missing: %+v", before.Revisions)
	}
	head := before.Revisions[0].Revision

	fixed := map[string]any{"server": 1, "mode": d.FixedCycleMode, "boss_ids": []int64{10013, 10014}}
	set := nativePost(t, handler, operator.CommandWorldBossSetCycle, nativeBody(t, nativeEnvelope{Principal: "root", Role: "root", Scope: "server:1", Reason: "native cycle set", SemanticKey: newKey(t)}, fixed))
	if set.Code != http.StatusOK {
		t.Fatalf("set: %d %s", set.Code, set.Body)
	}
	var setReply struct {
		State  string                      `json:"state"`
		Result operator.WorldBossCyclePage `json:"result"`
	}
	if err := json.Unmarshal(set.Body.Bytes(), &setReply); err != nil {
		t.Fatal(err)
	}
	if setReply.State != operator.StateApplied || setReply.Result.Revision != head+1 || len(setReply.Result.Servers) != 1 {
		t.Fatalf("set reply=%s", set.Body)
	}
	occurrence, found, err := worldbossstore.Store{}.ReadOccurrenceTx(ctx, pool, 1)
	if err != nil || !found || occurrence.CycleMode != d.FixedCycleMode || occurrence.CurrentBoss != 10013 || len(occurrence.CycleBossIDs) != 2 {
		t.Fatalf("occurrence after set: %+v found=%v err=%v", occurrence, found, err)
	}

	history := worldBossCycleHistory(t, handler, 2)
	if len(history.Revisions) < 2 || history.Revisions[0].Revision != head+1 || history.Revisions[0].Document.Mode != d.FixedCycleMode || history.Revisions[0].Command != operator.CommandWorldBossSetCycle {
		t.Fatalf("history after set: %+v", history.Revisions)
	}
	if history.Revisions[0].Digest == "" || history.Revisions[1].Revision != head {
		t.Fatalf("history order or digest: %+v", history.Revisions)
	}

	expected := head + 1
	restore := nativePost(t, handler, operator.CommandWorldBossCycleRestore, nativeBody(t, nativeEnvelope{Principal: "root", Role: "root", Scope: "server:1", Reason: "native cycle restore", SemanticKey: newKey(t), ExpectedRevision: &expected}, map[string]int64{"revision": 1}))
	if restore.Code != http.StatusOK {
		t.Fatalf("restore: %d %s", restore.Code, restore.Body)
	}
	var restoreReply struct {
		State  string                             `json:"state"`
		Result operator.WorldBossCycleRestorePage `json:"result"`
	}
	if err := json.Unmarshal(restore.Body.Bytes(), &restoreReply); err != nil {
		t.Fatal(err)
	}
	if restoreReply.State != operator.StateApplied || restoreReply.Result.Revision != head+2 || restoreReply.Result.RestoredFrom != 1 {
		t.Fatalf("restore reply=%s", restore.Body)
	}
	occurrence, found, err = worldbossstore.Store{}.ReadOccurrenceTx(ctx, pool, 1)
	if err != nil || !found || occurrence.CycleMode != "" || occurrence.CurrentBoss != d.FirstBossID || len(occurrence.CycleBossIDs) != 0 {
		t.Fatalf("occurrence after restore: %+v found=%v err=%v", occurrence, found, err)
	}
	restored := worldBossCycleHistory(t, handler, 1)
	if len(restored.Revisions) != 1 || restored.Revisions[0].Revision != head+2 || restored.Revisions[0].RestoredFrom != 1 || restored.Revisions[0].Document.Mode != d.CycleDefault {
		t.Fatalf("history after restore: %+v", restored.Revisions)
	}

	expected = head + 2
	unknown := nativePost(t, handler, operator.CommandWorldBossCycleRestore, nativeBody(t, nativeEnvelope{Principal: "root", Role: "root", Scope: "server:1", Reason: "native unknown", SemanticKey: newKey(t), ExpectedRevision: &expected}, map[string]int64{"revision": 999999}))
	if unknown.Code != http.StatusConflict || routeCode(t, unknown.Body.Bytes()) != operator.CodeWorldBossCycleRevisionUnknown {
		t.Fatalf("unknown revision: %d %s", unknown.Code, unknown.Body)
	}
	stale := nativePost(t, handler, operator.CommandWorldBossCycleRestore, nativeBody(t, nativeEnvelope{Principal: "root", Role: "root", Scope: "server:1", Reason: "native stale", SemanticKey: newKey(t), ExpectedRevision: &head}, map[string]int64{"revision": 1}))
	if stale.Code != http.StatusConflict || routeCode(t, stale.Body.Bytes()) != operator.CodeRevisionStale {
		t.Fatalf("stale restore: %d %s", stale.Code, stale.Body)
	}
	missing := nativePost(t, handler, operator.CommandWorldBossCycleRestore, nativeBody(t, nativeEnvelope{Principal: "root", Role: "root", Scope: "server:1", Reason: "native missing", SemanticKey: newKey(t)}, map[string]int64{"revision": 1}))
	if missing.Code != http.StatusConflict || routeCode(t, missing.Body.Bytes()) != operator.CodeWorldBossCycleRevisionRequired {
		t.Fatalf("missing expected revision: %d %s", missing.Code, missing.Body)
	}
}
