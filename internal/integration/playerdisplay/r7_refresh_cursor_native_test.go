//go:build postgres

package playerdisplay_test

import (
	"context"
	"testing"
	"time"

	pg "gxb.local/backend/v2/internal/adapters/postgres"
	"gxb.local/backend/v2/internal/adapters/postgres/rankingstore"
	"gxb.local/backend/v2/internal/domain/identity"
	d "gxb.local/backend/v2/internal/domain/ranking"
	"gxb.local/backend/v2/internal/foundation/tx"
)

type r7SeenPlayers struct{ seen time.Time }

func (r r7SeenPlayers) LastSeenAtTx(_ context.Context, _ tx.Queryer, players []identity.PlayerID) (map[identity.PlayerID]time.Time, error) {
	out := make(map[identity.PlayerID]time.Time, len(players))
	for _, player := range players {
		out[player] = r.seen
	}
	return out, nil
}

func r7RefreshCursor(t *testing.T, p *pg.Pool, server identity.LogicalServerID) int64 {
	t.Helper()
	var cursor int64
	if e := p.Raw().QueryRow(ctx, `SELECT COALESCE((SELECT player_id FROM ranking_refresh_cursors WHERE logical_server_id=$1),0)`, int32(server)).Scan(&cursor); e != nil {
		t.Fatal(e)
	}
	return cursor
}

func r7AssertRefreshedAt(t *testing.T, p *pg.Pool, server identity.LogicalServerID, first, last int64, at time.Time) {
	t.Helper()
	for local := first; local <= last; local++ {
		player := identity.PlayerID(int64(server)*100000 + local)
		row, ok, e := (rankingstore.Store{}).ReadScoreRowTx(ctx, p, d.GirlsPolicy, player)
		if e != nil || !ok || !row.UpdatedAt.Equal(at) {
			t.Fatalf("player %d row=%+v present=%v err=%v, want refreshed at %s", local, row, ok, e, at)
		}
	}
}

func r7AssertNotRefreshed(t *testing.T, p *pg.Pool, server identity.LogicalServerID, first, last int64) {
	t.Helper()
	for local := first; local <= last; local++ {
		player := identity.PlayerID(int64(server)*100000 + local)
		if _, ok, e := (rankingstore.Store{}).ReadScoreRowTx(ctx, p, d.GirlsPolicy, player); e != nil || ok {
			t.Fatalf("player %d refreshed early: present=%v err=%v", local, ok, e)
		}
	}
}

// T0057 D-10: seven players, two per batch, two batches per run. Run 1 persists
// cursor 4, run 2 resumes at 4 and wraps to 0, run 3 starts from 0 again.
func TestR7RefreshCursorResumesAndWrapsAcrossRuns(t *testing.T) {
	p := pool(t)
	_ = installed(t, p)
	server := rankingServer(t, p)
	r7BulkPlayers(t, p, server, 7)
	service := r7JobService(p)
	service.RefreshBatchSize = 2
	service.MaxRefreshBatches = 2

	first := time.Now().UTC().Add(time.Minute).Truncate(time.Microsecond)
	service.Timed.Binder.Time = r7FixedTime{at: first}
	service.Presence = r7SeenPlayers{seen: first}
	if e := service.RefreshActiveScoresServer(ctx, op(), server); e != nil {
		t.Fatal(e)
	}
	base := int64(server) * 100000
	if got := r7RefreshCursor(t, p, server); got != base+4 {
		t.Fatalf("run 1 cursor=%d want %d", got, base+4)
	}
	r7AssertRefreshedAt(t, p, server, 1, 4, first)
	r7AssertNotRefreshed(t, p, server, 5, 7)

	second := first.Add(time.Minute)
	service.Timed.Binder.Time = r7FixedTime{at: second}
	service.Presence = r7SeenPlayers{seen: second}
	if e := service.RefreshActiveScoresServer(ctx, op(), server); e != nil {
		t.Fatal(e)
	}
	if got := r7RefreshCursor(t, p, server); got != 0 {
		t.Fatalf("run 2 cursor=%d want wrap to 0", got)
	}
	r7AssertRefreshedAt(t, p, server, 5, 7, second)

	third := second.Add(time.Minute)
	service.Timed.Binder.Time = r7FixedTime{at: third}
	service.Presence = r7SeenPlayers{seen: third}
	if e := service.RefreshActiveScoresServer(ctx, op(), server); e != nil {
		t.Fatal(e)
	}
	if got := r7RefreshCursor(t, p, server); got != base+4 {
		t.Fatalf("run 3 cursor=%d want %d after restarting at 0", got, base+4)
	}
	r7AssertRefreshedAt(t, p, server, 1, 4, third)
}
