package events

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"gxb.local/backend/v2/internal/application/activitydirectory"
	domainevents "gxb.local/backend/v2/internal/domain/events"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/receipt"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// TestMutationCollisionAcceptsAnyValidJSONSnapshot is A2/X2: Run accepts any
// valid JSON snapshot, so receipt collision verification must canonicalize a
// JSON array (and its nested objects) instead of demanding an object.
func TestMutationCollisionAcceptsAnyValidJSONSnapshot(t *testing.T) {
	fixture := newExtensionRunnerFixture(t)
	actor, op := fixture.actor(), fixture.op()
	fingerprint, err := mutationFingerprint(actor, fixture.request(`{"award_id":1,"choice":1}`), json.RawMessage(`{"award_id":1,"choice":1}`))
	if err != nil {
		t.Fatal(err)
	}
	stored := receipt.Receipt{RequestFingerprint: fingerprint, ResultSchema: claimSnapshotSchema, ResultPayload: json.RawMessage(`[1,{"b":2,"a":1}]`)}
	runner := fixture.runner
	runner.Receipts = collisionReceipts{stored: stored}
	runner.ReceiptRead = collisionReceipts{stored: stored}
	out, err := runner.Run(context.Background(), actor, op, fixture.request(`{"award_id":1,"choice":1}`), func(context.Context, MutationScope) (json.RawMessage, error) {
		return json.RawMessage(`[1,{"a":1,"b":2}]`), nil
	})
	if err != nil {
		t.Fatalf("reordered array snapshot = %v, want the stored replay", err)
	}
	if string(out) != string(stored.ResultPayload) {
		t.Fatalf("replay = %s, want %s", out, stored.ResultPayload)
	}
}

func TestMutationCollisionDistinguishesAndRejectsSnapshots(t *testing.T) {
	fixture := newExtensionRunnerFixture(t)
	actor, op := fixture.actor(), fixture.op()
	fingerprint, err := mutationFingerprint(actor, fixture.request(`{"award_id":1,"choice":1}`), json.RawMessage(`{"award_id":1,"choice":1}`))
	if err != nil {
		t.Fatal(err)
	}
	run := func(payload string) (json.RawMessage, error) {
		stored := receipt.Receipt{RequestFingerprint: fingerprint, ResultSchema: claimSnapshotSchema, ResultPayload: json.RawMessage(payload)}
		runner := fixture.runner
		runner.Receipts = collisionReceipts{stored: stored}
		runner.ReceiptRead = collisionReceipts{stored: stored}
		return runner.Run(context.Background(), actor, op, fixture.request(`{"award_id":1,"choice":1}`), func(context.Context, MutationScope) (json.RawMessage, error) {
			return json.RawMessage(`[1]`), nil
		})
	}
	if _, err := run(`[2]`); !errors.As(err, new(*receipt.ConflictError)) {
		t.Fatalf("different array snapshot = %v, want a receipt conflict", err)
	}
	if _, err := run(`[1] trailing`); err == nil {
		t.Fatal("a stored snapshot with trailing data was accepted")
	}
	if _, err := run(`9223372036854775807`); err == nil {
		t.Fatal("a scalar snapshot that differs from the body was accepted")
	}
	stored := receipt.Receipt{RequestFingerprint: fingerprint, ResultSchema: claimSnapshotSchema, ResultPayload: json.RawMessage(`9223372036854775807`)}
	runner := fixture.runner
	runner.Receipts = collisionReceipts{stored: stored}
	runner.ReceiptRead = collisionReceipts{stored: stored}
	if _, err := runner.Run(context.Background(), actor, op, fixture.request(`{"award_id":1,"choice":1}`), func(context.Context, MutationScope) (json.RawMessage, error) {
		return json.RawMessage(`9223372036854775807`), nil
	}); err != nil {
		t.Fatalf("matching scalar snapshot = %v, want the stored replay", err)
	}
}

// TestMutationRetryCannotLeakAttemptOneReply is A3/X2: attempt one sets a
// provisional reply and commit retries; attempt two fails, so Run must return
// no provisional reply at all.
func TestMutationRetryCannotLeakAttemptOneReply(t *testing.T) {
	fixture := newExtensionRunnerFixture(t)
	fixture.db.commitError = definiteAbort{}
	if !tx.IsDefiniteAbortError(definiteAbort{}) || !ClaimRetry().RetryDefiniteAbort {
		t.Fatalf("fixture cannot exercise a definite-abort retry: %v %+v", tx.IsDefiniteAbortError(definiteAbort{}), ClaimRetry())
	}
	receipts := hardeningStatelessReceipts{}
	runner := fixture.runner
	runner.Receipts = receipts
	runner.ReceiptRead = receipts
	attempts := 0
	out, err := runner.Run(context.Background(), fixture.actor(), fixture.op(), fixture.request(`{"award_id":1,"choice":1}`), func(context.Context, MutationScope) (json.RawMessage, error) {
		attempts++
		if attempts == 1 {
			return json.RawMessage(`{"v":1,"awards":[{"table_id":1}]}`), nil
		}
		return nil, errors.New("second attempt failed")
	})
	if err == nil {
		t.Fatal("a failed second attempt reported success")
	}
	if out != nil {
		t.Fatalf("stale provisional reply escaped: %s", out)
	}
	if attempts != 2 {
		t.Fatalf("attempts = %d (%v), want 2", attempts, err)
	}
}

// TestNewModulesCopiesRewardCounters is A4/X1: a caller mutating its slice
// after construction must not rewrite the validated declarations.
func TestNewModulesCopiesRewardCounters(t *testing.T) {
	counters := []string{"gift_times"}
	modules, err := NewModules(append(CoreModules(), Module{ActivityID: 5000, Archetype: domainevents.ArchetypeTieredClaim, RewardCounters: counters})...)
	if err != nil {
		t.Fatal(err)
	}
	counters[0] = "awards"
	if got := modules.rewardCounters(5000); len(got) != 1 || got[0] != "gift_times" {
		t.Fatalf("stored counters = %v, want the validated declaration", got)
	}
}

// TestRewardReadScopeCannotWrite is A5/X4: the prepare callback receives a
// query-only view and cannot type-assert the caller transaction.
func TestRewardReadScopeCannotWrite(t *testing.T) {
	store := &extensionEntitlementStore{choice: 1}
	service := Entitlements{Claims: store, Grant: ChoiceGrant{Grants: &extensionSettler{}}}
	var sawTx bool
	var row tx.Row
	_, err := service.ClaimTx(context.Background(), extensionEntitlementScope(), Entitlement{RowID: 1, Period: "permanent", Choice: 1}, func(_ context.Context, scope RewardReadScope) ([]domainevents.RewardLine, error) {
		_, sawTx = scope.Query.(tx.Tx)
		row = scope.Query.QueryRow(context.Background(), "select 1")
		return []domainevents.RewardLine{{Kind: domainevents.RewardKindItem, ItemID: 50001003, Amount: 1}}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if sawTx {
		t.Fatal("the reward read scope still exposes the transaction")
	}
	if row == nil {
		t.Fatal("the query-only scope stopped serving reads")
	}
}

// TestActivityProjectUsesExactDefinitionDetails is A1/X3's read side: an exact
// details builder receives the pinned definition, and a missing pinned
// catalogue refuses before the builder runs.
func TestActivityProjectUsesExactDefinitionDetails(t *testing.T) {
	at := time.Date(2026, 12, 2, 4, 0, 0, 0, time.UTC)
	end := at.Add(time.Hour)
	newStore := func() *memoStore {
		store := &memoStore{definitions: map[[2]int64]DefinitionRecord{}}
		store.occurrences = []domainevents.Occurrence{{ID: 31, LogicalServerID: 7, ActivityID: 5000, DefinitionRevision: 7, StartsAt: at.Add(-time.Hour), EndsAt: &end}}
		store.definitions[[2]int64{5000, 7}] = DefinitionRecord{ActivityID: 5000, Revision: 7, ContentRevision: "rev-a",
			Body: domainevents.Definition{ActivityID: 5000, Revision: 7, Archetype: domainevents.ArchetypeTieredClaim, DefaultDays: 3}}
		return store
	}
	t.Run("exact builder sees the pinned definition", func(t *testing.T) {
		builder := &hardeningExactDetails{}
		catalogue := &extensionCatalogue{}
		modules, err := NewModules(append(CoreModules(), Module{ActivityID: 5000, Archetype: domainevents.ArchetypeTieredClaim, Details: builder, Catalogue: catalogue})...)
		if err != nil {
			t.Fatal(err)
		}
		provider := ActivityProvider{Store: newStore(), TableID: 5000, Queryer: &memoQueryer{}, Modules: modules}
		projection, present, err := provider.Project(context.Background(), activitydirectory.ProjectionContext{Actor: memoActor(t), DecisionAt: at})
		if err != nil {
			t.Fatal(err)
		}
		if !present || builder.calls != 1 || builder.definition.Revision != 7 || builder.definition.ContentRevision != "rev-a" {
			t.Fatalf("exact builder = %+v present %v", builder, present)
		}
		details, _ := projection.Details.(map[string]any)
		if details["exact"] != true {
			t.Fatalf("details = %v", projection.Details)
		}
		if got := catalogue.revisions; len(got) != 1 || got[0] != "rev-a" {
			t.Fatalf("catalogue saw %v, want the definition pin", got)
		}
	})
	t.Run("missing pinned catalogue refuses", func(t *testing.T) {
		builder := &hardeningExactDetails{}
		modules, err := NewModules(append(CoreModules(), Module{ActivityID: 5000, Archetype: domainevents.ArchetypeTieredClaim, Details: builder})...)
		if err != nil {
			t.Fatal(err)
		}
		provider := ActivityProvider{Store: newStore(), TableID: 5000, Queryer: &memoQueryer{}, Modules: modules}
		if _, present, err := provider.Project(context.Background(), activitydirectory.ProjectionContext{Actor: memoActor(t), DecisionAt: at}); !errors.Is(err, ErrClaimRejected) || present {
			t.Fatalf("missing catalogue = %v present %v", err, present)
		}
		if builder.calls != 0 {
			t.Fatalf("builder ran %d times without a pinned catalogue", builder.calls)
		}
	})
	t.Run("legacy builder keeps its path", func(t *testing.T) {
		modules, err := NewModules(append(CoreModules(), Module{ActivityID: 5000, Archetype: domainevents.ArchetypeTieredClaim, Details: moduleDetails{activityID: 5000}})...)
		if err != nil {
			t.Fatal(err)
		}
		provider := ActivityProvider{Store: newStore(), TableID: 5000, Queryer: &memoQueryer{}, Modules: modules}
		projection, present, err := provider.Project(context.Background(), activitydirectory.ProjectionContext{Actor: memoActor(t), DecisionAt: at})
		if err != nil {
			t.Fatal(err)
		}
		details, _ := projection.Details.(map[string]any)
		if !present || details["activity_id"] != int64(5000) {
			t.Fatalf("legacy details = %v present %v", projection.Details, present)
		}
	})
}

// hardeningStatelessReceipts models a rolled-back attempt: each PutTx looks
// inserted and no later FindTx sees it, so the budget retries the body.
type hardeningStatelessReceipts struct{}

func (hardeningStatelessReceipts) FindTx(context.Context, tx.Queryer, receipt.Identity) (receipt.Receipt, bool, error) {
	return receipt.Receipt{}, false, nil
}
func (hardeningStatelessReceipts) Find(context.Context, receipt.Identity) (receipt.Receipt, bool, error) {
	return receipt.Receipt{}, false, nil
}
func (hardeningStatelessReceipts) PutTx(_ context.Context, _ tx.Tx, record receipt.Receipt) (receipt.PutResult, error) {
	return receipt.PutResult{Receipt: record, Inserted: true}, nil
}

type hardeningExactDetails struct {
	calls      int
	definition DefinitionRecord
}

func (*hardeningExactDetails) DetailsTx(context.Context, tx.Queryer, identity.PlayerID, domainevents.Occurrence, time.Time) (map[string]any, error) {
	return map[string]any{"legacy": true}, nil
}

func (builder *hardeningExactDetails) ExactDetailsTx(_ context.Context, _ tx.Queryer, _ identity.PlayerID, _ domainevents.Occurrence, definition DefinitionRecord, _ time.Time) (map[string]any, error) {
	builder.calls++
	builder.definition = definition
	return map[string]any{"exact": true}, nil
}
