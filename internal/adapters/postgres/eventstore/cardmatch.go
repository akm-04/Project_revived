package eventstore

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"gxb.local/backend/v2/internal/adapters/postgres/kernelstore"
	d "gxb.local/backend/v2/internal/domain/events/cardmatch"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/tx"

	"github.com/jackc/pgx/v5"
)

const cardMatchColumns = `cards,record,scores,exchange_counts`

// ReadCardMatchStateTx reads one player's event 1161 board; absent is
// (empty, false) and writes no row.
func (Store) ReadCardMatchStateTx(ctx context.Context, q tx.Queryer, occurrenceID int64, playerID identity.PlayerID) (d.State, bool, error) {
	if q == nil || occurrenceID <= 0 || !playerID.Valid() {
		return d.State{}, false, errInvalid
	}
	return readCardMatchState(q.QueryRow(ctx,
		`SELECT `+cardMatchColumns+` FROM event_card_match_state WHERE occurrence_id=$1 AND player_id=$2`,
		occurrenceID, int64(playerID)))
}

// LockCardMatchStateTx inserts the empty board on first play and locks the row
// FOR UPDATE, after the occurrence root 355 and before the i5 ranks 610+.
func (Store) LockCardMatchStateTx(ctx context.Context, t tx.Tx, occurrenceID int64, playerID identity.PlayerID, initial d.State, at time.Time) (d.State, error) {
	if t == nil || occurrenceID <= 0 || !playerID.Valid() || at.IsZero() {
		return d.State{}, errInvalid
	}
	initial = initial.Normalize()
	cards, record, exchange, err := encodeCardMatchState(initial)
	if err != nil {
		return d.State{}, err
	}
	if _, err := t.Exec(ctx, `INSERT INTO event_card_match_state(occurrence_id,player_id,cards,record,scores,exchange_counts,updated_at)
VALUES($1,$2,$3,$4,$5,$6,$7) ON CONFLICT(occurrence_id,player_id)DO NOTHING`,
		occurrenceID, int64(playerID), cards, record, initial.Scores, exchange, at.UTC()); err != nil {
		return d.State{}, err
	}
	state, found, err := readCardMatchState(t.QueryRow(ctx,
		`SELECT `+cardMatchColumns+` FROM event_card_match_state WHERE occurrence_id=$1 AND player_id=$2 FOR UPDATE`,
		occurrenceID, int64(playerID)))
	if err != nil {
		return d.State{}, err
	}
	if !found {
		return d.State{}, errInvalid
	}
	return state, nil
}

// SaveCardMatchStateTx upserts one player's board.
func (Store) SaveCardMatchStateTx(ctx context.Context, t tx.Tx, occurrenceID int64, playerID identity.PlayerID, state d.State, at time.Time) error {
	if t == nil || occurrenceID <= 0 || !playerID.Valid() || at.IsZero() {
		return errInvalid
	}
	state = state.Normalize()
	cards, record, exchange, err := encodeCardMatchState(state)
	if err != nil {
		return err
	}
	tag, err := t.Exec(ctx, `INSERT INTO event_card_match_state(occurrence_id,player_id,cards,record,scores,exchange_counts,updated_at)
VALUES($1,$2,$3,$4,$5,$6,$7)
ON CONFLICT(occurrence_id,player_id)DO UPDATE SET cards=EXCLUDED.cards,record=EXCLUDED.record,
scores=EXCLUDED.scores,exchange_counts=EXCLUDED.exchange_counts,updated_at=EXCLUDED.updated_at`,
		occurrenceID, int64(playerID), cards, record, state.Scores, exchange, at.UTC())
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return errInvalid
	}
	return nil
}

// PurgeCardMatchSettledTx deletes one bounded batch of board rows whose
// occurrence settled before the cutoff (settle + 15 days).
func (Store) PurgeCardMatchSettledTx(ctx context.Context, t tx.Tx, settledBefore time.Time, limit int) (int64, error) {
	if t == nil || settledBefore.IsZero() {
		return 0, errInvalid
	}
	if limit < 1 || limit > 1000 {
		return 0, errInvalid
	}
	tag, err := t.Exec(ctx, `DELETE FROM event_card_match_state WHERE ctid IN (
SELECT state.ctid FROM event_card_match_state state
JOIN event_occurrences occurrence ON occurrence.id = state.occurrence_id
WHERE occurrence.activity_id = $1 AND occurrence.settled_at IS NOT NULL AND occurrence.settled_at < $2
ORDER BY occurrence.settled_at, state.occurrence_id
LIMIT $3)`, d.ActivityID, settledBefore.UTC(), limit)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

func readCardMatchState(row pgx.Row) (d.State, bool, error) {
	var cards, record, exchange []byte
	var scores int64
	err := row.Scan(&cards, &record, &scores, &exchange)
	if errors.Is(err, kernelstore.ErrNoRows) {
		return d.State{}, false, nil
	}
	if err != nil {
		return d.State{}, false, err
	}
	state := d.NewState()
	state.Scores = scores
	if err := json.Unmarshal(cards, &state.Cards); err != nil {
		return d.State{}, false, err
	}
	if err := json.Unmarshal(record, &state.Record); err != nil {
		return d.State{}, false, err
	}
	if err := json.Unmarshal(exchange, &state.Exchange); err != nil {
		return d.State{}, false, err
	}
	return state.Normalize(), true, nil
}

func encodeCardMatchState(state d.State) (cards, record, exchange []byte, err error) {
	board := state.Cards
	if board == nil {
		// The store initialises an empty board; jsonb NULL is not an array.
		board = []int64{}
	}
	cards, err = json.Marshal(board)
	if err != nil {
		return nil, nil, nil, err
	}
	record, err = json.Marshal(state.Record)
	if err != nil {
		return nil, nil, nil, err
	}
	exchange, err = json.Marshal(state.Exchange)
	if err != nil {
		return nil, nil, nil, err
	}
	return cards, record, exchange, nil
}
