package eventstore

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"gxb.local/backend/v2/internal/adapters/postgres/kernelstore"
	d "gxb.local/backend/v2/internal/domain/events/solarwheel"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/tx"

	"github.com/jackc/pgx/v5"
)

// ReadSolarWheelStateTx reads one player's event 1100 progress; absent is
// (empty, false) and writes no row.
func (Store) ReadSolarWheelStateTx(ctx context.Context, q tx.Queryer, occurrenceID int64, playerID identity.PlayerID) (d.State, bool, error) {
	if q == nil || occurrenceID <= 0 || !playerID.Valid() {
		return d.State{}, false, errInvalid
	}
	return readSolarWheelState(q.QueryRow(ctx,
		`SELECT normal_luck,super_count,score,last_free_day,exchange_counts FROM event_solarwheel_state WHERE occurrence_id=$1 AND player_id=$2`,
		occurrenceID, int64(playerID)))
}

// LockSolarWheelStateTx inserts the empty progress on first play and locks the
// row FOR UPDATE at SolarWheelStateLockRank (366), after the occurrence root
// and before Character 400 / i5 610+.
func (Store) LockSolarWheelStateTx(ctx context.Context, t tx.Tx, occurrenceID int64, playerID identity.PlayerID, initial d.State, at time.Time) (d.State, error) {
	if t == nil || occurrenceID <= 0 || !playerID.Valid() || at.IsZero() {
		return d.State{}, errInvalid
	}
	initial = initial.Normalized()
	counts, err := exchangeCountsJSON(initial)
	if err != nil {
		return d.State{}, err
	}
	if _, err = t.Exec(ctx, `INSERT INTO event_solarwheel_state(occurrence_id,player_id,normal_luck,super_count,score,last_free_day,exchange_counts,updated_at)
VALUES($1,$2,$3,$4,$5,NULLIF($6,'')::date,$7::jsonb,$8) ON CONFLICT(occurrence_id,player_id)DO NOTHING`,
		occurrenceID, int64(playerID), initial.NormalLuck, initial.SuperCount, initial.Score, initial.LastFreeDay, string(counts), at.UTC()); err != nil {
		return d.State{}, err
	}
	state, found, err := readSolarWheelState(t.QueryRow(ctx,
		`SELECT normal_luck,super_count,score,last_free_day,exchange_counts FROM event_solarwheel_state WHERE occurrence_id=$1 AND player_id=$2 FOR UPDATE`,
		occurrenceID, int64(playerID)))
	if err != nil {
		return d.State{}, err
	}
	if !found {
		return d.State{}, errInvalid
	}
	return state, nil
}

// SaveSolarWheelStateTx upserts one player's progress.
func (Store) SaveSolarWheelStateTx(ctx context.Context, t tx.Tx, occurrenceID int64, playerID identity.PlayerID, state d.State, at time.Time) error {
	if t == nil || occurrenceID <= 0 || !playerID.Valid() || at.IsZero() {
		return errInvalid
	}
	state = state.Normalized()
	counts, err := exchangeCountsJSON(state)
	if err != nil {
		return err
	}
	tag, err := t.Exec(ctx, `INSERT INTO event_solarwheel_state(occurrence_id,player_id,normal_luck,super_count,score,last_free_day,exchange_counts,updated_at)
VALUES($1,$2,$3,$4,$5,NULLIF($6,'')::date,$7::jsonb,$8)
ON CONFLICT(occurrence_id,player_id)DO UPDATE SET normal_luck=EXCLUDED.normal_luck,super_count=EXCLUDED.super_count,score=EXCLUDED.score,
last_free_day=EXCLUDED.last_free_day,exchange_counts=EXCLUDED.exchange_counts,updated_at=EXCLUDED.updated_at`,
		occurrenceID, int64(playerID), state.NormalLuck, state.SuperCount, state.Score, state.LastFreeDay, string(counts), at.UTC())
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return errInvalid
	}
	return nil
}

// PurgeSolarWheelSettledTx deletes one bounded batch of progress rows whose
// occurrence settled before the cutoff (settle + 15 days).
func (Store) PurgeSolarWheelSettledTx(ctx context.Context, t tx.Tx, settledBefore time.Time, limit int) (int64, error) {
	if t == nil || settledBefore.IsZero() {
		return 0, errInvalid
	}
	if limit < 1 || limit > 1000 {
		return 0, errInvalid
	}
	tag, err := t.Exec(ctx, `DELETE FROM event_solarwheel_state WHERE ctid IN (
SELECT state.ctid FROM event_solarwheel_state state
JOIN event_occurrences occurrence ON occurrence.id = state.occurrence_id
WHERE occurrence.settled_at IS NOT NULL AND occurrence.settled_at < $1
ORDER BY occurrence.settled_at, state.occurrence_id
LIMIT $2)`, settledBefore.UTC(), limit)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

func readSolarWheelState(row pgx.Row) (d.State, bool, error) {
	var state d.State
	var lastFree *time.Time
	var counts []byte
	err := row.Scan(&state.NormalLuck, &state.SuperCount, &state.Score, &lastFree, &counts)
	if errors.Is(err, kernelstore.ErrNoRows) {
		return d.State{}, false, nil
	}
	if err != nil {
		return d.State{}, false, err
	}
	if lastFree != nil {
		state.LastFreeDay = lastFree.Format("2006-01-02")
	}
	if err := json.Unmarshal(counts, &state.ExchangeCounts); err != nil {
		return d.State{}, false, err
	}
	return state.Normalized(), true, nil
}

func exchangeCountsJSON(state d.State) ([]byte, error) {
	counts := state.ExchangeCounts
	if len(counts) != d.ExchangeRows {
		return nil, errInvalid
	}
	return json.Marshal(counts)
}
