package i5store

import (
	"context"
	"strings"
	"testing"
	"time"

	appevents "gxb.local/backend/v2/internal/application/events"
	"gxb.local/backend/v2/internal/domain/identity"
)

var _ appevents.SpendReads = Store{}

func TestAppendTemporalSpendTxWritesExactDebit(t *testing.T) {
	ctx := context.Background()
	pid := identity.PlayerID(100001)
	at := time.Unix(1700002000, 0).UTC()
	writes := &stackWriteTx{}
	if err := (Store{}).AppendTemporalSpendTx(ctx, writes, pid, "energy", at, 35, 4); err != nil {
		t.Fatal(err)
	}
	if len(writes.sql) != 1 || !strings.Contains(writes.sql[0], "INSERT INTO player_spend_events") {
		t.Fatalf("ledger writes = %v", writes.sql)
	}
	if len(writes.args) != 5 || writes.args[0] != int64(pid) || writes.args[1] != appevents.TemporalSpendResource("energy") || !writes.args[2].(time.Time).Equal(at) || writes.args[3] != int64(35) || writes.args[4] != int64(4) {
		t.Fatalf("ledger args = %#v", writes.args)
	}
	writes = &stackWriteTx{}
	if err := (Store{}).AppendTemporalSpendTx(ctx, writes, pid, "energy", at, 0, 5); err != nil || len(writes.sql) != 0 {
		t.Fatalf("non-positive debit wrote a ledger row: %v %v", err, writes.sql)
	}
}
