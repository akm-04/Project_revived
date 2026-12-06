package eventstore

import (
	"context"
	"encoding/json"
	"time"
	"unicode/utf8"

	appevents "gxb.local/backend/v2/internal/application/events"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/tx"
)

const topOccurrenceChoiceScores = `SELECT COALESCE(jsonb_agg(jsonb_build_object('player_id',player_id,'score',score) ORDER BY score DESC, first_claimed ASC, player_id ASC),'[]'::jsonb)::text
FROM (
	SELECT player_id,COUNT(*) AS score,MIN(claimed_at) AS first_claimed
	FROM player_event_claims WHERE occurrence_id=$1 AND period=$2 AND choice=$3
	GROUP BY player_id ORDER BY score DESC, first_claimed ASC, player_id ASC LIMIT $4
) board`

// TopOccurrenceChoiceScoresTx reads one bounded board of an occurrence's claim
// ledger: the players with the most rows of one period and choice, ties broken
// by the earliest row and then the lowest player id. The limit bounds the scan.
func (Store) TopOccurrenceChoiceScoresTx(ctx context.Context, query tx.Queryer, occurrenceID int64, period string, choice int, limit int) ([]appevents.OccurrenceScore, error) {
	if query == nil || occurrenceID <= 0 || choice < 1 || choice > 10 ||
		!utf8.ValidString(period) || utf8.RuneCountInString(period) < 1 || utf8.RuneCountInString(period) > 32 ||
		limit < 1 || limit > appevents.MaxClaimsLimit {
		return nil, errInvalid
	}
	var raw string
	if err := query.QueryRow(ctx, topOccurrenceChoiceScores, occurrenceID, period, choice, limit).Scan(&raw); err != nil {
		return nil, err
	}
	var rows []struct {
		PlayerID int64 `json:"player_id"`
		Score    int64 `json:"score"`
	}
	if err := json.Unmarshal([]byte(raw), &rows); err != nil {
		return nil, err
	}
	out := make([]appevents.OccurrenceScore, 0, len(rows))
	for _, row := range rows {
		out = append(out, appevents.OccurrenceScore{PlayerID: identity.PlayerID(row.PlayerID), Score: row.Score})
	}
	return out, nil
}

const countPlayerClaimsSince = `SELECT COUNT(*) FROM player_event_claims
WHERE player_id=$1 AND occurrence_id=$2 AND period=$3 AND claimed_at >= $4`

// ClaimCountSinceTx counts one player's claims of one occurrence, period and
// time window. 1129's daily free support asks only for today's rows.
func (Store) ClaimCountSinceTx(ctx context.Context, query tx.Queryer, playerID, occurrenceID int64, period string, since time.Time) (int64, error) {
	if query == nil || playerID <= 0 || occurrenceID <= 0 ||
		!utf8.ValidString(period) || utf8.RuneCountInString(period) < 1 || utf8.RuneCountInString(period) > 32 ||
		since.IsZero() {
		return 0, errInvalid
	}
	var count int64
	if err := query.QueryRow(ctx, countPlayerClaimsSince, playerID, occurrenceID, period, since.UTC()).Scan(&count); err != nil {
		return 0, err
	}
	return count, nil
}

const countOccurrenceChoiceClaims = `SELECT COUNT(*) FROM player_event_claims
WHERE occurrence_id=$1 AND period=$2 AND choice=$3`

// CountOccurrenceChoiceClaimsTx counts every player's rows of one occurrence,
// period and choice: 1129's server-wide popularity is this bounded count.
func (Store) CountOccurrenceChoiceClaimsTx(ctx context.Context, query tx.Queryer, occurrenceID int64, period string, choice int) (int64, error) {
	if query == nil || occurrenceID <= 0 || choice < 1 || choice > 10 ||
		!utf8.ValidString(period) || utf8.RuneCountInString(period) < 1 || utf8.RuneCountInString(period) > 32 {
		return 0, errInvalid
	}
	var count int64
	if err := query.QueryRow(ctx, countOccurrenceChoiceClaims, occurrenceID, period, choice).Scan(&count); err != nil {
		return 0, err
	}
	return count, nil
}
