//go:build postgres

package operatorapi_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"gxb.local/backend/v2/internal/adapters/operatorapi"
	pg "gxb.local/backend/v2/internal/adapters/postgres"
	"gxb.local/backend/v2/internal/adapters/postgres/combatstore"
	"gxb.local/backend/v2/internal/adapters/postgres/operatorstore"
	appcombat "gxb.local/backend/v2/internal/application/combat"
	"gxb.local/backend/v2/internal/application/operator"
	d "gxb.local/backend/v2/internal/domain/combat"
	"gxb.local/backend/v2/internal/foundation/clock"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

func routePool(t *testing.T) *pg.Pool {
	t.Helper()
	dsn := os.Getenv("GXB_T0060_DSN")
	if dsn == "" {
		t.Skip("GXB_T0060_DSN required (ops/testing/fresh_db.sh t0060_route)")
	}
	pool, err := pg.Open(context.Background(), dsn, pg.PoolSettings{MaxConns: 4, MaxConnLifetime: time.Hour, MaxConnIdleTime: time.Minute, HealthCheckPeriod: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

func routeHandler(t *testing.T, pool *pg.Pool, samples *appcombat.RouteSamples) operatorapi.Handler {
	t.Helper()
	commands := appcombat.RouteCommands{Store: combatstore.Store{}}
	module, err := commands.Module().BindCommands(commands.Handlers())
	if err != nil {
		t.Fatal(err)
	}
	module, err = module.BindReads(map[string]operator.ReadHandler{
		appcombat.ReadRouteStatus: operatorapi.CombatRouteStatus(appcombat.RouteStatusService{
			Runner:     tx.Runner{DB: pool},
			Operations: operation.Factory{Clock: clock.System{}},
			Store:      combatstore.Store{},
			Samples:    samples,
		}),
		appcombat.ReadRouteRevisions: operatorapi.CombatRouteRevisions(appcombat.RouteRevisionsService{
			Runner:     tx.Runner{DB: pool},
			Operations: operation.Factory{Clock: clock.System{}},
			Store:      combatstore.Store{},
		}),
	})
	if err != nil {
		t.Fatal(err)
	}
	registry, err := operator.NewRegistry(module)
	if err != nil {
		t.Fatal(err)
	}
	bus := operator.Bus{Runner: tx.Runner{DB: pool}, Clock: clock.System{}, Store: operatorstore.Store{}, Handlers: registry.Handlers()}
	handler := operatorapi.Handler{Bus: bus, Token: "secret", Reads: registry.Reads(), Modules: registry.Modules()}
	// The route document is shared by every native on this database; leave it at factory for the next package.
	t.Cleanup(func() { resetRoute(t, handler) })
	return handler
}

func routeStatus(t *testing.T, handler operatorapi.Handler) appcombat.RouteStatus {
	t.Helper()
	recorder := nativeGet(t, handler, "/operator/v1/reads/"+appcombat.ReadRouteStatus)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status read: %d %s", recorder.Code, recorder.Body)
	}
	var status appcombat.RouteStatus
	if err := json.Unmarshal(recorder.Body.Bytes(), &status); err != nil {
		t.Fatalf("status body=%s: %v", recorder.Body, err)
	}
	return status
}

func routeCode(t *testing.T, body []byte) string {
	t.Helper()
	var envelope struct {
		ErrorCode string          `json:"error_code"`
		Result    json.RawMessage `json:"result"`
	}
	if err := json.Unmarshal(body, &envelope); err != nil {
		t.Fatalf("refusal body=%s: %v", body, err)
	}
	if envelope.ErrorCode != "" {
		return envelope.ErrorCode
	}
	var refusal struct {
		ErrorCode string `json:"error_code"`
	}
	if err := json.Unmarshal(envelope.Result, &refusal); err != nil {
		t.Fatalf("refusal result=%s: %v", envelope.Result, err)
	}
	return refusal.ErrorCode
}

func resetRoute(t *testing.T, handler operatorapi.Handler) appcombat.RouteStatus {
	t.Helper()
	status := routeStatus(t, handler)
	revision := status.Revision
	recorder := nativePost(t, handler, appcombat.CommandRouteReset, nativeBody(t, nativeEnvelope{Principal: "root", Role: "root", Scope: "global", Reason: "native factory", SemanticKey: newKey(t), ExpectedRevision: &revision}, map[string]any{}))
	if recorder.Code != http.StatusOK {
		t.Fatalf("reset: %d %s", recorder.Code, recorder.Body)
	}
	return routeStatus(t, handler)
}

func routeDocument(jobDeadline int) map[string]any {
	return map[string]any{
		"version":              1,
		"default":              "AUTO",
		"modes":                map[string]any{},
		"job_deadline_seconds": jobDeadline,
		"auto": map[string]any{
			"saturated_window_seconds": 120,
			"saturated_threshold":      2,
			"p95_resolve_ms":           7000,
			"min_samples":              30,
		},
		"verify":          "sample",
		"verify_permille": 250,
	}
}

func TestCombatRouteModuleCatalogueCarriesTheSharedStatusRead(t *testing.T) {
	pool := routePool(t)
	handler := routeHandler(t, pool, appcombat.NewRouteSamples(time.Now().UTC()))
	recorder := nativeGet(t, handler, "/operator/v1/modules")
	if recorder.Code != http.StatusOK {
		t.Fatalf("modules: %d %s", recorder.Code, recorder.Body)
	}
	var body struct {
		Modules []operator.Module `json:"modules"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	for _, module := range body.Modules {
		if module.ID != "tuning" {
			continue
		}
		hasRead := false
		for _, read := range module.Reads {
			if read.Name == appcombat.ReadRouteStatus {
				hasRead = true
			}
		}
		hasCommands := len(module.Commands) == 3
		if !hasRead || !hasCommands {
			t.Fatalf("tuning module=%+v", module)
		}
		return
	}
	t.Fatal("the tuning module is not in the CLI/GUI catalogue")
}

func TestCombatRouteSetReplayConflictStaleAndKeepLastGood(t *testing.T) {
	pool := routePool(t)
	samples := appcombat.NewRouteSamples(time.Now().UTC())
	handler := routeHandler(t, pool, samples)
	status := resetRoute(t, handler)

	revision := status.Revision
	envelope := nativeEnvelope{Principal: "root", Role: "root", Scope: "global", Reason: "native set", SemanticKey: newKey(t), ExpectedRevision: &revision}
	body := nativeBody(t, envelope, routeDocument(45))
	first := nativePost(t, handler, appcombat.CommandRouteSet, body)
	if first.Code != http.StatusOK {
		t.Fatalf("set: %d %s", first.Code, first.Body)
	}
	var applied struct {
		State  string `json:"state"`
		Result struct {
			Revision int64 `json:"revision"`
		} `json:"result"`
	}
	if err := json.Unmarshal(first.Body.Bytes(), &applied); err != nil {
		t.Fatal(err)
	}
	if applied.State != operator.StateApplied || applied.Result.Revision != revision+1 {
		t.Fatalf("set reply=%s", first.Body)
	}

	replay := nativePost(t, handler, appcombat.CommandRouteSet, body)
	if replay.Code != http.StatusOK || !strings.Contains(replay.Body.String(), `"replayed":true`) {
		t.Fatalf("replay: %d %s", replay.Code, replay.Body)
	}
	if got := routeStatus(t, handler); got.Revision != revision+1 || got.Document.JobDeadlineSeconds != 45 {
		t.Fatalf("status after replay=%+v", got)
	}

	conflict := nativePost(t, handler, appcombat.CommandRouteSet, nativeBody(t, envelope, routeDocument(46)))
	if conflict.Code != http.StatusConflict || routeCode(t, conflict.Body.Bytes()) != operator.CodeKeyReused {
		t.Fatalf("key reuse: %d %s", conflict.Code, conflict.Body)
	}

	staleRevision := revision
	stale := nativePost(t, handler, appcombat.CommandRouteSet, nativeBody(t, nativeEnvelope{Principal: "root", Role: "root", Scope: "global", Reason: "stale", SemanticKey: newKey(t), ExpectedRevision: &staleRevision}, routeDocument(47)))
	if stale.Code != http.StatusConflict || routeCode(t, stale.Body.Bytes()) != operator.CodeRevisionStale {
		t.Fatalf("stale: %d %s", stale.Code, stale.Body)
	}

	missing := nativePost(t, handler, appcombat.CommandRouteSet, nativeBody(t, nativeEnvelope{Principal: "root", Role: "root", Scope: "global", Reason: "missing", SemanticKey: newKey(t)}, routeDocument(48)))
	if missing.Code != http.StatusConflict || routeCode(t, missing.Body.Bytes()) != appcombat.CodeTuningRevisionRequired {
		t.Fatalf("missing revision: %d %s", missing.Code, missing.Body)
	}

	local := nativePost(t, handler, appcombat.CommandRouteSet, nativeBody(t, nativeEnvelope{Principal: "root", Role: "root", Scope: "server:1", Reason: "local", SemanticKey: newKey(t), ExpectedRevision: &revision}, routeDocument(49)))
	if local.Code != http.StatusConflict || routeCode(t, local.Body.Bytes()) != appcombat.CodeTuningScopeNotGlobal {
		t.Fatalf("server scope: %d %s", local.Code, local.Body)
	}

	current := routeStatus(t, handler)
	currentRevision := current.Revision
	unknownField := routeDocument(50)
	unknownField["extra"] = true
	refused := nativePost(t, handler, appcombat.CommandRouteSet, nativeBody(t, nativeEnvelope{Principal: "root", Role: "root", Scope: "global", Reason: "unknown field", SemanticKey: newKey(t), ExpectedRevision: &currentRevision}, unknownField))
	if refused.Code != http.StatusConflict || routeCode(t, refused.Body.Bytes()) != appcombat.CodeTuningPayloadInvalid {
		t.Fatalf("unknown field: %d %s", refused.Code, refused.Body)
	}

	after := routeStatus(t, handler)
	if after.Revision != current.Revision || after.Document.JobDeadlineSeconds != 45 {
		t.Fatalf("invalid payload changed the overlay: %+v", after)
	}
}

func TestCombatRouteResetAndRestoreWriteNewRevisions(t *testing.T) {
	pool := routePool(t)
	handler := routeHandler(t, pool, appcombat.NewRouteSamples(time.Now().UTC()))
	status := resetRoute(t, handler)

	revision := status.Revision
	set := nativePost(t, handler, appcombat.CommandRouteSet, nativeBody(t, nativeEnvelope{Principal: "root", Role: "root", Scope: "global", Reason: "native custom", SemanticKey: newKey(t), ExpectedRevision: &revision}, routeDocument(45)))
	if set.Code != http.StatusOK {
		t.Fatalf("set: %d %s", set.Code, set.Body)
	}
	custom := routeStatus(t, handler)
	historyRevision := custom.Revision

	resetRevision := custom.Revision
	reset := nativePost(t, handler, appcombat.CommandRouteReset, nativeBody(t, nativeEnvelope{Principal: "root", Role: "root", Scope: "global", Reason: "native reset", SemanticKey: newKey(t), ExpectedRevision: &resetRevision}, map[string]any{}))
	if reset.Code != http.StatusOK {
		t.Fatalf("reset: %d %s", reset.Code, reset.Body)
	}
	factory := routeStatus(t, handler)
	if factory.Revision != historyRevision+1 || factory.Document.Default != "CLIENT" || factory.Document.Fallback != d.RouteFallbackNone || factory.Document.JobDeadlineSeconds != 30 {
		t.Fatalf("reset document=%+v", factory)
	}

	restored := nativePost(t, handler, appcombat.CommandRouteRestore, nativeBody(t, nativeEnvelope{Principal: "root", Role: "root", Scope: "global", Reason: "native restore", SemanticKey: newKey(t), ExpectedRevision: &factory.Revision}, map[string]int64{"revision": historyRevision}))
	if restored.Code != http.StatusOK {
		t.Fatalf("restore: %d %s", restored.Code, restored.Body)
	}
	restoredStatus := routeStatus(t, handler)
	if restoredStatus.Revision != factory.Revision+1 || restoredStatus.Document.JobDeadlineSeconds != 45 || restoredStatus.RestoredFrom != historyRevision {
		t.Fatalf("restored status=%+v", restoredStatus)
	}

	unknown := nativePost(t, handler, appcombat.CommandRouteRestore, nativeBody(t, nativeEnvelope{Principal: "root", Role: "root", Scope: "global", Reason: "native unknown", SemanticKey: newKey(t), ExpectedRevision: &restoredStatus.Revision}, map[string]int64{"revision": 999999}))
	if unknown.Code != http.StatusConflict || routeCode(t, unknown.Body.Bytes()) != appcombat.CodeTuningRevisionUnknown {
		t.Fatalf("unknown revision: %d %s", unknown.Code, unknown.Body)
	}

	missing := nativePost(t, handler, appcombat.CommandRouteRestore, nativeBody(t, nativeEnvelope{Principal: "root", Role: "root", Scope: "global", Reason: "native missing", SemanticKey: newKey(t)}, map[string]int64{"revision": historyRevision}))
	if missing.Code != http.StatusConflict || routeCode(t, missing.Body.Bytes()) != appcombat.CodeTuningRevisionRequired {
		t.Fatalf("missing revision: %d %s", missing.Code, missing.Body)
	}
}

func TestCombatRouteStatusIsWarmingAndResetsOnRestart(t *testing.T) {
	pool := routePool(t)
	samples := appcombat.NewRouteSamples(time.Now().UTC())
	handler := routeHandler(t, pool, samples)
	resetRoute(t, handler)

	status := routeStatus(t, handler)
	if status.Auto.State != "warming up (samples 0/20)" || !status.Auto.ProcessLocal {
		t.Fatalf("auto=%+v", status.Auto)
	}
	if status.Jobs.Available || status.Jobs.Note != "job table not yet installed" {
		t.Fatalf("jobs=%+v", status.Jobs)
	}
	for _, mode := range status.Modes {
		want := d.RouteServer
		if mode.ClientCapable {
			want = d.RouteClient
		}
		if mode.Effective != want {
			t.Fatalf("mode=%+v want %s", mode, want)
		}
	}

	samples.ObserveResolve(2 * time.Second)
	samples.ObserveAdmissionRefusal(time.Now().UTC())
	status = routeStatus(t, handler)
	if status.Auto.ResolveSamples != 1 || status.Auto.AdmissionRefusals != 1 || len(status.Auto.LastRefusals) != 1 {
		t.Fatalf("auto after samples=%+v", status.Auto)
	}
	if status.Auto.State != "warming up (samples 1/20)" {
		t.Fatalf("state=%q", status.Auto.State)
	}

	restarted := appcombat.NewRouteSamples(time.Now().UTC())
	restartedHandler := routeHandler(t, pool, restarted)
	afterRestart := routeStatus(t, restartedHandler)
	if afterRestart.Auto.ResolveSamples != 0 || afterRestart.Auto.AdmissionRefusals != 0 || len(afterRestart.Auto.LastRefusals) != 0 {
		t.Fatalf("restart kept samples: %+v", afterRestart.Auto)
	}
	if afterRestart.Revision != status.Revision || afterRestart.Document.JobDeadlineSeconds != status.Document.JobDeadlineSeconds {
		t.Fatalf("restart lost the stored overlay: %+v", afterRestart)
	}
}

func TestCombatRouteConcurrentSetKeepsOneRevision(t *testing.T) {
	pool := routePool(t)
	handler := routeHandler(t, pool, appcombat.NewRouteSamples(time.Now().UTC()))
	status := resetRoute(t, handler)
	revision := status.Revision

	secondPool := routePool(t)
	handlers := []operatorapi.Handler{handler, routeHandler(t, secondPool, appcombat.NewRouteSamples(time.Now().UTC()))}
	bodies := []string{
		nativeBody(t, nativeEnvelope{Principal: "root", Role: "root", Scope: "global", Reason: "concurrent one", SemanticKey: newKey(t), ExpectedRevision: &revision}, routeDocument(45)),
		nativeBody(t, nativeEnvelope{Principal: "root", Role: "root", Scope: "global", Reason: "concurrent two", SemanticKey: newKey(t), ExpectedRevision: &revision}, routeDocument(46)),
	}
	results := make(chan *httptest.ResponseRecorder, len(handlers))
	var group sync.WaitGroup
	for index := range handlers {
		group.Add(1)
		go func(index int) {
			defer group.Done()
			results <- nativePost(t, handlers[index], appcombat.CommandRouteSet, bodies[index])
		}(index)
	}
	group.Wait()
	close(results)
	applied, refused := 0, 0
	for recorder := range results {
		switch recorder.Code {
		case http.StatusOK:
			applied++
		case http.StatusConflict:
			refused++
		default:
			t.Fatalf("concurrent set: %d %s", recorder.Code, recorder.Body)
		}
	}
	if applied != 1 || refused != 1 {
		t.Fatalf("applied=%d refused=%d", applied, refused)
	}
	if got := routeStatus(t, handler); got.Revision != revision+1 {
		t.Fatalf("revision=%d want %d", got.Revision, revision+1)
	}
}

func TestCombatRouteBackupRestoreKeepsTheStoredRevision(t *testing.T) {
	pool := routePool(t)
	handler := routeHandler(t, pool, appcombat.NewRouteSamples(time.Now().UTC()))
	resetRoute(t, handler)

	status := routeStatus(t, handler)
	revision := status.Revision
	set := nativePost(t, handler, appcombat.CommandRouteSet, nativeBody(t, nativeEnvelope{Principal: "root", Role: "root", Scope: "global", Reason: "native backup", SemanticKey: newKey(t), ExpectedRevision: &revision}, routeDocument(45)))
	if set.Code != http.StatusOK {
		t.Fatalf("set: %d %s", set.Code, set.Body)
	}
	backedUp := routeStatus(t, handler)

	base, err := url.Parse(os.Getenv("GXB_T0060_DSN"))
	if err != nil {
		t.Fatal(err)
	}
	name := "t0060_restore_" + strings.ReplaceAll(newKey(t), "-", "")
	target := *base
	target.Path = "/" + name
	run := func(command string, arguments ...string) {
		t.Helper()
		output, err := exec.Command(command, arguments...).CombinedOutput()
		if err != nil {
			t.Fatalf("%s: %v %s", command, err, output)
		}
	}
	run("psql", base.String(), "-v", "ON_ERROR_STOP=1", "-c", "CREATE DATABASE "+name)
	t.Cleanup(func() {
		_ = exec.Command("psql", base.String(), "-v", "ON_ERROR_STOP=1", "-c", "DROP DATABASE "+name+" WITH (FORCE)").Run()
	})
	dump := filepath.Join(t.TempDir(), "combat_route.dump")
	run("pg_dump", "--format=custom", "--file", dump, base.String())
	run("pg_restore", "--no-owner", "--no-privileges", "--dbname", target.String(), dump)

	nextRevision := backedUp.Revision
	change := nativePost(t, handler, appcombat.CommandRouteSet, nativeBody(t, nativeEnvelope{Principal: "root", Role: "root", Scope: "global", Reason: "native after backup", SemanticKey: newKey(t), ExpectedRevision: &nextRevision}, routeDocument(46)))
	if change.Code != http.StatusOK {
		t.Fatalf("post-backup set: %d %s", change.Code, change.Body)
	}

	restoredPool, err := pg.Open(context.Background(), target.String(), pg.PoolSettings{MaxConns: 2, MaxConnLifetime: time.Hour, MaxConnIdleTime: time.Minute, HealthCheckPeriod: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(restoredPool.Close)
	restored := routeStatus(t, routeHandler(t, restoredPool, appcombat.NewRouteSamples(time.Now().UTC())))
	if restored.Revision != backedUp.Revision || restored.Document.JobDeadlineSeconds != 45 {
		t.Fatalf("restored status=%+v want revision %d", restored, backedUp.Revision)
	}
}

func TestCombatRouteRevisionsReadNewestFirst(t *testing.T) {
	pool := routePool(t)
	handler := routeHandler(t, pool, appcombat.NewRouteSamples(time.Now().UTC()))
	status := resetRoute(t, handler)
	revision := status.Revision
	set := nativePost(t, handler, appcombat.CommandRouteSet, nativeBody(t, nativeEnvelope{Principal: "root", Role: "root", Scope: "global", Reason: "native history", SemanticKey: newKey(t), ExpectedRevision: &revision}, routeDocument(45)))
	if set.Code != http.StatusOK {
		t.Fatalf("set: %d %s", set.Code, set.Body)
	}
	recorder := nativeGet(t, handler, "/operator/v1/reads/"+appcombat.ReadRouteRevisions+"?limit=2")
	if recorder.Code != http.StatusOK {
		t.Fatalf("revisions read: %d %s", recorder.Code, recorder.Body)
	}
	var result appcombat.RouteRevisionsResult
	if err := json.Unmarshal(recorder.Body.Bytes(), &result); err != nil {
		t.Fatalf("revisions body=%s: %v", recorder.Body, err)
	}
	if len(result.Revisions) != 2 {
		t.Fatalf("revisions=%+v", result.Revisions)
	}
	if result.Revisions[0].Revision != revision+1 || result.Revisions[1].Revision != revision {
		t.Fatalf("revisions are not newest first: %+v", result.Revisions)
	}
	if result.Revisions[0].Command != appcombat.CommandRouteSet {
		t.Fatalf("newest command=%q", result.Revisions[0].Command)
	}
}
