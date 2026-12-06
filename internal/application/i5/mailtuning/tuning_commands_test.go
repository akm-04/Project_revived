package mailtuning

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"gxb.local/backend/v2/internal/application/operator"
	d "gxb.local/backend/v2/internal/domain/mail"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

type tuningFakeTx struct{ tx.Tx }

type tuningFakeStore struct {
	current   TuningRevision
	found     bool
	revisions map[int64]TuningRevision
	inserted  []TuningRevision
}

func (fake *tuningFakeStore) MailTuningRevisionCurrentTx(context.Context, tx.Queryer, bool) (TuningRevision, bool, error) {
	return fake.current, fake.found, nil
}

func (fake *tuningFakeStore) MailTuningRevisionTx(_ context.Context, _ tx.Queryer, revision int64) (TuningRevision, bool, error) {
	row, found := fake.revisions[revision]
	return row, found, nil
}

func (fake *tuningFakeStore) MailTuningRevisionHistoryTx(context.Context, tx.Queryer, int) ([]TuningRevision, error) {
	return nil, nil
}

func (fake *tuningFakeStore) InsertMailTuningRevisionTx(_ context.Context, _ tx.Tx, row TuningRevision) error {
	fake.inserted = append(fake.inserted, row)
	return nil
}

func tuningTestScope() tx.Scope {
	return tx.Scope{Tx: tuningFakeTx{}, Operation: operation.Context{StartedAt: time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)}}
}

func tuningTestCommand(name, scope string, revision *int64, payload string) operator.Command {
	return operator.Command{
		ModuleCommand: name,
		Envelope: operator.Envelope{
			Principal: "root", Role: operator.RoleRoot, Scope: scope,
			Reason: "unit test", SemanticKey: "mail-tuning-key", ExpectedRevision: revision,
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

func TestMailTuningSetRefusesInvalidDocumentAndKeepsLastGood(t *testing.T) {
	store := &tuningFakeStore{found: true, current: TuningRevision{Revision: 4, Document: FactoryTuning()}}
	handler := TuningCommands{Store: store}.Handlers()[CommandTuningSet]
	scope := tuningTestScope()
	for name, payload := range map[string]string{
		"unknown field":     `{"version":1,"overflow_after_login_seconds":10,"ordinary_seconds":20,"extra":true}`,
		"negative overflow": `{"version":1,"overflow_after_login_seconds":-1}`,
		"negative ordinary": `{"version":1,"ordinary_seconds":-1}`,
		"negative version":  `{"version":-1}`,
		"not an object":     `[]`,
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

func TestMailTuningSetRequiresGlobalScopeAndExpectedRevision(t *testing.T) {
	store := &tuningFakeStore{found: true, current: TuningRevision{Revision: 4, Document: FactoryTuning()}}
	handler := TuningCommands{Store: store}.Handlers()[CommandTuningSet]
	scope := tuningTestScope()
	payload := `{"version":1,"overflow_after_login_seconds":10,"ordinary_seconds":20}`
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
	if !ok || applied.Revision != 5 || applied.Document.OverflowAfterLoginSeconds != 10 || applied.Document.OrdinarySeconds != 20 {
		t.Fatalf("set result = %#v", result)
	}
}

func TestMailTuningRestoreWritesTheOldDocumentAsNextRevision(t *testing.T) {
	old := d.Tuning{Version: 1, OverflowAfterLoginSeconds: 7, OrdinarySeconds: 8}
	store := &tuningFakeStore{
		found:     true,
		current:   TuningRevision{Revision: 6, Document: FactoryTuning()},
		revisions: map[int64]TuningRevision{3: {Revision: 3, Document: old}, 4: {Revision: 4, Document: d.Tuning{Version: 1, OrdinarySeconds: -1}}},
	}
	handler := TuningCommands{Store: store}.Handlers()[CommandTuningRestore]
	scope := tuningTestScope()
	result, err := handler(context.Background(), scope, tuningTestCommand(CommandTuningRestore, "global", tuningTestRevision(6), `{"revision":3}`))
	if err != nil {
		t.Fatal(err)
	}
	applied := result.(TuningResult)
	if applied.Revision != 7 || applied.RestoredFrom != 3 || applied.Document.OverflowAfterLoginSeconds != 7 {
		t.Fatalf("restore result = %#v", result)
	}
	if _, err = handler(context.Background(), scope, tuningTestCommand(CommandTuningRestore, "global", tuningTestRevision(6), `{"revision":999}`)); tuningTestRefusal(t, err) != CodeTuningRevisionUnknown {
		t.Fatalf("unknown restore refusal = %q", tuningTestRefusal(t, err))
	}
	if _, err = handler(context.Background(), scope, tuningTestCommand(CommandTuningRestore, "global", tuningTestRevision(6), `{"revision":4}`)); tuningTestRefusal(t, err) != CodeTuningPayloadInvalid {
		t.Fatalf("invalid stored restore refusal = %q", tuningTestRefusal(t, err))
	}
}

func TestMailTuningResetWritesTheSeededFactoryDocument(t *testing.T) {
	store := &tuningFakeStore{found: true, current: TuningRevision{Revision: 9, Document: d.Tuning{Version: 1, OverflowAfterLoginSeconds: 1, OrdinarySeconds: 2}}}
	handler := TuningCommands{Store: store}.Handlers()[CommandTuningReset]
	scope := tuningTestScope()
	result, err := handler(context.Background(), scope, tuningTestCommand(CommandTuningReset, "global", tuningTestRevision(9), `{}`))
	if err != nil {
		t.Fatal(err)
	}
	applied := result.(TuningResult)
	if applied.Revision != 10 || applied.Document.OverflowAfterLoginSeconds != d.DefaultOverflowAfterLoginSeconds || applied.Document.OrdinarySeconds != d.DefaultOrdinarySeconds {
		t.Fatalf("reset result = %#v", result)
	}
}
