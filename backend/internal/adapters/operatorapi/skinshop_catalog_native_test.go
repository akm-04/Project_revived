//go:build postgres

package operatorapi_test

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"testing"
	"time"

	"gxb.local/backend/v2/internal/adapters/operatorapi"
	pg "gxb.local/backend/v2/internal/adapters/postgres"
	"gxb.local/backend/v2/internal/adapters/postgres/operatorstore"
	"gxb.local/backend/v2/internal/adapters/postgres/skinshopstore"
	"gxb.local/backend/v2/internal/application/operator"
	appskinshop "gxb.local/backend/v2/internal/application/skinshop"
	"gxb.local/backend/v2/internal/foundation/clock"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

func skinShopCatalogPool(t *testing.T) *pg.Pool {
	t.Helper()
	dsn := os.Getenv("GXB_I7B6A_DSN")
	if dsn == "" {
		t.Skip("GXB_I7B6A_DSN required (ops/testing/fresh_db.sh t0121_skinshop)")
	}
	pool, err := pg.Open(context.Background(), dsn, pg.PoolSettings{MaxConns: 4, MaxConnLifetime: time.Hour, MaxConnIdleTime: time.Minute, HealthCheckPeriod: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	preserveOverlaySingleton(t, pool, "skinshop_tuning")
	return pool
}

func skinShopCatalogHandler(t *testing.T, pool *pg.Pool) operatorapi.Handler {
	t.Helper()
	commands := appskinshop.TuningCommands{Store: skinshopstore.Store{}}
	reads := appskinshop.TuningReadService{Runner: tx.Runner{DB: pool}, Operations: operation.Factory{Clock: clock.System{}}, Store: skinshopstore.Store{}}
	module, err := commands.Module().BindCommands(commands.Handlers())
	if err != nil {
		t.Fatal(err)
	}
	module, err = module.BindReads(map[string]operator.ReadHandler{
		appskinshop.ReadTuningGet:       operatorapi.SkinShopTuningCurrent(reads),
		appskinshop.ReadTuningStatus:    operatorapi.SkinShopTuningCurrent(reads),
		appskinshop.ReadTuningRevisions: operatorapi.SkinShopTuningRevisions(reads),
		appskinshop.ReadTuningCatalog:   operatorapi.SkinShopTuningCatalog(reads),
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

func skinShopCatalogCurrent(t *testing.T, handler operatorapi.Handler) appskinshop.TuningResult {
	t.Helper()
	recorder := nativeGet(t, handler, "/operator/v1/reads/"+appskinshop.ReadTuningGet)
	if recorder.Code != http.StatusOK {
		t.Fatalf("get: %d %s", recorder.Code, recorder.Body)
	}
	var current appskinshop.TuningResult
	if err := json.Unmarshal(recorder.Body.Bytes(), &current); err != nil {
		t.Fatalf("get body=%s: %v", recorder.Body, err)
	}
	return current
}

func skinShopCatalogRead(t *testing.T, handler operatorapi.Handler) appskinshop.TuningCatalogResult {
	t.Helper()
	recorder := nativeGet(t, handler, "/operator/v1/reads/"+appskinshop.ReadTuningCatalog)
	if recorder.Code != http.StatusOK {
		t.Fatalf("catalog: %d %s", recorder.Code, recorder.Body)
	}
	var catalogue appskinshop.TuningCatalogResult
	if err := json.Unmarshal(recorder.Body.Bytes(), &catalogue); err != nil {
		t.Fatalf("catalog body=%s: %v", recorder.Body, err)
	}
	return catalogue
}

func TestSkinShopCatalogNativeReadsTheOverlayInForce(t *testing.T) {
	pool := skinShopCatalogPool(t)
	handler := skinShopCatalogHandler(t, pool)
	current := skinShopCatalogCurrent(t, handler)

	set := nativePost(t, handler, appskinshop.CommandTuningSet, nativeBody(t, nativeEnvelope{Principal: "root", Role: "root", Scope: "global", Reason: "native catalog set", SemanticKey: newKey(t), ExpectedRevision: &current.Revision}, map[string]any{
		"mode":            "auto_rotate",
		"pinned":          []int64{1},
		"disabled":        []int64{2},
		"global_discount": 10,
		"discount":        map[string]any{"3": 50},
		"price":           map[string]any{"3": 1000},
		"currency":        map[string]any{"3": 3},
		"rotation":        map[string]any{"period_hours": 24, "seed": 7, "count": 5},
	}))
	if set.Code != http.StatusOK {
		t.Fatalf("set: %d %s", set.Code, set.Body)
	}
	t.Cleanup(func() {
		after := skinShopCatalogCurrent(t, handler)
		reset := nativePost(t, handler, appskinshop.CommandTuningReset, nativeBody(t, nativeEnvelope{Principal: "root", Role: "root", Scope: "global", Reason: "native catalog cleanup", SemanticKey: newKey(t), ExpectedRevision: &after.Revision}, map[string]any{}))
		if reset.Code != http.StatusOK {
			t.Fatalf("cleanup reset: %d %s", reset.Code, reset.Body)
		}
	})

	catalogue := skinShopCatalogRead(t, handler)
	if len(catalogue.Rows) != 262 {
		t.Fatalf("rows = %d, want 262", len(catalogue.Rows))
	}
	if !catalogue.Rows[0].Stock || catalogue.Rows[32].Stock {
		t.Fatalf("stock flags = %v %v", catalogue.Rows[0].Stock, catalogue.Rows[32].Stock)
	}
	if !catalogue.Rows[0].VisibleNow {
		t.Fatal("the pinned row is not visible")
	}
	if catalogue.Rows[1].VisibleNow {
		t.Fatal("the disabled row is visible")
	}
	effective := catalogue.Rows[2].Effective
	if effective.Currency != 3 || effective.Price != 500 || effective.Discount != 50 {
		t.Fatalf("row 3 effective = %+v", effective)
	}
	if catalogue.Rows[0].Base.Crystal != 3888 || catalogue.Rows[16].Base.Fragment != 30 || catalogue.Rows[16].Base.Coin != 300 {
		t.Fatalf("base prices = %+v %+v", catalogue.Rows[0].Base, catalogue.Rows[16].Base)
	}
	if catalogue.WindowStart == 0 || catalogue.WindowEnd-catalogue.WindowStart != 24*60*60 {
		t.Fatalf("window = %d..%d", catalogue.WindowStart, catalogue.WindowEnd)
	}
}
