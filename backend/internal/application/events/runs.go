package events

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"gxb.local/backend/v2/internal/application/events/runbuilder"
	"gxb.local/backend/v2/internal/application/operator"
	"gxb.local/backend/v2/internal/domain/events/skinrun"
	otadomain "gxb.local/backend/v2/internal/domain/otarelease"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// Run refusal codes (I11A_SKIN_EVENT_BUILDER_V1 rule 4/8).
const (
	CodeRunInvalid  = "EVENT_RUN_INVALID"
	CodeRunNotFound = "EVENT_RUN_NOT_FOUND"
)

// RunService is the run-builder workflow the commands call.
type RunService interface {
	Validate(skinrun.Definition, skinrun.Environment) (runbuilder.RunView, error)
	Stage(context.Context, tx.Tx, skinrun.Definition, skinrun.Environment, string, time.Time) (runbuilder.RunView, error)
	Show(context.Context, tx.Queryer, int64) (runbuilder.RunView, error)
	List(context.Context, tx.Queryer, int, int64) (runbuilder.ListView, error)
}

// RunCoverage is the rule 6a gate: both active OTA lanes must carry the run.
type RunCoverage interface {
	CoversRun(context.Context, otadomain.RunStamp) (otadomain.RunCoversResult, error)
}

type runDefinitionRequest struct {
	Definition json.RawMessage        `json:"definition"`
	ArtProbe   map[string]runArtProbe `json:"art_probe"`
}

type runArtProbe struct {
	SHA256  string `json:"sha256"`
	Width   int    `json:"width"`
	Height  int    `json:"height"`
	Decoded bool   `json:"decoded"`
}

type runListRequest struct {
	Limit int   `json:"limit"`
	After int64 `json:"after"`
}

type runShowRequest struct {
	RunID int64 `json:"run_id"`
}

func (commands Commands) runValidateHandler(ctx context.Context, scope tx.Scope, command operator.Command) (any, error) {
	definition, environment, refusal := commands.runRequest(command.Payload)
	if refusal != nil {
		return nil, refusal
	}
	if commands.Runs == nil {
		return nil, operator.ErrUnavailable
	}
	view, err := commands.Runs.Validate(definition, environment)
	if err != nil {
		return nil, runRefusal(err)
	}
	return view, nil
}

func (commands Commands) runStageHandler(ctx context.Context, scope tx.Scope, command operator.Command) (any, error) {
	definition, environment, refusal := commands.runRequest(command.Payload)
	if refusal != nil {
		return nil, refusal
	}
	if commands.Runs == nil || scope.Tx == nil {
		return nil, operator.ErrUnavailable
	}
	stagedBy := command.Envelope.Principal
	if stagedBy == "" {
		stagedBy = "root"
	}
	view, err := commands.Runs.Stage(ctx, scope.Tx, definition, environment, stagedBy, scope.Operation.StartedAt)
	if err != nil {
		return nil, runRefusal(err)
	}
	return view, nil
}

func (commands Commands) runListHandler(ctx context.Context, scope tx.Scope, command operator.Command) (any, error) {
	var payload runListRequest
	if err := decodePayload(command.Payload, &payload); err != nil {
		return nil, operator.Refuse(CodePayloadInvalid, err.Error(), nil)
	}
	if commands.Runs == nil || scope.Tx == nil {
		return nil, operator.ErrUnavailable
	}
	limit := payload.Limit
	if limit == 0 {
		limit = 20
	}
	page, err := commands.Runs.List(ctx, scope.Tx, limit, payload.After)
	if err != nil {
		return nil, runRefusal(err)
	}
	return page, nil
}

func (commands Commands) runShowHandler(ctx context.Context, scope tx.Scope, command operator.Command) (any, error) {
	var payload runShowRequest
	if err := decodePayload(command.Payload, &payload); err != nil {
		return nil, operator.Refuse(CodePayloadInvalid, err.Error(), nil)
	}
	if payload.RunID <= 0 {
		return nil, operator.Refuse(CodePayloadInvalid, "run_id must be a positive staged run id", nil)
	}
	if commands.Runs == nil || scope.Tx == nil {
		return nil, operator.ErrUnavailable
	}
	view, err := commands.Runs.Show(ctx, scope.Tx, payload.RunID)
	if err != nil {
		return nil, runRefusal(err)
	}
	return view, nil
}

// runRequest decodes one definition and its probed art facts. The agent fills
// art_probe from the operator media folder and the allow-listed res files; the
// domain refuses a run whose probe is missing or disagrees with the template.
func (commands Commands) runRequest(payload json.RawMessage) (skinrun.Definition, skinrun.Environment, *operator.Refusal) {
	var request runDefinitionRequest
	if err := decodePayload(payload, &request); err != nil {
		return skinrun.Definition{}, skinrun.Environment{}, operator.Refuse(CodePayloadInvalid, err.Error(), nil)
	}
	if len(request.Definition) == 0 {
		return skinrun.Definition{}, skinrun.Environment{}, operator.Refuse(CodePayloadInvalid, "definition is required", nil)
	}
	definition, err := skinrun.ParseDefinition(request.Definition)
	if err != nil {
		return skinrun.Definition{}, skinrun.Environment{}, operator.Refuse(CodeRunInvalid, err.Error(), nil)
	}
	template, err := skinrun.TemplateOf(definition.Template)
	if err != nil {
		return skinrun.Definition{}, skinrun.Environment{}, operator.Refuse(CodeRunInvalid, err.Error(), nil)
	}
	if request.ArtProbe == nil && !template.CodeOnly {
		return skinrun.Definition{}, skinrun.Environment{}, operator.Refuse(CodePayloadInvalid, "art_probe is required", nil)
	}
	probes := make(map[string]skinrun.ArtProbe, len(request.ArtProbe))
	for role, probe := range request.ArtProbe {
		known := false
		for _, candidate := range skinrun.Roles {
			if candidate == role {
				known = true
				break
			}
		}
		if !known {
			return skinrun.Definition{}, skinrun.Environment{}, operator.Refuse(CodeRunInvalid, fmt.Sprintf("art_probe names an unknown role %q", role), nil)
		}
		probes[role] = skinrun.ArtProbe{Role: role, SHA256: probe.SHA256, Width: probe.Width, Height: probe.Height, Decoded: probe.Decoded}
	}
	environment := runbuilder.EnvironmentFromCatalogue(commands.OperatorCatalogue, runbuilder.ItemIDs(definition), probes)
	environment.Heroes = commands.Heroes
	return definition, environment, nil
}

func runRefusal(err error) error {
	var refusal *skinrun.Refusal
	if errors.As(err, &refusal) {
		return operator.Refuse(CodeRunInvalid, refusal.Error(), map[string]any{"rule": refusal.Code})
	}
	switch {
	case errors.Is(err, runbuilder.ErrRunNotFound):
		return operator.Refuse(CodeRunNotFound, "no staged run has this id", nil)
	case errors.Is(err, runbuilder.ErrUnavailable):
		return operator.ErrUnavailable
	}
	return err
}
