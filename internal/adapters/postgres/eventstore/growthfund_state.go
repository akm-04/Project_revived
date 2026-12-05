package eventstore

import (
	"context"
	"errors"
	"time"

	"gxb.local/backend/v2/internal/adapters/postgres/kernelstore"
	d "gxb.local/backend/v2/internal/domain/events/growthfund"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/tx"

	"github.com/jackc/pgx/v5"
)

// ReadGrowthFundStateTx reads one player's event 1004 purchase row; absent is
// (empty, false) and writes no row.
func (Store) ReadGrowthFundStateTx(ctx context.Context, q tx.Queryer, occurrenceID int64, playerID identity.PlayerID) (d.State, bool, error) {
	if q == nil || occurrenceID <= 0 || !playerID.Valid() {
		return d.State{}, false, errInvalid
	}
	return readGrowthFundState(q.QueryRow(ctx,
		"SELECT is_buy,bought_at FROM event_growthfund_state WHERE player_id=$1 AND occurrence_id=$2",
		int64(playerID), occurrenceID))
}

// LockGrowthFundStateTx inserts the unpurchased state on first touch and locks
// the row FOR UPDATE at GrowthFundStateLockRank (367), after the occurrence
// root 355 and before the i5 debit and grant ranks 610+.
func (Store) LockGrowthFundStateTx(ctx context.Context, t tx.Tx, occurrenceID int64, playerID identity.PlayerID, initial d.State, at time.Time) (d.State, error) {
	if t == nil || occurrenceID <= 0 || !playerID.Valid() || at.IsZero() {
		return d.State{}, errInvalid
	}
	if err := initial.Validate(); err != nil {
		return d.State{}, err
	}
	if _, err := t.Exec(ctx, "INSERT INTO event_growthfund_state(player_id,occurrence_id,is_buy,bought_at,updated_at) VALUES($1,$2,$3,$4,$5) ON CONFLICT(player_id,occurrence_id) DO NOTHING",
		int64(playerID), occurrenceID, initial.IsBuy, initial.BoughtAt, at.UTC()); err != nil {
		return d.State{}, err
	}
	state, found, err := readGrowthFundState(t.QueryRow(ctx,
		"SELECT is_buy,bought_at FROM event_growthfund_state WHERE player_id=$1 AND occurrence_id=$2 FOR UPDATE",
		int64(playerID), occurrenceID))
	if err != nil {
		return d.State{}, err
	}
	if !found {
		return d.State{}, errInvalid
	}
	return state, nil
}

// SaveGrowthFundStateTx upserts one player's purchase row.
func (Store) SaveGrowthFundStateTx(ctx context.Context, t tx.Tx, occurrenceID int64, playerID identity.PlayerID, state d.State, at time.Time) error {
	if t == nil || occurrenceID <= 0 || !playerID.Valid() || at.IsZero() {
		return errInvalid
	}
	if err := state.Validate(); err != nil {
		return err
	}
	tag, err := t.Exec(ctx, "INSERT INTO event_growthfund_state(player_id,occurrence_id,is_buy,bought_at,updated_at) VALUES($1,$2,$3,$4,$5) ON CONFLICT(player_id,occurrence_id) DO UPDATE SET is_buy=EXCLUDED.is_buy,bought_at=EXCLUDED.bought_at,updated_at=EXCLUDED.updated_at",
		int64(playerID), occurrenceID, state.IsBuy, state.BoughtAt, at.UTC())
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return errInvalid
	}
	return nil
}

// PurgeGrowthFundSettledTx deletes one bounded batch of purchase rows whose
// occurrence settled before the cutoff (settle + 15 days).
func (Store) PurgeGrowthFundSettledTx(ctx context.Context, t tx.Tx, settledBefore time.Time, limit int) (int64, error) {
	if t == nil || settledBefore.IsZero() {
		return 0, errInvalid
	}
	if limit < 1 || limit > 1000 {
		return 0, errInvalid
	}
	tag, err := t.Exec(ctx, "DELETE FROM event_growthfund_state WHERE ctid IN (SELECT state.ctid FROM event_growthfund_state state JOIN event_occurrences occurrence ON occurrence.id = state.occurrence_id WHERE occurrence.settled_at IS NOT NULL AND occurrence.settled_at < $1 ORDER BY occurrence.settled_at, state.occurrence_id LIMIT $2)", settledBefore.UTC(), limit)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

func readGrowthFundState(row pgx.Row) (d.State, bool, error) {
	var state d.State
	err := row.Scan(&state.IsBuy, &state.BoughtAt)
	if errors.Is(err, kernelstore.ErrNoRows) {
		return d.State{}, false, nil
	}
	if err != nil {
		return d.State{}, false, err
	}
	if err := state.Validate(); err != nil {
		return d.State{}, false, err
	}
	return state, true, nil
}
