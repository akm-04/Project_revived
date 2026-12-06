package main

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestParseBackupSnapshotArgumentsTakesOnlyOperatorKinds(t *testing.T) {
	request, err := parseBackupSnapshotArguments([]string{"--reason", "before the update"})
	if err != nil {
		t.Fatal(err)
	}
	if request["kind"] != "manual" || request["reason"] != "before the update" {
		t.Fatalf("request = %v", request)
	}
	request, err = parseBackupSnapshotArguments([]string{"--kind", "pre-update", "--reason", "deploy"})
	if err != nil {
		t.Fatal(err)
	}
	if request["kind"] != "pre-update" {
		t.Fatalf("request = %v", request)
	}
	for _, kind := range []string{"safety", "pre-delete", "scheduled"} {
		if _, err := parseBackupSnapshotArguments([]string{"--kind", kind, "--reason", "r"}); err == nil || !strings.Contains(err.Error(), "manual or pre-update") {
			t.Fatalf("%s kind: %v", kind, err)
		}
	}
	if _, err := parseBackupSnapshotArguments([]string{}); err == nil || !strings.Contains(err.Error(), "--reason is required") {
		t.Fatalf("missing reason: %v", err)
	}
}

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
