// Package campaigndrop owns the operator campaign drop multiplier overlay:
// tuning.campaigndrop.set/restore/reset and the get/status/revisions reads.
// Campaign reads the document inside each fresh drop transaction and turns
// every row into a synthetic campaign.drop_multiplier hook (D5, CPO-15).
package campaigndrop

import (
	"context"
	"errors"
	"sort"
	"time"

	eventsdomain "gxb.local/backend/v2/internal/domain/events"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// Document is the stored campaign drop multiplier overlay. An empty ItemKinds
// row multiplies every item kind the event hook can name.
type Document struct {
	Version int   `json:"version"`
	Rows    []Row `json:"rows"`
}

// Row is one scope multiplier of the overlay, using the event hook's item-kind
// ids.
type Row struct {
	Scope      string  `json:"scope"`
	ItemKinds  []int64 `json:"item_kinds"`
	Multiplier int64   `json:"multiplier"`
}

// MaxRows bounds one document. The product has two scopes and a handful of
// kinds per scope, so the cap is never reachable.
const MaxRows = 20

// ErrInvalidDocument marks a document the campaign drop law could not apply.
var ErrInvalidDocument = errors.New("campaigndrop: invalid document")

// FactoryDocument is the stored factory revision: no rows, so the source drop
// law serves unchanged.
func FactoryDocument() Document {
	return Document{Version: 1, Rows: []Row{}}
}

// Validate refuses a scope, kind or multiplier the event hook would refuse, and
// a document over the row cap.
func (document Document) Validate() error {
	if document.Version != 1 {
		return errors.New("the document version must be 1")
	}
	if len(document.Rows) > MaxRows {
		return errors.New("the document has too many rows")
	}
	for _, row := range document.Rows {
		if row.Scope != "normal" && row.Scope != "elite" {
			return errors.New("scope must be normal or elite")
		}
		if row.Multiplier < 1 || row.Multiplier > eventsdomain.MaxDropMultiplier {
			return errors.New("multiplier is outside its bounds")
		}
		seen := make(map[int64]struct{}, len(row.ItemKinds))
		for _, kind := range row.ItemKinds {
			if kind <= 0 {
				return errors.New("every item kind must be positive")
			}
			if _, duplicate := seen[kind]; duplicate {
				return errors.New("an item kind is declared twice in one row")
			}
			seen[kind] = struct{}{}
		}
	}
	return nil
}

// normaliseDocument validates and then sorts the document, so its digest does
// not depend on the operator's row or kind order.
func normaliseDocument(document Document) (Document, error) {
	if err := document.Validate(); err != nil {
		return Document{}, err
	}
	if document.Rows == nil {
		document.Rows = []Row{}
	}
	for index := range document.Rows {
		sort.Slice(document.Rows[index].ItemKinds, func(left, right int) bool {
			return document.Rows[index].ItemKinds[left] < document.Rows[index].ItemKinds[right]
		})
	}
	sort.Slice(document.Rows, func(left, right int) bool {
		return tuningRowLess(document.Rows[left], document.Rows[right])
	})
	return document, nil
}

// tuningRowLess orders rows by scope, then multiplier, then kinds, so the same
// logical document always encodes to the same bytes.
func tuningRowLess(left, right Row) bool {
	if left.Scope != right.Scope {
		return left.Scope < right.Scope
	}
	if left.Multiplier != right.Multiplier {
		return left.Multiplier < right.Multiplier
	}
	for index := 0; index < min(len(left.ItemKinds), len(right.ItemKinds)); index++ {
		if left.ItemKinds[index] != right.ItemKinds[index] {
			return left.ItemKinds[index] < right.ItemKinds[index]
		}
	}
	return len(left.ItemKinds) < len(right.ItemKinds)
}

// TuningRevision is one append-only row of operator_tuning_history for the
// campaign drop overlay.
type TuningRevision struct {
	Revision     int64
	Document     Document
	Digest       string
	CommandKey   string
	Command      string
	RestoredFrom int64
	AppliedAt    time.Time
}

// Store is the overlay port. The writer transaction locks the current history
// head through TuningCurrentTx before it appends the next revision.
type Store interface {
	TuningCurrentTx(context.Context, tx.Queryer, bool) (TuningRevision, bool, error)
	TuningRevisionTx(context.Context, tx.Queryer, int64) (TuningRevision, bool, error)
	TuningHistoryTx(context.Context, tx.Queryer, int) ([]TuningRevision, error)
	InsertTuningRevisionTx(context.Context, tx.Tx, TuningRevision) error
}
