package topfloorstore

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"time"

	"gxb.local/backend/v2/internal/adapters/postgres/kernelstore"
	app "gxb.local/backend/v2/internal/application/topfloortuning"
	d "gxb.local/backend/v2/internal/domain/topfloor"
	"gxb.local/backend/v2/internal/foundation/payload"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// tuningOverlay is the operator_tuning_history overlay key of the Top Floor
// task-ban document; the table is shared by every tuning family.
const tuningOverlay = "topfloor"

const tuningColumns = `revision,payload::text,payload_version,payload_sha256,command_key,applied_command,COALESCE(restored_from,0),applied_at`

func scanTuning(row tx.Row) (app.TuningRevision, bool, error) {
	var stored app.TuningRevision
	var raw string
	var version int16
	err := row.Scan(&stored.Revision, &raw, &version, &stored.Digest, &stored.CommandKey, &stored.Command, &stored.RestoredFrom, &stored.AppliedAt)
	if errors.Is(err, kernelstore.ErrNoRows) {
		return app.TuningRevision{}, false, nil
	}
	if err != nil {
		return app.TuningRevision{}, false, err
	}
	if err := payload.Decode("operator_tuning_history", version, []byte(raw), &stored.Document); err != nil {
		return app.TuningRevision{}, true, app.ErrTuningCorrupt
	}
	sum := sha256.Sum256([]byte(raw))
	if hex.EncodeToString(sum[:]) != stored.Digest {
		return app.TuningRevision{}, true, app.ErrTuningCorrupt
	}
	stored.AppliedAt = stored.AppliedAt.UTC()
	return stored, true, nil
}

// TuningRevisionCurrentTx reads the newest Top Floor revision. lock takes the
// current history head, the overlay's only serialization point: there is no
// singleton row, because top_floor_task_bans itself is the document in force.
// The migration seeds revision 1, so the head always exists.
func (Store) TuningRevisionCurrentTx(c context.Context, q tx.Queryer, lock bool) (app.TuningRevision, bool, error) {
	if q == nil {
		return app.TuningRevision{}, false, d.ErrUnavailable
	}
	query := `SELECT ` + tuningColumns + ` FROM operator_tuning_history WHERE overlay=$1 ORDER BY revision DESC LIMIT 1`
	if lock {
		query += ` FOR UPDATE`
	}
	return scanTuning(q.QueryRow(c, query, tuningOverlay))
}

// TuningRevisionTx reads one immutable history revision for restore.
func (Store) TuningRevisionTx(c context.Context, q tx.Queryer, revision int64) (app.TuningRevision, bool, error) {
	if q == nil || revision < 1 {
		return app.TuningRevision{}, false, d.ErrUnavailable
	}
	return scanTuning(q.QueryRow(c, `SELECT `+tuningColumns+` FROM operator_tuning_history WHERE overlay=$1 AND revision=$2`, tuningOverlay, revision))
}

// tuningHistorySQL reads the newest revisions as one JSON array, the same
// bounded pattern the other overlay histories use. Newest first.
const tuningHistorySQL = `
SELECT COALESCE(json_agg(row_to_json(entry)),'[]'::json) FROM (
  SELECT revision,payload::text AS payload,payload_version,payload_sha256,command_key,applied_command,COALESCE(restored_from,0) AS restored_from,applied_at
  FROM operator_tuning_history
  WHERE overlay=$1
  ORDER BY revision DESC
  LIMIT $2
) entry`

// TuningRevisionHistoryTx reads at most limit Top Floor revisions, newest
// first.
func (Store) TuningRevisionHistoryTx(c context.Context, q tx.Queryer, limit int) ([]app.TuningRevision, error) {
	if q == nil || limit < 1 || limit > app.MaxTuningRevisionLimit {
		return nil, d.ErrUnavailable
	}
	var raw string
	if err := q.QueryRow(c, tuningHistorySQL, tuningOverlay, limit).Scan(&raw); err != nil {
		return nil, err
	}
	var rows []struct {
		Revision     int64     `json:"revision"`
		Payload      string    `json:"payload"`
		Version      int16     `json:"payload_version"`
		Digest       string    `json:"payload_sha256"`
		CommandKey   string    `json:"command_key"`
		Command      string    `json:"applied_command"`
		RestoredFrom int64     `json:"restored_from"`
		AppliedAt    time.Time `json:"applied_at"`
	}
	if err := json.Unmarshal([]byte(raw), &rows); err != nil {
		return nil, err
	}
	history := make([]app.TuningRevision, 0, len(rows))
	for _, row := range rows {
		var document app.TuningDocument
		if err := payload.Decode("operator_tuning_history", row.Version, []byte(row.Payload), &document); err != nil {
			return nil, app.ErrTuningCorrupt
		}
		sum := sha256.Sum256([]byte(row.Payload))
		if hex.EncodeToString(sum[:]) != row.Digest {
			return nil, app.ErrTuningCorrupt
		}
		history = append(history, app.TuningRevision{
			Revision: row.Revision, Document: document, Digest: row.Digest, CommandKey: row.CommandKey,
			Command: row.Command, RestoredFrom: row.RestoredFrom, AppliedAt: row.AppliedAt.UTC(),
		})
	}
	return history, nil
}

// InsertTuningRevisionTx appends one history revision and replaces
// top_floor_task_bans with exactly the document's rows in the command's
// transaction, so the history head always describes the table in force (D512:
// the rows add to the source rotation bans).
func (Store) InsertTuningRevisionTx(c context.Context, t tx.Tx, row app.TuningRevision) error {
	if t == nil || row.Revision < 2 || row.CommandKey == "" || !validTuningCommand(row.Command) || row.AppliedAt.IsZero() {
		return d.ErrUnavailable
	}
	raw, version, err := payload.Encode(row.Document)
	if err != nil {
		return err
	}
	if _, err = t.Exec(c, `INSERT INTO operator_tuning_history(overlay,revision,payload,payload_version,command_key,applied_command,restored_from,applied_at)VALUES($1,$2,$3::jsonb,$4,$5,$6,NULLIF($7,0),$8)`,
		tuningOverlay, row.Revision, string(raw), version, row.CommandKey, row.Command, row.RestoredFrom, row.AppliedAt); err != nil {
		return err
	}
	if _, err = t.Exec(c, `DELETE FROM top_floor_task_bans`); err != nil {
		return err
	}
	for _, ban := range row.Document.Bans {
		for _, table := range ban.BannedTableIDs {
			if _, err = t.Exec(c, `INSERT INTO top_floor_task_bans(mode_id,rotation_number,banned_table_id)VALUES($1,$2,$3)`, ban.ModeID, ban.RotationNumber, table); err != nil {
				return err
			}
		}
	}
	return nil
}

func validTuningCommand(name string) bool {
	switch name {
	case app.CommandTuningSet, app.CommandTuningRestore, app.CommandTuningReset:
		return true
	}
	return false
}
