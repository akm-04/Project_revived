//go:build postgres

package operatorapi_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"gxb.local/backend/v2/internal/adapters/operatorapi"
	pg "gxb.local/backend/v2/internal/adapters/postgres"
	"gxb.local/backend/v2/internal/adapters/postgres/commerceprivilegestore"
	"gxb.local/backend/v2/internal/adapters/postgres/operatorstore"
	appcommerce "gxb.local/backend/v2/internal/application/commerceprivilege"
	"gxb.local/backend/v2/internal/application/operator"
	d "gxb.local/backend/v2/internal/domain/privilege"
	"gxb.local/backend/v2/internal/foundation/clock"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

func rechargeTuningPool(t *testing.T) *pg.Pool {
	t.Helper()
	dsn := os.Getenv("GXB_T0005_DSN")
	if dsn == "" {
		t.Skip("GXB_T0005_DSN required (ops/testing/fresh_db.sh t0005_recharge)")
	}
	pool, err := pg.Open(context.Background(), dsn, pg.PoolSettings{MaxConns: 4, MaxConnLifetime: time.Hour, MaxConnIdleTime: time.Minute, HealthCheckPeriod: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	preserveOverlaySingleton(t, pool, "commerce_recharge_tuning")
	return pool
}

func rechargeTuningHandler(t *testing.T, pool *pg.Pool) operatorapi.Handler {
	t.Helper()
	commands := appcommerce.RechargeCommands{Store: commerceprivilegestore.Store{}}
	reads := appcommerce.RechargeTuningReadService{Runner: tx.Runner{DB: pool}, Operations: operation.Factory{Clock: clock.System{}}, Store: commerceprivilegestore.Store{}}
	module, err := commands.Module().BindCommands(commands.Handlers())
	if err != nil {
		t.Fatal(err)
	}
	module, err = module.BindReads(map[string]operator.ReadHandler{
		appcommerce.ReadRechargeGet:       operatorapi.RechargeTuningCurrent(reads),
		appcommerce.ReadRechargeStatus:    operatorapi.RechargeTuningCurrent(reads),
		appcommerce.ReadRechargeRevisions: operatorapi.RechargeTuningRevisions(reads),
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

func rechargeTuningStatus(t *testing.T, handler operatorapi.Handler) appcommerce.RechargeTuningResult {
	t.Helper()
	recorder := nativeGet(t, handler, "/operator/v1/reads/"+appcommerce.ReadRechargeGet)
	if recorder.Code != http.StatusOK {
		t.Fatalf("get: %d %s", recorder.Code, recorder.Body)
	}
	var status appcommerce.RechargeTuningResult
	if err := json.Unmarshal(recorder.Body.Bytes(), &status); err != nil {
		t.Fatalf("get body=%s: %v", recorder.Body, err)
	}
	return status
}

func rechargeTuningIsFactory(document d.ChargeTuning) bool {
	return document.Mode == d.TuningGrant && len(document.Products) == 0 && document.PrivilegeSkillMax == nil && len(document.VipSkillCap) == 0
}

// resetRechargeTuning leaves the overlay at the factory document for the next
// test, like the combat route native test does.
func resetRechargeTuning(t *testing.T, handler operatorapi.Handler) appcommerce.RechargeTuningResult {
	t.Helper()
	status := rechargeTuningStatus(t, handler)
	if rechargeTuningIsFactory(status.Document) {
		return status
	}
	revision := status.Revision
	recorder := nativePost(t, handler, appcommerce.CommandRechargeReset, nativeBody(t, nativeEnvelope{Principal: "root", Role: "root", Scope: "global", Reason: "native factory", SemanticKey: newKey(t), ExpectedRevision: &revision}, map[string]any{}))
	if recorder.Code != http.StatusOK {
		t.Fatalf("reset: %d %s", recorder.Code, recorder.Body)
	}
	return rechargeTuningStatus(t, handler)
}

func rechargeTuningDocument(crystal int64) map[string]any {
	return map[string]any{
		"version": 1,
		"mode":    "GRANT",
		"products": map[string]any{
			"80001007": map[string]any{"crystal": crystal, "vip_xp": 120},
		},
	}
}

func TestRechargeTuningModuleCatalogueCarriesTheWritersAndReads(t *testing.T) {
	pool := rechargeTuningPool(t)
	handler := rechargeTuningHandler(t, pool)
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
		commands := map[string]bool{}
		for _, command := range module.Commands {
			commands[command.Name] = true
		}
		reads := map[string]bool{}
		for _, read := range module.Reads {
			reads[read.Name] = true
		}
		for _, name := range []string{appcommerce.CommandRechargeSet, appcommerce.CommandRechargeRestore, appcommerce.CommandRechargeReset} {
			if !commands[name] {
				t.Fatalf("tuning module lost command %q", name)
			}
		}
		for _, name := range []string{appcommerce.ReadRechargeGet, appcommerce.ReadRechargeStatus, appcommerce.ReadRechargeRevisions} {
			if !reads[name] {
				t.Fatalf("tuning module lost read %q", name)
			}
		}
		return
	}
	t.Fatal("the tuning module is not in the CLI/GUI catalogue")
}

func TestRechargeTuningSetReplayStaleScopeKeepLastGoodAndRestore(t *testing.T) {
	pool := rechargeTuningPool(t)
	handler := rechargeTuningHandler(t, pool)
	t.Cleanup(func() { resetRechargeTuning(t, handler) })
	status := resetRechargeTuning(t, handler)

	revision := status.Revision
	envelope := nativeEnvelope{Principal: "root", Role: "root", Scope: "global", Reason: "native set", SemanticKey: newKey(t), ExpectedRevision: &revision}
	body := nativeBody(t, envelope, rechargeTuningDocument(100))
	first := nativePost(t, handler, appcommerce.CommandRechargeSet, body)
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

	var singletonText string
	if err := pool.Raw().QueryRow(context.Background(), `SELECT payload::text FROM commerce_recharge_tuning WHERE singleton`).Scan(&singletonText); err != nil {
		t.Fatalf("singleton read: %v", err)
	}
	var singleton d.ChargeTuning
	if err := json.Unmarshal([]byte(singletonText), &singleton); err != nil {
		t.Fatalf("singleton payload=%s: %v", singletonText, err)
	}
	if override := singleton.Products["80001007"]; override.Crystal == nil || *override.Crystal != 100 {
		t.Fatalf("the gameplay singleton did not follow the write: %+v", singleton)
	}

	replay := nativePost(t, handler, appcommerce.CommandRechargeSet, body)
	if replay.Code != http.StatusOK || !strings.Contains(replay.Body.String(), `"replayed":true`) {
		t.Fatalf("replay: %d %s", replay.Code, replay.Body)
	}
	if got := rechargeTuningStatus(t, handler); got.Revision != revision+1 || got.Document.Products["80001007"].Crystal == nil {
		t.Fatalf("status after replay=%+v", got)
	}

	conflict := nativePost(t, handler, appcommerce.CommandRechargeSet, nativeBody(t, envelope, rechargeTuningDocument(101)))
	if conflict.Code != http.StatusConflict || routeCode(t, conflict.Body.Bytes()) != operator.CodeKeyReused {
		t.Fatalf("key reuse: %d %s", conflict.Code, conflict.Body)
	}

	staleRevision := revision
	stale := nativePost(t, handler, appcommerce.CommandRechargeSet, nativeBody(t, nativeEnvelope{Principal: "root", Role: "root", Scope: "global", Reason: "stale", SemanticKey: newKey(t), ExpectedRevision: &staleRevision}, rechargeTuningDocument(102)))
	if stale.Code != http.StatusConflict || routeCode(t, stale.Body.Bytes()) != operator.CodeRevisionStale {
		t.Fatalf("stale: %d %s", stale.Code, stale.Body)
	}

	missing := nativePost(t, handler, appcommerce.CommandRechargeSet, nativeBody(t, nativeEnvelope{Principal: "root", Role: "root", Scope: "global", Reason: "missing", SemanticKey: newKey(t)}, rechargeTuningDocument(103)))
	if missing.Code != http.StatusConflict || routeCode(t, missing.Body.Bytes()) != appcommerce.CodeTuningRechargeRevisionRequired {
		t.Fatalf("missing revision: %d %s", missing.Code, missing.Body)
	}

	local := nativePost(t, handler, appcommerce.CommandRechargeSet, nativeBody(t, nativeEnvelope{Principal: "root", Role: "root", Scope: "server:1", Reason: "local", SemanticKey: newKey(t), ExpectedRevision: &revision}, rechargeTuningDocument(104)))
	if local.Code != http.StatusConflict || routeCode(t, local.Body.Bytes()) != appcommerce.CodeTuningRechargeScopeNotGlobal {
		t.Fatalf("server scope: %d %s", local.Code, local.Body)
	}

	current := rechargeTuningStatus(t, handler)
	currentRevision := current.Revision
	unknownField := rechargeTuningDocument(105)
	unknownField["extra"] = true
	refused := nativePost(t, handler, appcommerce.CommandRechargeSet, nativeBody(t, nativeEnvelope{Principal: "root", Role: "root", Scope: "global", Reason: "unknown field", SemanticKey: newKey(t), ExpectedRevision: &currentRevision}, unknownField))
	if refused.Code != http.StatusConflict || routeCode(t, refused.Body.Bytes()) != appcommerce.CodeTuningRechargePayloadInvalid {
		t.Fatalf("unknown field: %d %s", refused.Code, refused.Body)
	}

	invalidMode := rechargeTuningDocument(106)
	invalidMode["mode"] = "BOGUS"
	refused = nativePost(t, handler, appcommerce.CommandRechargeSet, nativeBody(t, nativeEnvelope{Principal: "root", Role: "root", Scope: "global", Reason: "invalid mode", SemanticKey: newKey(t), ExpectedRevision: &currentRevision}, invalidMode))
	if refused.Code != http.StatusConflict || routeCode(t, refused.Body.Bytes()) != appcommerce.CodeTuningRechargePayloadInvalid {
		t.Fatalf("invalid mode: %d %s", refused.Code, refused.Body)
	}

	after := rechargeTuningStatus(t, handler)
	if after.Revision != current.Revision || after.Document.Products["80001007"].Crystal == nil || *after.Document.Products["80001007"].Crystal != 100 {
		t.Fatalf("an invalid payload changed the overlay: %+v", after)
	}

	// The factory reset writes a new revision; restore brings the earlier set back.
	factory := resetRechargeTuning(t, handler)
	restored := nativePost(t, handler, appcommerce.CommandRechargeRestore, nativeBody(t, nativeEnvelope{Principal: "root", Role: "root", Scope: "global", Reason: "native restore", SemanticKey: newKey(t), ExpectedRevision: &factory.Revision}, map[string]int64{"revision": revision + 1}))
	if restored.Code != http.StatusOK {
		t.Fatalf("restore: %d %s", restored.Code, restored.Body)
	}
	restoredStatus := rechargeTuningStatus(t, handler)
	if restoredStatus.Revision != factory.Revision+1 || restoredStatus.RestoredFrom != revision+1 {
		t.Fatalf("restored status=%+v", restoredStatus)
	}
	if override := restoredStatus.Document.Products["80001007"]; override.Crystal == nil || *override.Crystal != 100 {
		t.Fatalf("restore did not write the old document: %+v", restoredStatus.Document)
	}

	unknown := nativePost(t, handler, appcommerce.CommandRechargeRestore, nativeBody(t, nativeEnvelope{Principal: "root", Role: "root", Scope: "global", Reason: "native unknown", SemanticKey: newKey(t), ExpectedRevision: &restoredStatus.Revision}, map[string]int64{"revision": 999999}))
	if unknown.Code != http.StatusConflict || routeCode(t, unknown.Body.Bytes()) != appcommerce.CodeTuningRechargeRevisionUnknown {
		t.Fatalf("unknown revision: %d %s", unknown.Code, unknown.Body)
	}
}

func TestRechargeTuningRevisionsReadNewestFirstWithTheStoredDigest(t *testing.T) {
	pool := rechargeTuningPool(t)
	handler := rechargeTuningHandler(t, pool)
	t.Cleanup(func() { resetRechargeTuning(t, handler) })
	status := resetRechargeTuning(t, handler)

	revision := status.Revision
	set := nativePost(t, handler, appcommerce.CommandRechargeSet, nativeBody(t, nativeEnvelope{Principal: "root", Role: "root", Scope: "global", Reason: "native history", SemanticKey: newKey(t), ExpectedRevision: &revision}, rechargeTuningDocument(100)))
	if set.Code != http.StatusOK {
		t.Fatalf("set: %d %s", set.Code, set.Body)
	}
	recorder := nativeGet(t, handler, "/operator/v1/reads/"+appcommerce.ReadRechargeRevisions+"?limit=2")
	if recorder.Code != http.StatusOK {
		t.Fatalf("revisions read: %d %s", recorder.Code, recorder.Body)
	}
	var result appcommerce.RechargeTuningRevisionsResult
	if err := json.Unmarshal(recorder.Body.Bytes(), &result); err != nil {
		t.Fatalf("revisions body=%s: %v", recorder.Body, err)
	}
	if len(result.Revisions) != 2 || result.Revisions[0].Revision != revision+1 || result.Revisions[1].Revision != revision {
		t.Fatalf("revisions are not the two newest first: %+v", result.Revisions)
	}
	if result.Revisions[0].Command != appcommerce.CommandRechargeSet || len(result.Revisions[0].Digest) != 64 {
		t.Fatalf("newest row=%+v", result.Revisions[0])
	}

	var payloadText, digest string
	if err := pool.Raw().QueryRow(context.Background(), `SELECT payload::text,payload_sha256 FROM operator_tuning_history WHERE overlay='recharge' AND revision=$1`, revision+1).Scan(&payloadText, &digest); err != nil {
		t.Fatalf("history row read: %v", err)
	}
	sum := sha256.Sum256([]byte(payloadText))
	if hex.EncodeToString(sum[:]) != digest || digest != result.Revisions[0].Digest {
		t.Fatalf("history digest does not cover the stored payload")
	}

	badLimit := nativeGet(t, handler, "/operator/v1/reads/"+appcommerce.ReadRechargeRevisions+"?limit=101")
	if badLimit.Code != http.StatusConflict || routeCode(t, badLimit.Body.Bytes()) != operator.CodeReadInvalid {
		t.Fatalf("limit 101: %d %s", badLimit.Code, badLimit.Body)
	}
}
