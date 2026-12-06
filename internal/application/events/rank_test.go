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
	entries      []RankEntry
	err          error
	recipientErr error
}

func (child rankedMinigameChild) RankedPageTx(_ context.Context, _ tx.Queryer, _ events.Occurrence, afterRank, limit int64) ([]RankEntry, error) {
	if child.err != nil {
		return nil, child.err
	}
	page := make([]RankEntry, 0, len(child.entries))
	for _, entry := range child.entries {
		if entry.Rank > afterRank {
			page = append(page, entry)
		}
	}
	if int64(len(page)) > limit {
		page = page[:limit]
	}
	return page, nil
}

func (child rankedMinigameChild) SettleRankedRecipientTx(_ context.Context, _ tx.Tx, _ events.Occurrence, _ RankEntry, _ time.Time) error {
	*child.calls = append(*child.calls, "rank")
	return child.recipientErr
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
	child := rankedMinigameChild{
		rankMinigameChild: rankMinigameChild{calls: &calls},
		entries:           []RankEntry{{PlayerID: 400001, Rank: 1}, {PlayerID: 400002, Rank: 2}},
	}
	jobs, beginner := rankSettlementJobs(t, child, at)
	op, err := jobs.newOperation()
	if err != nil {
		t.Fatal(err)
	}
	if err := jobs.settleMinigame(context.Background(), op, rankSettlementOccurrence(), at); err != nil {
		t.Fatal(err)
	}
	wantCalls := []string{"settle", "rank", "rank"}
	if len(calls) != len(wantCalls) || calls[0] != wantCalls[0] || calls[1] != wantCalls[1] || calls[2] != wantCalls[2] {
		t.Fatalf("settlement order = %v, want %v", calls, wantCalls)
	}
	// One transaction settles the child, one reads the page, and each ranked
	// recipient owns one Serializable transaction (ruling 2).
	if len(beginner.transactions) != 4 {
		t.Fatalf("settlement transactions = %d, want 4", len(beginner.transactions))
	}
	if !beginner.transactions[1].options.ReadOnly {
		t.Fatalf("page read transaction = %+v, want a read-only page", beginner.transactions[1].options)
	}
	for _, index := range []int{0, 2, 3} {
		if beginner.transactions[index].options.Isolation != tx.Serializable {
			t.Fatalf("transaction %d = %+v, want Serializable", index, beginner.transactions[index].options)
		}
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

func TestSettleMinigamePagedRankedSettlement(t *testing.T) {
	at := settlementAt()
	calls := []string{}
	entries := make([]RankEntry, 0, SettlementRankPage+1)
	for rank := int64(1); rank <= SettlementRankPage+1; rank++ {
		entries = append(entries, RankEntry{PlayerID: identity.PlayerID(400000 + rank), Rank: rank})
	}
	jobs, beginner := rankSettlementJobs(t, rankedMinigameChild{rankMinigameChild: rankMinigameChild{calls: &calls}, entries: entries}, at)
	op, err := jobs.newOperation()
	if err != nil {
		t.Fatal(err)
	}
	if err := jobs.settleMinigame(context.Background(), op, rankSettlementOccurrence(), at); err != nil {
		t.Fatal(err)
	}
	if len(calls) != len(entries)+1 {
		t.Fatalf("settlement calls = %d, want one per recipient plus the child settlement", len(calls))
	}
	// One settle, two bounded page reads and one transaction per recipient.
	if want := 3 + len(entries); len(beginner.transactions) != want {
		t.Fatalf("settlement transactions = %d, want %d", len(beginner.transactions), want)
	}
}

func TestSettleMinigamePropagatesRankedError(t *testing.T) {
	at := settlementAt()
	calls := []string{}
	injected := errors.New("rank delivery failed")
	child := rankedMinigameChild{
		rankMinigameChild: rankMinigameChild{calls: &calls},
		entries:           []RankEntry{{PlayerID: 400001, Rank: 1}, {PlayerID: 400002, Rank: 2}},
		recipientErr:      injected,
	}
	jobs, _ := rankSettlementJobs(t, child, at)
	op, err := jobs.newOperation()
	if err != nil {
		t.Fatal(err)
	}
	if err := jobs.settleMinigame(context.Background(), op, rankSettlementOccurrence(), at); !errors.Is(err, injected) {
		t.Fatalf("rank error = %v, want %v", err, injected)
	}
	if len(calls) != 2 || calls[0] != "settle" || calls[1] != "rank" {
		t.Fatalf("settlement calls = %v, want settle then the failed recipient", calls)
	}
}
