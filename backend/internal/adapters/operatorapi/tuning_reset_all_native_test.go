//go:build postgres

package operatorapi_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"testing"
	"time"

	"gxb.local/backend/v2/internal/adapters/operatorapi"
	pg "gxb.local/backend/v2/internal/adapters/postgres"
	"gxb.local/backend/v2/internal/adapters/postgres/campaigndropstore"
	"gxb.local/backend/v2/internal/adapters/postgres/combatstore"
	"gxb.local/backend/v2/internal/adapters/postgres/commerceprivilegestore"
	"gxb.local/backend/v2/internal/adapters/postgres/contentstore"
	"gxb.local/backend/v2/internal/adapters/postgres/i5store"
	"gxb.local/backend/v2/internal/adapters/postgres/itemsenergystore"
	"gxb.local/backend/v2/internal/adapters/postgres/memoirstore"
	"gxb.local/backend/v2/internal/adapters/postgres/operatorstore"
	"gxb.local/backend/v2/internal/adapters/postgres/shopstore"
	"gxb.local/backend/v2/internal/adapters/postgres/skinshopstore"
	"gxb.local/backend/v2/internal/adapters/postgres/socialexchangestore"
	"gxb.local/backend/v2/internal/adapters/postgres/socialinvitestore"
	"gxb.local/backend/v2/internal/adapters/postgres/summonstore"
	"gxb.local/backend/v2/internal/adapters/postgres/topfloorstore"
	appcampaigndrop "gxb.local/backend/v2/internal/application/campaigndrop"
	appcombat "gxb.local/backend/v2/internal/application/combat"
	appcommerce "gxb.local/backend/v2/internal/application/commerceprivilege"
	appmailtuning "gxb.local/backend/v2/internal/application/i5/mailtuning"
	appitemsenergy "gxb.local/backend/v2/internal/application/itemsenergy"
	appmemoir "gxb.local/backend/v2/internal/application/memoir"
	"gxb.local/backend/v2/internal/application/operator"
	appshop "gxb.local/backend/v2/internal/application/shop"
	appskinshop "gxb.local/backend/v2/internal/application/skinshop"
	socialexchange "gxb.local/backend/v2/internal/application/socialexchange"
	socialinvite "gxb.local/backend/v2/internal/application/socialinvite"
	appsummon "gxb.local/backend/v2/internal/application/summon"
	apptopfloortuning "gxb.local/backend/v2/internal/application/topfloortuning"
	"gxb.local/backend/v2/internal/foundation/clock"
	"gxb.local/backend/v2/internal/foundation/tx"
)

func tuningResetAllPool(t *testing.T) *pg.Pool {
	t.Helper()
	dsn := os.Getenv("GXB_I7B6A_DSN")
	if dsn == "" {
		dsn = os.Getenv("GXB_T0006_DSN")
	}
	if dsn == "" {
		t.Skip("GXB_I7B6A_DSN or GXB_T0006_DSN required (ops/testing/fresh_db.sh tuning_reset_all)")
	}
	pool, err := pg.Open(context.Background(), dsn, pg.PoolSettings{MaxConns: 4, MaxConnLifetime: time.Hour, MaxConnIdleTime: time.Minute, HealthCheckPeriod: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	for _, table := range []string{"shop_tuning", "summon_tuning", "mail_tuning", "memoir_tuning", "items_energy_tuning", "social_exchange_tuning", "social_invite_tuning", "commerce_recharge_tuning", "skinshop_tuning", "campaign_drop_tuning"} {
		preserveOverlaySingleton(t, pool, table)
	}
	return pool
}

// tuningResetAllHandler composes the tuning module and tuning.reset_all the
// way cmd/gxb-api/main_postgres.go does, with the owners' reads in place.
func tuningResetAllHandler(t *testing.T, pool *pg.Pool) operatorapi.Handler {
	t.Helper()
	content := contentstore.Store{Queryer: pool}
	combatCommands := appcombat.RouteCommands{Store: combatstore.Store{}}
	rechargeCommands := appcommerce.RechargeCommands{Store: commerceprivilegestore.Store{}}
	shopCommands := appshop.TuningCommands{Store: shopstore.Store{}, Content: content}
	skinshopCommands := appskinshop.TuningCommands{Store: skinshopstore.Store{}}
	summonCommands := appsummon.TuningCommands{Store: summonstore.Store{}, Content: content}
	memoirCommands := appmemoir.TuningCommands{Store: memoirstore.Store{}, Content: content}
	itemsenergyCommands := appitemsenergy.TuningCommands{Store: itemsenergystore.Store{}, Content: content}
	mailCommands := appmailtuning.TuningCommands{Store: i5store.Store{}}
	socialexchangeCommands := socialexchange.TuningCommands{Store: socialexchangestore.Store{}, Content: content}
	socialinviteCommands := socialinvite.TuningCommands{Store: socialinvitestore.Store{}}
	topfloorCommands := apptopfloortuning.TuningCommands{Store: topfloorstore.Store{}}
	campaignDropCommands := appcampaigndrop.TuningCommands{Store: campaigndropstore.Store{}}
	handlers := combatCommands.Handlers()
	for _, overlay := range []map[string]operator.Handler{rechargeCommands.Handlers(), shopCommands.Handlers(), skinshopCommands.Handlers(), summonCommands.Handlers(), memoirCommands.Handlers(), itemsenergyCommands.Handlers(), mailCommands.Handlers(), socialexchangeCommands.Handlers(), socialinviteCommands.Handlers(), topfloorCommands.Handlers(), campaignDropCommands.Handlers()} {
		for name, handler := range overlay {
			handlers[name] = handler
		}
	}

	runner := tx.Runner{DB: pool}
	revisionReaders := map[string]operator.TuningRevisionReader{
		"combat_route":   tuningNativeRevisionReader(combatstore.Store{}.RouteTuningCurrentTx, func(current appcombat.RouteTuningRevision) int64 { return current.Revision }),
		"recharge":       tuningNativeRevisionReader(commerceprivilegestore.Store{}.RechargeTuningCurrentTx, func(current appcommerce.RechargeTuningRevision) int64 { return current.Revision }),
		"shop":           tuningNativeRevisionReader(shopstore.Store{}.TuningRevisionCurrentTx, func(current appshop.TuningRevision) int64 { return current.Revision }),
		"skinshop":       tuningNativeRevisionReader(skinshopstore.Store{}.TuningCurrentTx, func(current appskinshop.TuningRevision) int64 { return current.Revision }),
		"summon":         tuningNativeRevisionReader(summonstore.Store{}.TuningRevisionCurrentTx, func(current appsummon.TuningRevision) int64 { return current.Revision }),
		"memoir":         tuningNativeRevisionReader(memoirstore.Store{}.TuningRevisionCurrentTx, func(current appmemoir.TuningRevision) int64 { return current.Revision }),
		"itemsenergy":    tuningNativeRevisionReader(itemsenergystore.Store{}.TuningRevisionCurrentTx, func(current appitemsenergy.TuningRevision) int64 { return current.Revision }),
		"mail":           tuningNativeRevisionReader(i5store.Store{}.MailTuningRevisionCurrentTx, func(current appmailtuning.TuningRevision) int64 { return current.Revision }),
		"socialexchange": tuningNativeRevisionReader(socialexchangestore.Store{}.TuningRevisionCurrentTx, func(current socialexchange.TuningRevision) int64 { return current.Revision }),
		"socialinvite":   tuningNativeRevisionReader(socialinvitestore.Store{}.TuningRevisionCurrentTx, func(current socialinvite.TuningRevision) int64 { return current.Revision }),
		"topfloor":       tuningNativeRevisionReader(topfloorstore.Store{}.TuningRevisionCurrentTx, func(current apptopfloortuning.TuningRevision) int64 { return current.Revision }),
		"campaigndrop":   tuningNativeRevisionReader(campaigndropstore.Store{}.TuningCurrentTx, func(current appcampaigndrop.TuningRevision) int64 { return current.Revision }),
	}
	resetAll, err := operator.NewTuningResetAll(handlers, revisionReaders, nil)
	if err != nil {
		t.Fatal(err)
	}
	for name, handler := range resetAll.Handlers() {
		handlers[name] = handler
	}
	module := operator.MergeModules([]operator.Module{resetAll.Module()}, []operator.Module{combatCommands.Module(), rechargeCommands.Module(), shopCommands.Module(), skinshopCommands.Module(), summonCommands.Module(), memoirCommands.Module(), itemsenergyCommands.Module(), mailCommands.Module(), socialexchangeCommands.Module(), socialinviteCommands.Module(), topfloorCommands.Module(), campaignDropCommands.Module()})[0]
	module, err = module.BindCommands(handlers)
	if err != nil {
		t.Fatal(err)
	}
	readHandlers := map[string]operator.ReadHandler{}
	for _, read := range module.Reads {
		readHandlers[read.Name] = func(context.Context, url.Values) (any, error) { return nil, nil }
	}
	module, err = module.BindReads(readHandlers)
	if err != nil {
		t.Fatal(err)
	}
	registry, err := operator.NewRegistry(module)
	if err != nil {
		t.Fatal(err)
	}
	bus := operator.Bus{Runner: runner, Clock: clock.System{}, Store: operatorstore.Store{}, Handlers: registry.Handlers()}
	return operatorapi.Handler{Bus: bus, Token: "secret", Reads: registry.Reads(), Modules: registry.Modules()}
}

func tuningResetAllReply(t *testing.T, body []byte) (operator.TuningResetAllResult, bool) {
	t.Helper()
	var reply struct {
		State    string                        `json:"state"`
		Result   operator.TuningResetAllResult `json:"result"`
		Replayed bool                          `json:"replayed"`
	}
	if err := json.Unmarshal(body, &reply); err != nil {
		t.Fatal(err)
	}
	if reply.State != operator.StateApplied {
		t.Fatalf("state = %q", reply.State)
	}
	return reply.Result, reply.Replayed
}

func tuningResetAllRow(t *testing.T, result operator.TuningResetAllResult, overlay string) operator.TuningResetAllOverlayResult {
	t.Helper()
	for _, row := range result.Overlays {
		if row.Overlay == overlay {
			return row
		}
	}
	t.Fatalf("the reply has no %q row: %+v", overlay, result)
	return operator.TuningResetAllOverlayResult{}
}

func TestTuningResetAllResetsEveryOverlayAndLimitsOnly(t *testing.T) {
	pool := tuningResetAllPool(t)
	handler := tuningResetAllHandler(t, pool)
	ctx := context.Background()

	shopHead := tuningHistoryHead(t, pool, "shop")
	shopSet := nativePost(t, handler, appshop.CommandTuningSet, nativeBody(t, nativeEnvelope{Principal: "root", Role: "root", Scope: "global", Reason: "native shop set", SemanticKey: newKey(t), ExpectedRevision: &shopHead}, map[string]any{"revision": 1, "rows": []any{map[string]any{"shop_type": 1, "index": 2, "sell_price": int64(100)}}}))
	if shopSet.Code != http.StatusOK {
		t.Fatalf("shop set: %d %s", shopSet.Code, shopSet.Body)
	}
	mailHead := tuningHistoryHead(t, pool, "mail")
	mailSet := nativePost(t, handler, appmailtuning.CommandTuningSet, nativeBody(t, nativeEnvelope{Principal: "root", Role: "root", Scope: "global", Reason: "native mail set", SemanticKey: newKey(t), ExpectedRevision: &mailHead}, map[string]any{"version": 1, "overflow_after_login_seconds": 11}))
	if mailSet.Code != http.StatusOK {
		t.Fatalf("mail set: %d %s", mailSet.Code, mailSet.Body)
	}
	campaignDropHead := tuningHistoryHead(t, pool, "campaigndrop")
	campaignDropSet := nativePost(t, handler, appcampaigndrop.CommandTuningSet, nativeBody(t, nativeEnvelope{Principal: "root", Role: "root", Scope: "global", Reason: "native campaign drop set", SemanticKey: newKey(t), ExpectedRevision: &campaignDropHead}, map[string]any{"version": 1, "rows": []any{map[string]any{"scope": "normal", "item_kinds": []int64{}, "multiplier": int64(3)}}}))
	if campaignDropSet.Code != http.StatusOK {
		t.Fatalf("campaign drop set: %d %s", campaignDropSet.Code, campaignDropSet.Body)
	}

	shopBefore := tuningHistoryHead(t, pool, "shop")
	mailBefore := tuningHistoryHead(t, pool, "mail")
	resetKey := newKey(t)
	resetPayload := nativeBody(t, nativeEnvelope{Principal: "root", Role: "root", Scope: "global", Reason: "native reset all", SemanticKey: resetKey}, map[string]any{"confirm": operator.TuningResetAllConfirmation})
	reset := nativePost(t, handler, operator.CommandTuningResetAll, resetPayload)
	if reset.Code != http.StatusOK {
		t.Fatalf("reset all: %d %s", reset.Code, reset.Body)
	}
	result, replayed := tuningResetAllReply(t, reset.Body.Bytes())
	if replayed || result.OverlaysReset != 12 || len(result.Overlays) != 12 {
		t.Fatalf("reset all result = %+v replayed=%v", result, replayed)
	}
	shopRow := tuningResetAllRow(t, result, "shop")
	if shopRow.RevisionBefore != shopBefore || shopRow.RevisionAfter != shopBefore+1 || shopRow.Command != appshop.CommandTuningReset {
		t.Fatalf("shop row = %+v", shopRow)
	}
	mailRow := tuningResetAllRow(t, result, "mail")
	if mailRow.RevisionBefore != mailBefore || mailRow.RevisionAfter != mailBefore+1 || mailRow.Command != appmailtuning.CommandTuningReset {
		t.Fatalf("mail row = %+v", mailRow)
	}
	shopDocument, found, err := (shopstore.Store{}).TuningTx(ctx, pool)
	if err != nil || !found || len(shopDocument.Rows) != 0 || len(shopDocument.Refreshes) != 0 {
		t.Fatalf("shop overlay found=%v err=%v document=%+v", found, err, shopDocument)
	}
	mailDocument, found, err := (i5store.Store{}).MailTuningTx(ctx, pool)
	if err != nil || !found || mailDocument != appmailtuning.FactoryTuning() {
		t.Fatalf("mail overlay found=%v err=%v document=%+v", found, err, mailDocument)
	}
	campaignDropDocument, found, err := (campaigndropstore.Store{}).TuningCurrentTx(ctx, pool, false)
	if err != nil || !found || len(campaignDropDocument.Document.Rows) != 0 {
		t.Fatalf("campaign drop overlay found=%v err=%v document=%+v", found, err, campaignDropDocument.Document)
	}

	shopHead = tuningHistoryHead(t, pool, "shop")
	shopSet = nativePost(t, handler, appshop.CommandTuningSet, nativeBody(t, nativeEnvelope{Principal: "root", Role: "root", Scope: "global", Reason: "native shop set again", SemanticKey: newKey(t), ExpectedRevision: &shopHead}, map[string]any{"revision": 1, "rows": []any{map[string]any{"shop_type": 1, "index": 2, "sell_price": int64(100)}}}))
	if shopSet.Code != http.StatusOK {
		t.Fatalf("second shop set: %d %s", shopSet.Code, shopSet.Body)
	}
	mailHead = tuningHistoryHead(t, pool, "mail")
	mailSet = nativePost(t, handler, appmailtuning.CommandTuningSet, nativeBody(t, nativeEnvelope{Principal: "root", Role: "root", Scope: "global", Reason: "native mail set again", SemanticKey: newKey(t), ExpectedRevision: &mailHead}, map[string]any{"version": 1, "overflow_after_login_seconds": 11}))
	if mailSet.Code != http.StatusOK {
		t.Fatalf("second mail set: %d %s", mailSet.Code, mailSet.Body)
	}
	shopBefore = tuningHistoryHead(t, pool, "shop")
	mailBefore = tuningHistoryHead(t, pool, "mail")
	only := nativePost(t, handler, operator.CommandTuningResetAll, nativeBody(t, nativeEnvelope{Principal: "root", Role: "root", Scope: "global", Reason: "native reset shop only", SemanticKey: newKey(t)}, map[string]any{"confirm": operator.TuningResetAllConfirmation, "only": []string{"shop"}}))
	if only.Code != http.StatusOK {
		t.Fatalf("reset shop only: %d %s", only.Code, only.Body)
	}
	onlyResult, _ := tuningResetAllReply(t, only.Body.Bytes())
	if onlyResult.OverlaysReset != 1 || onlyResult.Overlays[0].Overlay != "shop" {
		t.Fatalf("only result = %+v", onlyResult)
	}
	if tuningHistoryHead(t, pool, "shop") != shopBefore+1 {
		t.Fatal("the only=[shop] reset did not write the shop revision")
	}
	if tuningHistoryHead(t, pool, "mail") != mailBefore {
		t.Fatal("the only=[shop] reset touched the mail overlay")
	}
	shopDocument, found, err = (shopstore.Store{}).TuningTx(ctx, pool)
	if err != nil || !found || len(shopDocument.Rows) != 0 {
		t.Fatalf("shop overlay after only reset found=%v err=%v document=%+v", found, err, shopDocument)
	}
	mailDocument, found, err = (i5store.Store{}).MailTuningTx(ctx, pool)
	if err != nil || !found || mailDocument.OverflowAfterLoginSeconds != 11 {
		t.Fatalf("mail overlay after only reset found=%v err=%v document=%+v", found, err, mailDocument)
	}

	shopHead = tuningHistoryHead(t, pool, "shop")
	mailHead = tuningHistoryHead(t, pool, "mail")
	replay := nativePost(t, handler, operator.CommandTuningResetAll, resetPayload)
	if replay.Code != http.StatusOK {
		t.Fatalf("replay: %d %s", replay.Code, replay.Body)
	}
	replayedResult, replayed := tuningResetAllReply(t, replay.Body.Bytes())
	if !replayed || replayedResult.OverlaysReset != result.OverlaysReset {
		t.Fatalf("replay result = %+v replayed=%v", replayedResult, replayed)
	}
	if tuningHistoryHead(t, pool, "shop") != shopHead || tuningHistoryHead(t, pool, "mail") != mailHead {
		t.Fatal("a replay wrote a tuning revision")
	}
}

func tuningNativeRevisionReader[Revision any](read func(context.Context, tx.Queryer, bool) (Revision, bool, error), revision func(Revision) int64) operator.TuningRevisionReader {
	return func(ctx context.Context, queryer tx.Queryer) (int64, error) {
		current, found, readErr := read(ctx, queryer, false)
		if readErr != nil {
			return 0, readErr
		}
		if !found {
			return 0, operator.ErrUnavailable
		}
		return revision(current), nil
	}
}
