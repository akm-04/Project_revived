package events

import (
	"fmt"
	"sort"

	"gxb.local/backend/v2/internal/domain/events"
)

// Module is one built event: the client activity id, the archetype MID 229
// serves for it, and its optional child pieces (EA-17).
type Module struct {
	ActivityID int64
	Archetype  events.Archetype
	Details    ActivityDetailBuilder
	Minigame   MinigameChild
}

// Modules is the one list of built events the composition root builds.
type Modules struct {
	byID map[int64]Module
}

// NewModules refuses a module no player could ever reach, so the composition
// root fails at start instead of serving an id no owner answers.
func NewModules(modules ...Module) (Modules, error) {
	built := Modules{byID: make(map[int64]Module, len(modules))}
	for _, module := range modules {
		if err := module.validate(built.byID); err != nil {
			return Modules{}, err
		}
		built.byID[module.ActivityID] = module
	}
	return built, nil
}

func (module Module) validate(built map[int64]Module) error {
	if module.ActivityID <= 0 {
		return fmt.Errorf("events: module activity id %d must be a positive client id", module.ActivityID)
	}
	if _, duplicate := built[module.ActivityID]; duplicate {
		return fmt.Errorf("events: duplicate module for activity %d", module.ActivityID)
	}
	if module.Archetype == events.ArchetypeDisplay {
		return fmt.Errorf("events: activity %d cannot have a DISPLAY module; DISPLAY is the default", module.ActivityID)
	}
	if !servedArchetype(module.Archetype) {
		return fmt.Errorf("events: module activity %d has unknown archetype %q", module.ActivityID, module.Archetype)
	}
	if module.Archetype == events.ArchetypeMinigame {
		if module.Minigame == nil {
			return fmt.Errorf("events: MINIGAME module activity %d has no child", module.ActivityID)
		}
		return nil
	}
	if module.Minigame != nil {
		return fmt.Errorf("events: module activity %d carries a MINIGAME child on archetype %s", module.ActivityID, module.Archetype)
	}
	return nil
}

func servedArchetype(archetype events.Archetype) bool {
	switch archetype {
	case events.ArchetypeRuleModifier, events.ArchetypeTieredClaim, events.ArchetypeExchange, events.ArchetypeMinigame:
		return true
	default:
		return false
	}
}

// Served reports the archetype MID 229 serves for one activity id.
func (modules Modules) Served(activityID int64) (events.Archetype, bool) {
	module, found := modules.byID[activityID]
	if !found {
		return "", false
	}
	return module.Archetype, true
}

// Details returns the module's details builder, nil when it keeps the generic
// details.
func (modules Modules) Details(activityID int64) ActivityDetailBuilder {
	module, found := modules.byID[activityID]
	if !found {
		return nil
	}
	return module.Details
}

// Minigame returns the module's MINIGAME child, nil for any other module.
func (modules Modules) Minigame(activityID int64) MinigameChild {
	module, found := modules.byID[activityID]
	if !found {
		return nil
	}
	return module.Minigame
}

// Catalogue returns the module's optional pinned-catalogue capability. A
// module with no MINIGAME child, or a child that does not implement it, keeps
// the old readiness behaviour (nil).
func (modules Modules) Catalogue(activityID int64) CatalogueReadiness {
	child := modules.Minigame(activityID)
	if child == nil {
		return nil
	}
	catalogue, ok := child.(CatalogueReadiness)
	if !ok {
		return nil
	}
	return catalogue
}

// MinigameIDs lists the MINIGAME module ids in ascending order.
func (modules Modules) MinigameIDs() []int64 {
	ids := make([]int64, 0, len(modules.byID))
	for activityID, module := range modules.byID {
		if module.Minigame != nil {
			ids = append(ids, activityID)
		}
	}
	sort.Slice(ids, func(left, right int) bool { return ids[left] < ids[right] })
	return ids
}

// CoreModules are the events owner's built-in events: 1008 lives in this
// package and 1071 in the campaign hook (EA-17).
func CoreModules() []Module {
	return []Module{
		{ActivityID: 1008, Archetype: events.ArchetypeRuleModifier},
		{ActivityID: 1071, Archetype: events.ArchetypeTieredClaim},
	}
}
