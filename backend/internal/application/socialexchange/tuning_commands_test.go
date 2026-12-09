package socialexchange

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"gxb.local/backend/v2/internal/application/operator"
	domain "gxb.local/backend/v2/internal/domain/socialexchange"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

type tuningFakeContent struct {
	catalog domain.Catalog
	err     error
}

func (fake tuningFakeContent) ActiveRevision(context.Context, tx.Queryer) (string, error) {
	return "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef", fake.err
}

func (fake tuningFakeContent) SocialExchangeCatalogTx(context.Context, tx.Queryer, string) (domain.Catalog, error) {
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

func tuningTestCatalog() domain.Catalog {
	return domain.Catalog{
		ExchangeLimit: 10,
		Products:      []domain.Product{{ID: 1, GiftID: 9001, SellPrice: 100}},
		Gifts:         []domain.ExchangeGift{{ID: 9001, DropboxID: 510001}},
		Dropboxes:     []domain.Dropbox{{ID: 510001, Rolls: []domain.Drop{{ID: 1, ItemID: 50000001, ItemNum: 1, Rate: 10000}}}},
	}
}

func tuningTestScope() tx.Scope {
	return tx.Scope{Tx: tuningFakeTx{}, Operation: operation.Context{StartedAt: time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)}}
}

func tuningTestCommand(name, scope string, revision *int64, payload string) operator.Command {
	return operator.Command{
		ModuleCommand: name,
		Envelope: operator.Envelope{
			Principal: "root", Role: operator.RoleRoot, Scope: scope,
			Reason: "unit test", SemanticKey: "social-exchange-tuning-key", ExpectedRevision: revision,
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

func TestSocialExchangeTuningSetRefusesIgnoredDocumentAndKeepsLastGood(t *testing.T) {
	store := &tuningFakeStore{found: true, current: TuningRevision{Revision: 4, Document: FactoryTuning()}}
	handler := TuningCommands{Store: store, Content: tuningFakeContent{catalog: tuningTestCatalog()}}.Handlers()[CommandTuningSet]
	scope := tuningTestScope()
	for name, payload := range map[string]string{
		"unknown field":   `{"version":1,"revision":"r1","products":[],"extra":true}`,
		"wrong version":   `{"version":2,"revision":"r1","products":[{"id":1}]}`,
		"empty revision":  `{"version":1,"revision":" ","products":[{"id":1}]}`,
		"no products":     `{"version":1,"revision":"r1","products":[]}`,
		"unknown product": `{"version":1,"revision":"r1","products":[{"id":999}]}`,
		"negative price":  `{"version":1,"revision":"r1","products":[{"id":1,"price":-1}]}`,
		"zero limit":      `{"version":1,"revision":"r1","products":[{"id":1,"limit":0}]}`,
		"limit too large": `{"version":1,"revision":"r1","products":[{"id":1,"limit":11}]}`,
		"unknown item":    `{"version":1,"revision":"r1","products":[{"id":1,"items":[{"item_id":1,"item_num":1}]}]}`,
		"zero item num":   `{"version":1,"revision":"r1","products":[{"id":1,"items":[{"item_id":50000001,"item_num":0}]}]}`,
		"not an object":   `[]`,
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

func TestSocialExchangeTuningSetRequiresGlobalScopeAndExpectedRevision(t *testing.T) {
	store := &tuningFakeStore{found: true, current: TuningRevision{Revision: 4, Document: FactoryTuning()}}
	handler := TuningCommands{Store: store, Content: tuningFakeContent{catalog: tuningTestCatalog()}}.Handlers()[CommandTuningSet]
	scope := tuningTestScope()
	payload := `{"version":1,"revision":"r1","products":[{"id":1,"price":120}]}`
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
	if !ok || applied.Revision != 5 || applied.Document.Revision != "r1" || len(applied.Document.Products) != 1 || *applied.Document.Products[0].Price != 120 {
		t.Fatalf("set result = %#v", result)
	}
}

func TestSocialExchangeTuningRestoreWritesTheOldDocumentAsNextRevision(t *testing.T) {
	price := int64(7)
	old := TuningDocument{Version: 1, Revision: "r0", Products: []productOverride{{ID: 1, Price: &price}}}
	store := &tuningFakeStore{
		found:     true,
		current:   TuningRevision{Revision: 6, Document: FactoryTuning()},
		revisions: map[int64]TuningRevision{3: {Revision: 3, Document: old}, 4: {Revision: 4, Document: TuningDocument{Version: 1, Revision: "bad", Products: []productOverride{{ID: 999}}}}},
	}
	handler := TuningCommands{Store: store, Content: tuningFakeContent{catalog: tuningTestCatalog()}}.Handlers()[CommandTuningRestore]
	scope := tuningTestScope()
	result, err := handler(context.Background(), scope, tuningTestCommand(CommandTuningRestore, "global", tuningTestRevision(6), `{"revision":3}`))
	if err != nil {
		t.Fatal(err)
	}
	applied := result.(TuningResult)
	if applied.Revision != 7 || applied.RestoredFrom != 3 || applied.Document.Revision != "r0" {
		t.Fatalf("restore result = %#v", result)
	}
	if _, err = handler(context.Background(), scope, tuningTestCommand(CommandTuningRestore, "global", tuningTestRevision(6), `{"revision":999}`)); tuningTestRefusal(t, err) != CodeTuningRevisionUnknown {
		t.Fatalf("unknown restore refusal = %q", tuningTestRefusal(t, err))
	}
	if _, err = handler(context.Background(), scope, tuningTestCommand(CommandTuningRestore, "global", tuningTestRevision(6), `{"revision":4}`)); tuningTestRefusal(t, err) != CodeTuningPayloadInvalid {
		t.Fatalf("catalog-invalid restore refusal = %q", tuningTestRefusal(t, err))
	}
}

func TestSocialExchangeTuningResetWritesFactoryDocument(t *testing.T) {
	price := int64(9)
	store := &tuningFakeStore{found: true, current: TuningRevision{Revision: 9, Document: TuningDocument{Version: 1, Revision: "r9", Products: []productOverride{{ID: 1, Price: &price}}}}}
	handler := TuningCommands{Store: store}.Handlers()[CommandTuningReset]
	scope := tuningTestScope()
	result, err := handler(context.Background(), scope, tuningTestCommand(CommandTuningReset, "global", tuningTestRevision(9), `{}`))
	if err != nil {
		t.Fatal(err)
	}
	applied := result.(TuningResult)
	if applied.Revision != 10 || len(applied.Document.Products) != 0 || applied.Document.Revision != FactoryRevision {
		t.Fatalf("reset result = %#v", result)
	}
	if _, err = handler(context.Background(), scope, tuningTestCommand(CommandTuningReset, "global", tuningTestRevision(9), `{"revision":3}`)); tuningTestRefusal(t, err) != CodeTuningPayloadInvalid {
		t.Fatalf("reset payload refusal = %q", tuningTestRefusal(t, err))
	}
}
