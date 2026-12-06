//go:build postgres

package eventstore_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	pg "gxb.local/backend/v2/internal/adapters/postgres"
	"gxb.local/backend/v2/internal/adapters/postgres/eventstore"
	appevents "gxb.local/backend/v2/internal/application/events"
	domainevents "gxb.local/backend/v2/internal/domain/events"
	"gxb.local/backend/v2/internal/foundation/tx"
)

func sixFoundationActiveRevision(t *testing.T, pool *pg.Pool) string {
	t.Helper()
	var revision string
	if err := pool.Raw().QueryRow(context.Background(), `SELECT revision_id FROM gxb_content_revisions ORDER BY installed_at DESC, revision_id LIMIT 1`).Scan(&revision); err != nil {
		t.Fatal("content revision required:", err)
	}
	return revision
}

func sixFoundationReset(t *testing.T, pool *pg.Pool, activityID, playerID int64) {
	t.Helper()
	ctx := context.Background()
	for _, statement := range []struct {
		sql  string
		args []any
	}{
		{`DELETE FROM player_event_claims WHERE player_id=$1`, []any{playerID}},
		{`DELETE FROM player_event_claims WHERE occurrence_id IN (SELECT id FROM event_occurrences WHERE activity_id=$1)`, []any{activityID}},
		{`DELETE FROM event_occurrences WHERE activity_id=$1`, []any{activityID}},
		{`DELETE FROM event_definition_sync_conflicts WHERE activity_id=$1`, []any{activityID}},
		{`DELETE FROM event_definitions WHERE activity_id=$1`, []any{activityID}},
	} {
		if _, err := pool.Raw().Exec(ctx, statement.sql, statement.args...); err != nil {
			t.Fatalf("reset %d: %v", activityID, err)
		}
	}
}

func sixFoundationDefinition(t *testing.T, activityID, revision, amount int64) domainevents.Definition {
	t.Helper()
	definition, err := domainevents.ParseDefinition([]byte(e1DefinitionJSON(activityID, revision, amount)))
	if err != nil {
		t.Fatal(err)
	}
	return definition
}

func TestSixFoundationDefinitionContentRevisionRoundTrip(t *testing.T) {
	pool := e1Pool(t)
	ctx := context.Background()
	bus := e1Bus(t, pool)
	const activityID = 1201
	sixFoundationReset(t, pool, activityID, 0)
	e1Deploy(t, bus, activityID, 1, 2)

	var commandKey string
	if err := pool.Raw().QueryRow(ctx, `SELECT deployed_by_command FROM event_definitions WHERE activity_id=$1 AND revision=1`, activityID).Scan(&commandKey); err != nil {
		t.Fatal(err)
	}
	revision := sixFoundationActiveRevision(t, pool)
	definition := sixFoundationDefinition(t, activityID, 2, 5)
	body, err := definition.Body()
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(body)
	at := time.Now().UTC()
	transaction, err := pool.Begin(ctx, tx.Options{Isolation: tx.ReadCommitted})
	if err != nil {
		t.Fatal(err)
	}
	record := appevents.DefinitionRecord{ActivityID: activityID, Revision: 2, Body: definition, SHA256: hex.EncodeToString(digest[:]), DeployedByCommand: commandKey, DeployedAt: at, ContentRevision: revision}
	if err := (eventstore.Store{}).InsertDefinitionTx(ctx, transaction, record, commandKey, at); err != nil {
		_ = transaction.Rollback(ctx)
		t.Fatal(err)
	}
	if err := transaction.Commit(ctx); err != nil {
		t.Fatal(err)
	}

	stored, err := (eventstore.Store{}).DefinitionTx(ctx, pool, activityID, 2)
	if err != nil || stored == nil {
		t.Fatalf("DefinitionTx = %+v %v", stored, err)
	}
	if stored.ContentRevision != revision {
		t.Fatalf("DefinitionTx pin = %q, want %q", stored.ContentRevision, revision)
	}
	latest, err := (eventstore.Store{}).LatestDefinitionTx(ctx, pool, activityID)
	if err != nil || latest == nil || latest.Revision != 2 || latest.ContentRevision != revision {
		t.Fatalf("LatestDefinitionTx = %+v %v", latest, err)
	}
	legacy, err := (eventstore.Store{}).DefinitionTx(ctx, pool, activityID, 1)
	if err != nil || legacy == nil || legacy.ContentRevision != "" {
		t.Fatalf("legacy definition pin = %+v %v", legacy, err)
	}
	listed, err := (eventstore.Store{}).ListDefinitionsTx(ctx, pool, activityID, 10)
	if err != nil || len(listed) != 1 || listed[0].ContentRevision != revision {
		t.Fatalf("ListDefinitionsTx = %+v %v", listed, err)
	}

	transaction, err = pool.Begin(ctx, tx.Options{Isolation: tx.ReadCommitted})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = transaction.Rollback(ctx) }()
	bogus := record
	bogus.Revision = 3
	bogus.ContentRevision = strings.Repeat("d", 64)
	if err := (eventstore.Store{}).InsertDefinitionTx(ctx, transaction, bogus, commandKey, at); err == nil {
		t.Fatal("an unknown content revision must be refused by the FK")
	}
}

func sixFoundationSeedPlayer(t *testing.T, pool *pg.Pool, server, playerID int64) {
	t.Helper()
	ctx := context.Background()
	uid := fmt.Sprintf("six-foundation-%d", playerID)
	if _, err := pool.Raw().Exec(ctx, `INSERT INTO accounts(account_id,status,account_uid,created_at) VALUES(gen_random_uuid(),'ACTIVE',$1,now()) ON CONFLICT (account_uid) DO NOTHING`, uid); err != nil {
		t.Fatalf("seed account: %v", err)
	}
	if _, err := pool.Raw().Exec(ctx, `INSERT INTO players(player_id,account_id,logical_server_id,created_at,bootstrap_profile_version)
		SELECT $1,account_id,$2,now(),'six-foundation-native' FROM accounts WHERE account_uid=$3 ON CONFLICT (player_id) DO NOTHING`, playerID, server, uid); err != nil {
		t.Fatalf("seed player: %v", err)
	}
}

func TestSixFoundationClaimExactReadsAndGuards(t *testing.T) {
	pool := e1Pool(t)
	ctx := context.Background()
	bus := e1Bus(t, pool)
	const activityID = 1202
	sixFoundationReset(t, pool, activityID, 192001)
	e1Deploy(t, bus, activityID, 1, 2)
	occurrence := e1Schedule(t, bus, activityID, time.Now().UTC().Add(-time.Hour).Format(time.RFC3339), "7d")
	sixFoundationSeedPlayer(t, pool, 1, 192001)

	store := eventstore.Store{}
	claim := appevents.Claim{
		PlayerID: 192001, OccurrenceID: occurrence.ID, Tier: 1, Period: "day1", Choice: 10,
		ClaimedAt: time.Now().UTC(), GrantReceipt: "six-foundation-day1", AwardBody: []byte(`{"awards":[{"table_id":50001003,"item_num":1}]}`), PayloadVersion: 1,
	}
	transaction, err := pool.Begin(ctx, tx.Options{Isolation: tx.ReadCommitted})
	if err != nil {
		t.Fatal(err)
	}
	if _, inserted, err := store.InsertClaimTx(ctx, transaction, claim); err != nil || !inserted {
		_ = transaction.Rollback(ctx)
		t.Fatalf("InsertClaimTx choice 10 = %v inserted %v", err, inserted)
	}
	tooHigh := claim
	tooHigh.Period = "day11"
	tooHigh.Choice = 11
	if _, _, err := store.InsertClaimTx(ctx, transaction, tooHigh); err == nil {
		_ = transaction.Rollback(ctx)
		t.Fatal("choice 11 must be refused")
	}
	updateHigh := claim
	updateHigh.Choice = 11
	if err := store.UpdateClaimReplyTx(ctx, transaction, updateHigh, []byte(`{"awards":[]}`)); err == nil {
		_ = transaction.Rollback(ctx)
		t.Fatal("an update with choice 11 must be refused")
	}
	updated := []byte(`{"awards":[{"table_id":50001004,"item_num":2}]}`)
	if err := store.UpdateClaimReplyTx(ctx, transaction, claim, updated); err != nil {
		_ = transaction.Rollback(ctx)
		t.Fatalf("an update with choice 10 must succeed: %v", err)
	}
	if err := transaction.Commit(ctx); err != nil {
		t.Fatal(err)
	}

	stored, err := store.ClaimTx(ctx, pool, 192001, occurrence.ID, 1, "day1")
	if err != nil || stored == nil {
		t.Fatalf("ClaimTx day1 = %+v %v", stored, err)
	}
	if stored.Choice != 10 || stored.GrantReceipt != "six-foundation-day1" || len(stored.AwardBody) == 0 {
		t.Fatalf("ClaimTx row = %+v", stored)
	}
	var reply struct {
		Awards []struct {
			TableID int64 `json:"table_id"`
			ItemNum int64 `json:"item_num"`
		} `json:"awards"`
	}
	if err := json.Unmarshal(stored.AwardBody, &reply); err != nil {
		t.Fatalf("stored award body = %q: %v", stored.AwardBody, err)
	}
	if len(reply.Awards) != 1 || reply.Awards[0].TableID != 50001004 || reply.Awards[0].ItemNum != 2 {
		t.Fatalf("stored award body = %q, want the choice-10 update", stored.AwardBody)
	}
	if other, err := store.ClaimTx(ctx, pool, 192001, occurrence.ID, 1, "day2"); err != nil || other != nil {
		t.Fatalf("another period = %+v %v", other, err)
	}
	if other, err := store.ClaimTx(ctx, pool, 192001, occurrence.ID, 2, "day1"); err != nil || other != nil {
		t.Fatalf("another tier = %+v %v", other, err)
	}
	for _, invalid := range []struct {
		name       string
		player     int64
		occurrence int64
		tier       int64
		period     string
	}{
		{"zero player", 0, occurrence.ID, 1, "day1"},
		{"zero occurrence", 192001, 0, 1, "day1"},
		{"zero tier", 192001, occurrence.ID, 0, "day1"},
		{"empty period", 192001, occurrence.ID, 1, ""},
		{"long period", 192001, occurrence.ID, 1, strings.Repeat("p", 33)},
	} {
		t.Run(invalid.name, func(t *testing.T) {
			if _, err := store.ClaimTx(ctx, pool, invalid.player, invalid.occurrence, invalid.tier, invalid.period); err == nil {
				t.Fatal("invalid input accepted")
			}
		})
	}

	if _, err := pool.Raw().Exec(ctx, `INSERT INTO player_event_claims(player_id,occurrence_id,tier,period,choice,claimed_at,grant_receipt)
		SELECT $1,$2,1000+value,'permanent',1,now(),'six-history-'||value FROM generate_series(1,1005) AS value`, 192001, occurrence.ID); err != nil {
		t.Fatalf("seed history: %v", err)
	}
	if _, err := pool.Raw().Exec(ctx, `ANALYZE player_event_claims`); err != nil {
		t.Fatalf("analyze claims: %v", err)
	}
	stored, err = store.ClaimTx(ctx, pool, 192001, occurrence.ID, 1, "day1")
	if err != nil || stored == nil || stored.Choice != 10 {
		t.Fatalf("ClaimTx with history = %+v %v", stored, err)
	}

	connection, err := pool.Raw().Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer connection.Release()
	if _, err := connection.Exec(ctx, `SET enable_seqscan=off`); err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = connection.Exec(ctx, `RESET enable_seqscan`) }()
	rows, err := connection.Query(ctx, `EXPLAIN (COSTS OFF) SELECT player_id,occurrence_id,tier,period,choice,claimed_at,grant_receipt,COALESCE(award_body::text,''),payload_version
		FROM player_event_claims WHERE player_id=$1 AND occurrence_id=$2 AND tier=$3 AND period=$4`, 192001, occurrence.ID, 1, "day1")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var plan []string
	for rows.Next() {
		var line string
		if err := rows.Scan(&line); err != nil {
			t.Fatal(err)
		}
		plan = append(plan, line)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	explained := strings.Join(plan, "\n")
	if !strings.Contains(explained, "player_event_claims_pkey") {
		t.Fatalf("the exact claim read did not use the full primary key:\n%s", explained)
	}
}
