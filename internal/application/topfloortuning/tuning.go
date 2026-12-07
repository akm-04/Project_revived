package topfloortuning

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"sort"

	d "gxb.local/backend/v2/internal/domain/topfloor"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// TuningDocument is the stored Top Floor task-ban overlay (D476, CPO-14). The
// rows add to the source rotation bans and, while a revision is in force, are
// exactly the contents of top_floor_task_bans.
type TuningDocument struct {
	Version int            `json:"version"`
	Bans    []TuningBanRow `json:"bans"`
	// SealHeroOpen is the global D515 switch; absent means false and closing it never clears a stored seal.
	SealHeroOpen bool `json:"seal_hero_open,omitempty"`
}

// TuningBanRow is one (mode, rotation) ban set of the overlay.
type TuningBanRow struct {
	ModeID         int64   `json:"mode_id"`
	RotationNumber int64   `json:"rotation_number"`
	BannedTableIDs []int64 `json:"banned_table_ids"`
}

// Bounds of one overlay document. Real rotations use six modes, one current
// rotation and the source's small ban sets, so neither bound is reachable.
const (
	MaxTuningBanRows              = 64
	MaxTuningBanIDs               = 64
	MaxTuningRotationNumber int64 = 1_000_000_000
)

// ErrTuningCorrupt marks a history row that does not decode or match its
// digest; the read refuses instead of serving an overlay nobody wrote.
var ErrTuningCorrupt = errors.New("topfloor: tuning history row is invalid")

// TuningStore is the Top Floor overlay port. The writer transaction locks the
// current history revision through TuningRevisionCurrentTx before it appends
// the next one and replaces top_floor_task_bans.
type TuningStore interface {
	TuningRevisionCurrentTx(context.Context, tx.Queryer, bool) (TuningRevision, bool, error)
	TuningRevisionTx(context.Context, tx.Queryer, int64) (TuningRevision, bool, error)
	TuningRevisionHistoryTx(context.Context, tx.Queryer, int) ([]TuningRevision, error)
	InsertTuningRevisionTx(context.Context, tx.Tx, TuningRevision) error
}

// decodeTuningDocument is the one strict decode the writer and the restore
// validation share. It refuses unknown fields, a bad version, out-of-range or
// duplicate rows and ids, and normalises the accepted document so its digest
// does not depend on the operator's row order.
func decodeTuningDocument(raw json.RawMessage) (TuningDocument, error) {
	document := TuningDocument{}
	if err := decodeTuningStrict(raw, &document); err != nil {
		return TuningDocument{}, errors.New("the payload must be one Top Floor task-ban tuning document")
	}
	return normaliseTuningDocument(document)
}

func normaliseTuningDocument(document TuningDocument) (TuningDocument, error) {
	if document.Version != 1 {
		return TuningDocument{}, errors.New("the document version must be 1")
	}
	if len(document.Bans) > MaxTuningBanRows {
		return TuningDocument{}, errors.New("the document has too many ban rows")
	}
	if document.Bans == nil {
		document.Bans = []TuningBanRow{}
	}
	seenPairs := make(map[[2]int64]bool, len(document.Bans))
	for rowIndex := range document.Bans {
		row := &document.Bans[rowIndex]
		if row.ModeID < d.TaskModeSingle || row.ModeID > d.TaskModeCamp {
			return TuningDocument{}, errors.New("mode_id must be 1 to 6")
		}
		if row.RotationNumber < 1 || row.RotationNumber > MaxTuningRotationNumber {
			return TuningDocument{}, errors.New("rotation_number is outside its bounds")
		}
		if len(row.BannedTableIDs) < 1 || len(row.BannedTableIDs) > MaxTuningBanIDs {
			return TuningDocument{}, errors.New("banned_table_ids must name 1 to 64 tables")
		}
		pair := [2]int64{row.ModeID, row.RotationNumber}
		if seenPairs[pair] {
			return TuningDocument{}, errors.New("a mode and rotation row is declared twice")
		}
		seenPairs[pair] = true
		seenIDs := make(map[int64]bool, len(row.BannedTableIDs))
		for _, table := range row.BannedTableIDs {
			if table <= 0 {
				return TuningDocument{}, errors.New("every banned table id must be positive")
			}
			if seenIDs[table] {
				return TuningDocument{}, errors.New("a banned table id is declared twice in one row")
			}
			seenIDs[table] = true
		}
		sort.Slice(row.BannedTableIDs, func(left, right int) bool { return row.BannedTableIDs[left] < row.BannedTableIDs[right] })
	}
	sort.Slice(document.Bans, func(left, right int) bool {
		if document.Bans[left].ModeID != document.Bans[right].ModeID {
			return document.Bans[left].ModeID < document.Bans[right].ModeID
		}
		return document.Bans[left].RotationNumber < document.Bans[right].RotationNumber
	})
	return document, nil
}

// decodeTuningStrict decodes the writer's small control payloads with the same
// unknown-field and trailing-data rules as the overlay document.
func decodeTuningStrict(raw json.RawMessage, target any) error {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return err
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return errors.New("trailing data after the JSON value")
	}
	return nil
}
