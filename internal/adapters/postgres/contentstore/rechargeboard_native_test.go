//go:build postgres

package contentstore_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"testing"

	pg "gxb.local/backend/v2/internal/adapters/postgres"
	"gxb.local/backend/v2/internal/adapters/postgres/contentstore"
	"gxb.local/backend/v2/internal/foundation/eventrechargeboard"
)

func rechargeboardRevision(t *testing.T, pool *pg.Pool, label string) string {
	t.Helper()
	sum := sha256.Sum256([]byte("events/T0022/" + label))
	return hex.EncodeToString(sum[:])
}

// cloneRevisionForRechargeboard copies the active revision under a new id and
// copies the rechargeboard payload so the read path can be exercised against a
// second exact revision without a second compiled bundle.
func cloneRevisionForRechargeboard(t *testing.T, pool *pg.Pool, active, revision string) {
	t.Helper()
	ctx := context.Background()
	if _, err := pool.Raw().Exec(ctx, `INSERT INTO gxb_content_revisions(revision_id,content_sha256,schema_version,compiler_version,parser_version,manifest)
SELECT $1,decode($1,'hex'),schema_version,compiler_version,parser_version,jsonb_set(manifest,'{revision_id}',to_jsonb($1::text))
FROM gxb_content_revisions WHERE revision_id=$2`, revision, active); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Raw().Exec(ctx, `INSERT INTO content_event_rechargeboard_catalogs(revision_id,payload)
SELECT $1,payload FROM content_event_rechargeboard_catalogs WHERE revision_id=$2`, revision, active); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = pool.Raw().Exec(context.Background(), "DELETE FROM content_event_rechargeboard_catalogs WHERE revision_id=$1", revision)
		_, _ = pool.Raw().Exec(context.Background(), "DELETE FROM gxb_content_revisions WHERE revision_id=$1", revision)
	})
}

// rechargeboardPayloadHash mirrors the house readModeCatalog canonical hash:
// decode to any, marshal canonically, append the artifact newline separator.
func rechargeboardPayloadHash(t *testing.T, payload string) string {
	t.Helper()
	var generic any
	if err := json.Unmarshal([]byte(payload), &generic); err != nil {
		t.Fatal(err)
	}
	canonical, err := json.Marshal(generic)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(append(canonical, 10))
	return hex.EncodeToString(sum[:])
}

// storeRechargeboardPayload writes a payload and updates the cloned manifest's
// artifact hash, so the read reaches the strict schema decoder instead of the
// hash mismatch guard.
func storeRechargeboardPayload(t *testing.T, pool *pg.Pool, revision, payload string) {
	t.Helper()
	ctx := context.Background()
	if _, err := pool.Raw().Exec(ctx, `UPDATE content_event_rechargeboard_catalogs SET payload=$2::jsonb WHERE revision_id=$1`, revision, payload); err != nil {
		t.Fatal(err)
	}
	var stored string
	if err := pool.Raw().QueryRow(ctx, `SELECT payload::text FROM content_event_rechargeboard_catalogs WHERE revision_id=$1`, revision).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	hash := rechargeboardPayloadHash(t, stored)
	if _, err := pool.Raw().Exec(ctx, `UPDATE gxb_content_revisions SET manifest=jsonb_set(manifest,ARRAY['artifact_sha256s','event_rechargeboard_catalog.json'],to_jsonb($2::text)) WHERE revision_id=$1`, revision, hash); err != nil {
		t.Fatal(err)
	}
}

func TestRechargeboardCatalogImportReadback(t *testing.T) {
	pool := e2ContentPool(t)
	ctx := context.Background()
	store := contentstore.Store{}
	revision, err := store.ActiveRevision(ctx, pool)
	if err != nil {
		t.Fatal(err)
	}
	var count int64
	if err = pool.QueryRow(ctx, "SELECT count(*) FROM content_event_rechargeboard_catalogs WHERE revision_id=$1", revision).Scan(&count); err != nil || count != 1 {
		t.Fatalf("catalogue rows=%d err=%v", count, err)
	}
	catalog, err := store.EventRechargeboardCatalogTx(ctx, pool, revision)
	if err != nil {
		t.Fatal(err)
	}
	rows, choices := 0, 0
	for _, activity := range catalog.Activities {
		rows += len(activity.Rows)
		for _, row := range activity.Rows {
			choices += len(row.Choices)
		}
	}
	if rows != 19 || choices != 73 {
		t.Fatalf("census rows=%d choices=%d", rows, choices)
	}
	last, ok := catalog.Board(eventrechargeboard.NewDayChargeActivityID)
	if !ok || len(last.Rows) != 6 {
		t.Fatalf("1072 board=%+v ok=%v", last, ok)
	}
	for _, line := range last.Rows[5].Choices[0].Lines {
		if line.Kind == eventrechargeboard.KindCurrency {
			t.Fatalf("1072 row 6 must not carry mana: %+v", line)
		}
	}
}

func TestRechargeboardExactRevisionNoFallback(t *testing.T) {
	pool := e2ContentPool(t)
	ctx := context.Background()
	store := contentstore.Store{}
	if _, err := store.EventRechargeboardCatalogTx(ctx, pool, rechargeboardRevision(t, pool, "absent")); !errors.Is(err, eventrechargeboard.ErrUnavailable) {
		t.Fatalf("absent revision err=%v", err)
	}
	if _, err := store.EventRechargeboardCatalogTx(ctx, pool, ""); !errors.Is(err, eventrechargeboard.ErrUnavailable) {
		t.Fatalf("empty revision err=%v", err)
	}
}

func TestRechargeboardCorruptionRefused(t *testing.T) {
	pool := e2ContentPool(t)
	ctx := context.Background()
	store := contentstore.Store{}
	active, err := store.ActiveRevision(ctx, pool)
	if err != nil {
		t.Fatal(err)
	}
	corrupt := rechargeboardRevision(t, pool, "corrupt")
	cloneRevisionForRechargeboard(t, pool, active, corrupt)
	if _, err = pool.Raw().Exec(ctx, "UPDATE content_event_rechargeboard_catalogs SET payload='{\"bad\":true}'::jsonb WHERE revision_id=$1", corrupt); err != nil {
		t.Fatal(err)
	}
	if _, err = store.EventRechargeboardCatalogTx(ctx, pool, corrupt); !errors.Is(err, eventrechargeboard.ErrUnavailable) {
		t.Fatalf("corrupt payload err=%v", err)
	}
	if _, err = store.EventRechargeboardCatalogTx(ctx, pool, active); err != nil {
		t.Fatalf("corruption hid the active catalogue: %v", err)
	}
}

func TestRechargeboardSchemaTypeCorruptionRefused(t *testing.T) {
	pool := e2ContentPool(t)
	ctx := context.Background()
	store := contentstore.Store{}
	active, err := store.ActiveRevision(ctx, pool)
	if err != nil {
		t.Fatal(err)
	}
	corrupt := rechargeboardRevision(t, pool, "schema-type")
	cloneRevisionForRechargeboard(t, pool, active, corrupt)
	storeRechargeboardPayload(t, pool, corrupt, `{"schema_version":"1","contract_id":"I11A_RECHARGEBOARD_CONTENT_V1","activities":[]}`)
	if _, err = store.EventRechargeboardCatalogTx(ctx, pool, corrupt); !errors.Is(err, eventrechargeboard.ErrUnavailable) {
		t.Fatalf("schema-type corruption err=%v", err)
	}
}

func TestRechargeboardUnknownFieldCorruptionRefused(t *testing.T) {
	pool := e2ContentPool(t)
	ctx := context.Background()
	store := contentstore.Store{}
	active, err := store.ActiveRevision(ctx, pool)
	if err != nil {
		t.Fatal(err)
	}
	corrupt := rechargeboardRevision(t, pool, "unknown-field")
	cloneRevisionForRechargeboard(t, pool, active, corrupt)
	storeRechargeboardPayload(t, pool, corrupt, `{"schema_version":1,"contract_id":"I11A_RECHARGEBOARD_CONTENT_V1","activities":[],"unexpected":true}`)
	if _, err = store.EventRechargeboardCatalogTx(ctx, pool, corrupt); !errors.Is(err, eventrechargeboard.ErrUnavailable) {
		t.Fatalf("unknown-field corruption err=%v", err)
	}
}

func TestRechargeboardMissingCatalogueRowRefused(t *testing.T) {
	pool := e2ContentPool(t)
	ctx := context.Background()
	store := contentstore.Store{}
	active, err := store.ActiveRevision(ctx, pool)
	if err != nil {
		t.Fatal(err)
	}
	missing := rechargeboardRevision(t, pool, "missing-child")
	cloneRevisionForRechargeboard(t, pool, active, missing)
	if _, err = pool.Raw().Exec(ctx, `DELETE FROM content_event_rechargeboard_catalogs WHERE revision_id=$1`, missing); err != nil {
		t.Fatal(err)
	}
	if _, err = store.EventRechargeboardCatalogTx(ctx, pool, missing); !errors.Is(err, eventrechargeboard.ErrUnavailable) {
		t.Fatalf("missing catalogue row err=%v", err)
	}
	if _, err = store.EventRechargeboardCatalogTx(ctx, pool, active); err != nil {
		t.Fatalf("missing child hid the active catalogue: %v", err)
	}
}

func TestRechargeboardManualSecondRevisionKeepsOldCatalogue(t *testing.T) {
	pool := e2ContentPool(t)
	ctx := context.Background()
	store := contentstore.Store{}
	active, err := store.ActiveRevision(ctx, pool)
	if err != nil {
		t.Fatal(err)
	}
	second := rechargeboardRevision(t, pool, "second")
	cloneRevisionForRechargeboard(t, pool, active, second)
	first, err := store.EventRechargeboardCatalogTx(ctx, pool, active)
	if err != nil {
		t.Fatal(err)
	}
	other, err := store.EventRechargeboardCatalogTx(ctx, pool, second)
	if err != nil {
		t.Fatal(err)
	}
	if len(first.Activities) != 3 || len(other.Activities) != 3 {
		t.Fatalf("revision catalogues=%d/%d", len(first.Activities), len(other.Activities))
	}
	if _, err = store.EventRechargeboardCatalogTx(ctx, pool, active); err != nil {
		t.Fatalf("old catalogue after second revision: %v", err)
	}
	reinstalled := e2ContentPool(t)
	if _, err = store.EventRechargeboardCatalogTx(ctx, reinstalled, active); err != nil {
		t.Fatalf("reinstall removed the old catalogue: %v", err)
	}
}

func TestRechargeboardReadsDoNotShareMutableSlices(t *testing.T) {
	pool := e2ContentPool(t)
	ctx := context.Background()
	store := contentstore.Store{}
	revision, err := store.ActiveRevision(ctx, pool)
	if err != nil {
		t.Fatal(err)
	}
	first, err := store.EventRechargeboardCatalogTx(ctx, pool, revision)
	if err != nil {
		t.Fatal(err)
	}
	original := first.Activities[0].Rows[0].Choices[0].Lines[0].Amount
	first.Activities[0].Rows[0].Choices[0].Lines[0].Amount = -1
	second, err := store.EventRechargeboardCatalogTx(ctx, pool, revision)
	if err != nil {
		t.Fatal(err)
	}
	if got := second.Activities[0].Rows[0].Choices[0].Lines[0].Amount; got != original {
		t.Fatalf("later read saw mutation: got %d want %d", got, original)
	}
	if err = second.Validate(); err != nil {
		t.Fatal(err)
	}
}
