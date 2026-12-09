package memoir

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"gxb.local/backend/v2/internal/application/combat"
	cd "gxb.local/backend/v2/internal/domain/combat"
	"gxb.local/backend/v2/internal/domain/identity"
	d "gxb.local/backend/v2/internal/domain/memoir"
	"gxb.local/backend/v2/internal/foundation/clientbattle"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

func deferredMemoirJob() cd.ClientJob {
	return cd.ClientJob{
		AttemptID:         ids.UUID{1},
		Mode:              string(cd.ModeMemoirPlayer),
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

type deferredMemoirCombat struct {
	Combat
	err       error
	closes    int
	resolve   int
	decisions []combat.ClientBattleDecision
}

func (c *deferredMemoirCombat) Resolve(context.Context, operation.Context, ids.UUID) (combat.Resolved, error) {
	c.resolve++
	return combat.Resolved{}, c.err
}

func (c *deferredMemoirCombat) ResolveForClientBattle(_ context.Context, _ operation.Context, _ ids.UUID, decision combat.ClientBattleDecision) (combat.Resolved, error) {
	c.decisions = append(c.decisions, decision)
	return combat.Resolved{}, c.err
}

func (c *deferredMemoirCombat) CloseTx(context.Context, tx.Tx, combat.TerminalRequest) (combat.Closed, error) {
	c.closes++
	return combat.Closed{}, nil
}

type deferredMemoirStore struct {
	Store
	state d.State
}

func (s *deferredMemoirStore) ReadTx(context.Context, tx.Queryer, identity.PlayerID) (d.State, bool, error) {
	return s.state, true, nil
}

// TestResumePlayerPreservesClientBattleDeferral proves the MEMOIR_PLAYER finish
// request returns the deferral unchanged and never closes the attempt.
func TestResumePlayerPreservesClientBattleDeferral(t *testing.T) {
	at := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	actor := identity.ActorContext{PlayerID: 7, LogicalServerID: 1}
	fake := &deferredMemoirCombat{err: fmt.Errorf("memoir: %w", &cd.ClientBattleRequiredError{Jobs: []cd.ClientJob{deferredMemoirJob()}})}
	state := startChoiceState()
	state.Pending = &d.Pending{Attempt: ids.UUID{1}.String(), Kind: d.Player, Generation: startChoiceRevision}
	mode := startChoiceMode(at, &startChoiceRoster{}, &startChoiceCombat{})
	mode.Store = &deferredMemoirStore{state: state}
	mode.Combat = fake
	requestContext := clientbattle.WithRequest(context.Background(), clientbattle.Request{})
	decision := combat.RequestClientBattle(requestContext, actor, cd.ModeMemoirPlayer)
	_, err := mode.resumePlayer(requestContext, actor, startChoiceOperation(t, ids.UUID{2}, at), &decision)
	if !errors.Is(err, cd.ErrClientBattleRequired) {
		t.Fatalf("deferral lost: %v", err)
	}
	var carried *cd.ClientBattleRequiredError
	if !errors.As(err, &carried) || len(carried.Jobs) != 1 || carried.Jobs[0] != deferredMemoirJob() {
		t.Fatalf("deferral jobs lost: %+v", carried)
	}
	if fake.closes != 0 {
		t.Fatalf("closes %d", fake.closes)
	}
	if fake.resolve != 0 || len(fake.decisions) != 1 || fake.decisions[0].Mode != cd.ModeMemoirPlayer {
		t.Fatalf("the finish did not use the request decision: resolves %d decisions %+v", fake.resolve, fake.decisions)
	}
}
