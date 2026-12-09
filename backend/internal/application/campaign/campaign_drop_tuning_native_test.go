//go:build postgres

package campaign

import (
	"context"
	"encoding/json"
	"os"
	"testing"
	"time"

	pg "gxb.local/backend/v2/internal/adapters/postgres"
	"gxb.local/backend/v2/internal/adapters/postgres/campaigndropstore"
	"gxb.local/backend/v2/internal/adapters/postgres/contentstore"
	"gxb.local/backend/v2/internal/adapters/postgres/eventstore"
	"gxb.local/backend/v2/internal/adapters/postgres/operatorstore"
	appcampaigndrop "gxb.local/backend/v2/internal/application/campaigndrop"
	appevents "gxb.local/backend/v2/internal/application/events"
	"gxb.local/backend/v2/internal/application/operator"
	d "gxb.local/backend/v2/internal/domain/campaign"
	domainevents "gxb.local/backend/v2/internal/domain/events"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/domain/modes"
	"gxb.local/backend/v2/internal/foundation/clock"
	"gxb.local/backend/v2/internal/foundation/tx"
)

func campaignDropTuningPool(t *testing.T) *pg.Pool {
	t.Helper()
	dsn := os.Getenv("GXB_T0109_DSN")
	if dsn == "" {
		dsn = os.Getenv("GXB_POSTGRES_DSN")
	}
	if dsn == "" {
		dsn = os.Getenv("GXB_I7B6A_DSN")
	}
	if dsn == "" {
		t.Skip("GXB_T0109_DSN, GXB_POSTGRES_DSN or GXB_I7B6A_DSN required (ops/testing/fresh_db.sh campaign_drop)")
	}
	pool, err := pg.Open(context.Background(), dsn, pg.PoolSettings{MaxConns: 8, MaxConnLifetime: time.Hour, MaxConnIdleTime: time.Minute, HealthCheckPeriod: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

// campaignDropTuningHooks mirrors the production composition: the event hooks
// and one synthetic campaign.drop_multiplier hook per overlay row, both read in
// the campaign transaction.
type campaignDropTuningHooks struct{ Events appevents.Service }

func (hooks campaignDropTuningHooks) DropHooksTx(ctx context.Context, q tx.Queryer, server int64, at time.Time) ([]DropHook, error) {
	active, err := hooks.Events.ActiveModifiers(ctx, q, server, at, domainevents.HookCampaignDropMultiplier)
	if err != nil {
		return nil, err
	}
	decoded := make([]DropHook, 0, len(active))
	for _, payload := range active {
		var hook domainevents.Hook
		if err := json.Unmarshal(payload, &hook); err != nil {
			return nil, err
		}
		decoded = append(decoded, DropHook{Scope: hook.Scope, ItemKinds: hook.ItemKinds, Multiplier: hook.Multiplier})
	}
	current, found, err := (campaigndropstore.Store{}).TuningCurrentTx(ctx, q, false)
	if err != nil {
		return nil, err
	}
	if !found || current.Document.Validate() != nil {
		return decoded, nil
	}
	for _, row := range current.Document.Rows {
		decoded = append(decoded, DropHook{Scope: row.Scope, ItemKinds: row.ItemKinds, Multiplier: row.Multiplier})
	}
	return decoded, nil
}

func campaignDropTuningBus(t *testing.T, pool *pg.Pool) operator.Bus {
	t.Helper()
	return operator.Bus{Runner: tx.Runner{DB: pool}, Clock: clock.System{}, Store: operatorstore.Store{}, Handlers: appcampaigndrop.TuningCommands{Store: campaigndropstore.Store{}}.Handlers()}
}

func campaignDropTuningHead(t *testing.T, pool *pg.Pool) int64 {
	t.Helper()
	var head int64
	if err := pool.Raw().QueryRow(context.Background(), `SELECT max(revision) FROM operator_tuning_history WHERE overlay='campaigndrop'`).Scan(&head); err != nil {
		t.Fatalf("history head: %v", err)
	}
	return head
}

func assertCampaignDropFactor(t *testing.T, baseline, actual map[int64]int64, factor int64) {
	t.Helper()
	if len(actual) != len(baseline) {
		t.Fatalf("actual %v and baseline %v hold different items", actual, baseline)
	}
	for itemID, base := range baseline {
		if actual[itemID] != base*factor {
			t.Fatalf("item %d = %d, want baseline %d x %d", itemID, actual[itemID], base, factor)
		}
	}
}

// TestCampaignDropTuningOverlayNative sets a Normal overlay row that multiplies
// every kind by 3, then proves a repeat clear scales, a first clear does not,
// and reset returns the source counts.
func TestCampaignDropTuningOverlayNative(t *testing.T) {
	pool := campaignDropTuningPool(t)
	ctx := context.Background()
	store := contentstore.Store{}
	revision, err := store.ActiveRevision(ctx, pool)
	if err != nil {
		t.Fatal(err)
	}
	catalog, err := store.CampaignCatalogTx(ctx, pool, revision)
	if err != nil {
		t.Fatal(err)
	}
	normal, found := catalog.Node(e2NormalNode)
	if !found || normal.Type != d.Normal {
		t.Fatalf("normal node: %+v %v", normal, found)
	}
	at := time.Now().UTC()
	actor := identity.ActorContext{PlayerID: 1950123, LogicalServerID: 1}
	mode := Mode{Content: store, Awakening: e2Awakening{}, Drops: campaignDropTuningHooks{Events: appevents.Service{Store: eventstore.Store{}}}, Combat: &e2Combat{seed: [32]byte{7}}}
	view := view{catalog: catalog, revision: revision, superOpen: true, day: modes.Day(at)}
	repeat := d.Record{Progress: d.Progress{Nodes: map[int64]d.NodeState{normal.ID: {CampaignID: normal.ID, Star: 2}}}}
	first := d.Record{Progress: d.Progress{Nodes: map[int64]d.NodeState{}}}

	baselineRepeat := e2ItemCounts(e2Start(t, pool, mode, actor, view, normal, repeat, at))
	baselineFirst := e2ItemCounts(e2Start(t, pool, mode, actor, view, normal, first, at))

	bus := campaignDropTuningBus(t, pool)
	setRevision := campaignDropTuningHead(t, pool)
	e2Execute(t, bus, e2Command(t, appcampaigndrop.CommandTuningSet, &setRevision, map[string]any{"version": 1, "rows": []any{map[string]any{"scope": "normal", "item_kinds": []int64{}, "multiplier": int64(3)}}}))

	scaled := e2ItemCounts(e2Start(t, pool, mode, actor, view, normal, repeat, at))
	assertCampaignDropFactor(t, baselineRepeat, scaled, 3)
	firstClear := e2ItemCounts(e2Start(t, pool, mode, actor, view, normal, first, at))
	assertCampaignDropFactor(t, baselineFirst, firstClear, 1)

	resetRevision := campaignDropTuningHead(t, pool)
	e2Execute(t, bus, e2Command(t, appcampaigndrop.CommandTuningReset, &resetRevision, map[string]any{}))
	restored := e2ItemCounts(e2Start(t, pool, mode, actor, view, normal, repeat, at))
	assertCampaignDropFactor(t, baselineRepeat, restored, 1)

	current, found, err := (campaigndropstore.Store{}).TuningCurrentTx(ctx, pool, false)
	if err != nil || !found || len(current.Document.Rows) != 0 {
		t.Fatalf("reset document found=%v err=%v document=%+v", found, err, current.Document)
	}
}
