//go:build postgres

package operatorapi_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"testing"

	"gxb.local/backend/v2/internal/adapters/operatorapi"
	pg "gxb.local/backend/v2/internal/adapters/postgres"
	"gxb.local/backend/v2/internal/adapters/postgres/combatstore"
	"gxb.local/backend/v2/internal/adapters/postgres/commerceprivilegestore"
	"gxb.local/backend/v2/internal/adapters/postgres/contentstore"
	"gxb.local/backend/v2/internal/adapters/postgres/i5store"
	"gxb.local/backend/v2/internal/adapters/postgres/itemsenergystore"
	"gxb.local/backend/v2/internal/adapters/postgres/memoirstore"
	"gxb.local/backend/v2/internal/adapters/postgres/operatorstore"
	"gxb.local/backend/v2/internal/adapters/postgres/shopstore"
	"gxb.local/backend/v2/internal/adapters/postgres/socialexchangestore"
	"gxb.local/backend/v2/internal/adapters/postgres/socialinvitestore"
	"gxb.local/backend/v2/internal/adapters/postgres/summonstore"
	"gxb.local/backend/v2/internal/adapters/postgres/topfloorstore"
	appcombat "gxb.local/backend/v2/internal/application/combat"
	appcommerce "gxb.local/backend/v2/internal/application/commerceprivilege"
	appmailtuning "gxb.local/backend/v2/internal/application/i5/mailtuning"
	appitemsenergy "gxb.local/backend/v2/internal/application/itemsenergy"
	appmemoir "gxb.local/backend/v2/internal/application/memoir"
	"gxb.local/backend/v2/internal/application/operator"
	appshop "gxb.local/backend/v2/internal/application/shop"
	socialexchange "gxb.local/backend/v2/internal/application/socialexchange"
	socialinvite "gxb.local/backend/v2/internal/application/socialinvite"
	appsummon "gxb.local/backend/v2/internal/application/summon"
	apptopfloortuning "gxb.local/backend/v2/internal/application/topfloortuning"
	"gxb.local/backend/v2/internal/foundation/clock"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// mergedTuningHandler composes the tuning module exactly as
// cmd/gxb-api/main_postgres.go does: combat's route commands plus the recharge,
// shop and summon overlays on one module.
func mergedTuningHandler(t *testing.T, pool *pg.Pool) operatorapi.Handler {
	t.Helper()
	content := contentstore.Store{Queryer: pool}
	combatCommands := appcombat.RouteCommands{Store: combatstore.Store{}}
	rechargeCommands := appcommerce.RechargeCommands{Store: commerceprivilegestore.Store{}}
	shopCommands := appshop.TuningCommands{Store: shopstore.Store{}, Content: content}
	summonCommands := appsummon.TuningCommands{Store: summonstore.Store{}, Content: content}
	memoirCommands := appmemoir.TuningCommands{Store: memoirstore.Store{}, Content: content}
	itemsenergyCommands := appitemsenergy.TuningCommands{Store: itemsenergystore.Store{}, Content: content}
	mailCommands := appmailtuning.TuningCommands{Store: i5store.Store{}}
	socialexchangeCommands := socialexchange.TuningCommands{Store: socialexchangestore.Store{}, Content: content}
	socialinviteCommands := socialinvite.TuningCommands{Store: socialinvitestore.Store{}}
	topfloorCommands := apptopfloortuning.TuningCommands{Store: topfloorstore.Store{}}
	handlers := combatCommands.Handlers()
	for _, overlay := range []map[string]operator.Handler{rechargeCommands.Handlers(), shopCommands.Handlers(), summonCommands.Handlers(), memoirCommands.Handlers(), itemsenergyCommands.Handlers(), mailCommands.Handlers(), socialexchangeCommands.Handlers(), socialinviteCommands.Handlers(), topfloorCommands.Handlers()} {
		for name, handler := range overlay {
			handlers[name] = handler
		}
	}
	module := operator.MergeModules([]operator.Module{combatCommands.Module()}, []operator.Module{rechargeCommands.Module(), shopCommands.Module(), summonCommands.Module(), memoirCommands.Module(), itemsenergyCommands.Module(), mailCommands.Module(), socialexchangeCommands.Module(), socialinviteCommands.Module(), topfloorCommands.Module()})[0]
	module, err := module.BindCommands(handlers)
	if err != nil {
		t.Fatal(err)
	}
	reads := map[string]operator.ReadHandler{}
	for _, read := range module.Reads {
		reads[read.Name] = func(context.Context, url.Values) (any, error) { return nil, nil }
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

func tuningHistoryHead(t *testing.T, pool *pg.Pool, overlay string) int64 {
	t.Helper()
	var head int64
	if err := pool.Raw().QueryRow(context.Background(), `SELECT max(revision) FROM operator_tuning_history WHERE overlay=$1`, overlay).Scan(&head); err != nil {
		t.Fatalf("history head %s: %v", overlay, err)
	}
	return head
}

func TestShopTuningMergedProductionModuleCarriesEveryOverlay(t *testing.T) {
	pool := shopTuningPool(t)
	preserveOverlaySingleton(t, pool, "shop_tuning")
	preserveOverlaySingleton(t, pool, "summon_tuning")
	preserveOverlaySingleton(t, pool, "mail_tuning")
	handler := mergedTuningHandler(t, pool)
	t.Cleanup(func() {
		shopHead := tuningHistoryHead(t, pool, "shop")
		nativePost(t, handler, appshop.CommandTuningReset, nativeBody(t, nativeEnvelope{Principal: "root", Role: "root", Scope: "global", Reason: "cleanup", SemanticKey: newKey(t), ExpectedRevision: &shopHead}, map[string]any{}))
		summonHead := tuningHistoryHead(t, pool, "summon")
		nativePost(t, handler, appsummon.CommandTuningReset, nativeBody(t, nativeEnvelope{Principal: "root", Role: "root", Scope: "global", Reason: "cleanup", SemanticKey: newKey(t), ExpectedRevision: &summonHead}, map[string]any{}))
		mailHead := tuningHistoryHead(t, pool, "mail")
		nativePost(t, handler, appmailtuning.CommandTuningReset, nativeBody(t, nativeEnvelope{Principal: "root", Role: "root", Scope: "global", Reason: "cleanup", SemanticKey: newKey(t), ExpectedRevision: &mailHead}, map[string]any{}))
	})

	recorder := nativeGet(t, handler, "/operator/v1/modules")
	if recorder.Code != http.StatusOK {
		t.Fatalf("modules: %d %s", recorder.Code, recorder.Body)
	}
	var catalogue struct {
		Modules []operator.Module `json:"modules"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &catalogue); err != nil {
		t.Fatal(err)
	}
	commands := map[string]bool{}
	for _, module := range catalogue.Modules {
		if module.ID != "tuning" {
			continue
		}
		for _, command := range module.Commands {
			commands[command.Name] = true
		}
	}
	for _, name := range []string{
		appcommerce.CommandRechargeSet, appcommerce.CommandRechargeRestore, appcommerce.CommandRechargeReset,
		appshop.CommandTuningSet, appshop.CommandTuningRestore, appshop.CommandTuningReset,
		appsummon.CommandTuningSet, appsummon.CommandTuningRestore, appsummon.CommandTuningReset,
		appmemoir.CommandTuningSet, appmemoir.CommandTuningRestore, appmemoir.CommandTuningReset,
		appitemsenergy.CommandTuningSet, appitemsenergy.CommandTuningRestore, appitemsenergy.CommandTuningReset,
		appmailtuning.CommandTuningSet, appmailtuning.CommandTuningRestore, appmailtuning.CommandTuningReset,
		socialexchange.CommandTuningSet, socialexchange.CommandTuningRestore, socialexchange.CommandTuningReset,
		socialinvite.CommandTuningSet, socialinvite.CommandTuningRestore, socialinvite.CommandTuningReset,
		apptopfloortuning.CommandTuningSet, apptopfloortuning.CommandTuningRestore, apptopfloortuning.CommandTuningReset,
	} {
		if !commands[name] {
			t.Fatalf("the merged tuning module lost %q", name)
		}
	}

	shopRevision := tuningHistoryHead(t, pool, "shop")
	shopSet := nativePost(t, handler, appshop.CommandTuningSet, nativeBody(t, nativeEnvelope{Principal: "root", Role: "root", Scope: "global", Reason: "merged shop set", SemanticKey: newKey(t), ExpectedRevision: &shopRevision}, map[string]any{"revision": 1, "rows": []any{map[string]any{"shop_type": 1, "index": 2, "sell_price": int64(100)}}}))
	if shopSet.Code != http.StatusOK {
		t.Fatalf("merged shop set: %d %s", shopSet.Code, shopSet.Body)
	}
	shopDocument, found, err := (shopstore.Store{}).TuningTx(context.Background(), pool)
	if err != nil || !found || len(shopDocument.Rows) != 1 || shopDocument.Rows[0].SellPrice == nil || *shopDocument.Rows[0].SellPrice != 100 {
		t.Fatalf("merged shop overlay found=%v err=%v document=%+v", found, err, shopDocument)
	}

	summonRevision := tuningHistoryHead(t, pool, "summon")
	summonSet := nativePost(t, handler, appsummon.CommandTuningSet, nativeBody(t, nativeEnvelope{Principal: "root", Role: "root", Scope: "global", Reason: "merged summon set", SemanticKey: newKey(t), ExpectedRevision: &summonRevision}, map[string]any{"version": 1, "small_super_chance_per_10000": int64(5000), "partner_id": int64(10001001)}))
	if summonSet.Code != http.StatusOK {
		t.Fatalf("merged summon set: %d %s", summonSet.Code, summonSet.Body)
	}
	summonDocument, found, err := (summonstore.Store{}).TuningTx(context.Background(), pool)
	if err != nil || !found || summonDocument.SmallSuperChance != 5000 || summonDocument.Partner != 10001001 {
		t.Fatalf("merged summon overlay found=%v err=%v document=%+v", found, err, summonDocument)
	}

	mailRevision := tuningHistoryHead(t, pool, "mail")
	mailSet := nativePost(t, handler, appmailtuning.CommandTuningSet, nativeBody(t, nativeEnvelope{Principal: "root", Role: "root", Scope: "global", Reason: "merged mail set", SemanticKey: newKey(t), ExpectedRevision: &mailRevision}, map[string]any{"version": 1, "overflow_after_login_seconds": 11}))
	if mailSet.Code != http.StatusOK {
		t.Fatalf("merged mail set: %d %s", mailSet.Code, mailSet.Body)
	}
	mailDocument, found, err := (i5store.Store{}).MailTuningTx(context.Background(), pool)
	if err != nil || !found || mailDocument.OverflowAfterLoginSeconds != 11 {
		t.Fatalf("merged mail overlay found=%v err=%v document=%+v", found, err, mailDocument)
	}
}
