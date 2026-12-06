package socialexchange

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"gxb.local/backend/v2/internal/application/operator"
	domain "gxb.local/backend/v2/internal/domain/socialexchange"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// TuningDocument is the stored social-exchange overlay document. It is the
// same shape effectiveCatalog decodes, so the writer and the gameplay reader
// cannot drift.
type TuningDocument = tuning

// FactoryRevision is the settings revision of the factory (source-policy)
// document. The gameplay ignores an empty products list, so the factory leaves
// the source policy in force.
const FactoryRevision = "factory"

// Commands of the social-exchange tuning overlay
// (I11A_OPERATOR_COMMANDS_V1 ruling 10, CPO-14).
const (
	CommandTuningSet     = "tuning.socialexchange.set"
	CommandTuningRestore = "tuning.socialexchange.restore"
	CommandTuningReset   = "tuning.socialexchange.reset"
)

// Stable refusal codes of the social-exchange overlay's writers.
const (
	CodeTuningPayloadInvalid   = "TUNING_SOCIALEXCHANGE_INVALID"
	CodeTuningRevisionRequired = "TUNING_SOCIALEXCHANGE_REVISION_REQUIRED"
	CodeTuningRevisionUnknown  = "TUNING_SOCIALEXCHANGE_REVISION_UNKNOWN"
	CodeTuningScopeNotGlobal   = "TUNING_SOCIALEXCHANGE_SCOPE_GLOBAL_ONLY"
)

// maxTuningRevision bounds the restore field; history revisions are small
// sequence numbers, so the bound only keeps the GUI numeric field finite.
const maxTuningRevision int64 = 1 << 62

// TuningRevision is one append-only row of operator_tuning_history for the
// social-exchange overlay.
type TuningRevision struct {
	Revision     int64
	Document     TuningDocument
	Digest       string
	CommandKey   string
	Command      string
	RestoredFrom int64
	AppliedAt    time.Time
}

// TuningStore is the social-exchange overlay port. The writer transaction locks
// the current revision through TuningRevisionCurrentTx before it appends the
// next one and upserts the social_exchange_tuning singleton.
type TuningStore interface {
	TuningRevisionCurrentTx(context.Context, tx.Queryer, bool) (TuningRevision, bool, error)
	TuningRevisionTx(context.Context, tx.Queryer, int64) (TuningRevision, bool, error)
	TuningRevisionHistoryTx(context.Context, tx.Queryer, int) ([]TuningRevision, error)
	InsertTuningRevisionTx(context.Context, tx.Tx, TuningRevision) error
}

// TuningContent loads the active revision and the social-exchange catalog
// inside the writer transaction, so a write is validated against the content
// the gameplay read will use.
type TuningContent interface {
	ActiveRevision(context.Context, tx.Queryer) (string, error)
	SocialExchangeCatalogTx(context.Context, tx.Queryer, string) (domain.Catalog, error)
}

// TuningCommands applies the three tuning.socialexchange writers on the
// operator bus. Every write is one transaction: the bus audit row, the history
// revision and the social_exchange_tuning singleton commit or roll back
// together.
type TuningCommands struct {
	Store   TuningStore
	Content TuningContent
}

// TuningResult is the command and current-read reply; it carries the document
// now in force, so a caller never has to guess from its payload.
type TuningResult struct {
	Revision     int64          `json:"revision"`
	Document     TuningDocument `json:"document"`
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
		return nil, operator.Refuse(CodeTuningRevisionUnknown, "no social-exchange tuning revision has that number", map[string]int64{"revision": target})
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
func (commands TuningCommands) appendRevision(ctx context.Context, scope tx.Scope, command operator.Command, name string, document TuningDocument, restoredFrom int64, validate bool) (any, error) {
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

// validateTuningCatalog reuses the gameplay decode and product checks, so a
// document effectiveCatalog would ignore never reaches the singleton. The
// factory document is accepted because it deliberately keeps source policy.
func (commands TuningCommands) validateTuningCatalog(ctx context.Context, scope tx.Scope, document TuningDocument) error {
	if len(document.Products) == 0 {
		if document.Revision == FactoryRevision {
			return nil
		}
		return operator.Refuse(CodeTuningPayloadInvalid, "the overlay must override at least one product", nil)
	}
	if commands.Content == nil || scope.Tx == nil {
		return operator.ErrUnavailable
	}
	revision, err := commands.Content.ActiveRevision(ctx, scope.Tx)
	if err != nil {
		return err
	}
	catalog, err := commands.Content.SocialExchangeCatalogTx(ctx, scope.Tx, revision)
	if err != nil {
		return err
	}
	if err = catalog.Validate(); err != nil {
		return err
	}
	raw, err := json.Marshal(document)
	if err != nil {
		return err
	}
	if _, _, applied := effectiveCatalog(catalog, document.Products[0].ID, raw); applied != document.Revision {
		return operator.Refuse(CodeTuningPayloadInvalid, "a product, price, limit or item in the overlay is unknown or invalid", nil)
	}
	return nil
}

// insertRevision appends currentRevision+1 in the caller's transaction.
func (commands TuningCommands) insertRevision(ctx context.Context, scope tx.Scope, command operator.Command, name string, document TuningDocument, restoredFrom, currentRevision int64) (any, error) {
	row := TuningRevision{
		Revision:     currentRevision + 1,
		Document:     document,
		CommandKey:   command.Envelope.SemanticKey,
		Command:      name,
		RestoredFrom: restoredFrom,
		AppliedAt:    scope.Operation.StartedAt.UTC(),
	}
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
		return operator.Refuse(CodeTuningScopeNotGlobal, "social-exchange tuning is one global document; scope must be global", nil)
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

func decodeTuningDocument(raw json.RawMessage) (TuningDocument, error) {
	var document tuning
	if err := decodeStrict(raw, &document); err != nil {
		return TuningDocument{}, errors.New("the payload must be one social-exchange tuning document")
	}
	if document.Version != 1 {
		return TuningDocument{}, errors.New("the document version must be 1")
	}
	if strings.TrimSpace(document.Revision) == "" || len(document.Revision) > 128 {
		return TuningDocument{}, errors.New("the settings revision must be 1 to 128 characters")
	}
	return document, nil
}

func decodeTuningRestoreRevision(raw json.RawMessage) (int64, error) {
	var payload struct {
		Revision int64 `json:"revision"`
	}
	if err := decodeStrict(raw, &payload); err != nil {
		return 0, errors.New("the payload must be {revision}")
	}
	if payload.Revision < 1 {
		return 0, errors.New("revision must be a positive history revision")
	}
	return payload.Revision, nil
}

func decodeTuningEmptyPayload(raw json.RawMessage) error {
	var payload struct{}
	if err := decodeStrict(raw, &payload); err != nil {
		return errors.New("reset takes an empty payload")
	}
	return nil
}
