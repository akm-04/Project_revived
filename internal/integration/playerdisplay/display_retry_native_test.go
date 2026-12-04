//go:build postgres

package playerdisplay_test

import (
	"context"
	"errors"
	"strconv"
	"testing"
	"time"

	"gxb.local/backend/v2/internal/application/playerdisplay"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// A charged rename's first Serializable transaction reserves admission, before mutation attempts.
type displayRetryAborts struct {
	tx.Beginner
	serializable int
	mutations    int
	abortedAt    time.Time
	gaps         []displayRetryGap
}

type displayRetryGap struct {
	abortedAt time.Time
	retriedAt time.Time
}

func (database *displayRetryAborts) Begin(executionContext context.Context, options tx.Options) (tx.Tx, error) {
	if options.Isolation != tx.Serializable {
		return database.Beginner.Begin(executionContext, options)
	}
	database.serializable++
	fault := false
	if database.serializable > 1 {
		database.mutations++
		if !database.abortedAt.IsZero() {
			database.gaps = append(database.gaps, displayRetryGap{abortedAt: database.abortedAt, retriedAt: time.Now()})
			database.abortedAt = time.Time{}
		}
		fault = database.mutations <= 3
	}
	transaction, transactionError := database.Beginner.Begin(executionContext, options)
	if transactionError != nil {
		return nil, transactionError
	}
	return displayRetryAbortTransaction{Tx: transaction, owner: database, fault: fault}, nil
}

type displayRetryAbortTransaction struct {
	tx.Tx
	owner *displayRetryAborts
	fault bool
}

func (transaction displayRetryAbortTransaction) Commit(executionContext context.Context) error {
	if !transaction.fault {
		return transaction.Tx.Commit(executionContext)
	}
	if transactionError := transaction.Tx.Rollback(executionContext); transactionError != nil {
		return transactionError
	}
	transaction.owner.abortedAt = time.Now()
	return tx.MarkDefiniteAbort(errors.New("injected serialization failure"))
}

func TestDisplaySerializationRetrySurvivesDefiniteAborts(test *testing.T) {
	database := pool(test)
	installed(test, database)
	playerActor := actor(test, database)
	if _, executionError := service(database, database).Execute(ctx, playerActor, playerdisplay.Command{Kind: "rename", Name: "Initial"}, op()); executionError != nil {
		test.Fatal(executionError)
	}
	command := playerdisplay.Command{Kind: "rename", Name: "Charged"}
	original := op()
	faults := &displayRetryAborts{Beginner: database}
	result, executionError := service(database, faults).Execute(ctx, playerActor, command, original)
	if executionError != nil {
		test.Fatalf("charged rename after three definite aborts: %v (mutation attempts %d)", executionError, faults.mutations)
	}
	if faults.mutations != 4 {
		test.Fatalf("mutation attempts %d want 4", faults.mutations)
	}
	if !result.Changed || result.ProfileVersion != 3 || result.Wire["player_name"] != "Charged" {
		test.Fatalf("charged result %+v", result)
	}
	if result.Operation.ID != original.ID || !result.Operation.StartedAt.Equal(original.StartedAt) || result.DecisionAt.IsZero() {
		test.Fatalf("operation/decision identity %+v", result.Operation)
	}
	if len(faults.gaps) != 3 {
		test.Fatalf("observed %d backoff gaps, want 3", len(faults.gaps))
	}
	// The jitter floors are base/2, base and 2*base; upper deadlines would make this load-sensitive.
	for index, floor := range []time.Duration{10 * time.Millisecond, 20 * time.Millisecond, 40 * time.Millisecond} {
		gap := faults.gaps[index]
		if gap.retriedAt.Before(gap.abortedAt.Add(floor)) {
			test.Fatalf("backoff gap %d = %v, below %v", index, gap.retriedAt.Sub(gap.abortedAt), floor)
		}
	}
	var amount int64
	if executionError := database.QueryRow(ctx, `SELECT amount FROM player_currency_balances WHERE player_id=$1 AND resource_key='crystal'`, int64(playerActor.PlayerID)).Scan(&amount); executionError != nil || amount != 900 {
		test.Fatalf("charged rename debit %d err %v", amount, executionError)
	}
	if x := state(test, database, playerActor); x.Basis.Profile.DisplayName != "Charged" || x.Basis.Profile.StateVersion != 3 {
		test.Fatalf("profile %+v", x.Basis.Profile)
	}
	var receipts int
	if executionError := database.QueryRow(ctx, `SELECT count(*) FROM gxb_operation_receipts WHERE owner_kind='player' AND owner_key=$1 AND domain='player-display' AND operation='rename' AND semantic_key=$2`, strconv.FormatInt(int64(playerActor.PlayerID), 10), original.ID.String()).Scan(&receipts); executionError != nil || receipts != 1 {
		test.Fatalf("operation receipts %d err %v", receipts, executionError)
	}
	var started time.Time
	if executionError := database.QueryRow(ctx, `SELECT operation_started_at FROM gxb_operation_receipts WHERE owner_kind='player' AND owner_key=$1 AND domain='player-display' AND operation='rename' AND semantic_key=$2`, strconv.FormatInt(int64(playerActor.PlayerID), 10), original.ID.String()).Scan(&started); executionError != nil || !started.Equal(original.StartedAt) {
		test.Fatalf("receipt operation start %v err %v", started, executionError)
	}
	before := faults.serializable
	replay, executionError := service(database, faults).Execute(ctx, playerActor, command, original)
	if executionError != nil {
		test.Fatal("exact replay", executionError)
	}
	if replay.Operation.ID != result.Operation.ID || !replay.Operation.StartedAt.Equal(result.Operation.StartedAt) || !replay.DecisionAt.Equal(result.DecisionAt) || replay.Revision != result.Revision || replay.ProfileVersion != result.ProfileVersion || replay.Wire["player_name"] != result.Wire["player_name"] {
		test.Fatalf("replay identity %+v want %+v", replay, result)
	}
	if faults.serializable != before {
		test.Fatalf("replay opened %d new Serializable transactions", faults.serializable-before)
	}
	if executionError := database.QueryRow(ctx, `SELECT amount FROM player_currency_balances WHERE player_id=$1 AND resource_key='crystal'`, int64(playerActor.PlayerID)).Scan(&amount); executionError != nil || amount != 900 {
		test.Fatalf("replay debit %d err %v", amount, executionError)
	}
}
