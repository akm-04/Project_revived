//go:build postgres

package retentionstore_test

import (
	"testing"
	"time"

	"gxb.local/backend/v2/internal/foundation/tx"
)

// TestCombatClientJobFollowsAttemptRetention proves the ruling-11 CASCADE: a
// job row lives exactly as long as its attempt and goes with the retention
// sweep's terminal-attempt delete, never before it.
func TestCombatClientJobFollowsAttemptRetention(t *testing.T) {
	pool, ctx := openPool(t)
	revision := contentRevision(t, ctx, pool)
	server := int64(887010 + time.Now().UnixNano()%1000)
	player := server*100000 + 25001
	seedServerAndPlayer(t, ctx, pool, server, player)
	terminalAt := time.Now()
	attempt := newUUID(t)
	snapshot := newHash(t)
	insertCombatSnapshot(t, ctx, pool, revision, snapshot)
	insertCombatAttempt(t, ctx, pool, revision, player, combatAttemptSeed{ID: attempt, Locator: "t0062-job-retention", SnapshotHash: snapshot,
		ResolverStatus: "PERMANENT_FAILED", State: "TERMINAL", TerminalKind: "WIN", TerminalAt: &terminalAt})
	if _, err := pool.Raw().Exec(ctx, `INSERT INTO combat_client_jobs(attempt_id,mode,engine_abi,corpus_id,transform_id,snapshot_hash,prepared_input_hash,stream_policy,seed,issued_at,deadline,state)
VALUES($1,'TOP_FLOOR','GXB_CLIENT_ENGINE_V1',repeat('a',64),'T0062_TRANSFORM_V1',repeat('b',64),repeat('c',64),'MRG32K3A_CLIENT_V1',ARRAY[0,1,2,3,4,4294967295]::bigint[],clock_timestamp()-interval '1 hour',clock_timestamp()-interval '10 minutes','ISSUED')`, attempt); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Raw().Exec(ctx, `DELETE FROM combat_attempts WHERE attempt_id=$1`, attempt); err == nil {
		t.Fatal("an attempt delete outside the sweep was accepted")
	}
	var jobs int
	if err := pool.Raw().QueryRow(ctx, `SELECT count(*) FROM combat_client_jobs WHERE attempt_id=$1`, attempt).Scan(&jobs); err != nil || jobs != 1 {
		t.Fatalf("job lost outside the sweep: %d %v", jobs, err)
	}
	transaction, err := pool.Begin(ctx, tx.Options{Isolation: tx.ReadCommitted})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = transaction.Rollback(ctx) }()
	if _, err = transaction.Exec(ctx, `SET LOCAL gxb.retention_sweep = 'on'`); err != nil {
		t.Fatal(err)
	}
	if _, err = transaction.Exec(ctx, `DELETE FROM combat_attempts WHERE attempt_id=$1`, attempt); err != nil {
		t.Fatal(err)
	}
	if err = transaction.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err := pool.Raw().QueryRow(ctx, `SELECT count(*) FROM combat_client_jobs WHERE attempt_id=$1`, attempt).Scan(&jobs); err != nil || jobs != 0 {
		t.Fatalf("job survived its attempt: %d %v", jobs, err)
	}
}
