//go:build postgres

package playerdisplay_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	pg "gxb.local/backend/v2/internal/adapters/postgres"
	"gxb.local/backend/v2/internal/adapters/postgres/contentstore"
	"gxb.local/backend/v2/internal/adapters/postgres/shopstore"
	"gxb.local/backend/v2/internal/application/operator"
	appshop "gxb.local/backend/v2/internal/application/shop"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// i911cPreserveShopTuning restores the shop_tuning singleton to its prior state
// (absent or its exact row) so a later native that inserts it does not hit the
// primary key.
func i911cPreserveShopTuning(t *testing.T, p *pg.Pool) {
	t.Helper()
	var present bool
	if err := p.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM shop_tuning WHERE singleton)`).Scan(&present); err != nil {
		t.Fatalf("snapshot shop_tuning presence: %v", err)
	}
	var snapshot string
	if present {
		if err := p.QueryRow(ctx, `SELECT to_jsonb(s)::text FROM shop_tuning s WHERE singleton`).Scan(&snapshot); err != nil {
			t.Fatalf("snapshot shop_tuning row: %v", err)
		}
	}
	t.Cleanup(func() {
		if _, err := p.Raw().Exec(ctx, `DELETE FROM shop_tuning`); err != nil {
			t.Errorf("clear shop_tuning: %v", err)
			return
		}
		if !present {
			return
		}
		if _, err := p.Raw().Exec(ctx, `INSERT INTO shop_tuning SELECT * FROM jsonb_populate_record(NULL::shop_tuning, $1::jsonb)`, snapshot); err != nil {
			t.Errorf("restore shop_tuning: %v", err)
		}
	})
}

func i911cForcedRefreshProfile() tx.Profile {
	return tx.Profile{Name: "shop-forced-refresh-native", AcquireTimeout: time.Second, LockTimeout: time.Second, StatementTimeout: 5 * time.Second, TransactionTimeout: 10 * time.Second, CleanupTimeout: time.Second, ReconcileTimeout: time.Second, OperationTimeout: 30 * time.Second}
}

// i911cWriteForcedRefresh runs the production tuning.shop.refresh handler in a
// real transaction, as the operator bus does. A nil at uses the command's now.
func i911cWriteForcedRefresh(t *testing.T, p *pg.Pool, at *time.Time, shopType int64, clear bool) {
	t.Helper()
	current, found, err := (shopstore.Store{}).TuningRevisionCurrentTx(ctx, p, false)
	if err != nil || !found {
		t.Fatalf("tuning current found=%t err=%v", found, err)
	}
	payload := map[string]any{"shop_type": shopType}
	if at != nil {
		payload["at"] = at.UTC().Format(time.RFC3339)
	}
	if clear {
		payload["clear"] = true
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	command := operator.Command{
		ModuleCommand: appshop.CommandTuningRefresh,
		Envelope: operator.Envelope{
			Principal: "root", Role: operator.RoleRoot, Scope: "global",
			Reason: "forced refresh native", SemanticKey: uuid().String(), ExpectedRevision: &current.Revision,
		},
		Payload: raw,
	}
	handler := appshop.TuningCommands{Store: shopstore.Store{}, Content: contentstore.Store{Queryer: p}}.Handlers()[appshop.CommandTuningRefresh]
	runner := tx.Runner{DB: p}
	started := time.Now().UTC()
	_, err = runner.Run(ctx, i911cFixedOperation(started, 0x51), i911cForcedRefreshProfile(), tx.Options{Isolation: tx.ReadCommitted}, tx.RetryPolicy{MaxAttempts: 1}, nil, func(c context.Context, scope tx.Scope) error {
		_, runErr := handler(c, scope, command)
		return runErr
	})
	if err != nil {
		t.Fatal(err)
	}
}

// CPO-16 V5: an operator forced refresh rerolls a generation opened before the
// instant, refuses a purchase against that older generation, and leaves the new
// generation alone on the next open.
func TestI911CShopForcedRefreshNative(t *testing.T) {
	p := pool(t)
	revision := installed(t, p)
	const shopType = int64(1)
	at := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	clock := &i911cFixedClock{at: at}
	a := i911cPlayer(t, p, revision)
	dispatcher := i911cCompositionAt(p, a, clock).Dispatcher
	i911cPreserveShopTuning(t, p)

	i911cLoad(t, dispatcher, a, shopType, at, 0x41)
	generationBefore, stockBefore := i911cShopRow(t, p, a, shopType)

	forcedAt := at.Add(time.Hour)
	clock.Set(forcedAt)
	i911cWriteForcedRefresh(t, p, &forcedAt, shopType, false)
	t.Cleanup(func() { i911cWriteForcedRefresh(t, p, nil, shopType, true) })

	tuning, found, err := (shopstore.Store{}).TuningTx(ctx, p)
	if err != nil || !found {
		t.Fatalf("tuning read found=%t err=%v", found, err)
	}
	if current, ok := tuning.RefreshAt(shopType); !ok || !current.Equal(forcedAt) {
		t.Fatalf("forced refresh = %s found=%t, want %s", current, ok, forcedAt)
	}

	buyAt := forcedAt.Add(30 * time.Minute)
	clock.Set(buyAt)
	stale := i911cDispatchAt(t, dispatcher, a, 33, map[string]any{"shop_type": shopType, "index": int64(1)}, buyAt, 0x42)
	if stale.HTTPStatus != 409 || stale.Body["error_code"] != int64(40002) {
		t.Fatalf("stale forced purchase: %+v", stale)
	}
	if generation, stock := i911cShopRow(t, p, a, shopType); generation != generationBefore || stock != stockBefore {
		t.Fatalf("stale forced purchase rewrote the shop row: generation %d -> %d", generationBefore, generation)
	}

	reopenAt := forcedAt.Add(time.Hour)
	clock.Set(reopenAt)
	i911cLoad(t, dispatcher, a, shopType, reopenAt, 0x43)
	generationAfter, stockAfter := i911cShopRow(t, p, a, shopType)
	if generationAfter != generationBefore+1 || stockAfter == stockBefore {
		t.Fatalf("forced refresh did not reroll: generation %d -> %d", generationBefore, generationAfter)
	}

	i911cLoad(t, dispatcher, a, shopType, reopenAt.Add(time.Minute), 0x44)
	if generation, _ := i911cShopRow(t, p, a, shopType); generation != generationAfter {
		t.Fatalf("a generation after the forced instant rerolled again: %d -> %d", generationAfter, generation)
	}
}
