package championsleague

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
	match := "match-1"
	stageID := int64(7)
	for _, tc := range []struct {
		name      string
		won       bool
		wantKinds []string
	}{
		{"win", true, []string{objective.PVPFightKind, objective.ChampionStageClearKind}},
		{"loss", false, []string{objective.PVPFightKind}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			recorder := &recordingFacts{}
			service := Service{Facts: recorder}
			if err := service.recordSettlementFacts(context.Background(), nil, operation.Context{}, player, match, tc.won, stageID); err != nil {
				t.Fatal(err)
			}
			if len(recorder.recorded) != len(tc.wantKinds) {
				t.Fatalf("facts = %d, want %d", len(recorder.recorded), len(tc.wantKinds))
			}
			for index, kind := range tc.wantKinds {
				fact := recorder.recorded[index]
				if fact.Kind != kind || fact.PlayerID != player || fact.SourceDomain != "champions-league" || fact.SourceBusinessKey != match || fact.Delta != 1 {
					t.Fatalf("fact[%d] = %+v, want %s on champions-league/%s with delta 1", index, fact, kind, match)
				}
			}
			if tc.won {
				clear := recorder.recorded[1]
				if clear.Value != stageID {
					t.Fatalf("stage clear value = %d, want %d", clear.Value, stageID)
				}
				first, err := recorder.recorded[0].Key()
				if err != nil {
					t.Fatal(err)
				}
				second, err := clear.Key()
				if err != nil {
					t.Fatal(err)
				}
				if first == second {
					t.Fatal("PVP_FIGHT and CHAMPION_STAGE_CLEAR must have distinct fact keys")
				}
			}
		})
	}
}
