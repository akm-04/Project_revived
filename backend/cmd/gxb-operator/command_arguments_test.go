package main

import (
	"encoding/json"
	"testing"
)

func TestParseCommandArgumentsSendsRevisionOnlyWhenGiven(t *testing.T) {
	_, without, err := parseCommandArguments([]string{"events.cancel", "--reason", "r", "--key", "k", `{"occurrence_id":7}`})
	if err != nil {
		t.Fatal(err)
	}
	if _, present := without["expected_revision"]; present {
		t.Fatalf("expected_revision sent without --revision: %v", without)
	}
	name, with, err := parseCommandArguments([]string{"events.end_now", "--reason", "r", "--key", "k", "--revision", "0", `{"group_id":3}`})
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(with)
	if err != nil {
		t.Fatal(err)
	}
	if name != "events.end_now" || string(encoded) != `{"expected_revision":0,"payload":{"group_id":3},"reason":"r","semantic_key":"k"}` {
		t.Fatalf("name %q body %s", name, encoded)
	}
}
