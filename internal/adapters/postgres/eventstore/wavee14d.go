package eventstore

import (
	"context"
	"encoding/json"
	"unicode/utf8"

	appevents "gxb.local/backend/v2/internal/application/events"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/tx"
)

const selectWaveE14DClaimRows = `SELECT COALESCE(jsonb_agg(jsonb_build_object(
	'player_id',player_id,'occurrence_id',occurrence_id,'tier',tier,'period',period,
	'choice',choice,'claimed_at',claimed_at,'grant_receipt',grant_receipt,
	'award_body',COALESCE(award_body::text,''),'payload_version',payload_version) ORDER BY tier),'[]'::jsonb)::text
FROM player_event_claims WHERE player_id=$1 AND occurrence_id=$2 AND period=$3`

// ClaimRowsTx reads every claim row one player holds under one period, oldest
// tier first. Event 1232's gift log and settlement paging use it.
func (Store) ClaimRowsTx(ctx context.Context, query tx.Queryer, playerID, occurrenceID int64, period string) ([]appevents.Claim, error) {
	if query == nil || playerID <= 0 || occurrenceID <= 0 || !validPeriod(period) {
		return nil, errInvalid
	}
	var raw string
	if err := query.QueryRow(ctx, selectWaveE14DClaimRows, playerID, occurrenceID, period).Scan(&raw); err != nil {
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

const selectWaveE14DParticipants = `SELECT COALESCE(jsonb_agg(player_id ORDER BY player_id),'[]'::jsonb)::text FROM (
	SELECT DISTINCT player_id FROM player_event_claims WHERE occurrence_id=$1 AND period=$2
) players`

// WaveE14DParticipantsTx lists every player holding a row of one period, so the
// boss settlement mails the server health awards to the players who fought.
func (Store) WaveE14DParticipantsTx(ctx context.Context, query tx.Queryer, occurrenceID int64, period string) ([]identity.PlayerID, error) {
	if query == nil || occurrenceID <= 0 || !validPeriod(period) {
		return nil, errInvalid
	}
	var raw string
	if err := query.QueryRow(ctx, selectWaveE14DParticipants, occurrenceID, period).Scan(&raw); err != nil {
		return nil, err
	}
	var ids []int64
	if err := json.Unmarshal([]byte(raw), &ids); err != nil {
		return nil, err
	}
	out := make([]identity.PlayerID, 0, len(ids))
	for _, id := range ids {
		out = append(out, identity.PlayerID(id))
	}
	return out, nil
}

func validPeriod(period string) bool {
	return utf8.ValidString(period) && utf8.RuneCountInString(period) >= 1 && utf8.RuneCountInString(period) <= 32
}
