//go:build postgres

package commerceprivilegestore_test

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	pg "gxb.local/backend/v2/internal/adapters/postgres"
	"gxb.local/backend/v2/internal/adapters/postgres/commerceprivilegestore"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/tx"
)

const chargeReadRevision = "5eab3c0d9f1a2b3c4d5e6f708192a3b4c5d6e7f8091a2b3c4d5e6f708192a3b4"

func chargeReadPool(t *testing.T) *pg.Pool {
	t.Helper()
	dsn := os.Getenv("GXB_T0055_CHARGE_READS_DSN")
	if dsn == "" {
		t.Skip("GXB_T0055_CHARGE_READS_DSN required (ops/testing/fresh_db.sh)")
	}
	pool, err := pg.Open(context.Background(), dsn, pg.PoolSettings{MaxConns: 4, MaxConnLifetime: time.Hour, MaxConnIdleTime: time.Minute, HealthCheckPeriod: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

func chargeReadSeed(t *testing.T, pool *pg.Pool, server identity.LogicalServerID, player identity.PlayerID) {
	t.Helper()
	c := context.Background()
	uid := fmt.Sprintf("t0055-charge-reads-%d", int64(player))
	if _, err := pool.Raw().Exec(c, `INSERT INTO logical_servers(logical_server_id,name,first_opened_at,directory_visible,existing_login_allowed,new_character_allowed,next_player_id,max_player_id,state_version,created_at)VALUES($1,'T0055 charge reads',clock_timestamp(),true,true,true,$2,$3,1,clock_timestamp())ON CONFLICT DO NOTHING`, int64(server), int64(server)*100000+25001, (int64(server)+1)*100000-1); err != nil {
		t.Fatalf("seed logical server: %v", err)
	}
	if _, err := pool.Raw().Exec(c, `INSERT INTO accounts(account_id,status,account_uid,created_at)VALUES(gen_random_uuid(),'ACTIVE',$1,clock_timestamp())ON CONFLICT(account_uid) DO NOTHING`, uid); err != nil {
		t.Fatalf("seed account: %v", err)
	}
	if _, err := pool.Raw().Exec(c, `INSERT INTO players(player_id,account_id,logical_server_id,created_at,bootstrap_profile_version)SELECT $1,account_id,$2,clock_timestamp(),'t0055-charge-reads' FROM accounts WHERE account_uid=$3 ON CONFLICT(player_id) DO NOTHING`, int64(player), int64(server), uid); err != nil {
		t.Fatalf("seed player: %v", err)
	}
	t.Cleanup(func() {
		cleanup := context.Background()
		if _, err := pool.Raw().Exec(cleanup, `DELETE FROM commerce_charge_events WHERE player_id=$1`, int64(player)); err != nil {
			t.Errorf("cleanup charge events %d: %v", player, err)
		}
		if _, err := pool.Raw().Exec(cleanup, `DELETE FROM commerce_privilege_roots WHERE player_id=$1`, int64(player)); err != nil {
			t.Errorf("cleanup privilege root %d: %v", player, err)
		}
		if _, err := pool.Raw().Exec(cleanup, `DELETE FROM players WHERE player_id=$1`, int64(player)); err != nil {
			t.Errorf("cleanup player %d: %v", player, err)
		}
		if _, err := pool.Raw().Exec(cleanup, `DELETE FROM accounts WHERE account_uid=$1`, uid); err != nil {
			t.Errorf("cleanup account %s: %v", uid, err)
		}
	})
}

func chargeReadLedgerRow(t *testing.T, pool *pg.Pool, server identity.LogicalServerID, player identity.PlayerID, at time.Time, diamonds int64) {
	t.Helper()
	if _, err := pool.Raw().Exec(context.Background(), `INSERT INTO commerce_charge_events(event_id,player_id,logical_server_id,charge_id,qualifying_diamonds,at,operation_id)VALUES(gen_random_uuid(),$1,$2,80001002,$3,$4,gen_random_uuid())`, int64(player), int64(server), diamonds, at.UTC()); err != nil {
		t.Fatalf("seed ledger row: %v", err)
	}
}

// chargeReadRoot writes a canonical root directly; the read must never create one.
func chargeReadRoot(t *testing.T, pool *pg.Pool, server identity.LogicalServerID, player identity.PlayerID, charge int64) {
	t.Helper()
	c := context.Background()
	if _, err := pool.Raw().Exec(c, `INSERT INTO gxb_content_revisions(revision_id,content_sha256,schema_version,compiler_version,parser_version,manifest)VALUES($1,decode($1,'hex'),1,'t0055','t0055',jsonb_build_object('revision_id',$1,'schema_version',1,'compiler_version','t0055','parser_version','t0055'))ON CONFLICT DO NOTHING`, chargeReadRevision); err != nil {
		t.Fatalf("seed content revision: %v", err)
	}
	if _, err := pool.Raw().Exec(c, `INSERT INTO commerce_privilege_roots(player_id,logical_server_id,qualifying_charge,vip_level,monthly_state,content_revision,policy_version,origin_class,issuer,reason,state_version,created_at,updated_at)VALUES($1,$2,$3,0,'QUALIFIED_ABSENT',$4,'I10_CHARGE_TAP_V1','PLAYER_TAP_PRESERVATION','t0055','charge read port',1,clock_timestamp(),clock_timestamp())`, int64(player), int64(server), charge, chargeReadRevision); err != nil {
		t.Fatalf("seed privilege root: %v", err)
	}
}

func TestChargeReadsHalfOpenWindow(t *testing.T) {
	pool := chargeReadPool(t)
	const server, player = identity.LogicalServerID(951), identity.PlayerID(95100001)
	chargeReadSeed(t, pool, server, player)
	base := time.Date(2026, 3, 1, 10, 0, 0, 0, time.UTC)
	chargeReadLedgerRow(t, pool, server, player, base, 10)
	chargeReadLedgerRow(t, pool, server, player, base.Add(time.Hour), 20)
	chargeReadLedgerRow(t, pool, server, player, base.Add(2*time.Hour), 30)
	store := commerceprivilegestore.Store{}

	for _, window := range []struct {
		from, to time.Time
		want     int64
	}{
		{base, base.Add(time.Hour), 10},
		{base.Add(time.Hour), base.Add(3 * time.Hour), 50},
		{base.Add(3 * time.Hour), base.Add(4 * time.Hour), 0},
		{base.Add(-time.Hour), base, 0},
	} {
		got, err := store.PlayerChargeTx(context.Background(), pool, player, window.from, window.to)
		if err != nil || got != window.want {
			t.Fatalf("PlayerChargeTx(%v, %v) = %d, want %d (err %v)", window.from, window.to, got, window.want, err)
		}
	}
	for _, window := range []struct {
		from, to time.Time
		want     bool
	}{
		{base, base.Add(time.Hour), true},
		{base.Add(time.Microsecond), base.Add(time.Hour), false},
		{base.Add(2 * time.Hour), base.Add(3 * time.Hour), true},
		{base.Add(3 * time.Hour), base.Add(4 * time.Hour), false},
	} {
		got, err := store.PlayerChargedTx(context.Background(), pool, player, window.from, window.to)
		if err != nil || got != window.want {
			t.Fatalf("PlayerChargedTx(%v, %v) = %v, want %v (err %v)", window.from, window.to, got, window.want, err)
		}
	}
}

func TestServerChargedPlayerCountTx(t *testing.T) {
	pool := chargeReadPool(t)
	const server, other = identity.LogicalServerID(952), identity.LogicalServerID(953)
	const first, second, elsewhere = identity.PlayerID(95200001), identity.PlayerID(95200002), identity.PlayerID(95300001)
	chargeReadSeed(t, pool, server, first)
	chargeReadSeed(t, pool, server, second)
	chargeReadSeed(t, pool, other, elsewhere)
	base := time.Date(2026, 3, 2, 10, 0, 0, 0, time.UTC)
	chargeReadLedgerRow(t, pool, server, first, base, 10)
	chargeReadLedgerRow(t, pool, server, first, base.Add(time.Hour), 20)
	chargeReadLedgerRow(t, pool, server, second, base.Add(30*time.Minute), 30)
	chargeReadLedgerRow(t, pool, server, second, base.Add(3*time.Hour), 40)
	chargeReadLedgerRow(t, pool, other, elsewhere, base, 50)
	store := commerceprivilegestore.Store{}

	for _, window := range []struct {
		from, to time.Time
		want     int64
	}{
		{base, base.Add(2 * time.Hour), 2},
		{base, base.Add(time.Minute), 1},
		{base.Add(3 * time.Hour), base.Add(4 * time.Hour), 1},
		{base.Add(4 * time.Hour), base.Add(5 * time.Hour), 0},
	} {
		got, err := store.ServerChargedPlayerCountTx(context.Background(), pool, server, window.from, window.to)
		if err != nil || got != window.want {
			t.Fatalf("ServerChargedPlayerCountTx(%v, %v) = %d, want %d (err %v)", window.from, window.to, got, window.want, err)
		}
	}
}
func TestLifetimeChargeTxRootStates(t *testing.T) {
	pool := chargeReadPool(t)
	store := commerceprivilegestore.Store{}
	c := context.Background()

	const server = identity.LogicalServerID(951)
	const absent = identity.PlayerID(95100002)
	chargeReadSeed(t, pool, server, absent)
	if charge, rooted, err := store.LifetimeChargeTx(c, pool, absent); err != nil || charge != 0 || rooted {
		t.Fatalf("absent root = (%d, %v, %v), want (0, false, nil)", charge, rooted, err)
	}
	var roots int64
	if err := pool.Raw().QueryRow(c, `SELECT count(*) FROM commerce_privilege_roots WHERE player_id=$1`, int64(absent)).Scan(&roots); err != nil || roots != 0 {
		t.Fatalf("a lifetime read created %d roots (err %v)", roots, err)
	}

	const cardOnly = identity.PlayerID(95100003)
	chargeReadSeed(t, pool, server, cardOnly)
	chargeReadRoot(t, pool, server, cardOnly, 0)
	if charge, rooted, err := store.LifetimeChargeTx(c, pool, cardOnly); err != nil || charge != 0 || !rooted {
		t.Fatalf("card-only root = (%d, %v, %v), want (0, true, nil)", charge, rooted, err)
	}

	const paid = identity.PlayerID(95100004)
	chargeReadSeed(t, pool, server, paid)
	chargeReadRoot(t, pool, server, paid, 250)
	if charge, rooted, err := store.LifetimeChargeTx(c, pool, paid); err != nil || charge != 250 || !rooted {
		t.Fatalf("paid root = (%d, %v, %v), want (250, true, nil)", charge, rooted, err)
	}
}

func TestChargeReadsInReadOnlyTransaction(t *testing.T) {
	pool := chargeReadPool(t)
	const server, player = identity.LogicalServerID(951), identity.PlayerID(95100005)
	chargeReadSeed(t, pool, server, player)
	base := time.Date(2026, 3, 1, 10, 0, 0, 0, time.UTC)
	chargeReadLedgerRow(t, pool, server, player, base, 40)
	chargeReadRoot(t, pool, server, player, 40)
	c := context.Background()
	transaction, err := pool.Begin(c, tx.Options{Isolation: tx.RepeatableRead, ReadOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = transaction.Rollback(c) }()
	store := commerceprivilegestore.Store{}
	if got, err := store.PlayerChargeTx(c, transaction, player, base, base.Add(time.Hour)); err != nil || got != 40 {
		t.Fatalf("read-only PlayerChargeTx = %d, %v", got, err)
	}
	if got, err := store.ServerChargeTx(c, transaction, server, base, base.Add(time.Hour)); err != nil || got != 40 {
		t.Fatalf("read-only ServerChargeTx = %d, %v", got, err)
	}
	if got, err := store.PlayerChargedTx(c, transaction, player, base, base.Add(time.Hour)); err != nil || !got {
		t.Fatalf("read-only PlayerChargedTx = %v, %v", got, err)
	}
	if got, rooted, err := store.LifetimeChargeTx(c, transaction, player); err != nil || got != 40 || !rooted {
		t.Fatalf("read-only LifetimeChargeTx = (%d, %v, %v)", got, rooted, err)
	}
}
