package eventstore

import (
	"context"
	"encoding/json"
	"unicode/utf8"

	appevents "gxb.local/backend/v2/internal/application/events"
	"gxb.local/backend/v2/internal/foundation/tx"
)

const selectRecentClaims = `SELECT COALESCE(jsonb_agg(jsonb_build_object(
	'player_id',player_id,'occurrence_id',occurrence_id,'tier',tier,'period',period,
	'choice',choice,'claimed_at',claimed_at,'grant_receipt',grant_receipt,
	'award_body',COALESCE(award_body::text,''),'payload_version',payload_version) ORDER BY tier DESC),'[]'::jsonb)::text
FROM (
	SELECT player_id,occurrence_id,tier,period,choice,claimed_at,grant_receipt,award_body,payload_version
	FROM player_event_claims WHERE player_id=$1 AND occurrence_id=$2 AND period=$3
	ORDER BY tier DESC LIMIT $4
) recent`

// RecentClaimsTx reads one bounded newest-first page of one player's claims of
// one occurrence and period. The Girls' Treasure pity and record windows need
// only the trailing draws, never the whole claim history.
func (Store) RecentClaimsTx(ctx context.Context, query tx.Queryer, playerID, occurrenceID int64, period string, limit int) ([]appevents.Claim, error) {
	if query == nil || playerID <= 0 || occurrenceID <= 0 ||
		!utf8.ValidString(period) || utf8.RuneCountInString(period) < 1 || utf8.RuneCountInString(period) > 32 ||
		limit < 1 || limit > appevents.MaxClaimsLimit {
		return nil, errInvalid
	}
	var raw string
	if err := query.QueryRow(ctx, selectRecentClaims, playerID, occurrenceID, period, limit).Scan(&raw); err != nil {
		return nil, err
	}
	var rows []claimRow
	if err := json.Unmarshal([]byte(raw), &rows); err != nil {
		return nil, err
	}
	out := make([]appevents.Claim, 0, len(rows))
	for _, row := range rows {
		out = append(out, row.domain())
	}
	return out, nil
}
