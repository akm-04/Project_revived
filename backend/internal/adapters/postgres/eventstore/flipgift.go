package eventstore

import (
	"context"
	"errors"
	"time"

	"gxb.local/backend/v2/internal/adapters/postgres/kernelstore"
	d "gxb.local/backend/v2/internal/domain/events/flipgift"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/tx"

	"github.com/jackc/pgx/v5"
)

// ReadFlipGiftStateTx reads one player's flip gift progress; absent is
// (empty, false) and writes no row.
func (Store) ReadFlipGiftStateTx(ctx context.Context, q tx.Queryer, occurrenceID int64, playerID identity.PlayerID) (d.State, bool, error) {
	if q == nil || occurrenceID <= 0 || !playerID.Valid() {
		return d.State{}, false, errInvalid
	}
	return readFlipGiftState(q.QueryRow(ctx,
		`SELECT flip_count,last_free_day,cat_claimed FROM event_flip_gift_state WHERE occurrence_id=$1 AND player_id=$2`,
		occurrenceID, int64(playerID)))
}

// LockFlipGiftStateTx inserts the empty progress on first play and locks the
// row FOR UPDATE, after the occurrence root 355 and before Character 400 and
// the i5 ranks 610+.
func (Store) LockFlipGiftStateTx(ctx context.Context, t tx.Tx, occurrenceID int64, playerID identity.PlayerID, initial d.State, at time.Time) (d.State, error) {
	if t == nil || occurrenceID <= 0 || !playerID.Valid() || at.IsZero() {
		return d.State{}, errInvalid
	}
	if _, err := t.Exec(ctx, `INSERT INTO event_flip_gift_state(occurrence_id,player_id,flip_count,last_free_day,cat_claimed,updated_at)
VALUES($1,$2,$3,$4,$5,$6) ON CONFLICT(occurrence_id,player_id)DO NOTHING`,
		occurrenceID, int64(playerID), initial.FlipCount, initial.LastFreeDay, initial.CatClaimed, at.UTC()); err != nil {
		return d.State{}, err
	}
	state, found, err := readFlipGiftState(t.QueryRow(ctx,
		`SELECT flip_count,last_free_day,cat_claimed FROM event_flip_gift_state WHERE occurrence_id=$1 AND player_id=$2 FOR UPDATE`,
		occurrenceID, int64(playerID)))
	if err != nil {
		return d.State{}, err
	}
	if !found {
		return d.State{}, errInvalid
	}
	return state, nil
}

// SaveFlipGiftStateTx upserts one player's progress.
func (Store) SaveFlipGiftStateTx(ctx context.Context, t tx.Tx, occurrenceID int64, playerID identity.PlayerID, state d.State, at time.Time) error {
	if t == nil || occurrenceID <= 0 || !playerID.Valid() || at.IsZero() {
		return errInvalid
	}
	tag, err := t.Exec(ctx, `INSERT INTO event_flip_gift_state(occurrence_id,player_id,flip_count,last_free_day,cat_claimed,updated_at)
VALUES($1,$2,$3,$4,$5,$6)
ON CONFLICT(occurrence_id,player_id)DO UPDATE SET flip_count=EXCLUDED.flip_count,last_free_day=EXCLUDED.last_free_day,
cat_claimed=EXCLUDED.cat_claimed,updated_at=EXCLUDED.updated_at`,
		occurrenceID, int64(playerID), state.FlipCount, state.LastFreeDay, state.CatClaimed, at.UTC())
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return errInvalid
	}
	return nil
}

// PurgeFlipGiftSettledTx deletes one bounded batch of progress rows whose
// occurrence settled before the cutoff (settle + 15 days).
func (Store) PurgeFlipGiftSettledTx(ctx context.Context, t tx.Tx, activityID int64, settledBefore time.Time, limit int) (int64, error) {
	if t == nil || activityID <= 0 || settledBefore.IsZero() {
		return 0, errInvalid
	}
	if limit < 1 || limit > 1000 {
		return 0, errInvalid
	}
	tag, err := t.Exec(ctx, `DELETE FROM event_flip_gift_state WHERE ctid IN (
SELECT state.ctid FROM event_flip_gift_state state
JOIN event_occurrences occurrence ON occurrence.id = state.occurrence_id
WHERE occurrence.activity_id = $1 AND occurrence.settled_at IS NOT NULL AND occurrence.settled_at < $2
ORDER BY occurrence.settled_at, state.occurrence_id
LIMIT $3)`, activityID, settledBefore.UTC(), limit)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

func readFlipGiftState(row pgx.Row) (d.State, bool, error) {
	var state d.State
	err := row.Scan(&state.FlipCount, &state.LastFreeDay, &state.CatClaimed)
	if errors.Is(err, kernelstore.ErrNoRows) {
		return d.State{}, false, nil
	}
	if err != nil {
		return d.State{}, false, err
	}
	return state, true, nil
}
