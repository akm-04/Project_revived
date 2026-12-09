package campaign

import (
	"context"
	"fmt"
	"testing"
	"time"

	gen "gxb.local/backend/v2/internal/application/generation"
	d "gxb.local/backend/v2/internal/domain/campaign"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/domain/objective"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

var sweepTestOperation = operation.Context{
	ID:        ids.UUID{9, 9, 9, 9, 9, 9, 9, 9, 9, 9, 9, 9, 9, 9, 9, 9},
	StartedAt: time.Unix(1700000000, 0).UTC(),
}

type sweepFactBatch struct {
	prepared int
	batches  [][]objective.Fact
}

func (b *sweepFactBatch) PrepareTx(ctx context.Context, _ tx.Tx, _ identity.PlayerID, _ gen.TimedOperation) (context.Context, error) {
	b.prepared++
	return ctx, nil
}

func (b *sweepFactBatch) RecordTx(_ context.Context, _ tx.Tx, _ operation.Context, facts ...objective.Fact) error {
	b.batches = append(b.batches, append([]objective.Fact(nil), facts...))
	return nil
}

// Wave-I L-01: one sweep action records all of its objective facts in one batch, so the objective port locks the
// player's open objectives once instead of once per swept run.
func TestSweepRecordsAllFactsInOneBatch(t *testing.T) {
	batch := &sweepFactBatch{}
	mode := Mode{Facts: batch}
	if err := mode.recordSweepFactsTx(context.Background(), nil, sweepTestOperation, 7, Sweep{CampaignID: 100018, Count: 3}, NormalWinKind, false, d.TrialGroup{}); err != nil {
		t.Fatal(err)
	}
	if len(batch.batches) != 1 {
		t.Fatalf("RecordTx calls = %d, want 1", len(batch.batches))
	}
	facts := batch.batches[0]
	if len(facts) != 4 {
		t.Fatalf("facts = %+v", facts)
	}
	if facts[0].Kind != objective.CampaignSweepKind || facts[0].Delta != 3 {
		t.Fatalf("sweep fact = %+v", facts[0])
	}
	for index, fact := range facts[1:] {
		if fact.Kind != NormalWinKind || fact.Delta != 1 {
			t.Fatalf("run %d fact = %+v", index, fact)
		}
		want := fmt.Sprintf("%s/%d", sweepTestOperation.ID, index)
		if fact.SourceBusinessKey != want {
			t.Fatalf("run %d key = %q, want %q", index, fact.SourceBusinessKey, want)
		}
	}
}

func TestSweepVoyageBatchCountsEveryRun(t *testing.T) {
	batch := &sweepFactBatch{}
	mode := Mode{Facts: batch}
	if err := mode.recordSweepFactsTx(context.Background(), nil, sweepTestOperation, 7, Sweep{CampaignID: 16001, Count: 2}, "CAMPAIGN_TRIAL_WIN", true, d.TrialGroup{ID: 16}); err != nil {
		t.Fatal(err)
	}
	if len(batch.batches) != 1 {
		t.Fatalf("RecordTx calls = %d, want 1", len(batch.batches))
	}
	facts := batch.batches[0]
	want := []string{"CAMPAIGN_SWEEP", objective.VoyageFinishedKind, "CAMPAIGN_TRIAL_WIN", "CAMPAIGN_TRIAL_WIN"}
	if len(facts) != len(want) {
		t.Fatalf("facts = %+v", facts)
	}
	for index, kind := range want {
		if facts[index].Kind != kind {
			t.Fatalf("fact %d = %q, want %q", index, facts[index].Kind, kind)
		}
	}
	if facts[1].Delta != 2 {
		t.Fatalf("voyage delta = %d, want 2", facts[1].Delta)
	}
}

func TestSweepTrialBatchKeepsInfinityFacts(t *testing.T) {
	batch := &sweepFactBatch{}
	mode := Mode{Facts: batch}
	if err := mode.recordSweepFactsTx(context.Background(), nil, sweepTestOperation, 7, Sweep{CampaignID: 100018, Count: 2}, "CAMPAIGN_TRIAL_WIN", true, d.TrialGroup{ID: 3, NextID: 9}); err != nil {
		t.Fatal(err)
	}
	if len(batch.batches) != 1 {
		t.Fatalf("RecordTx calls = %d, want 1", len(batch.batches))
	}
	facts := batch.batches[0]
	want := []string{"CAMPAIGN_SWEEP", "CAMPAIGN_TRIAL_WIN", "INFINITY_BOSS_DEFEATED", "CAMPAIGN_TRIAL_WIN", "INFINITY_BOSS_DEFEATED"}
	if len(facts) != len(want) {
		t.Fatalf("facts = %+v", facts)
	}
	for index, kind := range want {
		if facts[index].Kind != kind {
			t.Fatalf("fact %d = %q, want %q", index, facts[index].Kind, kind)
		}
	}
}
