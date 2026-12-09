package eventstore

import (
	"context"
	"unicode/utf8"

	"gxb.local/backend/v2/internal/foundation/tx"
)

const claimMaxTierWithMinChoice = `SELECT COALESCE(MAX(tier),0) FROM player_event_claims
WHERE player_id=$1 AND occurrence_id=$2 AND period=$3 AND choice >= $4`

// ClaimMaxTierWithMinChoiceTx returns the highest claim tier whose choice
// reached minChoice, or zero when no row did. Draw families use it to find the
// last reset row without reading the whole claim history.
func (Store) ClaimMaxTierWithMinChoiceTx(ctx context.Context, query tx.Queryer, playerID, occurrenceID int64, period string, minChoice int) (int64, error) {
	if query == nil || playerID <= 0 || occurrenceID <= 0 ||
		!utf8.ValidString(period) || utf8.RuneCountInString(period) < 1 || utf8.RuneCountInString(period) > 32 ||
		minChoice < 1 || minChoice > 10 {
		return 0, errInvalid
	}
	var tier int64
	if err := query.QueryRow(ctx, claimMaxTierWithMinChoice, playerID, occurrenceID, period, minChoice).Scan(&tier); err != nil {
		return 0, err
	}
	return tier, nil
}
