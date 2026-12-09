package eventstore

import (
	"context"
	"errors"
	"time"

	"gxb.local/backend/v2/internal/adapters/postgres/kernelstore"
	d "gxb.local/backend/v2/internal/domain/events/anniversarygacha"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/tx"

	"github.com/jackc/pgx/v5"
)

// ReadAnniversaryGachaStateTx reads one player's event 1187 progress; absent is
// (empty, false) and writes no row.
func (Store) ReadAnniversaryGachaStateTx(ctx context.Context, q tx.Queryer, occurrenceID int64, playerID identity.PlayerID) (d.State, bool, error) {
	if q == nil || occurrenceID <= 0 || !playerID.Valid() {
		return d.State{}, false, errInvalid
	}
	return readAnniversaryGachaState(q.QueryRow(ctx,
		`SELECT draws,gifts_claimed FROM event_anniversary_gacha_state WHERE occurrence_id=$1 AND player_id=$2`,
		occurrenceID, int64(playerID)))
}

// LockAnniversaryGachaStateTx inserts the empty progress on first play and
// locks the row FOR UPDATE, after the occurrence root 355 and before the i5
// ranks 610+.
func (Store) LockAnniversaryGachaStateTx(ctx context.Context, t tx.Tx, occurrenceID int64, playerID identity.PlayerID, initial d.State, at time.Time) (d.State, error) {
	if t == nil || occurrenceID <= 0 || !playerID.Valid() || at.IsZero() {
		return d.State{}, errInvalid
	}
	if _, err := t.Exec(ctx, `INSERT INTO event_anniversary_gacha_state(occurrence_id,player_id,draws,gifts_claimed,updated_at)
VALUES($1,$2,$3,$4,$5) ON CONFLICT(occurrence_id,player_id)DO NOTHING`,
		occurrenceID, int64(playerID), initial.Draws, initial.Claimed, at.UTC()); err != nil {
		return d.State{}, err
	}
	state, found, err := readAnniversaryGachaState(t.QueryRow(ctx,
		`SELECT draws,gifts_claimed FROM event_anniversary_gacha_state WHERE occurrence_id=$1 AND player_id=$2 FOR UPDATE`,
		occurrenceID, int64(playerID)))
	if err != nil {
		return d.State{}, err
	}
	if !found {
		return d.State{}, errInvalid
	}
	return state, nil
}

// SaveAnniversaryGachaStateTx upserts one player's progress.
func (Store) SaveAnniversaryGachaStateTx(ctx context.Context, t tx.Tx, occurrenceID int64, playerID identity.PlayerID, state d.State, at time.Time) error {
	if t == nil || occurrenceID <= 0 || !playerID.Valid() || at.IsZero() {
		return errInvalid
	}
	tag, err := t.Exec(ctx, `INSERT INTO event_anniversary_gacha_state(occurrence_id,player_id,draws,gifts_claimed,updated_at)
VALUES($1,$2,$3,$4,$5)
ON CONFLICT(occurrence_id,player_id)DO UPDATE SET draws=EXCLUDED.draws,gifts_claimed=EXCLUDED.gifts_claimed,
updated_at=EXCLUDED.updated_at`,
		occurrenceID, int64(playerID), state.Draws, state.Claimed, at.UTC())
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return errInvalid
	}
	return nil
}

// PurgeAnniversaryGachaSettledTx deletes one bounded batch of progress rows
// whose occurrence settled before the cutoff (settle + 15 days).
func (Store) PurgeAnniversaryGachaSettledTx(ctx context.Context, t tx.Tx, settledBefore time.Time, limit int) (int64, error) {
	if t == nil || settledBefore.IsZero() {
		return 0, errInvalid
	}
	if limit < 1 || limit > 1000 {
		return 0, errInvalid
	}
	tag, err := t.Exec(ctx, `DELETE FROM event_anniversary_gacha_state WHERE ctid IN (
SELECT state.ctid FROM event_anniversary_gacha_state state
JOIN event_occurrences occurrence ON occurrence.id = state.occurrence_id
WHERE occurrence.activity_id = $1 AND occurrence.settled_at IS NOT NULL AND occurrence.settled_at < $2
ORDER BY occurrence.settled_at, state.occurrence_id
LIMIT $3)`, d.ActivityID, settledBefore.UTC(), limit)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

func readAnniversaryGachaState(row pgx.Row) (d.State, bool, error) {
	var state d.State
	err := row.Scan(&state.Draws, &state.Claimed)
	if errors.Is(err, kernelstore.ErrNoRows) {
		return d.State{}, false, nil
	}
	if err != nil {
		return d.State{}, false, err
	}
	return state, true, nil
}
