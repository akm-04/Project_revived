package commerceprivilege

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"gxb.local/backend/v2/internal/application/operator"
	d "gxb.local/backend/v2/internal/domain/privilege"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

type stubRechargeTx struct{ tx.Tx }

type fakeRechargeTuningStore struct {
	current   RechargeTuningRevision
	found     bool
	revisions map[int64]RechargeTuningRevision
	inserted  []RechargeTuningRevision
}

func (f *fakeRechargeTuningStore) RechargeTuningCurrentTx(context.Context, tx.Queryer, bool) (RechargeTuningRevision, bool, error) {
	return f.current, f.found, nil
}

func (f *fakeRechargeTuningStore) RechargeTuningRevisionTx(_ context.Context, _ tx.Queryer, revision int64) (RechargeTuningRevision, bool, error) {
	row, found := f.revisions[revision]
	return row, found, nil
}

func (f *fakeRechargeTuningStore) RechargeTuningHistoryTx(context.Context, tx.Queryer, int) ([]RechargeTuningRevision, error) {
	return nil, nil
}

func (f *fakeRechargeTuningStore) InsertRechargeTuningTx(_ context.Context, _ tx.Tx, row RechargeTuningRevision) error {
	f.inserted = append(f.inserted, row)
	return nil
}

func rechargeScope() tx.Scope {
	return tx.Scope{Tx: stubRechargeTx{}, Operation: operation.Context{StartedAt: time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)}}
}

func rechargeCommand(name, scope string, revision *int64, payload string) operator.Command {
	return operator.Command{
		ModuleCommand: name,
		Envelope: operator.Envelope{
			Principal: "root", Role: operator.RoleRoot, Scope: scope,
			Reason: "unit test", SemanticKey: "recharge-key", ExpectedRevision: revision,
		},
		Payload: json.RawMessage(payload),
	}
}

func rechargeRevision(value int64) *int64 { return &value }

func refusalCode(t *testing.T, err error) string {
	t.Helper()
	var refusal *operator.Refusal
	if !errors.As(err, &refusal) {
		t.Fatalf("want a typed refusal, got %v", err)
	}
	return refusal.Code
}

func TestRechargeTuningSetRefusesInvalidPayloadAndKeepsLastGood(t *testing.T) {
	store := &fakeRechargeTuningStore{found: true, current: RechargeTuningRevision{Revision: 4, Tuning: FactoryRechargeTuning()}}
	handler := RechargeCommands{Store: store}.Handlers()[CommandRechargeSet]
	scope := rechargeScope()

	cases := map[string]string{
		"unknown field":         `{"version":1,"mode":"GRANT","products":{},"extra":true}`,
		"unknown product field": `{"version":1,"mode":"GRANT","products":{"80001007":{"crystal":1,"bonus":2}}}`,
		"unknown mode":          `{"version":1,"mode":"BOGUS","products":{}}`,
		"zero version":          `{"version":0,"mode":"GRANT","products":{}}`,
		"unsupported version":   `{"version":2,"mode":"GRANT","products":{}}`,
		"negative value":        `{"version":1,"mode":"GRANT","products":{},"privilege_skill_max":-1}`,
		"not an object":         `[]`,
	}
	for name, payload := range cases {
		_, err := handler(context.Background(), scope, rechargeCommand(CommandRechargeSet, "global", rechargeRevision(4), payload))
		if code := refusalCode(t, err); code != CodeTuningRechargePayloadInvalid {
			t.Fatalf("%s: refusal code = %q, want %q", name, code, CodeTuningRechargePayloadInvalid)
		}
	}
	if len(store.inserted) != 0 {
		t.Fatalf("an invalid payload wrote %d revisions", len(store.inserted))
	}
}

func TestRechargeTuningSetRequiresGlobalScopeAndExpectedRevision(t *testing.T) {
	store := &fakeRechargeTuningStore{found: true, current: RechargeTuningRevision{Revision: 4, Tuning: FactoryRechargeTuning()}}
	handler := RechargeCommands{Store: store}.Handlers()[CommandRechargeSet]
	scope := rechargeScope()
	payload := `{"version":1,"mode":"GRANT","products":{"80001007":{"crystal":100,"vip_xp":100}}}`

	_, err := handler(context.Background(), scope, rechargeCommand(CommandRechargeSet, "server:1", rechargeRevision(4), payload))
	if code := refusalCode(t, err); code != CodeTuningRechargeScopeNotGlobal {
		t.Fatalf("server scope refusal = %q, want %q", code, CodeTuningRechargeScopeNotGlobal)
	}

	_, err = handler(context.Background(), scope, rechargeCommand(CommandRechargeSet, "global", nil, payload))
	if code := refusalCode(t, err); code != CodeTuningRechargeRevisionRequired {
		t.Fatalf("missing revision refusal = %q, want %q", code, CodeTuningRechargeRevisionRequired)
	}

	_, err = handler(context.Background(), scope, rechargeCommand(CommandRechargeSet, "global", rechargeRevision(3), payload))
	if code := refusalCode(t, err); code != operator.CodeRevisionStale {
		t.Fatalf("stale revision refusal = %q, want %q", code, operator.CodeRevisionStale)
	}

	result, err := handler(context.Background(), scope, rechargeCommand(CommandRechargeSet, "global", rechargeRevision(4), payload))
	if err != nil {
		t.Fatal(err)
	}
	applied, ok := result.(RechargeTuningResult)
	if !ok || applied.Revision != 5 || applied.Source != CommandRechargeSet {
		t.Fatalf("set result = %#v", result)
	}
	if clicked := applied.Document.Products["80001007"]; clicked.Crystal == nil || *clicked.Crystal != 100 {
		t.Fatalf("set document = %+v", applied.Document)
	}
	if len(store.inserted) != 1 || store.inserted[0].Revision != 5 {
		t.Fatalf("inserted = %+v", store.inserted)
	}
}

func TestRechargeTuningRestoreWritesTheOldDocumentAsNextRevision(t *testing.T) {
	old := d.ChargeTuning{Version: 1, Mode: d.TuningGrant, Products: map[string]d.ChargeOverride{"80001007": {Off: true}}}
	store := &fakeRechargeTuningStore{
		found:     true,
		current:   RechargeTuningRevision{Revision: 6, Tuning: FactoryRechargeTuning()},
		revisions: map[int64]RechargeTuningRevision{3: {Revision: 3, Tuning: old}},
	}
	handler := RechargeCommands{Store: store}.Handlers()[CommandRechargeRestore]
	scope := rechargeScope()

	result, err := handler(context.Background(), scope, rechargeCommand(CommandRechargeRestore, "global", rechargeRevision(6), `{"revision":3}`))
	if err != nil {
		t.Fatal(err)
	}
	applied, ok := result.(RechargeTuningResult)
	if !ok || applied.Revision != 7 || applied.RestoredFrom != 3 || applied.Source != CommandRechargeRestore {
		t.Fatalf("restore result = %#v", result)
	}
	if !applied.Document.Products["80001007"].Off {
		t.Fatalf("restore document = %+v", applied.Document)
	}
	if len(store.inserted) != 1 || store.inserted[0].RestoredFrom != 3 || store.inserted[0].Revision != 7 {
		t.Fatalf("inserted = %+v", store.inserted)
	}

	_, err = handler(context.Background(), scope, rechargeCommand(CommandRechargeRestore, "global", rechargeRevision(6), `{"revision":999}`))
	if code := refusalCode(t, err); code != CodeTuningRechargeRevisionUnknown {
		t.Fatalf("unknown restore refusal = %q, want %q", code, CodeTuningRechargeRevisionUnknown)
	}

	_, err = handler(context.Background(), scope, rechargeCommand(CommandRechargeRestore, "global", rechargeRevision(6), `{"revision":0}`))
	if code := refusalCode(t, err); code != CodeTuningRechargePayloadInvalid {
		t.Fatalf("zero restore refusal = %q, want %q", code, CodeTuningRechargePayloadInvalid)
	}

	_, err = handler(context.Background(), scope, rechargeCommand(CommandRechargeRestore, "global", rechargeRevision(6), `{"revision":3,"extra":true}`))
	if code := refusalCode(t, err); code != CodeTuningRechargePayloadInvalid {
		t.Fatalf("unknown restore field refusal = %q, want %q", code, CodeTuningRechargePayloadInvalid)
	}
}

func TestRechargeTuningResetWritesFactoryDocument(t *testing.T) {
	store := &fakeRechargeTuningStore{found: true, current: RechargeTuningRevision{Revision: 9, Tuning: d.ChargeTuning{Version: 1, Mode: d.TuningDisabled, Products: map[string]d.ChargeOverride{"80001007": {Off: true}}}}}
	handler := RechargeCommands{Store: store}.Handlers()[CommandRechargeReset]
	scope := rechargeScope()

	result, err := handler(context.Background(), scope, rechargeCommand(CommandRechargeReset, "global", rechargeRevision(9), `{}`))
	if err != nil {
		t.Fatal(err)
	}
	applied, ok := result.(RechargeTuningResult)
	if !ok || applied.Revision != 10 || applied.Source != CommandRechargeReset {
		t.Fatalf("reset result = %#v", result)
	}
	if applied.Document.Mode != d.TuningGrant || len(applied.Document.Products) != 0 {
		t.Fatalf("reset document = %+v", applied.Document)
	}
	if len(store.inserted) != 1 || store.inserted[0].Command != CommandRechargeReset {
		t.Fatalf("inserted = %+v", store.inserted)
	}

	_, err = handler(context.Background(), scope, rechargeCommand(CommandRechargeReset, "global", rechargeRevision(9), `{"revision":3}`))
	if code := refusalCode(t, err); code != CodeTuningRechargePayloadInvalid {
		t.Fatalf("reset payload refusal = %q, want %q", code, CodeTuningRechargePayloadInvalid)
	}
}

func TestRechargeTuningModuleDeclaresBothWriterAndReaderFamilies(t *testing.T) {
	module := RechargeCommands{}.Module()
	if module.ID != "tuning" || module.Title == "" {
		t.Fatalf("module = %+v", module)
	}
	commands := map[string]bool{}
	for _, command := range module.Commands {
		commands[command.Name] = true
	}
	for _, name := range []string{CommandRechargeSet, CommandRechargeRestore, CommandRechargeReset} {
		if !commands[name] {
			t.Fatalf("module does not declare %q", name)
		}
	}
	reads := map[string]bool{}
	for _, read := range module.Reads {
		reads[read.Name] = true
	}
	for _, name := range []string{ReadRechargeGet, ReadRechargeStatus, ReadRechargeRevisions} {
		if !reads[name] {
			t.Fatalf("module does not declare read %q", name)
		}
	}
}
