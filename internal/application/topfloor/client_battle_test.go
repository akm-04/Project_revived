package topfloor

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"gxb.local/backend/v2/internal/application/combat"
	gen "gxb.local/backend/v2/internal/application/generation"
	cd "gxb.local/backend/v2/internal/domain/combat"
	d "gxb.local/backend/v2/internal/domain/topfloor"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

func deferredJob() []cd.ClientJob {
	return []cd.ClientJob{{
		AttemptID:         ids.UUID{1},
		Mode:              string(cd.ModeTopFloor),
		EngineABI:         "GXB_CLIENT_ENGINE_V1",
		CorpusID:          "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
		TransformID:       "resolver-input/v1",
		SnapshotHash:      "1123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
		PreparedInputHash: "2123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
		StreamPolicy:      cd.ClientEntropyPolicyVersion,
		Seed:              [6]uint32{1, 2, 3, 4, 5, 6},
		Deadline:          time.Unix(1_800_000_000, 0).UTC(),
	}}
}

// deferredFightCombat is the Combat port returning the typed client battle
// deferral; close records any attempt close the handler must not perform.
type deferredFightCombat struct {
	Combat
	err      error
	closes   int
	resolve  int
	client   int
	decision combat.ClientBattleDecision
}

func (c *deferredFightCombat) Resolve(context.Context, operation.Context, ids.UUID) (combat.Resolved, error) {
	c.resolve++
	return combat.Resolved{}, c.err
}

func (c *deferredFightCombat) ResolveForClientBattle(_ context.Context, _ operation.Context, _ ids.UUID, decision combat.ClientBattleDecision) (combat.Resolved, error) {
	c.client++
	c.decision = decision
	return combat.Resolved{}, c.err
}

func (c *deferredFightCombat) CloseTx(context.Context, tx.Tx, combat.TerminalRequest) (combat.Closed, error) {
	c.closes++
	return combat.Closed{}, nil
}

func (c *deferredFightCombat) AttemptTx(context.Context, tx.Queryer, ids.UUID) (cd.Attempt, bool, error) {
	return cd.Attempt{State: cd.Terminal}, true, nil
}

func deferredCombat() *deferredFightCombat {
	return &deferredFightCombat{err: fmt.Errorf("topfloor: %w", &cd.ClientBattleRequiredError{Jobs: deferredJob()})}
}

func assertDeferral(t *testing.T, err error) {
	t.Helper()
	if !errors.Is(err, cd.ErrClientBattleRequired) {
		t.Fatalf("deferral lost: %v", err)
	}
	var carried *cd.ClientBattleRequiredError
	if !errors.As(err, &carried) || len(carried.Jobs) != 1 || carried.Jobs[0] != deferredJob()[0] {
		t.Fatalf("deferral jobs lost: %+v", carried)
	}
}

// TestFinishPreservesClientBattleDeferral proves the TOP_FLOOR request path
// returns the deferral unchanged and never closes or settles the attempt.
func TestFinishPreservesClientBattleDeferral(t *testing.T) {
	fake := deferredCombat()
	service := Service{Combat: fake}
	fight := d.Fight{Status: d.StatusStarted, AttemptID: ids.UUID{1}}
	view, err := service.finish(context.Background(), fight, operation.Context{}, nil)
	assertDeferral(t, err)
	if view.Report != nil || fake.closes != 0 || fake.resolve != 1 {
		t.Fatalf("view %+v closes %d resolves %d", view, fake.closes, fake.resolve)
	}
}

// TestFinishTaskPreservesClientBattleDeferral proves the TOP_FLOOR_TASK request
// path returns the deferral unchanged and never closes or settles the attempt.
func TestFinishTaskPreservesClientBattleDeferral(t *testing.T) {
	fake := deferredCombat()
	service := Service{Combat: fake}
	fight := d.TaskModeFight{Fight: d.Fight{Status: d.StatusStarted, AttemptID: ids.UUID{1}}}
	view, err := service.finishTask(context.Background(), fight, operation.Context{}, nil)
	assertDeferral(t, err)
	if view.Report != nil || fake.closes != 0 || fake.resolve != 1 || fake.client != 0 {
		t.Fatalf("view %+v closes %d resolves %d client %d", view, fake.closes, fake.resolve, fake.client)
	}
}

// TestFinishTaskPassesTheRequestDecision proves the TOP_FLOOR_TASK request
// path hands its explicit decision to the combat gate, and that the same helper
// with a nil decision (the reconciler) stays on Resolve.
func TestFinishTaskPassesTheRequestDecision(t *testing.T) {
	fake := deferredCombat()
	service := Service{Combat: fake}
	fight := d.TaskModeFight{Fight: d.Fight{Status: d.StatusStarted, AttemptID: ids.UUID{1}}}
	decision := combat.ClientBattleDecision{Mode: cd.ModeTopFloorTask}
	_, err := service.finishTask(context.Background(), fight, operation.Context{}, &decision)
	assertDeferral(t, err)
	if fake.resolve != 0 || fake.client != 1 || fake.decision.Mode != cd.ModeTopFloorTask {
		t.Fatalf("resolves %d client %d decision %+v", fake.resolve, fake.client, fake.decision)
	}
}

// TestReconcilerFightDoesNotSettleClientBattleDeferral proves the background
// reconciler passes the deferral through as-is and performs no close.
func TestReconcilerFightDoesNotSettleClientBattleDeferral(t *testing.T) {
	fake := deferredCombat()
	reconciler := Reconciler{Service: Service{Combat: fake}}
	fight := d.Fight{Status: d.StatusStarted, AttemptID: ids.UUID{1}}
	err := reconciler.fight(context.Background(), fight, gen.TimedOperation{}, time.Unix(1_800_000_000, 0))
	assertDeferral(t, err)
	if fake.closes != 0 || fake.resolve != 1 {
		t.Fatalf("reconciler closes %d resolves %d", fake.closes, fake.resolve)
	}
}
