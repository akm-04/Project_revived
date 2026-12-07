package eventstore

import (
	"context"
	"encoding/json"

	appevents "gxb.local/backend/v2/internal/application/events"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/tx"
)

const selectWaveE13AFireCount = `SELECT COUNT(*) FROM player_event_claims WHERE occurrence_id=$1 AND period=$2`

// WaveE13AFireCountTx counts the occurrence's fired crackers. Each fire is one
// append-only claim row, so the count is the shared fire_num the whole server
// sees; the read is scoped to one occurrence and one period.
func (Store) WaveE13AFireCountTx(ctx context.Context, query tx.Queryer, occurrenceID int64, period string) (int64, error) {
	if query == nil || occurrenceID <= 0 || !validClaimPeriod(period) {
		return 0, errInvalid
	}
	var count int64
	if err := query.QueryRow(ctx, selectWaveE13AFireCount, occurrenceID, period).Scan(&count); err != nil {
		return 0, err
	}
	return count, nil
}

const selectWaveE13AHurtOf = `SELECT COALESCE(MAX(tier),0) FROM player_event_claims WHERE occurrence_id=$1 AND period=$2 AND player_id=$3`

// WaveE13AHurtOfTx reads one player's cumulative hurt. Every hit row carries
// tier = the running total, so MAX(tier) is the player's total.
func (Store) WaveE13AHurtOfTx(ctx context.Context, query tx.Queryer, occurrenceID int64, period string, playerID identity.PlayerID) (int64, error) {
	if query == nil || occurrenceID <= 0 || !validClaimPeriod(period) || !playerID.Valid() {
		return 0, errInvalid
	}
	var hurt int64
	if err := query.QueryRow(ctx, selectWaveE13AHurtOf, occurrenceID, period, int64(playerID)).Scan(&hurt); err != nil {
		return 0, err
	}
	return hurt, nil
}

const selectWaveE13AHurtTotal = `SELECT COALESCE(SUM(top),0) FROM (
	SELECT MAX(tier) AS top FROM player_event_claims WHERE occurrence_id=$1 AND period=$2 GROUP BY player_id
) totals`

// WaveE13AHurtTotalTx sums every player's latest hurt row, the server's
// accepted damage against the boss. The inner aggregate is scoped to one
// occurrence and one period and bounded by that occurrence's participants.
func (Store) WaveE13AHurtTotalTx(ctx context.Context, query tx.Queryer, occurrenceID int64, period string) (int64, error) {
	if query == nil || occurrenceID <= 0 || !validClaimPeriod(period) {
		return 0, errInvalid
	}
	var total int64
	if err := query.QueryRow(ctx, selectWaveE13AHurtTotal, occurrenceID, period).Scan(&total); err != nil {
		return 0, err
	}
	return total, nil
}

type waveE13ARankRow struct {
	PlayerID int64 `json:"player_id"`
	Rank     int64 `json:"rank"`
	Score    int64 `json:"score"`
}

const selectWaveE13AHurtRank = `SELECT COALESCE(jsonb_agg(jsonb_build_object('player_id',player_id,'rank',rank,'score',score) ORDER BY rank),'[]'::jsonb)::text
FROM (
	SELECT player_id,score,ROW_NUMBER() OVER (ORDER BY score DESC,first_hit ASC,player_id ASC) AS rank
	FROM (
		SELECT player_id,MAX(tier) AS score,MIN(claimed_at) AS first_hit FROM player_event_claims
		WHERE occurrence_id=$1 AND period=$2 GROUP BY player_id
	) latest
	ORDER BY score DESC,first_hit ASC,player_id ASC LIMIT $3
) ranked`

// WaveE13AHurtRankTx reads one bounded top page of the occurrence's damage
// board. Ties order by the earlier first hit, then ascending player id, so a
// rerun of the same rows reports the same standing.
func (Store) WaveE13AHurtRankTx(ctx context.Context, query tx.Queryer, occurrenceID int64, period string, limit int) ([]appevents.RankEntry, error) {
	if query == nil || occurrenceID <= 0 || !validClaimPeriod(period) || limit < 1 || limit > appevents.MaxClaimsLimit {
		return nil, errInvalid
	}
	var raw string
	if err := query.QueryRow(ctx, selectWaveE13AHurtRank, occurrenceID, period, limit).Scan(&raw); err != nil {
		return nil, err
	}
	var rows []waveE13ARankRow
	if err := json.Unmarshal([]byte(raw), &rows); err != nil {
		return nil, err
	}
	out := make([]appevents.RankEntry, 0, len(rows))
	for _, row := range rows {
		out = append(out, appevents.RankEntry{PlayerID: identity.PlayerID(row.PlayerID), Rank: row.Rank, Score: row.Score})
	}
	return out, nil
}

const selectWaveE13APlayerRank = `SELECT COALESCE((
	SELECT rank FROM (
		SELECT player_id,ROW_NUMBER() OVER (ORDER BY score DESC,first_hit ASC,player_id ASC) AS rank
		FROM (
			SELECT player_id,MAX(tier) AS score,MIN(claimed_at) AS first_hit FROM player_event_claims
			WHERE occurrence_id=$1 AND period=$2 GROUP BY player_id
		) latest
	) ranked WHERE player_id=$3
),0)`

// WaveE13APlayerRankTx returns one player's exact rank across the entire
// occurrence damage board, including ranks beyond the top-1000 display page.
func (Store) WaveE13APlayerRankTx(ctx context.Context, query tx.Queryer, occurrenceID int64, period string, playerID identity.PlayerID) (int64, error) {
	if query == nil || occurrenceID <= 0 || !validClaimPeriod(period) || !playerID.Valid() {
		return 0, errInvalid
	}
	var rank int64
	if err := query.QueryRow(ctx, selectWaveE13APlayerRank, occurrenceID, period, int64(playerID)).Scan(&rank); err != nil {
		return 0, err
	}
	return rank, nil
}
