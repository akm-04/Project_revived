package i5

import (
	"context"
	"testing"
	"time"

	"gxb.local/backend/v2/internal/domain/economy"
	"gxb.local/backend/v2/internal/domain/grant"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/domain/player"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

type temporalGain struct {
	playerID     identity.PlayerID
	resourceKey  string
	at           time.Time
	amount       int64
	stateVersion int64
}

func (s *testStore) AppendTemporalGainTx(_ context.Context, _ tx.Tx, pid identity.PlayerID, key string, at time.Time, amount, stateVersion int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.temporalGains = append(s.temporalGains, temporalGain{pid, key, at, amount, stateVersion})
	return nil
}

func TestExplicitTemporalGrantAppendsExactGainNotRegen(t *testing.T) {
	actor := testActor(t)
	now := time.Unix(1700002160, 0).UTC()
	anchor := now.Add(-12 * time.Minute)
	policy := economy.TemporalPolicy{Version: "p1", RegenEvery: 5 * time.Minute, RegenAmount: 1, NaturalCap: 100, AllowExplicitGrantAboveNaturalCap: true}
	store := &testStore{
		policies: map[grant.LineKind]ResourcePolicy{
			grant.Temporal: {Kind: grant.Temporal, Temporal: &policy, PolicyVersion: "p1"},
		},
		temporal: map[string]economy.TemporalState{
			"energy": {PlayerID: actor.PlayerID, ResourceKey: "energy", StoredAmount: 40, RegenAnchorAt: &anchor, PolicyVersion: "p1", ContentRevision: testContentRevisionA, StateVersion: 1, UpdatedAt: anchor},
		},
	}
	svc := testService(store, newMemoryReceipts(), &testBeginner{})
	plan := grant.Plan{
		PlayerID: actor.PlayerID,
		Source:   grant.SourceIdentity{Domain: "test", Operation: "energy", BusinessKey: "energy:1", PolicyVersion: "p1"},
		Lines:    []grant.Line{{Kind: grant.Temporal, ResourceKey: "energy", Amount: 10}},
	}
	if _, err := svc.SettleGrant(context.Background(), actor, plan, operation.Context{ID: testUUID(160), StartedAt: now}); err != nil {
		t.Fatal(err)
	}

	// 12 minutes of regen (2) plus the explicit 10 leave 52; only the 10 is a gain.
	if got := store.temporal["energy"].StoredAmount; got != 52 {
		t.Fatalf("energy = %d, want 52", got)
	}
	want := temporalGain{actor.PlayerID, "energy", now, 10, 2}
	if len(store.temporalGains) != 1 || store.temporalGains[0] != want {
		t.Fatalf("gains = %+v, want [%+v]", store.temporalGains, want)
	}
}

func TestPassiveRegenAndDebitDoNotAppendGain(t *testing.T) {
	actor := testActor(t)
	now := time.Unix(1700002170, 0).UTC()
	anchor := now.Add(-12 * time.Minute)
	store := &testStore{
		progression: player.Progression{PlayerID: actor.PlayerID, Level: 5, StateVersion: 1, UpdatedAt: anchor},
		temporal: map[string]economy.TemporalState{
			"spirit_energy": {PlayerID: actor.PlayerID, ResourceKey: "spirit_energy", StoredAmount: 100, RegenAnchorAt: &anchor, PolicyVersion: testContentRevisionA, ContentRevision: testContentRevisionA, StateVersion: 2, UpdatedAt: anchor},
		},
	}
	svc := Service{Store: store, Content: revisionedContent{&testContent{}}, Privileges: BaselinePrivilegeProvider{}}
	op, err := bindContentRevision(operation.Context{ID: testUUID(161), StartedAt: now}, testContentRevisionA)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.DebitTemporalTx(context.Background(), &testTx{}, actor.PlayerID, "spirit_energy", 1, op); err != nil {
		t.Fatal(err)
	}
	if got := store.temporal["spirit_energy"].StoredAmount; got != 101 {
		t.Fatalf("energy = %d, want 101 (2 regen then 1 debit)", got)
	}
	if len(store.temporalGains) != 0 {
		t.Fatalf("passive regen or debit appended a gain: %+v", store.temporalGains)
	}
	if len(store.temporalSpends) != 1 || store.temporalSpends[0].amount != 1 {
		t.Fatalf("debit spend = %+v", store.temporalSpends)
	}
}

func TestLevelUpEnergyAwardAppendsExplicitGainOnly(t *testing.T) {
	actor := testActor(t)
	now := time.Unix(1700002180, 0).UTC()
	anchor := now.Add(-6 * time.Minute)
	store := &testStore{
		progression: player.Progression{PlayerID: actor.PlayerID, Level: 1, Exp: 5, StateVersion: 3, UpdatedAt: now.Add(-time.Hour)},
		temporal: map[string]economy.TemporalState{
			"energy": {PlayerID: actor.PlayerID, ResourceKey: "energy", StoredAmount: 55, RegenAnchorAt: &anchor, PolicyVersion: testContentRevisionA, ContentRevision: testContentRevisionA, StateVersion: 4, UpdatedAt: anchor},
		},
		functionVersion: 2,
	}
	dir := &testDirectory{level: 1, version: 7, trace: &store.lockTrace}
	svc := r5PlayerExpTestService(t, dir, store, newMemoryReceipts(), &testBeginner{})
	if _, err := svc.SettleGrant(context.Background(), actor, r5PlayerExpPlan(actor.PlayerID, 15), operation.Context{ID: testUUID(162), StartedAt: now}); err != nil {
		t.Fatal(err)
	}
	energy := store.temporal["energy"]
	// 55 + 1 regen + 11 award = 67; the gain is the 11 award, not the 12 increase.
	if energy.StoredAmount != 67 {
		t.Fatalf("energy = %d, want 67", energy.StoredAmount)
	}
	want := temporalGain{actor.PlayerID, "energy", now, 11, energy.StateVersion}
	if len(store.temporalGains) != 1 || store.temporalGains[0] != want {
		t.Fatalf("gains = %+v, want [%+v]", store.temporalGains, want)
	}
}
