package combatstore

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"time"

	"gxb.local/backend/v2/internal/adapters/postgres/kernelstore"
	app "gxb.local/backend/v2/internal/application/combat"
	d "gxb.local/backend/v2/internal/domain/combat"
	"gxb.local/backend/v2/internal/foundation/payload"
	"gxb.local/backend/v2/internal/foundation/tx"
)

const routeTuningColumns = `revision,payload::text,payload_version,payload_sha256,command_key,applied_command,COALESCE(restored_from,0),applied_at`

func scanRouteTuning(row tx.Row) (app.RouteTuningRevision, bool, error) {
	var stored app.RouteTuningRevision
	var raw string
	var version int16
	err := row.Scan(&stored.Revision, &raw, &version, &stored.Digest, &stored.CommandKey, &stored.Command, &stored.RestoredFrom, &stored.AppliedAt)
	if errors.Is(err, kernelstore.ErrNoRows) {
		return app.RouteTuningRevision{}, false, nil
	}
	if err != nil {
		return app.RouteTuningRevision{}, false, err
	}
	if err := payload.Decode("combat_route_tuning", version, []byte(raw), &stored.Tuning); err != nil {
		return app.RouteTuningRevision{}, true, err
	}
	d.NormalizeRouteTuning(&stored.Tuning)
	sum := sha256.Sum256([]byte(raw))
	if hex.EncodeToString(sum[:]) != stored.Digest {
		return app.RouteTuningRevision{}, true, d.ErrIntegrity
	}
	stored.AppliedAt = stored.AppliedAt.UTC()
	return stored, true, nil
}

// RouteTuningCurrentTx reads the newest revision; lock takes the row the next
// append must follow, so every writer serializes on it.
func (Store) RouteTuningCurrentTx(c context.Context, q tx.Queryer, lock bool) (app.RouteTuningRevision, bool, error) {
	if q == nil {
		return app.RouteTuningRevision{}, false, d.ErrInvalid
	}
	query := `SELECT ` + routeTuningColumns + ` FROM combat_route_tuning ORDER BY revision DESC LIMIT 1`
	if lock {
		query += ` FOR UPDATE`
	}
	return scanRouteTuning(q.QueryRow(c, query))
}

// RouteTuningRevisionTx reads one immutable history revision for restore.
func (Store) RouteTuningRevisionTx(c context.Context, q tx.Queryer, revision int64) (app.RouteTuningRevision, bool, error) {
	if q == nil || revision < 1 {
		return app.RouteTuningRevision{}, false, d.ErrInvalid
	}
	return scanRouteTuning(q.QueryRow(c, `SELECT `+routeTuningColumns+` FROM combat_route_tuning WHERE revision=$1`, revision))
}

// routeTuningHistorySQL reads the newest revisions as one JSON array, matching
// the bounded-read pattern the bench sample query uses. Newest first.
const routeTuningHistorySQL = `
SELECT COALESCE(json_agg(row_to_json(entry)),'[]'::json) FROM (
  SELECT revision,payload::text AS payload,payload_version,payload_sha256,command_key,applied_command,COALESCE(restored_from,0) AS restored_from,applied_at
  FROM combat_route_tuning
  ORDER BY revision DESC
  LIMIT $1
) entry`

// RouteTuningHistoryTx reads at most limit history revisions, newest first.
func (Store) RouteTuningHistoryTx(c context.Context, q tx.Queryer, limit int) ([]app.RouteTuningRevision, error) {
	if q == nil || limit < 1 || limit > app.MaxRouteRevisionLimit {
		return nil, d.ErrInvalid
	}
	var raw string
	if err := q.QueryRow(c, routeTuningHistorySQL, limit).Scan(&raw); err != nil {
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
	history := make([]app.RouteTuningRevision, 0, len(rows))
	for _, row := range rows {
		var tuning d.RouteTuning
		if err := payload.Decode("combat_route_tuning", row.Version, []byte(row.Payload), &tuning); err != nil {
			return nil, err
		}
		d.NormalizeRouteTuning(&tuning)
		sum := sha256.Sum256([]byte(row.Payload))
		if hex.EncodeToString(sum[:]) != row.Digest {
			return nil, d.ErrIntegrity
		}
		history = append(history, app.RouteTuningRevision{
			Revision: row.Revision, Tuning: tuning, Digest: row.Digest, CommandKey: row.CommandKey,
			Command: row.Command, RestoredFrom: row.RestoredFrom, AppliedAt: row.AppliedAt.UTC(),
		})
	}
	return history, nil
}

// InsertRouteTuningTx appends one revision in the command's transaction; the
// generated payload_sha256 column covers the stored document bytes.
func (Store) InsertRouteTuningTx(c context.Context, t tx.Tx, row app.RouteTuningRevision) error {
	if t == nil || row.Revision < 2 || row.CommandKey == "" || row.Command == "" || row.AppliedAt.IsZero() {
		return d.ErrInvalid
	}
	raw, version, err := payload.Encode(row.Tuning)
	if err != nil {
		return err
	}
	_, err = t.Exec(c, `INSERT INTO combat_route_tuning(revision,payload,payload_version,command_key,applied_command,restored_from,applied_at)VALUES($1,$2::jsonb,$3,$4,$5,NULLIF($6,0),$7)`,
		row.Revision, string(raw), version, row.CommandKey, row.Command, row.RestoredFrom, row.AppliedAt)
	return err
}
