//go:build postgres

package playerdisplay_test

import (
	"context"
	"errors"
	"strconv"
	"testing"
	"time"

	app "gxb.local/backend/v2/internal/application/playerdisplay"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// displayRetryAborts injects authoritative definite aborts at the semantic
// COMMIT boundary of the charged display mutation. It wraps the real
// PostgreSQL Beginner; only Serializable transactions are observed. A charged
// rename's first Serializable transaction prepares its admission, so the
// following four are the semantic mutation attempts: three injected aborts and
// the real commit.
type displayRetryAborts struct {
	tx.Beginner
	serializable int
	mutations    int
	abortedAt    time.Time
	gaps         []time.Duration
}

func (d *displayRetryAborts) Begin(c context.Context, o tx.Options) (tx.Tx, error) {
	if o.Isolation != tx.Serializable {
		return d.Beginner.Begin(c, o)
	}
	d.serializable++
	fault := false
	if d.serializable > 1 {
		d.mutations++
		if !d.abortedAt.IsZero() {
			d.gaps = append(d.gaps, time.Since(d.abortedAt))
			d.abortedAt = time.Time{}
		}
		fault = d.mutations <= 3
	}
	t, e := d.Beginner.Begin(c, o)
	if e != nil {
		return nil, e
	}
	return displayRetryAbortTx{Tx: t, owner: d, fault: fault}, nil
}

type displayRetryAbortTx struct {
	tx.Tx
	owner *displayRetryAborts
	fault bool
}

func (t displayRetryAbortTx) Commit(c context.Context) error {
	if !t.fault {
		return t.Tx.Commit(c)
	}
	if e := t.Tx.Rollback(c); e != nil {
		return e
	}
	t.owner.abortedAt = time.Now()
	return tx.MarkDefiniteAbort(errors.New("injected serialization failure"))
}

func TestDisplaySerializationRetrySurvivesDefiniteAborts(t *testing.T) {
	p := pool(t)
	installed(t, p)
	a := actor(t, p)
	if _, e := service(p, p).Execute(ctx, a, app.Command{Kind: "rename", Name: "Initial"}, op()); e != nil {
		t.Fatal(e)
	}
	q := app.Command{Kind: "rename", Name: "Charged"}
	original := op()
	faults := &displayRetryAborts{Beginner: p}
	r, e := service(p, faults).Execute(ctx, a, q, original)
	if e != nil {
		t.Fatalf("charged rename after three definite aborts: %v (mutation attempts %d)", e, faults.mutations)
	}
	if faults.mutations != 4 {
		t.Fatalf("mutation attempts %d want 4", faults.mutations)
	}
	if !r.Changed || r.ProfileVersion != 3 || r.Wire["player_name"] != "Charged" {
		t.Fatalf("charged result %+v", r)
	}
	if r.Operation.ID != original.ID || !r.Operation.StartedAt.Equal(original.StartedAt) || r.DecisionAt.IsZero() {
		t.Fatalf("operation/decision identity %+v", r.Operation)
	}
	if len(faults.gaps) != 3 {
		t.Fatalf("observed backoff gaps %v", faults.gaps)
	}
	// The runner's bounded policy floors are base/2, base, 2*base before the
	// 80ms cap: 10ms, 20ms, 40ms. Lower bounds only; no upper deadline.
	for i, floor := range []time.Duration{10 * time.Millisecond, 20 * time.Millisecond, 40 * time.Millisecond} {
		if faults.gaps[i] < floor {
			t.Fatalf("backoff gap %d = %v, below %v", i, faults.gaps[i], floor)
		}
	}
	var amount int64
	if e := p.QueryRow(ctx, `SELECT amount FROM player_currency_balances WHERE player_id=$1 AND resource_key='crystal'`, int64(a.PlayerID)).Scan(&amount); e != nil || amount != 900 {
		t.Fatalf("charged rename debit %d err %v", amount, e)
	}
	if x := state(t, p, a); x.Basis.Profile.DisplayName != "Charged" || x.Basis.Profile.StateVersion != 3 {
		t.Fatalf("profile %+v", x.Basis.Profile)
	}
	var receipts int
	if e := p.QueryRow(ctx, `SELECT count(*) FROM gxb_operation_receipts WHERE owner_kind='player' AND owner_key=$1 AND domain='player-display' AND operation='rename' AND semantic_key=$2`, strconv.FormatInt(int64(a.PlayerID), 10), original.ID.String()).Scan(&receipts); e != nil || receipts != 1 {
		t.Fatalf("operation receipts %d err %v", receipts, e)
	}
	var started time.Time
	if e := p.QueryRow(ctx, `SELECT operation_started_at FROM gxb_operation_receipts WHERE owner_kind='player' AND owner_key=$1 AND domain='player-display' AND operation='rename' AND semantic_key=$2`, strconv.FormatInt(int64(a.PlayerID), 10), original.ID.String()).Scan(&started); e != nil || !started.Equal(original.StartedAt) {
		t.Fatalf("receipt operation start %v err %v", started, e)
	}
	before := faults.serializable
	replay, e := service(p, p).Execute(ctx, a, q, original)
	if e != nil {
		t.Fatal("exact replay", e)
	}
	if replay.Operation.ID != r.Operation.ID || !replay.Operation.StartedAt.Equal(r.Operation.StartedAt) || !replay.DecisionAt.Equal(r.DecisionAt) || replay.Revision != r.Revision || replay.ProfileVersion != r.ProfileVersion || replay.Wire["player_name"] != r.Wire["player_name"] {
		t.Fatalf("replay identity %+v want %+v", replay, r)
	}
	if faults.serializable != before {
		t.Fatalf("replay opened %d new Serializable transactions", faults.serializable-before)
	}
	if e := p.QueryRow(ctx, `SELECT amount FROM player_currency_balances WHERE player_id=$1 AND resource_key='crystal'`, int64(a.PlayerID)).Scan(&amount); e != nil || amount != 900 {
		t.Fatalf("replay debit %d err %v", amount, e)
	}
}
