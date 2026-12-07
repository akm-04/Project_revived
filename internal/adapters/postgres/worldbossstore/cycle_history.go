package worldbossstore

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"time"

	"gxb.local/backend/v2/internal/adapters/postgres/kernelstore"
	d "gxb.local/backend/v2/internal/domain/worldboss"
	"gxb.local/backend/v2/internal/foundation/payload"
	"gxb.local/backend/v2/internal/foundation/tx"
)

const cycleColumns = `revision,document::text,document_version,document_sha256,command_key,applied_command,COALESCE(restored_from,0),applied_at`

// LockCycleHeadTx locks the one head row every cycle writer appends from, so
// the next revision and the expected-revision check are serialized.
func (Store) LockCycleHeadTx(ctx context.Context, t tx.Tx) (int64, error) {
	if t == nil {
		return 0, d.ErrUnavailable
	}
	var revision int64
	err := t.QueryRow(ctx, `SELECT revision FROM worldboss_cycle_tuning WHERE singleton FOR UPDATE`).Scan(&revision)
	if errors.Is(err, kernelstore.ErrNoRows) {
		return 0, d.ErrUnavailable
	}
	return revision, err
}

// CycleRevisionTx reads one immutable history revision for restore.
func (Store) CycleRevisionTx(ctx context.Context, q tx.Queryer, revision int64) (d.CycleRevision, bool, error) {
	if q == nil || revision < 1 {
		return d.CycleRevision{}, false, d.ErrInvalid
	}
	return scanCycleRevision(q.QueryRow(ctx, `SELECT `+cycleColumns+` FROM worldboss_cycle_history WHERE revision=$1`, revision))
}

// cycleHistorySQL reads the newest revisions as one JSON array, newest first.
const cycleHistorySQL = `
SELECT COALESCE(json_agg(row_to_json(entry)),'[]'::json) FROM (
  SELECT revision,document::text AS document,document_version,document_sha256,command_key,applied_command,COALESCE(restored_from,0) AS restored_from,applied_at
  FROM worldboss_cycle_history
  ORDER BY revision DESC
  LIMIT $1
) entry`

// CycleRevisionHistoryTx reads at most limit revisions, newest first.
func (Store) CycleRevisionHistoryTx(ctx context.Context, q tx.Queryer, limit int) ([]d.CycleRevision, error) {
	if q == nil || limit < 1 {
		return nil, d.ErrUnavailable
	}
	var raw string
	if err := q.QueryRow(ctx, cycleHistorySQL, limit).Scan(&raw); err != nil {
		return nil, err
	}
	var rows []struct {
		Revision     int64     `json:"revision"`
		Document     string    `json:"document"`
		Version      int16     `json:"document_version"`
		Digest       string    `json:"document_sha256"`
		CommandKey   string    `json:"command_key"`
		Command      string    `json:"applied_command"`
		RestoredFrom int64     `json:"restored_from"`
		AppliedAt    time.Time `json:"applied_at"`
	}
	if err := json.Unmarshal([]byte(raw), &rows); err != nil {
		return nil, err
	}
	history := make([]d.CycleRevision, 0, len(rows))
	for _, row := range rows {
		stored, err := decodeCycleRevision(row.Revision, row.Document, row.Version, row.Digest, row.CommandKey, row.Command, row.RestoredFrom, row.AppliedAt)
		if err != nil {
			return nil, err
		}
		history = append(history, stored)
	}
	return history, nil
}

// InsertCycleRevisionTx appends revision and moves the head singleton in the
// command's transaction. The generated document_sha256 covers the stored bytes.
func (Store) InsertCycleRevisionTx(ctx context.Context, t tx.Tx, revision d.CycleRevision) (int64, error) {
	if t == nil || revision.Revision < 2 || revision.CommandKey == "" || !validCycleCommand(revision.Command) || revision.AppliedAt.IsZero() {
		return 0, d.ErrInvalid
	}
	if err := revision.Document.Validate(); err != nil {
		return 0, err
	}
	raw, version, err := payload.Encode(revision.Document)
	if err != nil {
		return 0, err
	}
	if _, err = t.Exec(ctx, `INSERT INTO worldboss_cycle_history(revision,document,document_version,command_key,applied_command,restored_from,applied_at)VALUES($1,$2::jsonb,$3,$4,$5,NULLIF($6,0),$7)`,
		revision.Revision, string(raw), version, revision.CommandKey, revision.Command, revision.RestoredFrom, revision.AppliedAt.UTC()); err != nil {
		return 0, err
	}
	tag, err := t.Exec(ctx, `UPDATE worldboss_cycle_tuning SET revision=$1,updated_at=$2 WHERE singleton`, revision.Revision, revision.AppliedAt.UTC())
	if err == nil && tag.RowsAffected() != 1 {
		return 0, d.ErrUnavailable
	}
	return revision.Revision, err
}

func validCycleCommand(name string) bool {
	return name == "worldboss.set_cycle" || name == "worldboss.cycle.restore"
}

func scanCycleRevision(row tx.Row) (d.CycleRevision, bool, error) {
	var revision int64
	var raw, digest, commandKey, command string
	var version int16
	var restoredFrom int64
	var appliedAt time.Time
	err := row.Scan(&revision, &raw, &version, &digest, &commandKey, &command, &restoredFrom, &appliedAt)
	if errors.Is(err, kernelstore.ErrNoRows) {
		return d.CycleRevision{}, false, nil
	}
	if err != nil {
		return d.CycleRevision{}, false, err
	}
	stored, err := decodeCycleRevision(revision, raw, version, digest, commandKey, command, restoredFrom, appliedAt)
	return stored, err == nil, err
}

func decodeCycleRevision(revision int64, raw string, version int16, digest, commandKey, command string, restoredFrom int64, appliedAt time.Time) (d.CycleRevision, error) {
	stored := d.CycleRevision{Revision: revision, Digest: digest, CommandKey: commandKey, Command: command, RestoredFrom: restoredFrom}
	if err := payload.Decode("worldboss_cycle_history", version, []byte(raw), &stored.Document); err != nil {
		return d.CycleRevision{}, err
	}
	sum := sha256.Sum256([]byte(raw))
	if hex.EncodeToString(sum[:]) != digest {
		return d.CycleRevision{}, d.ErrInvalid
	}
	stored.AppliedAt = appliedAt.UTC()
	return stored, nil
}
