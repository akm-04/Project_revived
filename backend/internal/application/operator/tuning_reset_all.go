package operator

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"

	"gxb.local/backend/v2/internal/foundation/tx"
)

// CommandTuningResetAll resets every registered tuning overlay to its factory
// default in the envelope's one transaction (F3_TUNING_RESET_ALL_V1).
const CommandTuningResetAll = "tuning.reset_all"

// TuningResetAllConfirmation is the phrase the operator types to run the reset.
const TuningResetAllConfirmation = "RESET ALL TUNINGS"

// Refusal codes of tuning.reset_all. A per-overlay refusal keeps the code of
// the overlay's own handler.
const (
	CodeTuningResetAllInvalid        = "TUNING_RESET_ALL_INVALID"
	CodeTuningResetAllScopeNotGlobal = "TUNING_RESET_ALL_SCOPE_GLOBAL_ONLY"
)

const (
	tuningCommandPrefix     = "tuning."
	tuningSetSuffix         = ".set"
	tuningResetSuffix       = ".reset"
	tuningResetAllSavepoint = "operator_tuning_reset_all"
)

// TuningResetAllOverlayResult is one row of the reply table.
type TuningResetAllOverlayResult struct {
	Overlay        string `json:"overlay"`
	Command        string `json:"command"`
	RevisionBefore int64  `json:"revision_before"`
	RevisionAfter  int64  `json:"revision_after"`
}

// TuningResetAllResult is the tuning.reset_all reply.
type TuningResetAllResult struct {
	OverlaysReset int                           `json:"overlays_reset"`
	Overlays      []TuningResetAllOverlayResult `json:"overlays"`
}

// TuningRevisionReader reads one overlay's current revision inside the command
// transaction through the overlay owner's existing current read. It adds no SQL
// and opens no second connection.
type TuningRevisionReader func(context.Context, tx.Queryer) (int64, error)

// TuningResetAll composes the registered per-overlay reset handlers behind one
// command. It owns no SQL: each overlay's current revision is read through the
// overlay's existing store read, and each write is the owner's own reset
// handler.
type TuningResetAll struct {
	resetCommands map[string]string
	resets        map[string]Handler
	revisions     map[string]TuningRevisionReader
	overlays      []string
	afterCommit   map[string]func(context.Context) error
}

// NewTuningResetAll derives the overlay list from the registered reset commands
// and fails start when a set has no matching reset or a reset has no revision
// reader. The composition passes the registered handlers by command name.
func NewTuningResetAll(resets map[string]Handler, revisions map[string]TuningRevisionReader, afterCommit map[string]func(context.Context) error) (TuningResetAll, error) {
	resetCommands := make(map[string]string)
	for name := range resets {
		overlay, matched := tuningOverlayName(name, tuningResetSuffix)
		if !matched {
			continue
		}
		resetCommands[overlay] = name
	}
	if len(resetCommands) == 0 {
		return TuningResetAll{}, errors.New("operator: no tuning reset command is registered")
	}
	for name := range resets {
		overlay, matched := tuningOverlayName(name, tuningSetSuffix)
		if !matched {
			continue
		}
		if _, found := resetCommands[overlay]; !found {
			return TuningResetAll{}, fmt.Errorf("operator: tuning overlay %q has %s but no %s%s", overlay, name, tuningCommandPrefix+overlay, tuningResetSuffix)
		}
	}
	overlays := make([]string, 0, len(resetCommands))
	for overlay := range resetCommands {
		if revisions[overlay] == nil {
			return TuningResetAll{}, fmt.Errorf("operator: tuning overlay %q has no revision reader", overlay)
		}
		overlays = append(overlays, overlay)
	}
	sort.Strings(overlays)
	return TuningResetAll{resetCommands: resetCommands, resets: resets, revisions: revisions, overlays: overlays, afterCommit: afterCommit}, nil
}

func tuningOverlayName(command, suffix string) (string, bool) {
	if !strings.HasPrefix(command, tuningCommandPrefix) || !strings.HasSuffix(command, suffix) {
		return "", false
	}
	overlay := strings.TrimSuffix(strings.TrimPrefix(command, tuningCommandPrefix), suffix)
	if overlay == "" || strings.Contains(overlay, ".") {
		return "", false
	}
	return overlay, true
}

// Module is the tuning.reset_all command merged onto the tuning module.
func (set TuningResetAll) Module() Module {
	return Module{
		ID:         "tuning",
		Title:      "Tuning overlays",
		Role:       RoleRoot,
		LogChannel: "tuning",
		Commands: []CommandSpec{{
			Name:    CommandTuningResetAll,
			Class:   ClassLive,
			Help:    "Reset every tuning overlay to its factory default in one transaction; type the confirmation phrase. One refusal leaves every overlay unchanged. Each overlay is fenced at the revision read for it, so a concurrent change refuses the whole command.",
			Handler: set.resetAllHandler,
			Fields: []Field{
				NewField("confirm", FieldString, true, `type "RESET ALL TUNINGS" exactly`),
				NewField("only", FieldArray, false, "overlay names to reset; omitted resets every overlay"),
			},
		}},
	}
}

// Handlers registers the one composed command.
func (set TuningResetAll) Handlers() map[string]Handler {
	return map[string]Handler{CommandTuningResetAll: set.resetAllHandler}
}

type tuningResetAllPayload struct {
	Confirm string   `json:"confirm"`
	Only    []string `json:"only"`
}

func decodeTuningResetAllPayload(raw json.RawMessage) (tuningResetAllPayload, error) {
	var payload tuningResetAllPayload
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&payload); err != nil {
		return tuningResetAllPayload{}, errors.New("the payload must be {confirm, only?}")
	}
	if payload.Confirm != TuningResetAllConfirmation {
		return tuningResetAllPayload{}, fmt.Errorf("confirm must be %q", TuningResetAllConfirmation)
	}
	return payload, nil
}

func (set TuningResetAll) selectedOverlays(only []string) ([]string, error) {
	if only == nil {
		return append([]string(nil), set.overlays...), nil
	}
	if len(only) == 0 {
		return nil, errors.New("only must name at least one overlay")
	}
	wanted := make(map[string]struct{}, len(only))
	for _, overlay := range only {
		if _, duplicate := wanted[overlay]; duplicate {
			return nil, fmt.Errorf("only names %q twice", overlay)
		}
		wanted[overlay] = struct{}{}
		if _, known := set.resetCommands[overlay]; !known {
			return nil, fmt.Errorf("only names unknown overlay %q", overlay)
		}
	}
	selected := make([]string, 0, len(only))
	for _, overlay := range set.overlays {
		if _, included := wanted[overlay]; included {
			selected = append(selected, overlay)
		}
	}
	return selected, nil
}

func (set TuningResetAll) resetAllHandler(ctx context.Context, scope tx.Scope, command Command) (any, error) {
	payload, err := decodeTuningResetAllPayload(command.Payload)
	if err != nil {
		return nil, Refuse(CodeTuningResetAllInvalid, err.Error(), nil)
	}
	if command.Envelope.Scope != "global" {
		return nil, Refuse(CodeTuningResetAllScopeNotGlobal, "every tuning overlay is one global document; scope must be global", nil)
	}
	overlays, err := set.selectedOverlays(payload.Only)
	if err != nil {
		return nil, Refuse(CodeTuningResetAllInvalid, err.Error(), nil)
	}
	if scope.Tx == nil {
		return nil, ErrUnavailable
	}
	revisions := make(map[string]int64, len(overlays))
	for _, overlay := range overlays {
		revision, readErr := tuningCurrentRevision(ctx, scope.Tx, set.revisions[overlay])
		if readErr != nil {
			return nil, readErr
		}
		revisions[overlay] = revision
	}
	// The bus commits a REFUSED row, so the already-applied overlays need their
	// own savepoint to stay rolled back when a later handler refuses.
	if _, err := scope.Tx.Exec(ctx, "SAVEPOINT "+tuningResetAllSavepoint); err != nil {
		return nil, err
	}
	results := make([]TuningResetAllOverlayResult, 0, len(overlays))
	for _, overlay := range overlays {
		revisionBefore := revisions[overlay]
		overlayCommand := command
		overlayCommand.ModuleCommand = set.resetCommands[overlay]
		overlayCommand.Envelope.ExpectedRevision = &revisionBefore
		overlayCommand.Payload = json.RawMessage(`{}`)
		result, applyErr := set.resets[overlayCommand.ModuleCommand](ctx, scope, overlayCommand)
		if applyErr != nil {
			var refusal *Refusal
			if !errors.As(applyErr, &refusal) {
				return nil, applyErr
			}
			if _, rollbackErr := scope.Tx.Exec(ctx, "ROLLBACK TO SAVEPOINT "+tuningResetAllSavepoint); rollbackErr != nil {
				return nil, rollbackErr
			}
			if _, releaseErr := scope.Tx.Exec(ctx, "RELEASE SAVEPOINT "+tuningResetAllSavepoint); releaseErr != nil {
				return nil, releaseErr
			}
			return nil, refusal
		}
		revisionAfter, decodeErr := tuningResultRevision(result)
		if decodeErr != nil {
			return nil, decodeErr
		}
		results = append(results, TuningResetAllOverlayResult{
			Overlay:        overlay,
			Command:        overlayCommand.ModuleCommand,
			RevisionBefore: revisionBefore,
			RevisionAfter:  revisionAfter,
		})
	}
	if _, err := scope.Tx.Exec(ctx, "RELEASE SAVEPOINT "+tuningResetAllSavepoint); err != nil {
		return nil, err
	}
	return TuningResetAllResult{OverlaysReset: len(results), Overlays: results}, nil
}

func tuningCurrentRevision(ctx context.Context, queryer tx.Queryer, read TuningRevisionReader) (int64, error) {
	if read == nil || queryer == nil {
		return 0, ErrUnavailable
	}
	return read(ctx, queryer)
}

func tuningResultRevision(result any) (int64, error) {
	return tuningJSONRevision(result, "the tuning reset handler returned no revision")
}

func tuningJSONRevision(value any, missing string) (int64, error) {
	encoded, err := json.Marshal(value)
	if err != nil {
		return 0, err
	}
	var document struct {
		Revision *int64 `json:"revision"`
	}
	if err := json.Unmarshal(encoded, &document); err != nil {
		return 0, err
	}
	if document.Revision == nil {
		return 0, errors.New("operator: " + missing)
	}
	return *document.Revision, nil
}

// AfterCommit runs each applicable overlay's post-commit hook once, in the
// reply's order. Hooks are optional: no overlay registers one today.
func (set TuningResetAll) AfterCommit(ctx context.Context, overlays []string) error {
	var failures []error
	for _, overlay := range overlays {
		hook := set.afterCommit[overlay]
		if hook == nil {
			continue
		}
		if err := hook(ctx); err != nil {
			failures = append(failures, fmt.Errorf("%s: %w", overlay, err))
		}
	}
	return errors.Join(failures...)
}
