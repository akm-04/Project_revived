package adventure

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	cb "gxb.local/backend/v2/internal/application/combat"
	d "gxb.local/backend/v2/internal/domain/adventure"
	cd "gxb.local/backend/v2/internal/domain/combat"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/domain/illusion"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

func deferredAdventureJob() cd.ClientJob {
	return cd.ClientJob{
		AttemptID:         ids.UUID{1},
		Mode:              string(cd.ModeAdventureCoop),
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

type deferredAdventureCombat struct {
	coopRosterCombat
	err       error
	closes    int
	resolve   int
	decisions []cb.ClientBattleDecision
}

func (c *deferredAdventureCombat) Resolve(context.Context, operation.Context, ids.UUID) (cb.Resolved, error) {
	c.resolve++
	return cb.Resolved{}, c.err
}

func (c *deferredAdventureCombat) ResolveForClientBattle(_ context.Context, _ operation.Context, _ ids.UUID, decision cb.ClientBattleDecision) (cb.Resolved, error) {
	c.decisions = append(c.decisions, decision)
	return cb.Resolved{}, c.err
}

func (c *deferredAdventureCombat) CloseTx(context.Context, tx.Tx, cb.TerminalRequest) (cb.Closed, error) {
	c.closes++
	return cb.Closed{}, nil
}

func deferredAdventureResolver() *deferredAdventureCombat {
	return &deferredAdventureCombat{err: fmt.Errorf("adventure: %w", &cd.ClientBattleRequiredError{Jobs: []cd.ClientJob{deferredAdventureJob()}})}
}

func assertAdventureDeferral(t *testing.T, err error) {
	t.Helper()
	if !errors.Is(err, cd.ErrClientBattleRequired) {
		t.Fatalf("deferral lost: %v", err)
	}
	var carried *cd.ClientBattleRequiredError
	if !errors.As(err, &carried) || len(carried.Jobs) != 1 || carried.Jobs[0] != deferredAdventureJob() {
		t.Fatalf("deferral jobs lost: %+v", carried)
	}
}

type deferredAdventureStore struct {
	Store
	occurrence d.Occurrence
}

func (s *deferredAdventureStore) ReadOccurrenceTx(context.Context, tx.Queryer, identity.PlayerID, int64) (d.Occurrence, bool, error) {
	return s.occurrence, true, nil
}

type deferredAdventureOpponents struct{}

func (deferredAdventureOpponents) ArenaOpponentTx(context.Context, tx.Queryer, identity.PlayerID, int64, uint64, time.Time) (Opponent, bool, error) {
	return Opponent{PlayerID: 9001, Heroes: []cb.Participant{{Origin: cd.OwnedForeign, Kind: cd.HeroActor, Player: 9001, Identity: 201}}}, true, nil
}

func (deferredAdventureOpponents) RobotOpponentTx(context.Context, tx.Queryer, uint64) (Opponent, bool, error) {
	return Opponent{}, false, nil
}

// TestStartCoopPreservesClientBattleDeferral proves the ADVENTURE_COOP request
// returns the deferral unchanged and never closes the attempt.
func TestStartCoopPreservesClientBattleDeferral(t *testing.T) {
	at := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	a := identity.ActorContext{PlayerID: 100007, LogicalServerID: 1}
	started := coopTestRoom(t, at, a.PlayerID, []identity.PlayerID{a.PlayerID, 100008, 100009})
	fake := deferredAdventureResolver()
	mode := newCoopTestMode(at, startChoiceContent{fantasy: illusion.Catalog{Campaigns: []illusion.Campaign{{ID: 9001, FightID: 21}}}},
		fake, &coopAdventureStore{}, &coopMailRecorder{}, &startChoiceRoomStore{room: started}, &coopBattleObserver{partners: map[identity.PlayerID][]int64{}})
	_, err := mode.StartCoop(context.Background(), a, startChoiceOperation(t, ids.UUID{9}, at))
	assertAdventureDeferral(t, err)
	if fake.closes != 0 {
		t.Fatalf("closes %d", fake.closes)
	}
	if fake.resolve != 0 || len(fake.decisions) != 1 || fake.decisions[0].Mode != cd.ModeAdventureCoop {
		t.Fatalf("the co-op start did not use the request decision: resolves %d decisions %+v", fake.resolve, fake.decisions)
	}
}

// TestFightPreservesClientBattleDeferral proves the ADVENTURE_PVP request
// returns the deferral unchanged and never closes or charges anything.
func TestFightPreservesClientBattleDeferral(t *testing.T) {
	at := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	a := identity.ActorContext{PlayerID: 100007, LogicalServerID: 1}
	store := &deferredAdventureStore{occurrence: testOccurrence(d.EventBattle, at, false)}
	fake := deferredAdventureResolver()
	mode := newCoopTestMode(at, startChoiceContent{}, fake, store, &coopMailRecorder{}, &startChoiceRoomStore{},
		&coopBattleObserver{partners: map[identity.PlayerID][]int64{}})
	mode.Functions = startChoiceFunctions{}
	mode.Directory = startChoiceDirectory{}
	mode.Opponents = deferredAdventureOpponents{}
	mode.Heroes = startChoiceRoster{}
	_, err := mode.Fight(context.Background(), a, FightRequest{Formation: []int64{101}}, startChoiceOperation(t, ids.UUID{10}, at))
	assertAdventureDeferral(t, err)
	if fake.closes != 0 {
		t.Fatalf("closes %d", fake.closes)
	}
	if fake.resolve != 0 || len(fake.decisions) != 1 || fake.decisions[0].Mode != cd.ModeAdventurePVP {
		t.Fatalf("the fight did not use the request decision: resolves %d decisions %+v", fake.resolve, fake.decisions)
	}
}
