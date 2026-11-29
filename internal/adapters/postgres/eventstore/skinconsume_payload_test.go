package eventstore_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	d "gxb.local/backend/v2/internal/domain/events/skinconsume"
	"gxb.local/backend/v2/internal/foundation/payload"
)

func TestPayloadGoldenSkinconsumeState(t *testing.T) {
	const table = "player_event_skinconsume_state"
	directory := filepath.Join("testdata", "payloads", table+".payload")
	raw, err := os.ReadFile(filepath.Join(directory, "v1.json"))
	if err != nil {
		t.Fatal(err)
	}
	var value d.State
	if err := payload.Decode(table, 1, raw, &value); err != nil {
		t.Fatalf("%s v1: %v", table, err)
	}
	got, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile(filepath.Join(directory, "v1.expected.json"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(string(got)) != strings.TrimSpace(string(want)) {
		t.Fatalf("%s v1 decoded value:\n%s\nwant:\n%s", table, got, want)
	}
}
