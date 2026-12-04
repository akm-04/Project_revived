package oneonone

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"gxb.local/backend/v2/internal/application/combat"
	gen "gxb.local/backend/v2/internal/application/generation"
	cd "gxb.local/backend/v2/internal/domain/combat"
	d "gxb.local/backend/v2/internal/domain/oneonone"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

func deferredOneOnOneJob() cd.ClientJob {
	return cd.ClientJob{
		AttemptID:         ids.UUID{1},
		Mode:              string(cd.ModeOneOnOne),
		EngineABI:         "GXB_CLIENT_ENGINE_V1",
		CorpusID:          "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
		TransformID:       "resolver-input/v1",
		SnapshotHash:      "1123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
		PreparedInputHash: "2123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
		StreamPolicy:      cd.ClientEntropyPolicyVersion,
		Seed:              [6]uint32{1, 2, 3, 4, 5, 6},
		Deadline:          time.Unix(1_800_000_000, 0).UTC(),
	}
}

type deferredOneOnOneCombat struct {
	Combat
	err     error
	closes  int
	flights int
	batches int
}

func (c *deferredOneOnOneCombat) ResolveDetached(context.Context, operation.Context, ids.UUID) *combat.Flight {
	c.flights++
	f := &combat.Flight{Done: make(chan struct{}), Err: c.err}
	close(f.Done)
	return f
}

func (c *deferredOneOnOneCombat) ResolveBatchForClientBattle(context.Context, operation.Context, []ids.UUID, combat.ClientBattleDecision) ([]combat.Resolved, error) {
	c.batches++
	return nil, c.err
}

func (c *deferredOneOnOneCombat) CloseTx(context.Context, tx.Tx, combat.TerminalRequest) (combat.Closed, error) {
	c.closes++
	return combat.Closed{}, nil
}

func (c *deferredOneOnOneCombat) AttemptTx(context.Context, tx.Queryer, ids.UUID) (cd.Attempt, bool, error) {
	return cd.Attempt{State: cd.Terminal}, true, nil
}

type deferredOneOnOneStore struct {
	Store
	match d.Match
}

func (s *deferredOneOnOneStore) ReadMatchTx(context.Context, tx.Queryer, ids.UUID, bool) (d.Match, bool, error) {
	return s.match, true, nil
}

func assertOneOnOneDeferral(t *testing.T, err error) {
	t.Helper()
	if !errors.Is(err, cd.ErrClientBattleRequired) {
		t.Fatalf("deferral lost: %v", err)
	}
	var carried *cd.ClientBattleRequiredError
	if !errors.As(err, &carried) || len(carried.Jobs) != 1 || carried.Jobs[0] != deferredOneOnOneJob() {
		t.Fatalf("deferral jobs lost: %+v", carried)
	}
}

// TestConcludePreservesClientBattleDeferral proves the shared one-on-one round
// seam returns the deferral unchanged with no close and no settle.
func TestConcludePreservesClientBattleDeferral(t *testing.T) {
	fake := &deferredOneOnOneCombat{err: fmt.Errorf("oneonone: %w", &cd.ClientBattleRequiredError{Jobs: []cd.ClientJob{deferredOneOnOneJob()}})}
	service := Service{Combat: fake}
	match := d.Match{ID: ids.UUID{2}, Status: d.StatusStarted, Rounds: []d.Round{{AttemptID: ids.UUID{1}}}}
	_, err := service.conclude(context.Background(), match, operation.Context{}, time.Time{}, nil)
	assertOneOnOneDeferral(t, err)
	if fake.closes != 0 || fake.flights != 1 {
		t.Fatalf("closes %d flights %d", fake.closes, fake.flights)
	}
}

// TestConcludeRequestWaveDefersBeforeAnyFlight proves the authenticated START
// path asks the batch API for the wave and launches no flight when the wave is
// deferred (CLIENT_BATTLE_ROUTE_V3 wave 2a).
func TestConcludeRequestWaveDefersBeforeAnyFlight(t *testing.T) {
	fake := &deferredOneOnOneCombat{err: fmt.Errorf("oneonone: %w", &cd.ClientBattleRequiredError{Jobs: []cd.ClientJob{deferredOneOnOneJob()}})}
	service := Service{Combat: fake}
	match := d.Match{ID: ids.UUID{2}, Status: d.StatusStarted, Rounds: []d.Round{{AttemptID: ids.UUID{1}}, {AttemptID: ids.UUID{3}}}}
	decision := combat.ClientBattleDecision{Mode: cd.ModeOneOnOne}
	_, err := service.conclude(context.Background(), match, operation.Context{}, time.Time{}, &decision)
	assertOneOnOneDeferral(t, err)
	if fake.batches != 1 || fake.flights != 0 || fake.closes != 0 {
		t.Fatalf("batches %d flights %d closes %d", fake.batches, fake.flights, fake.closes)
	}
}

// TestReconcilerMatchDoesNotSettleClientBattleDeferral proves the one-on-one
// background reconciler returns the deferral as-is and performs no close.
func TestReconcilerMatchDoesNotSettleClientBattleDeferral(t *testing.T) {
	fake := &deferredOneOnOneCombat{err: fmt.Errorf("oneonone: %w", &cd.ClientBattleRequiredError{Jobs: []cd.ClientJob{deferredOneOnOneJob()}})}
	match := d.Match{ID: ids.UUID{2}, Status: d.StatusStarted, Rounds: []d.Round{{AttemptID: ids.UUID{1}}}}
	reconciler := Reconciler{Service: Service{Combat: fake, Store: &deferredOneOnOneStore{match: match}}}
	err := reconciler.match(context.Background(), match.ID, gen.TimedOperation{}, time.Unix(1_800_000_000, 0))
	assertOneOnOneDeferral(t, err)
	if fake.closes != 0 {
		t.Fatalf("closes %d", fake.closes)
	}
}
