package eventstore

import (
	"context"
	"encoding/json"
	"errors"
	"unicode/utf8"

	"gxb.local/backend/v2/internal/adapters/postgres/kernelstore"
	appevents "gxb.local/backend/v2/internal/application/events"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/tx"
)

const selectPlayerPeriodClaimsWithBodies = `SELECT COALESCE(jsonb_agg(jsonb_build_object(
	'player_id',player_id,'occurrence_id',occurrence_id,'tier',tier,'period',period,
	'choice',choice,'claimed_at',claimed_at,'grant_receipt',grant_receipt,
	'award_body',COALESCE(award_body::text,''),'payload_version',payload_version) ORDER BY tier DESC),'[]'::jsonb)::text
FROM (
	SELECT player_id,occurrence_id,tier,period,choice,claimed_at,grant_receipt,award_body,payload_version
	FROM player_event_claims WHERE player_id=$1 AND occurrence_id=$2 AND period=$3
	ORDER BY tier DESC LIMIT $4
) listed`

// PlayerPeriodClaimsWithBodiesTx reads one bounded newest-first page of one
// player's claims of one occurrence and period, with the stored award body.
// Wave E11E's 1070 record window needs the bodies; the existing
// ClaimsForPlayerTx mixes every period and the recent-claim reads drop the body.
func (Store) PlayerPeriodClaimsWithBodiesTx(ctx context.Context, query tx.Queryer, playerID, occurrenceID int64, period string, limit int) ([]appevents.Claim, error) {
	if query == nil || playerID <= 0 || occurrenceID <= 0 || !validClaimPeriod(period) || limit < 1 || limit > appevents.MaxClaimsLimit {
		return nil, errInvalid
	}
	var raw string
	if err := query.QueryRow(ctx, selectPlayerPeriodClaimsWithBodies, playerID, occurrenceID, period, limit).Scan(&raw); err != nil {
		return nil, err
	}
	return decodeClaimBodies(raw)
}

const selectOccurrencePeriodClaimsWithBodies = `SELECT COALESCE(jsonb_agg(jsonb_build_object(
	'player_id',player_id,'occurrence_id',occurrence_id,'tier',tier,'period',period,
	'choice',choice,'claimed_at',claimed_at,'grant_receipt',grant_receipt,
	'award_body',COALESCE(award_body::text,''),'payload_version',payload_version) ORDER BY claimed_at DESC,tier DESC),'[]'::jsonb)::text
FROM (
	SELECT player_id,occurrence_id,tier,period,choice,claimed_at,grant_receipt,award_body,payload_version
	FROM player_event_claims WHERE occurrence_id=$1 AND period=$2
	ORDER BY claimed_at DESC,tier DESC LIMIT $3
) listed`

// OccurrencePeriodClaimsWithBodiesTx reads one bounded newest-first page of one
// occurrence and period across every player, with the stored award body. The
// 1070 world record is shared, so it must include other players' finds.
func (Store) OccurrencePeriodClaimsWithBodiesTx(ctx context.Context, query tx.Queryer, occurrenceID int64, period string, limit int) ([]appevents.Claim, error) {
	if query == nil || occurrenceID <= 0 || !validClaimPeriod(period) || limit < 1 || limit > 200 {
		return nil, errInvalid
	}
	var raw string
	if err := query.QueryRow(ctx, selectOccurrencePeriodClaimsWithBodies, occurrenceID, period, limit).Scan(&raw); err != nil {
		return nil, err
	}
	return decodeClaimBodies(raw)
}

func decodeClaimBodies(raw string) ([]appevents.Claim, error) {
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

func validClaimPeriod(period string) bool {
	return utf8.ValidString(period) && utf8.RuneCountInString(period) >= 1 && utf8.RuneCountInString(period) <= 32
}

type waveE11ERankRow struct {
	PlayerID int64 `json:"player_id"`
	Rank     int64 `json:"rank"`
	Score    int64 `json:"score"`
}

const selectWaveE11ERankTop = `SELECT COALESCE(jsonb_agg(jsonb_build_object('player_id',player_id,'rank',rank,'score',score) ORDER BY rank),'[]'::jsonb)::text
FROM (
	SELECT player_id,score,ROW_NUMBER() OVER (ORDER BY score DESC,player_id ASC) AS rank
	FROM (
		SELECT player_id,MAX(tier)-1 AS score FROM player_event_claims
		WHERE occurrence_id=$1 AND period=$2 GROUP BY player_id
	) latest
	ORDER BY score DESC,player_id ASC LIMIT $3
) ranked`

const selectWaveE11ERankPage = `SELECT COALESCE(jsonb_agg(jsonb_build_object('player_id',player_id,'rank',rank,'score',score) ORDER BY rank),'[]'::jsonb)::text
FROM (
	SELECT player_id,score,rank
	FROM (
		SELECT player_id,score,ROW_NUMBER() OVER (ORDER BY score DESC,player_id ASC) AS rank
		FROM (
			SELECT player_id,MAX(tier)-1 AS score FROM player_event_claims
			WHERE occurrence_id=$1 AND period=$2 GROUP BY player_id
		) latest
	) all_ranked
	WHERE rank > $3
	ORDER BY rank ASC LIMIT $4
) paged`

const selectWaveE11ERankOf = `SELECT COALESCE(jsonb_agg(jsonb_build_object('player_id',player_id,'rank',rank,'score',score)),'[]'::jsonb)::text
FROM (
	SELECT player_id,score,ROW_NUMBER() OVER (ORDER BY score DESC,player_id ASC) AS rank
	FROM (
		SELECT player_id,MAX(tier)-1 AS score FROM player_event_claims
		WHERE occurrence_id=$1 AND period=$2 GROUP BY player_id
	) latest
) ranked WHERE player_id=$3`

// WaveE11ERankTopTx reads one bounded rank page of one occurrence and period.
// The score is stored as tier-1 so the aggregate never parses a JSON body, and
// the tie-break is player_id ASC exactly as the client list order.
func (Store) WaveE11ERankTopTx(ctx context.Context, query tx.Queryer, occurrenceID int64, period string, limit int) ([]appevents.RankEntry, error) {
	if query == nil || occurrenceID <= 0 || !validClaimPeriod(period) || limit < 1 || limit > 100 {
		return nil, errInvalid
	}
	var raw string
	if err := query.QueryRow(ctx, selectWaveE11ERankTop, occurrenceID, period, limit).Scan(&raw); err != nil {
		return nil, err
	}
	var rows []waveE11ERankRow
	if err := json.Unmarshal([]byte(raw), &rows); err != nil {
		return nil, err
	}
	out := make([]appevents.RankEntry, 0, len(rows))
	for _, row := range rows {
		out = append(out, appevents.RankEntry{PlayerID: identity.PlayerID(row.PlayerID), Rank: row.Rank, Score: row.Score})
	}
	return out, nil
}

// WaveE11ERankPageTx reads one bounded page of ranked players after afterRank
// in ascending rank order, for settlement mail delivery.
func (Store) WaveE11ERankPageTx(ctx context.Context, query tx.Queryer, occurrenceID int64, period string, afterRank, limit int64) ([]appevents.RankEntry, error) {
	if query == nil || occurrenceID <= 0 || !validClaimPeriod(period) || afterRank < 0 || limit < 1 || limit > 500 {
		return nil, errInvalid
	}
	var raw string
	if err := query.QueryRow(ctx, selectWaveE11ERankPage, occurrenceID, period, afterRank, limit).Scan(&raw); err != nil {
		return nil, err
	}
	var rows []waveE11ERankRow
	if err := json.Unmarshal([]byte(raw), &rows); err != nil {
		return nil, err
	}
	out := make([]appevents.RankEntry, 0, len(rows))
	for _, row := range rows {
		out = append(out, appevents.RankEntry{PlayerID: identity.PlayerID(row.PlayerID), Rank: row.Rank, Score: row.Score})
	}
	return out, nil
}

// WaveE11ERankOfTx reads one player's rank row of the same board.
func (Store) WaveE11ERankOfTx(ctx context.Context, query tx.Queryer, occurrenceID int64, period string, playerID identity.PlayerID) (appevents.RankEntry, bool, error) {
	if query == nil || occurrenceID <= 0 || !validClaimPeriod(period) || !playerID.Valid() {
		return appevents.RankEntry{}, false, errInvalid
	}
	var raw string
	if err := query.QueryRow(ctx, selectWaveE11ERankOf, occurrenceID, period, int64(playerID)).Scan(&raw); err != nil {
		if errors.Is(err, kernelstore.ErrNoRows) {
			return appevents.RankEntry{}, false, nil
		}
		return appevents.RankEntry{}, false, err
	}
	var rows []waveE11ERankRow
	if err := json.Unmarshal([]byte(raw), &rows); err != nil {
		return appevents.RankEntry{}, false, err
	}
	if len(rows) == 0 {
		return appevents.RankEntry{}, false, nil
	}
	return appevents.RankEntry{PlayerID: identity.PlayerID(rows[0].PlayerID), Rank: rows[0].Rank, Score: rows[0].Score}, true, nil
}
