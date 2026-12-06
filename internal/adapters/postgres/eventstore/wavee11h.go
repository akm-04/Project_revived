package eventstore

import (
	"context"
	"unicode/utf8"

	"gxb.local/backend/v2/internal/foundation/tx"
)

const lastClaimTier = `SELECT COALESCE(MAX(tier),0) FROM player_event_claims
WHERE player_id=$1 AND occurrence_id=$2 AND period=$3 AND ($4=0 OR choice=$4)`

// LastClaimTierTx reports the greatest tier of one player's claim rows for one
// occurrence and period, optionally restricted to one choice. A zero tier
// means there is no row; stored tiers are positive. The wave E11H pity counter
// uses it to find the last rare draw or super-chest claim without reading a
// bounded but possibly truncated claim page.
func (Store) LastClaimTierTx(ctx context.Context, query tx.Queryer, playerID, occurrenceID int64, period string, choice int) (int64, error) {
	if query == nil || playerID <= 0 || occurrenceID <= 0 || choice < 0 || choice > 10 ||
		!utf8.ValidString(period) || utf8.RuneCountInString(period) < 1 || utf8.RuneCountInString(period) > 32 {
		return 0, errInvalid
	}
	var tier int64
	if err := query.QueryRow(ctx, lastClaimTier, playerID, occurrenceID, period, choice).Scan(&tier); err != nil {
		return 0, err
	}
	return tier, nil
}
