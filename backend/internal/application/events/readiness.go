package events

import (
	"context"
	"errors"
	"fmt"

	"gxb.local/backend/v2/internal/application/operator"
	"gxb.local/backend/v2/internal/domain/events"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// Readiness states of an events.definition.list row (EA-13, EA-17).
const (
	ReadinessReady                 = "READY"
	ReadinessHookUnbuilt           = "HOOK_UNBUILT"
	ReadinessMinigameUnbuilt       = "MINIGAME_UNBUILT"
	ReadinessClientContentMissing  = "CLIENT_CONTENT_MISSING"
	ReadinessSyncConflict          = "SYNC_CONFLICT"
	ReadinessArchetypeUnserved     = "ARCHETYPE_UNSERVED"
	ReadinessBackendContentMissing = "BACKEND_CONTENT_MISSING"
	ReadinessError                 = "READINESS_ERROR"
)

// ErrCatalogueMissing is the typed absence a catalogue-aware child reports when
// its pinned revision has no catalogue or the board does not match it. It maps
// to BACKEND_CONTENT_MISSING and the existing EVENT_DEFINITION_INVALID refusal;
// every other error is an infrastructure fault that propagates.
var ErrCatalogueMissing = errors.New("events: catalogue missing")

// CatalogueReadiness is the optional capability of a MINIGAME child whose
// definition economics depend on a pinned content revision.
type CatalogueReadiness interface {
	CheckCatalogueTx(context.Context, tx.Queryer, int64, string) error
}

// Readiness is the one scheduling gate. events.schedule refuses exactly when
// State is not READY, and events.definition.list reports the same state.
type Readiness struct {
	State              string
	MissingPaths       []string
	MissingCodeVersion string
	refusal            *operator.Refusal
}

// Refusal is the schedule refusal of a non-READY state, nil when READY.
func (readiness Readiness) Refusal() *operator.Refusal { return readiness.refusal }

// minigameOwnerGate refuses a MINIGAME definition whose id has no MINIGAME
// module: the built-owner rule moved from the domain to the application when
// the event module list became one value (EA-17 section 4).
func minigameOwnerGate(definition events.Definition, modules Modules) *operator.Refusal {
	if definition.Archetype != events.ArchetypeMinigame {
		return nil
	}
	if modules.Minigame(definition.ActivityID) != nil {
		return nil
	}
	return minigameOwnerRefusal(definition.ActivityID)
}

// minigameOwnerRefusal keeps the EVENT_DEFINITION_INVALID message the domain
// validation produced before EA-17.
func minigameOwnerRefusal(activityID int64) *operator.Refusal {
	return operator.Refuse(CodeDefinitionInvalid, fmt.Sprintf("%s: activity %d has no MINIGAME owner", events.ErrInvalidDefinition, activityID), nil)
}

// definitionArchetypeGate is the servability law of the MID 229 projection for
// an activity a module owns: ActivityProvider.Project lists the id only when
// the definition body carries the archetype Modules serves for it. Any other
// body can never reach the client, so its occurrence would run without ever
// listing. Event 1109 hit this on 2026-11-30: a pre-guard DISPLAY revision 1
// (the 11-28 asset test) shadowed the shipped MINIGAME revision 1, whose deploy
// was refused as immutable, and the running group 12 listed nowhere. An id no
// module owns keeps the DISPLAY projection and is not this gate's business.
func definitionArchetypeGate(definition events.Definition, modules Modules) *operator.Refusal {
	// A disabled compiled module is still an owner: its stored definition must
	// not deploy, schedule or list through the unowned DISPLAY assumption.
	if modules.compiledDisabled(definition.ActivityID) {
		return operator.Refuse(CodeDefinitionInvalid, fmt.Sprintf(
			"activity %d is disabled in the module list", definition.ActivityID),
			map[string]any{"activity_id": definition.ActivityID, "disabled": true})
	}
	served, owned := modules.Served(definition.ActivityID)
	if !owned || definition.Archetype == served {
		return nil
	}
	return operator.Refuse(CodeDefinitionInvalid, fmt.Sprintf(
		"activity %d never lists in MID 229 with a %s definition: the module list serves %s",
		definition.ActivityID, definition.Archetype, served), map[string]any{
		"activity_id": definition.ActivityID, "definition_archetype": string(definition.Archetype), "served_archetype": string(served),
	})
}

// EvaluateReadiness is the only copy of the module, hook and OTA coverage gate.
func EvaluateReadiness(ctx context.Context, definition events.Definition, modules Modules, hooks HookRegistry, coverage Coverage) (Readiness, error) {
	if refusal := minigameOwnerGate(definition, modules); refusal != nil {
		return Readiness{State: ReadinessMinigameUnbuilt, refusal: refusal}, nil
	}
	if refusal := definitionArchetypeGate(definition, modules); refusal != nil {
		return Readiness{State: ReadinessArchetypeUnserved, refusal: refusal}, nil
	}
	if refusal := hookGate(definition, hooks); refusal != nil {
		return Readiness{State: ReadinessHookUnbuilt, refusal: refusal}, nil
	}
	if coverage == nil {
		return Readiness{}, ErrUnavailable
	}
	covered, err := coverage.Covers(ctx, definition.ClientRequirements.CoversRequest())
	if err != nil {
		return Readiness{}, err
	}
	if refusal := coverageGate(covered); refusal != nil {
		missingPaths := make([]string, 0, len(covered.MissingClientPaths)+len(covered.MissingLazyAssets))
		missingPaths = append(missingPaths, covered.MissingClientPaths...)
		for _, asset := range covered.MissingLazyAssets {
			missingPaths = append(missingPaths, asset.Path)
		}
		return Readiness{State: ReadinessClientContentMissing, MissingPaths: missingPaths, MissingCodeVersion: covered.MissingCodeVersion, refusal: refusal}, nil
	}
	return Readiness{State: ReadinessReady}, nil
}

// evaluateDefinitionReadiness composes the old module, hook and OTA gates with
// the actual pinned catalogue check of a catalogue-aware module. Absent pin or
// catalogue is a typed absence; any other failure propagates.
func evaluateDefinitionReadiness(ctx context.Context, query tx.Queryer, record DefinitionRecord, modules Modules, hooks HookRegistry, coverage Coverage) (Readiness, error) {
	readiness, err := EvaluateReadiness(ctx, record.Body, modules, hooks, coverage)
	if err != nil {
		return Readiness{}, err
	}
	if readiness.Refusal() != nil {
		return readiness, nil
	}
	catalogue := modules.Catalogue(record.ActivityID)
	if catalogue == nil {
		return readiness, nil
	}
	if record.ContentRevision == "" {
		return catalogueMissingReadiness(record), nil
	}
	if query == nil {
		return Readiness{}, ErrUnavailable
	}
	if err := catalogue.CheckCatalogueTx(ctx, query, record.ActivityID, record.ContentRevision); err != nil {
		if errors.Is(err, ErrCatalogueMissing) {
			return catalogueMissingReadiness(record), nil
		}
		return Readiness{}, err
	}
	return readiness, nil
}

func catalogueMissingReadiness(record DefinitionRecord) Readiness {
	return Readiness{
		State: ReadinessBackendContentMissing,
		refusal: operator.Refuse(CodeDefinitionInvalid,
			fmt.Sprintf("activity %d revision %d has no pinned catalogue content", record.ActivityID, record.Revision),
			map[string]any{"activity_id": record.ActivityID, "revision": record.Revision, "content_revision": record.ContentRevision}),
	}
}

// EvaluateDefinitionReadinessTx is the one scheduling gate over a stored record:
// the old gates plus the pinned catalogue check of a catalogue-aware module.
func (commands Commands) EvaluateDefinitionReadinessTx(ctx context.Context, query tx.Queryer, record DefinitionRecord) (Readiness, error) {
	return evaluateDefinitionReadiness(ctx, query, record, commands.Modules, commands.Hooks, commands.Coverage)
}
