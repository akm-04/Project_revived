package eventstore

import (
	"context"
	"errors"
	"time"

	"gxb.local/backend/v2/internal/adapters/postgres/kernelstore"
	d "gxb.local/backend/v2/internal/domain/events/lvbu"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/payload"
	"gxb.local/backend/v2/internal/foundation/tx"

	"github.com/jackc/pgx/v5"
)

// LvbuStateTable is the payload table name the codec binds.
const LvbuStateTable = "player_event_lvbu_state"

// ReadLvbuStateTx reads one player's progress row; absent is (zero, 0, false).
func (Store) ReadLvbuStateTx(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrenceID int64) (d.State, int64, bool, error) {
	if q == nil || !playerID.Valid() || occurrenceID <= 0 {
		return d.State{}, 0, false, errInvalid
	}
	return readLvbuState(q.QueryRow(ctx, `SELECT reset_day,score,payload,payload_version FROM player_event_lvbu_state WHERE player_id=$1 AND occurrence_id=$2`, int64(playerID), occurrenceID))
}

// LockLvbuStateTx inserts the initial state on first play and locks the row
// FOR UPDATE at LvbuStateLockRank (360).
func (Store) LockLvbuStateTx(ctx context.Context, t tx.Tx, playerID identity.PlayerID, occurrenceID int64, initial d.State, at time.Time) (d.State, int64, error) {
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
	if _, err = t.Exec(ctx, `INSERT INTO player_event_lvbu_state(player_id,occurrence_id,reset_day,score,payload,payload_version,updated_at)VALUES($1,$2,$3::date,0,$4::jsonb,$5,$6) ON CONFLICT(player_id,occurrence_id)DO NOTHING`, int64(playerID), occurrenceID, lvbuDayDate(initial.ResetDay), string(body), version, at.UTC()); err != nil {
		return d.State{}, 0, err
	}
	state, score, found, err := readLvbuState(t.QueryRow(ctx, `SELECT reset_day,score,payload,payload_version FROM player_event_lvbu_state WHERE player_id=$1 AND occurrence_id=$2 FOR UPDATE`, int64(playerID), occurrenceID))
	if err != nil {
		return d.State{}, 0, err
	}
	if !found {
		return d.State{}, 0, d.ErrUnavailable
	}
	return state, score, nil
}

// SaveLvbuStateTx upserts the payload and the ladder score.
func (Store) SaveLvbuStateTx(ctx context.Context, t tx.Tx, playerID identity.PlayerID, occurrenceID int64, state d.State, score int64, at time.Time) error {
	if t == nil || !playerID.Valid() || occurrenceID <= 0 || at.IsZero() || score < 0 {
		return errInvalid
	}
	if err := state.Validate(); err != nil {
		return err
	}
	body, version, err := payload.Encode(state)
	if err != nil {
		return err
	}
	tag, err := t.Exec(ctx, `INSERT INTO player_event_lvbu_state(player_id,occurrence_id,reset_day,score,payload,payload_version,updated_at)VALUES($1,$2,$3::date,$4,$5::jsonb,$6,$7)
ON CONFLICT(player_id,occurrence_id)DO UPDATE SET reset_day=EXCLUDED.reset_day,score=EXCLUDED.score,payload=EXCLUDED.payload,payload_version=EXCLUDED.payload_version,updated_at=EXCLUDED.updated_at`, int64(playerID), occurrenceID, lvbuDayDate(state.ResetDay), score, string(body), version, at.UTC())
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return d.ErrUnavailable
	}
	return nil
}

// PurgeLvbuSettledTx deletes one bounded batch of progress rows whose
// occurrence settled before the cutoff (EA-16 ruling 13, 15 days).
func (Store) PurgeLvbuSettledTx(ctx context.Context, t tx.Tx, settledBefore time.Time, limit int) (int64, error) {
	if t == nil || settledBefore.IsZero() {
		return 0, errInvalid
	}
	if limit < 1 || limit > 1000 {
		return 0, errInvalid
	}
	tag, err := t.Exec(ctx, `DELETE FROM player_event_lvbu_state WHERE ctid IN (
SELECT state.ctid FROM player_event_lvbu_state state
JOIN event_occurrences occurrence ON occurrence.id = state.occurrence_id
WHERE occurrence.settled_at IS NOT NULL AND occurrence.settled_at < $1
ORDER BY occurrence.settled_at, state.occurrence_id
LIMIT $2)`, settledBefore.UTC(), limit)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

func readLvbuState(row pgx.Row) (d.State, int64, bool, error) {
	var resetDay time.Time
	var score int64
	var body []byte
	var version int16
	err := row.Scan(&resetDay, &score, &body, &version)
	if errors.Is(err, kernelstore.ErrNoRows) {
		return d.State{}, 0, false, nil
	}
	if err != nil {
		return d.State{}, 0, false, err
	}
	var state d.State
	if err := payload.Decode(LvbuStateTable, version, body, &state); err != nil {
		return d.State{}, 0, false, err
	}
	state.ResetDay = lvbuDayNumber(resetDay)
	if err := state.Validate(); err != nil {
		return d.State{}, 0, false, err
	}
	return state, score, true, nil
}

// lvbuDayDate renders a game day as its GMT+8 calendar date.
func lvbuDayDate(day int64) string {
	return time.Unix(day*86400, 0).UTC().Format("2006-01-02")
}

// lvbuDayNumber reads a date column back into the 05:00 GMT+8 game day.
func lvbuDayNumber(date time.Time) int64 {
	return date.UTC().Unix() / 86400
}
