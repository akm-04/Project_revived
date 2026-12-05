package events

import (
	"context"
	"errors"
	"testing"
	"time"

	gen "gxb.local/backend/v2/internal/application/generation"
	cd "gxb.local/backend/v2/internal/domain/combat"
	"gxb.local/backend/v2/internal/domain/events"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/clock"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/policy"
	"gxb.local/backend/v2/internal/foundation/tx"
)

type fakePendingBattleRuns struct {
	activityID int64
	runs       []PendingBattleRun
	listErr    error
	order      *[]int64
	limits     []int
	completed  []ids.UUID
	complete   func(PendingBattleRun) (bool, error)
}

func (f *fakePendingBattleRuns) ListPendingBattleRuns(_ context.Context, _ time.Time, limit int) ([]PendingBattleRun, error) {
	f.limits = append(f.limits, limit)
	if f.order != nil {
		*f.order = append(*f.order, f.activityID)
	}
	if f.listErr != nil {
		return nil, f.listErr
	}
	if limit > len(f.runs) {
		return append([]PendingBattleRun(nil), f.runs...), nil
	}
	return append([]PendingBattleRun(nil), f.runs[:limit]...), nil
}

func (f *fakePendingBattleRuns) CompletePendingBattleRun(_ context.Context, _ operation.Context, run PendingBattleRun) (bool, error) {
	f.completed = append(f.completed, run.RunID)
	if f.complete != nil {
		return f.complete(run)
	}
	return true, nil
}

func closedRunTimed(t *testing.T) gen.TimedOperation {
	t.Helper()
	op, err := (operation.Factory{Clock: clock.System{}}).New(policy.Set{})
	if err != nil {
		t.Fatal(err)
	}
	timed, err := gen.NewTimedOperation(op, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	return timed
}

func closedRunModules(t *testing.T, runs ...*fakePendingBattleRuns) Modules {
	t.Helper()
	modules := make([]Module, 0, len(runs))
	for _, fake := range runs {
		modules = append(modules, Module{ActivityID: fake.activityID, Archetype: events.ArchetypeRuleModifier, PendingBattleRuns: fake})
	}
	built, err := NewModules(modules...)
	if err != nil {
		t.Fatal(err)
	}
	return built
}

func newPendingBattleRun(t *testing.T) PendingBattleRun {
	t.Helper()
	runID, err := ids.NewUUID()
	if err != nil {
		t.Fatal(err)
	}
	return PendingBattleRun{RunID: runID, OccurrenceID: 7, PlayerID: identity.PlayerID(100001)}
}

// TestClosedBattleRunReconcilerPagesBounded proves one tick scans at most the
// requested limit even when a family returns more rows than asked.
func TestClosedBattleRunReconcilerPagesBounded(t *testing.T) {
	runs := make([]PendingBattleRun, 0, 20)
	for range 20 {
		runs = append(runs, newPendingBattleRun(t))
	}
	fake := &fakePendingBattleRuns{activityID: 3001, runs: runs}
	reconciler := ClosedBattleRunReconciler{Modules: closedRunModules(t, fake)}

	out, err := reconciler.Reconcile(context.Background(), closedRunTimed(t), 5)
	if err != nil {
		t.Fatal(err)
	}
	if out.Provider != reconciler.Name() || out.Scanned != 5 || out.Settled != 5 || out.Noops != 0 {
		t.Fatalf("result = %+v", out)
	}
	if len(fake.limits) != 1 || fake.limits[0] != 5 {
		t.Fatalf("page limits = %v", fake.limits)
	}
}

// TestClosedBattleRunReconcilerRetriesUnfinishedRuns proves a live client job
// keeps the run for the next tick instead of failing it.
func TestClosedBattleRunReconcilerRetriesUnfinishedRuns(t *testing.T) {
	calls := 0
	fake := &fakePendingBattleRuns{activityID: 3001, runs: []PendingBattleRun{newPendingBattleRun(t), newPendingBattleRun(t)}}
	fake.complete = func(PendingBattleRun) (bool, error) {
		calls++
		if calls == 1 {
			return false, cd.ErrNotReady
		}
		return false, cd.ErrResolverRetryable
	}
	reconciler := ClosedBattleRunReconciler{Modules: closedRunModules(t, fake)}

	out, err := reconciler.Reconcile(context.Background(), closedRunTimed(t), 10)
	if err != nil {
		t.Fatal(err)
	}
	if out.Scanned != 2 || out.Settled != 0 || out.Noops != 2 {
		t.Fatalf("result = %+v", out)
	}
}

// TestClosedBattleRunReconcilerSkipsOneBadRun proves a run that cannot complete
// does not fail the whole tick for the runs behind it.
func TestClosedBattleRunReconcilerSkipsOneBadRun(t *testing.T) {
	bad := newPendingBattleRun(t)
	fake := &fakePendingBattleRuns{activityID: 3001, runs: []PendingBattleRun{bad, newPendingBattleRun(t)}}
	fake.complete = func(run PendingBattleRun) (bool, error) {
		if run.RunID == bad.RunID {
			return false, errors.New("boom")
		}
		return true, nil
	}
	reconciler := ClosedBattleRunReconciler{Modules: closedRunModules(t, fake)}

	out, err := reconciler.Reconcile(context.Background(), closedRunTimed(t), 10)
	if err != nil {
		t.Fatal(err)
	}
	if out.Scanned != 2 || out.Settled != 1 || out.Noops != 1 {
		t.Fatalf("result = %+v", out)
	}
}

// TestClosedBattleRunReconcilerSkipsUnavailableFamily proves an uncomposed
// family never blocks the runs of another one.
func TestClosedBattleRunReconcilerSkipsUnavailableFamily(t *testing.T) {
	unavailable := &fakePendingBattleRuns{activityID: 3001, runs: []PendingBattleRun{newPendingBattleRun(t)}, listErr: ErrUnavailable}
	served := &fakePendingBattleRuns{activityID: 3002, runs: []PendingBattleRun{newPendingBattleRun(t)}}
	reconciler := ClosedBattleRunReconciler{Modules: closedRunModules(t, unavailable, served)}

	out, err := reconciler.Reconcile(context.Background(), closedRunTimed(t), 10)
	if err != nil {
		t.Fatal(err)
	}
	if out.Scanned != 1 || out.Settled != 1 || len(unavailable.completed) != 0 {
		t.Fatalf("result = %+v completed=%v", out, unavailable.completed)
	}
}

// TestClosedBattleRunReconcilerFailsOnListError proves a family's real scan
// failure still fails the tick.
func TestClosedBattleRunReconcilerFailsOnListError(t *testing.T) {
	fake := &fakePendingBattleRuns{activityID: 3001, listErr: errors.New("scan failed")}
	reconciler := ClosedBattleRunReconciler{Modules: closedRunModules(t, fake)}

	if _, err := reconciler.Reconcile(context.Background(), closedRunTimed(t), 10); err == nil {
		t.Fatal("a list failure was swallowed")
	}
}

// TestClosedBattleRunReconcilerOrdersModulesAscending proves the scan follows
// activity id, not registration order.
func TestClosedBattleRunReconcilerOrdersModulesAscending(t *testing.T) {
	var order []int64
	higher := &fakePendingBattleRuns{activityID: 3002, runs: []PendingBattleRun{newPendingBattleRun(t)}, order: &order}
	lower := &fakePendingBattleRuns{activityID: 3001, runs: []PendingBattleRun{newPendingBattleRun(t)}, order: &order}
	reconciler := ClosedBattleRunReconciler{Modules: closedRunModules(t, higher, lower)}

	if _, err := reconciler.Reconcile(context.Background(), closedRunTimed(t), 10); err != nil {
		t.Fatal(err)
	}
	if len(order) != 2 || order[0] != 3001 || order[1] != 3002 {
		t.Fatalf("scan order = %v", order)
	}
}

// TestModuleRefusesTypedNilPendingBattleRuns proves the validated registry
// catches an unset arm the way it catches every other capability.
func TestModuleRefusesTypedNilPendingBattleRuns(t *testing.T) {
	var missing *fakePendingBattleRuns
	_, err := NewModules(Module{ActivityID: 3001, Archetype: events.ArchetypeRuleModifier, PendingBattleRuns: missing})
	if err == nil {
		t.Fatal("a typed nil pending battle runs arm was accepted")
	}
}

type purgeGateChild struct {
	blocked bool
	purged  bool
	gated   bool
}

func (c *purgeGateChild) SettleMinigameTx(context.Context, tx.Tx, events.Occurrence, time.Time) error {
	return nil
}

func (c *purgeGateChild) PurgeMinigameTx(context.Context, tx.Tx, time.Time, int) (int64, error) {
	c.purged = true
	return 1, nil
}

func (c *purgeGateChild) PurgeBlockedTx(context.Context, tx.Queryer, time.Time) (bool, error) {
	c.gated = true
	return c.blocked, nil
}

// TestPurgeMinigamesHoldsGatedChild proves H5: a child whose closed occurrence
// still has a pending run keeps its rows while every other child still purges.
func TestPurgeMinigamesHoldsGatedChild(t *testing.T) {
	blocked := &purgeGateChild{blocked: true}
	open := &purgeGateChild{}
	modules, err := NewModules(
		Module{ActivityID: 3001, Archetype: events.ArchetypeMinigame, Minigame: blocked},
		Module{ActivityID: 3002, Archetype: events.ArchetypeMinigame, Minigame: open},
	)
	if err != nil {
		t.Fatal(err)
	}
	jobs := Jobs{
		Runner:     tx.Runner{DB: purgeTestBeginner{}},
		Operations: operation.Factory{Clock: clock.System{}},
		Clock:      clock.System{},
		Modules:    modules,
	}
	if err := jobs.purgeMinigames(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !blocked.gated || blocked.purged {
		t.Fatalf("gated child gated=%v purged=%v", blocked.gated, blocked.purged)
	}
	if !open.purged {
		t.Fatal("the unblocked child was not purged")
	}
}
