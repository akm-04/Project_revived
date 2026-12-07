package events

import (
	"context"
	"strconv"
	"strings"
	"testing"
	"time"

	"gxb.local/backend/v2/internal/domain/events"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/tx"
)

func coreModules(t *testing.T) Modules {
	t.Helper()
	modules, err := NewModules(CoreModules()...)
	if err != nil {
		t.Fatal(err)
	}
	return modules
}

type moduleChild struct{}

func (moduleChild) SettleMinigameTx(context.Context, tx.Tx, events.Occurrence, time.Time) error {
	return nil
}

func (moduleChild) PurgeMinigameTx(context.Context, tx.Tx, time.Time, int) (int64, error) {
	return 0, nil
}

type moduleDetails struct{ activityID int64 }

func (details moduleDetails) DetailsTx(context.Context, tx.Queryer, identity.PlayerID, events.Occurrence, time.Time) (map[string]any, error) {
	return map[string]any{"activity_id": details.activityID}, nil
}

func TestNewModulesRefusesInvalidModules(t *testing.T) {
	builder := moduleDetails{activityID: 2001}
	tests := []struct {
		name    string
		modules []Module
		want    string
	}{
		{"zero id", []Module{{ActivityID: 0, Archetype: events.ArchetypeRuleModifier}}, "must be a positive client id"},
		{"negative id", []Module{{ActivityID: -2001, Archetype: events.ArchetypeRuleModifier}}, "must be a positive client id"},
		{"duplicate id", []Module{
			{ActivityID: 2001, Archetype: events.ArchetypeRuleModifier},
			{ActivityID: 2001, Archetype: events.ArchetypeRuleModifier},
		}, "duplicate module"},
		{"unknown archetype", []Module{{ActivityID: 2001, Archetype: "UNKNOWN"}}, "unknown archetype"},
		{"display", []Module{{ActivityID: 2001, Archetype: events.ArchetypeDisplay}}, "DISPLAY is the default"},
		{"minigame without child", []Module{{ActivityID: 2001, Archetype: events.ArchetypeMinigame, Details: builder}}, "has no child"},
		{"child on non-minigame", []Module{{ActivityID: 2001, Archetype: events.ArchetypeRuleModifier, Minigame: moduleChild{}}}, "carries a MINIGAME child"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := NewModules(test.modules...)
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("err = %v, want %q", err, test.want)
			}
		})
	}
}

func TestModulesServeLookups(t *testing.T) {
	details := moduleDetails{activityID: 1083}
	child := moduleChild{}
	modules, err := NewModules(
		Module{ActivityID: 1008, Archetype: events.ArchetypeRuleModifier},
		Module{ActivityID: 1071, Archetype: events.ArchetypeTieredClaim},
		Module{ActivityID: 1083, Archetype: events.ArchetypeMinigame, Details: details, Minigame: child},
	)
	if err != nil {
		t.Fatal(err)
	}
	for activityID, want := range map[int64]events.Archetype{
		1008: events.ArchetypeRuleModifier,
		1071: events.ArchetypeTieredClaim,
		1083: events.ArchetypeMinigame,
	} {
		archetype, served := modules.Served(activityID)
		if !served || archetype != want {
			t.Fatalf("Served(%d) = %s %v, want %s", activityID, archetype, served, want)
		}
	}
	if archetype, served := modules.Served(1099); served || archetype != "" {
		t.Fatalf("an unlisted id must not be served: %s %v", archetype, served)
	}
	if got := modules.Details(1083); got != details {
		t.Fatalf("Details(1083) = %#v", got)
	}
	if got := modules.Details(1008); got != nil {
		t.Fatalf("Details(1008) = %#v, want nil", got)
	}
	if got := modules.Minigame(1083); got != child {
		t.Fatalf("Minigame(1083) = %#v", got)
	}
	if got := modules.Minigame(1008); got != nil {
		t.Fatalf("Minigame(1008) = %#v, want nil", got)
	}
	ids := modules.MinigameIDs()
	if len(ids) != 1 || ids[0] != 1083 {
		t.Fatalf("MinigameIDs = %v, want [1083]", ids)
	}
}

func TestZeroModulesServesNothing(t *testing.T) {
	var modules Modules
	if _, served := modules.Served(1008); served {
		t.Fatal("the zero Modules must serve nothing")
	}
	if modules.Details(1083) != nil || modules.Minigame(1083) != nil || len(modules.MinigameIDs()) != 0 {
		t.Fatal("the zero Modules must answer empty lookups")
	}
}

func TestCoreModulesAreTheBuiltInEvents(t *testing.T) {
	modules := coreModules(t)
	for _, activityID := range []int64{1007, 1008, 1009} {
		if archetype, served := modules.Served(activityID); !served || archetype != events.ArchetypeRuleModifier {
			t.Fatalf("%d = %s %v", activityID, archetype, served)
		}
	}
	if archetype, served := modules.Served(1071); !served || archetype != events.ArchetypeTieredClaim {
		t.Fatalf("1071 = %s %v", archetype, served)
	}
	if ids := modules.MinigameIDs(); len(ids) != 0 {
		t.Fatalf("core modules carry a MINIGAME child: %v", ids)
	}
}

func deployCommands(modules Modules) Commands {
	return Commands{Store: newSyncMemoryStore(), Gifts: syncGifts{}, Catalogue: syncCatalogue{}, DisplayUnsafe: DisplayUnsafeActivities{}, Modules: modules}
}

func minigameDefinition(t *testing.T, activityID int64) events.Definition {
	t.Helper()
	raw := "{\"activity_id\":" + strconv.FormatInt(activityID, 10) + ",\"revision\":1,\"archetype\":\"MINIGAME\",\"client_requirements\":{},\"default_days\":3}"
	definition, err := events.ParseDefinition([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	return definition
}

func TestDeployRefusesMinigameWithoutModule(t *testing.T) {
	commands := deployCommands(coreModules(t))
	definition := minigameDefinition(t, 2084)
	_, err := commands.Deploy(context.Background(), stubTx{}, "unit-deploy-minigame", definition, time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC))
	refusal := refusalOf(t, err)
	if refusal.Code != CodeDefinitionInvalid {
		t.Fatalf("code = %s, want %s", refusal.Code, CodeDefinitionInvalid)
	}
	want := "events: invalid definition: activity 2084 has no MINIGAME owner"
	if refusal.Message != want {
		t.Fatalf("message = %q, want %q", refusal.Message, want)
	}
}

func TestDeployAcceptsMinigameWithModule(t *testing.T) {
	modules, err := NewModules(append(CoreModules(), Module{ActivityID: 2084, Archetype: events.ArchetypeMinigame, Minigame: moduleChild{}})...)
	if err != nil {
		t.Fatal(err)
	}
	commands := deployCommands(modules)
	result, err := commands.Deploy(context.Background(), stubTx{}, "unit-deploy-minigame-owner", minigameDefinition(t, 2084), time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	if !result.Created || result.ActivityID != 2084 || result.Revision != 1 {
		t.Fatalf("deploy result = %+v", result)
	}
}

func TestScheduleAndListAgreeOnAnUnbuiltMinigame(t *testing.T) {
	at := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	definition := events.Definition{ActivityID: 2084, Revision: 1, Archetype: events.ArchetypeMinigame, DefaultDays: 3}
	hooks, err := NewHookRegistry()
	if err != nil {
		t.Fatal(err)
	}
	commands := Commands{Store: readinessStore{record: DefinitionRecord{ActivityID: 2084, Revision: 1, Body: definition}}, Hooks: hooks, Coverage: syncCoverage{covered: true}, Modules: coreModules(t)}

	scheduled, err := commands.scheduleHandler(context.Background(), handlerScope(at), handlerCommand(t, "events.schedule", "{\"activity_id\":2084,\"logical_server_ids\":[1],\"duration\":\"1d\"}"))
	if refusal := refusalOf(t, err); refusal.Code != CodeDefinitionInvalid {
		t.Fatalf("schedule refusal = %s", refusal.Code)
	}
	if result, ok := scheduled.(scheduleResult); ok && len(result.Occurrences) != 0 {
		t.Fatalf("schedule result = %+v", result)
	}
	listed, err := commands.definitionListHandler(context.Background(), handlerScope(at), handlerCommand(t, "events.definition.list", "{}"))
	if err != nil {
		t.Fatal(err)
	}
	result, ok := listed.(definitionListResult)
	if !ok || len(result.Definitions) != 1 || result.Definitions[0].Readiness != ReadinessMinigameUnbuilt {
		t.Fatalf("list result = %+v", listed)
	}
}

func TestActivityProjectSkipsNonDisplayForAnUnlistedID(t *testing.T) {
	base := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	end := base.Add(time.Hour)
	store := &memoStore{
		definitions: map[[2]int64]DefinitionRecord{},
		occurrences: []events.Occurrence{
			{ID: 31, LogicalServerID: 7, ActivityID: 2084, DefinitionRevision: 1, StartsAt: base.Add(-time.Hour), EndsAt: &end},
		},
	}
	store.definitions[[2]int64{2084, 1}] = DefinitionRecord{
		ActivityID: 2084, Revision: 1,
		Body: events.Definition{ActivityID: 2084, Revision: 1, Archetype: events.ArchetypeMinigame, DefaultDays: 3},
	}
	if projectActivity(t, store, nil, 2084, base) {
		t.Fatal("an id with no module must not list its stored non-DISPLAY definition")
	}
}
