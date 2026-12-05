package eventstore

import (
	"context"
	"errors"
	"testing"
	"time"

	appevents "gxb.local/backend/v2/internal/application/events"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/tx"
)

type countingFactQueryer struct{ calls int }

func (q *countingFactQueryer) QueryRow(context.Context, string, ...any) tx.Row {
	q.calls++
	return failingFactRow{}
}

type failingFactRow struct{}

func (failingFactRow) Scan(...any) error { return errors.New("the invalid read reached the query") }

func TestFactReadsEmptyWindowReturnsZeroWithoutQuery(t *testing.T) {
	at := time.Date(2026, 12, 5, 3, 0, 0, 0, time.UTC)
	for name, read := range map[string]func(context.Context, tx.Queryer, identity.PlayerID, string, time.Time, time.Time) (int64, error){
		"sum":   (Store{}).SumFactDeltaTx,
		"max":   (Store{}).MaxFactValueTx,
		"count": (Store{}).CountFactsTx,
	} {
		for _, window := range [][2]time.Time{{at, at}, {at, at.Add(-time.Hour)}} {
			queryer := &countingFactQueryer{}
			value, err := read(context.Background(), queryer, identity.PlayerID(11), "PVP_FIGHT", window[0], window[1])
			if err != nil || value != 0 {
				t.Fatalf("%s window %s..%s = %d, %v; want 0, nil", name, window[0], window[1], value, err)
			}
			if queryer.calls != 0 {
				t.Fatalf("%s empty window ran %d queries", name, queryer.calls)
			}
		}
	}
}

func TestFactReadsRejectInvalidIdentityBeforeQuery(t *testing.T) {
	at := time.Date(2026, 12, 5, 3, 0, 0, 0, time.UTC)
	queryer := &countingFactQueryer{}
	if _, err := (Store{}).SumFactDeltaTx(context.Background(), queryer, 0, "PVP_FIGHT", at, at.Add(time.Hour)); !errors.Is(err, errInvalid) {
		t.Fatalf("invalid player = %v, want errInvalid", err)
	}
	if _, err := (Store{}).CountFactsTx(context.Background(), queryer, 11, "", at, at.Add(time.Hour)); !errors.Is(err, errInvalid) {
		t.Fatalf("empty kind = %v, want errInvalid", err)
	}
	if queryer.calls != 0 {
		t.Fatalf("invalid reads ran %d queries", queryer.calls)
	}
}

func TestHasRunningOccurrenceRejectsInvalidServerBeforeQuery(t *testing.T) {
	queryer := &countingFactQueryer{}
	if _, err := (Store{}).HasRunningOccurrenceTx(context.Background(), queryer, 0, time.Now()); !errors.Is(err, errInvalid) {
		t.Fatalf("invalid server = %v, want errInvalid", err)
	}
	if queryer.calls != 0 {
		t.Fatalf("invalid server ran %d queries", queryer.calls)
	}
}

func TestInsertPlayerFactRejectsInvalidRowBeforeWrite(t *testing.T) {
	transaction := &recordingFactTx{}
	if _, err := (Store{}).InsertPlayerFactTx(context.Background(), transaction, appevents.PlayerFactRow{}); !errors.Is(err, errInvalid) {
		t.Fatalf("empty row = %v, want errInvalid", err)
	}
	if transaction.execCalls != 0 {
		t.Fatalf("invalid row ran %d writes", transaction.execCalls)
	}
}

type fakeCommandTag struct{ rows int64 }

func (t fakeCommandTag) RowsAffected() int64 { return t.rows }

type recordingFactTx struct {
	execCalls int
	statement string
	args      []any
	rows      int64
}

func (t *recordingFactTx) QueryRow(context.Context, string, ...any) tx.Row { return failingFactRow{} }
func (t *recordingFactTx) Exec(_ context.Context, statement string, args ...any) (tx.CommandTag, error) {
	t.execCalls++
	t.statement, t.args, t.rows = statement, args, 3
	return fakeCommandTag{rows: 3}, nil
}
func (t *recordingFactTx) Commit(context.Context) error   { return nil }
func (t *recordingFactTx) Rollback(context.Context) error { return nil }

func TestPurgeEventPlayerFactsIsBoundedAndReturnsRows(t *testing.T) {
	transaction := &recordingFactTx{}
	cutoff := time.Date(2026, 11, 20, 3, 0, 0, 0, time.UTC)
	removed, err := (Store{}).PurgeEventPlayerFactsBeforeTx(context.Background(), transaction, cutoff, 500)
	if err != nil {
		t.Fatal(err)
	}
	if removed != 3 {
		t.Fatalf("purged %d rows, want 3", removed)
	}
	if transaction.execCalls != 1 || len(transaction.args) != 2 {
		t.Fatalf("purge exec calls %d args %v", transaction.execCalls, transaction.args)
	}
	if transaction.args[0] != cutoff || transaction.args[1] != 500 {
		t.Fatalf("purge args = %v, want cutoff and limit", transaction.args)
	}
	if _, err := (Store{}).PurgeEventPlayerFactsBeforeTx(context.Background(), transaction, cutoff, 0); !errors.Is(err, errInvalid) {
		t.Fatalf("zero limit = %v, want errInvalid", err)
	}
}
