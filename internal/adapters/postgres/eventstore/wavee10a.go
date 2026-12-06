package eventstore

import (
	"context"
	"encoding/json"
	"unicode/utf8"

	"gxb.local/backend/v2/internal/foundation/tx"
)

const countClaimChoices = `SELECT COALESCE(SUM(n),0), COALESCE(jsonb_object_agg(choice,n),'{}'::jsonb)::text
FROM (SELECT choice, COUNT(*) AS n FROM player_event_claims
	WHERE player_id=$1 AND occurrence_id=$2 AND period=$3 GROUP BY choice) grouped`

// ClaimChoiceCountsTx counts one player's claim rows of one occurrence for one
// period, both in total and per claim choice. The choice check bounds the
// group-by to ten rows, so a draw ledger never becomes a row list here.
func (Store) ClaimChoiceCountsTx(ctx context.Context, query tx.Queryer, playerID, occurrenceID int64, period string) (int64, map[int]int64, error) {
	if query == nil || playerID <= 0 || occurrenceID <= 0 ||
		!utf8.ValidString(period) || utf8.RuneCountInString(period) < 1 || utf8.RuneCountInString(period) > 32 {
		return 0, nil, errInvalid
	}
	var total int64
	var raw string
	if err := query.QueryRow(ctx, countClaimChoices, playerID, occurrenceID, period).Scan(&total, &raw); err != nil {
		return 0, nil, err
	}
	var perChoice map[string]int64
	if err := json.Unmarshal([]byte(raw), &perChoice); err != nil {
		return 0, nil, err
	}
	byChoice := make(map[int]int64, len(perChoice))
	for key, count := range perChoice {
		var choice int
		if err := json.Unmarshal([]byte(key), &choice); err != nil {
			return 0, nil, err
		}
		byChoice[choice] = count
	}
	return total, byChoice, nil
}
