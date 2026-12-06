package commerceprivilege

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"time"

	"gxb.local/backend/v2/internal/application/operator"
	d "gxb.local/backend/v2/internal/domain/privilege"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// Commands of the recharge tuning overlay (I10 tuning.recharge, the recharge
// half of the tuning.<overlay>.<action> family I11A_OPERATOR_COMMANDS_V1
// ruling 10 introduced for combat route).
const (
	CommandRechargeSet     = "tuning.recharge.set"
	CommandRechargeRestore = "tuning.recharge.restore"
	CommandRechargeReset   = "tuning.recharge.reset"
)

// Stable refusal codes of the recharge overlay's writers.
const (
	CodeTuningRechargePayloadInvalid   = "TUNING_RECHARGE_INVALID"
	CodeTuningRechargeRevisionRequired = "TUNING_RECHARGE_REVISION_REQUIRED"
	CodeTuningRechargeRevisionUnknown  = "TUNING_RECHARGE_REVISION_UNKNOWN"
	CodeTuningRechargeScopeNotGlobal   = "TUNING_RECHARGE_SCOPE_GLOBAL_ONLY"
)

// RechargeTuningRevision is one append-only row of operator_tuning_history for
// the recharge overlay.
type RechargeTuningRevision struct {
	Revision     int64
	Tuning       d.ChargeTuning
	Digest       string
	CommandKey   string
	Command      string
	RestoredFrom int64
	AppliedAt    time.Time
}

// RechargeTuningStore is the recharge overlay port. The writer transaction
// locks the current revision through RechargeTuningCurrentTx before it appends
// the next one and upserts the commerce_recharge_tuning singleton.
type RechargeTuningStore interface {
	RechargeTuningCurrentTx(context.Context, tx.Queryer, bool) (RechargeTuningRevision, bool, error)
	RechargeTuningRevisionTx(context.Context, tx.Queryer, int64) (RechargeTuningRevision, bool, error)
	RechargeTuningHistoryTx(context.Context, tx.Queryer, int) ([]RechargeTuningRevision, error)
	InsertRechargeTuningTx(context.Context, tx.Tx, RechargeTuningRevision) error
}

// RechargeCommands applies the three tuning.recharge writers on the operator
// bus. Every write is one transaction: the bus audit row, the history revision
// and the singleton commit or roll back together.
type RechargeCommands struct {
	Store RechargeTuningStore
}

// RechargeTuningResult is the command and current-read reply; it carries the
// document now in force, so a caller never has to guess from its payload.
type RechargeTuningResult struct {
	Revision     int64          `json:"revision"`
	Document     d.ChargeTuning `json:"document"`
	Source       string         `json:"source"`
	RestoredFrom int64          `json:"restored_from,omitempty"`
	CommandKey   string         `json:"command_key"`
	AppliedAt    time.Time      `json:"applied_at"`
}

// Handlers registers set, restore and reset.
func (commands RechargeCommands) Handlers() map[string]operator.Handler {
	return map[string]operator.Handler{
		CommandRechargeSet:     commands.setHandler,
		CommandRechargeRestore: commands.restoreHandler,
		CommandRechargeReset:   commands.resetHandler,
	}
}

func (commands RechargeCommands) setHandler(ctx context.Context, scope tx.Scope, command operator.Command) (any, error) {
	tuning, err := decodeRechargeTuning(command.Payload)
	if err != nil {
		return nil, operator.Refuse(CodeTuningRechargePayloadInvalid, err.Error(), nil)
	}
	return commands.appendRevision(ctx, scope, command, CommandRechargeSet, tuning, 0)
}

func (commands RechargeCommands) restoreHandler(ctx context.Context, scope tx.Scope, command operator.Command) (any, error) {
	target, err := decodeRechargeRestoreRevision(command.Payload)
	if err != nil {
		return nil, operator.Refuse(CodeTuningRechargePayloadInvalid, err.Error(), nil)
	}
	if commands.Store == nil || scope.Tx == nil {
		return nil, operator.ErrUnavailable
	}
	if refusal := requireRechargeGlobalScope(command); refusal != nil {
		return nil, refusal
	}
	current, found, err := commands.Store.RechargeTuningCurrentTx(ctx, scope.Tx, true)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, operator.ErrUnavailable
	}
	if refusal := requireRechargeExpectedRevision(command, current.Revision); refusal != nil {
		return nil, refusal
	}
	previous, found, err := commands.Store.RechargeTuningRevisionTx(ctx, scope.Tx, target)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, operator.Refuse(CodeTuningRechargeRevisionUnknown, "no recharge tuning revision has that number", map[string]int64{"revision": target})
	}
	return commands.insertRevision(ctx, scope, command, CommandRechargeRestore, previous.Tuning, target, current.Revision)
}

func (commands RechargeCommands) resetHandler(ctx context.Context, scope tx.Scope, command operator.Command) (any, error) {
	if err := decodeRechargeEmptyPayload(command.Payload); err != nil {
		return nil, operator.Refuse(CodeTuningRechargePayloadInvalid, err.Error(), nil)
	}
	return commands.appendRevision(ctx, scope, command, CommandRechargeReset, FactoryRechargeTuning(), 0)
}

// appendRevision applies set and reset: draw the next revision and write it.
func (commands RechargeCommands) appendRevision(ctx context.Context, scope tx.Scope, command operator.Command, name string, tuning d.ChargeTuning, restoredFrom int64) (any, error) {
	if commands.Store == nil || scope.Tx == nil {
		return nil, operator.ErrUnavailable
	}
	if refusal := requireRechargeGlobalScope(command); refusal != nil {
		return nil, refusal
	}
	current, found, err := commands.Store.RechargeTuningCurrentTx(ctx, scope.Tx, true)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, operator.ErrUnavailable
	}
	if refusal := requireRechargeExpectedRevision(command, current.Revision); refusal != nil {
		return nil, refusal
	}
	return commands.insertRevision(ctx, scope, command, name, tuning, restoredFrom, current.Revision)
}

// insertRevision appends currentRevision+1 in the caller's transaction.
func (commands RechargeCommands) insertRevision(ctx context.Context, scope tx.Scope, command operator.Command, name string, tuning d.ChargeTuning, restoredFrom, currentRevision int64) (any, error) {
	row := RechargeTuningRevision{
		Revision:     currentRevision + 1,
		Tuning:       tuning,
		CommandKey:   command.Envelope.SemanticKey,
		Command:      name,
		RestoredFrom: restoredFrom,
		AppliedAt:    scope.Operation.StartedAt.UTC(),
	}
	if err := commands.Store.InsertRechargeTuningTx(ctx, scope.Tx, row); err != nil {
		return nil, err
	}
	return RechargeTuningResult{
		Revision:     row.Revision,
		Document:     row.Tuning,
		Source:       row.Command,
		RestoredFrom: row.RestoredFrom,
		CommandKey:   row.CommandKey,
		AppliedAt:    row.AppliedAt,
	}, nil
}

func requireRechargeGlobalScope(command operator.Command) *operator.Refusal {
	if command.Envelope.Scope != "global" {
		return operator.Refuse(CodeTuningRechargeScopeNotGlobal, "recharge tuning is one global document; scope must be global", nil)
	}
	return nil
}

func requireRechargeExpectedRevision(command operator.Command, current int64) *operator.Refusal {
	if command.Envelope.ExpectedRevision == nil {
		return operator.Refuse(CodeTuningRechargeRevisionRequired, "expected_revision is required for a tuning change", map[string]int64{"current_revision": current})
	}
	if *command.Envelope.ExpectedRevision != current {
		return operator.StaleRevision(current)
	}
	return nil
}

func decodeRechargeTuning(raw json.RawMessage) (d.ChargeTuning, error) {
	var tuning d.ChargeTuning
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&tuning); err != nil {
		return d.ChargeTuning{}, errors.New("the payload must be one recharge tuning document")
	}
	if tuning.Version != 1 || tuning.Validate() != nil {
		return d.ChargeTuning{}, errors.New("version, mode and the override values are invalid")
	}
	return tuning, nil
}

func decodeRechargeRestoreRevision(raw json.RawMessage) (int64, error) {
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

func decodeRechargeEmptyPayload(raw json.RawMessage) error {
	var payload struct{}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&payload); err != nil {
		return errors.New("reset takes an empty payload")
	}
	return nil
}
