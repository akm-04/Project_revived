package events

import (
	"context"
	"fmt"

	"gxb.local/backend/v2/internal/application/operator"
	"gxb.local/backend/v2/internal/domain/events"
)

// Readiness states of an events.definition.list row (EA-13, EA-17).
const (
	ReadinessReady                = "READY"
	ReadinessHookUnbuilt          = "HOOK_UNBUILT"
	ReadinessMinigameUnbuilt      = "MINIGAME_UNBUILT"
	ReadinessClientContentMissing = "CLIENT_CONTENT_MISSING"
	ReadinessSyncConflict         = "SYNC_CONFLICT"
)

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

// EvaluateReadiness is the only copy of the module, hook and OTA coverage gate.
func EvaluateReadiness(ctx context.Context, definition events.Definition, modules Modules, hooks HookRegistry, coverage Coverage) (Readiness, error) {
	if refusal := minigameOwnerGate(definition, modules); refusal != nil {
		return Readiness{State: ReadinessMinigameUnbuilt, refusal: refusal}, nil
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
