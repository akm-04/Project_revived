package eventstore

import (
	"context"
	"encoding/json"
	"time"

	d "gxb.local/backend/v2/internal/domain/events/lvbu"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/payload"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// LvbuRecordTable is the tournament record table (I11A_EVENT_LVBU_L3_V1 §2).
const LvbuRecordTable = "player_event_lvbu_record"

const lvbuRecordColumns = `record_id::text AS record_id,occurrence_id,player_id,created_at,wins,losses,dollars,rounds`

// InsertLvbuRecordTx writes one tournament run inside the caller transaction.
func (Store) InsertLvbuRecordTx(ctx context.Context, t tx.Tx, record d.Record) error {
	if t == nil || record.ID.IsZero() || record.OccurrenceID <= 0 || !record.PlayerID.Valid() || record.CreatedAt.IsZero() {
		return errInvalid
	}
	if record.Wins < 0 || record.Wins > d.TournamentWins || record.Losses < 0 || record.Losses > d.TournamentLosses || record.Dollars < 0 || len(record.Rounds) > d.TournamentRounds {
		return errInvalid
	}
	rounds, err := json.Marshal(record.Rounds)
	if err != nil {
		return err
	}
	tag, err := t.Exec(ctx, `INSERT INTO player_event_lvbu_record(record_id,occurrence_id,player_id,created_at,wins,losses,dollars,rounds)VALUES($1,$2,$3,$4,$5,$6,$7,$8::jsonb)`,
		record.ID.String(), record.OccurrenceID, int64(record.PlayerID), record.CreatedAt.UTC(), int16(record.Wins), int16(record.Losses), record.Dollars, string(rounds))
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return d.ErrUnavailable
	}
	return nil
}

// ReadLvbuRecordsTx lists one player's newest records of an occurrence.
func (Store) ReadLvbuRecordsTx(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrenceID int64, limit int) ([]d.Record, error) {
	if q == nil || !playerID.Valid() || occurrenceID <= 0 || limit < 1 || limit > d.TournamentRecordsKept {
		return nil, errInvalid
	}
	var raw string
	err := q.QueryRow(ctx, `SELECT COALESCE(jsonb_agg(row_to_json(record) ORDER BY record.created_at DESC, record.record_id DESC),'[]'::jsonb)::text FROM (SELECT `+lvbuRecordColumns+` FROM player_event_lvbu_record WHERE occurrence_id=$1 AND player_id=$2 ORDER BY created_at DESC, record_id DESC LIMIT $3) record`,
		occurrenceID, int64(playerID), limit).Scan(&raw)
	if err != nil {
		return nil, err
	}
	return decodeLvbuRecords(raw)
}

// ReadLvbuRecordTx reads one record the player owns; another player's record is
// absent, never a refusal that reveals it.
func (Store) ReadLvbuRecordTx(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, recordID ids.UUID) (d.Record, bool, error) {
	if q == nil || !playerID.Valid() || recordID.IsZero() {
		return d.Record{}, false, errInvalid
	}
	var raw string
	err := q.QueryRow(ctx, `SELECT COALESCE((SELECT row_to_json(record)::text FROM (SELECT `+lvbuRecordColumns+` FROM player_event_lvbu_record WHERE record_id=$1 AND player_id=$2) record),'null')`, recordID.String(), int64(playerID)).Scan(&raw)
	if err != nil {
		return d.Record{}, false, err
	}
	records, err := decodeLvbuRecords("[" + raw + "]")
	if err != nil {
		return d.Record{}, false, err
	}
	if len(records) == 0 || records[0].ID.IsZero() {
		return d.Record{}, false, nil
	}
	return records[0], true, nil
}

// LvbuLadderTx reads one occurrence's ranked rows for settlement, score above
// zero in score DESC, player id ASC order.
func (Store) LvbuLadderTx(ctx context.Context, q tx.Queryer, occurrenceID int64, limit int) ([]d.LadderRow, error) {
	if q == nil || occurrenceID <= 0 || limit < 1 || limit > d.TournamentRankLimit {
		return nil, errInvalid
	}
	var raw string
	err := q.QueryRow(ctx, `SELECT COALESCE(jsonb_agg(jsonb_build_object('player',player_id,'score',score) ORDER BY score DESC, player_id ASC),'[]'::jsonb)::text FROM (SELECT player_id,score FROM player_event_lvbu_state WHERE occurrence_id=$1 AND score>0 ORDER BY score DESC, player_id ASC LIMIT $2) ladder`,
		occurrenceID, limit).Scan(&raw)
	if err != nil {
		return nil, err
	}
	var rows []struct {
		Player identity.PlayerID `json:"player"`
		Score  int64             `json:"score"`
	}
	if err := json.Unmarshal([]byte(raw), &rows); err != nil {
		return nil, err
	}
	out := make([]d.LadderRow, 0, len(rows))
	for _, row := range rows {
		out = append(out, d.LadderRow{Player: row.Player, Score: row.Score})
	}
	return out, nil
}

// LvbuCandidatesTx returns the bounded rows nearest the player's score in both
// directions (score DESC below, score ASC above); the caller keeps the nearest
// ten not yet met. Rows still holding the starter team never set a team and
// are not candidates (owner ruling 2026-11-30); robots fill in for them.
func (Store) LvbuCandidatesTx(ctx context.Context, q tx.Queryer, occurrenceID int64, own identity.PlayerID, score int64, limit int, starterTeam []int64) ([]d.Candidate, error) {
	if q == nil || occurrenceID <= 0 || !own.Valid() || limit < 1 || limit > 4*d.TournamentOpponents || len(starterTeam) == 0 {
		return nil, errInvalid
	}
	starter, err := json.Marshal(starterTeam)
	if err != nil {
		return nil, err
	}
	var raw string
	err = q.QueryRow(ctx, `SELECT COALESCE(jsonb_agg(jsonb_build_object('player',player_id,'score',score,'payload',payload,'version',payload_version)),'[]'::jsonb)::text FROM ( (SELECT player_id,score,payload,payload_version FROM player_event_lvbu_state WHERE occurrence_id=$1 AND player_id<>$2 AND score<=$3 AND payload->'partner_ids'<>$5::jsonb ORDER BY score DESC, player_id ASC LIMIT $4) UNION ALL (SELECT player_id,score,payload,payload_version FROM player_event_lvbu_state WHERE occurrence_id=$1 AND player_id<>$2 AND score>$3 AND payload->'partner_ids'<>$5::jsonb ORDER BY score ASC, player_id ASC LIMIT $4) ) nearby`,
		occurrenceID, int64(own), score, limit, string(starter)).Scan(&raw)
	if err != nil {
		return nil, err
	}
	var rows []struct {
		Player  identity.PlayerID `json:"player"`
		Score   int64             `json:"score"`
		Payload json.RawMessage   `json:"payload"`
		Version int16             `json:"version"`
	}
	if err := json.Unmarshal([]byte(raw), &rows); err != nil {
		return nil, err
	}
	out := make([]d.Candidate, 0, len(rows))
	for _, row := range rows {
		var state d.State
		if err := payload.Decode(LvbuStateTable, row.Version, row.Payload, &state); err != nil {
			return nil, err
		}
		if err := state.Validate(); err != nil {
			return nil, err
		}
		out = append(out, d.Candidate{Player: row.Player, Score: row.Score, PartnerIDs: append([]int64(nil), state.PartnerIDs...)})
	}
	return out, nil
}

// LvbuSelfRankTx is one plus the players ranked ahead of (score, player).
func (Store) LvbuSelfRankTx(ctx context.Context, q tx.Queryer, occurrenceID int64, playerID identity.PlayerID, score int64) (int64, error) {
	if q == nil || occurrenceID <= 0 || !playerID.Valid() || score <= 0 {
		return 0, errInvalid
	}
	var ahead int64
	if err := q.QueryRow(ctx, `SELECT count(*) FROM player_event_lvbu_state WHERE occurrence_id=$1 AND (score>$2 OR (score=$2 AND player_id<$3))`, occurrenceID, score, int64(playerID)).Scan(&ahead); err != nil {
		return 0, err
	}
	return ahead + 1, nil
}

// PurgeLvbuRecordsSettledTx deletes one bounded batch of records whose
// occurrence settled before the cutoff, the same window as the state purge.
func (Store) PurgeLvbuRecordsSettledTx(ctx context.Context, t tx.Tx, settledBefore time.Time, limit int) (int64, error) {
	if t == nil || settledBefore.IsZero() {
		return 0, errInvalid
	}
	if limit < 1 || limit > 1000 {
		return 0, errInvalid
	}
	tag, err := t.Exec(ctx, `DELETE FROM player_event_lvbu_record WHERE ctid IN (SELECT record.ctid FROM player_event_lvbu_record record JOIN event_occurrences occurrence ON occurrence.id = record.occurrence_id WHERE occurrence.settled_at IS NOT NULL AND occurrence.settled_at < $1 ORDER BY occurrence.settled_at, record.occurrence_id LIMIT $2)`, settledBefore.UTC(), limit)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

func decodeLvbuRecords(raw string) ([]d.Record, error) {
	var rows []struct {
		ID           string            `json:"record_id"`
		OccurrenceID int64             `json:"occurrence_id"`
		PlayerID     identity.PlayerID `json:"player_id"`
		CreatedAt    time.Time         `json:"created_at"`
		Wins         int64             `json:"wins"`
		Losses       int64             `json:"losses"`
		Dollars      int64             `json:"dollars"`
		Rounds       []d.Round         `json:"rounds"`
	}
	if err := json.Unmarshal([]byte(raw), &rows); err != nil {
		return nil, err
	}
	out := make([]d.Record, 0, len(rows))
	for _, row := range rows {
		if row.ID == "" || row.ID == "null" {
			continue
		}
		identifier, err := ids.ParseUUID(row.ID)
		if err != nil {
			return nil, err
		}
		out = append(out, d.Record{ID: identifier, OccurrenceID: row.OccurrenceID, PlayerID: row.PlayerID, CreatedAt: row.CreatedAt,
			Wins: row.Wins, Losses: row.Losses, Dollars: row.Dollars, Rounds: row.Rounds})
	}
	return out, nil
}
