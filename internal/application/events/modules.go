package events

import (
	"fmt"
	"reflect"
	"sort"
	"strconv"
	"strings"

	dcombat "gxb.local/backend/v2/internal/domain/combat"
	"gxb.local/backend/v2/internal/domain/events"
)

// Module is one built event: the client activity id, the archetype MID 229
// serves for it, and its optional child pieces (EA-17). The extension runtime
// adds the claim capabilities and declared reply counters this one registration
// source derives everything from.
type Module struct {
	ActivityID int64
	Archetype  events.Archetype
	Details    ActivityDetailBuilder
	Minigame   MinigameChild
	// Claims is the legacy MID 231 child arm; TransactionalClaims is the new
	// caller-transaction arm. They are mutually exclusive.
	Claims              MinigameClaim
	TransactionalClaims TransactionalClaims
	// Catalogue is the explicit pinned-catalogue capability. A transactional
	// module requires it; legacy modules fall back to the lifecycle child.
	Catalogue CatalogueReadiness
	// RewardCounters names the additional top-level success fields the module
	// may return. Declarations are validated once at startup.
	RewardCounters []string
	// BattleModes are the combat-mode rows this event declares. Modules derives each row's Source from ActivityID; a row must leave Source empty.
	BattleModes []dcombat.ModeRegistration
	// PendingBattleRuns is the H5 seam of a module whose battle run can outlive
	// its occurrence: the shared ClosedBattleRunReconciler completes it on the
	// server once the event closed (EVENT_BATTLE_BRIDGE_V1 section 3).
	PendingBattleRuns PendingBattleRuns
	// Disabled keeps the compiled request shape but stops serving, details,
	// scheduling and fresh claims.
	Disabled bool
}

// reservedRewardCounters are the existing shared success and refusal envelope
// fields; a module counter may never replace one of them.
var reservedRewardCounters = map[string]struct{}{
	"awards": {}, "award": {}, "activity_id": {}, "base_info": {}, "activity_info": {},
	"sign_times": {}, "lucky_star": {}, "pray_msg": {}, "pray_player": {},
	"event_type": {}, "error": {}, "error_code": {}, "error_msg": {},
}

// Modules is the one list of built events the composition root builds.
type Modules struct {
	byID map[int64]Module
}

// NewModules refuses a module no player could ever reach or one whose compiled
// capabilities contradict each other, so the composition root fails at start
// instead of serving an inconsistent registry.
func NewModules(modules ...Module) (Modules, error) {
	built := Modules{byID: make(map[int64]Module, len(modules))}
	for _, module := range modules {
		if err := module.validate(built.byID); err != nil {
			return Modules{}, err
		}
		if len(module.RewardCounters) != 0 {
			module.RewardCounters = append([]string(nil), module.RewardCounters...)
		}
		if len(module.BattleModes) != 0 {
			module.BattleModes = append([]dcombat.ModeRegistration(nil), module.BattleModes...)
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
	for name, capability := range map[string]any{
		"details": module.Details, "minigame": module.Minigame, "claims": module.Claims,
		"transactional claims": module.TransactionalClaims, "catalogue": module.Catalogue,
		"pending battle runs": module.PendingBattleRuns,
	} {
		if typedNil(capability) {
			return fmt.Errorf("events: module activity %d has a typed nil %s capability", module.ActivityID, name)
		}
	}
	if module.Archetype == events.ArchetypeMinigame && module.Minigame == nil {
		return fmt.Errorf("events: MINIGAME module activity %d has no child", module.ActivityID)
	}
	if module.Archetype != events.ArchetypeMinigame && module.Minigame != nil {
		return fmt.Errorf("events: module activity %d carries a MINIGAME child on archetype %s", module.ActivityID, module.Archetype)
	}
	if module.Claims != nil && module.Archetype != events.ArchetypeMinigame {
		return fmt.Errorf("events: module activity %d carries a claim handler on archetype %s", module.ActivityID, module.Archetype)
	}
	if module.Claims != nil && module.TransactionalClaims != nil {
		return fmt.Errorf("events: module activity %d carries both a legacy and a transactional claim handler", module.ActivityID)
	}
	if module.TransactionalClaims != nil {
		if module.Minigame == nil {
			return fmt.Errorf("events: transactional module activity %d has no lifecycle child", module.ActivityID)
		}
		if module.Catalogue == nil {
			return fmt.Errorf("events: transactional module activity %d has no explicit catalogue capability", module.ActivityID)
		}
	}
	if err := module.validateRewardCounters(); err != nil {
		return err
	}
	if err := validateBattleModes(module.ActivityID, module.BattleModes); err != nil {
		return err
	}
	return nil
}

// legacyEventModeKeys are the two runtime rows whose keys predate the
// EVT_<activity>_ convention; B5 keeps them stable for stored route documents.
var legacyEventModeKeys = map[dcombat.ModeKey]struct{}{
	dcombat.ModeLvbuTournament: {},
	dcombat.ModeZhugeEnemy:     {},
}

// validateBattleModes refuses a declared row composition could not register
// under this activity: it must be complete, must not name its own source, and
// must carry the event key convention unless it is one of the two legacy keys.
func validateBattleModes(activityID int64, rows []dcombat.ModeRegistration) error {
	prefix := "EVT_" + strconv.FormatInt(activityID, 10) + "_"
	seen := make(map[dcombat.ModeKey]struct{}, len(rows))
	for _, row := range rows {
		if row.Key == "" {
			return fmt.Errorf("events: module activity %d declares a battle mode with no key", activityID)
		}
		if _, duplicate := seen[row.Key]; duplicate {
			return fmt.Errorf("events: module activity %d repeats the battle mode %q", activityID, row.Key)
		}
		seen[row.Key] = struct{}{}
		if row.Family == "" {
			return fmt.Errorf("events: battle mode %s of activity %d names no family", row.Key, activityID)
		}
		if row.DisplayName == "" {
			return fmt.Errorf("events: battle mode %s of activity %d names no display name", row.Key, activityID)
		}
		if row.Source != "" {
			return fmt.Errorf("events: battle mode %s of activity %d names its own source %q; Modules derives it", row.Key, activityID, row.Source)
		}
		if _, legacy := legacyEventModeKeys[row.Key]; legacy {
			continue
		}
		if !strings.HasPrefix(string(row.Key), prefix) {
			return fmt.Errorf("events: battle mode %s of activity %d must start with %q", row.Key, activityID, prefix)
		}
	}
	return nil
}

// RegisterBattleModes admits every enabled module's declared combat modes into
// the domain registry before composition freezes it (EVENT_BATTLE_BRIDGE_V1 B2).
func (modules Modules) RegisterBattleModes() error {
	ids := make([]int64, 0, len(modules.byID))
	for activityID := range modules.byID {
		ids = append(ids, activityID)
	}
	sort.Slice(ids, func(left, right int) bool { return ids[left] < ids[right] })
	for _, activityID := range ids {
		module := modules.byID[activityID]
		if module.Disabled || len(module.BattleModes) == 0 {
			continue
		}
		rows := make([]dcombat.ModeRegistration, 0, len(module.BattleModes))
		for _, row := range module.BattleModes {
			row.Source = "event:" + strconv.FormatInt(activityID, 10)
			rows = append(rows, row)
		}
		if err := dcombat.RegisterModes(rows...); err != nil {
			return fmt.Errorf("events: activity %d battle modes: %w", activityID, err)
		}
	}
	return nil
}

func (module Module) validateRewardCounters() error {
	seen := make(map[string]struct{}, len(module.RewardCounters))
	for _, name := range module.RewardCounters {
		if strings.TrimSpace(name) == "" {
			return fmt.Errorf("events: module activity %d declares a blank reward counter", module.ActivityID)
		}
		if _, reserved := reservedRewardCounters[name]; reserved {
			return fmt.Errorf("events: module activity %d declares the reserved reward counter %q", module.ActivityID, name)
		}
		if _, duplicate := seen[name]; duplicate {
			return fmt.Errorf("events: module activity %d repeats the reward counter %q", module.ActivityID, name)
		}
		seen[name] = struct{}{}
	}
	return nil
}

func typedNil(capability any) bool {
	if capability == nil {
		return false
	}
	reflected := reflect.ValueOf(capability)
	switch reflected.Kind() {
	case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Ptr, reflect.Slice:
		return reflected.IsNil()
	}
	return false
}

func servedArchetype(archetype events.Archetype) bool {
	switch archetype {
	case events.ArchetypeRuleModifier, events.ArchetypeTieredClaim, events.ArchetypeExchange, events.ArchetypeMinigame:
		return true
	default:
		return false
	}
}

// registeredModule returns the compiled registration, including a disabled one.
func (modules Modules) registeredModule(activityID int64) Module {
	return modules.byID[activityID]
}

// compiledDisabled reports a registered module that keeps its compiled shape
// but is not served. An unregistered id is not disabled: it keeps the legacy
// generic/display path.
func (modules Modules) compiledDisabled(activityID int64) bool {
	module, found := modules.byID[activityID]
	return found && module.Disabled
}

func (modules Modules) serving(activityID int64) (Module, bool) {
	module, found := modules.byID[activityID]
	if !found || module.Disabled {
		return Module{}, false
	}
	return module, true
}

// Served reports the archetype MID 229 serves for one activity id.
func (modules Modules) Served(activityID int64) (events.Archetype, bool) {
	module, found := modules.serving(activityID)
	if !found {
		return "", false
	}
	return module.Archetype, true
}

// Details returns the module's details builder, nil when it keeps the generic
// details or is disabled.
func (modules Modules) Details(activityID int64) ActivityDetailBuilder {
	module, found := modules.serving(activityID)
	if !found {
		return nil
	}
	return module.Details
}

// Minigame returns the module's lifecycle child, nil for any other module.
func (modules Modules) Minigame(activityID int64) MinigameChild {
	module, found := modules.serving(activityID)
	if !found {
		return nil
	}
	return module.Minigame
}

// Catalogue returns the module's pinned-catalogue capability. An explicit
// capability wins; a legacy module falls back to its lifecycle child, and a
// disabled module never exposes the capability.
func (modules Modules) Catalogue(activityID int64) CatalogueReadiness {
	module, found := modules.serving(activityID)
	if !found {
		return nil
	}
	if module.Catalogue != nil {
		return module.Catalogue
	}
	child := module.Minigame
	if child == nil {
		return nil
	}
	catalogue, ok := child.(CatalogueReadiness)
	if !ok {
		return nil
	}
	return catalogue
}

// MinigameIDs lists the served MINIGAME module ids in ascending order.
func (modules Modules) MinigameIDs() []int64 {
	ids := make([]int64, 0, len(modules.byID))
	for activityID, module := range modules.byID {
		if module.Minigame != nil && !module.Disabled {
			ids = append(ids, activityID)
		}
	}
	sort.Slice(ids, func(left, right int) bool { return ids[left] < ids[right] })
	return ids
}

// PendingBattleRunModules lists the served modules whose battle runs can
// outlive their occurrence, in ascending activity id order.
func (modules Modules) PendingBattleRunModules() []Module {
	ids := make([]int64, 0, len(modules.byID))
	for activityID, module := range modules.byID {
		if module.PendingBattleRuns != nil && !module.Disabled {
			ids = append(ids, activityID)
		}
	}
	sort.Slice(ids, func(left, right int) bool { return ids[left] < ids[right] })
	out := make([]Module, 0, len(ids))
	for _, activityID := range ids {
		out = append(out, modules.byID[activityID])
	}
	return out
}

func (modules Modules) rewardCounters(activityID int64) []string {
	return modules.byID[activityID].RewardCounters
}

// NewClaimService derives the compiled legacy claim handlers from the one
// validated module registry. It refuses a competing handwritten map and a
// transactional module whose runtime was not wired.
func NewClaimService(service ClaimService) (ClaimService, error) {
	if len(service.Minigames) != 0 {
		return ClaimService{}, fmt.Errorf("events: claim service already carries a claim map; derive it from Modules")
	}
	claims := make(map[int64]MinigameClaim)
	transactional := false
	for activityID, module := range service.Modules.byID {
		if module.Claims != nil {
			claims[activityID] = module.Claims
		}
		if module.TransactionalClaims != nil {
			transactional = true
		}
	}
	service.Minigames = claims
	service.Mutations.Modules = service.Modules
	if transactional && !service.Mutations.ready() {
		return ClaimService{}, fmt.Errorf("events: transactional claim modules need a wired mutation runtime")
	}
	return service, nil
}

// CoreModules are the events owner's built-in events: the 1007/1008/1009
// double-drop banners are RULE_MODIFIERs and 1071 lives in the campaign hook
// (EA-17). Every one must be registered so MID 229 serves its occurrence.
func CoreModules() []Module {
	return []Module{
		{ActivityID: 1007, Archetype: events.ArchetypeRuleModifier},
		{ActivityID: 1008, Archetype: events.ArchetypeRuleModifier},
		{ActivityID: 1009, Archetype: events.ArchetypeRuleModifier},
		{ActivityID: 1071, Archetype: events.ArchetypeTieredClaim},
	}
}
