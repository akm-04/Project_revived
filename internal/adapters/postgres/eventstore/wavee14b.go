package eventstore

import (
	"context"
	"encoding/json"

	appevents "gxb.local/backend/v2/internal/application/events"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// Wave E14B (event 1132 Snow Brawl) stores one point row per fight with tier =
// the fight key and award_body = {"point": N}. Arena points rise and fall, so a
// running MAX(tier) is not the score: the board reads each player's newest row.

type waveE14BRankRow struct {
	PlayerID int64 `json:"player_id"`
	Rank     int64 `json:"rank"`
	Score    int64 `json:"score"`
}

const selectWaveE14BPointRank = `SELECT COALESCE(jsonb_agg(jsonb_build_object('player_id',player_id,'rank',rank,'score',score) ORDER BY rank),'[]'::jsonb)::text
FROM (
	SELECT player_id,score,ROW_NUMBER() OVER (ORDER BY score DESC,claimed_at ASC,player_id ASC) AS rank
	FROM (
		SELECT DISTINCT ON (player_id) player_id,COALESCE((award_body->>'point')::bigint,0) AS score,claimed_at
		FROM player_event_claims WHERE occurrence_id=$1 AND period=$2
		ORDER BY player_id,tier DESC
	) latest
	ORDER BY score DESC,claimed_at ASC,player_id ASC LIMIT $3
) ranked`

// WaveE14BPointRankTx reads one bounded top page of the arena point board.
func (Store) WaveE14BPointRankTx(ctx context.Context, query tx.Queryer, occurrenceID int64, period string, limit int) ([]appevents.RankEntry, error) {
	if query == nil || occurrenceID <= 0 || !validClaimPeriod(period) || limit < 1 || limit > appevents.MaxClaimsLimit {
		return nil, errInvalid
	}
	var raw string
	if err := query.QueryRow(ctx, selectWaveE14BPointRank, occurrenceID, period, limit).Scan(&raw); err != nil {
		return nil, err
	}
	var rows []waveE14BRankRow
	if err := json.Unmarshal([]byte(raw), &rows); err != nil {
		return nil, err
	}
	out := make([]appevents.RankEntry, 0, len(rows))
	for _, row := range rows {
		out = append(out, appevents.RankEntry{PlayerID: identity.PlayerID(row.PlayerID), Rank: row.Rank, Score: row.Score})
	}
	return out, nil
}

const selectWaveE14BPlayerPointRank = `SELECT COALESCE((
	SELECT rank FROM (
		SELECT player_id,ROW_NUMBER() OVER (ORDER BY score DESC,claimed_at ASC,player_id ASC) AS rank
		FROM (
			SELECT DISTINCT ON (player_id) player_id,COALESCE((award_body->>'point')::bigint,0) AS score,claimed_at
			FROM player_event_claims WHERE occurrence_id=$1 AND period=$2
			ORDER BY player_id,tier DESC
		) latest
	) ranked WHERE player_id=$3
),0)`

// WaveE14BPlayerPointRankTx returns one player's exact rank on the whole board.
func (Store) WaveE14BPlayerPointRankTx(ctx context.Context, query tx.Queryer, occurrenceID int64, period string, playerID identity.PlayerID) (int64, error) {
	if query == nil || occurrenceID <= 0 || !validClaimPeriod(period) || !playerID.Valid() {
		return 0, errInvalid
	}
	var rank int64
	if err := query.QueryRow(ctx, selectWaveE14BPlayerPointRank, occurrenceID, period, int64(playerID)).Scan(&rank); err != nil {
		return 0, err
	}
	return rank, nil
}
