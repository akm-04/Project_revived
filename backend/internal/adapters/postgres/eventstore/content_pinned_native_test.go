//go:build postgres

package eventstore_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"testing"

	"gxb.local/backend/v2/internal/adapters/postgres/contentstore"
	"gxb.local/backend/v2/internal/adapters/postgres/eventstore"
	"gxb.local/backend/v2/internal/foundation/tx"
)

const pinnedGiftID = int64(90001429)

func pinnedGiftRevisionID(t *testing.T) string {
	t.Helper()
	sum := sha256.Sum256([]byte("events/T0057/pinned-gift"))
	return hex.EncodeToString(sum[:])
}

func pinnedGiftCatalogHash(t *testing.T, payload string) string {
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

// TestGiftTxAtRevisionUsesThePinnedRevision copies the active revision, changes
// one gift in the newer revision and activates it inside a rolled-back
// transaction, so the pinned read must return the original mana while the
// active read returns the changed one.
func TestGiftTxAtRevisionUsesThePinnedRevision(t *testing.T) {
	pool := e1Pool(t)
	ctx := context.Background()
	pinned, err := (contentstore.Store{}).ActiveRevision(ctx, pool)
	if err != nil {
		t.Fatal(err)
	}
	newer := pinnedGiftRevisionID(t)
	transaction, err := pool.Begin(ctx, tx.Options{Isolation: tx.ReadCommitted})
	if err != nil {
		t.Fatal(err)
	}
	defer transaction.Rollback(ctx)

	if _, err := transaction.Exec(ctx, `INSERT INTO gxb_content_revisions(revision_id,content_sha256,schema_version,compiler_version,parser_version,manifest)
SELECT $1,decode($1,'hex'),schema_version,compiler_version,parser_version,jsonb_set(manifest,'{revision_id}',to_jsonb($1::text))
FROM gxb_content_revisions WHERE revision_id=$2`, newer, pinned); err != nil {
		t.Fatal(err)
	}
	if _, err := transaction.Exec(ctx, `INSERT INTO content_daily_buy_input_catalogs(revision_id,payload,payload_version)
SELECT $1,payload,payload_version FROM content_daily_buy_input_catalogs WHERE revision_id=$2`, newer, pinned); err != nil {
		t.Fatal(err)
	}
	if _, err := transaction.Exec(ctx, `INSERT INTO content_hero_sell_award_catalogs(revision_id,payload,payload_version)
SELECT $1,payload,payload_version FROM content_hero_sell_award_catalogs WHERE revision_id=$2`, newer, pinned); err != nil {
		t.Fatal(err)
	}
	var raw string
	if err := transaction.QueryRow(ctx, `SELECT payload::text FROM content_daily_buy_input_catalogs WHERE revision_id=$1`, newer).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var payload map[string]any
	if err := json.Unmarshal([]byte(raw), &payload); err != nil {
		t.Fatal(err)
	}
	gifts, ok := payload["gifts"].([]any)
	if !ok {
		t.Fatal("daily buy payload has no gifts")
	}
	found := false
	for _, element := range gifts {
		gift, ok := element.(map[string]any)
		if !ok {
			t.Fatal("gift entry is not an object")
		}
		if int64(gift["id"].(float64)) != pinnedGiftID {
			continue
		}
		gift["mana"] = gift["mana"].(float64) + 1000
		found = true
	}
	if !found {
		t.Fatalf("gift %d is absent from the active catalogue", pinnedGiftID)
	}
	updated, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := transaction.Exec(ctx, `UPDATE content_daily_buy_input_catalogs SET payload=$2::jsonb WHERE revision_id=$1`, newer, string(updated)); err != nil {
		t.Fatal(err)
	}
	if err := transaction.QueryRow(ctx, `SELECT payload::text FROM content_daily_buy_input_catalogs WHERE revision_id=$1`, newer).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	if _, err := transaction.Exec(ctx, `UPDATE gxb_content_revisions SET manifest=jsonb_set(manifest,ARRAY['artifact_sha256s','daily_buy_input_catalog.json'],to_jsonb($2::text)) WHERE revision_id=$1`, newer, pinnedGiftCatalogHash(t, raw)); err != nil {
		t.Fatal(err)
	}
	if _, err := transaction.Exec(ctx, `UPDATE gxb_content_activation SET revision_id=$1, activation_version=activation_version+1, activated_at=now() WHERE slot='content'`, newer); err != nil {
		t.Fatal(err)
	}

	giftsAdapter := eventstore.ContentGifts{}
	activeLines, found, err := giftsAdapter.GiftTx(ctx, transaction, pinnedGiftID)
	if err != nil || !found {
		t.Fatalf("active gift: found=%v err=%v", found, err)
	}
	pinnedLines, found, err := giftsAdapter.GiftTxAtRevision(ctx, transaction, pinned, pinnedGiftID)
	if err != nil || !found {
		t.Fatalf("pinned gift: found=%v err=%v", found, err)
	}
	activeMana, pinnedMana := int64(-1), int64(-1)
	for _, line := range activeLines {
		if line.ResourceKey == "mana" {
			activeMana = line.Amount
		}
	}
	for _, line := range pinnedLines {
		if line.ResourceKey == "mana" {
			pinnedMana = line.Amount
		}
	}
	if pinnedMana < 1 || activeMana != pinnedMana+1000 {
		t.Fatalf("pinned mana=%d active mana=%d", pinnedMana, activeMana)
	}
}
