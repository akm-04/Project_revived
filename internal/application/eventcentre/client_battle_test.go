package eventcentre

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	appcombat "gxb.local/backend/v2/internal/application/combat"
	cd "gxb.local/backend/v2/internal/domain/combat"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

func deferredBoardJob() cd.ClientJob {
	return cd.ClientJob{
		AttemptID:         ids.UUID{1},
		Mode:              string(cd.ModeEventCentreBoard),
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

type deferredBoardCombat struct {
	startChoiceCombat
	err       error
	closes    int
	terminals int
	batches   int
}

func (c *deferredBoardCombat) Resolve(context.Context, operation.Context, ids.UUID) (appcombat.Resolved, error) {
	return appcombat.Resolved{}, c.err
}

func (c *deferredBoardCombat) ResolveBatchForClientBattle(context.Context, operation.Context, []ids.UUID, appcombat.ClientBattleDecision) ([]appcombat.Resolved, error) {
	c.batches++
	return nil, c.err
}

func (c *deferredBoardCombat) CloseTx(context.Context, tx.Tx, appcombat.TerminalRequest) (appcombat.Closed, error) {
	c.closes++
	return appcombat.Closed{}, nil
}

func (c *deferredBoardCombat) TerminalTx(context.Context, tx.Tx, appcombat.TerminalRequest) (appcombat.Settled, error) {
	c.terminals++
	return appcombat.Settled{}, nil
}

// TestBoardInfoPreservesClientBattleDeferral proves the 1083 due-mission path
// returns the deferral unchanged instead of the A232 ErrUnavailable mapping,
// with no close and no settlement.
func TestBoardInfoPreservesClientBattleDeferral(t *testing.T) {
	at := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	actor := identity.ActorContext{PlayerID: 7, LogicalServerID: 1}
	owner := &startChoiceOwner{root: startChoiceRoot(at)}
	fake := &deferredBoardCombat{err: fmt.Errorf("eventcentre: %w", &cd.ClientBattleRequiredError{Jobs: []cd.ClientJob{deferredBoardJob()}})}
	service := startChoiceService(at, owner, &startChoiceCombat{}, &startChoiceObserver{})
	service.Combat = fake
	_, err := service.BoardInfo(context.Background(), actor, startChoiceOperation(t, ids.UUID{1}, at))
	if !errors.Is(err, cd.ErrClientBattleRequired) {
		t.Fatalf("deferral lost: %v", err)
	}
	if errors.Is(err, ErrUnavailable) {
		t.Fatal("deferral became ErrUnavailable")
	}
	var carried *cd.ClientBattleRequiredError
	if !errors.As(err, &carried) || len(carried.Jobs) != 1 || carried.Jobs[0] != deferredBoardJob() {
		t.Fatalf("deferral jobs lost: %+v", carried)
	}
	if fake.closes != 0 || fake.terminals != 0 || fake.batches != 1 {
		t.Fatalf("closes %d terminals %d batches %d", fake.closes, fake.terminals, fake.batches)
	}
}
