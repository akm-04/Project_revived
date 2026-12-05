//go:build postgres

package i5store_test

import (
	"context"
	"os"
	"testing"
	"time"

	pg "gxb.local/backend/v2/internal/adapters/postgres"
	"gxb.local/backend/v2/internal/adapters/postgres/i5store"
	appevents "gxb.local/backend/v2/internal/application/events"
	"gxb.local/backend/v2/internal/domain/economy"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/tx"
)

var spendCtx = context.Background()

var _ appevents.SpendReads = i5store.Store{}
var _ appevents.GainReads = i5store.Store{}

func spendPool(t *testing.T) *pg.Pool {
	t.Helper()
	dsn := os.Getenv("GXB_T0056_DSN")
	if dsn == "" {
		t.Skip("GXB_T0056_DSN not set")
	}
	p, err := pg.Open(spendCtx, dsn, pg.PoolSettings{MaxConns: 8, MaxConnLifetime: time.Hour, MaxConnIdleTime: time.Minute, HealthCheckPeriod: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.Close)
	return p
}

func spendPlayer(t *testing.T, p *pg.Pool) identity.PlayerID {
	t.Helper()
	account, err := ids.NewUUID()
	if err != nil {
		t.Fatal(err)
	}
	var pid int64
	if err := p.QueryRow(spendCtx, `UPDATE logical_servers SET next_player_id=next_player_id+1 WHERE logical_server_id=1 RETURNING next_player_id-1`).Scan(&pid); err != nil {
		t.Fatal(err)
	}
	for _, statement := range []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO accounts(account_id,account_uid,status,created_at)VALUES($1,$2,'ACTIVE',clock_timestamp())`, []any{account.String(), account.String()}},
		{`INSERT INTO players(player_id,account_id,logical_server_id,created_at,bootstrap_profile_version)VALUES($1,$2,1,clock_timestamp(),'t0056-native')`, []any{pid, account.String()}},
	} {
		if _, err := p.Raw().Exec(spendCtx, statement.sql, statement.args...); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		p.Raw().Exec(context.Background(), `DELETE FROM players WHERE player_id=$1`, pid)
		p.Raw().Exec(context.Background(), `DELETE FROM accounts WHERE account_id=$1::uuid`, account.String())
	})
	return identity.PlayerID(pid)
}

func spendExec(t *testing.T, p *pg.Pool, sql string, args ...any) {
	t.Helper()
	if _, err := p.Raw().Exec(spendCtx, sql, args...); err != nil {
		t.Fatal(err)
	}
}

func spendCommit(t *testing.T, p *pg.Pool, isolation tx.Isolation, work func(tx.Tx) error) {
	t.Helper()
	transaction, err := p.Begin(spendCtx, tx.Options{Isolation: isolation})
	if err != nil {
		t.Fatal(err)
	}
	if err := work(transaction); err != nil {
		transaction.Rollback(spendCtx)
		t.Fatal(err)
	}
	if err := transaction.Commit(spendCtx); err != nil {
		t.Fatal(err)
	}
}

func spendTotal(t *testing.T, store i5store.Store, q tx.Queryer, pid identity.PlayerID, resource string, from, to time.Time) int64 {
	t.Helper()
	total, err := store.SpendWindowTx(spendCtx, q, pid, resource, from, to)
	if err != nil {
		t.Fatal(err)
	}
	return total
}

func spendRows(t *testing.T, p *pg.Pool, pid identity.PlayerID, resource string) (count, amount int64) {
	t.Helper()
	if err := p.QueryRow(spendCtx, `SELECT count(*),COALESCE(SUM(amount),0) FROM player_spend_events WHERE player_id=$1 AND resource=$2`, int64(pid), resource).Scan(&count, &amount); err != nil {
		t.Fatal(err)
	}
	return count, amount
}

func TestSpendLedgerScalarDebitAppendsAndGrantDoesNot(t *testing.T) {
	p := spendPool(t)
	pid := spendPlayer(t, p)
	store := i5store.Store{}
	at := time.Now().UTC().Truncate(time.Microsecond)
	spendExec(t, p, `INSERT INTO player_currency_balances(player_id,resource_key,amount,state_version,updated_at)VALUES($1,'crystal',100,1,$2)`, int64(pid), at.Add(-time.Hour))

	spendCommit(t, p, tx.ReadCommitted, func(transaction tx.Tx) error {
		return store.SaveScalarTx(spendCtx, transaction, economy.ScalarBalance{PlayerID: pid, ResourceKey: "crystal", Amount: 60, StateVersion: 2, UpdatedAt: at}, true)
	})
	if count, amount := spendRows(t, p, pid, "scalar:crystal"); count != 1 || amount != 40 {
		t.Fatalf("debit ledger = %d rows %d amount", count, amount)
	}
	if total := spendTotal(t, store, p, pid, "scalar:crystal", at.Add(-time.Hour), at.Add(time.Hour)); total != 40 {
		t.Fatalf("window total = %d, want 40", total)
	}
	if total := spendTotal(t, store, p, pid, "scalar:gold", at.Add(-time.Hour), at.Add(time.Hour)); total != 0 {
		t.Fatalf("other resource total = %d", total)
	}

	spendCommit(t, p, tx.ReadCommitted, func(transaction tx.Tx) error {
		return store.SaveScalarTx(spendCtx, transaction, economy.ScalarBalance{PlayerID: pid, ResourceKey: "crystal", Amount: 90, StateVersion: 3, UpdatedAt: at.Add(time.Minute)}, true)
	})
	if count, amount := spendRows(t, p, pid, "scalar:crystal"); count != 1 || amount != 40 {
		t.Fatalf("grant appended to the ledger: %d rows %d amount", count, amount)
	}
}

func TestSpendLedgerStackDecreaseGrantAndDelete(t *testing.T) {
	p := spendPool(t)
	pid := spendPlayer(t, p)
	store := i5store.Store{}
	at := time.Now().UTC().Truncate(time.Microsecond)
	const itemID int64 = 50001317
	resource := "item:50001317"
	spendExec(t, p, `INSERT INTO player_item_stacks(player_id,item_id,quantity,state_version,acquired_at,updated_at)VALUES($1,$2,10,1,$3,$3)`, int64(pid), itemID, at.Add(-time.Hour))

	saveStack := func(quantity, version int64, exists bool, when time.Time) {
		t.Helper()
		spendCommit(t, p, tx.ReadCommitted, func(transaction tx.Tx) error {
			return store.SaveStackTx(spendCtx, transaction, economy.StackState{PlayerID: pid, ItemID: itemID, Quantity: quantity, StateVersion: version, AcquiredAt: at.Add(-time.Hour), UpdatedAt: when}, exists)
		})
	}
	saveStack(6, 2, true, at)
	if count, amount := spendRows(t, p, pid, resource); count != 1 || amount != 4 {
		t.Fatalf("stack decrease ledger = %d rows %d amount", count, amount)
	}
	saveStack(9, 3, true, at.Add(time.Minute))
	if count, amount := spendRows(t, p, pid, resource); count != 1 || amount != 4 {
		t.Fatalf("stack grant appended to the ledger: %d rows %d amount", count, amount)
	}
	saveStack(0, 4, true, at.Add(2*time.Minute))
	if count, amount := spendRows(t, p, pid, resource); count != 2 || amount != 13 {
		t.Fatalf("zero-quantity delete ledger = %d rows %d amount", count, amount)
	}

	// A fully deleted item restarts the row at version 1; the ledger version
	// must still be monotonic or the append collides with the previous life.
	saveStack(5, 1, false, at.Add(3*time.Minute))
	spendCommit(t, p, tx.ReadCommitted, func(transaction tx.Tx) error {
		return store.DeleteStackTx(spendCtx, transaction, economy.StackState{PlayerID: pid, ItemID: itemID, Quantity: 0, StateVersion: 2, AcquiredAt: at.Add(-time.Hour), UpdatedAt: at.Add(4 * time.Minute)})
	})
	if count, amount := spendRows(t, p, pid, resource); count != 3 || amount != 18 {
		t.Fatalf("reinserted delete ledger = %d rows %d amount", count, amount)
	}
	if total := spendTotal(t, store, p, pid, resource, at.Add(-time.Hour), at.Add(time.Hour)); total != 18 {
		t.Fatalf("stack window total = %d, want 18", total)
	}
}

func TestSpendWindowIsHalfOpen(t *testing.T) {
	p := spendPool(t)
	pid := spendPlayer(t, p)
	store := i5store.Store{}
	from := time.Now().UTC().Truncate(time.Microsecond)
	to := from.Add(time.Minute)
	spendExec(t, p, `INSERT INTO player_currency_balances(player_id,resource_key,amount,state_version,updated_at)VALUES($1,'crystal',100,1,$2)`, int64(pid), from.Add(-time.Hour))
	for _, step := range []struct {
		amount  int64
		version int64
		at      time.Time
	}{
		{70, 2, from},
		{50, 3, to},
	} {
		spendCommit(t, p, tx.ReadCommitted, func(transaction tx.Tx) error {
			return store.SaveScalarTx(spendCtx, transaction, economy.ScalarBalance{PlayerID: pid, ResourceKey: "crystal", Amount: step.amount, StateVersion: step.version, UpdatedAt: step.at}, true)
		})
	}
	if total := spendTotal(t, store, p, pid, "scalar:crystal", from, to); total != 30 {
		t.Fatalf("half-open total = %d, want 30 (at == from included, at == to excluded)", total)
	}
	if total := spendTotal(t, store, p, pid, "scalar:crystal", to, to); total != 0 {
		t.Fatalf("empty window total = %d", total)
	}
	if total := spendTotal(t, store, p, pid, "scalar:crystal", to, from); total != 0 {
		t.Fatalf("inverted window total = %d", total)
	}
}

func TestSpendWindowReadsOtherPlayerWhileOneSpendsSerializable(t *testing.T) {
	p := spendPool(t)
	spender := spendPlayer(t, p)
	reader := spendPlayer(t, p)
	store := i5store.Store{}
	at := time.Now().UTC().Truncate(time.Microsecond)
	for _, pid := range []identity.PlayerID{spender, reader} {
		spendExec(t, p, `INSERT INTO player_currency_balances(player_id,resource_key,amount,state_version,updated_at)VALUES($1,'crystal',100,1,$2)`, int64(pid), at.Add(-time.Hour))
	}

	spendTx, err := p.Begin(spendCtx, tx.Options{Isolation: tx.Serializable})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SaveScalarTx(spendCtx, spendTx, economy.ScalarBalance{PlayerID: spender, ResourceKey: "crystal", Amount: 70, StateVersion: 2, UpdatedAt: at}, true); err != nil {
		t.Fatal(err)
	}
	readTx, err := p.Begin(spendCtx, tx.Options{Isolation: tx.Serializable})
	if err != nil {
		t.Fatal(err)
	}
	if total := spendTotal(t, store, readTx, reader, "scalar:crystal", at.Add(-time.Hour), at.Add(time.Hour)); total != 0 {
		t.Fatalf("other player's window = %d", total)
	}
	if err := spendTx.Commit(spendCtx); err != nil {
		t.Fatal(err)
	}
	if err := readTx.Commit(spendCtx); err != nil {
		t.Fatalf("serializable window read escalated: %v", err)
	}
	if total := spendTotal(t, store, p, spender, "scalar:crystal", at.Add(-time.Hour), at.Add(time.Hour)); total != 30 {
		t.Fatalf("committed spend total = %d", total)
	}
}

func TestAppendTemporalSpendTxAndTemporalWindow(t *testing.T) {
	p := spendPool(t)
	pid := spendPlayer(t, p)
	store := i5store.Store{}
	at := time.Now().UTC().Truncate(time.Microsecond)
	resource := appevents.TemporalSpendResource("energy")
	spendCommit(t, p, tx.ReadCommitted, func(transaction tx.Tx) error {
		return store.AppendTemporalSpendTx(spendCtx, transaction, pid, "energy", at, 35, 4)
	})
	if count, amount := spendRows(t, p, pid, resource); count != 1 || amount != 35 {
		t.Fatalf("temporal ledger = %d rows %d amount", count, amount)
	}
	if total := spendTotal(t, store, p, pid, resource, at.Add(-time.Hour), at.Add(time.Hour)); total != 35 {
		t.Fatalf("temporal window total = %d, want 35", total)
	}

	spendCommit(t, p, tx.ReadCommitted, func(transaction tx.Tx) error {
		return store.AppendTemporalSpendTx(spendCtx, transaction, pid, "energy", at.Add(time.Minute), 0, 5)
	})
	if count, amount := spendRows(t, p, pid, resource); count != 1 || amount != 35 {
		t.Fatalf("non-positive temporal debit appended: %d rows %d amount", count, amount)
	}
}
func gainTotal(t *testing.T, store i5store.Store, q tx.Queryer, pid identity.PlayerID, resource string, from, to time.Time) int64 {
	t.Helper()
	total, err := store.GainWindowTx(spendCtx, q, pid, resource, from, to)
	if err != nil {
		t.Fatal(err)
	}
	return total
}

func gainRows(t *testing.T, p *pg.Pool, pid identity.PlayerID, resource string) (count, amount int64) {
	t.Helper()
	if err := p.QueryRow(spendCtx, `SELECT count(*),COALESCE(SUM(amount),0) FROM player_gain_events WHERE player_id=$1 AND resource=$2`, int64(pid), resource).Scan(&count, &amount); err != nil {
		t.Fatal(err)
	}
	return count, amount
}

func TestGainLedgerScalarInsertIncreaseAndDebit(t *testing.T) {
	p := spendPool(t)
	pid := spendPlayer(t, p)
	store := i5store.Store{}
	at := time.Now().UTC().Truncate(time.Microsecond)

	spendCommit(t, p, tx.ReadCommitted, func(transaction tx.Tx) error {
		return store.SaveScalarTx(spendCtx, transaction, economy.ScalarBalance{PlayerID: pid, ResourceKey: "coin", Amount: 70, StateVersion: 1, UpdatedAt: at}, false)
	})
	if count, amount := gainRows(t, p, pid, "scalar:coin"); count != 1 || amount != 70 {
		t.Fatalf("insert gain ledger = %d rows %d amount", count, amount)
	}

	spendCommit(t, p, tx.ReadCommitted, func(transaction tx.Tx) error {
		return store.SaveScalarTx(spendCtx, transaction, economy.ScalarBalance{PlayerID: pid, ResourceKey: "coin", Amount: 100, StateVersion: 2, UpdatedAt: at.Add(time.Minute)}, true)
	})
	if count, amount := gainRows(t, p, pid, "scalar:coin"); count != 2 || amount != 100 {
		t.Fatalf("increase gain ledger = %d rows %d amount", count, amount)
	}

	spendCommit(t, p, tx.ReadCommitted, func(transaction tx.Tx) error {
		return store.SaveScalarTx(spendCtx, transaction, economy.ScalarBalance{PlayerID: pid, ResourceKey: "coin", Amount: 90, StateVersion: 3, UpdatedAt: at.Add(2 * time.Minute)}, true)
	})
	if count, amount := gainRows(t, p, pid, "scalar:coin"); count != 2 || amount != 100 {
		t.Fatalf("scalar debit appended a gain: %d rows %d amount", count, amount)
	}
	if total := gainTotal(t, store, p, pid, "scalar:coin", at.Add(-time.Hour), at.Add(time.Hour)); total != 100 {
		t.Fatalf("gain window total = %d, want 100", total)
	}
}

func TestGainLedgerStackInsertIncreaseAndDebit(t *testing.T) {
	p := spendPool(t)
	pid := spendPlayer(t, p)
	store := i5store.Store{}
	at := time.Now().UTC().Truncate(time.Microsecond)
	const itemID int64 = 50001317
	resource := appevents.ItemGainResource(itemID)

	saveStack := func(quantity, version int64, exists bool, when time.Time) {
		t.Helper()
		spendCommit(t, p, tx.ReadCommitted, func(transaction tx.Tx) error {
			return store.SaveStackTx(spendCtx, transaction, economy.StackState{PlayerID: pid, ItemID: itemID, Quantity: quantity, StateVersion: version, AcquiredAt: at, UpdatedAt: when}, exists)
		})
	}
	saveStack(5, 1, false, at)
	if count, amount := gainRows(t, p, pid, resource); count != 1 || amount != 5 {
		t.Fatalf("stack insert gain ledger = %d rows %d amount", count, amount)
	}
	saveStack(9, 2, true, at.Add(time.Minute))
	if count, amount := gainRows(t, p, pid, resource); count != 2 || amount != 9 {
		t.Fatalf("stack increase gain ledger = %d rows %d amount", count, amount)
	}
	saveStack(7, 3, true, at.Add(2*time.Minute))
	if count, amount := gainRows(t, p, pid, resource); count != 2 || amount != 9 {
		t.Fatalf("stack debit appended a gain: %d rows %d amount", count, amount)
	}
	if total := gainTotal(t, store, p, pid, resource, at.Add(-time.Hour), at.Add(time.Hour)); total != 9 {
		t.Fatalf("stack gain window total = %d, want 9", total)
	}
}

func TestGainResourcesWindowIsHalfOpenAcrossSet(t *testing.T) {
	p := spendPool(t)
	pid := spendPlayer(t, p)
	store := i5store.Store{}
	from := time.Now().UTC().Truncate(time.Microsecond)
	to := from.Add(time.Minute)
	for _, step := range []struct {
		key     string
		amount  int64
		version int64
		at      time.Time
	}{
		{"50001317", 7, 1, from},
		{"50001318", 5, 2, to},
	} {
		spendCommit(t, p, tx.ReadCommitted, func(transaction tx.Tx) error {
			return store.AppendTemporalGainTx(spendCtx, transaction, pid, step.key, step.at, step.amount, step.version)
		})
	}
	resources := []string{"temporal:50001317", "temporal:50001318"}
	total, err := store.GainResourcesWindowTx(spendCtx, p, pid, resources, from, to)
	if err != nil || total != 7 {
		t.Fatalf("half-open set total = %d err=%v, want 7 (at == from included, at == to excluded)", total, err)
	}
	if total, err := store.GainResourcesWindowTx(spendCtx, p, pid, nil, from, to); err != nil || total != 0 {
		t.Fatalf("empty set total = %d err=%v", total, err)
	}
	if total, err := store.GainResourcesWindowTx(spendCtx, p, pid, resources, to, from); err != nil || total != 0 {
		t.Fatalf("inverted set total = %d err=%v", total, err)
	}
}
