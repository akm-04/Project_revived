package workplace

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"gxb.local/backend/v2/internal/application/combat"
	cd "gxb.local/backend/v2/internal/domain/combat"
	"gxb.local/backend/v2/internal/domain/identity"
	d "gxb.local/backend/v2/internal/domain/workplace"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

func deferredWorkplaceJob() cd.ClientJob {
	return cd.ClientJob{
		AttemptID:         ids.UUID{1},
		Mode:              string(cd.ModeWorkplace),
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

type deferredWorkplaceCombat struct {
	Combat
	err       error
	closes    int
	resolve   int
	decisions []combat.ClientBattleDecision
}

func (c *deferredWorkplaceCombat) Resolve(context.Context, operation.Context, ids.UUID) (combat.Resolved, error) {
	c.resolve++
	return combat.Resolved{}, c.err
}

func (c *deferredWorkplaceCombat) ResolveForClientBattle(_ context.Context, _ operation.Context, _ ids.UUID, decision combat.ClientBattleDecision) (combat.Resolved, error) {
	c.decisions = append(c.decisions, decision)
	return combat.Resolved{}, c.err
}

func (c *deferredWorkplaceCombat) CloseTx(context.Context, tx.Tx, combat.TerminalRequest) (combat.Closed, error) {
	c.closes++
	return combat.Closed{}, nil
}

func (c *deferredWorkplaceCombat) TerminalTx(context.Context, tx.Tx, combat.TerminalRequest) (combat.Settled, error) {
	return combat.Settled{}, nil
}

// TestClaimPreservesClientBattleDeferral proves the workplace claim request
// returns the deferral unchanged before any close, counter or grant.
func TestClaimPreservesClientBattleDeferral(t *testing.T) {
	at := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	actor := identity.ActorContext{PlayerID: 7, LogicalServerID: 1}
	fake := &deferredWorkplaceCombat{err: fmt.Errorf("workplace: %w", &cd.ClientBattleRequiredError{Jobs: []cd.ClientJob{deferredWorkplaceJob()}})}
	store := &startChoiceStore{state: d.State{Slots: map[int64]*d.Occurrence{
		1: {ID: "workplace-1", Team: 1, Job: 10, Revision: startChoiceRevision, Start: at.Unix() - 3600, Quote: d.Quote{Seconds: 10}, Attempt: ids.UUID{1}.String()},
	}}}
	mode := startChoiceMode(at, store, &startChoiceCombat{})
	mode.Combat = fake
	_, err := mode.Claim(context.Background(), actor, 1, startChoiceOperation(t, ids.UUID{2}, at))
	if !errors.Is(err, cd.ErrClientBattleRequired) {
		t.Fatalf("deferral lost: %v", err)
	}
	var carried *cd.ClientBattleRequiredError
	if !errors.As(err, &carried) || len(carried.Jobs) != 1 || carried.Jobs[0] != deferredWorkplaceJob() {
		t.Fatalf("deferral jobs lost: %+v", carried)
	}
	if fake.closes != 0 {
		t.Fatalf("closes %d", fake.closes)
	}
	if fake.resolve != 0 || len(fake.decisions) != 1 || fake.decisions[0].Mode != cd.ModeWorkplace {
		t.Fatalf("the claim did not use the request decision: resolves %d decisions %+v", fake.resolve, fake.decisions)
	}
}
