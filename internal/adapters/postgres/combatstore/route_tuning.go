package combatstore

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"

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
