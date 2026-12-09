package shop

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"gxb.local/backend/v2/internal/application/operator"
	d "gxb.local/backend/v2/internal/domain/shop"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// fakeTuningContent is the writer's catalog reader without a database. Shop 8
// is the stone-priced space trip table; shop 1 is priced in scalar currency.
type fakeTuningContent struct {
	catalog d.Catalog
	known   map[int64]int64
	err     error
}

func (f fakeTuningContent) ActiveRevision(context.Context, tx.Queryer) (string, error) {
	return strings.Repeat("a", 64), f.err
}

func (f fakeTuningContent) ShopCatalogTx(context.Context, tx.Queryer, string) (d.Catalog, error) {
	return f.catalog, f.err
}

func (f fakeTuningContent) ItemKindsTx(context.Context, tx.Queryer, string, []int64) (map[int64]int64, error) {
	return f.known, f.err
}

func tuningTestContent() fakeTuningContent {
	return fakeTuningContent{
		catalog: d.Catalog{
			Shops: map[int64]d.Shop{
				1: {Type: 1, SlotNum: 2, Table: "shop_item"},
				8: {Type: 8, SlotNum: 1, Table: "space_trip_item"},
			},
			StockTables: map[string][]d.SourceRow{
				"shop_item": {{ID: 1, Slots: []d.SourceSlot{
					{Groups: []d.Group{{DropboxID: 100, Weight: 1}}},
					{Groups: []d.Group{{DropboxID: 101, Weight: 1}}},
				}}},
				"space_trip_item": {{ID: 1, Slots: []d.SourceSlot{{Groups: []d.Group{{DropboxID: 102, Weight: 1}}}}}},
			},
			Groups: map[int64][]d.Roll{
				100: {{ItemID: 50000001, ItemNum: 1, SellType: 1, SellPrice: 100, Rate: 1}},
				101: {{ItemID: 50000002, ItemNum: 1, SellType: 2, SellPrice: 50, Rate: 1}},
				102: {{ItemID: 40001096, ItemNum: 1, SellType: 7, SellPrice: 10, StoneID: 40001096, Rate: 1}},
			},
		},
		known: map[int64]int64{40001096: 3},
	}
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
			Reason: "unit test", SemanticKey: "shop-tuning-key", ExpectedRevision: revision,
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

func TestShopTuningSetRefusesInvalidDocumentAndKeepsLastGood(t *testing.T) {
	store := &fakeTuningStore{found: true, current: TuningRevision{Revision: 4, Document: FactoryTuning()}}
	handler := TuningCommands{Store: store, Content: tuningTestContent()}.Handlers()[CommandTuningSet]
	scope := tuningScope()

	cases := map[string]string{
		"unknown field":       `{"revision":1,"rows":[],"extra":true}`,
		"unknown row field":   `{"revision":1,"rows":[{"shop_type":1,"index":1,"bonus":2}]}`,
		"zero shop type":      `{"revision":1,"rows":[{"shop_type":0,"index":1}]}`,
		"zero index":          `{"revision":1,"rows":[{"shop_type":1,"index":0}]}`,
		"duplicate row":       `{"revision":1,"rows":[{"shop_type":1,"index":2},{"shop_type":1,"index":2}]}`,
		"negative price":      `{"revision":1,"rows":[{"shop_type":1,"index":1,"sell_price":-1}]}`,
		"max buys above 1":    `{"revision":1,"rows":[{"shop_type":1,"index":1,"max_buys":2}]}`,
		"zero stone":          `{"revision":1,"rows":[{"shop_type":8,"index":1,"stone_id":0}]}`,
		"negative revision":   `{"revision":-1,"rows":[]}`,
		"not an object":       `[]`,
		"unknown shop row":    `{"revision":1,"rows":[{"shop_type":9,"index":1}]}`,
		"index above slot":    `{"revision":1,"rows":[{"shop_type":1,"index":3}]}`,
		"stone on scalar row": `{"revision":1,"rows":[{"shop_type":1,"index":2,"stone_id":40001096}]}`,
		"unknown stone item":  `{"revision":1,"rows":[{"shop_type":8,"index":1,"stone_id":50001427}]}`,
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

func TestShopTuningSetRequiresGlobalScopeAndExpectedRevision(t *testing.T) {
	store := &fakeTuningStore{found: true, current: TuningRevision{Revision: 4, Document: FactoryTuning()}}
	handler := TuningCommands{Store: store, Content: tuningTestContent()}.Handlers()[CommandTuningSet]
	scope := tuningScope()
	payload := `{"revision":1,"rows":[{"shop_type":1,"index":2,"sell_price":7}]}`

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
	if applied.Document.Revision != 5 || len(applied.Document.Rows) != 1 || applied.Document.Rows[0].ShopType != 1 {
		t.Fatalf("set document = %+v", applied.Document)
	}
	if len(store.inserted) != 1 || store.inserted[0].Revision != 5 || store.inserted[0].Document.Revision != 5 {
		t.Fatalf("inserted = %+v", store.inserted)
	}
}

func TestShopTuningSetRefusesDuplicateOrInvalidRefreshes(t *testing.T) {
	store := &fakeTuningStore{found: true, current: TuningRevision{Revision: 4, Document: FactoryTuning()}}
	handler := TuningCommands{Store: store, Content: tuningTestContent()}.Handlers()[CommandTuningSet]
	scope := tuningScope()

	cases := map[string]string{
		"duplicate type": `{"revision":1,"refreshes":[{"shop_type":1,"at":"2026-12-06T12:00:00Z"},{"shop_type":1,"at":"2026-12-06T13:00:00Z"}]}`,
		"zero shop type": `{"revision":1,"refreshes":[{"shop_type":0,"at":"2026-12-06T12:00:00Z"}]}`,
		"missing at":     `{"revision":1,"refreshes":[{"shop_type":1}]}`,
		"bad at":         `{"revision":1,"refreshes":[{"shop_type":1,"at":"tomorrow"}]}`,
		"unknown shop":   `{"revision":1,"refreshes":[{"shop_type":9,"at":"2026-12-06T12:00:00Z"}]}`,
	}
	for name, payload := range cases {
		_, err := handler(context.Background(), scope, tuningCommand(CommandTuningSet, "global", tuningRevision(4), payload))
		if code := tuningRefusalCode(t, err); code != CodeTuningPayloadInvalid {
			t.Fatalf("%s: refusal code = %q, want %q", name, code, CodeTuningPayloadInvalid)
		}
	}
	if len(store.inserted) != 0 {
		t.Fatalf("an invalid refresh document wrote %d revisions", len(store.inserted))
	}
}

func TestShopTuningDocumentCarriesRowsAndRefreshes(t *testing.T) {
	store := &fakeTuningStore{found: true, current: TuningRevision{Revision: 4, Document: FactoryTuning()}}
	handler := TuningCommands{Store: store, Content: tuningTestContent()}.Handlers()[CommandTuningSet]
	scope := tuningScope()
	payload := `{"revision":1,"rows":[{"shop_type":1,"index":2,"sell_price":7}],"refreshes":[{"shop_type":1,"at":"2026-12-06T12:00:00Z"}]}`
	result, err := handler(context.Background(), scope, tuningCommand(CommandTuningSet, "global", tuningRevision(4), payload))
	if err != nil {
		t.Fatal(err)
	}
	applied, ok := result.(TuningResult)
	if !ok || len(applied.Document.Rows) != 1 || len(applied.Document.Refreshes) != 1 {
		t.Fatalf("set result = %#v", result)
	}
	if applied.Document.Refreshes[0].ShopType != 1 || !applied.Document.Refreshes[0].At.Equal(time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)) {
		t.Fatalf("set refresh = %+v", applied.Document.Refreshes)
	}
}

func TestShopTuningRefreshSetsReplacesAndClearsOneEntry(t *testing.T) {
	price := int64(7)
	first := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	second := first.Add(time.Hour)
	store := &fakeTuningStore{found: true, current: TuningRevision{Revision: 4, Document: d.MarketTuning{
		Revision:  4,
		Rows:      []d.TuningRow{{ShopType: 1, Index: 2, SellPrice: &price}},
		Refreshes: []d.RefreshEntry{{ShopType: 1, At: first}, {ShopType: 8, At: first}},
	}}}
	handler := TuningCommands{Store: store, Content: tuningTestContent()}.Handlers()[CommandTuningRefresh]
	scope := tuningScope()

	result, err := handler(context.Background(), scope, tuningCommand(CommandTuningRefresh, "global", tuningRevision(4), `{"shop_type":1,"at":"2026-12-06T13:00:00Z"}`))
	if err != nil {
		t.Fatal(err)
	}
	applied, ok := result.(TuningResult)
	if !ok || applied.Revision != 5 || applied.Source != CommandTuningRefresh {
		t.Fatalf("refresh result = %#v", result)
	}
	if len(applied.Document.Rows) != 1 || applied.Document.Rows[0].ShopType != 1 || applied.Document.Rows[0].SellPrice == nil || *applied.Document.Rows[0].SellPrice != 7 {
		t.Fatalf("refresh changed the rows: %+v", applied.Document.Rows)
	}
	if len(applied.Document.Refreshes) != 2 || applied.Document.Refreshes[0].ShopType != 1 || !applied.Document.Refreshes[0].At.Equal(second) || applied.Document.Refreshes[1].ShopType != 8 {
		t.Fatalf("refresh entries = %+v", applied.Document.Refreshes)
	}

	store.current = TuningRevision{Revision: 5, Document: applied.Document}
	cleared, err := handler(context.Background(), scope, tuningCommand(CommandTuningRefresh, "global", tuningRevision(5), `{"shop_type":1,"clear":true}`))
	if err != nil {
		t.Fatal(err)
	}
	clearedResult := cleared.(TuningResult)
	if len(clearedResult.Document.Refreshes) != 1 || clearedResult.Document.Refreshes[0].ShopType != 8 {
		t.Fatalf("clear kept the wrong entries: %+v", clearedResult.Document.Refreshes)
	}
	if len(clearedResult.Document.Rows) != 1 {
		t.Fatalf("clear changed the rows: %+v", clearedResult.Document.Rows)
	}
}

func TestShopTuningRefreshDefaultsNowAndRefusesBadRequests(t *testing.T) {
	store := &fakeTuningStore{found: true, current: TuningRevision{Revision: 4, Document: FactoryTuning()}}
	handler := TuningCommands{Store: store, Content: tuningTestContent()}.Handlers()[CommandTuningRefresh]
	scope := tuningScope()

	result, err := handler(context.Background(), scope, tuningCommand(CommandTuningRefresh, "global", tuningRevision(4), `{"shop_type":1}`))
	if err != nil {
		t.Fatal(err)
	}
	applied := result.(TuningResult)
	if len(applied.Document.Refreshes) != 1 || !applied.Document.Refreshes[0].At.Equal(scope.Operation.StartedAt.UTC()) {
		t.Fatalf("default at = %+v", applied.Document.Refreshes)
	}

	for name, payload := range map[string]string{
		"unknown shop":  `{"shop_type":9}`,
		"zero shop":     `{"shop_type":0}`,
		"unknown field": `{"shop_type":1,"extra":true}`,
		"bad at":        `{"shop_type":1,"at":"later"}`,
	} {
		_, err := handler(context.Background(), scope, tuningCommand(CommandTuningRefresh, "global", tuningRevision(4), payload))
		if code := tuningRefusalCode(t, err); code != CodeTuningPayloadInvalid {
			t.Fatalf("%s: refusal code = %q, want %q", name, code, CodeTuningPayloadInvalid)
		}
	}
}

func TestShopTuningRestoreWritesTheOldDocumentAsNextRevision(t *testing.T) {
	price := int64(7)
	old := d.MarketTuning{Revision: 3, Rows: []d.TuningRow{{ShopType: 1, Index: 2, SellPrice: &price}}}
	store := &fakeTuningStore{
		found:     true,
		current:   TuningRevision{Revision: 6, Document: FactoryTuning()},
		revisions: map[int64]TuningRevision{3: {Revision: 3, Document: old}},
	}
	handler := TuningCommands{Store: store, Content: tuningTestContent()}.Handlers()[CommandTuningRestore]
	scope := tuningScope()

	result, err := handler(context.Background(), scope, tuningCommand(CommandTuningRestore, "global", tuningRevision(6), `{"revision":3}`))
	if err != nil {
		t.Fatal(err)
	}
	applied, ok := result.(TuningResult)
	if !ok || applied.Revision != 7 || applied.RestoredFrom != 3 || applied.Source != CommandTuningRestore {
		t.Fatalf("restore result = %#v", result)
	}
	if applied.Document.Revision != 7 || applied.Document.Rows[0].SellPrice == nil || *applied.Document.Rows[0].SellPrice != 7 {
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

	store.revisions[5] = TuningRevision{Revision: 5, Document: d.MarketTuning{Revision: 5, Rows: []d.TuningRow{{ShopType: 9, Index: 1}}}}
	_, err = handler(context.Background(), scope, tuningCommand(CommandTuningRestore, "global", tuningRevision(6), `{"revision":5}`))
	if code := tuningRefusalCode(t, err); code != CodeTuningPayloadInvalid {
		t.Fatalf("catalog-invalid restore refusal = %q, want %q", code, CodeTuningPayloadInvalid)
	}
	if len(store.inserted) != 1 {
		t.Fatalf("a catalog-invalid restore wrote %d revisions", len(store.inserted))
	}
}

func TestShopTuningResetWritesFactoryDocument(t *testing.T) {
	price := int64(9)
	store := &fakeTuningStore{found: true, current: TuningRevision{Revision: 9, Document: d.MarketTuning{Revision: 9, Rows: []d.TuningRow{{ShopType: 1, Index: 1, SellPrice: &price}}}}}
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
	if applied.Document.Revision != 10 || len(applied.Document.Rows) != 0 {
		t.Fatalf("reset document = %+v", applied.Document)
	}
	if len(store.inserted) != 1 || store.inserted[0].Command != CommandTuningReset {
		t.Fatalf("inserted = %+v", store.inserted)
	}

	_, err = handler(context.Background(), scope, tuningCommand(CommandTuningReset, "global", tuningRevision(9), `{"revision":3}`))
	if code := tuningRefusalCode(t, err); code != CodeTuningPayloadInvalid {
		t.Fatalf("reset payload refusal = %q, want %q", code, CodeTuningPayloadInvalid)
	}
}

func TestShopTuningModuleDeclaresBothWriterAndReaderFamilies(t *testing.T) {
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
