package eventstore

import (
	"context"
	"errors"
	"time"

	"gxb.local/backend/v2/internal/adapters/postgres/kernelstore"
	d "gxb.local/backend/v2/internal/domain/events/newdate"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/tx"

	"github.com/jackc/pgx/v5"
)

// ReadNewDateStateTx reads one player's dating progress row; absent is
// (zero, false) and writes no row (EVENTS_DISPLAY_SAFETY_V1).
func (Store) ReadNewDateStateTx(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrenceID int64) (d.State, bool, error) {
	if q == nil || !playerID.Valid() || occurrenceID <= 0 {
		return d.State{}, false, errInvalid
	}
	return readNewDateState(q.QueryRow(ctx, `SELECT hero_id,dating_day,last_claim_day FROM event_newdate_state WHERE player_id=$1 AND occurrence_id=$2`, int64(playerID), occurrenceID))
}

// LockNewDateStateTx inserts the initial state on first use and locks the row
// FOR UPDATE at NewDateStateLockRank (369, after the occurrence 355 and the
// earlier child states, before Character 400 and i5 610+).
func (Store) LockNewDateStateTx(ctx context.Context, t tx.Tx, playerID identity.PlayerID, occurrenceID int64, initial d.State, at time.Time) (d.State, error) {
	if t == nil || !playerID.Valid() || occurrenceID <= 0 || at.IsZero() {
		return d.State{}, errInvalid
	}
	if err := initial.Validate(); err != nil {
		return d.State{}, err
	}
	if _, err := t.Exec(ctx, `INSERT INTO event_newdate_state(player_id,occurrence_id,hero_id,dating_day,last_claim_day,updated_at)VALUES($1,$2,$3,$4,$5::date,$6) ON CONFLICT(player_id,occurrence_id)DO NOTHING`, int64(playerID), occurrenceID, initial.HeroID, initial.DatingDay, lvbuDayDate(initial.LastClaimDay), at.UTC()); err != nil {
		return d.State{}, err
	}
	state, found, err := readNewDateState(t.QueryRow(ctx, `SELECT hero_id,dating_day,last_claim_day FROM event_newdate_state WHERE player_id=$1 AND occurrence_id=$2 FOR UPDATE`, int64(playerID), occurrenceID))
	if err != nil {
		return d.State{}, err
	}
	if !found {
		return d.State{}, d.ErrInvalid
	}
	return state, nil
}

// SaveNewDateStateTx upserts the dating progress columns.
func (Store) SaveNewDateStateTx(ctx context.Context, t tx.Tx, playerID identity.PlayerID, occurrenceID int64, state d.State, at time.Time) error {
	if t == nil || !playerID.Valid() || occurrenceID <= 0 || at.IsZero() {
		return errInvalid
	}
	if err := state.Validate(); err != nil {
		return err
	}
	tag, err := t.Exec(ctx, `INSERT INTO event_newdate_state(player_id,occurrence_id,hero_id,dating_day,last_claim_day,updated_at)VALUES($1,$2,$3,$4,$5::date,$6)
ON CONFLICT(player_id,occurrence_id)DO UPDATE SET hero_id=EXCLUDED.hero_id,dating_day=EXCLUDED.dating_day,last_claim_day=EXCLUDED.last_claim_day,updated_at=EXCLUDED.updated_at`, int64(playerID), occurrenceID, state.HeroID, state.DatingDay, lvbuDayDate(state.LastClaimDay), at.UTC())
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return d.ErrInvalid
	}
	return nil
}

// PurgeNewDateSettledTx deletes one bounded batch of state rows whose
// occurrence settled before the cutoff (EA-16 ruling 13, 15 days).
func (Store) PurgeNewDateSettledTx(ctx context.Context, t tx.Tx, settledBefore time.Time, limit int) (int64, error) {
	if t == nil || settledBefore.IsZero() {
		return 0, errInvalid
	}
	if limit < 1 || limit > 1000 {
		return 0, errInvalid
	}
	tag, err := t.Exec(ctx, `DELETE FROM event_newdate_state WHERE ctid IN (
SELECT state.ctid FROM event_newdate_state state
JOIN event_occurrences occurrence ON occurrence.id = state.occurrence_id
WHERE occurrence.settled_at IS NOT NULL AND occurrence.settled_at < $1
ORDER BY occurrence.settled_at, state.occurrence_id
LIMIT $2)`, settledBefore.UTC(), limit)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

func readNewDateState(row pgx.Row) (d.State, bool, error) {
	var state d.State
	var lastClaimDay time.Time
	err := row.Scan(&state.HeroID, &state.DatingDay, &lastClaimDay)
	if errors.Is(err, kernelstore.ErrNoRows) {
		return d.State{}, false, nil
	}
	if err != nil {
		return d.State{}, false, err
	}
	state.LastClaimDay = lvbuDayNumber(lastClaimDay)
	if err := state.Validate(); err != nil {
		return d.State{}, false, err
	}
	return state, true, nil
}
