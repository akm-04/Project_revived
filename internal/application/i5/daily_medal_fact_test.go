package i5

import (
	"context"
	"testing"

	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/domain/objective"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

type medalFactObserver struct {
	calls int
	facts []objective.Fact
}

func (o *medalFactObserver) ObserveTx(_ context.Context, _ tx.Tx, _ operation.Context, facts ...objective.Fact) error {
	o.calls++
	o.facts = append(o.facts, facts...)
	return nil
}

func TestDailyQuestMedalFactFromClaim(t *testing.T) {
	player := identity.PlayerID(100001)
	businessKey := "1:1001:2:I9_MISSIONS_V1"
	for _, tc := range []struct {
		name   string
		amount int64
		want   int
	}{
		{"positive grant", 30, 1},
		{"zero grant", 0, 0},
		{"negative grant", -1, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			observer := &medalFactObserver{}
			service := Service{FactObserver: observer}
			if err := service.observeDailyMedalFact(context.Background(), nil, operation.Context{}, player, businessKey, tc.amount); err != nil {
				t.Fatal(err)
			}
			if observer.calls != tc.want || len(observer.facts) != tc.want {
				t.Fatalf("observer calls = %d, facts = %d, want %d", observer.calls, len(observer.facts), tc.want)
			}
			if tc.want == 0 {
				return
			}
			fact := observer.facts[0]
			if fact.Kind != objective.DailyQuestMedalKind || fact.PlayerID != player || fact.SourceDomain != "i5.daily_mission" || fact.SourceBusinessKey != businessKey || fact.Delta != tc.amount {
				t.Fatalf("fact = %+v, want DAILY_QUEST_MEDAL on i5.daily_mission/%s with delta %d", fact, businessKey, tc.amount)
			}
			if fact.Value != 0 {
				t.Fatalf("fact value = %d, want 0", fact.Value)
			}
		})
	}
}

func TestDailyQuestMedalFactNilObserverIsNoOp(t *testing.T) {
	service := Service{}
	if err := service.observeDailyMedalFact(context.Background(), nil, operation.Context{}, identity.PlayerID(100001), "key", 30); err != nil {
		t.Fatal(err)
	}
}
