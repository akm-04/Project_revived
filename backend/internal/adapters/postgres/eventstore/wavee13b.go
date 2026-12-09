package eventstore

import (
	"context"
	"encoding/json"

	d "gxb.local/backend/v2/internal/domain/events/wavee13b"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// OccurrenceFishCollectTx returns one winner per fish of activity 1226's catch
// period: the heaviest catch and its player. DISTINCT ON bounds the read to the
// 16 fish rows whatever the server population.
func (Store) OccurrenceFishCollectTx(ctx context.Context, query tx.Queryer, occurrenceID int64) ([]d.FishCollectRow, error) {
	if query == nil || occurrenceID <= 0 {
		return nil, errInvalid
	}
	var raw string
	if err := query.QueryRow(ctx, selectOccurrenceFishCollect, occurrenceID, d.FishPeriod).Scan(&raw); err != nil {
		return nil, err
	}
	var rows []struct {
		FishID    int64 `json:"fish_id"`
		PlayerID  int64 `json:"player_id"`
		MaxWeight int64 `json:"max_weight"`
	}
	if err := json.Unmarshal([]byte(raw), &rows); err != nil {
		return nil, err
	}
	out := make([]d.FishCollectRow, 0, len(rows))
	for _, row := range rows {
		out = append(out, d.FishCollectRow{FishID: row.FishID, PlayerID: row.PlayerID, MaxWeight: row.MaxWeight})
	}
	return out, nil
}

const selectOccurrenceFishCollect = `SELECT COALESCE(jsonb_agg(jsonb_build_object(
	'fish_id',tier,'player_id',player_id,
	'max_weight',COALESCE((award_body->>'max_weight')::bigint,0)) ORDER BY tier),'[]'::jsonb)::text
FROM (
	SELECT DISTINCT ON (tier) tier,player_id,award_body
	FROM player_event_claims
	WHERE occurrence_id=$1 AND period=$2
	ORDER BY tier,COALESCE((award_body->>'max_weight')::bigint,0) DESC,player_id ASC
) winners`
