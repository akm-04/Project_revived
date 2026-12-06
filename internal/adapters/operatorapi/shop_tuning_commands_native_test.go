//go:build postgres

package operatorapi_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"gxb.local/backend/v2/internal/adapters/operatorapi"
	pg "gxb.local/backend/v2/internal/adapters/postgres"
	"gxb.local/backend/v2/internal/adapters/postgres/contentstore"
	"gxb.local/backend/v2/internal/adapters/postgres/operatorstore"
	"gxb.local/backend/v2/internal/adapters/postgres/shopstore"
	"gxb.local/backend/v2/internal/application/operator"
	appshop "gxb.local/backend/v2/internal/application/shop"
	d "gxb.local/backend/v2/internal/domain/shop"
	"gxb.local/backend/v2/internal/foundation/clock"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

func shopTuningPool(t *testing.T) *pg.Pool {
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

func shopTuningHandler(t *testing.T, pool *pg.Pool) operatorapi.Handler {
	t.Helper()
	commands := appshop.TuningCommands{Store: shopstore.Store{}, Content: contentstore.Store{Queryer: pool}}
	reads := appshop.TuningReadService{Runner: tx.Runner{DB: pool}, Operations: operation.Factory{Clock: clock.System{}}, Store: shopstore.Store{}}
	module, err := commands.Module().BindCommands(commands.Handlers())
	if err != nil {
		t.Fatal(err)
	}
	module, err = module.BindReads(map[string]operator.ReadHandler{
		appshop.ReadTuningGet:       operatorapi.ShopTuningCurrent(reads),
		appshop.ReadTuningStatus:    operatorapi.ShopTuningCurrent(reads),
		appshop.ReadTuningRevisions: operatorapi.ShopTuningRevisions(reads),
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

func shopTuningStatus(t *testing.T, handler operatorapi.Handler) appshop.TuningResult {
	t.Helper()
	recorder := nativeGet(t, handler, "/operator/v1/reads/"+appshop.ReadTuningGet)
	if recorder.Code != http.StatusOK {
		t.Fatalf("get: %d %s", recorder.Code, recorder.Body)
	}
	var status appshop.TuningResult
	if err := json.Unmarshal(recorder.Body.Bytes(), &status); err != nil {
		t.Fatalf("get body=%s: %v", recorder.Body, err)
	}
	return status
}

func shopTuningIsFactory(document d.MarketTuning) bool {
	return len(document.Rows) == 0 && len(document.Refreshes) == 0
}

// resetShopTuning leaves the overlay at the factory document for the next test,
// like the recharge native test does.
func resetShopTuning(t *testing.T, handler operatorapi.Handler) appshop.TuningResult {
	t.Helper()
	status := shopTuningStatus(t, handler)
	if shopTuningIsFactory(status.Document) {
		return status
	}
	revision := status.Revision
	recorder := nativePost(t, handler, appshop.CommandTuningReset, nativeBody(t, nativeEnvelope{Principal: "root", Role: "root", Scope: "global", Reason: "native factory", SemanticKey: newKey(t), ExpectedRevision: &revision}, map[string]any{}))
	if recorder.Code != http.StatusOK {
		t.Fatalf("reset: %d %s", recorder.Code, recorder.Body)
	}
	return shopTuningStatus(t, handler)
}

func shopTuningDocument(price int64) map[string]any {
	return map[string]any{
		"revision": 1,
		"rows": []any{
			map[string]any{"shop_type": 1, "index": 2, "sell_price": price},
		},
	}
}

func TestShopTuningModuleCatalogueCarriesTheWritersAndReads(t *testing.T) {
	pool := shopTuningPool(t)
	handler := shopTuningHandler(t, pool)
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
		for _, name := range []string{appshop.CommandTuningSet, appshop.CommandTuningRestore, appshop.CommandTuningReset} {
			if !commands[name] {
				t.Fatalf("tuning module lost command %q", name)
			}
		}
		for _, name := range []string{appshop.ReadTuningGet, appshop.ReadTuningStatus, appshop.ReadTuningRevisions} {
			if !reads[name] {
				t.Fatalf("tuning module lost read %q", name)
			}
		}
		return
	}
	t.Fatal("the tuning module is not in the CLI/GUI catalogue")
}

func TestShopTuningRefreshSetsClearsAndKeepsTheRestNative(t *testing.T) {
	pool := shopTuningPool(t)
	preserveOverlaySingleton(t, pool, "shop_tuning")
	handler := shopTuningHandler(t, pool)
	t.Cleanup(func() { resetShopTuning(t, handler) })
	status := resetShopTuning(t, handler)

	setRows := nativePost(t, handler, appshop.CommandTuningSet, nativeBody(t, nativeEnvelope{Principal: "root", Role: "root", Scope: "global", Reason: "rows before refresh", SemanticKey: newKey(t), ExpectedRevision: &status.Revision}, shopTuningDocument(100)))
	if setRows.Code != http.StatusOK {
		t.Fatalf("set rows: %d %s", setRows.Code, setRows.Body)
	}
	rowsStatus := shopTuningStatus(t, handler)
	at := time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC)

	revision := rowsStatus.Revision
	stamped := nativePost(t, handler, appshop.CommandTuningRefresh, nativeBody(t, nativeEnvelope{Principal: "root", Role: "root", Scope: "global", Reason: "set refresh", SemanticKey: newKey(t), ExpectedRevision: &revision}, map[string]any{"shop_type": 8, "at": at.Format(time.RFC3339)}))
	if stamped.Code != http.StatusOK {
		t.Fatalf("refresh: %d %s", stamped.Code, stamped.Body)
	}
	after := shopTuningStatus(t, handler)
	if after.Revision != revision+1 || len(after.Document.Refreshes) != 1 || after.Document.Refreshes[0].ShopType != 8 || !after.Document.Refreshes[0].At.Equal(at) {
		t.Fatalf("refresh status=%+v", after)
	}
	if len(after.Document.Rows) != 1 || after.Document.Rows[0].SellPrice == nil || *after.Document.Rows[0].SellPrice != 100 {
		t.Fatalf("refresh changed the rows: %+v", after.Document.Rows)
	}

	revision = after.Revision
	cleared := nativePost(t, handler, appshop.CommandTuningRefresh, nativeBody(t, nativeEnvelope{Principal: "root", Role: "root", Scope: "global", Reason: "clear refresh", SemanticKey: newKey(t), ExpectedRevision: &revision}, map[string]any{"shop_type": 8, "clear": true}))
	if cleared.Code != http.StatusOK {
		t.Fatalf("clear: %d %s", cleared.Code, cleared.Body)
	}
	clearedStatus := shopTuningStatus(t, handler)
	if len(clearedStatus.Document.Refreshes) != 0 || len(clearedStatus.Document.Rows) != 1 {
		t.Fatalf("clear document=%+v", clearedStatus.Document)
	}

	revision = clearedStatus.Revision
	unknown := nativePost(t, handler, appshop.CommandTuningRefresh, nativeBody(t, nativeEnvelope{Principal: "root", Role: "root", Scope: "global", Reason: "unknown shop", SemanticKey: newKey(t), ExpectedRevision: &revision}, map[string]any{"shop_type": 999}))
	if unknown.Code != http.StatusConflict || routeCode(t, unknown.Body.Bytes()) != appshop.CodeTuningPayloadInvalid {
		t.Fatalf("unknown shop refresh: %d %s", unknown.Code, unknown.Body)
	}
	duplicate := nativePost(t, handler, appshop.CommandTuningSet, nativeBody(t, nativeEnvelope{Principal: "root", Role: "root", Scope: "global", Reason: "duplicate refresh", SemanticKey: newKey(t), ExpectedRevision: &revision}, map[string]any{"revision": 1, "refreshes": []any{map[string]any{"shop_type": 8, "at": at.Format(time.RFC3339)}, map[string]any{"shop_type": 8, "at": at.Add(time.Hour).Format(time.RFC3339)}}}))
	if duplicate.Code != http.StatusConflict || routeCode(t, duplicate.Body.Bytes()) != appshop.CodeTuningPayloadInvalid {
		t.Fatalf("duplicate refresh: %d %s", duplicate.Code, duplicate.Body)
	}
}

func TestShopTuningSetReplayStaleScopeKeepLastGoodAndRestore(t *testing.T) {
	pool := shopTuningPool(t)
	handler := shopTuningHandler(t, pool)
	t.Cleanup(func() { resetShopTuning(t, handler) })
	status := resetShopTuning(t, handler)

	revision := status.Revision
	envelope := nativeEnvelope{Principal: "root", Role: "root", Scope: "global", Reason: "native set", SemanticKey: newKey(t), ExpectedRevision: &revision}
	body := nativeBody(t, envelope, shopTuningDocument(100))
	first := nativePost(t, handler, appshop.CommandTuningSet, body)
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

	var payloadText string
	var payloadVersion int16
	var revisionColumn int64
	if err := pool.Raw().QueryRow(context.Background(), `SELECT payload::text,payload_version,revision FROM shop_tuning WHERE singleton`).Scan(&payloadText, &payloadVersion, &revisionColumn); err != nil {
		t.Fatalf("shop_tuning read: %v", err)
	}
	var stored d.MarketTuning
	if err := json.Unmarshal([]byte(payloadText), &stored); err != nil {
		t.Fatalf("shop_tuning payload=%s: %v", payloadText, err)
	}
	if payloadVersion != 1 || revisionColumn != revision+1 || stored.Revision != revision+1 {
		t.Fatalf("shop_tuning version=%d revision=%d document revision=%d, want 1 and %d", payloadVersion, revisionColumn, stored.Revision, revision+1)
	}
	if len(stored.Rows) != 1 || stored.Rows[0].SellPrice == nil || *stored.Rows[0].SellPrice != 100 {
		t.Fatalf("the gameplay singleton did not follow the write: %+v", stored)
	}
	gameplay, found, err := (shopstore.Store{}).TuningTx(context.Background(), pool)
	if err != nil || !found {
		t.Fatalf("shopstore TuningTx found=%v err=%v", found, err)
	}
	if gameplay.Revision != strconv.FormatInt(revision+1, 10) || len(gameplay.Rows) != 1 || gameplay.Rows[0].SellPrice == nil || *gameplay.Rows[0].SellPrice != 100 {
		t.Fatalf("shopstore read = %+v", gameplay)
	}

	replay := nativePost(t, handler, appshop.CommandTuningSet, body)
	if replay.Code != http.StatusOK || !strings.Contains(replay.Body.String(), `"replayed":true`) {
		t.Fatalf("replay: %d %s", replay.Code, replay.Body)
	}
	if got := shopTuningStatus(t, handler); got.Revision != revision+1 || len(got.Document.Rows) != 1 {
		t.Fatalf("status after replay=%+v", got)
	}

	conflict := nativePost(t, handler, appshop.CommandTuningSet, nativeBody(t, envelope, shopTuningDocument(101)))
	if conflict.Code != http.StatusConflict || routeCode(t, conflict.Body.Bytes()) != operator.CodeKeyReused {
		t.Fatalf("key reuse: %d %s", conflict.Code, conflict.Body)
	}

	staleRevision := revision
	stale := nativePost(t, handler, appshop.CommandTuningSet, nativeBody(t, nativeEnvelope{Principal: "root", Role: "root", Scope: "global", Reason: "stale", SemanticKey: newKey(t), ExpectedRevision: &staleRevision}, shopTuningDocument(102)))
	if stale.Code != http.StatusConflict || routeCode(t, stale.Body.Bytes()) != operator.CodeRevisionStale {
		t.Fatalf("stale: %d %s", stale.Code, stale.Body)
	}

	missing := nativePost(t, handler, appshop.CommandTuningSet, nativeBody(t, nativeEnvelope{Principal: "root", Role: "root", Scope: "global", Reason: "missing", SemanticKey: newKey(t)}, shopTuningDocument(103)))
	if missing.Code != http.StatusConflict || routeCode(t, missing.Body.Bytes()) != appshop.CodeTuningRevisionRequired {
		t.Fatalf("missing revision: %d %s", missing.Code, missing.Body)
	}

	local := nativePost(t, handler, appshop.CommandTuningSet, nativeBody(t, nativeEnvelope{Principal: "root", Role: "root", Scope: "server:1", Reason: "local", SemanticKey: newKey(t), ExpectedRevision: &revision}, shopTuningDocument(104)))
	if local.Code != http.StatusConflict || routeCode(t, local.Body.Bytes()) != appshop.CodeTuningScopeNotGlobal {
		t.Fatalf("server scope: %d %s", local.Code, local.Body)
	}

	current := shopTuningStatus(t, handler)
	currentRevision := current.Revision
	unknownField := shopTuningDocument(105)
	unknownField["extra"] = true
	refused := nativePost(t, handler, appshop.CommandTuningSet, nativeBody(t, nativeEnvelope{Principal: "root", Role: "root", Scope: "global", Reason: "unknown field", SemanticKey: newKey(t), ExpectedRevision: &currentRevision}, unknownField))
	if refused.Code != http.StatusConflict || routeCode(t, refused.Body.Bytes()) != appshop.CodeTuningPayloadInvalid {
		t.Fatalf("unknown field: %d %s", refused.Code, refused.Body)
	}

	invalidRow := map[string]any{"revision": 1, "rows": []any{map[string]any{"shop_type": 1, "index": 2, "max_buys": 2}}}
	refused = nativePost(t, handler, appshop.CommandTuningSet, nativeBody(t, nativeEnvelope{Principal: "root", Role: "root", Scope: "global", Reason: "invalid row", SemanticKey: newKey(t), ExpectedRevision: &currentRevision}, invalidRow))
	if refused.Code != http.StatusConflict || routeCode(t, refused.Body.Bytes()) != appshop.CodeTuningPayloadInvalid {
		t.Fatalf("invalid row: %d %s", refused.Code, refused.Body)
	}

	catalogInvalid := map[string]map[string]any{
		"unknown shop row":    {"revision": 1, "rows": []any{map[string]any{"shop_type": 999, "index": 1}}},
		"stone on scalar row": {"revision": 1, "rows": []any{map[string]any{"shop_type": 1, "index": 2, "stone_id": 50001427}}},
		"unknown stone item":  {"revision": 1, "rows": []any{map[string]any{"shop_type": 8, "index": 1, "stone_id": 999999999}}},
	}
	for name, payload := range catalogInvalid {
		refused = nativePost(t, handler, appshop.CommandTuningSet, nativeBody(t, nativeEnvelope{Principal: "root", Role: "root", Scope: "global", Reason: name, SemanticKey: newKey(t), ExpectedRevision: &currentRevision}, payload))
		if refused.Code != http.StatusConflict || routeCode(t, refused.Body.Bytes()) != appshop.CodeTuningPayloadInvalid {
			t.Fatalf("%s: %d %s", name, refused.Code, refused.Body)
		}
	}

	after := shopTuningStatus(t, handler)
	if after.Revision != current.Revision || len(after.Document.Rows) != 1 || after.Document.Rows[0].SellPrice == nil || *after.Document.Rows[0].SellPrice != 100 {
		t.Fatalf("an invalid payload changed the overlay: %+v", after)
	}

	// A catalog change can make a historical revision invalid; restore must
	// refuse it and leave the stored overlay and the history head untouched.
	invalidRevision := after.Revision + 1
	invalidHistory := `{"revision":` + strconv.FormatInt(invalidRevision, 10) + `,"rows":[{"shop_type":999,"index":1}]}`
	if _, err := pool.Raw().Exec(context.Background(), `INSERT INTO operator_tuning_history(overlay,revision,payload,payload_version,command_key,applied_command,applied_at) VALUES('shop',$1,$2::jsonb,1,$3,'tuning.shop.set',now())`, invalidRevision, invalidHistory, newKey(t)); err != nil {
		t.Fatalf("catalog-invalid history insert: %v", err)
	}
	refused = nativePost(t, handler, appshop.CommandTuningRestore, nativeBody(t, nativeEnvelope{Principal: "root", Role: "root", Scope: "global", Reason: "catalog-invalid restore", SemanticKey: newKey(t), ExpectedRevision: &invalidRevision}, map[string]int64{"revision": invalidRevision}))
	if refused.Code != http.StatusConflict || routeCode(t, refused.Body.Bytes()) != appshop.CodeTuningPayloadInvalid {
		t.Fatalf("catalog-invalid restore: %d %s", refused.Code, refused.Body)
	}
	var head int64
	if err := pool.Raw().QueryRow(context.Background(), `SELECT max(revision) FROM operator_tuning_history WHERE overlay='shop'`).Scan(&head); err != nil {
		t.Fatalf("history head: %v", err)
	}
	if head != invalidRevision {
		t.Fatalf("a refused restore appended revision %d", head)
	}

	// The factory reset writes a new revision; restore brings the earlier set back.
	factory := resetShopTuning(t, handler)
	restored := nativePost(t, handler, appshop.CommandTuningRestore, nativeBody(t, nativeEnvelope{Principal: "root", Role: "root", Scope: "global", Reason: "native restore", SemanticKey: newKey(t), ExpectedRevision: &factory.Revision}, map[string]int64{"revision": revision + 1}))
	if restored.Code != http.StatusOK {
		t.Fatalf("restore: %d %s", restored.Code, restored.Body)
	}
	restoredStatus := shopTuningStatus(t, handler)
	if restoredStatus.Revision != factory.Revision+1 || restoredStatus.RestoredFrom != revision+1 {
		t.Fatalf("restored status=%+v", restoredStatus)
	}
	if len(restoredStatus.Document.Rows) != 1 || restoredStatus.Document.Rows[0].SellPrice == nil || *restoredStatus.Document.Rows[0].SellPrice != 100 || restoredStatus.Document.Revision != factory.Revision+1 {
		t.Fatalf("restore did not write the old document: %+v", restoredStatus.Document)
	}

	unknown := nativePost(t, handler, appshop.CommandTuningRestore, nativeBody(t, nativeEnvelope{Principal: "root", Role: "root", Scope: "global", Reason: "native unknown", SemanticKey: newKey(t), ExpectedRevision: &restoredStatus.Revision}, map[string]int64{"revision": 999999}))
	if unknown.Code != http.StatusConflict || routeCode(t, unknown.Body.Bytes()) != appshop.CodeTuningRevisionUnknown {
		t.Fatalf("unknown revision: %d %s", unknown.Code, unknown.Body)
	}

	// A known stone on a stone-priced row is accepted; the eligibility and item
	// checks above would otherwise hide a lookup that rejects every stone.
	stoneRevision := restoredStatus.Revision
	stone := int64(50001427)
	stoneSet := nativePost(t, handler, appshop.CommandTuningSet, nativeBody(t, nativeEnvelope{Principal: "root", Role: "root", Scope: "global", Reason: "native stone", SemanticKey: newKey(t), ExpectedRevision: &stoneRevision}, map[string]any{"revision": 1, "rows": []any{map[string]any{"shop_type": 8, "index": 1, "stone_id": stone}}}))
	if stoneSet.Code != http.StatusOK {
		t.Fatalf("known stone set: %d %s", stoneSet.Code, stoneSet.Body)
	}
	stoneStatus := shopTuningStatus(t, handler)
	if len(stoneStatus.Document.Rows) != 1 || stoneStatus.Document.Rows[0].StoneID == nil || *stoneStatus.Document.Rows[0].StoneID != stone {
		t.Fatalf("known stone did not reach the overlay: %+v", stoneStatus.Document)
	}
}

func TestShopTuningRevisionsReadNewestFirstWithTheStoredDigest(t *testing.T) {
	pool := shopTuningPool(t)
	handler := shopTuningHandler(t, pool)
	t.Cleanup(func() { resetShopTuning(t, handler) })
	status := resetShopTuning(t, handler)

	revision := status.Revision
	set := nativePost(t, handler, appshop.CommandTuningSet, nativeBody(t, nativeEnvelope{Principal: "root", Role: "root", Scope: "global", Reason: "native history", SemanticKey: newKey(t), ExpectedRevision: &revision}, shopTuningDocument(100)))
	if set.Code != http.StatusOK {
		t.Fatalf("set: %d %s", set.Code, set.Body)
	}
	recorder := nativeGet(t, handler, "/operator/v1/reads/"+appshop.ReadTuningRevisions+"?limit=2")
	if recorder.Code != http.StatusOK {
		t.Fatalf("revisions read: %d %s", recorder.Code, recorder.Body)
	}
	var result appshop.TuningRevisionsResult
	if err := json.Unmarshal(recorder.Body.Bytes(), &result); err != nil {
		t.Fatalf("revisions body=%s: %v", recorder.Body, err)
	}
	if len(result.Revisions) != 2 || result.Revisions[0].Revision != revision+1 || result.Revisions[1].Revision != revision {
		t.Fatalf("revisions are not the two newest first: %+v", result.Revisions)
	}
	if result.Revisions[0].Command != appshop.CommandTuningSet || len(result.Revisions[0].Digest) != 64 {
		t.Fatalf("newest row=%+v", result.Revisions[0])
	}

	var payloadText, digest string
	if err := pool.Raw().QueryRow(context.Background(), `SELECT payload::text,payload_sha256 FROM operator_tuning_history WHERE overlay='shop' AND revision=$1`, revision+1).Scan(&payloadText, &digest); err != nil {
		t.Fatalf("history row read: %v", err)
	}
	sum := sha256.Sum256([]byte(payloadText))
	if hex.EncodeToString(sum[:]) != digest || digest != result.Revisions[0].Digest {
		t.Fatalf("history digest does not cover the stored payload")
	}

	badLimit := nativeGet(t, handler, "/operator/v1/reads/"+appshop.ReadTuningRevisions+"?limit=101")
	if badLimit.Code != http.StatusConflict || routeCode(t, badLimit.Body.Bytes()) != operator.CodeReadInvalid {
		t.Fatalf("limit 101: %d %s", badLimit.Code, badLimit.Body)
	}
}
