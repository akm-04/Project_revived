package championsleague

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"gxb.local/backend/v2/internal/application/combat"
	d "gxb.local/backend/v2/internal/domain/championsleague"
	cd "gxb.local/backend/v2/internal/domain/combat"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

func deferredLeagueJob() cd.ClientJob {
	return cd.ClientJob{
		AttemptID:         ids.UUID{1},
		Mode:              string(cd.ModeChampionsLeague),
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

type deferredLeagueCombat struct {
	Combat
	err       error
	closes    int
	terminals int
	flights   int
}

func (c *deferredLeagueCombat) ResolveDetached(context.Context, operation.Context, ids.UUID) *combat.Flight {
	c.flights++
	f := &combat.Flight{Done: make(chan struct{}), Err: c.err}
	close(f.Done)
	return f
}

func (c *deferredLeagueCombat) CloseTx(context.Context, tx.Tx, combat.TerminalRequest) (combat.Closed, error) {
	c.closes++
	return combat.Closed{}, nil
}

func (c *deferredLeagueCombat) TerminalTx(context.Context, tx.Tx, combat.TerminalRequest) (combat.Settled, error) {
	c.terminals++
	return combat.Settled{}, nil
}

type deferredLeagueStore struct {
	Store
	match d.Match
}

func (s *deferredLeagueStore) MatchTx(context.Context, tx.Queryer, ids.UUID) (d.Match, bool, error) {
	return s.match, true, nil
}

// TestFinishPreservesClientBattleDeferral proves the CHAMPIONS_LEAGUE finish
// used by the player-started fight returns the deferral unchanged and never
// closes or settles the attempt.
func TestFinishPreservesClientBattleDeferral(t *testing.T) {
	fake := &deferredLeagueCombat{err: fmt.Errorf("league: %w", &cd.ClientBattleRequiredError{Jobs: []cd.ClientJob{deferredLeagueJob()}})}
	match := d.Match{ID: ids.UUID{2}, Status: "FIGHTING", Attempt: ids.UUID{1}}
	service := Service{Combat: fake, Store: &deferredLeagueStore{match: match}}
	_, err := service.finish(context.Background(), match, operation.Context{}, time.Second)
	if !errors.Is(err, cd.ErrClientBattleRequired) {
		t.Fatalf("deferral lost: %v", err)
	}
	var carried *cd.ClientBattleRequiredError
	if !errors.As(err, &carried) || len(carried.Jobs) != 1 || carried.Jobs[0] != deferredLeagueJob() {
		t.Fatalf("deferral jobs lost: %+v", carried)
	}
	if fake.closes != 0 || fake.terminals != 0 || fake.flights != 1 {
		t.Fatalf("closes %d terminals %d flights %d", fake.closes, fake.terminals, fake.flights)
	}
}
