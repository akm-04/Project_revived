package shop

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"time"

	"gxb.local/backend/v2/internal/application/operator"
	d "gxb.local/backend/v2/internal/domain/shop"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// Commands of the shop tuning overlay (I11A_OPERATOR_COMMANDS_V1 ruling 10):
// the D476 overlay gains the same writer family tuning.recharge.* has.
const (
	CommandTuningSet     = "tuning.shop.set"
	CommandTuningRestore = "tuning.shop.restore"
	CommandTuningReset   = "tuning.shop.reset"
)

// Stable refusal codes of the shop overlay's writers.
const (
	CodeTuningPayloadInvalid   = "TUNING_SHOP_INVALID"
	CodeTuningRevisionRequired = "TUNING_SHOP_REVISION_REQUIRED"
	CodeTuningRevisionUnknown  = "TUNING_SHOP_REVISION_UNKNOWN"
	CodeTuningScopeNotGlobal   = "TUNING_SHOP_SCOPE_GLOBAL_ONLY"
)

// maxTuningRevision bounds the restore field; history revisions are small
// sequence numbers, so the bound only keeps the GUI numeric field finite.
const maxTuningRevision int64 = 1 << 62

// maxTuningValue bounds the GUI numeric fields; no shop price or quantity is
// anywhere near it.
const maxTuningValue int64 = 1 << 40

// TuningRevision is one append-only row of operator_tuning_history for the
// shop overlay.
type TuningRevision struct {
	Revision     int64
	Document     d.MarketTuning
	Digest       string
	CommandKey   string
	Command      string
	RestoredFrom int64
	AppliedAt    time.Time
}

// TuningStore is the shop overlay port. The writer transaction locks the
// current revision through TuningRevisionCurrentTx before it appends the next
// one and upserts the shop_tuning singleton.
type TuningStore interface {
	TuningRevisionCurrentTx(context.Context, tx.Queryer, bool) (TuningRevision, bool, error)
	TuningRevisionTx(context.Context, tx.Queryer, int64) (TuningRevision, bool, error)
	TuningRevisionHistoryTx(context.Context, tx.Queryer, int) ([]TuningRevision, error)
	InsertTuningRevisionTx(context.Context, tx.Tx, TuningRevision) error
}

// TuningContent loads the active revision, its shop catalog and the item kinds
// inside the writer transaction, so a write is validated against the content
// the gameplay read will use.
type TuningContent interface {
	ActiveRevision(context.Context, tx.Queryer) (string, error)
	ShopCatalogTx(context.Context, tx.Queryer, string) (d.Catalog, error)
	ItemKindsTx(context.Context, tx.Queryer, string, []int64) (map[int64]int64, error)
}

// TuningCommands applies the three tuning.shop writers on the operator bus.
// Every write is one transaction: the bus audit row, the history revision and
// the shop_tuning singleton commit or roll back together.
type TuningCommands struct {
	Store   TuningStore
	Content TuningContent
}

// TuningResult is the command and current-read reply; it carries the document
// now in force, so a caller never has to guess from its payload.
type TuningResult struct {
	Revision     int64          `json:"revision"`
	Document     d.MarketTuning `json:"document"`
	Source       string         `json:"source"`
	RestoredFrom int64          `json:"restored_from,omitempty"`
	CommandKey   string         `json:"command_key"`
	AppliedAt    time.Time      `json:"applied_at"`
}

// Handlers registers set, restore and reset.
func (commands TuningCommands) Handlers() map[string]operator.Handler {
	return map[string]operator.Handler{
		CommandTuningSet:     commands.setHandler,
		CommandTuningRestore: commands.restoreHandler,
		CommandTuningReset:   commands.resetHandler,
	}
}

func (commands TuningCommands) setHandler(ctx context.Context, scope tx.Scope, command operator.Command) (any, error) {
	document, err := decodeTuningDocument(command.Payload)
	if err != nil {
		return nil, operator.Refuse(CodeTuningPayloadInvalid, err.Error(), nil)
	}
	return commands.appendRevision(ctx, scope, command, CommandTuningSet, document, 0, true)
}

func (commands TuningCommands) restoreHandler(ctx context.Context, scope tx.Scope, command operator.Command) (any, error) {
	target, err := decodeTuningRestoreRevision(command.Payload)
	if err != nil {
		return nil, operator.Refuse(CodeTuningPayloadInvalid, err.Error(), nil)
	}
	if commands.Store == nil || scope.Tx == nil {
		return nil, operator.ErrUnavailable
	}
	if refusal := requireTuningGlobalScope(command); refusal != nil {
		return nil, refusal
	}
	current, found, err := commands.Store.TuningRevisionCurrentTx(ctx, scope.Tx, true)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, operator.ErrUnavailable
	}
	if refusal := requireTuningExpectedRevision(command, current.Revision); refusal != nil {
		return nil, refusal
	}
	previous, found, err := commands.Store.TuningRevisionTx(ctx, scope.Tx, target)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, operator.Refuse(CodeTuningRevisionUnknown, "no shop tuning revision has that number", map[string]int64{"revision": target})
	}
	if err = commands.validateTuningCatalog(ctx, scope, previous.Document); err != nil {
		return nil, err
	}
	return commands.insertRevision(ctx, scope, command, CommandTuningRestore, previous.Document, target, current.Revision)
}

func (commands TuningCommands) resetHandler(ctx context.Context, scope tx.Scope, command operator.Command) (any, error) {
	if err := decodeTuningEmptyPayload(command.Payload); err != nil {
		return nil, operator.Refuse(CodeTuningPayloadInvalid, err.Error(), nil)
	}
	return commands.appendRevision(ctx, scope, command, CommandTuningReset, FactoryTuning(), 0, false)
}

// appendRevision applies set and reset: draw the next revision and write it.
// set validates against the catalog; the factory document has no row to check.
func (commands TuningCommands) appendRevision(ctx context.Context, scope tx.Scope, command operator.Command, name string, document d.MarketTuning, restoredFrom int64, validate bool) (any, error) {
	if commands.Store == nil || scope.Tx == nil {
		return nil, operator.ErrUnavailable
	}
	if refusal := requireTuningGlobalScope(command); refusal != nil {
		return nil, refusal
	}
	current, found, err := commands.Store.TuningRevisionCurrentTx(ctx, scope.Tx, true)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, operator.ErrUnavailable
	}
	if refusal := requireTuningExpectedRevision(command, current.Revision); refusal != nil {
		return nil, refusal
	}
	if validate {
		if err = commands.validateTuningCatalog(ctx, scope, document); err != nil {
			return nil, err
		}
	}
	return commands.insertRevision(ctx, scope, command, name, document, restoredFrom, current.Revision)
}

// validateTuningCatalog runs the owner-domain catalog gate before a write, so a
// typo or a catalog change keeps the last good overlay in force.
func (commands TuningCommands) validateTuningCatalog(ctx context.Context, scope tx.Scope, document d.MarketTuning) error {
	if len(document.Rows) == 0 {
		return nil
	}
	if commands.Content == nil || scope.Tx == nil {
		return operator.ErrUnavailable
	}
	revision, err := commands.Content.ActiveRevision(ctx, scope.Tx)
	if err != nil {
		return err
	}
	catalog, err := commands.Content.ShopCatalogTx(ctx, scope.Tx, revision)
	if err != nil {
		return err
	}
	tuning := d.Tuning{Rows: document.Rows}
	if err = d.ValidateTuning(catalog, tuning); err != nil {
		return operator.Refuse(CodeTuningPayloadInvalid, "an overlay row names an unknown shop row, a row that is not stone-priced, or an invalid value", nil)
	}
	stoneIDs := tuningStoneIDs(tuning)
	if len(stoneIDs) == 0 {
		return nil
	}
	known, err := commands.knownItems(ctx, scope, revision, stoneIDs)
	if err != nil {
		return err
	}
	if err = d.ValidateTuningKnownItems(tuning, known); err != nil {
		return operator.Refuse(CodeTuningPayloadInvalid, "stone_id is not a known item in the active content", nil)
	}
	return nil
}

// maxItemKindBatch matches the content store's one-lookup bound.
const maxItemKindBatch = 1000

func (commands TuningCommands) knownItems(ctx context.Context, scope tx.Scope, revision string, itemIDs []int64) (map[int64]int64, error) {
	known := make(map[int64]int64, len(itemIDs))
	for start := 0; start < len(itemIDs); start += maxItemKindBatch {
		batch, err := commands.Content.ItemKindsTx(ctx, scope.Tx, revision, itemIDs[start:min(start+maxItemKindBatch, len(itemIDs))])
		if err != nil {
			return nil, err
		}
		for id, kind := range batch {
			known[id] = kind
		}
	}
	return known, nil
}

func tuningStoneIDs(tuning d.Tuning) []int64 {
	seen := map[int64]struct{}{}
	ids := make([]int64, 0, len(tuning.Rows))
	for _, row := range tuning.Rows {
		if row.StoneID == nil {
			continue
		}
		if _, duplicate := seen[*row.StoneID]; duplicate {
			continue
		}
		seen[*row.StoneID] = struct{}{}
		ids = append(ids, *row.StoneID)
	}
	return ids
}

// insertRevision appends currentRevision+1 in the caller's transaction. The
// stored document carries the revision the history row and the singleton
// carry, so a restored or factory document is renumbered on write.
func (commands TuningCommands) insertRevision(ctx context.Context, scope tx.Scope, command operator.Command, name string, document d.MarketTuning, restoredFrom, currentRevision int64) (any, error) {
	row := TuningRevision{
		Revision:     currentRevision + 1,
		Document:     document,
		CommandKey:   command.Envelope.SemanticKey,
		Command:      name,
		RestoredFrom: restoredFrom,
		AppliedAt:    scope.Operation.StartedAt.UTC(),
	}
	row.Document.Revision = row.Revision
	if err := commands.Store.InsertTuningRevisionTx(ctx, scope.Tx, row); err != nil {
		return nil, err
	}
	return TuningResult{
		Revision:     row.Revision,
		Document:     row.Document,
		Source:       row.Command,
		RestoredFrom: row.RestoredFrom,
		CommandKey:   row.CommandKey,
		AppliedAt:    row.AppliedAt,
	}, nil
}

func requireTuningGlobalScope(command operator.Command) *operator.Refusal {
	if command.Envelope.Scope != "global" {
		return operator.Refuse(CodeTuningScopeNotGlobal, "shop tuning is one global document; scope must be global", nil)
	}
	return nil
}

func requireTuningExpectedRevision(command operator.Command, current int64) *operator.Refusal {
	if command.Envelope.ExpectedRevision == nil {
		return operator.Refuse(CodeTuningRevisionRequired, "expected_revision is required for a tuning change", map[string]int64{"current_revision": current})
	}
	if *command.Envelope.ExpectedRevision != current {
		return operator.StaleRevision(current)
	}
	return nil
}

func decodeTuningDocument(raw json.RawMessage) (d.MarketTuning, error) {
	var document d.MarketTuning
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&document); err != nil {
		return d.MarketTuning{}, errors.New("the payload must be one shop tuning document")
	}
	if err := d.ValidateTuningDocument(document); err != nil {
		return d.MarketTuning{}, errors.New("the revision, shop type, index, duplicate rows or values are invalid")
	}
	return document, nil
}

func decodeTuningRestoreRevision(raw json.RawMessage) (int64, error) {
	var payload struct {
		Revision int64 `json:"revision"`
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&payload); err != nil {
		return 0, errors.New("the payload must be {revision}")
	}
	if payload.Revision < 1 {
		return 0, errors.New("revision must be a positive history revision")
	}
	return payload.Revision, nil
}

func decodeTuningEmptyPayload(raw json.RawMessage) error {
	var payload struct{}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&payload); err != nil {
		return errors.New("reset takes an empty payload")
	}
	return nil
}
