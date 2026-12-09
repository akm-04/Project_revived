package clientlog

import (
	"context"
	"net"
	"net/http"
	"testing"
	"time"

	"gxb.local/backend/v2/internal/foundation/observability"
)

type recordingJournalStore struct {
	rows []JournalRow
}

func (store *recordingJournalStore) SaveGrant(context.Context, Grant) error { return nil }

func (store *recordingJournalStore) Grant(context.Context, [32]byte) (Grant, bool, error) {
	return Grant{}, false, nil
}

func (store *recordingJournalStore) SaveUpload(context.Context, Upload) error { return nil }

func (store *recordingJournalStore) SaveJournal(_ context.Context, rows []JournalRow) error {
	store.rows = append(store.rows, rows...)
	return nil
}

func (store *recordingJournalStore) PurgeExpired(context.Context, time.Time, int, int) (int64, error) {
	return 0, nil
}

func TestJournalFlushWritesQueuedRows(t *testing.T) {
	store := &recordingJournalStore{}
	journal := NewJournal(store, observability.NopMetrics{})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		journal.Run(ctx)
		close(done)
	}()
	journal.Record(observability.RequestRecord{ReceivedAt: time.Now(), HTTPStatus: http.StatusOK})
	journal.Flush(ctx)
	if len(store.rows) != 1 {
		t.Fatalf("flushed rows = %d", len(store.rows))
	}
	cancel()
	<-done
}

// The shutdown sequence stops the journal only after Server.Shutdown returns,
// so a row queued by a handler finishing inside Shutdown must still be flushed.
func TestJournalDrainsRowsRecordedByInFlightHandler(t *testing.T) {
	store := &recordingJournalStore{}
	journal := NewJournal(store, observability.NopMetrics{})
	journalCtx, journalCancel := context.WithCancel(context.Background())
	journalDone := make(chan struct{})
	go func() {
		defer close(journalDone)
		journal.Run(journalCtx)
	}()

	entered := make(chan struct{})
	release := make(chan struct{})
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		close(entered)
		<-release
		w.WriteHeader(http.StatusOK)
		journal.Record(observability.RequestRecord{ReceivedAt: time.Now(), HTTPStatus: http.StatusOK, HasMID: true, MID: 1})
	})}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = srv.Serve(listener) }()
	requestDone := make(chan struct{})
	go func() {
		defer close(requestDone)
		response, err := http.Get("http://" + listener.Addr().String() + "/")
		if err != nil {
			t.Errorf("in-flight request: %v", err)
			return
		}
		_ = response.Body.Close()
	}()
	<-entered

	shutdownDone := make(chan struct{})
	go func() {
		defer close(shutdownDone)
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
	}()
	close(release)
	<-requestDone
	<-shutdownDone
	journalCancel()
	<-journalDone

	if len(store.rows) != 1 {
		t.Fatalf("flushed rows = %d, want the row recorded before Shutdown finished", len(store.rows))
	}
	if row := store.rows[0]; row.MID == nil || *row.MID != 1 {
		t.Fatalf("flushed row MID = %v, want 1", row.MID)
	}
}

func TestJournalRowCarriesTheReplayFlag(t *testing.T) {
	row := journalRow(observability.RequestRecord{HTTPStatus: http.StatusOK, Replay: true})
	if !row.Replay {
		t.Fatal("replay flag was dropped from the journal row")
	}
	if plain := journalRow(observability.RequestRecord{HTTPStatus: http.StatusOK}); plain.Replay {
		t.Fatal("an ordinary dispatch was marked as a replay")
	}
}
