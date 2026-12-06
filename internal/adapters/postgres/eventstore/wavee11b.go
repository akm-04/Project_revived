package eventstore

import (
	"context"
	"encoding/json"
	"unicode/utf8"

	d "gxb.local/backend/v2/internal/domain/events/wavee11b"
	"gxb.local/backend/v2/internal/foundation/tx"
)

const selectGiftStandings = `SELECT COALESCE(jsonb_agg(jsonb_build_object('player_id',player_id,'count',n) ORDER BY n DESC,player_id ASC),'[]'::jsonb)::text
FROM (
	SELECT player_id, COUNT(*) AS n
	FROM player_event_claims
	WHERE occurrence_id=$1 AND period=$2
	GROUP BY player_id
	ORDER BY n DESC, player_id ASC
	LIMIT $3
) rows`

// GiftStandingsTx reads one bounded gift board of one occurrence: the players
// with the highest number of give or receive rows. The aggregate is scoped to
// the occurrence, so a player's earlier claim history cannot bias the board.
func (Store) GiftStandingsTx(ctx context.Context, query tx.Queryer, occurrenceID int64, period string, limit int) ([]d.Standing, error) {
	if query == nil || occurrenceID <= 0 ||
		!utf8.ValidString(period) || utf8.RuneCountInString(period) < 1 || utf8.RuneCountInString(period) > 32 ||
		limit < 1 || limit > d.RankLimit {
		return nil, errInvalid
	}
	var raw string
	if err := query.QueryRow(ctx, selectGiftStandings, occurrenceID, period, limit).Scan(&raw); err != nil {
		return nil, err
	}
	var wire []struct {
		PlayerID int64 `json:"player_id"`
		Count    int64 `json:"count"`
	}
	if err := json.Unmarshal([]byte(raw), &wire); err != nil {
		return nil, err
	}
	out := make([]d.Standing, 0, len(wire))
	for _, row := range wire {
		out = append(out, d.Standing{PlayerID: row.PlayerID, Count: row.Count})
	}
	return out, nil
}
