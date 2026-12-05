package events

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/domain/objective"
	"gxb.local/backend/v2/internal/foundation/clock"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/policy"
	"gxb.local/backend/v2/internal/foundation/tx"
)

type fakeFactServers struct {
	server identity.LogicalServerID
	found  bool
	err    error
}

func (s fakeFactServers) ServerTx(context.Context, tx.Queryer, identity.PlayerID) (identity.LogicalServerID, bool, error) {
	return s.server, s.found, s.err
}

type fakeFactWriter struct {
	running      bool
	hasErr       error
	runningCalls int
	insertCalls  int
	rows         []PlayerFactRow
	keys         map[string]bool
}

func newFakeFactWriter(running bool) *fakeFactWriter {
	return &fakeFactWriter{running: running, keys: map[string]bool{}}
}

func (w *fakeFactWriter) HasRunningOccurrenceTx(context.Context, tx.Queryer, identity.LogicalServerID, time.Time) (bool, error) {
	w.runningCalls++
	return w.running, w.hasErr
}

func (w *fakeFactWriter) InsertPlayerFactTx(_ context.Context, _ tx.Tx, row PlayerFactRow) (bool, error) {
	w.insertCalls++
	if w.keys[row.FactKey] {
		return false, nil
	}
	w.keys[row.FactKey] = true
	w.rows = append(w.rows, row)
	return true, nil
}

func factTestOperation(t *testing.T, at time.Time) operation.Context {
	t.Helper()
	op, err := (operation.Factory{Clock: clock.Fixed{T: at}}).New(policy.Set{})
	if err != nil {
		t.Fatal(err)
	}
	return op
}

func factTestFact(playerID identity.PlayerID, key, kind string) objective.Fact {
	return objective.Fact{PlayerID: playerID, SourceDomain: "battle", SourceBusinessKey: key, Kind: kind, Delta: 1, Value: 1}
}

func TestFactObserverSkipsWritesWhenNoOccurrenceRuns(t *testing.T) {
	writer := newFakeFactWriter(false)
	observer := FactObserver{Servers: fakeFactServers{server: 7, found: true}, Store: writer}
	at := time.Date(2026, 12, 5, 3, 0, 0, 0, time.UTC)

	if err := observer.ObserveTx(context.Background(), nil, factTestOperation(t, at), factTestFact(11, "a", "PVP_FIGHT"), factTestFact(11, "b", "PVP_FIGHT")); err != nil {
		t.Fatal(err)
	}
	if len(writer.rows) != 0 || writer.insertCalls != 0 {
		t.Fatalf("no running occurrence wrote %d rows", len(writer.rows))
	}
	if writer.runningCalls != 1 {
		t.Fatalf("running check ran %d times, want one cached check", writer.runningCalls)
	}
}

func TestFactObserverAppendsKeyedFactsAndIgnoresDuplicates(t *testing.T) {
	writer := newFakeFactWriter(true)
	observer := FactObserver{Servers: fakeFactServers{server: 7, found: true}, Store: writer}
	at := time.Date(2026, 12, 5, 3, 0, 0, 0, time.UTC)
	op := factTestOperation(t, at)
	first := factTestFact(11, "battle-1", "PVP_FIGHT")
	second := factTestFact(11, "battle-2", "PVP_FIGHT")

	if err := observer.ObserveTx(context.Background(), nil, op, first, second); err != nil {
		t.Fatal(err)
	}
	if len(writer.rows) != 2 {
		t.Fatalf("appended %d rows, want 2", len(writer.rows))
	}
	firstKey, err := first.Key()
	if err != nil {
		t.Fatal(err)
	}
	if writer.rows[0].FactKey != firstKey {
		t.Fatalf("fact key %q, want %q", writer.rows[0].FactKey, firstKey)
	}
	if !writer.rows[0].OccurredAt.Equal(at) {
		t.Fatalf("occurred_at %s, want %s", writer.rows[0].OccurredAt, at)
	}

	if err := observer.ObserveTx(context.Background(), nil, op, first, second); err != nil {
		t.Fatal(err)
	}
	if len(writer.rows) != 2 {
		t.Fatalf("replayed facts appended %d rows, want the 2 originals", len(writer.rows))
	}
}

func TestFactObserverSkipsUnknownPlayer(t *testing.T) {
	writer := newFakeFactWriter(true)
	observer := FactObserver{Servers: fakeFactServers{found: false}, Store: writer}
	at := time.Date(2026, 12, 5, 3, 0, 0, 0, time.UTC)

	if err := observer.ObserveTx(context.Background(), nil, factTestOperation(t, at), factTestFact(11, "a", "PVP_FIGHT")); err != nil {
		t.Fatal(err)
	}
	if writer.runningCalls != 0 || len(writer.rows) != 0 {
		t.Fatalf("unknown player ran %d running checks and wrote %d rows", writer.runningCalls, len(writer.rows))
	}
}

func TestFactObserverFailsLoudlyWhenUnconfigured(t *testing.T) {
	at := time.Date(2026, 12, 5, 3, 0, 0, 0, time.UTC)
	op := factTestOperation(t, at)
	fact := factTestFact(11, "a", "PVP_FIGHT")
	for name, observer := range map[string]FactObserver{
		"store missing":   {Servers: fakeFactServers{server: 7, found: true}},
		"servers missing": {Store: newFakeFactWriter(true)},
	} {
		err := observer.ObserveTx(context.Background(), nil, op, fact)
		if err == nil || !strings.Contains(err.Error(), "unavailable") {
			t.Fatalf("%s = %v, want an unavailable error", name, err)
		}
	}
	if err := (FactObserver{}).ObserveTx(context.Background(), nil, op); err != nil {
		t.Fatalf("empty batch on an unconfigured observer = %v, want nil", err)
	}
}

func TestFactObserverRequiresAuthoritativeTime(t *testing.T) {
	observer := FactObserver{Servers: fakeFactServers{server: 7, found: true}, Store: newFakeFactWriter(true)}
	err := observer.ObserveTx(context.Background(), nil, operation.Context{}, factTestFact(11, "a", "PVP_FIGHT"))
	if err == nil || !strings.Contains(err.Error(), "authoritative time") {
		t.Fatalf("zero time = %v, want an authoritative-time error", err)
	}
}

type recordingFactPurger struct {
	calls  int
	cutoff time.Time
	limit  int
}

func (p *recordingFactPurger) PurgeEventPlayerFactsBeforeTx(_ context.Context, _ tx.Tx, cutoff time.Time, limit int) (int64, error) {
	p.calls++
	p.cutoff = cutoff
	p.limit = limit
	return 0, nil
}

type purgeTestTag struct{ rows int64 }

func (t purgeTestTag) RowsAffected() int64 { return t.rows }

type purgeTestTx struct{}

func (purgeTestTx) QueryRow(context.Context, string, ...any) tx.Row { return purgeTestRow{} }
func (purgeTestTx) Exec(context.Context, string, ...any) (tx.CommandTag, error) {
	return purgeTestTag{}, nil
}
func (purgeTestTx) Commit(context.Context) error   { return nil }
func (purgeTestTx) Rollback(context.Context) error { return nil }

type purgeTestRow struct{}

func (purgeTestRow) Scan(...any) error { return errors.New("unexpected row read") }

type purgeTestBeginner struct{}

func (purgeTestBeginner) Begin(context.Context, tx.Options) (tx.Tx, error) { return purgeTestTx{}, nil }

func TestPurgePlayerFactsUsesRetentionCutoffAndBatch(t *testing.T) {
	at := time.Date(2026, 12, 5, 3, 0, 0, 0, time.UTC)
	purger := &recordingFactPurger{}
	jobs := Jobs{
		Runner:     tx.Runner{DB: purgeTestBeginner{}},
		Operations: operation.Factory{Clock: clock.Fixed{T: at}},
		Clock:      clock.Fixed{T: at},
		FactPurger: purger,
	}
	if err := jobs.purgePlayerFacts(context.Background()); err != nil {
		t.Fatal(err)
	}
	if purger.calls != 1 {
		t.Fatalf("purge ran %d times, want 1", purger.calls)
	}
	if want := at.Add(-MinigamePurgeAfter); !purger.cutoff.Equal(want) {
		t.Fatalf("cutoff %s, want %s", purger.cutoff, want)
	}
	if purger.limit != FactPurgeBatch {
		t.Fatalf("limit %d, want %d", purger.limit, FactPurgeBatch)
	}
}

func TestPurgePlayerFactsWithoutPurgerIsNoOp(t *testing.T) {
	jobs := Jobs{Clock: clock.Fixed{T: time.Now()}}
	if err := jobs.purgePlayerFacts(context.Background()); err != nil {
		t.Fatal(err)
	}
}
