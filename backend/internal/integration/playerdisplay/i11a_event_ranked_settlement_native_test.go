//go:build postgres

package playerdisplay_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	pg "gxb.local/backend/v2/internal/adapters/postgres"
	"gxb.local/backend/v2/internal/adapters/postgres/eventstore"
	"gxb.local/backend/v2/internal/adapters/postgres/i5store"
	"gxb.local/backend/v2/internal/adapters/postgres/rankingstore"
	appevents "gxb.local/backend/v2/internal/application/events"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	domainevents "gxb.local/backend/v2/internal/domain/events"
	"gxb.local/backend/v2/internal/domain/grant"
	"gxb.local/backend/v2/internal/domain/identity"
	d "gxb.local/backend/v2/internal/domain/ranking"
	"gxb.local/backend/v2/internal/foundation/clock"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/policy"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// rankedSettlementChild is the mock MINIGAME child T0060 settles through: its
// own settlement plus the RankedSettler arm that reads the real board through
// the bridge and mails one EVENT_RANK reward per ranked player.
type rankedSettlementChild struct {
	source  appevents.RankSource
	mail    appi5.SettlementMail
	policy  string
	settled int
	ranked  int
}

func (child *rankedSettlementChild) SettleMinigameTx(context.Context, tx.Tx, domainevents.Occurrence, time.Time) error {
	child.settled++
	return nil
}

func (child *rankedSettlementChild) PurgeMinigameTx(context.Context, tx.Tx, time.Time, int) (int64, error) {
	return 0, nil
}

func (child *rankedSettlementChild) RankedPageTx(ctx context.Context, query tx.Queryer, occurrence domainevents.Occurrence, afterRank, limit int64) ([]appevents.RankEntry, error) {
	return child.source.RankPageTx(ctx, query, child.policy, identity.LogicalServerID(occurrence.LogicalServerID), afterRank, limit)
}

func (child *rankedSettlementChild) SettleRankedRecipientTx(ctx context.Context, transaction tx.Tx, occurrence domainevents.Occurrence, entry appevents.RankEntry, at time.Time) error {
	child.ranked++
	lines := []grant.Line{{Kind: grant.StackItem, ItemID: 50001003, Amount: 1}}
	request := appi5.SettlementMailRequest{
		Recipient: entry.PlayerID, SourceKind: appevents.RankedSettlementMailSourceKind,
		SourceKey: appevents.RankedSettlementMailKey(occurrence.ID, entry.PlayerID),
		Title:     "Ranked event reward", Sender: "Event", Body: "Your ranked event reward is attached.",
		PolicyVersion: appevents.SettlementPolicyVersion, Lines: lines, At: at.UTC(),
	}
	_, _, err := child.mail.DeliverTx(ctx, transaction, request)
	return err
}

func rankBridgeServer(t *testing.T, p *pg.Pool, server identity.LogicalServerID) {
	t.Helper()
	exec(t, p, `INSERT INTO logical_servers(logical_server_id,name,first_opened_at,directory_visible,existing_login_allowed,new_character_allowed,next_player_id,max_player_id,state_version,created_at)
	VALUES($1,'T0060 ranked settlement native',clock_timestamp(),true,true,true,$2,$3,1,clock_timestamp())ON CONFLICT DO NOTHING`, int64(server), int64(server)*100000+25001, (int64(server)+1)*100000-1)
}

func rankBridgeScore(t *testing.T, p *pg.Pool, server identity.LogicalServerID, player identity.PlayerID, score int64) {
	t.Helper()
	at := time.Now().UTC().Truncate(time.Second)
	revision := strings.Repeat("a", 64)
	row := d.ScoreRow{
		Policy: d.GirlsBoard.Policy, Server: server, Player: player, Score: score,
		ScoreSince: at.Add(-time.Hour), Revision: revision,
		Metric: d.BoardMetric{Player: player, Owner: d.GirlsBoard.SourceOwner, Policy: d.GirlsBoard.SourcePolicy,
			Semantics: d.GirlsBoard.SourceSemantics, Revision: revision, PopulationDigest: strings.Repeat("b", 64),
			FieldID: d.GirlsBoard.FieldID, Value: score, SourceVersion: 1, PopulationVersion: 1, ObservedAt: at},
		UpdatedAt: at,
	}
	transaction, err := p.Begin(ctx, tx.Options{Isolation: tx.ReadCommitted})
	if err != nil {
		t.Fatal(err)
	}
	defer transaction.Rollback(ctx)
	if err := (rankingstore.Store{}).UpsertScoreRowTx(ctx, transaction, row); err != nil {
		t.Fatal(err)
	}
	if err := transaction.Commit(ctx); err != nil {
		t.Fatal(err)
	}
}

func rankBridgeOccurrence(t *testing.T, p *pg.Pool) int64 {
	t.Helper()
	var revision int64
	if err := p.Raw().QueryRow(ctx, `SELECT revision FROM event_definitions WHERE activity_id=1083 ORDER BY revision DESC LIMIT 1`).Scan(&revision); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	var id int64
	if err := p.Raw().QueryRow(ctx, `INSERT INTO event_occurrences(logical_server_id,activity_id,definition_revision,starts_at,ends_at,claim_until,source,revision,created_at)
	VALUES(1,1083,$1,$2,$3,$4,'OPERATOR',1,$5) RETURNING id`, revision, now.Add(-5*time.Hour), now.Add(-2*time.Hour), now.Add(-time.Hour), now.Add(-6*time.Hour)).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func rankBridgeMailCount(t *testing.T, p *pg.Pool, key string) int64 {
	t.Helper()
	var count int64
	if err := p.Raw().QueryRow(ctx, `SELECT count(*) FROM mail_records WHERE source_kind=$1 AND source_key=$2`, appevents.RankedSettlementMailSourceKind, key).Scan(&count); err != nil {
		t.Fatal(err)
	}
	return count
}

func TestEventRankedSettlementBridgeNative(t *testing.T) {
	p := pool(t)
	installed(t, p)
	deployEventsDefinition(t, p, 1083)
	for _, server := range []identity.LogicalServerID{1, 2} {
		rankBridgeServer(t, p, server)
	}
	occurrenceID := rankBridgeOccurrence(t, p)

	first := bornActorOn(t, p, 1)
	second := bornActorOn(t, p, 1)
	third := bornActorOn(t, p, 1)
	otherHigh := bornActorOn(t, p, 2)
	otherLow := bornActorOn(t, p, 2)
	for _, seed := range []struct {
		server identity.LogicalServerID
		player identity.PlayerID
		score  int64
	}{
		{1, first.PlayerID, 100}, {1, second.PlayerID, 300}, {1, third.PlayerID, 200},
		{2, otherHigh.PlayerID, 900}, {2, otherLow.PlayerID, 800},
	} {
		rankBridgeScore(t, p, seed.server, seed.player, seed.score)
	}

	bridge := eventstore.RankingBridge{Store: rankingstore.Store{}}
	top, err := bridge.TopRanksTx(ctx, p, d.GirlsBoard.Policy, 1, 100)
	if err != nil {
		t.Fatal(err)
	}
	wantTop := []appevents.RankEntry{
		{PlayerID: second.PlayerID, Rank: 1, Score: 300},
		{PlayerID: third.PlayerID, Rank: 2, Score: 200},
		{PlayerID: first.PlayerID, Rank: 3, Score: 100},
	}
	if len(top) != len(wantTop) {
		t.Fatalf("server 1 top ranks = %+v", top)
	}
	for index := range wantTop {
		if top[index] != wantTop[index] {
			t.Fatalf("server 1 rank %d = %+v, want %+v", index, top[index], wantTop[index])
		}
	}
	otherTop, err := bridge.TopRanksTx(ctx, p, d.GirlsBoard.Policy, 2, 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(otherTop) != 2 || otherTop[0].PlayerID != otherHigh.PlayerID || otherTop[0].Score != 900 || otherTop[1].PlayerID != otherLow.PlayerID {
		t.Fatalf("server 2 top ranks = %+v", otherTop)
	}
	mine, found, err := bridge.MyRankTx(ctx, p, d.GirlsBoard.Policy, 1, third.PlayerID)
	if err != nil || !found || mine != (appevents.RankEntry{PlayerID: third.PlayerID, Rank: 2, Score: 200}) {
		t.Fatalf("my rank = %+v found=%v err=%v", mine, found, err)
	}
	if _, found, err := bridge.MyRankTx(ctx, p, d.GirlsBoard.Policy, 2, first.PlayerID); !errors.Is(err, appevents.ErrRankUnavailable) || found {
		t.Fatalf("server 2 must refuse a server 1 player: found=%v err=%v", found, err)
	}

	store := eventstore.Store{}
	occurrence, err := store.OccurrenceTx(ctx, p, occurrenceID)
	if err != nil || occurrence == nil || occurrence.ClaimUntil == nil {
		t.Fatalf("occurrence %d: %v %#v", occurrenceID, err, occurrence)
	}
	child := &rankedSettlementChild{source: bridge, mail: appi5.SettlementMail{Store: i5store.Store{Queryer: p}}, policy: d.GirlsBoard.Policy}
	modules, err := appevents.NewModules(append(appevents.CoreModules(),
		appevents.Module{ActivityID: 1083, Archetype: domainevents.ArchetypeMinigame, Minigame: child})...)
	if err != nil {
		t.Fatal(err)
	}
	jobs := appevents.Jobs{Runner: tx.Runner{DB: p}, Store: store, Modules: modules}

	at := occurrence.ClaimUntil.Add(time.Minute)
	settle := func(when time.Time) {
		t.Helper()
		current, err := store.OccurrenceTx(ctx, p, occurrenceID)
		if err != nil || current == nil {
			t.Fatalf("read the occurrence: %v", err)
		}
		op, err := (operation.Factory{Clock: clock.Fixed{T: when}}).New(policy.Set{})
		if err != nil {
			t.Fatal(err)
		}
		if err := jobs.SettleOccurrence(ctx, op, *current, when); err != nil {
			t.Fatalf("settle: %v", err)
		}
	}
	settle(at)
	if child.settled != 1 || child.ranked != 3 {
		t.Fatalf("child settlement calls settled=%d ranked=%d", child.settled, child.ranked)
	}
	keys := []string{
		appevents.RankedSettlementMailKey(occurrenceID, second.PlayerID),
		appevents.RankedSettlementMailKey(occurrenceID, third.PlayerID),
		appevents.RankedSettlementMailKey(occurrenceID, first.PlayerID),
	}
	for _, key := range keys {
		if count := rankBridgeMailCount(t, p, key); count != 1 {
			t.Fatalf("rank mail %q count %d", key, count)
		}
	}
	for _, player := range []identity.ActorContext{otherHigh, otherLow} {
		if count := rankBridgeMailCount(t, p, appevents.RankedSettlementMailKey(occurrenceID, player.PlayerID)); count != 0 {
			t.Fatalf("server 2 player %d received %d rank mails", player.PlayerID, count)
		}
	}

	exec(t, p, `UPDATE event_occurrences SET settled_at=NULL WHERE id=$1`, occurrenceID)
	settle(at.Add(time.Minute))
	if child.ranked != 6 {
		t.Fatalf("rerun ranked settlements = %d", child.ranked)
	}
	for _, key := range keys {
		if count := rankBridgeMailCount(t, p, key); count != 1 {
			t.Fatalf("a rerun mailed rank %q again: %d", key, count)
		}
	}
}
