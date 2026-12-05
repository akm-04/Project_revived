//go:build postgres

package eventstore_test

import (
	"context"
	"testing"
	"time"

	pg "gxb.local/backend/v2/internal/adapters/postgres"
	"gxb.local/backend/v2/internal/adapters/postgres/eventstore"
	"gxb.local/backend/v2/internal/adapters/postgres/i4store"
	appevents "gxb.local/backend/v2/internal/application/events"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/domain/objective"
	"gxb.local/backend/v2/internal/foundation/clock"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/policy"
	"gxb.local/backend/v2/internal/foundation/tx"
)

func TestFactBridgeObserverWritesAndReads(t *testing.T) {
	pool := e1Pool(t)
	ctx := context.Background()
	bus := e1Bus(t, pool)
	const activityID = 1291
	const playerID = 192003
	sixFoundationReset(t, pool, activityID, playerID)
	e1Deploy(t, bus, activityID, 1, 2)
	e1Schedule(t, bus, activityID, time.Now().UTC().Add(-time.Hour).Format(time.RFC3339), "7d")
	sixFoundationSeedPlayer(t, pool, 1, playerID)
	t.Cleanup(func() { sixFoundationReset(t, pool, activityID, playerID) })

	store := eventstore.Store{}
	observer := appevents.FactObserver{Servers: i4store.PlayerDirectoryReader{}, Store: store}
	facts := []objective.Fact{
		{PlayerID: identity.PlayerID(playerID), SourceDomain: "battle", SourceBusinessKey: "fb2-1", Kind: "PVP_FIGHT", Delta: 1, Value: 1},
		{PlayerID: identity.PlayerID(playerID), SourceDomain: "battle", SourceBusinessKey: "fb2-2", Kind: "PVP_FIGHT", Delta: 1, Value: 1},
	}
	at := time.Now().UTC().Truncate(time.Microsecond)

	before := at.Add(-3 * time.Hour)
	beforeOp, err := (operation.Factory{Clock: clock.Fixed{T: before}}).New(policy.Set{})
	if err != nil {
		t.Fatal(err)
	}
	if err := observeFacts(ctx, t, pool, observer, beforeOp, facts); err != nil {
		t.Fatal(err)
	}
	if count, err := store.CountFactsTx(ctx, pool, identity.PlayerID(playerID), "PVP_FIGHT", at.Add(-time.Hour), at.Add(time.Hour)); err != nil || count != 0 {
		t.Fatalf("facts before the occurrence started = %d, %v; want 0", count, err)
	}

	op, err := (operation.Factory{Clock: clock.Fixed{T: at}}).New(policy.Set{})
	if err != nil {
		t.Fatal(err)
	}
	if err := observeFacts(ctx, t, pool, observer, op, facts); err != nil {
		t.Fatal(err)
	}
	windowStart, windowEnd := at.Add(-time.Minute), at.Add(time.Minute)
	sum, err := store.SumFactDeltaTx(ctx, pool, identity.PlayerID(playerID), "PVP_FIGHT", windowStart, windowEnd)
	if err != nil || sum != 2 {
		t.Fatalf("sum = %d, %v; want 2", sum, err)
	}
	maximum, err := store.MaxFactValueTx(ctx, pool, identity.PlayerID(playerID), "PVP_FIGHT", windowStart, windowEnd)
	if err != nil || maximum != 1 {
		t.Fatalf("max = %d, %v; want 1", maximum, err)
	}
	if count, err := store.CountFactsTx(ctx, pool, identity.PlayerID(playerID), "PVP_FIGHT", at, at); err != nil || count != 0 {
		t.Fatalf("empty window count = %d, %v; want 0", count, err)
	}

	if err := observeFacts(ctx, t, pool, observer, op, facts); err != nil {
		t.Fatal(err)
	}
	if count, err := store.CountFactsTx(ctx, pool, identity.PlayerID(playerID), "PVP_FIGHT", windowStart, windowEnd); err != nil || count != 2 {
		t.Fatalf("count after replay = %d, %v; want 2", count, err)
	}

	removed, err := purgeFacts(ctx, t, pool, at.Add(time.Second))
	if err != nil || removed != 2 {
		t.Fatalf("purged %d rows, %v; want 2", removed, err)
	}
}

func observeFacts(ctx context.Context, t *testing.T, pool *pg.Pool, observer appevents.FactObserver, op operation.Context, facts []objective.Fact) error {
	t.Helper()
	transaction, err := pool.Begin(ctx, tx.Options{Isolation: tx.ReadCommitted})
	if err != nil {
		t.Fatal(err)
	}
	if err := observer.ObserveTx(ctx, transaction, op, facts...); err != nil {
		_ = transaction.Rollback(ctx)
		return err
	}
	return transaction.Commit(ctx)
}

func purgeFacts(ctx context.Context, t *testing.T, pool *pg.Pool, cutoff time.Time) (int64, error) {
	t.Helper()
	transaction, err := pool.Begin(ctx, tx.Options{Isolation: tx.ReadCommitted})
	if err != nil {
		t.Fatal(err)
	}
	removed, err := (eventstore.Store{}).PurgeEventPlayerFactsBeforeTx(ctx, transaction, cutoff, 500)
	if err != nil {
		_ = transaction.Rollback(ctx)
		return 0, err
	}
	return removed, transaction.Commit(ctx)
}
