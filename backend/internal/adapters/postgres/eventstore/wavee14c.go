package eventstore

import (
	"context"
	"encoding/json"
	"errors"

	appevents "gxb.local/backend/v2/internal/application/events"
	appwavee14c "gxb.local/backend/v2/internal/application/events/wavee14c"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/tx"
)

type waveE14CRoomRow struct {
	OwnerID int64  `json:"owner_id"`
	RoomID  int64  `json:"room_id"`
	Body    string `json:"body"`
}

const selectWaveE14CRooms = `SELECT COALESCE(jsonb_agg(jsonb_build_object('owner_id',player_id,'room_id',tier,'body',award_body::text) ORDER BY tier),'[]'::jsonb)::text
FROM (
	SELECT player_id,tier,award_body FROM player_event_claims
	WHERE occurrence_id=$1 AND period=$2
		AND (award_body->>'finished')::boolean IS NOT TRUE
	ORDER BY tier LIMIT $3
) rows`

// WaveE14CRoomsTx reads one bounded page of an occurrence's open rooms in room
// id order.
func (Store) WaveE14CRoomsTx(ctx context.Context, query tx.Queryer, occurrenceID int64, period string, limit int) ([]appwavee14c.RoomRecord, error) {
	if query == nil || occurrenceID <= 0 || !validClaimPeriod(period) || limit < 1 || limit > appevents.MaxClaimsLimit {
		return nil, errInvalid
	}
	var raw string
	if err := query.QueryRow(ctx, selectWaveE14CRooms, occurrenceID, period, limit).Scan(&raw); err != nil {
		return nil, err
	}
	var rows []waveE14CRoomRow
	if err := json.Unmarshal([]byte(raw), &rows); err != nil {
		return nil, err
	}
	out := make([]appwavee14c.RoomRecord, 0, len(rows))
	for _, row := range rows {
		out = append(out, appwavee14c.RoomRecord{OwnerID: row.OwnerID, RoomID: row.RoomID, Body: json.RawMessage(row.Body)})
	}
	return out, nil
}

const selectWaveE14CRoom = `SELECT COALESCE((
	SELECT jsonb_build_object('owner_id',player_id,'room_id',tier,'body',award_body::text)
	FROM player_event_claims WHERE occurrence_id=$1 AND period=$2 AND tier=$3 LIMIT 1
),'{}'::jsonb)::text`

// WaveE14CRoomTx reads one room by its occurrence-scoped id.
func (Store) WaveE14CRoomTx(ctx context.Context, query tx.Queryer, occurrenceID int64, period string, roomID int64) (*appwavee14c.RoomRecord, error) {
	if query == nil || occurrenceID <= 0 || !validClaimPeriod(period) || roomID <= 0 {
		return nil, errInvalid
	}
	var raw string
	if err := query.QueryRow(ctx, selectWaveE14CRoom, occurrenceID, period, roomID).Scan(&raw); err != nil {
		return nil, err
	}
	var row waveE14CRoomRow
	if err := json.Unmarshal([]byte(raw), &row); err != nil {
		return nil, err
	}
	if row.OwnerID <= 0 || row.RoomID <= 0 {
		return nil, nil
	}
	return &appwavee14c.RoomRecord{OwnerID: row.OwnerID, RoomID: row.RoomID, Body: json.RawMessage(row.Body)}, nil
}

const selectWaveE14CPlayerRoom = `SELECT COALESCE((
	SELECT jsonb_build_object('owner_id',player_id,'room_id',tier,'body',award_body::text)
	FROM player_event_claims
	WHERE occurrence_id=$1 AND period=$2
		AND award_body->'members' @> to_jsonb($3::bigint)
		AND (award_body->>'finished')::boolean IS NOT TRUE
	ORDER BY tier LIMIT 1
),'{}'::jsonb)::text`

// WaveE14CPlayerRoomTx finds the room whose member list names the player. The
// JSONB containment predicate avoids scanning every room of the occurrence.
func (Store) WaveE14CPlayerRoomTx(ctx context.Context, query tx.Queryer, occurrenceID int64, period string, playerID int64) (*appwavee14c.RoomRecord, error) {
	if query == nil || occurrenceID <= 0 || !validClaimPeriod(period) || playerID <= 0 {
		return nil, errInvalid
	}
	var raw string
	if err := query.QueryRow(ctx, selectWaveE14CPlayerRoom, occurrenceID, period, playerID).Scan(&raw); err != nil {
		return nil, err
	}
	var row waveE14CRoomRow
	if err := json.Unmarshal([]byte(raw), &row); err != nil {
		return nil, err
	}
	if row.OwnerID <= 0 || row.RoomID <= 0 {
		return nil, nil
	}
	return &appwavee14c.RoomRecord{OwnerID: row.OwnerID, RoomID: row.RoomID, Body: json.RawMessage(row.Body)}, nil
}

const selectWaveE14CNextRoomID = `SELECT COALESCE(MAX(tier),0)+1 FROM player_event_claims WHERE occurrence_id=$1 AND period=$2`

// WaveE14CNextRoomIDTx allocates the next room id of one occurrence. It runs
// inside the caller's serializable transaction, so two creators cannot take
// the same id.
func (Store) WaveE14CNextRoomIDTx(ctx context.Context, query tx.Queryer, occurrenceID int64, period string) (int64, error) {
	if query == nil || occurrenceID <= 0 || !validClaimPeriod(period) {
		return 0, errInvalid
	}
	var next int64
	if err := query.QueryRow(ctx, selectWaveE14CNextRoomID, occurrenceID, period).Scan(&next); err != nil {
		return 0, err
	}
	if next <= 0 {
		return 0, errors.New("eventstore: room id overflow")
	}
	return next, nil
}

type waveE14CRankRow struct {
	PlayerID int64 `json:"player_id"`
	Rank     int64 `json:"rank"`
	Score    int64 `json:"score"`
}

const selectWaveE14CRank = `SELECT COALESCE(jsonb_agg(jsonb_build_object('player_id',player_id,'rank',rank,'score',score) ORDER BY rank),'[]'::jsonb)::text
FROM (
	SELECT player_id,score,ROW_NUMBER() OVER (ORDER BY score DESC,player_id ASC) AS rank
	FROM (
		SELECT player_id,MAX(tier) AS score FROM player_event_claims
		WHERE occurrence_id=$1 AND period=$2 GROUP BY player_id
	) latest
	ORDER BY score DESC,player_id ASC LIMIT $3
) ranked`

// WaveE14CRankTx reads one bounded top page of an occurrence's score or carry
// board. Ties order by ascending player id so a rerun reports the same standing.
func (Store) WaveE14CRankTx(ctx context.Context, query tx.Queryer, occurrenceID int64, period string, limit int) ([]appevents.RankEntry, error) {
	if query == nil || occurrenceID <= 0 || !validClaimPeriod(period) || limit < 1 || limit > appevents.MaxClaimsLimit {
		return nil, errInvalid
	}
	var raw string
	if err := query.QueryRow(ctx, selectWaveE14CRank, occurrenceID, period, limit).Scan(&raw); err != nil {
		return nil, err
	}
	var rows []waveE14CRankRow
	if err := json.Unmarshal([]byte(raw), &rows); err != nil {
		return nil, err
	}
	out := make([]appevents.RankEntry, 0, len(rows))
	for _, row := range rows {
		out = append(out, appevents.RankEntry{PlayerID: identity.PlayerID(row.PlayerID), Rank: row.Rank, Score: row.Score})
	}
	return out, nil
}

const selectWaveE14CPlayerRank = `SELECT COALESCE((
	SELECT rank FROM (
		SELECT player_id,ROW_NUMBER() OVER (ORDER BY score DESC,player_id ASC) AS rank
		FROM (
			SELECT player_id,MAX(tier) AS score FROM player_event_claims
			WHERE occurrence_id=$1 AND period=$2 GROUP BY player_id
		) latest
	) ranked WHERE player_id=$3
),0)`

// WaveE14CPlayerRankTx returns one player's exact rank on the whole board.
func (Store) WaveE14CPlayerRankTx(ctx context.Context, query tx.Queryer, occurrenceID int64, period string, playerID identity.PlayerID) (int64, error) {
	if query == nil || occurrenceID <= 0 || !validClaimPeriod(period) || !playerID.Valid() {
		return 0, errInvalid
	}
	var rank int64
	if err := query.QueryRow(ctx, selectWaveE14CPlayerRank, occurrenceID, period, int64(playerID)).Scan(&rank); err != nil {
		return 0, err
	}
	return rank, nil
}
