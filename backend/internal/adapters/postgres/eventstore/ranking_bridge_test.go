package eventstore_test

import (
	"context"
	"errors"
	"testing"

	"gxb.local/backend/v2/internal/adapters/postgres/eventstore"
	appevents "gxb.local/backend/v2/internal/application/events"
	"gxb.local/backend/v2/internal/application/ranking"
	"gxb.local/backend/v2/internal/domain/identity"
	d "gxb.local/backend/v2/internal/domain/ranking"
	"gxb.local/backend/v2/internal/foundation/tx"
)

type rankQueryer struct{}

func (rankQueryer) QueryRow(context.Context, string, ...any) tx.Row { return rankNoRow{} }

type rankNoRow struct{}

func (rankNoRow) Scan(...any) error { return errors.New("unexpected scan") }

type rankStore struct {
	ranking.Store
	top      []d.ScoreRow
	topLimit int64
	row      d.ScoreRow
	found    bool
	ahead    int64
}

func (store *rankStore) TopScoreRowsTx(_ context.Context, _ tx.Queryer, _ string, _ identity.LogicalServerID, limit int64) ([]d.ScoreRow, error) {
	store.topLimit = limit
	return store.top, nil
}

func (store *rankStore) ReadScoreRowTx(context.Context, tx.Queryer, string, identity.PlayerID) (d.ScoreRow, bool, error) {
	return store.row, store.found, nil
}

func (store *rankStore) ScoreRankTx(context.Context, tx.Queryer, string, identity.LogicalServerID, d.ScoreRow) (int64, error) {
	return store.ahead, nil
}

func rankRow(server identity.LogicalServerID, player identity.PlayerID, score int64) d.ScoreRow {
	return d.ScoreRow{Policy: d.GirlsBoard.Policy, Server: server, Player: player, Score: score}
}

func TestRankingBridgeTopRanks(t *testing.T) {
	store := &rankStore{top: []d.ScoreRow{rankRow(1, 11, 300), rankRow(1, 22, 200), rankRow(1, 33, 100)}}
	bridge := eventstore.RankingBridge{Store: store}
	entries, err := bridge.TopRanksTx(context.Background(), rankQueryer{}, d.GirlsBoard.Policy, 1, 3)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 3 {
		t.Fatalf("entries = %+v", entries)
	}
	for index, want := range []appevents.RankEntry{{PlayerID: 11, Rank: 1, Score: 300}, {PlayerID: 22, Rank: 2, Score: 200}, {PlayerID: 33, Rank: 3, Score: 100}} {
		if entries[index] != want {
			t.Fatalf("entry %d = %+v, want %+v", index, entries[index], want)
		}
	}
}

func TestRankingBridgeTopRanksEmptyIsNonNil(t *testing.T) {
	bridge := eventstore.RankingBridge{Store: &rankStore{}}
	entries, err := bridge.TopRanksTx(context.Background(), rankQueryer{}, d.GirlsBoard.Policy, 1, 10)
	if err != nil {
		t.Fatal(err)
	}
	if entries == nil || len(entries) != 0 {
		t.Fatalf("empty top ranks = %#v, want a non-nil empty slice", entries)
	}
}

func TestRankingBridgeTopRanksCapsLimit(t *testing.T) {
	store := &rankStore{}
	bridge := eventstore.RankingBridge{Store: store}
	if _, err := bridge.TopRanksTx(context.Background(), rankQueryer{}, d.GirlsBoard.Policy, 1, 1000); err != nil {
		t.Fatal(err)
	}
	if store.topLimit != eventstore.MaxRankedSettlementLimit {
		t.Fatalf("query limit = %d, want cap %d", store.topLimit, eventstore.MaxRankedSettlementLimit)
	}
}

func TestRankingBridgeRankPage(t *testing.T) {
	store := &rankStore{top: []d.ScoreRow{
		rankRow(1, 11, 500), rankRow(1, 22, 400), rankRow(1, 33, 300),
		rankRow(1, 44, 200), rankRow(1, 55, 100),
	}}
	bridge := eventstore.RankingBridge{Store: store}
	entries, err := bridge.RankPageTx(context.Background(), rankQueryer{}, d.GirlsBoard.Policy, 1, 2, 3)
	if err != nil {
		t.Fatal(err)
	}
	if store.topLimit != 5 {
		t.Fatalf("query limit = %d, want after rank 2 plus page 3", store.topLimit)
	}
	want := []appevents.RankEntry{{PlayerID: 33, Rank: 3, Score: 300}, {PlayerID: 44, Rank: 4, Score: 200}, {PlayerID: 55, Rank: 5, Score: 100}}
	if len(entries) != len(want) {
		t.Fatalf("page = %+v", entries)
	}
	for index := range want {
		if entries[index] != want[index] {
			t.Fatalf("page entry %d = %+v, want %+v", index, entries[index], want[index])
		}
	}
	empty, err := bridge.RankPageTx(context.Background(), rankQueryer{}, d.GirlsBoard.Policy, 1, 5, 3)
	if err != nil || empty == nil || len(empty) != 0 {
		t.Fatalf("page past the board = %#v err=%v, want a non-nil empty page", empty, err)
	}
}

func TestRankingBridgeRankPageRejectsInvalidInput(t *testing.T) {
	bridge := eventstore.RankingBridge{Store: &rankStore{}}
	for _, testCase := range []struct {
		name      string
		afterRank int64
		limit     int64
	}{
		{"negative after rank", -1, 10},
		{"no limit", 0, 0},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			if _, err := bridge.RankPageTx(context.Background(), rankQueryer{}, d.GirlsBoard.Policy, 1, testCase.afterRank, testCase.limit); !errors.Is(err, appevents.ErrRankUnavailable) {
				t.Fatalf("err = %v, want ErrRankUnavailable", err)
			}
		})
	}
}

func TestRankingBridgeRejectsInvalidInput(t *testing.T) {
	valid := eventstore.RankingBridge{Store: &rankStore{}}
	cases := []struct {
		name   string
		bridge eventstore.RankingBridge
		query  tx.Queryer
		policy string
		server identity.LogicalServerID
		limit  int64
	}{
		{"no store", eventstore.RankingBridge{}, rankQueryer{}, d.GirlsBoard.Policy, 1, 10},
		{"no queryer", valid, nil, d.GirlsBoard.Policy, 1, 10},
		{"no policy", valid, rankQueryer{}, "", 1, 10},
		{"unknown policy", valid, rankQueryer{}, "unknown_board_policy", 1, 10},
		{"no server", valid, rankQueryer{}, d.GirlsBoard.Policy, 0, 10},
		{"no limit", valid, rankQueryer{}, d.GirlsBoard.Policy, 1, 0},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			if _, err := testCase.bridge.TopRanksTx(context.Background(), testCase.query, testCase.policy, testCase.server, testCase.limit); !errors.Is(err, appevents.ErrRankUnavailable) {
				t.Fatalf("err = %v, want ErrRankUnavailable", err)
			}
		})
	}
}

func TestRankingBridgeRefusesAnotherServer(t *testing.T) {
	store := &rankStore{top: []d.ScoreRow{rankRow(2, 11, 300)}}
	bridge := eventstore.RankingBridge{Store: store}
	if _, err := bridge.TopRanksTx(context.Background(), rankQueryer{}, d.GirlsBoard.Policy, 1, 3); !errors.Is(err, appevents.ErrRankUnavailable) {
		t.Fatalf("top ranks err = %v, want ErrRankUnavailable", err)
	}
	store.found, store.row = true, rankRow(2, 11, 300)
	if _, _, err := bridge.MyRankTx(context.Background(), rankQueryer{}, d.GirlsBoard.Policy, 1, 11); !errors.Is(err, appevents.ErrRankUnavailable) {
		t.Fatalf("my rank err = %v, want ErrRankUnavailable", err)
	}
}

func TestRankingBridgeMyRank(t *testing.T) {
	store := &rankStore{found: true, row: rankRow(1, 22, 200), ahead: 2}
	bridge := eventstore.RankingBridge{Store: store}
	entry, found, err := bridge.MyRankTx(context.Background(), rankQueryer{}, d.GirlsBoard.Policy, 1, 22)
	if err != nil || !found || entry != (appevents.RankEntry{PlayerID: 22, Rank: 3, Score: 200}) {
		t.Fatalf("my rank = %+v found=%v err=%v", entry, found, err)
	}
	store.found = false
	entry, found, err = bridge.MyRankTx(context.Background(), rankQueryer{}, d.GirlsBoard.Policy, 1, 22)
	if err != nil || found || entry != (appevents.RankEntry{}) {
		t.Fatalf("absent rank = %+v found=%v err=%v", entry, found, err)
	}
	if _, _, err := bridge.MyRankTx(context.Background(), rankQueryer{}, d.GirlsBoard.Policy, 1, 0); !errors.Is(err, appevents.ErrRankUnavailable) {
		t.Fatalf("invalid player err = %v, want ErrRankUnavailable", err)
	}
	if _, _, err := bridge.MyRankTx(context.Background(), rankQueryer{}, "unknown_board_policy", 1, 22); !errors.Is(err, appevents.ErrRankUnavailable) {
		t.Fatalf("unknown policy err = %v, want ErrRankUnavailable", err)
	}
}
