package i5

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	gen "gxb.local/backend/v2/internal/application/generation"
	"gxb.local/backend/v2/internal/domain/economy"
	"gxb.local/backend/v2/internal/domain/grant"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/domain/player"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// revisionedContent answers the temporal descriptor of whichever revision is asked for.
type revisionedContent struct {
	*testContent
}

func (c revisionedContent) ResolveResourceTx(_ context.Context, _ tx.Queryer, revision string, line grant.Line) (ResourcePolicy, error) {
	d := &TemporalDescriptor{Revision: revision, ResourceKey: line.ResourceKey, RegenEvery: 6 * time.Minute, RegenAmount: 1, CapRule: "STATIC", StaticCap: 180, AllowExplicitGrantAboveNaturalCap: true}
	return ResourcePolicy{Kind: grant.Temporal, Descriptor: d, PolicyVersion: revision}, nil
}

func TestRepinTemporalMovesStaleRowsOnceAndKeepsAccrual(t *testing.T) {
	actor := testActor(t)
	now := time.Unix(1700001000, 0).UTC()
	anchor := now.Add(-13 * time.Minute)
	store := &testStore{
		progression: player.Progression{PlayerID: actor.PlayerID, Level: 5, StateVersion: 1, UpdatedAt: anchor},
		temporal: map[string]economy.TemporalState{
			"spirit_energy": {PlayerID: actor.PlayerID, ResourceKey: "spirit_energy", StoredAmount: 100, RegenAnchorAt: &anchor, PolicyVersion: testContentRevisionA, ContentRevision: testContentRevisionA, StateVersion: 2, UpdatedAt: anchor},
		},
	}
	svc := Service{Store: store, Content: revisionedContent{&testContent{}}, Privileges: BaselinePrivilegeProvider{}}
	if err := svc.RepinTemporalTx(context.Background(), &testTx{}, actor.PlayerID, testContentRevisionB, now); err != nil {
		t.Fatal(err)
	}
	got := store.temporal["spirit_energy"]
	if got.ContentRevision != testContentRevisionB || got.PolicyVersion != testContentRevisionB || got.StoredAmount != 102 || got.RegenAnchorAt == nil || !got.RegenAnchorAt.Equal(anchor.Add(12*time.Minute)) || got.StateVersion != 3 {
		t.Fatalf("repin state=%+v", got)
	}
	if err := svc.RepinTemporalTx(context.Background(), &testTx{}, actor.PlayerID, testContentRevisionB, now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if store.saveTemporalCalls != 1 {
		t.Fatalf("second repin wrote again: calls=%d", store.saveTemporalCalls)
	}
}

func TestDebitTemporalSpendsAtOperationTimeAndRefusesShortOrStaleRows(t *testing.T) {
	actor := testActor(t)
	now := time.Unix(1700002000, 0).UTC()
	store := &testStore{
		progression: player.Progression{PlayerID: actor.PlayerID, Level: 5, StateVersion: 1, UpdatedAt: now},
		temporal: map[string]economy.TemporalState{
			"spirit_energy": {PlayerID: actor.PlayerID, ResourceKey: "spirit_energy", StoredAmount: 10, PolicyVersion: testContentRevisionA, ContentRevision: testContentRevisionA, StateVersion: 1, UpdatedAt: now},
		},
	}
	svc := Service{Store: store, Content: revisionedContent{&testContent{}}, Privileges: BaselinePrivilegeProvider{}}
	op, err := bindContentRevision(operation.Context{ID: testUUID(150), StartedAt: now}, testContentRevisionA)
	if err != nil {
		t.Fatal(err)
	}
	got, err := svc.DebitTemporalTx(context.Background(), &testTx{}, actor.PlayerID, "spirit_energy", 6, op)
	if err != nil || got.StoredAmount != 4 || store.temporal["spirit_energy"].StoredAmount != 4 {
		t.Fatalf("debit=%+v err=%v", got, err)
	}
	if _, err := svc.DebitTemporalTx(context.Background(), &testTx{}, actor.PlayerID, "spirit_energy", 5, op); !errors.Is(err, economy.ErrInsufficientBalance) {
		t.Fatalf("short debit err=%v", err)
	}
	stale, _ := bindContentRevision(operation.Context{ID: testUUID(151), StartedAt: now}, testContentRevisionB)
	if _, err := svc.DebitTemporalTx(context.Background(), &testTx{}, actor.PlayerID, "spirit_energy", 1, stale); !errors.Is(err, ErrContentRevisionConflict) {
		t.Fatalf("stale revision err=%v", err)
	}
}

type stalePageDirectory struct {
	ids    []identity.PlayerID
	pages  int
	after  []identity.PlayerID
	limits []int
}

func (d *stalePageDirectory) StaleTemporalPlayersPageTx(_ context.Context, _ tx.Queryer, _ string, after identity.PlayerID, limit int) ([]identity.PlayerID, error) {
	d.pages++
	d.after = append(d.after, after)
	d.limits = append(d.limits, limit)
	var page []identity.PlayerID
	for _, id := range d.ids {
		if id <= after {
			continue
		}
		page = append(page, id)
		if len(page) == limit {
			break
		}
	}
	return page, nil
}

func TestRepinStaleTemporalPagesWalksKeysetUntilShortPage(t *testing.T) {
	ids := []identity.PlayerID{11, 12, 13, 14, 15}
	directory := &stalePageDirectory{ids: ids}
	beginner := &testBeginner{}
	timed := gen.TimedRunner{Runner: tx.Runner{DB: beginner}}
	var visited []identity.PlayerID
	err := repinStaleTemporalPages(context.Background(), timed, DefaultProfile(), directory, "rev-2", testOperation(17), 2, func(_ context.Context, pid identity.PlayerID) error {
		visited = append(visited, pid)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(visited, ids) {
		t.Fatalf("visited = %v, want %v", visited, ids)
	}
	if directory.pages != 3 || beginner.beginCount != 3 {
		t.Fatalf("pages = %d, transactions = %d, want 3/3", directory.pages, beginner.beginCount)
	}
	if !reflect.DeepEqual(directory.after, []identity.PlayerID{0, 12, 14}) {
		t.Fatalf("keyset cursors = %v", directory.after)
	}
	if !reflect.DeepEqual(directory.limits, []int{2, 2, 2}) {
		t.Fatalf("page limits = %v", directory.limits)
	}
}

func TestRepinStaleTemporalPagesStopsOnEmptyPage(t *testing.T) {
	directory := &stalePageDirectory{}
	beginner := &testBeginner{}
	timed := gen.TimedRunner{Runner: tx.Runner{DB: beginner}}
	calls := 0
	if err := repinStaleTemporalPages(context.Background(), timed, DefaultProfile(), directory, "rev-2", testOperation(18), 200, func(context.Context, identity.PlayerID) error {
		calls++
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if directory.pages != 1 || calls != 0 {
		t.Fatalf("pages = %d, repins = %d", directory.pages, calls)
	}
}

func TestRepinStaleTemporalPagesHonoursCancellation(t *testing.T) {
	directory := &stalePageDirectory{ids: []identity.PlayerID{11, 12, 13}}
	beginner := &testBeginner{}
	timed := gen.TimedRunner{Runner: tx.Runner{DB: beginner}}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var visited []identity.PlayerID
	err := repinStaleTemporalPages(ctx, timed, DefaultProfile(), directory, "rev-2", testOperation(19), 2, func(_ context.Context, pid identity.PlayerID) error {
		visited = append(visited, pid)
		cancel()
		return ctx.Err()
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if directory.pages != 1 || !reflect.DeepEqual(visited, []identity.PlayerID{11}) {
		t.Fatalf("pages = %d, visited = %v", directory.pages, visited)
	}
}
