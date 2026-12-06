package eventstore

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"gxb.local/backend/v2/internal/adapters/postgres/kernelstore"
	d "gxb.local/backend/v2/internal/domain/events/wavee8g1"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/tx"

	"github.com/jackc/pgx/v5"
)

const wishColumns = `player_id,msg,sent_at`

// WishTx reads one player's blessing row; absent is (empty, false).
func (Store) WishTx(ctx context.Context, q tx.Queryer, occurrenceID int64, playerID identity.PlayerID) (d.Wish, bool, error) {
	if q == nil || occurrenceID <= 0 || !playerID.Valid() {
		return d.Wish{}, false, errInvalid
	}
	return readWish(q.QueryRow(ctx, `SELECT `+wishColumns+` FROM event_newyear_blessing_wish WHERE occurrence_id=$1 AND player_id=$2`,
		occurrenceID, int64(playerID)))
}

// InsertWishTx stores one wish per player per occurrence and reports whether
// this call inserted the row.
func (Store) InsertWishTx(ctx context.Context, t tx.Tx, occurrenceID int64, playerID identity.PlayerID, message string, at time.Time) (bool, error) {
	if t == nil || occurrenceID <= 0 || !playerID.Valid() || message == "" || at.IsZero() {
		return false, errInvalid
	}
	tag, err := t.Exec(ctx, `INSERT INTO event_newyear_blessing_wish(occurrence_id,player_id,msg,sent_at)
VALUES($1,$2,$3,$4) ON CONFLICT(occurrence_id,player_id) DO NOTHING`,
		occurrenceID, int64(playerID), message, at.UTC())
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() == 1, nil
}

// WishCountTx counts the blessings of one occurrence.
func (Store) WishCountTx(ctx context.Context, q tx.Queryer, occurrenceID int64) (int64, error) {
	if q == nil || occurrenceID <= 0 {
		return 0, errInvalid
	}
	var count int64
	if err := q.QueryRow(ctx, `SELECT count(*) FROM event_newyear_blessing_wish WHERE occurrence_id=$1`, occurrenceID).Scan(&count); err != nil {
		return 0, err
	}
	return count, nil
}

// WishAtTx reads one blessing by its player_id-ordered offset.
func (Store) WishAtTx(ctx context.Context, q tx.Queryer, occurrenceID, offset int64) (d.Wish, bool, error) {
	if q == nil || occurrenceID <= 0 || offset < 0 {
		return d.Wish{}, false, errInvalid
	}
	return readWish(q.QueryRow(ctx, `SELECT `+wishColumns+` FROM event_newyear_blessing_wish
WHERE occurrence_id=$1 ORDER BY player_id OFFSET $2 LIMIT 1`, occurrenceID, offset))
}

// WishesTx reads the newest bounded blessing page of one occurrence.
func (Store) WishesTx(ctx context.Context, q tx.Queryer, occurrenceID int64, limit int) ([]d.Wish, error) {
	if q == nil || occurrenceID <= 0 || limit <= 0 || limit > 1000 {
		return nil, errInvalid
	}
	var raw string
	if err := q.QueryRow(ctx, `SELECT COALESCE(jsonb_agg(jsonb_build_object('player_id',player_id,'msg',msg,'sent_at',sent_at) ORDER BY sent_at DESC, player_id),'[]'::jsonb)::text FROM (
SELECT player_id,msg,sent_at FROM event_newyear_blessing_wish WHERE occurrence_id=$1 ORDER BY sent_at DESC, player_id LIMIT $2) wish`,
		occurrenceID, limit).Scan(&raw); err != nil {
		return nil, err
	}
	var rows []struct {
		PlayerID int64     `json:"player_id"`
		Msg      string    `json:"msg"`
		SentAt   time.Time `json:"sent_at"`
	}
	if err := json.Unmarshal([]byte(raw), &rows); err != nil {
		return nil, err
	}
	out := make([]d.Wish, 0, len(rows))
	for _, row := range rows {
		out = append(out, d.Wish{PlayerID: row.PlayerID, Msg: row.Msg, SentAt: row.SentAt})
	}
	return out, nil
}

// PurgeWishSettledTx deletes one bounded batch of blessing rows whose
// occurrence settled before the cutoff (settle + 15 days).
func (Store) PurgeWishSettledTx(ctx context.Context, t tx.Tx, settledBefore time.Time, limit int) (int64, error) {
	if t == nil || settledBefore.IsZero() || limit < 1 || limit > 1000 {
		return 0, errInvalid
	}
	tag, err := t.Exec(ctx, `DELETE FROM event_newyear_blessing_wish WHERE ctid IN (
SELECT wish.ctid FROM event_newyear_blessing_wish wish
JOIN event_occurrences occurrence ON occurrence.id = wish.occurrence_id
WHERE occurrence.activity_id = $1 AND occurrence.settled_at IS NOT NULL AND occurrence.settled_at < $2
ORDER BY occurrence.settled_at, wish.occurrence_id
LIMIT $3)`, d.NewYearBlessingActivityID, settledBefore.UTC(), limit)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

func readWish(row pgx.Row) (d.Wish, bool, error) {
	var wish d.Wish
	err := row.Scan(&wish.PlayerID, &wish.Msg, &wish.SentAt)
	if errors.Is(err, kernelstore.ErrNoRows) {
		return d.Wish{}, false, nil
	}
	if err != nil {
		return d.Wish{}, false, err
	}
	return wish, true, nil
}

const quizColumns = `day,quiz_ids,quiz_ans,quiz_count,left_times`

// ReadQuizStateTx reads one player's event 1147 paper; absent is (new, false).
func (Store) ReadQuizStateTx(ctx context.Context, q tx.Queryer, occurrenceID int64, playerID identity.PlayerID) (d.QuizState, bool, error) {
	if q == nil || occurrenceID <= 0 || !playerID.Valid() {
		return d.QuizState{}, false, errInvalid
	}
	return readQuizState(q.QueryRow(ctx,
		`SELECT `+quizColumns+` FROM event_text_paper_quiz_state WHERE occurrence_id=$1 AND player_id=$2`,
		occurrenceID, int64(playerID)))
}

// LockQuizStateTx inserts the empty paper on first play and locks the row FOR
// UPDATE, after the occurrence root 355 and before the i5 ranks 610+.
func (Store) LockQuizStateTx(ctx context.Context, t tx.Tx, occurrenceID int64, playerID identity.PlayerID, initial d.QuizState, at time.Time) (d.QuizState, error) {
	if t == nil || occurrenceID <= 0 || !playerID.Valid() || at.IsZero() {
		return d.QuizState{}, errInvalid
	}
	initial = initial.Normalize()
	ids, answers, err := encodeQuizState(initial)
	if err != nil {
		return d.QuizState{}, err
	}
	if _, err := t.Exec(ctx, `INSERT INTO event_text_paper_quiz_state(occurrence_id,player_id,day,quiz_ids,quiz_ans,quiz_count,left_times,updated_at)
VALUES($1,$2,$3,$4,$5,$6,$7,$8) ON CONFLICT(occurrence_id,player_id) DO NOTHING`,
		occurrenceID, int64(playerID), initial.Day, ids, answers, initial.QuizCount, initial.LeftTimes, at.UTC()); err != nil {
		return d.QuizState{}, err
	}
	state, found, err := readQuizState(t.QueryRow(ctx,
		`SELECT `+quizColumns+` FROM event_text_paper_quiz_state WHERE occurrence_id=$1 AND player_id=$2 FOR UPDATE`,
		occurrenceID, int64(playerID)))
	if err != nil {
		return d.QuizState{}, err
	}
	if !found {
		return d.QuizState{}, errInvalid
	}
	return state, nil
}

// SaveQuizStateTx upserts one player's paper.
func (Store) SaveQuizStateTx(ctx context.Context, t tx.Tx, occurrenceID int64, playerID identity.PlayerID, state d.QuizState, at time.Time) error {
	if t == nil || occurrenceID <= 0 || !playerID.Valid() || at.IsZero() {
		return errInvalid
	}
	state = state.Normalize()
	ids, answers, err := encodeQuizState(state)
	if err != nil {
		return err
	}
	tag, err := t.Exec(ctx, `INSERT INTO event_text_paper_quiz_state(occurrence_id,player_id,day,quiz_ids,quiz_ans,quiz_count,left_times,updated_at)
VALUES($1,$2,$3,$4,$5,$6,$7,$8)
ON CONFLICT(occurrence_id,player_id) DO UPDATE SET day=EXCLUDED.day,quiz_ids=EXCLUDED.quiz_ids,
quiz_ans=EXCLUDED.quiz_ans,quiz_count=EXCLUDED.quiz_count,left_times=EXCLUDED.left_times,updated_at=EXCLUDED.updated_at`,
		occurrenceID, int64(playerID), state.Day, ids, answers, state.QuizCount, state.LeftTimes, at.UTC())
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return errInvalid
	}
	return nil
}

// PurgeQuizSettledTx deletes one bounded batch of papers whose occurrence
// settled before the cutoff.
func (Store) PurgeQuizSettledTx(ctx context.Context, t tx.Tx, settledBefore time.Time, limit int) (int64, error) {
	if t == nil || settledBefore.IsZero() || limit < 1 || limit > 1000 {
		return 0, errInvalid
	}
	tag, err := t.Exec(ctx, `DELETE FROM event_text_paper_quiz_state WHERE ctid IN (
SELECT state.ctid FROM event_text_paper_quiz_state state
JOIN event_occurrences occurrence ON occurrence.id = state.occurrence_id
WHERE occurrence.activity_id = $1 AND occurrence.settled_at IS NOT NULL AND occurrence.settled_at < $2
ORDER BY occurrence.settled_at, state.occurrence_id
LIMIT $3)`, d.TextPaperQuizActivityID, settledBefore.UTC(), limit)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

func readQuizState(row pgx.Row) (d.QuizState, bool, error) {
	var state d.QuizState
	var ids, answers []byte
	err := row.Scan(&state.Day, &ids, &answers, &state.QuizCount, &state.LeftTimes)
	if errors.Is(err, kernelstore.ErrNoRows) {
		return d.QuizState{}, false, nil
	}
	if err != nil {
		return d.QuizState{}, false, err
	}
	if err := json.Unmarshal(ids, &state.QuizIDs); err != nil {
		return d.QuizState{}, false, err
	}
	if err := json.Unmarshal(answers, &state.QuizAns); err != nil {
		return d.QuizState{}, false, err
	}
	return state.Normalize(), true, nil
}

func encodeQuizState(state d.QuizState) (ids, answers []byte, err error) {
	questions := state.QuizIDs
	if questions == nil {
		questions = []int64{}
	}
	if ids, err = json.Marshal(questions); err != nil {
		return nil, nil, err
	}
	if answers, err = json.Marshal(state.QuizAns); err != nil {
		return nil, nil, err
	}
	return ids, answers, nil
}

const cvLinkColumns = `day,ids,names,correct`

// ReadCvLinkStateTx reads the player's answer row of one game day; absent is
// (empty, false).
func (Store) ReadCvLinkStateTx(ctx context.Context, q tx.Queryer, occurrenceID int64, playerID identity.PlayerID, day int64) (d.CvLinkState, bool, error) {
	if q == nil || occurrenceID <= 0 || !playerID.Valid() {
		return d.CvLinkState{}, false, errInvalid
	}
	return readCvLinkState(q.QueryRow(ctx,
		`SELECT `+cvLinkColumns+` FROM event_cv_link_state WHERE occurrence_id=$1 AND player_id=$2 AND day=$3`,
		occurrenceID, int64(playerID), day))
}

// InsertCvLinkStateTx stores one day's answer and reports whether this call
// inserted it. A second answer for the same day keeps the first row.
func (Store) InsertCvLinkStateTx(ctx context.Context, t tx.Tx, occurrenceID int64, playerID identity.PlayerID, state d.CvLinkState, at time.Time) (bool, error) {
	if t == nil || occurrenceID <= 0 || !playerID.Valid() || at.IsZero() || len(state.IDs) == 0 {
		return false, errInvalid
	}
	ids, names, err := encodeCvLinkState(state)
	if err != nil {
		return false, err
	}
	tag, err := t.Exec(ctx, `INSERT INTO event_cv_link_state(occurrence_id,player_id,day,ids,names,correct,answered_at)
VALUES($1,$2,$3,$4,$5,$6,$7) ON CONFLICT(occurrence_id,player_id,day) DO NOTHING`,
		occurrenceID, int64(playerID), state.Day, ids, names, state.Correct, at.UTC())
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() == 1, nil
}

// PurgeCvLinkSettledTx deletes one bounded batch of answer rows whose
// occurrence settled before the cutoff.
func (Store) PurgeCvLinkSettledTx(ctx context.Context, t tx.Tx, settledBefore time.Time, limit int) (int64, error) {
	if t == nil || settledBefore.IsZero() || limit < 1 || limit > 1000 {
		return 0, errInvalid
	}
	tag, err := t.Exec(ctx, `DELETE FROM event_cv_link_state WHERE ctid IN (
SELECT state.ctid FROM event_cv_link_state state
JOIN event_occurrences occurrence ON occurrence.id = state.occurrence_id
WHERE occurrence.activity_id = $1 AND occurrence.settled_at IS NOT NULL AND occurrence.settled_at < $2
ORDER BY occurrence.settled_at, state.occurrence_id
LIMIT $3)`, d.CvLinkActivityID, settledBefore.UTC(), limit)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

func readCvLinkState(row pgx.Row) (d.CvLinkState, bool, error) {
	var state d.CvLinkState
	var ids, names []byte
	err := row.Scan(&state.Day, &ids, &names, &state.Correct)
	if errors.Is(err, kernelstore.ErrNoRows) {
		return d.CvLinkState{}, false, nil
	}
	if err != nil {
		return d.CvLinkState{}, false, err
	}
	if err := json.Unmarshal(ids, &state.IDs); err != nil {
		return d.CvLinkState{}, false, err
	}
	if err := json.Unmarshal(names, &state.Names); err != nil {
		return d.CvLinkState{}, false, err
	}
	return state, true, nil
}

func encodeCvLinkState(state d.CvLinkState) (ids, names []byte, err error) {
	questions := state.IDs
	if questions == nil {
		questions = []int64{}
	}
	answers := state.Names
	if answers == nil {
		answers = []string{}
	}
	if ids, err = json.Marshal(questions); err != nil {
		return nil, nil, err
	}
	if names, err = json.Marshal(answers); err != nil {
		return nil, nil, err
	}
	return ids, names, nil
}
