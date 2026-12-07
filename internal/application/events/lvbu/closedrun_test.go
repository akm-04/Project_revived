package lvbu

import (
	"context"
	"fmt"
	"testing"
	"time"

	"gxb.local/backend/v2/internal/application/combat"
	appevents "gxb.local/backend/v2/internal/application/events"
	gen "gxb.local/backend/v2/internal/application/generation"
	"gxb.local/backend/v2/internal/application/playerroot"
	"gxb.local/backend/v2/internal/content/builtin"
	cd "gxb.local/backend/v2/internal/domain/combat"
	"gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/lvbu"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/domain/modes"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

type closedRunClock struct{ at time.Time }

func (c closedRunClock) Now(context.Context) (time.Time, error) { return c.at, nil }

type closedRunTx struct{}

func (closedRunTx) QueryRow(context.Context, string, ...any) tx.Row             { return nil }
func (closedRunTx) Exec(context.Context, string, ...any) (tx.CommandTag, error) { return nil, nil }
func (closedRunTx) Commit(context.Context) error                                { return nil }
func (closedRunTx) Rollback(context.Context) error                              { return nil }

type closedRunBeginner struct{}

func (closedRunBeginner) Begin(context.Context, tx.Options) (tx.Tx, error) { return closedRunTx{}, nil }

type closedRunPlayers struct{}

func (closedRunPlayers) LockPlayerRootsTx(_ context.Context, _ tx.Tx, server identity.LogicalServerID, players []identity.PlayerID) ([]playerroot.Root, error) {
	roots := make([]playerroot.Root, 0, len(players))
	for _, player := range players {
		roots = append(roots, playerroot.Root{PlayerID: player, LogicalServerID: server})
	}
	return roots, nil
}

type closedRunEvents struct {
	Occurrences
	occurrence events.Occurrence
}

func (e closedRunEvents) LockOccurrenceSharedTx(context.Context, tx.Tx, int64) (*events.Occurrence, error) {
	return &e.occurrence, nil
}

func (e closedRunEvents) DefinitionTx(context.Context, tx.Queryer, int64, int64) (*appevents.DefinitionRecord, error) {
	return &appevents.DefinitionRecord{Body: events.Definition{Archetype: events.ArchetypeMinigame}}, nil
}

type closedRunContent struct {
	Content
	catalog d.Catalog
}

func (c closedRunContent) EventLvbuCatalogTx(context.Context, tx.Queryer, string) (d.Catalog, error) {
	return c.catalog, nil
}

type closedRunStore struct {
	*retireStore
	catalog d.Catalog
	at      time.Time
}

func (s *closedRunStore) LockLvbuStateTx(context.Context, tx.Tx, identity.PlayerID, int64, d.State, time.Time) (d.State, int64, error) {
	state, err := d.Initial(s.catalog, modes.Day(s.at))
	return state, 0, err
}

type closedResolveCombat struct {
	*retireCombat
	resolves int
}

func (c *closedResolveCombat) Resolve(context.Context, operation.Context, ids.UUID) (combat.Resolved, error) {
	c.resolves++
	return combat.Resolved{}, fmt.Errorf("%w: client battle failed", cd.ErrResolverPermanent)
}

// TestCompleteClosedRunRetiresPermanentFailure proves the closed-run
// reconciler closes every round and deletes the pending record instead of
// looping forever on a permanent failure.
func TestCompleteClosedRunRetiresPermanentFailure(t *testing.T) {
	at := time.Unix(1800000000, 0).UTC()
	run := newRetireRun(t, at)
	for index := range run.locators {
		run.fail(index)
	}
	built, err := builtin.Load()
	if err != nil {
		t.Fatal(err)
	}
	end := at.Add(-time.Hour)
	start := at.Add(-2 * time.Hour)
	store := &closedRunStore{retireStore: &retireStore{}, catalog: built.EventLvbu.Catalog, at: at}
	service := Service{
		Timed:   gen.TimedRunner{Binder: gen.Binder{Time: closedRunClock{at: at}}, Runner: tx.Runner{DB: closedRunBeginner{}}},
		Fresh:   closedRunTx{},
		Store:   store,
		Events:  closedRunEvents{occurrence: events.Occurrence{ID: run.record.OccurrenceID, LogicalServerID: 1, ActivityID: d.ActivityID, DefinitionRevision: 1, StartsAt: start, EndsAt: &end}},
		Content: closedRunContent{catalog: built.EventLvbu.Catalog},
		Players: closedRunPlayers{},
		Combat:  &closedResolveCombat{retireCombat: run.combat},
	}
	retired, err := service.completeClosedRun(context.Background(), operation.Context{ID: ids.UUID{5}, StartedAt: at}, run.record)
	if err != nil {
		t.Fatal(err)
	}
	if !retired || run.combat.closeCalls != 1 || len(run.combat.closeRequests) != d.TournamentRounds {
		t.Fatalf("retired=%v closeCalls=%d requests=%d", retired, run.combat.closeCalls, len(run.combat.closeRequests))
	}
	if len(store.deleted) != 1 {
		t.Fatalf("deleted %d records", len(store.deleted))
	}
}
