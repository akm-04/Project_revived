package memoir

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"gxb.local/backend/v2/internal/application/operator"
	d "gxb.local/backend/v2/internal/domain/memoir"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

type tuningFakeContent struct {
	catalog d.Catalog
	err     error
}

func (fake tuningFakeContent) ActiveRevision(context.Context, tx.Queryer) (string, error) {
	return "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef", fake.err
}

func (fake tuningFakeContent) MemoirCatalogTx(context.Context, tx.Queryer, string) (d.Catalog, error) {
	return fake.catalog, fake.err
}

type tuningFakeTx struct{ tx.Tx }

type tuningFakeStore struct {
	current   TuningRevision
	found     bool
	revisions map[int64]TuningRevision
	inserted  []TuningRevision
}

func (fake *tuningFakeStore) TuningRevisionCurrentTx(context.Context, tx.Queryer, bool) (TuningRevision, bool, error) {
	return fake.current, fake.found, nil
}

func (fake *tuningFakeStore) TuningRevisionTx(_ context.Context, _ tx.Queryer, revision int64) (TuningRevision, bool, error) {
	row, found := fake.revisions[revision]
	return row, found, nil
}

func (fake *tuningFakeStore) TuningRevisionHistoryTx(context.Context, tx.Queryer, int) ([]TuningRevision, error) {
	return nil, nil
}

func (fake *tuningFakeStore) InsertTuningRevisionTx(_ context.Context, _ tx.Tx, row TuningRevision) error {
	fake.inserted = append(fake.inserted, row)
	return nil
}

func tuningTestCatalog() d.Catalog {
	return d.Catalog{Boxes: []d.Box{{ID: 1, Rows: []d.Drop{{Item: 2, Rate: 100}}}}}
}

func tuningTestScope() tx.Scope {
	return tx.Scope{Tx: tuningFakeTx{}, Operation: operation.Context{StartedAt: time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)}}
}

func tuningTestCommand(name, scope string, revision *int64, payload string) operator.Command {
	return operator.Command{
		ModuleCommand: name,
		Envelope: operator.Envelope{
			Principal: "root", Role: operator.RoleRoot, Scope: scope,
			Reason: "unit test", SemanticKey: "memoir-tuning-key", ExpectedRevision: revision,
		},
		Payload: json.RawMessage(payload),
	}
}

func tuningTestRevision(value int64) *int64 { return &value }

func tuningTestRefusal(t *testing.T, err error) string {
	t.Helper()
	var refusal *operator.Refusal
	if !errors.As(err, &refusal) {
		t.Fatalf("want a typed refusal, got %v", err)
	}
	return refusal.Code
}

func TestMemoirTuningSetRefusesInvalidDocumentAndKeepsLastGood(t *testing.T) {
	store := &tuningFakeStore{found: true, current: TuningRevision{Revision: 4, Document: FactoryTuning()}}
	handler := TuningCommands{Store: store, Content: tuningFakeContent{catalog: tuningTestCatalog()}}.Handlers()[CommandTuningSet]
	scope := tuningTestScope()
	for name, payload := range map[string]string{
		"unknown field":  `{"version":1,"box_rates":{},"extra":true}`,
		"wrong version":  `{"version":2,"box_rates":{}}`,
		"unknown box":    `{"version":1,"box_rates":{"9":{"2":50}}}`,
		"unknown item":   `{"version":1,"box_rates":{"1":{"9":50}}}`,
		"negative rate":  `{"version":1,"box_rates":{"1":{"2":-1}}}`,
		"rate too large": `{"version":1,"box_rates":{"1":{"2":100001}}}`,
		"not an object":  `[]`,
	} {
		_, err := handler(context.Background(), scope, tuningTestCommand(CommandTuningSet, "global", tuningTestRevision(4), payload))
		if code := tuningTestRefusal(t, err); code != CodeTuningPayloadInvalid {
			t.Fatalf("%s: refusal = %q, want %q", name, code, CodeTuningPayloadInvalid)
		}
	}
	if len(store.inserted) != 0 {
		t.Fatalf("an invalid document wrote %d revisions", len(store.inserted))
	}
}

func TestMemoirTuningSetRequiresGlobalScopeAndExpectedRevision(t *testing.T) {
	store := &tuningFakeStore{found: true, current: TuningRevision{Revision: 4, Document: FactoryTuning()}}
	handler := TuningCommands{Store: store, Content: tuningFakeContent{catalog: tuningTestCatalog()}}.Handlers()[CommandTuningSet]
	scope := tuningTestScope()
	payload := `{"version":1,"box_rates":{"1":{"2":50}}}`

	if _, err := handler(context.Background(), scope, tuningTestCommand(CommandTuningSet, "server:1", tuningTestRevision(4), payload)); tuningTestRefusal(t, err) != CodeTuningScopeNotGlobal {
		t.Fatalf("server scope refusal = %q", tuningTestRefusal(t, err))
	}
	if _, err := handler(context.Background(), scope, tuningTestCommand(CommandTuningSet, "global", nil, payload)); tuningTestRefusal(t, err) != CodeTuningRevisionRequired {
		t.Fatalf("missing revision refusal = %q", tuningTestRefusal(t, err))
	}
	if _, err := handler(context.Background(), scope, tuningTestCommand(CommandTuningSet, "global", tuningTestRevision(3), payload)); tuningTestRefusal(t, err) != operator.CodeRevisionStale {
		t.Fatalf("stale refusal = %q", tuningTestRefusal(t, err))
	}
	result, err := handler(context.Background(), scope, tuningTestCommand(CommandTuningSet, "global", tuningTestRevision(4), payload))
	if err != nil {
		t.Fatal(err)
	}
	applied, ok := result.(TuningResult)
	if !ok || applied.Revision != 5 || applied.Source != CommandTuningSet {
		t.Fatalf("set result = %#v", result)
	}
	if len(store.inserted) != 1 || store.inserted[0].Revision != 5 || store.inserted[0].Document.BoxRates["1"]["2"] != 50 {
		t.Fatalf("inserted = %+v", store.inserted)
	}
}

func TestMemoirTuningRestoreWritesTheOldDocumentAsNextRevision(t *testing.T) {
	old := d.Tuning{Version: 1, BoxRates: map[string]map[string]int64{"1": {"2": 7}}}
	store := &tuningFakeStore{
		found:     true,
		current:   TuningRevision{Revision: 6, Document: FactoryTuning()},
		revisions: map[int64]TuningRevision{3: {Revision: 3, Document: old}},
	}
	handler := TuningCommands{Store: store, Content: tuningFakeContent{catalog: tuningTestCatalog()}}.Handlers()[CommandTuningRestore]
	scope := tuningTestScope()
	result, err := handler(context.Background(), scope, tuningTestCommand(CommandTuningRestore, "global", tuningTestRevision(6), `{"revision":3}`))
	if err != nil {
		t.Fatal(err)
	}
	applied := result.(TuningResult)
	if applied.Revision != 7 || applied.RestoredFrom != 3 || applied.Document.BoxRates["1"]["2"] != 7 {
		t.Fatalf("restore result = %#v", result)
	}
	if _, err = handler(context.Background(), scope, tuningTestCommand(CommandTuningRestore, "global", tuningTestRevision(6), `{"revision":999}`)); tuningTestRefusal(t, err) != CodeTuningRevisionUnknown {
		t.Fatalf("unknown restore refusal = %q", tuningTestRefusal(t, err))
	}
	store.revisions[5] = TuningRevision{Revision: 5, Document: d.Tuning{Version: 1, BoxRates: map[string]map[string]int64{"9": {"2": 1}}}}
	if _, err = handler(context.Background(), scope, tuningTestCommand(CommandTuningRestore, "global", tuningTestRevision(6), `{"revision":5}`)); tuningTestRefusal(t, err) != CodeTuningPayloadInvalid {
		t.Fatalf("catalog-invalid restore refusal = %q", tuningTestRefusal(t, err))
	}
}

func TestMemoirTuningResetWritesFactoryDocument(t *testing.T) {
	store := &tuningFakeStore{found: true, current: TuningRevision{Revision: 9, Document: d.Tuning{Version: 1, BoxRates: map[string]map[string]int64{"1": {"2": 1}}}}}
	handler := TuningCommands{Store: store}.Handlers()[CommandTuningReset]
	scope := tuningTestScope()
	result, err := handler(context.Background(), scope, tuningTestCommand(CommandTuningReset, "global", tuningTestRevision(9), `{}`))
	if err != nil {
		t.Fatal(err)
	}
	applied := result.(TuningResult)
	if applied.Revision != 10 || len(applied.Document.BoxRates) != 0 || applied.Source != CommandTuningReset {
		t.Fatalf("reset result = %#v", result)
	}
	if _, err = handler(context.Background(), scope, tuningTestCommand(CommandTuningReset, "global", tuningTestRevision(9), `{"revision":3}`)); tuningTestRefusal(t, err) != CodeTuningPayloadInvalid {
		t.Fatalf("reset payload refusal = %q", tuningTestRefusal(t, err))
	}
}
