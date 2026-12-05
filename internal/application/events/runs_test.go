package events

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"testing"
	"time"

	"gxb.local/backend/v2/internal/application/events/runbuilder"
	"gxb.local/backend/v2/internal/application/operator"
	"gxb.local/backend/v2/internal/application/operatorcatalog"
	"gxb.local/backend/v2/internal/domain/events"
	"gxb.local/backend/v2/internal/domain/events/skinrun"
	otadomain "gxb.local/backend/v2/internal/domain/otarelease"
	"gxb.local/backend/v2/internal/foundation/tx"
)

type fakeRunService struct {
	view        runbuilder.RunView
	showErr     error
	validated   skinrun.Definition
	environment skinrun.Environment
}

func (service *fakeRunService) Validate(definition skinrun.Definition, environment skinrun.Environment) (runbuilder.RunView, error) {
	service.validated = definition
	service.environment = environment
	return service.view, nil
}

func (service *fakeRunService) Stage(context.Context, tx.Tx, skinrun.Definition, skinrun.Environment, string, time.Time) (runbuilder.RunView, error) {
	return service.view, nil
}

func (service *fakeRunService) Show(context.Context, tx.Queryer, int64) (runbuilder.RunView, error) {
	return service.view, service.showErr
}

func (service *fakeRunService) List(context.Context, tx.Queryer, int, int64) (runbuilder.ListView, error) {
	return runbuilder.ListView{}, nil
}

type fakeRunCoverage struct {
	result otadomain.RunCoversResult
	err    error
	stamp  otadomain.RunStamp
}

func (coverage *fakeRunCoverage) CoversRun(_ context.Context, stamp otadomain.RunStamp) (otadomain.RunCoversResult, error) {
	coverage.stamp = stamp
	return coverage.result, coverage.err
}

func catalogueWithItems() operatorcatalog.Document {
	entry := func(itemID int64, name string, subType int64) operatorcatalog.Entry {
		item, sub := itemID, subType
		return operatorcatalog.Entry{ID: "item:" + name, ItemID: &item, Name: name, SubType: &sub}
	}
	return operatorcatalog.Document{Entries: []operatorcatalog.Entry{
		entry(50001950, "Snow Elf", 8), entry(50001529, "Manjusaka", 8),
		entry(50009443, "TOP Atk Pack A", 0), entry(50009445, "TOP Def Pack A", 0),
	}}
}

func probe(role string, width, height int) map[string]any {
	sum := sha256.Sum256([]byte(role))
	return map[string]any{"sha256": hex.EncodeToString(sum[:]), "width": width, "height": height, "decoded": true}
}

func runPayload(t *testing.T) []byte {
	t.Helper()
	raw, err := os.ReadFile("../../domain/events/skinrun/testdata/snow_elf_run.json")
	if err != nil {
		t.Fatalf("fixture: %v", err)
	}
	var definition map[string]any
	if err := json.Unmarshal(raw, &definition); err != nil {
		t.Fatal(err)
	}
	payload, err := json.Marshal(map[string]any{
		"definition": definition,
		"art_probe": map[string]any{
			"background": probe("background", 1280, 720), "left": probe("left", 832, 661),
			"right": probe("right", 832, 661), "tab": probe("tab", 199, 104),
			"selected_tab": probe("selected_tab", 229, 125),
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	return payload
}

func TestRunValidateHandlerCompilesTheSnowElfRun(t *testing.T) {
	service := &fakeRunService{view: runbuilder.RunView{RunID: 0, Name: "Snow Elf"}}
	commands := Commands{OperatorCatalogue: catalogueWithItems(), Runs: service}
	result, err := commands.runValidateHandler(context.Background(), tx.Scope{}, operator.Command{ModuleCommand: "events.run.validate", Payload: runPayload(t)})
	if err != nil {
		t.Fatalf("validate: %v", err)
	}
	if result == nil || service.validated.Name != "Snow Elf" {
		t.Fatalf("handler result = %+v", result)
	}
	if facts, found := service.environment.Item(50001950); !found || facts.SubType != 8 {
		t.Fatalf("skin fact = %+v", facts)
	}
	if len(service.environment.Art) != 5 {
		t.Fatalf("art facts = %d", len(service.environment.Art))
	}
}

func academyOperatorCatalogue() operatorcatalog.Document {
	entry := func(itemID int64, name string, itemType int64) operatorcatalog.Entry {
		item, kind := itemID, itemType
		return operatorcatalog.Entry{ID: "item:" + name, ItemID: &item, ItemType: &kind, Name: name}
	}
	// The production catalogue has no PARTNER_ENTITY rows, so the hero is
	// absent here and proved by Commands.Heroes instead.
	return operatorcatalog.Document{Entries: []operatorcatalog.Entry{
		entry(50005021, "Snow Shoveler", 4),
	}}
}

func academyMarketPayload(t *testing.T) []byte {
	t.Helper()
	payload, err := json.Marshal(map[string]any{"definition": map[string]any{
		"template": "academy_market", "activity_id": 1185, "name": "Academy Supermarket",
		"market_rows": []map[string]any{
			{"id": 1, "item_id": 50005021, "name": "Snow Shoveler", "num": 1, "price": 4388, "personal_limit": 1, "allserver_limit": -1},
			{"id": 2, "item_id": 10001035, "name": "Sonya", "num": 1, "price": 4388, "personal_limit": 1, "allserver_limit": -1, "hero": true},
		},
	}})
	if err != nil {
		t.Fatal(err)
	}
	return payload
}

func TestRunValidateHandlerAcceptsAcademyMarketWithoutArtProbe(t *testing.T) {
	service := &fakeRunService{}
	commands := Commands{OperatorCatalogue: academyOperatorCatalogue(), Heroes: map[int64]string{10001035: "Sonya"}, Runs: service}
	if _, err := commands.runValidateHandler(context.Background(), tx.Scope{}, operator.Command{ModuleCommand: "events.run.validate", Payload: academyMarketPayload(t)}); err != nil {
		t.Fatalf("validate: %v", err)
	}
	if service.validated.Template != skinrun.TemplateAcademyMarket || service.validated.ActivityID != skinrun.ActivityAcademyMarket {
		t.Fatalf("definition = %+v", service.validated)
	}
	if facts, found := service.environment.Item(10001035); found {
		t.Fatalf("hero still has an item fact: %+v", facts)
	}
	if service.environment.Heroes[10001035] != "Sonya" {
		t.Fatalf("hero names = %v", service.environment.Heroes)
	}
	if len(service.environment.Art) != 0 {
		t.Fatalf("art facts = %d", len(service.environment.Art))
	}
}

// TestRunValidateHandlerProvesHeroIDs proves the real service accepts a hero
// the hero catalogue names and refuses an id it does not, through the command
// handler the GUI and CLI call.
func TestRunValidateHandlerProvesHeroIDs(t *testing.T) {
	commands := Commands{OperatorCatalogue: academyOperatorCatalogue(), Heroes: map[int64]string{10001035: "Sonya"}, Runs: runbuilder.Service{}}
	if _, err := commands.runValidateHandler(context.Background(), tx.Scope{}, operator.Command{ModuleCommand: "events.run.validate", Payload: academyMarketPayload(t)}); err != nil {
		t.Fatalf("known hero refused: %v", err)
	}
	var payload map[string]any
	if err := json.Unmarshal(academyMarketPayload(t), &payload); err != nil {
		t.Fatal(err)
	}
	rows := payload["definition"].(map[string]any)["market_rows"].([]any)
	rows[1].(map[string]any)["item_id"] = 99999999
	encoded, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	_, refusalErr := commands.runValidateHandler(context.Background(), tx.Scope{}, operator.Command{ModuleCommand: "events.run.validate", Payload: encoded})
	var refusal *operator.Refusal
	if !errors.As(refusalErr, &refusal) || refusal.Code != CodeRunInvalid {
		t.Fatalf("unknown hero error = %v", refusalErr)
	}
	detail, ok := refusal.Detail.(map[string]any)
	if !ok || detail["rule"] != "RUN_GIFT_ITEM" {
		t.Fatalf("unknown hero detail = %#v", refusal.Detail)
	}
}

func TestRunPinAcceptsACodeOnlyRunCoveredByCode(t *testing.T) {
	sha := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	runID := int64(12)
	commands := &Commands{
		Runs:        &fakeRunService{view: runbuilder.RunView{RunID: 12, Template: skinrun.TemplateAcademyMarket, ActivityID: 1185, SHA256: sha}},
		RunCoverage: &fakeRunCoverage{result: otadomain.RunCoversResult{Status: otadomain.CoversMissing, MissingAssets: true}},
	}
	pin, refusal, err := commands.runPin(context.Background(), nil, 1185, &runID, time.Now())
	if err != nil || refusal != nil || pin == nil || pin.RunID != 12 {
		t.Fatalf("pin = %+v refusal = %+v err = %v", pin, refusal, err)
	}
	commands.RunCoverage = &fakeRunCoverage{result: otadomain.RunCoversResult{Status: otadomain.CoversMissing, MissingCode: true}}
	if _, refusal, _ = commands.runPin(context.Background(), nil, 1185, &runID, time.Now()); refusal == nil || refusal.Code != CodeClientContentMissed {
		t.Fatalf("missing code refusal = %+v", refusal)
	}
}

func TestRunValidateHandlerRefusesAnUnknownProbeRole(t *testing.T) {
	commands := Commands{OperatorCatalogue: catalogueWithItems(), Runs: &fakeRunService{}}
	var payload map[string]any
	if err := json.Unmarshal(runPayload(t), &payload); err != nil {
		t.Fatal(err)
	}
	payload["art_probe"].(map[string]any)["bogus"] = probe("bogus", 1, 1)
	encoded, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	_, err = commands.runValidateHandler(context.Background(), tx.Scope{}, operator.Command{ModuleCommand: "events.run.validate", Payload: encoded})
	var refusal *operator.Refusal
	if !errors.As(err, &refusal) || refusal.Code != CodeRunInvalid {
		t.Fatalf("error = %v", err)
	}
}

func TestRunPinAppliesRuleSix(t *testing.T) {
	stamp := skinrun.Stamp{RunID: 12, SHA256: "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"}
	newCommands := func(showErr error, covered otadomain.RunCoversResult) (*Commands, *fakeRunCoverage) {
		coverage := &fakeRunCoverage{result: covered}
		return &Commands{Runs: &fakeRunService{view: runbuilder.RunView{RunID: 12, Template: skinrun.TemplateSkinConsumePair, ActivityID: 1149, SHA256: stamp.SHA256}, showErr: showErr}, RunCoverage: coverage}, coverage
	}
	runID := int64(12)
	if pin, refusal, err := (Commands{}).runPin(context.Background(), nil, 1149, nil, time.Now()); pin != nil || refusal != nil || err != nil {
		t.Fatal("no run_id must not gate")
	}
	commands, coverage := newCommands(nil, otadomain.RunCoversResult{Status: otadomain.CoversCovered})
	pin, refusal, err := commands.runPin(context.Background(), nil, 1149, &runID, time.Now())
	if err != nil || refusal != nil || pin == nil || pin.RunID != 12 || coverage.stamp.SHA256 != stamp.SHA256 {
		t.Fatalf("pin = %+v refusal = %+v err = %v", pin, refusal, err)
	}
	commands, _ = newCommands(nil, otadomain.RunCoversResult{Status: otadomain.CoversMissing, MissingAssets: true})
	if _, refusal, _ = commands.runPin(context.Background(), nil, 1149, &runID, time.Now()); refusal == nil || refusal.Code != CodeClientContentMissed {
		t.Fatalf("missing release refusal = %+v", refusal)
	}
	commands, _ = newCommands(runbuilder.ErrRunNotFound, otadomain.RunCoversResult{})
	if _, refusal, _ = commands.runPin(context.Background(), nil, 1149, &runID, time.Now()); refusal == nil || refusal.Code != CodeRunNotFound {
		t.Fatalf("missing run refusal = %+v", refusal)
	}
	commands, _ = newCommands(nil, otadomain.RunCoversResult{Status: otadomain.CoversCovered})
	if _, refusal, _ = commands.runPin(context.Background(), nil, 1148, &runID, time.Now()); refusal == nil || refusal.Code != CodePayloadInvalid {
		t.Fatalf("activity refusal = %+v", refusal)
	}
}

// TestScheduleRefusesARunOfAnotherActivity proves the payload path and the
// declared field share the single runPin check: a run staged for another
// event is refused before anything is scheduled.
func TestScheduleRefusesARunOfAnotherActivity(t *testing.T) {
	commands := Commands{
		Runs:        &fakeRunService{view: runbuilder.RunView{RunID: 12, ActivityID: 1149, SHA256: "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"}},
		RunCoverage: &fakeRunCoverage{result: otadomain.RunCoversResult{Status: otadomain.CoversCovered}},
	}
	command := handlerCommand(t, "events.schedule", `{"activity_id":1148,"logical_server_ids":[1],"duration":"1d","run_id":12}`)
	_, err := commands.scheduleHandler(context.Background(), handlerScope(time.Now().UTC()), command)
	if refusal := refusalOf(t, err); refusal.Code != CodePayloadInvalid {
		t.Fatalf("code = %s, want %s", refusal.Code, CodePayloadInvalid)
	}
}

func TestOccurrenceViewCarriesTheRunID(t *testing.T) {
	runID := int64(12)
	view := viewOf(events.Occurrence{ID: 1, RunID: &runID}, time.Now().UTC())
	if view.RunID == nil || *view.RunID != runID {
		t.Fatalf("run_id = %v, want %d", view.RunID, runID)
	}
	if unpinned := viewOf(events.Occurrence{ID: 2}, time.Now().UTC()); unpinned.RunID != nil {
		t.Fatalf("an unpinned occurrence carries run_id %d", *unpinned.RunID)
	}
}

func TestApplyRunPinStoresBothColumns(t *testing.T) {
	occurrence := events.Occurrence{}
	applyRunPin(&occurrence, &events.RunPin{RunID: 3, SHA256: "abc"})
	runID, sha256, pinned := occurrence.RunPin()
	if !pinned || runID != 3 || sha256 != "abc" {
		t.Fatalf("pin = %d %q %v", runID, sha256, pinned)
	}
}
