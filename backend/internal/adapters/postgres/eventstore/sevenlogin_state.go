package eventstore

import (
	"context"
	"errors"
	"time"

	"gxb.local/backend/v2/internal/adapters/postgres/kernelstore"
	d "gxb.local/backend/v2/internal/domain/events/sevenlogin"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/tx"

	"github.com/jackc/pgx/v5"
)

// ReadSevenLoginStateTx reads one player's login progress row; absent is
// (zero, false) and writes no row (D1 never advances on a MID 229 read).
func (Store) ReadSevenLoginStateTx(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrenceID int64) (d.State, bool, error) {
	if q == nil || !playerID.Valid() || occurrenceID <= 0 {
		return d.State{}, false, errInvalid
	}
	return readSevenLoginState(q.QueryRow(ctx, `SELECT login_days,last_login_day FROM event_sevenlogin_state WHERE occurrence_id=$1 AND player_id=$2`, occurrenceID, int64(playerID)))
}

// LoginDaysTx is the event family read of one occurrence's distinct login-day
// count; an absent row is zero and writes nothing.
func (s Store) LoginDaysTx(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrenceID int64) (int64, error) {
	state, found, err := s.ReadSevenLoginStateTx(ctx, q, playerID, occurrenceID)
	if err != nil || !found {
		return 0, err
	}
	return state.LoginDays, nil
}

// LockSevenLoginStateTx inserts the initial state on first login and locks the
// row FOR UPDATE at SevenLoginStateLockRank (359).
func (Store) LockSevenLoginStateTx(ctx context.Context, t tx.Tx, playerID identity.PlayerID, occurrenceID int64, initial d.State, at time.Time) (d.State, error) {
	if t == nil || !playerID.Valid() || occurrenceID <= 0 || at.IsZero() {
		return d.State{}, errInvalid
	}
	if err := initial.Validate(); err != nil {
		return d.State{}, err
	}
	if _, err := t.Exec(ctx, `INSERT INTO event_sevenlogin_state(occurrence_id,player_id,login_days,last_login_day,updated_at)VALUES($1,$2,$3,$4::date,$5) ON CONFLICT(occurrence_id,player_id)DO NOTHING`, occurrenceID, int64(playerID), initial.LoginDays, lvbuDayDate(initial.LastLoginDay), at.UTC()); err != nil {
		return d.State{}, err
	}
	state, found, err := readSevenLoginState(t.QueryRow(ctx, `SELECT login_days,last_login_day FROM event_sevenlogin_state WHERE occurrence_id=$1 AND player_id=$2 FOR UPDATE`, occurrenceID, int64(playerID)))
	if err != nil {
		return d.State{}, err
	}
	if !found {
		return d.State{}, d.ErrInvalid
	}
	return state, nil
}

// SaveSevenLoginStateTx upserts the login progress columns.
func (Store) SaveSevenLoginStateTx(ctx context.Context, t tx.Tx, playerID identity.PlayerID, occurrenceID int64, state d.State, at time.Time) error {
	if t == nil || !playerID.Valid() || occurrenceID <= 0 || at.IsZero() {
		return errInvalid
	}
	if err := state.Validate(); err != nil {
		return err
	}
	tag, err := t.Exec(ctx, `INSERT INTO event_sevenlogin_state(occurrence_id,player_id,login_days,last_login_day,updated_at)VALUES($1,$2,$3,$4::date,$5)
ON CONFLICT(occurrence_id,player_id)DO UPDATE SET login_days=EXCLUDED.login_days,last_login_day=EXCLUDED.last_login_day,updated_at=EXCLUDED.updated_at`, occurrenceID, int64(playerID), state.LoginDays, lvbuDayDate(state.LastLoginDay), at.UTC())
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return d.ErrInvalid
	}
	return nil
}

// PurgeSevenLoginSettledTx deletes one bounded batch of progress rows whose
// occurrence settled before the cutoff (EA-16 ruling 13, 15 days).
func (Store) PurgeSevenLoginSettledTx(ctx context.Context, t tx.Tx, settledBefore time.Time, limit int) (int64, error) {
	if t == nil || settledBefore.IsZero() {
		return 0, errInvalid
	}
	if limit < 1 || limit > 1000 {
		return 0, errInvalid
	}
	tag, err := t.Exec(ctx, `DELETE FROM event_sevenlogin_state WHERE ctid IN (
SELECT state.ctid FROM event_sevenlogin_state state
JOIN event_occurrences occurrence ON occurrence.id = state.occurrence_id
WHERE occurrence.settled_at IS NOT NULL AND occurrence.settled_at < $1
ORDER BY occurrence.settled_at, state.occurrence_id
LIMIT $2)`, settledBefore.UTC(), limit)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

func readSevenLoginState(row pgx.Row) (d.State, bool, error) {
	var loginDays int64
	var lastLoginDay time.Time
	err := row.Scan(&loginDays, &lastLoginDay)
	if errors.Is(err, kernelstore.ErrNoRows) {
		return d.State{}, false, nil
	}
	if err != nil {
		return d.State{}, false, err
	}
	state := d.State{LoginDays: loginDays, LastLoginDay: lvbuDayNumber(lastLoginDay)}
	if err := state.Validate(); err != nil {
		return d.State{}, false, err
	}
	return state, true, nil
}
