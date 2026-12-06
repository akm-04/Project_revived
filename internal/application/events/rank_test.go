package events

import (
	"context"
	"errors"
	"testing"
	"time"

	"gxb.local/backend/v2/internal/domain/events"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

type rankMinigameChild struct {
	calls *[]string
}

func (child rankMinigameChild) SettleMinigameTx(context.Context, tx.Tx, events.Occurrence, time.Time) error {
	*child.calls = append(*child.calls, "settle")
	return nil
}

func (rankMinigameChild) PurgeMinigameTx(context.Context, tx.Tx, time.Time, int) (int64, error) {
	return 0, nil
}

type rankedMinigameChild struct {
	rankMinigameChild
	err error
}

func (child rankedMinigameChild) SettleRankedTx(context.Context, tx.Tx, events.Occurrence, time.Time) error {
	*child.calls = append(*child.calls, "rank")
	return child.err
}

func rankSettlementJobs(t *testing.T, child MinigameChild, at time.Time) (Jobs, *settlementBeginner) {
	t.Helper()
	modules, err := NewModules(Module{ActivityID: 2101, Archetype: events.ArchetypeMinigame, Minigame: child})
	if err != nil {
		t.Fatal(err)
	}
	beginner := &settlementBeginner{}
	jobs := Jobs{
		Runner:     tx.Runner{DB: beginner},
		Operations: operation.Factory{Clock: settlementClock{at: at}},
		Modules:    modules,
	}
	return jobs, beginner
}

func rankSettlementOccurrence() events.Occurrence {
	at := settlementAt()
	until := at.Add(-time.Hour)
	return events.Occurrence{ID: 77, LogicalServerID: 4, ActivityID: 2101, DefinitionRevision: 1, StartsAt: at.Add(-72 * time.Hour), EndsAt: &until, ClaimUntil: &until}
}

func TestRankedSettlementMailKey(t *testing.T) {
	if key := RankedSettlementMailKey(12, identity.PlayerID(400001)); key != "event:12:400001:rank" {
		t.Fatalf("rank mail key = %q", key)
	}
	if RankedSettlementMailSourceKind != "EVENT_RANK" {
		t.Fatalf("rank mail source kind = %q", RankedSettlementMailSourceKind)
	}
}

func TestSettleMinigameInvokesRankedSettler(t *testing.T) {
	at := settlementAt()
	calls := []string{}
	jobs, beginner := rankSettlementJobs(t, rankedMinigameChild{rankMinigameChild: rankMinigameChild{calls: &calls}}, at)
	op, err := jobs.newOperation()
	if err != nil {
		t.Fatal(err)
	}
	if err := jobs.settleMinigame(context.Background(), op, rankSettlementOccurrence(), at); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 2 || calls[0] != "settle" || calls[1] != "rank" {
		t.Fatalf("settlement order = %v, want settle then rank", calls)
	}
	if len(beginner.transactions) != 1 || beginner.transactions[0].options.Isolation != tx.Serializable {
		t.Fatalf("ranked settlement transactions = %+v", beginner.transactions)
	}
}

func TestSettleMinigameSkipsChildWithoutRankedSettler(t *testing.T) {
	at := settlementAt()
	calls := []string{}
	jobs, beginner := rankSettlementJobs(t, rankMinigameChild{calls: &calls}, at)
	op, err := jobs.newOperation()
	if err != nil {
		t.Fatal(err)
	}
	if err := jobs.settleMinigame(context.Background(), op, rankSettlementOccurrence(), at); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 1 || calls[0] != "settle" {
		t.Fatalf("settlement order = %v, want settle only", calls)
	}
	if len(beginner.transactions) != 1 {
		t.Fatalf("settlement transactions = %d", len(beginner.transactions))
	}
}

func TestSettleMinigamePropagatesRankedError(t *testing.T) {
	at := settlementAt()
	calls := []string{}
	injected := errors.New("rank source failed")
	jobs, _ := rankSettlementJobs(t, rankedMinigameChild{rankMinigameChild: rankMinigameChild{calls: &calls}, err: injected}, at)
	op, err := jobs.newOperation()
	if err != nil {
		t.Fatal(err)
	}
	if err := jobs.settleMinigame(context.Background(), op, rankSettlementOccurrence(), at); !errors.Is(err, injected) {
		t.Fatalf("rank error = %v, want %v", err, injected)
	}
	if len(calls) != 2 || calls[1] != "rank" {
		t.Fatalf("settlement calls = %v", calls)
	}
}
