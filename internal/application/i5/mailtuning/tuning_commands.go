// Package mailtuning carries the operator writers of the mail tuning overlay.
// The mail fact owner is I5; the i5 application package cannot import the
// operator bus (the bus imports i5 for player reads), so the writer lives here
// and stores through the I5 mail store.
package mailtuning

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"time"

	"gxb.local/backend/v2/internal/application/operator"
	d "gxb.local/backend/v2/internal/domain/mail"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// Commands of the mail tuning overlay (I11A_OPERATOR_COMMANDS_V1 ruling 10,
// CPO-14).
const (
	CommandTuningSet     = "tuning.mail.set"
	CommandTuningRestore = "tuning.mail.restore"
	CommandTuningReset   = "tuning.mail.reset"
)

// Stable refusal codes of the mail overlay's writers.
const (
	CodeTuningPayloadInvalid   = "TUNING_MAIL_INVALID"
	CodeTuningRevisionRequired = "TUNING_MAIL_REVISION_REQUIRED"
	CodeTuningRevisionUnknown  = "TUNING_MAIL_REVISION_UNKNOWN"
	CodeTuningScopeNotGlobal   = "TUNING_MAIL_SCOPE_GLOBAL_ONLY"
)

// maxTuningRevision bounds the restore field; history revisions are small
// sequence numbers, so the bound only keeps the GUI numeric field finite.
const maxTuningRevision int64 = 1 << 62

// TuningRevision is one append-only row of operator_tuning_history for the mail
// overlay.
type TuningRevision struct {
	Revision     int64
	Document     d.Tuning
	Digest       string
	CommandKey   string
	Command      string
	RestoredFrom int64
	AppliedAt    time.Time
}

// TuningStore is the mail overlay port. The writer transaction locks the
// current revision through TuningRevisionCurrentTx before it appends the next
// one and upserts the mail_tuning singleton.
type TuningStore interface {
	MailTuningRevisionCurrentTx(context.Context, tx.Queryer, bool) (TuningRevision, bool, error)
	MailTuningRevisionTx(context.Context, tx.Queryer, int64) (TuningRevision, bool, error)
	MailTuningRevisionHistoryTx(context.Context, tx.Queryer, int) ([]TuningRevision, error)
	InsertMailTuningRevisionTx(context.Context, tx.Tx, TuningRevision) error
}

// TuningCommands applies the three tuning.mail writers on the operator bus.
// Every write is one transaction: the bus audit row, the history revision and
// the mail_tuning singleton commit or roll back together.
type TuningCommands struct {
	Store TuningStore
}

// TuningResult is the command and current-read reply; it carries the document
// now in force, so a caller never has to guess from its payload.
type TuningResult struct {
	Revision     int64     `json:"revision"`
	Document     d.Tuning  `json:"document"`
	Source       string    `json:"source"`
	RestoredFrom int64     `json:"restored_from,omitempty"`
	CommandKey   string    `json:"command_key"`
	AppliedAt    time.Time `json:"applied_at"`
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
	current, found, err := commands.Store.MailTuningRevisionCurrentTx(ctx, scope.Tx, true)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, operator.ErrUnavailable
	}
	if refusal := requireTuningExpectedRevision(command, current.Revision); refusal != nil {
		return nil, refusal
	}
	previous, found, err := commands.Store.MailTuningRevisionTx(ctx, scope.Tx, target)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, operator.Refuse(CodeTuningRevisionUnknown, "no mail tuning revision has that number", map[string]int64{"revision": target})
	}
	if err = previous.Document.Validate(); err != nil {
		return nil, operator.Refuse(CodeTuningPayloadInvalid, "the stored mail tuning document is invalid", nil)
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
func (commands TuningCommands) appendRevision(ctx context.Context, scope tx.Scope, command operator.Command, name string, document d.Tuning, restoredFrom int64, validate bool) (any, error) {
	if commands.Store == nil || scope.Tx == nil {
		return nil, operator.ErrUnavailable
	}
	if refusal := requireTuningGlobalScope(command); refusal != nil {
		return nil, refusal
	}
	current, found, err := commands.Store.MailTuningRevisionCurrentTx(ctx, scope.Tx, true)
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
		if err = document.Validate(); err != nil {
			return nil, operator.Refuse(CodeTuningPayloadInvalid, "the mail tuning document has a negative duration", nil)
		}
	}
	return commands.insertRevision(ctx, scope, command, name, document, restoredFrom, current.Revision)
}

// insertRevision appends currentRevision+1 in the caller's transaction.
func (commands TuningCommands) insertRevision(ctx context.Context, scope tx.Scope, command operator.Command, name string, document d.Tuning, restoredFrom, currentRevision int64) (any, error) {
	row := TuningRevision{
		Revision:     currentRevision + 1,
		Document:     document,
		CommandKey:   command.Envelope.SemanticKey,
		Command:      name,
		RestoredFrom: restoredFrom,
		AppliedAt:    scope.Operation.StartedAt.UTC(),
	}
	if err := commands.Store.InsertMailTuningRevisionTx(ctx, scope.Tx, row); err != nil {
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
		return operator.Refuse(CodeTuningScopeNotGlobal, "mail tuning is one global document; scope must be global", nil)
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

func decodeTuningDocument(raw json.RawMessage) (d.Tuning, error) {
	var document d.Tuning
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&document); err != nil {
		return d.Tuning{}, errors.New("the payload must be one mail tuning document")
	}
	if err := document.Validate(); err != nil {
		return d.Tuning{}, errors.New("the version and both lifetimes must not be negative")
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
