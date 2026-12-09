package campaigndrop

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestFactoryDocumentHasNoRowsAndValidates(t *testing.T) {
	factory := FactoryDocument()
	if factory.Version != 1 || factory.Rows == nil || len(factory.Rows) != 0 {
		t.Fatalf("factory = %+v", factory)
	}
	if err := factory.Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestDocumentValidationRefusesBadScopeKindMultiplierAndRowCap(t *testing.T) {
	tests := []struct {
		name     string
		document Document
	}{
		{name: "version", document: Document{Version: 2, Rows: []Row{}}},
		{name: "scope", document: Document{Version: 1, Rows: []Row{{Scope: "hard", Multiplier: 3}}}},
		{name: "multiplier zero", document: Document{Version: 1, Rows: []Row{{Scope: "normal", Multiplier: 0}}}},
		{name: "multiplier over bound", document: Document{Version: 1, Rows: []Row{{Scope: "normal", Multiplier: 101}}}},
		{name: "kind zero", document: Document{Version: 1, Rows: []Row{{Scope: "normal", ItemKinds: []int64{0}, Multiplier: 3}}}},
		{name: "kind negative", document: Document{Version: 1, Rows: []Row{{Scope: "normal", ItemKinds: []int64{-1}, Multiplier: 3}}}},
		{name: "kind repeated", document: Document{Version: 1, Rows: []Row{{Scope: "normal", ItemKinds: []int64{2, 2}, Multiplier: 3}}}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if err := test.document.Validate(); err == nil {
				t.Fatalf("%+v validated", test.document)
			}
		})
	}
	rows := make([]Row, MaxRows+1)
	for index := range rows {
		rows[index] = Row{Scope: "normal", Multiplier: 2}
	}
	if err := (Document{Version: 1, Rows: rows}).Validate(); err == nil {
		t.Fatal("a document over the row cap validated")
	}
}

func TestDocumentValidationAcceptsEmptyKindsAndBothScopes(t *testing.T) {
	document := Document{Version: 1, Rows: []Row{
		{Scope: "elite", ItemKinds: []int64{2, 1}, Multiplier: 2},
		{Scope: "normal", ItemKinds: []int64{}, Multiplier: 100},
	}}
	if err := document.Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestDecodeTuningDocumentNormalisesKindsAndRows(t *testing.T) {
	raw := json.RawMessage(`{"version":1,"rows":[{"scope":"normal","item_kinds":[5,3],"multiplier":3},{"scope":"elite","item_kinds":[],"multiplier":2}]}`)
	document, err := decodeTuningDocument(raw)
	if err != nil {
		t.Fatal(err)
	}
	if len(document.Rows) != 2 || document.Rows[0].Scope != "elite" || document.Rows[1].Scope != "normal" {
		t.Fatalf("rows = %+v", document.Rows)
	}
	if len(document.Rows[1].ItemKinds) != 2 || document.Rows[1].ItemKinds[0] != 3 || document.Rows[1].ItemKinds[1] != 5 {
		t.Fatalf("kinds = %v", document.Rows[1].ItemKinds)
	}
}

func TestDecodeTuningDocumentRefusesUnknownFieldsTrailingDataAndBadRows(t *testing.T) {
	for name, raw := range map[string]string{
		"unknown field":  `{"version":1,"rows":[],"surprise":1}`,
		"trailing data":  `{"version":1,"rows":[]} {}`,
		"bad scope":      `{"version":1,"rows":[{"scope":"hard","item_kinds":[],"multiplier":2}]}`,
		"bad multiplier": `{"version":1,"rows":[{"scope":"normal","item_kinds":[],"multiplier":101}]}`,
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := decodeTuningDocument(json.RawMessage(raw)); err == nil {
				t.Fatalf("%s decoded", raw)
			}
		})
	}
}

func TestCommandPayloadDecodersAreStrict(t *testing.T) {
	if _, err := decodeTuningRestoreRevision(json.RawMessage(`{"revision":2,"extra":1}`)); err == nil {
		t.Fatal("restore accepted an unknown field")
	}
	if _, err := decodeTuningRestoreRevision(json.RawMessage(`{"revision":0}`)); err == nil || !strings.Contains(err.Error(), "positive") {
		t.Fatalf("restore revision zero: %v", err)
	}
	if err := decodeTuningEmptyPayload(json.RawMessage(`{"confirm":true}`)); err == nil {
		t.Fatal("reset accepted a payload")
	}
	if err := decodeTuningEmptyPayload(json.RawMessage(`{} {}`)); err == nil {
		t.Fatal("reset accepted trailing data")
	}
}
