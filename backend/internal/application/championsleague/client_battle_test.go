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
	err                 error
	closes              int
	terminals           int
	flights             int
	clientBattleFlights int
}

func (c *deferredLeagueCombat) ResolveDetached(context.Context, operation.Context, ids.UUID) *combat.Flight {
	c.flights++
	f := &combat.Flight{Done: make(chan struct{}), Err: c.err}
	close(f.Done)
	return f
}

func (c *deferredLeagueCombat) ResolveDetachedForClientBattle(context.Context, operation.Context, ids.UUID, combat.ClientBattleDecision) (*combat.Flight, error) {
	c.clientBattleFlights++
	if c.err != nil {
		return nil, c.err
	}
	return &combat.Flight{Done: make(chan struct{}), Err: nil}, nil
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
// used by the player-started fight runs the request-scoped issue gate and
// returns the deferral unchanged: it never waits the budget out, closes or
// settles the attempt, and starts no background settle.
func TestFinishPreservesClientBattleDeferral(t *testing.T) {
	fake := &deferredLeagueCombat{err: fmt.Errorf("league: %w", &cd.ClientBattleRequiredError{Jobs: []cd.ClientJob{deferredLeagueJob()}})}
	match := d.Match{ID: ids.UUID{2}, Status: "FIGHTING", Attempt: ids.UUID{1}}
	service := Service{Combat: fake, Store: &deferredLeagueStore{match: match}}
	decision := combat.ClientBattleDecision{Mode: cd.ModeChampionsLeague}
	_, err := service.finish(context.Background(), match, operation.Context{}, &decision, time.Minute)
	if !errors.Is(err, cd.ErrClientBattleRequired) {
		t.Fatalf("deferral lost: %v", err)
	}
	var carried *cd.ClientBattleRequiredError
	if !errors.As(err, &carried) || len(carried.Jobs) != 1 || carried.Jobs[0] != deferredLeagueJob() {
		t.Fatalf("deferral jobs lost: %+v", carried)
	}
	if fake.closes != 0 || fake.terminals != 0 || fake.flights != 0 || fake.clientBattleFlights != 1 {
		t.Fatalf("closes %d terminals %d flights %d request gates %d", fake.closes, fake.terminals, fake.flights, fake.clientBattleFlights)
	}
}

// TestFinishWithoutDecisionStaysServer proves a nil decision (the season
// reconciler) enters the plain detached flight and never the request gate.
func TestFinishWithoutDecisionStaysServer(t *testing.T) {
	fake := &deferredLeagueCombat{err: cd.ErrResolverRetryable}
	match := d.Match{ID: ids.UUID{2}, Status: "FIGHTING", Attempt: ids.UUID{1}}
	service := Service{Combat: fake, Store: &deferredLeagueStore{match: match}}
	if _, err := service.finish(context.Background(), match, operation.Context{}, nil, time.Second); !errors.Is(err, cd.ErrResolverRetryable) {
		t.Fatalf("background finish: %v", err)
	}
	if fake.flights != 1 || fake.clientBattleFlights != 0 {
		t.Fatalf("background finish flights %d request gates %d", fake.flights, fake.clientBattleFlights)
	}
}

// TestChampionsLeagueJobDeadlineFitsTheResultDeadline is the design's deadline
// rule: even the widest route tuning job window (plus its safety margin) ends
// before the league match's own result deadline, so an issued job can never
// outlive the fight it belongs to.
func TestChampionsLeagueJobDeadlineFitsTheResultDeadline(t *testing.T) {
	result := time.Duration(d.ResultSeconds) * time.Second
	if window := cd.ClientJobWindow(cd.MaxJobDeadlineSeconds); window >= result {
		t.Fatalf("job window %s leaves nothing of the %s league result deadline", window, result)
	}
}
