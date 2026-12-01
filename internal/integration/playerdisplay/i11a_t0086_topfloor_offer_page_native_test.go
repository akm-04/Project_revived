//go:build postgres

package playerdisplay_test

import (
	"slices"
	"testing"
	"time"

	pg "gxb.local/backend/v2/internal/adapters/postgres"
	"gxb.local/backend/v2/internal/adapters/postgres/contentstore"
	"gxb.local/backend/v2/internal/adapters/postgres/topfloorstore"
	"gxb.local/backend/v2/internal/domain/identity"
	d "gxb.local/backend/v2/internal/domain/topfloor"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// referenceOffers is the band scan LOAD used before T0086: it reads each whole
// band and takes the first eligible occupant of the probe order. LOAD now reads
// one page per band, so this copy is the equality oracle for the same input.
func referenceOffers(t *testing.T, store topfloorstore.Store, q tx.Queryer, catalog d.Catalog, p d.Player, rank int64) []d.Occupant {
	t.Helper()
	chosen := []d.Occupant{}
	tables := map[int64]bool{int64(p.PlayerID) % d.RegionStride: true}
	probes := catalog.OfferRanks(p.Server, p.PlayerID, rank, p.TicketDay, p.RefreshCount)
	for i, probe := range probes {
		if len(chosen) == 3 || len(probe) == 0 {
			break
		}
		near := i == len(probes)-1
		ranked, err := store.RangeTx(ctx, q, p.Server, slices.Min(probe), slices.Max(probe))
		if err != nil {
			t.Fatal(err)
		}
		byRank := map[int64]d.Occupant{}
		players := []identity.PlayerID{}
		for _, r := range ranked {
			byRank[r.Rank] = r.Occupant
			if !r.Occupant.IsRobot() {
				players = append(players, r.Occupant.Player)
			}
		}
		defended, err := store.DefendedTx(ctx, q, players)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range probe {
			o, ok := byRank[r]
			if len(chosen) == 3 || !ok || o.Player == p.PlayerID || !(o.IsRobot() || defended[o.Player]) || tables[o.TableID()] {
				continue
			}
			chosen = append(chosen, o)
			tables[o.TableID()] = true
			if !near {
				break
			}
		}
	}
	return chosen
}

func swapLadderRank(t *testing.T, p *pg.Pool, server identity.LogicalServerID, pid identity.PlayerID, rank int64) {
	t.Helper()
	exec(t, p, `UPDATE top_floor_ranks SET robot_team=CASE WHEN rank=$3 THEN NULL ELSE (SELECT robot_team FROM top_floor_ranks WHERE logical_server_id=$1 AND rank=$3) END, player_id=CASE WHEN rank=$3 THEN $2 ELSE NULL END WHERE logical_server_id=$1 AND (rank=$3 OR player_id=$2)`, int64(server), int64(pid), rank)
}

// TestT0086TopFloorOfferPageMatchesBandScanNative proves the paged offer read
// chooses the same opponents as the whole-band scan it replaced, including the
// page boundary, a defended player, an undefended player and the small-rank
// bands that only have the nearest-ranks probe.
func TestT0086TopFloorOfferPageMatchesBandScanNative(t *testing.T) {
	p := pool(t)
	defer p.Close()
	s := topFloorService(t, p)
	store := topfloorstore.Store{}
	server := rankingServer(t, p)
	content := contentstore.Store{Queryer: p}
	revision, err := content.ActiveRevision(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	catalog, err := content.TopFloorCatalogTx(ctx, p, revision)
	if err != nil {
		t.Fatal(err)
	}
	a, _, refA := topFloorPlayer(t, p, server)
	if _, err = s.Load(ctx, a, op()); err != nil {
		t.Fatal(err)
	}
	if err = s.SaveDefense(ctx, a, []int64{refA.PartnerID}, 0, op()); err != nil {
		t.Fatal(err)
	}
	day := d.TicketDay(time.Now())
	exec(t, p, `UPDATE top_floor_players SET ticket_day=$2,offered_day=$2,refresh_count=0 WHERE player_id=$1`, int64(a.PlayerID), day)

	// The first band of the bottom rank spans thousands of ranks; block the
	// probe order's first 65 ranks with undefended players so the walk must read
	// a second page, then place a defended player on the next rank.
	player, found, err := store.ReadPlayerTx(ctx, p, a.PlayerID, false)
	if err != nil || !found {
		t.Fatal("player", err)
	}
	rank, ok, err := store.RankOfTx(ctx, p, server, d.Occupant{Player: a.PlayerID})
	if err != nil || !ok {
		t.Fatal("rank", err)
	}
	probes := catalog.OfferRanks(server, a.PlayerID, rank, player.TicketDay, player.RefreshCount)
	if len(probes) == 0 || len(probes[0]) < 70 {
		t.Fatalf("first band has %d ranks", len(probes[0]))
	}
	for _, blocked := range probes[0][0:65] {
		blocker := rankingActor(t, p, server, true)
		swapLadderRank(t, p, server, blocker.PlayerID, blocked)
	}
	defender, _, refDefender := topFloorPlayer(t, p, server)
	if _, err = s.Load(ctx, defender, op()); err != nil {
		t.Fatal(err)
	}
	if err = s.SaveDefense(ctx, defender, []int64{refDefender.PartnerID}, 0, op()); err != nil {
		t.Fatal(err)
	}
	swapLadderRank(t, p, server, defender.PlayerID, probes[0][65])
	undefended, _, _ := topFloorPlayer(t, p, server)
	if _, err = s.Load(ctx, undefended, op()); err != nil {
		t.Fatal(err)
	}
	swapLadderRank(t, p, server, undefended.PlayerID, probes[0][66])

	view, err := s.Load(ctx, a, op())
	if err != nil {
		t.Fatal(err)
	}
	if len(view.Enemies) != 3 || view.Enemies[0].Occupant.Player != defender.PlayerID || view.Enemies[0].Rank != probes[0][65] {
		t.Fatalf("paged band offered %+v, want the defended player at rank %d", view.Enemies, probes[0][65])
	}
	expected := referenceOffers(t, store, p, catalog, player, rank)
	got := []d.Occupant{}
	for _, enemy := range view.Enemies {
		got = append(got, enemy.Occupant)
	}
	if !slices.Equal(got, expected) {
		t.Fatalf("paged offers %v, band scan %v", got, expected)
	}

	// Every rank shape: the widest band, a mid ladder rank and the ranks whose
	// only fallback is the nearest-ranks probe.
	for _, scenario := range []struct {
		rank    int64
		refresh int64
	}{{10326, 0}, {10326, 3}, {5000, 0}, {5000, 2}, {7, 0}, {2, 0}, {1, 0}} {
		exec(t, p, `UPDATE top_floor_players SET ticket_day=$2,offered_day=$2,refresh_count=$3 WHERE player_id=$1`, int64(a.PlayerID), day, scenario.refresh)
		swapLadderRank(t, p, server, a.PlayerID, scenario.rank)
		player, found, err = store.ReadPlayerTx(ctx, p, a.PlayerID, false)
		if err != nil || !found {
			t.Fatal("player", err)
		}
		rank, ok, err = store.RankOfTx(ctx, p, server, d.Occupant{Player: a.PlayerID})
		if err != nil || !ok || rank != scenario.rank {
			t.Fatal("rank", scenario.rank, rank, err)
		}
		expected = referenceOffers(t, store, p, catalog, player, rank)
		view, err = s.Load(ctx, a, op())
		if err != nil {
			t.Fatal("load", scenario, err)
		}
		got = []d.Occupant{}
		for _, enemy := range view.Enemies {
			got = append(got, enemy.Occupant)
		}
		if !slices.Equal(got, expected) {
			t.Fatalf("rank %d refresh %d: paged offers %v, band scan %v", scenario.rank, scenario.refresh, got, expected)
		}
		if len(got) != 3 && scenario.rank > 4 {
			t.Fatalf("rank %d offered %d opponents", scenario.rank, len(got))
		}
	}
}
