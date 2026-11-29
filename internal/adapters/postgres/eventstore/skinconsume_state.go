package eventstore

import (
	"context"
	"errors"
	"time"

	"gxb.local/backend/v2/internal/adapters/postgres/kernelstore"
	d "gxb.local/backend/v2/internal/domain/events/skinconsume"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/payload"
	"gxb.local/backend/v2/internal/foundation/tx"

	"github.com/jackc/pgx/v5"
)

// SkinconsumeStateTable is the payload table name the codec binds.
const SkinconsumeStateTable = "player_event_skinconsume_state"

// ReadSkinconsumeStateTx reads one player's purchase flags; absent is
// (zero, false) and writes no row (EVENTS_DISPLAY_SAFETY_V1).
func (Store) ReadSkinconsumeStateTx(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrenceID int64) (d.State, bool, error) {
	if q == nil || !playerID.Valid() || occurrenceID <= 0 {
		return d.State{}, false, errInvalid
	}
	return readSkinconsumeState(q.QueryRow(ctx, `SELECT payload,payload_version FROM player_event_skinconsume_state WHERE player_id=$1 AND occurrence_id=$2`, int64(playerID), occurrenceID))
}

// LockSkinconsumeStateTx inserts the initial flags on first purchase and locks
// the row FOR UPDATE at SkinconsumeStateLockRank (356, the free band
// EVENTS_LOCKRANK_EA18_V1 leaves between the occurrence 355 and Character 400).
func (Store) LockSkinconsumeStateTx(ctx context.Context, t tx.Tx, playerID identity.PlayerID, occurrenceID int64, initial d.State, at time.Time) (d.State, error) {
	if t == nil || !playerID.Valid() || occurrenceID <= 0 || at.IsZero() {
		return d.State{}, errInvalid
	}
	if err := initial.Validate(); err != nil {
		return d.State{}, err
	}
	body, version, err := payload.Encode(initial)
	if err != nil {
		return d.State{}, err
	}
	if _, err = t.Exec(ctx, `INSERT INTO player_event_skinconsume_state(player_id,occurrence_id,payload,payload_version,updated_at)VALUES($1,$2,$3::jsonb,$4,$5) ON CONFLICT(player_id,occurrence_id)DO NOTHING`, int64(playerID), occurrenceID, string(body), version, at.UTC()); err != nil {
		return d.State{}, err
	}
	state, found, err := readSkinconsumeState(t.QueryRow(ctx, `SELECT payload,payload_version FROM player_event_skinconsume_state WHERE player_id=$1 AND occurrence_id=$2 FOR UPDATE`, int64(playerID), occurrenceID))
	if err != nil {
		return d.State{}, err
	}
	if !found {
		return d.State{}, d.ErrInvalid
	}
	return state, nil
}

// SaveSkinconsumeStateTx upserts the purchase flags.
func (Store) SaveSkinconsumeStateTx(ctx context.Context, t tx.Tx, playerID identity.PlayerID, occurrenceID int64, state d.State, at time.Time) error {
	if t == nil || !playerID.Valid() || occurrenceID <= 0 || at.IsZero() {
		return errInvalid
	}
	if err := state.Validate(); err != nil {
		return err
	}
	body, version, err := payload.Encode(state)
	if err != nil {
		return err
	}
	tag, err := t.Exec(ctx, `INSERT INTO player_event_skinconsume_state(player_id,occurrence_id,payload,payload_version,updated_at)VALUES($1,$2,$3::jsonb,$4,$5)
ON CONFLICT(player_id,occurrence_id)DO UPDATE SET payload=EXCLUDED.payload,payload_version=EXCLUDED.payload_version,updated_at=EXCLUDED.updated_at`, int64(playerID), occurrenceID, string(body), version, at.UTC())
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return d.ErrInvalid
	}
	return nil
}

// PurgeSkinconsumeSettledTx deletes one bounded batch of purchase rows whose
// occurrence settled before the cutoff (EA-16 ruling 13, 15 days).
func (Store) PurgeSkinconsumeSettledTx(ctx context.Context, t tx.Tx, settledBefore time.Time, limit int) (int64, error) {
	if t == nil || settledBefore.IsZero() {
		return 0, errInvalid
	}
	if limit < 1 || limit > 1000 {
		return 0, errInvalid
	}
	tag, err := t.Exec(ctx, `DELETE FROM player_event_skinconsume_state WHERE ctid IN (
SELECT state.ctid FROM player_event_skinconsume_state state
JOIN event_occurrences occurrence ON occurrence.id = state.occurrence_id
WHERE occurrence.settled_at IS NOT NULL AND occurrence.settled_at < $1
ORDER BY occurrence.settled_at, state.occurrence_id
LIMIT $2)`, settledBefore.UTC(), limit)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

func readSkinconsumeState(row pgx.Row) (d.State, bool, error) {
	var body []byte
	var version int16
	err := row.Scan(&body, &version)
	if errors.Is(err, kernelstore.ErrNoRows) {
		return d.State{}, false, nil
	}
	if err != nil {
		return d.State{}, false, err
	}
	var state d.State
	if err := payload.Decode(SkinconsumeStateTable, version, body, &state); err != nil {
		return d.State{}, false, err
	}
	if err := state.Validate(); err != nil {
		return d.State{}, false, err
	}
	return state, true, nil
}
