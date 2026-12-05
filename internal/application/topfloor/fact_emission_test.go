package topfloor

import (
	"context"
	"testing"

	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/domain/objective"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

type recordingFacts struct {
	Facts
	recorded []objective.Fact
}

func (r *recordingFacts) RecordTx(_ context.Context, _ tx.Tx, _ operation.Context, facts ...objective.Fact) error {
	r.recorded = append(r.recorded, facts...)
	return nil
}

func TestSettlementFactsWinAndLoss(t *testing.T) {
	player := identity.PlayerID(100001)
	attempt := "attempt-1"
	for _, tc := range []struct {
		name      string
		won       bool
		wantKinds []string
	}{
		{"win", true, []string{objective.PVPFightKind, objective.PVPWinKind}},
		{"loss", false, []string{objective.PVPFightKind}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			recorder := &recordingFacts{}
			service := Service{Facts: recorder}
			if err := service.recordSettlementFacts(context.Background(), nil, operation.Context{}, player, attempt, tc.won); err != nil {
				t.Fatal(err)
			}
			if len(recorder.recorded) != len(tc.wantKinds) {
				t.Fatalf("facts = %d, want %d", len(recorder.recorded), len(tc.wantKinds))
			}
			for index, kind := range tc.wantKinds {
				fact := recorder.recorded[index]
				if fact.Kind != kind || fact.PlayerID != player || fact.SourceDomain != "top-floor" || fact.SourceBusinessKey != attempt || fact.Delta != 1 {
					t.Fatalf("fact[%d] = %+v, want %s on top-floor/%s with delta 1", index, fact, kind, attempt)
				}
			}
			if tc.won {
				first, err := recorder.recorded[0].Key()
				if err != nil {
					t.Fatal(err)
				}
				second, err := recorder.recorded[1].Key()
				if err != nil {
					t.Fatal(err)
				}
				if first == second {
					t.Fatal("PVP_FIGHT and PVP_WIN must have distinct fact keys")
				}
			}
		})
	}
}
