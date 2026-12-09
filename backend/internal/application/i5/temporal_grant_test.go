package i5

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"gxb.local/backend/v2/internal/domain/economy"
	"gxb.local/backend/v2/internal/domain/grant"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/domain/player"
)

func temporalGrantService(t *testing.T) (Service, *exchangeStore, *testStore, identity.ActorContext, operationFixture) {
	t.Helper()
	actor := testActor(t)
	now := time.Unix(1700000100, 0).UTC()
	policies := map[grant.LineKind]ResourcePolicy{
		grant.ScalarCurrency: {Kind: grant.ScalarCurrency, PolicyVersion: testContentRevisionA},
		grant.Temporal: {Kind: grant.Temporal, PolicyVersion: testContentRevisionA,
			Descriptor: &TemporalDescriptor{Revision: testContentRevisionA, ResourceKey: "energy", RegenEvery: 5 * time.Minute, RegenAmount: 1, CapRule: "PLAYER_LEVEL_ENERGY"}},
	}
	base := &testStore{
		policies:    policies,
		progression: player.Progression{PlayerID: actor.PlayerID, Level: 1, StateVersion: 1, UpdatedAt: now},
		temporal: map[string]economy.TemporalState{
			"energy": {PlayerID: actor.PlayerID, ResourceKey: "energy", StoredAmount: 60, PolicyVersion: testContentRevisionA, ContentRevision: testContentRevisionA, StateVersion: 1, UpdatedAt: now},
		},
	}
	store := &exchangeStore{testStore: base, stacks: map[int64]economy.StackState{
		100: exchangeStack(actor.PlayerID, 100, 5, now),
		200: exchangeStack(actor.PlayerID, 200, 1, now),
	}}
	content := &exchangeContent{testContent: &testContent{
		policies: policies,
		progressionPolicies: map[string]player.ProgressionPolicy{
			testContentRevisionA: {Revision: testContentRevisionA, Rows: []player.ProgressionRow{{Level: 1, MaxEnergy: 60, TotalExp: 1}}},
		},
	}, stackDefs: map[int64]economy.StackDefinition{
		100: {ItemID: 100, StackCap: 99},
		200: {ItemID: 200, StackCap: 99, OverflowToMail: true},
	}}
	rs := newMemoryReceipts()
	svc := Service{Store: store, Content: content, Receipts: rs, ReceiptRead: rs}
	return svc, store, base, actor, operationFixture{revision: testContentRevisionA}
}

func temporalGrantRequest(pid identity.PlayerID) TemporalGrantRequest {
	return TemporalGrantRequest{
		Cost:           MaterialCost{Stacks: []StackMaterialCost{{ItemID: 100, Amount: 1}}},
		TemporalKey:    EnergyKey,
		TemporalAmount: 6,
		Restoration:    exchangeGrantPlan(pid, []grant.Line{{Kind: grant.StackItem, ItemID: 200, Amount: 3}}, "temporal-union"),
		Options:        GrantTxOptions{AllowOverflowMail: true},
	}
}

func TestTemporalGrantKeepsCanonicalUnionBeforeWrites(t *testing.T) {
	svc, store, base, actor, fixture := temporalGrantService(t)
	prepared, err := svc.PrepareTemporalGrantTx(context.Background(), &testTx{}, actor, temporalGrantRequest(actor.PlayerID), fixture.op(t, 45))
	if err != nil {
		t.Fatal(err)
	}
	previous := uint16(0)
	seen := map[uint16]bool{}
	for index, lock := range prepared.grantPreflight.Locks {
		rank := lock.Key.DomainRank
		if index > 0 && rank < previous {
			t.Fatalf("lock ranks decrease: %v", prepared.grantPreflight.Locks)
		}
		previous = rank
		seen[rank] = true
	}
	for _, rank := range []uint16{grantLockRankMailNamespace, grantLockRankEconomyOwner, grantLockRankProgression, grantLockRankScalar, grantLockRankTemporal, grantLockRankStack} {
		if !seen[rank] {
			t.Fatalf("union is missing rank %d: %v", rank, prepared.grantPreflight.Locks)
		}
	}
	if first := prepared.grantPreflight.Locks[0].Key.DomainRank; first != grantLockRankMailNamespace {
		t.Fatalf("union opens with rank %d, want the 610 mail namespace first: %v", first, prepared.grantPreflight.Locks)
	}
	if base.saveTemporalCalls != 0 || store.saveStackCalls != 0 || store.saveScalarCalls != 0 {
		t.Fatalf("prepare wrote: temporal=%d stack=%d scalar=%d", base.saveTemporalCalls, store.saveStackCalls, store.saveScalarCalls)
	}
	if base.temporal["energy"].StoredAmount != 60 || store.stacks[100].Quantity != 5 || store.stacks[200].Quantity != 1 {
		t.Fatal("prepare mutated a balance")
	}
	result, err := svc.ApplyTemporalGrantTx(context.Background(), &testTx{}, prepared)
	if err != nil {
		t.Fatal(err)
	}
	if got := base.temporal["energy"].StoredAmount; got != 54 {
		t.Fatalf("energy after apply = %d", got)
	}
	if got := store.stacks[100].Quantity; got != 4 {
		t.Fatalf("material debit quantity = %d", got)
	}
	if got := store.stacks[200].Quantity; got != 4 {
		t.Fatalf("grant quantity = %d", got)
	}
	if result.Temporal.StoredAmount != 54 || len(result.Debit.Stacks) != 1 || len(result.Grant.Awards) != 1 {
		t.Fatalf("result = %+v", result)
	}
}

func TestTemporalGrantOnlyDebitsTheRequestedParts(t *testing.T) {
	svc, store, base, actor, fixture := temporalGrantService(t)
	req := temporalGrantRequest(actor.PlayerID)
	req.Cost = MaterialCost{}
	prepared, err := svc.PrepareTemporalGrantTx(context.Background(), &testTx{}, actor, req, fixture.op(t, 46))
	if err != nil {
		t.Fatal(err)
	}
	for _, lock := range prepared.grantPreflight.Locks {
		if lock.Kind == grantLockStack && lock.ItemID == 100 {
			t.Fatalf("cost-free request planned the material lock: %v", prepared.grantPreflight.Locks)
		}
	}
	result, err := svc.ApplyTemporalGrantTx(context.Background(), &testTx{}, prepared)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Debit.Stacks) != 0 || store.stacks[100].Quantity != 5 || base.temporal["energy"].StoredAmount != 54 {
		t.Fatalf("cost-free apply = %+v stacks=%d", result, store.stacks[100].Quantity)
	}
}

func TestTemporalGrantRefusesAlreadySettledRestoration(t *testing.T) {
	svc, _, base, actor, fixture := temporalGrantService(t)
	req := temporalGrantRequest(actor.PlayerID)
	if _, err := svc.SettleGrantTx(context.Background(), &testTx{}, actor, req.Restoration, fixture.op(t, 47), GrantTxOptions{AllowOverflowMail: true}); err != nil {
		t.Fatal(err)
	}
	before := base.temporal["energy"].StoredAmount
	_, err := svc.PrepareTemporalGrantTx(context.Background(), &testTx{}, actor, req, fixture.op(t, 48))
	if !errors.Is(err, ErrTemporalGrantAlreadySettled) {
		t.Fatalf("err=%v", err)
	}
	if base.temporal["energy"].StoredAmount != before || base.saveTemporalCalls != 0 {
		t.Fatalf("existing restoration receipt allowed a spend: amount=%d saves=%d", base.temporal["energy"].StoredAmount, base.saveTemporalCalls)
	}
}

func TestTemporalGrantRequestValidation(t *testing.T) {
	svc, _, _, actor, fixture := temporalGrantService(t)
	req := temporalGrantRequest(actor.PlayerID)
	req.Cost = MaterialCost{}
	req.TemporalAmount = 0
	if _, err := svc.PrepareTemporalGrantTx(context.Background(), &testTx{}, actor, req, fixture.op(t, 49)); err == nil || !strings.Contains(err.Error(), "no debit") {
		t.Fatalf("no-debit request err=%v", err)
	}
	req = temporalGrantRequest(actor.PlayerID)
	req.TemporalAmount = -1
	if _, err := svc.PrepareTemporalGrantTx(context.Background(), &testTx{}, actor, req, fixture.op(t, 50)); err == nil {
		t.Fatal("negative temporal amount accepted")
	}
	req = temporalGrantRequest(actor.PlayerID)
	req.TemporalKey = ""
	if _, err := svc.PrepareTemporalGrantTx(context.Background(), &testTx{}, actor, req, fixture.op(t, 51)); err == nil {
		t.Fatal("temporal debit without a key accepted")
	}
}

func TestTemporalDebitLockRequirementsMatchThePrepareSuffix(t *testing.T) {
	actor := testActor(t)
	reqs, err := temporalDebitLockRequirements(actor.PlayerID, EnergyKey)
	if err != nil {
		t.Fatal(err)
	}
	want := []uint16{grantLockRankEconomyOwner, grantLockRankProgression, grantLockRankScalar, grantLockRankScalar, grantLockRankTemporal}
	if len(reqs) != len(want) {
		t.Fatalf("requirements = %v", reqs)
	}
	for index, requirement := range reqs {
		if requirement.Key.DomainRank != want[index] {
			t.Fatalf("requirement %d rank = %d, want %d", index, requirement.Key.DomainRank, want[index])
		}
	}
	plain, err := temporalDebitLockRequirements(actor.PlayerID, "spirit_energy")
	if err != nil {
		t.Fatal(err)
	}
	if len(plain) != 3 {
		t.Fatalf("non-energy requirements = %v", plain)
	}
}
