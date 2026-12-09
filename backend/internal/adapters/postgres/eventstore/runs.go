package eventstore

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"time"

	"gxb.local/backend/v2/internal/adapters/postgres/kernelstore"
	"gxb.local/backend/v2/internal/domain/events"
	"gxb.local/backend/v2/internal/domain/events/skinrun"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// SkinRunTable is the control-plane table of staged skin-event runs.
const SkinRunTable = "event_skin_runs"

// InsertSkinRunTx stores one immutable run. The caller passes the canonical
// definition bytes; the store re-hashes them so a row can never disagree with
// its own sha256.
func (Store) InsertSkinRunTx(ctx context.Context, transaction tx.Tx, stored skinrun.Stored) (int64, error) {
	if transaction == nil || stored.Template == "" || stored.ActivityID <= 0 || stored.Name == "" || len(stored.DefinitionBytes) == 0 || stored.CreatedAt.IsZero() || stored.StagedBy == "" {
		return 0, errInvalid
	}
	definition, err := skinrun.ParseDefinition(stored.DefinitionBytes)
	if err != nil {
		return 0, errInvalid
	}
	if definition.Template != stored.Template || definition.ActivityID != stored.ActivityID || definition.Name != stored.Name {
		return 0, errInvalid
	}
	if err := skinrun.Validate(definition); err != nil {
		return 0, err
	}
	canonical, err := skinrun.DefinitionBytes(definition)
	if err != nil {
		return 0, errInvalid
	}
	sum := sha256.Sum256(canonical)
	digest := hex.EncodeToString(sum[:])
	if stored.SHA256 != "" && stored.SHA256 != digest {
		return 0, errInvalid
	}
	var id int64
	err = transaction.QueryRow(ctx, "INSERT INTO event_skin_runs(template,activity_id,name,definition,sha256,created_at,staged_by) VALUES($1,$2,$3,$4::jsonb,$5,$6,$7) RETURNING run_id",
		stored.Template, stored.ActivityID, stored.Name, string(canonical), digest, stored.CreatedAt.UTC(), stored.StagedBy,
	).Scan(&id)
	if err != nil {
		return 0, err
	}
	return id, nil
}

const selectSkinRun = "SELECT run_id,template,activity_id,name,definition::text,sha256,created_at,staged_by FROM event_skin_runs WHERE run_id=$1"

// SkinRunTx reads one staged run by id; absent is (nil, nil).
func (Store) SkinRunTx(ctx context.Context, query tx.Queryer, runID int64) (*skinrun.Stored, error) {
	if query == nil || runID <= 0 {
		return nil, errInvalid
	}
	var id, activityID int64
	var template, name, definitionText, digest, stagedBy string
	var createdAt time.Time
	err := query.QueryRow(ctx, selectSkinRun, runID).Scan(&id, &template, &activityID, &name, &definitionText, &digest, &createdAt, &stagedBy)
	if errors.Is(err, kernelstore.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	stored, err := decodeStoredSkinRun(id, template, activityID, name, []byte(definitionText), digest, createdAt, stagedBy)
	if err != nil {
		return nil, err
	}
	return &stored, nil
}

const selectSkinRuns = "SELECT COALESCE(jsonb_agg(jsonb_build_object('run_id',run_id,'template',template,'activity_id',activity_id,'name',name,'definition',definition::text,'sha256',sha256,'created_at',created_at,'staged_by',staged_by) ORDER BY run_id DESC),'[]'::jsonb)::text FROM (SELECT * FROM event_skin_runs WHERE ($1::bigint = 0 OR run_id < $1) ORDER BY run_id DESC LIMIT $2) runs"

type storedSkinRunRow struct {
	RunID      int64     `json:"run_id"`
	Template   string    `json:"template"`
	ActivityID int64     `json:"activity_id"`
	Name       string    `json:"name"`
	Definition string    `json:"definition"`
	SHA256     string    `json:"sha256"`
	CreatedAt  time.Time `json:"created_at"`
	StagedBy   string    `json:"staged_by"`
}

// ListSkinRunsTx lists staged runs newest first after the given cursor.
func (Store) ListSkinRunsTx(ctx context.Context, query tx.Queryer, limit int, afterRunID int64) ([]skinrun.Stored, error) {
	if query == nil || limit <= 0 || limit > 200 || afterRunID < 0 {
		return nil, errInvalid
	}
	var raw string
	if err := query.QueryRow(ctx, selectSkinRuns, afterRunID, limit).Scan(&raw); err != nil {
		return nil, err
	}
	var rows []storedSkinRunRow
	if err := json.Unmarshal([]byte(raw), &rows); err != nil {
		return nil, err
	}
	out := make([]skinrun.Stored, 0, len(rows))
	for _, row := range rows {
		stored, err := decodeStoredSkinRun(row.RunID, row.Template, row.ActivityID, row.Name, []byte(row.Definition), row.SHA256, row.CreatedAt, row.StagedBy)
		if err != nil {
			return nil, err
		}
		out = append(out, stored)
	}
	return out, nil
}

func decodeStoredSkinRun(id int64, template string, activityID int64, name string, storedText []byte, digest string, createdAt time.Time, stagedBy string) (skinrun.Stored, error) {
	definition, err := skinrun.ParseDefinition(storedText)
	if err != nil {
		return skinrun.Stored{}, errInvalid
	}
	if definition.Template != template || definition.ActivityID != activityID || definition.Name != name {
		return skinrun.Stored{}, errInvalid
	}
	if err := skinrun.Validate(definition); err != nil {
		return skinrun.Stored{}, err
	}
	// jsonb re-serialises the document, so the run sha256 covers the canonical
	// Go encoding, never the storage text (which is not byte-stable).
	canonical, err := skinrun.DefinitionBytes(definition)
	if err != nil {
		return skinrun.Stored{}, errInvalid
	}
	sum := sha256.Sum256(canonical)
	if hex.EncodeToString(sum[:]) != digest {
		return skinrun.Stored{}, errInvalid
	}
	return skinrun.Stored{
		RunID: id, Template: template, ActivityID: activityID, Name: name, Definition: definition,
		DefinitionBytes: canonical, SHA256: digest, CreatedAt: createdAt.UTC(), StagedBy: stagedBy,
	}, nil
}

const selectActiveRunPins = "SELECT COALESCE(jsonb_agg(" + occurrenceColumns + " ORDER BY id),'[]'::jsonb)::text FROM event_occurrences WHERE activity_id=$1 AND run_id IS NOT NULL AND cancelled_at IS NULL AND settled_at IS NULL AND starts_at <= $2 AND (ends_at IS NULL OR ends_at > $2 OR claim_until > $2)"

// ActiveRunPinsTx reads the RUNNING or CLAIM_WINDOW occurrences of one
// activity that carry a run pin (I11A_SKIN_EVENT_BUILDER_V1 rule 6b/6c).
func (Store) ActiveRunPinsTx(ctx context.Context, query tx.Queryer, activityID int64, at time.Time) ([]events.Occurrence, error) {
	if query == nil || activityID <= 0 || at.IsZero() {
		return nil, errInvalid
	}
	var raw string
	if err := query.QueryRow(ctx, selectActiveRunPins, activityID, at.UTC()).Scan(&raw); err != nil {
		return nil, err
	}
	return decodeOccurrences(raw)
}
