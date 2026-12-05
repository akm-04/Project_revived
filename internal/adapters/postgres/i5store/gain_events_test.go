package i5store

import (
	"context"
	"strings"
	"testing"
	"time"

	appevents "gxb.local/backend/v2/internal/application/events"
	"gxb.local/backend/v2/internal/domain/economy"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/tx"
)

var _ appevents.GainReads = Store{}

func gainArgs(t *testing.T, writes *stackWriteTx) []any {
	t.Helper()
	if len(writes.sql) == 0 || !strings.Contains(writes.sql[len(writes.sql)-1], "INSERT INTO player_gain_events") {
		t.Fatalf("no gain ledger write: sql=%v", writes.sql)
	}
	return writes.args
}

func TestSaveScalarTxAppendsGainOnlyOnIncrease(t *testing.T) {
	ctx := context.Background()
	pid := identity.PlayerID(100001)
	at := time.Unix(1700002000, 0).UTC()

	insert := &stackWriteTx{affected: 1}
	if err := (Store{}).SaveScalarTx(ctx, insert, economy.ScalarBalance{PlayerID: pid, ResourceKey: "coin", Amount: 70, StateVersion: 1, UpdatedAt: at}, false); err != nil {
		t.Fatal(err)
	}
	args := gainArgs(t, insert)
	if len(args) != 5 || args[0] != int64(pid) || args[1] != appevents.ScalarGainResource("coin") || !args[2].(time.Time).Equal(at) || args[3] != int64(70) || args[4] != int64(1) {
		t.Fatalf("insert gain args = %#v", args)
	}

	increase := &stackWriteTx{affected: 1, before: 100}
	if err := (Store{}).SaveScalarTx(ctx, increase, economy.ScalarBalance{PlayerID: pid, ResourceKey: "coin", Amount: 130, StateVersion: 7, UpdatedAt: at}, true); err != nil {
		t.Fatal(err)
	}
	args = gainArgs(t, increase)
	if len(args) != 5 || args[1] != appevents.ScalarGainResource("coin") || args[3] != int64(30) || args[4] != int64(7) {
		t.Fatalf("increase gain args = %#v", args)
	}

	decrease := &stackWriteTx{affected: 1, before: 100}
	if err := (Store{}).SaveScalarTx(ctx, decrease, economy.ScalarBalance{PlayerID: pid, ResourceKey: "coin", Amount: 60, StateVersion: 8, UpdatedAt: at}, true); err != nil {
		t.Fatal(err)
	}
	for _, statement := range decrease.sql {
		if strings.Contains(statement, "player_gain_events") {
			t.Fatalf("scalar decrease appended a gain: %v", decrease.sql)
		}
	}

}

func TestSaveStackTxAppendsGainOnlyOnIncrease(t *testing.T) {
	ctx := context.Background()
	pid := identity.PlayerID(100001)
	now := time.Unix(1700002000, 0).UTC()
	const itemID int64 = 50001317

	insert := &stackWriteTx{affected: 1}
	state := economy.StackState{PlayerID: pid, ItemID: itemID, Quantity: 5, StateVersion: 1, AcquiredAt: now, UpdatedAt: now}
	if err := (Store{}).SaveStackTx(ctx, insert, state, false); err != nil {
		t.Fatal(err)
	}
	args := gainArgs(t, insert)
	if len(args) != 5 || args[1] != appevents.ItemGainResource(itemID) || args[3] != int64(5) || args[4] != int64(1) {
		t.Fatalf("insert gain args = %#v", args)
	}

	increase := &stackWriteTx{affected: 1, before: 2}
	state.Quantity, state.StateVersion = 6, 3
	if err := (Store{}).SaveStackTx(ctx, increase, state, true); err != nil {
		t.Fatal(err)
	}
	args = gainArgs(t, increase)
	if len(args) != 5 || args[1] != appevents.ItemGainResource(itemID) || args[3] != int64(4) || args[4] != int64(3) {
		t.Fatalf("increase gain args = %#v", args)
	}

	decrease := &stackWriteTx{affected: 1, before: 9}
	state.Quantity, state.StateVersion = 6, 4
	if err := (Store{}).SaveStackTx(ctx, decrease, state, true); err != nil {
		t.Fatal(err)
	}
	for _, statement := range decrease.sql {
		if strings.Contains(statement, "player_gain_events") {
			t.Fatalf("stack decrease appended a gain: %v", decrease.sql)
		}
	}
}

func TestAppendTemporalGainTxWritesExactGrant(t *testing.T) {
	ctx := context.Background()
	pid := identity.PlayerID(100001)
	at := time.Unix(1700002000, 0).UTC()
	writes := &stackWriteTx{}
	if err := (Store{}).AppendTemporalGainTx(ctx, writes, pid, "energy", at, 35, 4); err != nil {
		t.Fatal(err)
	}
	args := gainArgs(t, writes)
	if len(args) != 5 || args[0] != int64(pid) || args[1] != appevents.TemporalGainResource("energy") || !args[2].(time.Time).Equal(at) || args[3] != int64(35) || args[4] != int64(4) {
		t.Fatalf("temporal gain args = %#v", args)
	}
	writes = &stackWriteTx{}
	if err := (Store{}).AppendTemporalGainTx(ctx, writes, pid, "energy", at, 0, 5); err != nil || len(writes.sql) != 0 {
		t.Fatalf("non-positive grant wrote a ledger row: %v %v", err, writes.sql)
	}
}

type gainWindowRow struct{ value int64 }

func (r gainWindowRow) Scan(dest ...any) error {
	*(dest[0].(*int64)) = r.value
	return nil
}

type gainWindowQueryer struct {
	row  tx.Row
	sql  string
	args []any
}

func (q *gainWindowQueryer) QueryRow(_ context.Context, sql string, args ...any) tx.Row {
	q.sql, q.args = sql, args
	return q.row
}

func TestGainWindowTxIsHalfOpenAndReadsOneResource(t *testing.T) {
	pid := identity.PlayerID(100001)
	from := time.Unix(1700002000, 0).UTC()
	to := from.Add(time.Minute)
	queryer := &gainWindowQueryer{row: gainWindowRow{value: 12}}
	total, err := (Store{}).GainWindowTx(context.Background(), queryer, pid, "scalar:coin", from, to)
	if err != nil || total != 12 {
		t.Fatalf("total=%d err=%v", total, err)
	}
	if !strings.Contains(queryer.sql, "player_gain_events") || !strings.Contains(queryer.sql, "at>=$3 AND at<$4") {
		t.Fatalf("window SQL = %q", queryer.sql)
	}
	if len(queryer.args) != 4 || queryer.args[3] != to.UTC() {
		t.Fatalf("window args = %#v", queryer.args)
	}

	empty := &gainWindowQueryer{row: gainWindowRow{value: 99}}
	if total, err := (Store{}).GainWindowTx(context.Background(), empty, pid, "scalar:coin", to, to); err != nil || total != 0 || empty.sql != "" {
		t.Fatalf("empty window total=%d err=%v sql=%q", total, err, empty.sql)
	}
}

func TestGainResourcesWindowTxSumsSetAndShortCircuits(t *testing.T) {
	pid := identity.PlayerID(100001)
	from := time.Unix(1700002000, 0).UTC()
	to := from.Add(time.Minute)
	resources := []string{appevents.ItemGainResource(50001317), appevents.ItemGainResource(50001318)}
	queryer := &gainWindowQueryer{row: gainWindowRow{value: 21}}
	total, err := (Store{}).GainResourcesWindowTx(context.Background(), queryer, pid, resources, from, to)
	if err != nil || total != 21 {
		t.Fatalf("total=%d err=%v", total, err)
	}
	if !strings.Contains(queryer.sql, "resource = ANY($2)") {
		t.Fatalf("set SQL = %q", queryer.sql)
	}
	if len(queryer.args) != 4 || queryer.args[1].([]string)[0] != resources[0] {
		t.Fatalf("set args = %#v", queryer.args)
	}

	blank := &gainWindowQueryer{row: gainWindowRow{value: 99}}
	if total, err := (Store{}).GainResourcesWindowTx(context.Background(), blank, pid, nil, from, to); err != nil || total != 0 || blank.sql != "" {
		t.Fatalf("empty set total=%d err=%v sql=%q", total, err, blank.sql)
	}
	inverted := &gainWindowQueryer{row: gainWindowRow{value: 99}}
	if total, err := (Store{}).GainResourcesWindowTx(context.Background(), inverted, pid, resources, to, from); err != nil || total != 0 || inverted.sql != "" {
		t.Fatalf("inverted window total=%d err=%v sql=%q", total, err, inverted.sql)
	}
}
