package itemsenergystore

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"time"

	"gxb.local/backend/v2/internal/adapters/postgres/kernelstore"
	app "gxb.local/backend/v2/internal/application/itemsenergy"
	d "gxb.local/backend/v2/internal/domain/itemsenergy"
	"gxb.local/backend/v2/internal/foundation/payload"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// tuningOverlay is the operator_tuning_history overlay key of the items-energy
// document; the table is shared by every tuning family.
const tuningOverlay = "itemsenergy"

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
		return app.TuningRevision{}, true, err
	}
	sum := sha256.Sum256([]byte(raw))
	if hex.EncodeToString(sum[:]) != stored.Digest {
		return app.TuningRevision{}, true, d.ErrUnavailable
	}
	stored.AppliedAt = stored.AppliedAt.UTC()
	return stored, true, nil
}

// TuningRevisionCurrentTx reads the newest items-energy revision. lock takes the
// active singleton and the history head the next append must follow, so every
// writer serializes on both (the seed row is always present, the singleton is
// not until the first write).
func (Store) TuningRevisionCurrentTx(c context.Context, q tx.Queryer, lock bool) (app.TuningRevision, bool, error) {
	if q == nil {
		return app.TuningRevision{}, false, d.ErrUnavailable
	}
	if lock {
		var singleton bool
		err := q.QueryRow(c, `SELECT singleton FROM items_energy_tuning WHERE singleton FOR UPDATE`).Scan(&singleton)
		if err != nil && !errors.Is(err, kernelstore.ErrNoRows) {
			return app.TuningRevision{}, false, err
		}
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
// bounded pattern the recharge history uses. Newest first.
const tuningHistorySQL = `
SELECT COALESCE(json_agg(row_to_json(entry)),'[]'::json) FROM (
  SELECT revision,payload::text AS payload,payload_version,payload_sha256,command_key,applied_command,COALESCE(restored_from,0) AS restored_from,applied_at
  FROM operator_tuning_history
  WHERE overlay=$1
  ORDER BY revision DESC
  LIMIT $2
) entry`

// TuningRevisionHistoryTx reads at most limit items-energy revisions, newest first.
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
		var document d.Tuning
		if err := payload.Decode("operator_tuning_history", row.Version, []byte(row.Payload), &document); err != nil {
			return nil, err
		}
		sum := sha256.Sum256([]byte(row.Payload))
		if hex.EncodeToString(sum[:]) != row.Digest {
			return nil, d.ErrUnavailable
		}
		history = append(history, app.TuningRevision{
			Revision: row.Revision, Document: document, Digest: row.Digest, CommandKey: row.CommandKey,
			Command: row.Command, RestoredFrom: row.RestoredFrom, AppliedAt: row.AppliedAt.UTC(),
		})
	}
	return history, nil
}

// InsertTuningRevisionTx appends one revision and upserts the active singleton
// in the command's transaction; the generated payload_sha256 column covers the
// stored document bytes both rows share. items_energy_tuning carries no
// revision column: the history table is the revision authority.
func (Store) InsertTuningRevisionTx(c context.Context, t tx.Tx, row app.TuningRevision) error {
	if t == nil || row.Revision < 2 || row.Document.Version != 1 || row.CommandKey == "" || !validTuningCommand(row.Command) || row.AppliedAt.IsZero() {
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
	_, err = t.Exec(c, `INSERT INTO items_energy_tuning(singleton,payload,payload_version,updated_at)VALUES(true,$1::jsonb,$2,$3) ON CONFLICT(singleton)DO UPDATE SET payload=EXCLUDED.payload,payload_version=EXCLUDED.payload_version,updated_at=EXCLUDED.updated_at`,
		string(raw), version, row.AppliedAt)
	return err
}

func validTuningCommand(name string) bool {
	switch name {
	case app.CommandTuningSet, app.CommandTuningRestore, app.CommandTuningReset:
		return true
	}
	return false
}
