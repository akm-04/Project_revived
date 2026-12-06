package events

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"gxb.local/backend/v2/internal/application/operator"
	"gxb.local/backend/v2/internal/foundation/tx"
)

func moduleCommand(t *testing.T, module operator.Module, name string) operator.CommandSpec {
	t.Helper()
	for _, command := range module.Commands {
		if command.Name == name {
			return command
		}
	}
	t.Fatalf("module %s does not declare %s", module.ID, name)
	return operator.CommandSpec{}
}

func TestEventsModuleRefusesEachDeclaredRequiredFieldWhenMissing(t *testing.T) {
	commands := Commands{}
	module := commands.Module()
	fixtures := map[string]map[string]any{
		"events.definition.deploy": {
			"activity_id": 1008, "revision": 1, "archetype": "RULE_MODIFIER",
			"hooks":               []any{map[string]any{"hook": "campaign.drop_multiplier", "scope": "normal", "item_kinds": []any{1}, "multiplier": 2}},
			"client_requirements": map[string]any{"lazy_assets": []any{}},
			"default_days":        1,
		},
		"events.definition.list": {"activity_id": 1008, "limit": 10},
		"events.schedule":        {"activity_id": 1008, "logical_server_ids": []any{1}, "start": "2026-11-23T00:00:00Z", "duration": "1d"},
		"events.cancel":          {"occurrence_id": 1},
		"events.end_now":         {"occurrence_id": 1},
		"events.extend":          {"occurrence_id": 1, "duration": "1d"},
		"events.set_permanent":   {"occurrence_id": 1},
		"events.occurrence.show": {"occurrence_id": 1, "limit": 10},
		"events.cycle.mode":      {"logical_server_ids": []any{1}, "mode": "AUTO"},
		"events.cycle.set": {"logical_server_ids": []any{1}, "cycle": map[string]any{
			"revision": 1, "anchor": "2026-11-23T00:00:00Z",
			"entries": []any{map[string]any{"activity_id": 1008, "duration": "3d"}},
		}},
		"events.cycle.reset":  {"logical_server_ids": []any{1}},
		"events.run.validate": {"definition": map[string]any{"template": "skin_consume_pair"}, "art_probe": map[string]any{}},
		"events.run.stage":    {"definition": map[string]any{"template": "skin_consume_pair"}, "art_probe": map[string]any{}},
		"events.run.list":     {},
		"events.run.show":     {"run_id": 1},
	}
	for name, fixture := range fixtures {
		spec := moduleCommand(t, module, name)
		for _, field := range spec.Fields {
			if !field.Required {
				continue
			}
			payload := make(map[string]any, len(fixture))
			for key, value := range fixture {
				payload[key] = value
			}
			delete(payload, field.Name)
			encoded, err := json.Marshal(payload)
			if err != nil {
				t.Fatal(err)
			}
			_, err = spec.Handler(context.Background(), tx.Scope{}, operator.Command{ModuleCommand: name, Payload: encoded})
			var refusal *operator.Refusal
			if !errors.As(err, &refusal) {
				t.Fatalf("%s without %s: err = %v", name, field.Name, err)
			}
		}
	}
}

func TestEventsListServerIsOptional(t *testing.T) {
	module := Commands{}.Module()
	if len(module.Reads) != 2 || module.Reads[0].Name != "events.list" || module.Reads[1].Name != "events.asset_status" {
		t.Fatalf("reads = %+v", module.Reads)
	}
	for _, field := range module.Reads[0].Fields {
		if field.Required {
			t.Fatalf("events.list field %s is required; without server it returns the global view (EA-15 item 5)", field.Name)
		}
		if field.Name == "server" {
			return
		}
	}
	t.Fatal("events.list no longer declares the optional server field")
}

// TestEventsAssetStatusReadIsOptional: the page asks once for the whole
// catalogue, and one activity id answers one row.
func TestEventsAssetStatusReadIsOptional(t *testing.T) {
	module := Commands{}.Module()
	read := module.Reads[1]
	if read.Name != "events.asset_status" || len(read.Fields) != 1 {
		t.Fatalf("asset status read = %+v", read)
	}
	if field := read.Fields[0]; field.Name != "activity_id" || field.Required || field.Type != operator.FieldInt {
		t.Fatalf("activity_id = %+v; want an optional int", field)
	}
}

func TestEventsModuleDeclaresEveryCommand(t *testing.T) {
	commands := Commands{}
	module := commands.Module()
	if len(module.Commands) != len(commands.Handlers()) {
		t.Fatalf("commands = %+v", module.Commands)
	}
	for name := range commands.Handlers() {
		spec := moduleCommand(t, module, name)
		if spec.Handler == nil {
			t.Fatalf("%s has a bus handler but no module handler", name)
		}
	}
}

// TestEventsScheduleDeclaresTheStagedRun proves the GUI form is offered the
// run picker field (I11A_SKIN_EVENT_BUILDER_V1 rule 7); the handler reuses
// runPin for the existence, activity and release checks.
func TestEventsScheduleDeclaresTheStagedRun(t *testing.T) {
	module := Commands{}.Module()
	runID := fieldNamed(t, moduleCommand(t, module, "events.schedule"), "run_id")
	if runID.Required || runID.Type != operator.FieldInt {
		t.Fatalf("run_id = %+v; want an optional int", runID)
	}
}

// TestEventsDeployDeclaresCurrencyCarryover: the built-in Operator GUI Advanced
// form renders and submits only declared fields, so the CPO-24 policy and its
// item list must appear in the deploy schema.
func TestEventsDeployDeclaresCurrencyCarryover(t *testing.T) {
	spec := moduleCommand(t, Commands{}.Module(), "events.definition.deploy")
	carryover := fieldNamed(t, spec, "currency_carryover")
	if carryover.Required || carryover.Type != operator.FieldString || len(carryover.Enum) != 2 || carryover.Enum[0] != "KEEP" || carryover.Enum[1] != "CLEAR" {
		t.Fatalf("currency_carryover = %+v; want an optional KEEP/CLEAR string", carryover)
	}
	items := fieldNamed(t, spec, "currency_item_ids")
	if items.Required || items.Type != operator.FieldArray {
		t.Fatalf("currency_item_ids = %+v; want an optional array", items)
	}
}

func TestEventsCycleDeclarationsMatchTheirHandlers(t *testing.T) {
	module := Commands{}.Module()
	mode := moduleCommand(t, module, "events.cycle.mode")
	servers := fieldNamed(t, mode, "logical_server_ids")
	if !servers.Required || servers.Type != operator.FieldArray {
		t.Fatalf("logical_server_ids = %+v", servers)
	}
	modeField := fieldNamed(t, mode, "mode")
	if !modeField.Required || modeField.Type != operator.FieldString || len(modeField.Enum) != 2 || modeField.Enum[0] != CycleModeAuto || modeField.Enum[1] != CycleModeOff {
		t.Fatalf("mode = %+v", modeField)
	}
	if cycle := fieldNamed(t, moduleCommand(t, module, "events.cycle.set"), "cycle"); !cycle.Required || cycle.Type != operator.FieldObject {
		t.Fatalf("cycle = %+v", cycle)
	}
	if reset := fieldNamed(t, moduleCommand(t, module, "events.cycle.reset"), "logical_server_ids"); !reset.Required {
		t.Fatalf("cycle.reset logical_server_ids = %+v", reset)
	}
}

func fieldNamed(t *testing.T, command operator.CommandSpec, name string) operator.Field {
	t.Helper()
	for _, field := range command.Fields {
		if field.Name == name {
			return field
		}
	}
	t.Fatalf("%s does not declare %s", command.Name, name)
	return operator.Field{}
}
