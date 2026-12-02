package arena

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"gxb.local/backend/v2/internal/application/combat"
	gen "gxb.local/backend/v2/internal/application/generation"
	"gxb.local/backend/v2/internal/application/i5"
	d "gxb.local/backend/v2/internal/domain/arena"
	cd "gxb.local/backend/v2/internal/domain/combat"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/receipt"
	"gxb.local/backend/v2/internal/foundation/tx"
)

func deferredArenaJob() cd.ClientJob {
	return cd.ClientJob{
		AttemptID:         ids.UUID{1},
		Mode:              string(cd.ModeArena),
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

type deferredArenaCombat struct {
	Combat
	err     error
	closes  int
	flights int
}

func (c *deferredArenaCombat) ResolveDetached(context.Context, operation.Context, ids.UUID) *combat.Flight {
	c.flights++
	f := &combat.Flight{Done: make(chan struct{}), Err: c.err}
	close(f.Done)
	return f
}

func (c *deferredArenaCombat) CloseTx(context.Context, tx.Tx, combat.TerminalRequest) (combat.Closed, error) {
	c.closes++
	return combat.Closed{}, nil
}

func (c *deferredArenaCombat) AttemptTx(context.Context, tx.Queryer, ids.UUID) (cd.Attempt, bool, error) {
	return cd.Attempt{State: cd.Terminal}, true, nil
}

func deferredArenaResolver() *deferredArenaCombat {
	return &deferredArenaCombat{err: fmt.Errorf("arena: %w", &cd.ClientBattleRequiredError{Jobs: []cd.ClientJob{deferredArenaJob()}})}
}

func assertArenaDeferral(t *testing.T, err error) {
	t.Helper()
	if !errors.Is(err, cd.ErrClientBattleRequired) {
		t.Fatalf("deferral lost: %v", err)
	}
	var carried *cd.ClientBattleRequiredError
	if !errors.As(err, &carried) || len(carried.Jobs) != 1 || carried.Jobs[0] != deferredArenaJob() {
		t.Fatalf("deferral jobs lost: %+v", carried)
	}
}

// TestConcludePreservesClientBattleDeferral drives the shared arena conclude
// seam and proves the deferral returns unchanged with no close and no settle.
func TestConcludePreservesClientBattleDeferral(t *testing.T) {
	fake := deferredArenaResolver()
	service := Service{Combat: fake}
	_, err := service.conclude(context.Background(), d.Match{Status: d.StatusFighting, AttemptID: ids.UUID{1}}, operation.Context{}, time.Time{}, nil)
	assertArenaDeferral(t, err)
	if fake.closes != 0 || fake.flights != 1 {
		t.Fatalf("closes %d flights %d", fake.closes, fake.flights)
	}
}

type deferredArenaStore struct {
	Store
	match d.Match
}

func (s *deferredArenaStore) ReadMatchTx(context.Context, tx.Queryer, ids.UUID, bool) (d.Match, bool, error) {
	return s.match, true, nil
}

// TestReconcilerMatchDoesNotSettleClientBattleDeferral proves the arena
// background reconciler returns the deferral as-is and performs no close.
func TestReconcilerMatchDoesNotSettleClientBattleDeferral(t *testing.T) {
	fake := deferredArenaResolver()
	match := d.Match{ID: ids.UUID{2}, Status: d.StatusFighting, AttemptID: ids.UUID{1}}
	reconciler := Reconciler{Service: Service{Combat: fake, Store: &deferredArenaStore{match: match}}}
	settled, err := reconciler.match(context.Background(), match.ID, gen.TimedOperation{}, time.Unix(1_800_000_000, 0))
	assertArenaDeferral(t, err)
	if settled || fake.closes != 0 {
		t.Fatalf("settled %t closes %d", settled, fake.closes)
	}
}

type deferredArenaTournamentStore struct {
	Store
	room d.TournamentRoom
}

func (s *deferredArenaTournamentStore) ReadTournamentRoomTx(context.Context, tx.Queryer, ids.UUID, bool) (d.TournamentRoom, bool, error) {
	return s.room, true, nil
}

type deferredArenaClock struct{}

func (deferredArenaClock) Now(context.Context) (time.Time, error) {
	return time.Unix(1_800_000_000, 0), nil
}

type deferredArenaBeginner struct{ tx.Beginner }

type deferredArenaQueryer struct{ tx.Queryer }
type deferredArenaContent struct{ Content }
type deferredArenaFence struct{ Fence }
type deferredArenaCosts struct{ i5.TxMaterialCostDebiter }
type deferredArenaGrants struct{ Grants }
type deferredArenaValues struct{ Values }
type deferredArenaMail struct{ Mail }
type deferredArenaAchievements struct{ Achievements }
type deferredArenaFacts struct{ Facts }
type deferredArenaRoster struct{ Roster }
type deferredArenaOwned struct{ OwnedHeroReader }
type deferredArenaDirectory struct{ Directory }
type deferredArenaGuilds struct{ Guilds }
type deferredArenaServers struct{ Servers }
type deferredArenaReceipts struct{ receipt.Store }
type deferredArenaReceiptRead struct{ receipt.Reader }
type deferredArenaCounts struct{ BattleCounts }
type deferredArenaPartners struct{ PartnerMissions }

func readyArenaService(combat Combat, store Store) Service {
	return Service{
		Timed:           gen.TimedRunner{Binder: gen.Binder{Time: deferredArenaClock{}}, Runner: tx.Runner{DB: deferredArenaBeginner{}}},
		Fresh:           deferredArenaQueryer{},
		Store:           store,
		Content:         deferredArenaContent{},
		Fence:           deferredArenaFence{},
		Costs:           deferredArenaCosts{},
		Grants:          deferredArenaGrants{},
		Values:          deferredArenaValues{},
		Mail:            deferredArenaMail{},
		Achievements:    deferredArenaAchievements{},
		Facts:           deferredArenaFacts{},
		Combat:          combat,
		Heroes:          deferredArenaRoster{},
		Pets:            deferredArenaRoster{},
		OwnedHeroes:     deferredArenaOwned{},
		Directory:       deferredArenaDirectory{},
		Guilds:          deferredArenaGuilds{},
		Servers:         deferredArenaServers{},
		Receipts:        deferredArenaReceipts{},
		ReceiptRead:     deferredArenaReceiptRead{},
		BattleCounts:    deferredArenaCounts{},
		PartnerMissions: deferredArenaPartners{},
	}
}

// TestResolveTournamentCombatReturnsClientBattleDeferral proves the arena
// tournament reconciler passes the deferral through as-is before any settle.
func TestResolveTournamentCombatReturnsClientBattleDeferral(t *testing.T) {
	fake := deferredArenaResolver()
	identifier := ids.UUID{5}
	room := d.TournamentRoom{Identifier: identifier, Status: d.RoomFighting, Attempts: make([]ids.UUID, d.SelectionTeamCount)}
	room.Attempts[0] = ids.UUID{1}
	service := readyArenaService(fake, &deferredArenaTournamentStore{room: room})
	got, err := service.ResolveTournamentCombat(context.Background(), identifier, operation.Context{})
	assertArenaDeferral(t, err)
	if got.Identifier != identifier || fake.closes != 0 || fake.flights != 1 {
		t.Fatalf("room %+v closes %d flights %d", got.Identifier, fake.closes, fake.flights)
	}
}
