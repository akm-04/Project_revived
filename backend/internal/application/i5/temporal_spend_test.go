package i5

import (
	"context"
	"testing"
	"time"

	"gxb.local/backend/v2/internal/domain/economy"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/domain/player"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

type temporalSpend struct {
	playerID     identity.PlayerID
	resourceKey  string
	at           time.Time
	amount       int64
	stateVersion int64
}

func (s *testStore) AppendTemporalSpendTx(_ context.Context, _ tx.Tx, pid identity.PlayerID, key string, at time.Time, amount, stateVersion int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.temporalSpends = append(s.temporalSpends, temporalSpend{pid, key, at, amount, stateVersion})
	return nil
}

func TestTemporalDebitAppendsExactSpendAndFailedDebitsDoNot(t *testing.T) {
	actor := testActor(t)
	now := time.Unix(1700002000, 0).UTC()
	store := &testStore{
		progression: player.Progression{PlayerID: actor.PlayerID, Level: 5, StateVersion: 1, UpdatedAt: now},
		temporal: map[string]economy.TemporalState{
			"spirit_energy": {PlayerID: actor.PlayerID, ResourceKey: "spirit_energy", StoredAmount: 10, PolicyVersion: testContentRevisionA, ContentRevision: testContentRevisionA, StateVersion: 1, UpdatedAt: now},
		},
	}
	svc := Service{Store: store, Content: revisionedContent{&testContent{}}, Privileges: BaselinePrivilegeProvider{}}
	op, err := bindContentRevision(operation.Context{ID: testUUID(152), StartedAt: now}, testContentRevisionA)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.DebitTemporalTx(context.Background(), &testTx{}, actor.PlayerID, "spirit_energy", 6, op); err != nil {
		t.Fatal(err)
	}
	if len(store.temporalSpends) != 1 {
		t.Fatalf("spend appends = %d, want 1", len(store.temporalSpends))
	}
	got := store.temporalSpends[0]
	want := temporalSpend{actor.PlayerID, "spirit_energy", now, 6, 2}
	if got != want {
		t.Fatalf("spend = %+v, want %+v", got, want)
	}

	if _, err := svc.DebitTemporalTx(context.Background(), &testTx{}, actor.PlayerID, "spirit_energy", 100, op); err == nil {
		t.Fatal("insufficient debit must fail")
	}
	stale, err := bindContentRevision(operation.Context{ID: testUUID(153), StartedAt: now}, testContentRevisionB)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.DebitTemporalTx(context.Background(), &testTx{}, actor.PlayerID, "spirit_energy", 1, stale); err == nil {
		t.Fatal("stale revision debit must fail")
	}
	if len(store.temporalSpends) != 1 {
		t.Fatalf("failed debits appended spends: %+v", store.temporalSpends)
	}
}

func TestHeroSkillPointDebitAppendsSpend(t *testing.T) {
	actor := testActor(t)
	now := time.Unix(1700003000, 0).UTC()
	store := &testStore{
		scalar:       economy.ScalarBalance{PlayerID: actor.PlayerID, ResourceKey: "mana", Amount: 100, StateVersion: 1, UpdatedAt: now},
		scalarExists: true,
		progression:  player.Progression{PlayerID: actor.PlayerID, Level: 5, StateVersion: 1, UpdatedAt: now},
		temporal: map[string]economy.TemporalState{
			"skill_point": {PlayerID: actor.PlayerID, ResourceKey: "skill_point", StoredAmount: 50, PolicyVersion: testContentRevisionA, ContentRevision: testContentRevisionA, StateVersion: 1, UpdatedAt: now},
		},
	}
	svc := Service{Store: store, Content: revisionedContent{&testContent{}}}
	op, err := bindContentRevision(operation.Context{ID: testUUID(154), StartedAt: now}, testContentRevisionA)
	if err != nil {
		t.Fatal(err)
	}
	prepared, err := svc.PrepareHeroSkillLevelCostTx(context.Background(), &testTx{}, actor.PlayerID, 10, 4, op)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.ApplyHeroSkillLevelCostTx(context.Background(), &testTx{}, prepared); err != nil {
		t.Fatal(err)
	}
	want := temporalSpend{actor.PlayerID, "skill_point", now, 4, 2}
	if len(store.temporalSpends) != 1 || store.temporalSpends[0] != want {
		t.Fatalf("spends = %+v, want [%+v]", store.temporalSpends, want)
	}
}
