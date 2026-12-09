package eventstore

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"gxb.local/backend/v2/internal/adapters/postgres/kernelstore"
	d "gxb.local/backend/v2/internal/domain/events/petgift"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/tx"

	"github.com/jackc/pgx/v5"
)

// ReadPetgiftStateTx reads one player's purchase counts; absent is
// (zero, false) and writes no row (EVENTS_DISPLAY_SAFETY_V1).
func (Store) ReadPetgiftStateTx(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrenceID int64) (d.State, bool, error) {
	if q == nil || !playerID.Valid() || occurrenceID <= 0 {
		return d.State{}, false, errInvalid
	}
	return readPetgiftState(q.QueryRow(ctx, `SELECT counts FROM event_petgift_state WHERE occurrence_id=$1 AND player_id=$2`, occurrenceID, int64(playerID)))
}

// LockPetgiftStateTx inserts the initial counts on first purchase and locks the
// row FOR UPDATE at PetGiftStateLockRank (365, after the occurrence 355 and the
// earlier child states, before Character 400 and i5 610+).
func (Store) LockPetgiftStateTx(ctx context.Context, t tx.Tx, playerID identity.PlayerID, occurrenceID int64, initial d.State, at time.Time) (d.State, error) {
	if t == nil || !playerID.Valid() || occurrenceID <= 0 || at.IsZero() {
		return d.State{}, errInvalid
	}
	counts, err := petgiftCountsJSON(initial)
	if err != nil {
		return d.State{}, err
	}
	if _, err = t.Exec(ctx, `INSERT INTO event_petgift_state(occurrence_id,player_id,counts,updated_at)VALUES($1,$2,$3::jsonb,$4) ON CONFLICT(occurrence_id,player_id)DO NOTHING`, occurrenceID, int64(playerID), string(counts), at.UTC()); err != nil {
		return d.State{}, err
	}
	state, found, err := readPetgiftState(t.QueryRow(ctx, `SELECT counts FROM event_petgift_state WHERE occurrence_id=$1 AND player_id=$2 FOR UPDATE`, occurrenceID, int64(playerID)))
	if err != nil {
		return d.State{}, err
	}
	if !found {
		return d.State{}, d.ErrInvalid
	}
	return state, nil
}

// SavePetgiftStateTx upserts the purchase counts.
func (Store) SavePetgiftStateTx(ctx context.Context, t tx.Tx, playerID identity.PlayerID, occurrenceID int64, state d.State, at time.Time) error {
	if t == nil || !playerID.Valid() || occurrenceID <= 0 || at.IsZero() {
		return errInvalid
	}
	counts, err := petgiftCountsJSON(state)
	if err != nil {
		return err
	}
	tag, err := t.Exec(ctx, `INSERT INTO event_petgift_state(occurrence_id,player_id,counts,updated_at)VALUES($1,$2,$3::jsonb,$4)
ON CONFLICT(occurrence_id,player_id)DO UPDATE SET counts=EXCLUDED.counts,updated_at=EXCLUDED.updated_at`, occurrenceID, int64(playerID), string(counts), at.UTC())
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return d.ErrInvalid
	}
	return nil
}

// PurgePetgiftSettledTx deletes one bounded batch of purchase rows whose
// occurrence settled before the cutoff (EA-16 ruling 13, 15 days).
func (Store) PurgePetgiftSettledTx(ctx context.Context, t tx.Tx, settledBefore time.Time, limit int) (int64, error) {
	if t == nil || settledBefore.IsZero() {
		return 0, errInvalid
	}
	if limit < 1 || limit > 1000 {
		return 0, errInvalid
	}
	tag, err := t.Exec(ctx, `DELETE FROM event_petgift_state WHERE ctid IN (
SELECT state.ctid FROM event_petgift_state state
JOIN event_occurrences occurrence ON occurrence.id = state.occurrence_id
WHERE occurrence.settled_at IS NOT NULL AND occurrence.settled_at < $1
ORDER BY occurrence.settled_at, state.occurrence_id
LIMIT $2)`, settledBefore.UTC(), limit)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

func readPetgiftState(row pgx.Row) (d.State, bool, error) {
	var counts []byte
	err := row.Scan(&counts)
	if errors.Is(err, kernelstore.ErrNoRows) {
		return d.State{}, false, nil
	}
	if err != nil {
		return d.State{}, false, err
	}
	var state d.State
	if err := json.Unmarshal(counts, &state.Counts); err != nil {
		return d.State{}, false, err
	}
	if err := state.Validate(); err != nil {
		return d.State{}, false, err
	}
	return state, true, nil
}

func petgiftCountsJSON(state d.State) ([]byte, error) {
	if err := state.Validate(); err != nil {
		return nil, err
	}
	return json.Marshal(state.Counts)
}
