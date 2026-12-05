package combat

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"time"

	"gxb.local/backend/v2/internal/application/operator"
	d "gxb.local/backend/v2/internal/domain/combat"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// Commands of the combat_route_tuning overlay (CLIENT_BATTLE_ROUTE_V3 ruling 4
// through I11A_OPERATOR_COMMANDS_V1 ruling 10's tuning.<overlay>.<action>).
const (
	CommandRouteSet     = "tuning.combat_route.set"
	CommandRouteRestore = "tuning.combat_route.restore"
	CommandRouteReset   = "tuning.combat_route.reset"
	ReadRouteStatus     = "tuning.combat_route.status"
)

// Stable refusal codes of the overlay's writers.
const (
	CodeTuningPayloadInvalid   = "TUNING_COMBAT_ROUTE_INVALID"
	CodeTuningRevisionRequired = "TUNING_COMBAT_ROUTE_REVISION_REQUIRED"
	CodeTuningRevisionUnknown  = "TUNING_COMBAT_ROUTE_REVISION_UNKNOWN"
	CodeTuningScopeNotGlobal   = "TUNING_COMBAT_ROUTE_SCOPE_GLOBAL_ONLY"
)

// RouteTuningRevision is one append-only history row of combat_route_tuning.
type RouteTuningRevision struct {
	Revision     int64
	Tuning       d.RouteTuning
	Digest       string
	CommandKey   string
	Command      string
	RestoredFrom int64
	AppliedAt    time.Time
}

// RouteTuningStore is combat's overlay port. The command transaction locks the
// current row through CurrentRouteTuningTx before it appends the next revision.
type RouteTuningStore interface {
	RouteTuningCurrentTx(context.Context, tx.Queryer, bool) (RouteTuningRevision, bool, error)
	RouteTuningRevisionTx(context.Context, tx.Queryer, int64) (RouteTuningRevision, bool, error)
	RouteTuningHistoryTx(context.Context, tx.Queryer, int) ([]RouteTuningRevision, error)
	InsertRouteTuningTx(context.Context, tx.Tx, RouteTuningRevision) error
}

// RouteCommands applies the three tuning.combat_route writers on the operator
// bus. Every write is one transaction: the bus audit row and the overlay
// revision commit or roll back together.
type RouteCommands struct {
	Store RouteTuningStore
}

// RouteTuningResult is the command reply; it carries the document that is now
// in force, so a caller never has to guess from its payload.
type RouteTuningResult struct {
	Revision     int64         `json:"revision"`
	Document     d.RouteTuning `json:"document"`
	Source       string        `json:"source"`
	RestoredFrom int64         `json:"restored_from,omitempty"`
	CommandKey   string        `json:"command_key"`
	AppliedAt    time.Time     `json:"applied_at"`
}

// Handlers registers set, restore and reset.
func (commands RouteCommands) Handlers() map[string]operator.Handler {
	return map[string]operator.Handler{
		CommandRouteSet:     commands.setHandler,
		CommandRouteRestore: commands.restoreHandler,
		CommandRouteReset:   commands.resetHandler,
	}
}

func (commands RouteCommands) setHandler(ctx context.Context, scope tx.Scope, command operator.Command) (any, error) {
	tuning, err := d.DecodeRouteTuning(command.Payload)
	if err != nil {
		return nil, operator.Refuse(CodeTuningPayloadInvalid, err.Error(), nil)
	}
	return commands.appendRevision(ctx, scope, command, CommandRouteSet, tuning, 0)
}

func (commands RouteCommands) restoreHandler(ctx context.Context, scope tx.Scope, command operator.Command) (any, error) {
	target, err := decodeRestoreRevision(command.Payload)
	if err != nil {
		return nil, operator.Refuse(CodeTuningPayloadInvalid, err.Error(), nil)
	}
	if commands.Store == nil || scope.Tx == nil {
		return nil, operator.ErrUnavailable
	}
	if refusal := requireGlobalScope(command); refusal != nil {
		return nil, refusal
	}
	current, found, err := commands.Store.RouteTuningCurrentTx(ctx, scope.Tx, true)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, operator.ErrUnavailable
	}
	if refusal := requireExpectedRevision(command, current.Revision); refusal != nil {
		return nil, refusal
	}
	previous, found, err := commands.Store.RouteTuningRevisionTx(ctx, scope.Tx, target)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, operator.Refuse(CodeTuningRevisionUnknown, "no combat route revision has that number", map[string]int64{"revision": target})
	}
	return commands.insertRevision(ctx, scope, command, CommandRouteRestore, previous.Tuning, target, current.Revision)
}

func (commands RouteCommands) resetHandler(ctx context.Context, scope tx.Scope, command operator.Command) (any, error) {
	if err := decodeEmptyPayload(command.Payload); err != nil {
		return nil, operator.Refuse(CodeTuningPayloadInvalid, err.Error(), nil)
	}
	return commands.appendRevision(ctx, scope, command, CommandRouteReset, d.DefaultRouteTuning(), 0)
}

// appendRevision applies set and reset: draw the next revision and write it.
func (commands RouteCommands) appendRevision(ctx context.Context, scope tx.Scope, command operator.Command, name string, tuning d.RouteTuning, restoredFrom int64) (any, error) {
	if commands.Store == nil || scope.Tx == nil {
		return nil, operator.ErrUnavailable
	}
	if refusal := requireGlobalScope(command); refusal != nil {
		return nil, refusal
	}
	current, found, err := commands.Store.RouteTuningCurrentTx(ctx, scope.Tx, true)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, operator.ErrUnavailable
	}
	if refusal := requireExpectedRevision(command, current.Revision); refusal != nil {
		return nil, refusal
	}
	return commands.insertRevision(ctx, scope, command, name, tuning, restoredFrom, current.Revision)
}

// insertRevision appends currentRevision+1 in the caller's transaction.
func (commands RouteCommands) insertRevision(ctx context.Context, scope tx.Scope, command operator.Command, name string, tuning d.RouteTuning, restoredFrom, currentRevision int64) (any, error) {
	row := RouteTuningRevision{
		Revision:     currentRevision + 1,
		Tuning:       tuning,
		CommandKey:   command.Envelope.SemanticKey,
		Command:      name,
		RestoredFrom: restoredFrom,
		AppliedAt:    scope.Operation.StartedAt.UTC(),
	}
	if err := commands.Store.InsertRouteTuningTx(ctx, scope.Tx, row); err != nil {
		return nil, err
	}
	return RouteTuningResult{
		Revision:     row.Revision,
		Document:     row.Tuning,
		Source:       row.Command,
		RestoredFrom: row.RestoredFrom,
		CommandKey:   row.CommandKey,
		AppliedAt:    row.AppliedAt,
	}, nil
}

func requireGlobalScope(command operator.Command) *operator.Refusal {
	if command.Envelope.Scope != "global" {
		return operator.Refuse(CodeTuningScopeNotGlobal, "combat_route_tuning is one global document; scope must be global", nil)
	}
	return nil
}

func requireExpectedRevision(command operator.Command, current int64) *operator.Refusal {
	if command.Envelope.ExpectedRevision == nil {
		return operator.Refuse(CodeTuningRevisionRequired, "expected_revision is required for a tuning change", map[string]int64{"current_revision": current})
	}
	if *command.Envelope.ExpectedRevision != current {
		return operator.StaleRevision(current)
	}
	return nil
}

func decodeRestoreRevision(raw json.RawMessage) (int64, error) {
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

func decodeEmptyPayload(raw json.RawMessage) error {
	var payload struct{}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&payload); err != nil {
		return errors.New("reset takes an empty payload")
	}
	return nil
}
