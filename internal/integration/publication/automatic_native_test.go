//go:build postgres

package publication_test

import (
	"context"
	"os"
	"testing"
	"time"

	"gxb.local/backend/v2/internal/adapters/postgres"
	"gxb.local/backend/v2/internal/adapters/postgres/publicationstore"
	"gxb.local/backend/v2/internal/domain/identity"
	pub "gxb.local/backend/v2/internal/domain/publication"
	"gxb.local/backend/v2/internal/foundation/tx"
)

func installPublicationSet(t *testing.T, runner tx.Runner, set pub.Set) {
	t.Helper()
	canonical, digest, err := set.Canonical()
	if err != nil {
		t.Fatal(err)
	}
	_, err = runner.Run(context.Background(), op(t), publicationOperatorProfile(), tx.Options{Isolation: tx.Serializable}, tx.RetryPolicy{MaxAttempts: 1}, nil, func(ctx context.Context, scope tx.Scope) error {
		return publicationstore.Store{}.InstallTx(ctx, scope.Tx, canonical, digest)
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestPublicationAutomaticSelectionsAndHiddenActivitiesNative(t *testing.T) {
	dsn := os.Getenv("GXB_I7A9_DSN")
	if dsn == "" {
		t.Skip("GXB_I7A9_DSN required (ops/testing/fresh_db.sh)")
	}
	c := context.Background()
	pool, err := postgres.Open(c, dsn, postgres.PoolSettings{MaxConns: 4, MaxConnLifetime: time.Hour, MaxConnIdleTime: time.Minute, HealthCheckPeriod: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	runner := tx.Runner{DB: pool}
	store := publicationstore.Store{}
	at := time.Now().UTC().Truncate(time.Microsecond)
	server := identity.LogicalServerID(int32(time.Now().UnixNano()%1_000_000) + 1000)
	expiredServer := identity.LogicalServerID(int32(server) + 1)
	boardItem := pub.Item{Board: &pub.BoardItem{ID: 7_700_001, Title: "Merged", StartDate: "2026-12-07"}}
	manual := pub.Set{ID: uid(), Family: pub.Board, ServerID: int32(server), StartsAt: at, Items: []pub.Item{boardItem}, Source: pub.SourceManual}
	installPublicationSet(t, runner, manual)
	automaticItem := boardItem
	automaticItem.Source = pub.SourceAutomatic
	automaticItem.ActivityID = boardItem.Board.ID
	automatic := pub.Set{ID: uid(), Family: pub.Board, ServerID: int32(server), StartsAt: at.Add(time.Second), Items: []pub.Item{automaticItem}, Source: pub.SourceAutomatic}
	installPublicationSet(t, runner, automatic)

	selected, visible, err := store.SelectTx(c, pool, pub.Board, server, at.Add(2*time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if !visible || selected.Source != pub.SourceAutomatic || selected.ID != automatic.ID {
		t.Fatalf("selected = %+v visible=%v", selected, visible)
	}
	manualRead, found, err := store.ManualSetTx(c, pool, pub.Board, server, at.Add(2*time.Second))
	if err != nil || !found || manualRead.ID != manual.ID {
		t.Fatalf("manual = %+v found=%v err=%v", manualRead, found, err)
	}
	automaticRead, found, err := store.AutomaticSetTx(c, pool, pub.Board, server, at.Add(2*time.Second))
	if err != nil || !found || automaticRead.ID != automatic.ID {
		t.Fatalf("automatic = %+v found=%v err=%v", automaticRead, found, err)
	}

	_, err = runner.Run(c, op(t), publicationOperatorProfile(), tx.Options{Isolation: tx.Serializable}, tx.RetryPolicy{MaxAttempts: 1}, nil, func(ctx context.Context, scope tx.Scope) error {
		if err := store.HideActivityTx(ctx, scope.Tx, server, 7_700_001, at); err != nil {
			return err
		}
		hidden, err := store.HiddenActivitiesTx(ctx, scope.Tx, server)
		if err != nil {
			return err
		}
		if len(hidden) != 1 || hidden[0] != 7_700_001 {
			t.Fatalf("hidden = %v", hidden)
		}
		return store.ShowActivityTx(ctx, scope.Tx, server, 7_700_001)
	})
	if err != nil {
		t.Fatal(err)
	}
	hidden, err := store.HiddenActivitiesTx(c, pool, server)
	if err != nil || len(hidden) != 0 {
		t.Fatalf("hidden after show = %v err=%v", hidden, err)
	}

	ended := at.Add(-time.Second)
	expired := pub.Set{ID: uid(), Family: pub.Board, ServerID: int32(expiredServer), StartsAt: at.Add(-time.Hour), EndsAt: &ended, Items: []pub.Item{boardItem}, Source: pub.SourceManual}
	installPublicationSet(t, runner, expired)
	if _, found, err := store.ManualSetTx(c, pool, pub.Board, expiredServer, at); err != nil || found {
		t.Fatalf("an ended manual revision must not merge, found=%v err=%v", found, err)
	}
}
