package combat

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	d "gxb.local/backend/v2/internal/domain/combat"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/tx"
)

type failedRunTx struct{}

func (failedRunTx) QueryRow(context.Context, string, ...any) tx.Row             { return nil }
func (failedRunTx) Exec(context.Context, string, ...any) (tx.CommandTag, error) { return nil, nil }
func (failedRunTx) Commit(context.Context) error                                { return nil }
func (failedRunTx) Rollback(context.Context) error                              { return nil }

type failedRunStore struct {
	Store
	locatorLocks []d.Locator
	open         map[d.Locator]d.Attempt
	byID         map[ids.UUID]d.Attempt
	terminals    map[string]d.Attempt
	saved        []d.Attempt
}

func (s *failedRunStore) LockLocatorTx(_ context.Context, _ tx.Tx, locator d.Locator) error {
	s.locatorLocks = append(s.locatorLocks, locator)
	return nil
}

func (s *failedRunStore) FindUnresolvedTx(_ context.Context, _ tx.Queryer, locator d.Locator) (d.Attempt, bool, error) {
	attempt, found := s.open[locator]
	return attempt, found, nil
}

func (s *failedRunStore) FindTerminalTx(_ context.Context, _ tx.Queryer, locator d.Locator, receipt string) (d.Attempt, bool, error) {
	attempt, found := s.terminals[fmt.Sprintf("%v|%s", locator, receipt)]
	return attempt, found, nil
}

func (s *failedRunStore) LockAttemptTx(_ context.Context, _ tx.Tx, id ids.UUID) (d.Attempt, error) {
	attempt, found := s.byID[id]
	if !found {
		return d.Attempt{}, d.ErrStale
	}
	return attempt, nil
}

func (s *failedRunStore) SaveAttemptTx(_ context.Context, _ tx.Tx, attempt d.Attempt, _ int64) error {
	s.saved = append(s.saved, attempt)
	delete(s.open, attempt.Locator)
	s.byID[attempt.ID] = attempt
	return nil
}

func failedRunFixtureAttempt(id byte, state d.AttemptState, status d.ResolverStatus, hash string, start time.Time) d.Attempt {
	return d.Attempt{ID: ids.UUID{id}, Locator: d.Locator{DomainKind: "RUN", AuthorityScope: "occ/1", DomainLocator: fmt.Sprintf("round/%d", id)},
		ActorPlayer: 9, GameplayContextID: "ctx", GenerationRef: "run/1", StartFingerprint: fmt.Sprintf("%064x", id),
		SnapshotHash: fmt.Sprintf("%064x", 100+id), EntropyKeyVersion: "k1", RulesCorpusID: fmt.Sprintf("%064x", 6),
		TrustProfile: d.ServerReport, Replay: d.ReplaySpec{Response: d.ReplayStoredReport}, ResolverStatus: status,
		State: state, StartedAt: start, ResultDeadline: start.Add(10 * time.Minute), StateVersion: 1, ResolutionHash: hash}
}

func failedRunRequest(attempt d.Attempt, at time.Time) TerminalRequest {
	return TerminalRequest{Locator: attempt.Locator, GenerationRef: attempt.GenerationRef, TerminalKind: "RUN_EXPIRED",
		SemanticReceiptID: "run-expired:" + attempt.ID.String(), At: at}
}

// TestCloseFailedRunTxClosesMixedSiblings proves one transaction closes a
// ready round, a permanently failed staged round and a live staged round when
// the run has a required permanent failure.
func TestCloseFailedRunTxClosesMixedSiblings(t *testing.T) {
	start := time.Unix(1700000000, 0).UTC()
	at := start.Add(30 * time.Second)
	resolution := fmt.Sprintf("%064x", 8)
	ready := failedRunFixtureAttempt(1, d.ResolutionReady, d.ResolverReady, resolution, start)
	failed := failedRunFixtureAttempt(2, d.Staged, d.ResolverPermanentFailed, "", start)
	live := failedRunFixtureAttempt(3, d.Staged, d.ResolverPending, "", start)
	store := &failedRunStore{open: map[d.Locator]d.Attempt{ready.Locator: ready, failed.Locator: failed, live.Locator: live},
		byID: map[ids.UUID]d.Attempt{ready.ID: ready, failed.ID: failed, live.ID: live}}
	requests := []TerminalRequest{failedRunRequest(live, at), failedRunRequest(ready, at), failedRunRequest(failed, at)}
	closed, err := Service{Store: store}.CloseFailedRunTx(context.Background(), failedRunTx{}, requests)
	if err != nil {
		t.Fatal(err)
	}
	if len(closed) != 3 || len(store.saved) != 3 {
		t.Fatalf("closed %d saved %d", len(closed), len(store.saved))
	}
	for _, entry := range closed {
		if entry.Attempt.State != d.Terminal || entry.Attempt.TerminalKind != "RUN_EXPIRED" {
			t.Fatalf("closed attempt %+v", entry.Attempt)
		}
	}
	if len(store.locatorLocks) != 3 {
		t.Fatalf("locator locks %d", len(store.locatorLocks))
	}
	for index := 1; index < len(store.locatorLocks); index++ {
		previous, current := store.locatorLocks[index-1], store.locatorLocks[index]
		if previous.DomainLocator > current.DomainLocator {
			t.Fatalf("locks out of order: %v then %v", previous, current)
		}
	}
}

// TestCloseFailedRunTxRefusesHealthyRun proves the seam cannot cancel a run
// that has no permanent failure and a live round.
func TestCloseFailedRunTxRefusesHealthyRun(t *testing.T) {
	start := time.Unix(1700000000, 0).UTC()
	at := start.Add(30 * time.Second)
	ready := failedRunFixtureAttempt(1, d.ResolutionReady, d.ResolverReady, fmt.Sprintf("%064x", 8), start)
	live := failedRunFixtureAttempt(2, d.Staged, d.ResolverPending, "", start)
	store := &failedRunStore{open: map[d.Locator]d.Attempt{ready.Locator: ready, live.Locator: live},
		byID: map[ids.UUID]d.Attempt{ready.ID: ready, live.ID: live}}
	requests := []TerminalRequest{failedRunRequest(ready, at), failedRunRequest(live, at)}
	_, err := Service{Store: store}.CloseFailedRunTx(context.Background(), failedRunTx{}, requests)
	if !errors.Is(err, d.ErrStale) {
		t.Fatalf("healthy run closed: %v", err)
	}
	if len(store.saved) != 0 {
		t.Fatalf("healthy run saved %d attempts", len(store.saved))
	}
}

// TestCloseFailedRunTxReplaysTerminalReceipt proves an already-terminal round
// with the same receipt is a replay, not a second close.
func TestCloseFailedRunTxReplaysTerminalReceipt(t *testing.T) {
	start := time.Unix(1700000000, 0).UTC()
	at := start.Add(time.Minute)
	done := failedRunFixtureAttempt(1, d.Terminal, d.ResolverPermanentFailed, "", start)
	done.TerminalKind, done.SemanticReceiptID = "RUN_EXPIRED", "run-expired:"+done.ID.String()
	terminalAt := at
	done.TerminalAt = &terminalAt
	store := &failedRunStore{open: map[d.Locator]d.Attempt{}, byID: map[ids.UUID]d.Attempt{},
		terminals: map[string]d.Attempt{fmt.Sprintf("%v|%s", done.Locator, done.SemanticReceiptID): done}}
	closed, err := Service{Store: store}.CloseFailedRunTx(context.Background(), failedRunTx{}, []TerminalRequest{failedRunRequest(done, at)})
	if err != nil {
		t.Fatal(err)
	}
	if len(closed) != 1 || !closed[0].Replayed || len(store.saved) != 0 {
		t.Fatalf("replay closed %+v saved %d", closed, len(store.saved))
	}
}
