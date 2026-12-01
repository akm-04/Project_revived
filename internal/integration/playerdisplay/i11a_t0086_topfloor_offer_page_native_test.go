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

// TestT0086TopFloorNearProbeOrderNative pins the nearest-ranks probe order the
// whole-band scan used: rank-1, rank-2, rank-3. The paged walk reads that probe
// ascending, so this fails if the walk stops honouring the probe order.
//
// At rank 120 the better bands are [118,119], [60,117] and [36,59], and the
// nearest-ranks probe is [119,118,117]. Blocking band [36,59] leaves two
// opponents from the bands, so the probe fills the last slot: the old scan takes
// rank 118, the ascending walk would take rank 117.
func TestT0086TopFloorNearProbeOrderNative(t *testing.T) {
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

	const rank = int64(120)
	swapLadderRank(t, p, server, a.PlayerID, rank)
	for blocked := int64(36); blocked <= 59; blocked++ {
		blocker := rankingActor(t, p, server, true)
		swapLadderRank(t, p, server, blocker.PlayerID, blocked)
	}

	// Start the [118,119] band at rank 119 so the scan takes it, and keep the
	// [60,117] band off rank 117 so the probe can reach it.
	refresh := int64(-1)
	for candidate := int64(0); candidate < 200; candidate++ {
		probes := catalog.OfferRanks(server, a.PlayerID, rank, day, candidate)
		if len(probes) == 4 && len(probes[0]) == 2 && probes[0][0] == 119 && probes[1][0] != 117 {
			refresh = candidate
			break
		}
	}
	if refresh < 0 {
		t.Fatal("no refresh starts the first band at rank 119 and the second off rank 117")
	}
	exec(t, p, `UPDATE top_floor_players SET refresh_count=$2 WHERE player_id=$1`, int64(a.PlayerID), refresh)
	player, found, err := store.ReadPlayerTx(ctx, p, a.PlayerID, false)
	if err != nil || !found {
		t.Fatal("player", err)
	}

	view, err := s.Load(ctx, a, op())
	if err != nil {
		t.Fatal(err)
	}
	expected := referenceOffers(t, store, p, catalog, player, rank)
	got := []d.Occupant{}
	for _, enemy := range view.Enemies {
		got = append(got, enemy.Occupant)
	}
	if !slices.Equal(got, expected) {
		t.Fatalf("paged offers %v, band scan %v", got, expected)
	}
	if len(view.Enemies) != 3 || view.Enemies[0].Rank != 119 || view.Enemies[2].Rank != 118 {
		t.Fatalf("near probe offered %+v, want ranks 119 and 118", view.Enemies)
	}
}

// legacyActor is rankingActor with a caller-chosen player id, for the ids
// allocated below the robot range before migration 00077 (players keep them).
func legacyActor(t *testing.T, p *pg.Pool, server identity.LogicalServerID, playerID identity.PlayerID) identity.ActorContext {
	t.Helper()
	a, s, g := uuid(), uuid(), uuid()
	tr, e := p.Begin(ctx, tx.Options{Isolation: tx.ReadCommitted})
	if e != nil {
		t.Fatal(e)
	}
	defer tr.Rollback(ctx)
	rows := []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO accounts(account_id,account_uid,status,created_at)VALUES($1,$2,'ACTIVE',clock_timestamp())`, []any{a.String(), a.String()}},
		{`INSERT INTO players(player_id,account_id,logical_server_id,created_at,bootstrap_profile_version)VALUES($1,$2,$3,clock_timestamp(),'i11a-t0086-legacy')`, []any{int64(playerID), a.String(), int64(server)}},
		{`INSERT INTO account_sessions(session_id,account_id,auth_profile,issued_at,last_activity_at)VALUES($1,$2,'i11a-t0086-legacy',clock_timestamp()-interval '1 hour',clock_timestamp()-interval '1 hour')`, []any{s.String(), a.String()}},
		{`INSERT INTO gameplay_contexts(context_id,session_id,account_id,logical_server_id,player_id,context_generation,created_at)VALUES($1,$2,$3,$4,$5,1,clock_timestamp())`, []any{g.String(), s.String(), a.String(), int64(server), int64(playerID)}},
		{`INSERT INTO player_profiles(player_id,display_name,avatar_id,avatar_frame_id,player_type,state_version,created_at,updated_at)VALUES($1,'Ranker',110001001,0,0,1,clock_timestamp(),clock_timestamp())`, []any{int64(playerID)}},
		{`INSERT INTO player_progression(player_id,level,exp,state_version,updated_at)VALUES($1,100,0,1,clock_timestamp())`, []any{int64(playerID)}},
		{`INSERT INTO player_economy_owners(player_id,state_version,created_at)VALUES($1,1,clock_timestamp())`, []any{int64(playerID)}},
		{`INSERT INTO player_currency_balances(player_id,resource_key,amount,state_version,updated_at)VALUES($1,'mana',100000000,1,clock_timestamp())`, []any{int64(playerID)}},
		{`INSERT INTO player_hero_roots(player_id,next_partner_id,sort_type,state_version,created_at,updated_at)VALUES($1,1,0,1,clock_timestamp(),clock_timestamp())`, []any{int64(playerID)}},
		{`INSERT INTO player_directory_profiles(player_id,name,lev,avatar_id,avatar_frame_id,vip,conquer_lev,state_version,created_at,updated_at)VALUES($1,'Ranker',100,110001001,0,0,0,1,clock_timestamp(),clock_timestamp())`, []any{int64(playerID)}},
	}
	for _, r := range rows {
		if _, e = tr.Exec(ctx, r.sql, r.args...); e != nil {
			t.Fatal(e)
		}
	}
	if e = tr.Commit(ctx); e != nil {
		t.Fatal(e)
	}
	aid, _ := identity.AccountIDFrom(a)
	sid, _ := identity.SessionIDFrom(s)
	cid, _ := identity.ContextIDFrom(g)
	return identity.ActorContext{AccountID: aid, AccountUID: identity.AccountUID(a.String()), SessionID: sid, ContextID: cid, LogicalServerID: server, PlayerID: playerID, ContextGeneration: 1, SessionLivenessVersion: 1, ContextLivenessVersion: 1}
}

// TestT0086TopFloorOfferTableIDCollisionNative proves LOAD still skips an
// occupant whose wire table_id collides with the challenger's. New characters
// are allocated above the robot range (migration 00077), so the test uses a
// legacy id whose table_id 10325 is also robot 10325 at rank 1.
func TestT0086TopFloorOfferTableIDCollisionNative(t *testing.T) {
	p := pool(t)
	defer p.Close()
	s := topFloorService(t, p)
	server := rankingServer(t, p)
	content := contentstore.Store{Queryer: p}
	revision, err := content.ActiveRevision(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	a := legacyActor(t, p, server, identity.PlayerID(int64(server)*d.RegionStride+10325))
	exec(t, p, `INSERT INTO player_function_eligibility(player_id,function_id,content_revision,source_fact_key,eligible_at)VALUES($1,4,$2,'function.lua:4:1|10',clock_timestamp()-interval '1 minute')`, int64(a.PlayerID), revision)
	if table := int64(a.PlayerID) % d.RegionStride; table != 10325 {
		t.Fatalf("challenger table_id %d, want 10325", table)
	}
	if _, err = s.Load(ctx, a, op()); err != nil {
		t.Fatal(err)
	}
	day := d.TicketDay(time.Now())
	exec(t, p, `UPDATE top_floor_players SET ticket_day=$2,offered_day=$2,refresh_count=0 WHERE player_id=$1`, int64(a.PlayerID), day)

	// Rank 3 has bands [2] and [1]; robot 10325 sits at rank 1 and shares the
	// challenger's table_id.
	swapLadderRank(t, p, server, a.PlayerID, 3)
	view, err := s.Load(ctx, a, op())
	if err != nil {
		t.Fatal(err)
	}
	if len(view.Enemies) != 1 || view.Enemies[0].Rank != 2 || view.Enemies[0].Occupant.TableID() != 10324 {
		t.Fatalf("colliding offers %+v, want only the rank-2 robot", view.Enemies)
	}
}
