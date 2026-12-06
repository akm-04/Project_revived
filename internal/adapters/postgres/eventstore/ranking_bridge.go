package eventstore

import (
	"context"

	appevents "gxb.local/backend/v2/internal/application/events"
	"gxb.local/backend/v2/internal/application/ranking"
	"gxb.local/backend/v2/internal/domain/identity"
	rankingdomain "gxb.local/backend/v2/internal/domain/ranking"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// MaxRankedSettlementLimit caps one ranked read: a display page (the stock
// board shows 50) and one settlement page. A larger request is clamped instead
// of turning into an unbounded scan; settlement pages the board by rank.
const MaxRankedSettlementLimit int64 = 100

// RankingBridge is the events rank port over the ranking owner's lock-free
// reads. It never writes a ranking table and never takes the ranking board
// lock: settlement reads a top-N page and the caller's own transaction holds
// the event locks.
type RankingBridge struct {
	Store ranking.Store
}

var _ appevents.RankSource = RankingBridge{}

func (bridge RankingBridge) TopRanksTx(ctx context.Context, q tx.Queryer, policy string, server identity.LogicalServerID, limit int64) ([]appevents.RankEntry, error) {
	if bridge.Store == nil || q == nil || !server.Valid() || limit < 1 {
		return nil, appevents.ErrRankUnavailable
	}
	if _, ok := rankingdomain.BoardOf(policy); !ok {
		return nil, appevents.ErrRankUnavailable
	}
	if limit > MaxRankedSettlementLimit {
		limit = MaxRankedSettlementLimit
	}
	rows, err := bridge.Store.TopScoreRowsTx(ctx, q, policy, server, limit)
	if err != nil {
		return nil, err
	}
	entries := make([]appevents.RankEntry, 0, len(rows))
	for index, row := range rows {
		if row.Policy != policy || row.Server != server || !row.Player.Valid() {
			return nil, appevents.ErrRankUnavailable
		}
		entries = append(entries, appevents.RankEntry{PlayerID: row.Player, Rank: int64(index + 1), Score: row.Score})
	}
	return entries, nil
}

// RankPageTx reads one bounded page of the board: the entries ranked strictly
// after afterRank, in rank order, at most limit. The board is read from the top
// each page, so the read never scans more than afterRank+limit rows and a
// settlement of every eligible rank stays bounded (EVENTS_SETTLEMENT_OVERFLOW_V1
// ruling 2).
func (bridge RankingBridge) RankPageTx(ctx context.Context, q tx.Queryer, policy string, server identity.LogicalServerID, afterRank, limit int64) ([]appevents.RankEntry, error) {
	entries := make([]appevents.RankEntry, 0)
	if bridge.Store == nil || q == nil || !server.Valid() || afterRank < 0 || limit < 1 {
		return nil, appevents.ErrRankUnavailable
	}
	if _, ok := rankingdomain.BoardOf(policy); !ok {
		return nil, appevents.ErrRankUnavailable
	}
	if limit > MaxRankedSettlementLimit {
		limit = MaxRankedSettlementLimit
	}
	fetch := afterRank + limit
	if fetch < afterRank {
		return nil, appevents.ErrRankUnavailable
	}
	rows, err := bridge.Store.TopScoreRowsTx(ctx, q, policy, server, fetch)
	if err != nil {
		return nil, err
	}
	for index, row := range rows {
		if row.Policy != policy || row.Server != server || !row.Player.Valid() {
			return nil, appevents.ErrRankUnavailable
		}
		rank := int64(index + 1)
		if rank <= afterRank {
			continue
		}
		entries = append(entries, appevents.RankEntry{PlayerID: row.Player, Rank: rank, Score: row.Score})
	}
	return entries, nil
}

func (bridge RankingBridge) MyRankTx(ctx context.Context, q tx.Queryer, policy string, server identity.LogicalServerID, player identity.PlayerID) (appevents.RankEntry, bool, error) {
	var entry appevents.RankEntry
	if bridge.Store == nil || q == nil || !server.Valid() || !player.Valid() {
		return entry, false, appevents.ErrRankUnavailable
	}
	if _, ok := rankingdomain.BoardOf(policy); !ok {
		return entry, false, appevents.ErrRankUnavailable
	}
	row, found, err := bridge.Store.ReadScoreRowTx(ctx, q, policy, player)
	if err != nil {
		return entry, false, err
	}
	if !found {
		return entry, false, nil
	}
	if row.Policy != policy || row.Server != server {
		return entry, false, appevents.ErrRankUnavailable
	}
	ahead, err := bridge.Store.ScoreRankTx(ctx, q, policy, server, row)
	if err != nil {
		return entry, false, err
	}
	return appevents.RankEntry{PlayerID: player, Rank: ahead + 1, Score: row.Score}, true, nil
}
