package i5

import (
	"context"
	"errors"
	"testing"
	"time"

	"gxb.local/backend/v2/internal/domain/economy"
	"gxb.local/backend/v2/internal/domain/grant"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/domain/player"
)

func exchangeGrantPlan(pid identity.PlayerID, lines []grant.Line, key string) grant.Plan {
	return grant.Plan{
		PlayerID: pid,
		Source:   grant.SourceIdentity{Domain: "events", Operation: "claim", BusinessKey: key, Occurrence: "7", PolicyVersion: "events-test"},
		Lines:    lines,
	}
}

func TestPrepareMaterialExchangeGrantAcceptsScalarRestoration(t *testing.T) {
	svc, store, _, actor, fixture := exchangeService(t)
	req := MaterialExchangeRequest{
		Cost:        MaterialCost{Stacks: []StackMaterialCost{{ItemID: 100, Amount: 1}}},
		Restoration: exchangeGrantPlan(actor.PlayerID, []grant.Line{{Kind: grant.ScalarCurrency, ResourceKey: "crystal", Amount: 5}}, "scalar-restoration"),
	}
	txv := &testTx{}
	prepared, err := svc.PrepareMaterialExchangeGrantTx(context.Background(), txv, actor, req, fixture.op(t, 40))
	if err != nil {
		t.Fatal(err)
	}
	if store.stacks[100].Quantity != 5 || store.saveStackCalls != 0 || store.saveScalarCalls != 0 {
		t.Fatalf("prepare wrote: stack=%d stackSaves=%d scalarSaves=%d", store.stacks[100].Quantity, store.saveStackCalls, store.saveScalarCalls)
	}
	result, err := svc.ApplyMaterialExchangeTx(context.Background(), txv, prepared)
	if err != nil {
		t.Fatal(err)
	}
	if got := store.stacks[100].Quantity; got != 4 {
		t.Fatalf("debit quantity=%d", got)
	}
	if !store.scalarExists || store.scalar.ResourceKey != "crystal" || store.scalar.Amount != 5 {
		t.Fatalf("scalar restoration=%+v", store.scalar)
	}
	if len(result.Debit.Stacks) != 1 || len(result.Restoration.Awards) != 1 {
		t.Fatalf("result=%+v", result)
	}
}

func TestPrepareMaterialExchangeGrantRejectsDebitCreditCollision(t *testing.T) {
	svc, store, _, actor, fixture := exchangeService(t)
	req := MaterialExchangeRequest{
		Cost:        MaterialCost{Stacks: []StackMaterialCost{{ItemID: 100, Amount: 1}}},
		Restoration: exchangeGrantPlan(actor.PlayerID, []grant.Line{{Kind: grant.StackItem, ItemID: 100, Amount: 1}}, "collision"),
	}
	_, err := svc.PrepareMaterialExchangeGrantTx(context.Background(), &testTx{}, actor, req, fixture.op(t, 41))
	if !errors.Is(err, ErrMaterialExchangeResourceCollision) {
		t.Fatalf("err=%v", err)
	}
	if store.stacks[100].Quantity != 5 || store.saveStackCalls != 0 || store.deleteStackCalls != 0 {
		t.Fatal("collision mutated state")
	}
}

func TestPrepareMaterialExchangeGrantRefusesAlreadySettled(t *testing.T) {
	svc, store, _, actor, fixture := exchangeService(t)
	plan := exchangeGrantPlan(actor.PlayerID, []grant.Line{{Kind: grant.StackItem, ItemID: 200, Amount: 1}}, "settled")
	if _, err := svc.SettleGrantTx(context.Background(), &testTx{}, actor, plan, fixture.op(t, 42), GrantTxOptions{AllowOverflowMail: true}); err != nil {
		t.Fatal(err)
	}
	before := store.stacks[100].Quantity
	req := MaterialExchangeRequest{Cost: MaterialCost{Stacks: []StackMaterialCost{{ItemID: 100, Amount: 1}}}, Restoration: plan}
	_, err := svc.PrepareMaterialExchangeGrantTx(context.Background(), &testTx{}, actor, req, fixture.op(t, 43))
	if !errors.Is(err, ErrMaterialExchangeGrantAlreadySettled) {
		t.Fatalf("err=%v", err)
	}
	if store.stacks[100].Quantity != before {
		t.Fatal("existing nested receipt allowed debit")
	}
}

func TestPrepareMaterialExchangeGrantKeepsUnionRanksNonDecreasing(t *testing.T) {
	actor := testActor(t)
	now := time.Unix(1700000100, 0).UTC()
	policies := map[grant.LineKind]ResourcePolicy{
		grant.ScalarCurrency: {Kind: grant.ScalarCurrency, PolicyVersion: testContentRevisionA},
		grant.PlayerExp:      {Kind: grant.PlayerExp, PolicyVersion: testContentRevisionA},
		grant.Temporal: {Kind: grant.Temporal, PolicyVersion: testContentRevisionA,
			Descriptor: &TemporalDescriptor{Revision: testContentRevisionA, ResourceKey: "energy", RegenEvery: 5 * time.Minute, RegenAmount: 1, CapRule: "PLAYER_LEVEL_ENERGY"}},
	}
	base := &testStore{
		policies:        policies,
		scalarExists:    true,
		scalar:          economy.ScalarBalance{PlayerID: actor.PlayerID, ResourceKey: "gold", Amount: 5, StateVersion: 1, UpdatedAt: now},
		progression:     player.Progression{PlayerID: actor.PlayerID, Level: 1, StateVersion: 1, UpdatedAt: now},
		functionVersion: 1,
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
			testContentRevisionA: {Revision: testContentRevisionA, Rows: []player.ProgressionRow{{Level: 1, MaxEnergy: 60}}},
		},
		functionPolicies: map[string]FunctionGatePolicy{testContentRevisionA: {Revision: testContentRevisionA}},
	}, stackDefs: map[int64]economy.StackDefinition{
		100: {ItemID: 100, StackCap: 99},
		200: {ItemID: 200, StackCap: 99, OverflowToMail: true},
	}}
	rs := newMemoryReceipts()
	svc := Service{Store: store, Content: content, Functions: NoFunctionAnnouncements{}, Directory: &testDirectory{version: 1}, Receipts: rs, ReceiptRead: rs}
	req := MaterialExchangeRequest{
		Cost: MaterialCost{
			Scalars: []ScalarMaterialCost{{ResourceKey: "gold", Amount: 1}},
			Stacks:  []StackMaterialCost{{ItemID: 100, Amount: 1}},
		},
		Restoration: exchangeGrantPlan(actor.PlayerID, []grant.Line{
			{Kind: grant.PlayerExp, Amount: 1},
			{Kind: grant.ScalarCurrency, ResourceKey: "crystal", Amount: 2},
			{Kind: grant.StackItem, ItemID: 200, Amount: 3},
		}, "union-ranks"),
		AllowOverflowMail: true,
	}
	fixture := operationFixture{revision: testContentRevisionA}
	prepared, err := svc.PrepareMaterialExchangeGrantTx(context.Background(), &testTx{}, actor, req, fixture.op(t, 44))
	if err != nil {
		t.Fatal(err)
	}
	seen := map[uint16]bool{}
	previous := uint16(0)
	for index, lock := range prepared.grantPreflight.Locks {
		rank := lock.Key.DomainRank
		if index > 0 && rank < previous {
			t.Fatalf("lock ranks decrease: %v", prepared.grantPreflight.Locks)
		}
		previous = rank
		seen[rank] = true
	}
	for _, rank := range []uint16{grantLockRankMailNamespace, grantLockRankEconomyOwner, grantLockRankScalar, grantLockRankStack, grantLockRankDirectory} {
		if !seen[rank] {
			t.Fatalf("union is missing rank %d: %v", rank, prepared.grantPreflight.Locks)
		}
	}
	if !(grantLockRankMailNamespace < grantLockRankEconomyOwner && grantLockRankEconomyOwner < grantLockRankScalar &&
		grantLockRankScalar < grantLockRankStack && grantLockRankStack < grantLockRankDirectory) {
		t.Fatal("rank constants drifted from 610 < 700 < 720 < 722 < 740")
	}
}
