//go:build postgres

package operatorapi_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"testing"
	"time"

	"gxb.local/backend/v2/internal/adapters/operatorapi"
	pg "gxb.local/backend/v2/internal/adapters/postgres"
	"gxb.local/backend/v2/internal/adapters/postgres/contentstore"
	"gxb.local/backend/v2/internal/adapters/postgres/i5store"
	"gxb.local/backend/v2/internal/adapters/postgres/itemsenergystore"
	"gxb.local/backend/v2/internal/adapters/postgres/memoirstore"
	"gxb.local/backend/v2/internal/adapters/postgres/operatorstore"
	"gxb.local/backend/v2/internal/adapters/postgres/socialexchangestore"
	"gxb.local/backend/v2/internal/adapters/postgres/socialinvitestore"
	"gxb.local/backend/v2/internal/application/i5/mailtuning"
	"gxb.local/backend/v2/internal/application/itemsenergy"
	"gxb.local/backend/v2/internal/application/memoir"
	"gxb.local/backend/v2/internal/application/operator"
	"gxb.local/backend/v2/internal/application/socialexchange"
	"gxb.local/backend/v2/internal/application/socialinvite"
	"gxb.local/backend/v2/internal/foundation/clock"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

func overlayTuningPool(t *testing.T) *pg.Pool {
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

func overlayTuningHandler(t *testing.T, pool *pg.Pool, module operator.Module, handlers map[string]operator.Handler, reads map[string]operator.ReadHandler) operatorapi.Handler {
	t.Helper()
	module, err := module.BindCommands(handlers)
	if err != nil {
		t.Fatal(err)
	}
	module, err = module.BindReads(reads)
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

// preserveOverlaySingleton restores the active singleton row to its prior state
// (absent or its exact payload) so a following native that inserts it does not hit
// the primary key. The tables are singletons, so clearing then reinserting the
// snapshot is a full restore.
func preserveOverlaySingleton(t *testing.T, pool *pg.Pool, table string) {
	t.Helper()
	ctx := context.Background()
	var present bool
	if err := pool.Raw().QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM `+table+` WHERE singleton)`).Scan(&present); err != nil {
		t.Fatalf("snapshot %s presence: %v", table, err)
	}
	var snapshot string
	if present {
		if err := pool.Raw().QueryRow(ctx, `SELECT to_jsonb(s)::text FROM `+table+` s WHERE singleton`).Scan(&snapshot); err != nil {
			t.Fatalf("snapshot %s row: %v", table, err)
		}
	}
	t.Cleanup(func() {
		cleanup := context.Background()
		if _, err := pool.Raw().Exec(cleanup, `DELETE FROM `+table); err != nil {
			t.Errorf("clear %s: %v", table, err)
			return
		}
		if !present {
			return
		}
		if _, err := pool.Raw().Exec(cleanup, `INSERT INTO `+table+` SELECT * FROM jsonb_populate_record(NULL::`+table+`, $1::jsonb)`, snapshot); err != nil {
			t.Errorf("restore %s: %v", table, err)
		}
	})
}

func overlayTuningHead(t *testing.T, pool *pg.Pool, overlay string) (int64, int64) {
	t.Helper()
	var count, head int64
	if err := pool.Raw().QueryRow(context.Background(), `SELECT count(*), COALESCE(max(revision),0) FROM operator_tuning_history WHERE overlay=$1`, overlay).Scan(&count, &head); err != nil {
		t.Fatalf("history head %s: %v", overlay, err)
	}
	return count, head
}

func overlaySet(t *testing.T, handler operatorapi.Handler, command string, revision int64, document any) *httptest.ResponseRecorder {
	t.Helper()
	return nativePost(t, handler, command, nativeBody(t, nativeEnvelope{Principal: "root", Role: "root", Scope: "global", Reason: "native set", SemanticKey: newKey(t), ExpectedRevision: &revision}, document))
}

func memoirTuningHandler(t *testing.T, pool *pg.Pool) operatorapi.Handler {
	commands := memoir.TuningCommands{Store: memoirstore.Store{}, Content: contentstore.Store{Queryer: pool}}
	reads := memoir.TuningReadService{Runner: tx.Runner{DB: pool}, Operations: operation.Factory{Clock: clock.System{}}, Store: memoirstore.Store{}}
	return overlayTuningHandler(t, pool, commands.Module(), commands.Handlers(), map[string]operator.ReadHandler{
		memoir.ReadTuningGet:       operatorapi.MemoirTuningCurrent(reads),
		memoir.ReadTuningStatus:    operatorapi.MemoirTuningCurrent(reads),
		memoir.ReadTuningRevisions: operatorapi.MemoirTuningRevisions(reads),
	})
}

func memoirFactoryDocument(t *testing.T, handler operatorapi.Handler) memoir.TuningResult {
	t.Helper()
	recorder := nativeGet(t, handler, "/operator/v1/reads/"+memoir.ReadTuningGet)
	if recorder.Code != http.StatusOK {
		t.Fatalf("memoir get: %d %s", recorder.Code, recorder.Body)
	}
	var status memoir.TuningResult
	if err := json.Unmarshal(recorder.Body.Bytes(), &status); err != nil {
		t.Fatal(err)
	}
	return status
}

func TestMemoirTuningNativeSetResetAndGameplayRead(t *testing.T) {
	pool := overlayTuningPool(t)
	preserveOverlaySingleton(t, pool, "memoir_tuning")
	handler := memoirTuningHandler(t, pool)
	content := contentstore.Store{Queryer: pool}
	revision, err := content.ActiveRevision(context.Background(), pool)
	if err != nil {
		t.Fatal(err)
	}
	catalog, err := content.MemoirCatalogTx(context.Background(), pool, revision)
	if err != nil || len(catalog.Boxes) == 0 || len(catalog.Boxes[0].Rows) == 0 {
		t.Fatalf("memoir catalog unusable: %+v %v", catalog, err)
	}
	box, item := catalog.Boxes[0].ID, catalog.Boxes[0].Rows[0].Item
	status := memoirFactoryDocument(t, handler)
	_, before := overlayTuningHead(t, pool, "memoir")

	document := map[string]any{"version": 1, "box_rates": map[string]any{strconv.FormatInt(box, 10): map[string]any{strconv.FormatInt(item, 10): 1}}}
	response := overlaySet(t, handler, memoir.CommandTuningSet, status.Revision, document)
	if response.Code != http.StatusOK {
		t.Fatalf("memoir set: %d %s", response.Code, response.Body)
	}
	stored, found, err := (memoirstore.Store{}).TuningTx(context.Background(), pool)
	if err != nil || !found || stored.BoxRates[strconv.FormatInt(box, 10)][strconv.FormatInt(item, 10)] != 1 {
		t.Fatalf("memoir gameplay read found=%v err=%v tuning=%+v", found, err, stored)
	}
	if after, _ := overlayTuningHead(t, pool, "memoir"); after != before+1 {
		t.Fatalf("memoir history count %d, want %d", after, before+1)
	}

	resetRevision := status.Revision + 1
	reset := nativePost(t, handler, memoir.CommandTuningReset, nativeBody(t, nativeEnvelope{Principal: "root", Role: "root", Scope: "global", Reason: "native reset", SemanticKey: newKey(t), ExpectedRevision: &resetRevision}, map[string]any{}))
	if reset.Code != http.StatusOK {
		t.Fatalf("memoir reset: %d %s", reset.Code, reset.Body)
	}
	stored, found, err = (memoirstore.Store{}).TuningTx(context.Background(), pool)
	if err != nil || !found || len(stored.BoxRates) != 0 {
		t.Fatalf("memoir reset did not restore the factory: found=%v err=%v tuning=%+v", found, err, stored)
	}
	if after, head := overlayTuningHead(t, pool, "memoir"); after != before+2 || head != status.Revision+2 {
		t.Fatalf("memoir history count=%d head=%d", after, head)
	}
}

func itemsenergyTuningHandler(t *testing.T, pool *pg.Pool) operatorapi.Handler {
	commands := itemsenergy.TuningCommands{Store: itemsenergystore.Store{}, Content: contentstore.Store{Queryer: pool}}
	reads := itemsenergy.TuningReadService{Runner: tx.Runner{DB: pool}, Operations: operation.Factory{Clock: clock.System{}}, Store: itemsenergystore.Store{}}
	return overlayTuningHandler(t, pool, commands.Module(), commands.Handlers(), map[string]operator.ReadHandler{
		itemsenergy.ReadTuningGet:       operatorapi.ItemsEnergyTuningCurrent(reads),
		itemsenergy.ReadTuningStatus:    operatorapi.ItemsEnergyTuningCurrent(reads),
		itemsenergy.ReadTuningRevisions: operatorapi.ItemsEnergyTuningRevisions(reads),
	})
}

func TestItemsEnergyTuningNativeSetResetAndGameplayRead(t *testing.T) {
	pool := overlayTuningPool(t)
	preserveOverlaySingleton(t, pool, "items_energy_tuning")
	handler := itemsenergyTuningHandler(t, pool)
	recorder := nativeGet(t, handler, "/operator/v1/reads/"+itemsenergy.ReadTuningGet)
	if recorder.Code != http.StatusOK {
		t.Fatalf("items-energy get: %d %s", recorder.Code, recorder.Body)
	}
	var status itemsenergy.TuningResult
	if err := json.Unmarshal(recorder.Body.Bytes(), &status); err != nil {
		t.Fatal(err)
	}
	_, before := overlayTuningHead(t, pool, "itemsenergy")
	response := overlaySet(t, handler, itemsenergy.CommandTuningSet, status.Revision, map[string]any{"version": 1, "buy_energy_num": 5})
	if response.Code != http.StatusOK {
		t.Fatalf("items-energy set: %d %s", response.Code, response.Body)
	}
	stored, found, err := (itemsenergystore.Store{}).TuningTx(context.Background(), pool)
	if err != nil || !found || stored.BuyEnergyNum != 5 {
		t.Fatalf("items-energy gameplay read found=%v err=%v tuning=%+v", found, err, stored)
	}
	resetRevision := status.Revision + 1
	reset := nativePost(t, handler, itemsenergy.CommandTuningReset, nativeBody(t, nativeEnvelope{Principal: "root", Role: "root", Scope: "global", Reason: "native reset", SemanticKey: newKey(t), ExpectedRevision: &resetRevision}, map[string]any{}))
	if reset.Code != http.StatusOK {
		t.Fatalf("items-energy reset: %d %s", reset.Code, reset.Body)
	}
	stored, found, err = (itemsenergystore.Store{}).TuningTx(context.Background(), pool)
	if err != nil || !found || stored.BuyEnergyNum != 0 {
		t.Fatalf("items-energy reset did not restore the factory: found=%v err=%v tuning=%+v", found, err, stored)
	}
	if after, _ := overlayTuningHead(t, pool, "itemsenergy"); after != before+2 {
		t.Fatalf("items-energy history count %d, want %d", after, before+2)
	}
}

func mailTuningHandler(t *testing.T, pool *pg.Pool) operatorapi.Handler {
	commands := mailtuning.TuningCommands{Store: i5store.Store{}}
	reads := mailtuning.TuningReadService{Runner: tx.Runner{DB: pool}, Operations: operation.Factory{Clock: clock.System{}}, Store: i5store.Store{}}
	return overlayTuningHandler(t, pool, commands.Module(), commands.Handlers(), map[string]operator.ReadHandler{
		mailtuning.ReadTuningGet:       operatorapi.MailTuningCurrent(reads),
		mailtuning.ReadTuningStatus:    operatorapi.MailTuningCurrent(reads),
		mailtuning.ReadTuningRevisions: operatorapi.MailTuningRevisions(reads),
	})
}

func TestMailTuningNativeSetResetAndGameplayRead(t *testing.T) {
	pool := overlayTuningPool(t)
	preserveOverlaySingleton(t, pool, "mail_tuning")
	handler := mailTuningHandler(t, pool)
	recorder := nativeGet(t, handler, "/operator/v1/reads/"+mailtuning.ReadTuningGet)
	if recorder.Code != http.StatusOK {
		t.Fatalf("mail get: %d %s", recorder.Code, recorder.Body)
	}
	var status mailtuning.TuningResult
	if err := json.Unmarshal(recorder.Body.Bytes(), &status); err != nil {
		t.Fatal(err)
	}
	_, before := overlayTuningHead(t, pool, "mail")
	response := overlaySet(t, handler, mailtuning.CommandTuningSet, status.Revision, map[string]any{"version": 1, "overflow_after_login_seconds": 10, "ordinary_seconds": 20})
	if response.Code != http.StatusOK {
		t.Fatalf("mail set: %d %s", response.Code, response.Body)
	}
	stored, found, err := (i5store.Store{}).MailTuningTx(context.Background(), pool)
	if err != nil || !found || stored.OverflowAfterLoginSeconds != 10 || stored.OrdinarySeconds != 20 {
		t.Fatalf("mail gameplay read found=%v err=%v tuning=%+v", found, err, stored)
	}
	resetRevision := status.Revision + 1
	reset := nativePost(t, handler, mailtuning.CommandTuningReset, nativeBody(t, nativeEnvelope{Principal: "root", Role: "root", Scope: "global", Reason: "native reset", SemanticKey: newKey(t), ExpectedRevision: &resetRevision}, map[string]any{}))
	if reset.Code != http.StatusOK {
		t.Fatalf("mail reset: %d %s", reset.Code, reset.Body)
	}
	stored, found, err = (i5store.Store{}).MailTuningTx(context.Background(), pool)
	if err != nil || !found || stored.OverflowAfterLoginSeconds != 3600 || stored.OrdinarySeconds != 604800 {
		t.Fatalf("mail reset did not restore the seeded factory: found=%v err=%v tuning=%+v", found, err, stored)
	}
	if after, _ := overlayTuningHead(t, pool, "mail"); after != before+2 {
		t.Fatalf("mail history count %d, want %d", after, before+2)
	}
}

func socialExchangeTuningHandler(t *testing.T, pool *pg.Pool) operatorapi.Handler {
	commands := socialexchange.TuningCommands{Store: socialexchangestore.Store{}, Content: contentstore.Store{Queryer: pool}}
	reads := socialexchange.TuningReadService{Runner: tx.Runner{DB: pool}, Operations: operation.Factory{Clock: clock.System{}}, Store: socialexchangestore.Store{}}
	return overlayTuningHandler(t, pool, commands.Module(), commands.Handlers(), map[string]operator.ReadHandler{
		socialexchange.ReadTuningGet:       operatorapi.SocialExchangeTuningCurrent(reads),
		socialexchange.ReadTuningStatus:    operatorapi.SocialExchangeTuningCurrent(reads),
		socialexchange.ReadTuningRevisions: operatorapi.SocialExchangeTuningRevisions(reads),
	})
}

func TestSocialExchangeTuningNativeSetResetAndGameplayRead(t *testing.T) {
	pool := overlayTuningPool(t)
	preserveOverlaySingleton(t, pool, "social_exchange_tuning")
	handler := socialExchangeTuningHandler(t, pool)
	content := contentstore.Store{Queryer: pool}
	revision, err := content.ActiveRevision(context.Background(), pool)
	if err != nil {
		t.Fatal(err)
	}
	catalog, err := content.SocialExchangeCatalogTx(context.Background(), pool, revision)
	if err != nil || len(catalog.Products) == 0 {
		t.Fatalf("social-exchange catalog unusable: %+v %v", catalog, err)
	}
	product := catalog.Products[0]
	recorder := nativeGet(t, handler, "/operator/v1/reads/"+socialexchange.ReadTuningGet)
	if recorder.Code != http.StatusOK {
		t.Fatalf("social-exchange get: %d %s", recorder.Code, recorder.Body)
	}
	var status socialexchange.TuningResult
	if err := json.Unmarshal(recorder.Body.Bytes(), &status); err != nil {
		t.Fatal(err)
	}
	_, before := overlayTuningHead(t, pool, "socialexchange")
	document := map[string]any{"version": 1, "revision": "native-r1", "products": []any{map[string]any{"id": product.ID, "price": product.SellPrice + 1}}}
	response := overlaySet(t, handler, socialexchange.CommandTuningSet, status.Revision, document)
	if response.Code != http.StatusOK {
		t.Fatalf("social-exchange set: %d %s", response.Code, response.Body)
	}
	raw, err := (socialexchangestore.Store{}).TuningTx(context.Background(), pool)
	if err != nil || len(raw) == 0 {
		t.Fatalf("social-exchange gameplay read err=%v payload=%s", err, raw)
	}
	var stored socialexchange.TuningDocument
	if err := json.Unmarshal(raw, &stored); err != nil || stored.Revision != "native-r1" || len(stored.Products) != 1 || stored.Products[0].ID != product.ID {
		t.Fatalf("social-exchange gameplay payload=%s err=%v parsed=%+v", raw, err, stored)
	}

	resetRevision := status.Revision + 1
	reset := nativePost(t, handler, socialexchange.CommandTuningReset, nativeBody(t, nativeEnvelope{Principal: "root", Role: "root", Scope: "global", Reason: "native reset", SemanticKey: newKey(t), ExpectedRevision: &resetRevision}, map[string]any{}))
	if reset.Code != http.StatusOK {
		t.Fatalf("social-exchange reset: %d %s", reset.Code, reset.Body)
	}
	raw, err = (socialexchangestore.Store{}).TuningTx(context.Background(), pool)
	if err != nil {
		t.Fatalf("social-exchange gameplay read after reset: %v", err)
	}
	if err := json.Unmarshal(raw, &stored); err != nil || len(stored.Products) != 0 || stored.Revision != socialexchange.FactoryRevision {
		t.Fatalf("social-exchange reset payload=%s err=%v parsed=%+v", raw, err, stored)
	}
	if after, _ := overlayTuningHead(t, pool, "socialexchange"); after != before+2 {
		t.Fatalf("social-exchange history count %d, want %d", after, before+2)
	}
}

func socialInviteTuningHandler(t *testing.T, pool *pg.Pool) operatorapi.Handler {
	commands := socialinvite.TuningCommands{Store: socialinvitestore.Store{}}
	reads := socialinvite.TuningReadService{Runner: tx.Runner{DB: pool}, Operations: operation.Factory{Clock: clock.System{}}, Store: socialinvitestore.Store{}}
	return overlayTuningHandler(t, pool, commands.Module(), commands.Handlers(), map[string]operator.ReadHandler{
		socialinvite.ReadTuningGet:       operatorapi.SocialInviteTuningCurrent(reads),
		socialinvite.ReadTuningStatus:    operatorapi.SocialInviteTuningCurrent(reads),
		socialinvite.ReadTuningRevisions: operatorapi.SocialInviteTuningRevisions(reads),
	})
}

func TestSocialInviteTuningNativeSetResetAndGameplayRead(t *testing.T) {
	pool := overlayTuningPool(t)
	preserveOverlaySingleton(t, pool, "social_invite_tuning")
	handler := socialInviteTuningHandler(t, pool)
	recorder := nativeGet(t, handler, "/operator/v1/reads/"+socialinvite.ReadTuningGet)
	if recorder.Code != http.StatusOK {
		t.Fatalf("social-invite get: %d %s", recorder.Code, recorder.Body)
	}
	var status socialinvite.TuningResult
	if err := json.Unmarshal(recorder.Body.Bytes(), &status); err != nil {
		t.Fatal(err)
	}
	_, before := overlayTuningHead(t, pool, "socialinvite")
	response := overlaySet(t, handler, socialinvite.CommandTuningSet, status.Revision, map[string]any{"version": 1, "revision": "native-r1", "invitation_off": true})
	if response.Code != http.StatusOK {
		t.Fatalf("social-invite set: %d %s", response.Code, response.Body)
	}
	raw, err := (socialinvitestore.Store{}).TuningTx(context.Background(), pool)
	if err != nil || len(raw) == 0 {
		t.Fatalf("social-invite gameplay read err=%v payload=%s", err, raw)
	}
	var stored socialinvite.TuningDocument
	if err := json.Unmarshal(raw, &stored); err != nil || !stored.InvitationOff || stored.Revision != "native-r1" {
		t.Fatalf("social-invite gameplay payload=%s err=%v parsed=%+v", raw, err, stored)
	}
	resetRevision := status.Revision + 1
	reset := nativePost(t, handler, socialinvite.CommandTuningReset, nativeBody(t, nativeEnvelope{Principal: "root", Role: "root", Scope: "global", Reason: "native reset", SemanticKey: newKey(t), ExpectedRevision: &resetRevision}, map[string]any{}))
	if reset.Code != http.StatusOK {
		t.Fatalf("social-invite reset: %d %s", reset.Code, reset.Body)
	}
	raw, err = (socialinvitestore.Store{}).TuningTx(context.Background(), pool)
	if err != nil {
		t.Fatalf("social-invite gameplay read after reset: %v", err)
	}
	if err := json.Unmarshal(raw, &stored); err != nil || stored.InvitationOff || stored.Revision != socialinvite.FactoryRevision {
		t.Fatalf("social-invite reset payload=%s err=%v parsed=%+v", raw, err, stored)
	}
	if after, _ := overlayTuningHead(t, pool, "socialinvite"); after != before+2 {
		t.Fatalf("social-invite history count %d, want %d", after, before+2)
	}
}
