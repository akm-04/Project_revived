package summon

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"gxb.local/backend/v2/internal/application/operator"
	d "gxb.local/backend/v2/internal/domain/summon"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// fakeTuningContent serves the builtin summon catalog without a database.
type fakeTuningContent struct{ catalog d.Catalog }

func (fakeTuningContent) ActiveRevision(context.Context, tx.Queryer) (string, error) {
	return strings.Repeat("a", 64), nil
}

func (f fakeTuningContent) SummonCatalogTx(context.Context, tx.Queryer, string) (d.Catalog, error) {
	return f.catalog, nil
}

func tuningTestContent(t *testing.T) fakeTuningContent {
	t.Helper()
	raw, err := os.ReadFile("../../content/builtin/generated/summon_catalog.json")
	if err != nil {
		t.Fatal(err)
	}
	var catalog d.Catalog
	if err = json.Unmarshal(raw, &catalog); err != nil {
		t.Fatal(err)
	}
	if err = catalog.Validate(); err != nil {
		t.Fatal(err)
	}
	return fakeTuningContent{catalog: catalog}
}

type stubTuningTx struct{ tx.Tx }

type fakeTuningStore struct {
	current   TuningRevision
	found     bool
	revisions map[int64]TuningRevision
	inserted  []TuningRevision
}

func (f *fakeTuningStore) TuningRevisionCurrentTx(context.Context, tx.Queryer, bool) (TuningRevision, bool, error) {
	return f.current, f.found, nil
}

func (f *fakeTuningStore) TuningRevisionTx(_ context.Context, _ tx.Queryer, revision int64) (TuningRevision, bool, error) {
	row, found := f.revisions[revision]
	return row, found, nil
}

func (f *fakeTuningStore) TuningRevisionHistoryTx(context.Context, tx.Queryer, int) ([]TuningRevision, error) {
	return nil, nil
}

func (f *fakeTuningStore) InsertTuningRevisionTx(_ context.Context, _ tx.Tx, row TuningRevision) error {
	f.inserted = append(f.inserted, row)
	return nil
}

func tuningScope() tx.Scope {
	return tx.Scope{Tx: stubTuningTx{}, Operation: operation.Context{StartedAt: time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)}}
}

func tuningCommand(name, scope string, revision *int64, payload string) operator.Command {
	return operator.Command{
		ModuleCommand: name,
		Envelope: operator.Envelope{
			Principal: "root", Role: operator.RoleRoot, Scope: scope,
			Reason: "unit test", SemanticKey: "summon-tuning-key", ExpectedRevision: revision,
		},
		Payload: json.RawMessage(payload),
	}
}

func tuningRevision(value int64) *int64 { return &value }

func tuningRefusalCode(t *testing.T, err error) string {
	t.Helper()
	var refusal *operator.Refusal
	if !errors.As(err, &refusal) {
		t.Fatalf("want a typed refusal, got %v", err)
	}
	return refusal.Code
}

func TestSummonTuningSetRefusesInvalidDocumentAndKeepsLastGood(t *testing.T) {
	store := &fakeTuningStore{found: true, current: TuningRevision{Revision: 4, Document: FactoryTuning()}}
	handler := TuningCommands{Store: store, Content: tuningTestContent(t)}.Handlers()[CommandTuningSet]
	scope := tuningScope()

	cases := map[string]string{
		"unknown field":           `{"version":1,"partner_id":10001001,"extra":true}`,
		"zero version":            `{"version":0}`,
		"unsupported version":     `{"version":2}`,
		"chance above 10000":      `{"version":1,"small_super_chance_per_10000":10001}`,
		"negative pity":           `{"version":1,"medium_featured_pity_slots":-1}`,
		"juice above cap":         `{"version":1,"juice_per_pull":101}`,
		"partial class weights":   `{"version":1,"sx_class_weights":{"S":1}}`,
		"not an object":           `[]`,
		"unknown hero":            `{"version":1,"partner_id":99999999}`,
		"unknown featured order":  `{"version":1,"medium_featured_order":"sequence"}`,
		"manual without start":    `{"version":1,"medium_featured_order":"manual","medium_featured_schedule":[10001034]}`,
		"manual without schedule": `{"version":1,"medium_featured_order":"manual","medium_featured_schedule_start":"2026-12-01"}`,
		"schedule outside cohort": `{"version":1,"medium_featured_order":"manual","medium_featured_schedule":[10001001],"medium_featured_schedule_start":"2026-12-01"}`,
		"bad schedule date":       `{"version":1,"medium_featured_order":"shuffle","medium_featured_schedule_start":"2026-13-01"}`,
		"bad star weights":        `{"version":1,"hero_star_weights":{"1":5000,"2":5000}}`,
		"unknown guarantee":       `{"version":1,"small_ten_guarantee":"fragment"}`,
		"magic keys missing":      `{"version":1,"magic_fragment_weights":{"5":10000}}`,
		"negative cost":           `{"version":1,"small_single_cost":-1}`,
		"cost above cap":          `{"version":1,"magic_ten_cost":1000001}`,
	}
	for name, payload := range cases {
		_, err := handler(context.Background(), scope, tuningCommand(CommandTuningSet, "global", tuningRevision(4), payload))
		if code := tuningRefusalCode(t, err); code != CodeTuningPayloadInvalid {
			t.Fatalf("%s: refusal code = %q, want %q", name, code, CodeTuningPayloadInvalid)
		}
	}
	if len(store.inserted) != 0 {
		t.Fatalf("an invalid document wrote %d revisions", len(store.inserted))
	}
}

func TestSummonTuningSetRequiresGlobalScopeAndExpectedRevision(t *testing.T) {
	store := &fakeTuningStore{found: true, current: TuningRevision{Revision: 4, Document: FactoryTuning()}}
	handler := TuningCommands{Store: store, Content: tuningTestContent(t)}.Handlers()[CommandTuningSet]
	scope := tuningScope()
	payload := `{"version":1,"small_super_chance_per_10000":5000,"partner_id":10001001}`

	_, err := handler(context.Background(), scope, tuningCommand(CommandTuningSet, "server:1", tuningRevision(4), payload))
	if code := tuningRefusalCode(t, err); code != CodeTuningScopeNotGlobal {
		t.Fatalf("server scope refusal = %q, want %q", code, CodeTuningScopeNotGlobal)
	}

	_, err = handler(context.Background(), scope, tuningCommand(CommandTuningSet, "global", nil, payload))
	if code := tuningRefusalCode(t, err); code != CodeTuningRevisionRequired {
		t.Fatalf("missing revision refusal = %q, want %q", code, CodeTuningRevisionRequired)
	}

	_, err = handler(context.Background(), scope, tuningCommand(CommandTuningSet, "global", tuningRevision(3), payload))
	if code := tuningRefusalCode(t, err); code != operator.CodeRevisionStale {
		t.Fatalf("stale revision refusal = %q, want %q", code, operator.CodeRevisionStale)
	}

	result, err := handler(context.Background(), scope, tuningCommand(CommandTuningSet, "global", tuningRevision(4), payload))
	if err != nil {
		t.Fatal(err)
	}
	applied, ok := result.(TuningResult)
	if !ok || applied.Revision != 5 || applied.Source != CommandTuningSet {
		t.Fatalf("set result = %#v", result)
	}
	if applied.Document.Version != 1 || applied.Document.SmallSuperChance != 5000 || applied.Document.Partner != 10001001 {
		t.Fatalf("set document = %+v", applied.Document)
	}
	if len(store.inserted) != 1 || store.inserted[0].Revision != 5 {
		t.Fatalf("inserted = %+v", store.inserted)
	}
}

func TestSummonTuningRestoreWritesTheOldDocumentAsNextRevision(t *testing.T) {
	old := d.Tuning{Version: 1, Partner: 10001001}
	store := &fakeTuningStore{
		found:     true,
		current:   TuningRevision{Revision: 6, Document: FactoryTuning()},
		revisions: map[int64]TuningRevision{3: {Revision: 3, Document: old}},
	}
	handler := TuningCommands{Store: store, Content: tuningTestContent(t)}.Handlers()[CommandTuningRestore]
	scope := tuningScope()

	result, err := handler(context.Background(), scope, tuningCommand(CommandTuningRestore, "global", tuningRevision(6), `{"revision":3}`))
	if err != nil {
		t.Fatal(err)
	}
	applied, ok := result.(TuningResult)
	if !ok || applied.Revision != 7 || applied.RestoredFrom != 3 || applied.Source != CommandTuningRestore {
		t.Fatalf("restore result = %#v", result)
	}
	if applied.Document.Partner != 10001001 {
		t.Fatalf("restore document = %+v", applied.Document)
	}
	if len(store.inserted) != 1 || store.inserted[0].RestoredFrom != 3 || store.inserted[0].Revision != 7 {
		t.Fatalf("inserted = %+v", store.inserted)
	}

	_, err = handler(context.Background(), scope, tuningCommand(CommandTuningRestore, "global", tuningRevision(6), `{"revision":999}`))
	if code := tuningRefusalCode(t, err); code != CodeTuningRevisionUnknown {
		t.Fatalf("unknown restore refusal = %q, want %q", code, CodeTuningRevisionUnknown)
	}

	_, err = handler(context.Background(), scope, tuningCommand(CommandTuningRestore, "global", tuningRevision(6), `{"revision":0}`))
	if code := tuningRefusalCode(t, err); code != CodeTuningPayloadInvalid {
		t.Fatalf("zero restore refusal = %q, want %q", code, CodeTuningPayloadInvalid)
	}

	_, err = handler(context.Background(), scope, tuningCommand(CommandTuningRestore, "global", tuningRevision(6), `{"revision":3,"extra":true}`))
	if code := tuningRefusalCode(t, err); code != CodeTuningPayloadInvalid {
		t.Fatalf("unknown restore field refusal = %q, want %q", code, CodeTuningPayloadInvalid)
	}

	store.revisions[5] = TuningRevision{Revision: 5, Document: d.Tuning{Version: 1, Partner: 99999999}}
	_, err = handler(context.Background(), scope, tuningCommand(CommandTuningRestore, "global", tuningRevision(6), `{"revision":5}`))
	if code := tuningRefusalCode(t, err); code != CodeTuningPayloadInvalid {
		t.Fatalf("catalog-invalid restore refusal = %q, want %q", code, CodeTuningPayloadInvalid)
	}
	if len(store.inserted) != 1 {
		t.Fatalf("a catalog-invalid restore wrote %d revisions", len(store.inserted))
	}
}

func TestSummonTuningResetWritesFactoryDocument(t *testing.T) {
	store := &fakeTuningStore{found: true, current: TuningRevision{Revision: 9, Document: d.Tuning{Version: 1, Partner: 10001001}}}
	handler := TuningCommands{Store: store}.Handlers()[CommandTuningReset]
	scope := tuningScope()

	result, err := handler(context.Background(), scope, tuningCommand(CommandTuningReset, "global", tuningRevision(9), `{}`))
	if err != nil {
		t.Fatal(err)
	}
	applied, ok := result.(TuningResult)
	if !ok || applied.Revision != 10 || applied.Source != CommandTuningReset {
		t.Fatalf("reset result = %#v", result)
	}
	if applied.Document.Version != 1 || applied.Document.Partner != 0 {
		t.Fatalf("reset document = %+v", applied.Document)
	}
	if applied.Document.MediumFeaturedOrder != "" || applied.Document.MediumFeaturedSchedule != nil || applied.Document.MediumFeaturedScheduleStart != "" || applied.Document.HeroStarWeights != nil || applied.Document.TenHeroStarWeights != nil || applied.Document.MagicFragmentWeights != nil || applied.Document.SmallTenGuarantee != "" || applied.Document.MediumTenGuarantee != "" {
		t.Fatalf("reset kept a day-sequence or tier field: %+v", applied.Document)
	}
	if len(store.inserted) != 1 || store.inserted[0].Command != CommandTuningReset {
		t.Fatalf("inserted = %+v", store.inserted)
	}

	_, err = handler(context.Background(), scope, tuningCommand(CommandTuningReset, "global", tuningRevision(9), `{"revision":3}`))
	if code := tuningRefusalCode(t, err); code != CodeTuningPayloadInvalid {
		t.Fatalf("reset payload refusal = %q, want %q", code, CodeTuningPayloadInvalid)
	}
}

func TestSummonTuningSetRoundTripsDaySequenceAndTiers(t *testing.T) {
	store := &fakeTuningStore{found: true, current: TuningRevision{Revision: 3, Document: FactoryTuning()}}
	handler := TuningCommands{Store: store, Content: tuningTestContent(t)}.Handlers()[CommandTuningSet]
	payload := `{"version":1,
		"medium_featured_order":"manual",
		"medium_featured_schedule":[10001034,10001041,10001034],
		"medium_featured_schedule_start":"2026-12-01",
		"small_ten_super_chance_per_10000":100,
		"medium_ten_super_chance_per_10000":2000,
		"medium_ten_featured_chance_per_10000":700,
		"hero_star_weights":{"1":1000,"2":3000,"3":6000},
		"ten_hero_star_weights":{"1":0,"2":0,"3":10000},
		"small_ten_guarantee":"none",
		"medium_ten_guarantee":"item",
		"magic_fragment_weights":{"5":5000,"10":3000,"25":1500,"50":500},
		"small_single_cost":12345,
		"small_ten_cost":111111,
		"medium_single_cost":300,
		"medium_ten_cost":2600,
		"sx_single_cost":400,
		"magic_single_cost":600,
		"magic_ten_cost":6000}`
	result, err := handler(context.Background(), tuningScope(), tuningCommand(CommandTuningSet, "global", tuningRevision(3), payload))
	if err != nil {
		t.Fatal(err)
	}
	applied, ok := result.(TuningResult)
	if !ok || applied.Revision != 4 {
		t.Fatalf("set result = %#v", result)
	}
	document := applied.Document
	if document.MediumFeaturedOrder != "manual" || len(document.MediumFeaturedSchedule) != 3 || document.MediumFeaturedSchedule[1] != 10001041 || document.MediumFeaturedScheduleStart != "2026-12-01" {
		t.Fatalf("day sequence = %+v", document)
	}
	if document.SmallTenSuperChance != 100 || document.MediumTenSuperChance != 2000 || document.MediumTenFeaturedChance != 700 {
		t.Fatalf("ten chances = %+v", document)
	}
	if document.HeroStarWeights["3"] != 6000 || document.TenHeroStarWeights["3"] != 10000 || document.SmallTenGuarantee != "none" || document.MediumTenGuarantee != "item" {
		t.Fatalf("tiers = %+v", document)
	}
	if document.MagicFragmentWeights["50"] != 500 || len(document.MagicFragmentWeights) != 4 {
		t.Fatalf("magic weights = %+v", document.MagicFragmentWeights)
	}
	if document.SmallSingleCost != 12345 || document.SmallTenCost != 111111 || document.MediumSingleCost != 300 || document.MediumTenCost != 2600 || document.SXSingleCost != 400 || document.MagicSingleCost != 600 || document.MagicTenCost != 6000 {
		t.Fatalf("pull costs = %+v", document)
	}
	if len(store.inserted) != 1 || store.inserted[0].Document.MediumFeaturedOrder != "manual" {
		t.Fatalf("inserted = %+v", store.inserted)
	}
}

func TestSummonTuningModuleDeclaresBothWriterAndReaderFamilies(t *testing.T) {
	module := TuningCommands{}.Module()
	if module.ID != "tuning" || module.Title == "" {
		t.Fatalf("module = %+v", module)
	}
	commands := map[string]bool{}
	for _, command := range module.Commands {
		commands[command.Name] = true
	}
	for _, name := range []string{CommandTuningSet, CommandTuningRestore, CommandTuningReset} {
		if !commands[name] {
			t.Fatalf("module does not declare %q", name)
		}
	}
	reads := map[string]bool{}
	for _, read := range module.Reads {
		reads[read.Name] = true
	}
	for _, name := range []string{ReadTuningGet, ReadTuningStatus, ReadTuningRevisions} {
		if !reads[name] {
			t.Fatalf("module does not declare read %q", name)
		}
	}
}
