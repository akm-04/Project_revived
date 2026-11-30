package eventstore

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"gxb.local/backend/v2/internal/adapters/postgres/kernelstore"
	d "gxb.local/backend/v2/internal/domain/events/zhuge"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/payload"
	"gxb.local/backend/v2/internal/foundation/tx"

	"github.com/jackc/pgx/v5"
)

// ZhugeStateTable is the payload table name the codec binds.
const ZhugeStateTable = "player_event_zhuge_state"

// ReadZhugeStateTx reads one player's progress row; absent is (zero, 0, false).
func (Store) ReadZhugeStateTx(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrenceID int64) (d.State, int64, bool, error) {
	if q == nil || !playerID.Valid() || occurrenceID <= 0 {
		return d.State{}, 0, false, errInvalid
	}
	return readZhugeState(q.QueryRow(ctx, `SELECT reset_day,least_use_cost,payload,payload_version FROM player_event_zhuge_state WHERE player_id=$1 AND occurrence_id=$2`, int64(playerID), occurrenceID))
}

// LockZhugeStateTx inserts the initial state on first play and locks the row
// FOR UPDATE at ZhugeStateLockRank (357).
func (Store) LockZhugeStateTx(ctx context.Context, t tx.Tx, playerID identity.PlayerID, occurrenceID int64, initial d.State, at time.Time) (d.State, int64, error) {
	if t == nil || !playerID.Valid() || occurrenceID <= 0 || at.IsZero() {
		return d.State{}, 0, errInvalid
	}
	if err := initial.Validate(); err != nil {
		return d.State{}, 0, err
	}
	body, version, err := payload.Encode(initial)
	if err != nil {
		return d.State{}, 0, err
	}
	if _, err = t.Exec(ctx, `INSERT INTO player_event_zhuge_state(player_id,occurrence_id,reset_day,least_use_cost,payload,payload_version,updated_at)VALUES($1,$2,$3::date,$4,$5::jsonb,$6,$7) ON CONFLICT(player_id,occurrence_id)DO NOTHING`, int64(playerID), occurrenceID, lvbuDayDate(initial.ResetDay), initial.Base.LeastUseCost, string(body), version, at.UTC()); err != nil {
		return d.State{}, 0, err
	}
	state, least, found, err := readZhugeState(t.QueryRow(ctx, `SELECT reset_day,least_use_cost,payload,payload_version FROM player_event_zhuge_state WHERE player_id=$1 AND occurrence_id=$2 FOR UPDATE`, int64(playerID), occurrenceID))
	if err != nil {
		return d.State{}, 0, err
	}
	if !found {
		return d.State{}, 0, d.ErrUnavailable
	}
	return state, least, nil
}

// SaveZhugeStateTx upserts the payload and the least-use-cost column.
func (Store) SaveZhugeStateTx(ctx context.Context, t tx.Tx, playerID identity.PlayerID, occurrenceID int64, state d.State, least int64, at time.Time) error {
	if t == nil || !playerID.Valid() || occurrenceID <= 0 || at.IsZero() || least < 0 {
		return errInvalid
	}
	if err := state.Validate(); err != nil {
		return err
	}
	body, version, err := payload.Encode(state)
	if err != nil {
		return err
	}
	tag, err := t.Exec(ctx, `INSERT INTO player_event_zhuge_state(player_id,occurrence_id,reset_day,least_use_cost,payload,payload_version,updated_at)VALUES($1,$2,$3::date,$4,$5::jsonb,$6,$7)
ON CONFLICT(player_id,occurrence_id)DO UPDATE SET reset_day=EXCLUDED.reset_day,least_use_cost=EXCLUDED.least_use_cost,payload=EXCLUDED.payload,payload_version=EXCLUDED.payload_version,updated_at=EXCLUDED.updated_at`, int64(playerID), occurrenceID, lvbuDayDate(state.ResetDay), least, string(body), version, at.UTC())
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return d.ErrUnavailable
	}
	return nil
}

// PurgeZhugeSettledTx deletes one bounded batch of progress rows whose
// occurrence settled before the cutoff (EA-16 ruling 13, 15 days).
func (Store) PurgeZhugeSettledTx(ctx context.Context, t tx.Tx, settledBefore time.Time, limit int) (int64, error) {
	if t == nil || settledBefore.IsZero() {
		return 0, errInvalid
	}
	if limit < 1 || limit > 1000 {
		return 0, errInvalid
	}
	tag, err := t.Exec(ctx, `DELETE FROM player_event_zhuge_state WHERE ctid IN (
SELECT state.ctid FROM player_event_zhuge_state state
JOIN event_occurrences occurrence ON occurrence.id = state.occurrence_id
WHERE occurrence.settled_at IS NOT NULL AND occurrence.settled_at < $1
ORDER BY occurrence.settled_at, state.occurrence_id
LIMIT $2)`, settledBefore.UTC(), limit)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

// ZhugeLadderTx reads the bounded 2200 rank: least stamina first among the
// players who finished a run in this occurrence.
func (Store) ZhugeLadderTx(ctx context.Context, q tx.Queryer, occurrenceID int64, limit int) ([]d.LadderRow, error) {
	if q == nil || occurrenceID <= 0 || limit < 1 || limit > 200 {
		return nil, errInvalid
	}
	var raw string
	if err := q.QueryRow(ctx, `SELECT COALESCE(jsonb_agg(jsonb_build_object('player',player_id,'least',least_use_cost)),'[]'::jsonb)::text FROM (SELECT player_id,least_use_cost FROM player_event_zhuge_state WHERE occurrence_id=$1 AND least_use_cost>0 ORDER BY least_use_cost,player_id LIMIT $2) ranked`, occurrenceID, limit).Scan(&raw); err != nil {
		return nil, err
	}
	var rows []struct {
		Player identity.PlayerID `json:"player"`
		Least  int64             `json:"least"`
	}
	if err := json.Unmarshal([]byte(raw), &rows); err != nil {
		return nil, err
	}
	out := make([]d.LadderRow, 0, len(rows))
	for _, row := range rows {
		out = append(out, d.LadderRow{Player: row.Player, Least: row.Least})
	}
	return out, nil
}

func readZhugeState(row pgx.Row) (d.State, int64, bool, error) {
	var resetDay time.Time
	var least int64
	var body []byte
	var version int16
	err := row.Scan(&resetDay, &least, &body, &version)
	if errors.Is(err, kernelstore.ErrNoRows) {
		return d.State{}, 0, false, nil
	}
	if err != nil {
		return d.State{}, 0, false, err
	}
	var state d.State
	if err := payload.Decode(ZhugeStateTable, version, body, &state); err != nil {
		return d.State{}, 0, false, err
	}
	state.ResetDay = lvbuDayNumber(resetDay)
	if err := state.Validate(); err != nil {
		return d.State{}, 0, false, err
	}
	return state, least, true, nil
}
