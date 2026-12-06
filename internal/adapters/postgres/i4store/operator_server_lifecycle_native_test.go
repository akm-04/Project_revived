//go:build postgres

package i4store

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	pg "gxb.local/backend/v2/internal/adapters/postgres"
	"gxb.local/backend/v2/internal/application/operator"
	"gxb.local/backend/v2/internal/domain/logicalserver"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/tx"
)

func lifecycleDirectoryPool(t *testing.T) *pg.Pool {
	t.Helper()
	dsn := os.Getenv("GXB_I11A_O2_DSN")
	if dsn == "" {
		t.Skip("GXB_I11A_O2_DSN required (ops/testing/fresh_db.sh o2)")
	}
	pool, err := pg.Open(context.Background(), dsn, pg.PoolSettings{MaxConns: 4, MaxConnLifetime: time.Hour, MaxConnIdleTime: time.Minute, HealthCheckPeriod: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

// mid18RegionIDs reads the region list through the same function MID 18 calls.
func mid18RegionIDs(t *testing.T, pool *pg.Pool) map[int64]bool {
	t.Helper()
	ctx := context.Background()
	transaction, err := pool.Begin(ctx, tx.Options{Isolation: tx.RepeatableRead, ReadOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = transaction.Rollback(ctx) }()
	servers, err := loadVisibleServers(ctx, transaction)
	if err != nil {
		t.Fatal(err)
	}
	regions := make(map[int64]bool)
	for _, region := range logicalserver.ProjectMID18(servers, nil).Regions {
		regions[int64(region.RegionID)] = true
	}
	return regions
}

func storedLifecycleServer(t *testing.T, pool *pg.Pool, serverID int64) (int64, int64, string, bool, bool, bool) {
	t.Helper()
	var next, maximum int64
	var timeZone string
	var visible, existing, newCharacter bool
	err := pool.Raw().QueryRow(context.Background(), `SELECT next_player_id,max_player_id,time_zone,directory_visible,existing_login_allowed,new_character_allowed FROM logical_servers WHERE logical_server_id=$1`, serverID).Scan(&next, &maximum, &timeZone, &visible, &existing, &newCharacter)
	if err != nil {
		t.Fatal(err)
	}
	return next, maximum, timeZone, visible, existing, newCharacter
}

func TestCreateServerAppearsInMID18Native(t *testing.T) {
	pool := lifecycleDirectoryPool(t)
	ctx := context.Background()
	at := time.Now().UTC().Truncate(time.Second)
	transaction, err := pool.Begin(ctx, tx.Options{Isolation: tx.Serializable})
	if err != nil {
		t.Fatal(err)
	}
	created, err := ServerDirectoryReader{}.CreateServerTx(ctx, transaction, operator.ServerCreation{Name: "Native Visible", Visible: true, TimeZone: logicalserver.DefaultTimeZone, At: at})
	if err != nil {
		_ = transaction.Rollback(ctx)
		t.Fatal(err)
	}
	if err := transaction.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = pool.Raw().Exec(ctx, `DELETE FROM logical_servers WHERE logical_server_id=$1`, created.ServerID)
	})
	if created.Name != "Native Visible" || !created.Visible || created.TimeZone != "GMT+8" {
		t.Fatalf("created = %+v", created)
	}
	next, maximum, timeZone, visible, existing, newCharacter := storedLifecycleServer(t, pool, created.ServerID)
	if next != created.ServerID*100000+25001 || maximum != (created.ServerID+1)*100000-1 {
		t.Fatalf("band next=%d max=%d", next, maximum)
	}
	if timeZone != "GMT+8" || !visible || !existing || !newCharacter {
		t.Fatalf("stored flags zone=%q visible=%v existing=%v new=%v", timeZone, visible, existing, newCharacter)
	}
	if !mid18RegionIDs(t, pool)[created.ServerID] {
		t.Fatalf("server %d is missing from the MID 18 list", created.ServerID)
	}
}

func TestCreateHiddenServerStaysOutOfMID18Native(t *testing.T) {
	pool := lifecycleDirectoryPool(t)
	ctx := context.Background()
	at := time.Now().UTC().Truncate(time.Second)
	transaction, err := pool.Begin(ctx, tx.Options{Isolation: tx.Serializable})
	if err != nil {
		t.Fatal(err)
	}
	created, err := ServerDirectoryReader{}.CreateServerTx(ctx, transaction, operator.ServerCreation{Name: "Native Hidden", Visible: false, TimeZone: logicalserver.DefaultTimeZone, At: at})
	if err != nil {
		_ = transaction.Rollback(ctx)
		t.Fatal(err)
	}
	if err := transaction.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = pool.Raw().Exec(ctx, `DELETE FROM logical_servers WHERE logical_server_id=$1`, created.ServerID)
	})
	if created.Visible {
		t.Fatalf("hidden create reported visible: %+v", created)
	}
	_, _, _, visible, existing, newCharacter := storedLifecycleServer(t, pool, created.ServerID)
	if visible || existing || newCharacter {
		t.Fatalf("hidden create stored visible=%v existing=%v new=%v", visible, existing, newCharacter)
	}
	if mid18RegionIDs(t, pool)[created.ServerID] {
		t.Fatalf("hidden server %d is listed in MID 18", created.ServerID)
	}
}

func TestRetireServerHidesItAndKeepsPlayerRowsNative(t *testing.T) {
	pool := lifecycleDirectoryPool(t)
	ctx := context.Background()
	at := time.Now().UTC().Truncate(time.Second)
	transaction, err := pool.Begin(ctx, tx.Options{Isolation: tx.Serializable})
	if err != nil {
		t.Fatal(err)
	}
	created, err := ServerDirectoryReader{}.CreateServerTx(ctx, transaction, operator.ServerCreation{Name: "Native Retire", Visible: true, TimeZone: logicalserver.DefaultTimeZone, At: at})
	if err != nil {
		_ = transaction.Rollback(ctx)
		t.Fatal(err)
	}
	if err := transaction.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	accountID, err := ids.NewUUID()
	if err != nil {
		t.Fatal(err)
	}
	playerID := created.ServerID*100000 + 25001
	if _, err := pool.Raw().Exec(ctx, `INSERT INTO accounts(account_id,account_uid,status,created_at) VALUES($1::uuid,$2,'ACTIVE',$3)`, accountID.String(), "lifecycle-"+accountID.String(), at); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Raw().Exec(ctx, `INSERT INTO players(player_id,account_id,logical_server_id,created_at,bootstrap_profile_version) VALUES($1,$2::uuid,$3,$4,'native')`, playerID, accountID.String(), created.ServerID, at); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = pool.Raw().Exec(ctx, `DELETE FROM players WHERE player_id=$1`, playerID)
		_, _ = pool.Raw().Exec(ctx, `DELETE FROM accounts WHERE account_id=$1::uuid`, accountID.String())
		_, _ = pool.Raw().Exec(ctx, `DELETE FROM logical_servers WHERE logical_server_id=$1`, created.ServerID)
	})
	transaction, err = pool.Begin(ctx, tx.Options{Isolation: tx.Serializable})
	if err != nil {
		t.Fatal(err)
	}
	retired, err := ServerDirectoryReader{}.RetireServerTx(ctx, transaction, operator.ServerRetirement{ServerID: created.ServerID, ConfirmName: created.Name, At: at})
	if err != nil {
		_ = transaction.Rollback(ctx)
		t.Fatal(err)
	}
	if err := transaction.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if !retired.RetiredAt.Equal(at) || retired.VisibleServers < logicalserver.MinimumVisibleServers {
		t.Fatalf("retired = %+v", retired)
	}
	_, _, _, visible, existing, newCharacter := storedLifecycleServer(t, pool, created.ServerID)
	if visible || existing || newCharacter {
		t.Fatalf("retired row still admits: visible=%v existing=%v new=%v", visible, existing, newCharacter)
	}
	var retiredRaw any
	if err := pool.Raw().QueryRow(ctx, `SELECT retired_at FROM logical_servers WHERE logical_server_id=$1`, created.ServerID).Scan(&retiredRaw); err != nil {
		t.Fatal(err)
	}
	retiredAt, err := nullableTime(retiredRaw)
	if err != nil {
		t.Fatal(err)
	}
	if retiredAt == nil {
		t.Fatal("retired_at was not stored")
	}
	if mid18RegionIDs(t, pool)[created.ServerID] {
		t.Fatalf("retired server %d is still listed in MID 18", created.ServerID)
	}
	var players int
	if err := pool.Raw().QueryRow(ctx, `SELECT count(*) FROM players WHERE logical_server_id=$1`, created.ServerID).Scan(&players); err != nil {
		t.Fatal(err)
	}
	if players != 1 {
		t.Fatalf("retirement removed player rows: %d", players)
	}
}

func TestRetireServerRefusesBelowFourVisibleNative(t *testing.T) {
	pool := lifecycleDirectoryPool(t)
	ctx := context.Background()
	at := time.Now().UTC().Truncate(time.Second)
	transaction, err := pool.Begin(ctx, tx.Options{Isolation: tx.Serializable})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = transaction.Rollback(ctx) }()
	created, err := ServerDirectoryReader{}.CreateServerTx(ctx, transaction, operator.ServerCreation{Name: "Native Floor", Visible: true, TimeZone: logicalserver.DefaultTimeZone, At: at})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := transaction.Exec(ctx, `UPDATE logical_servers SET directory_visible=false WHERE logical_server_id<>$1`, created.ServerID); err != nil {
		t.Fatal(err)
	}
	_, err = ServerDirectoryReader{}.RetireServerTx(ctx, transaction, operator.ServerRetirement{ServerID: created.ServerID, ConfirmName: created.Name, At: at})
	var minimum *logicalserver.MinimumVisibleServersError
	if !errors.As(err, &minimum) || !errors.Is(err, logicalserver.ErrMinimumVisibleServers) {
		t.Fatalf("err = %v", err)
	}
	if minimum.Minimum != 4 || minimum.Visible != 0 {
		t.Fatalf("minimum error = %+v", minimum)
	}
}

func TestRetireServerChecksTheConfirmationNameNative(t *testing.T) {
	pool := lifecycleDirectoryPool(t)
	ctx := context.Background()
	at := time.Now().UTC().Truncate(time.Second)
	transaction, err := pool.Begin(ctx, tx.Options{Isolation: tx.Serializable})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = transaction.Rollback(ctx) }()
	created, err := ServerDirectoryReader{}.CreateServerTx(ctx, transaction, operator.ServerCreation{Name: "Native Confirm", Visible: true, TimeZone: logicalserver.DefaultTimeZone, At: at})
	if err != nil {
		t.Fatal(err)
	}
	_, err = ServerDirectoryReader{}.RetireServerTx(ctx, transaction, operator.ServerRetirement{ServerID: created.ServerID, ConfirmName: "Wrong Name", At: at})
	if !errors.Is(err, operator.ErrServerNameMismatch) {
		t.Fatalf("err = %v", err)
	}
	_, err = ServerDirectoryReader{}.RetireServerTx(ctx, transaction, operator.ServerRetirement{ServerID: created.ServerID + 1000, ConfirmName: "Missing", At: at})
	var missing *operator.ServerNotFoundError
	if !errors.As(err, &missing) {
		t.Fatalf("err = %v", err)
	}
}
