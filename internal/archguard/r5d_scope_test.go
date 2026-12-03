package archguard

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func readLockRecord(t *testing.T, system string) lockRecord {
	t.Helper()
	path := filepath.Join(repoRoot(t), "docs", "architecture", "system_map", "systems", system+".json")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var record lockRecord
	if err = json.Unmarshal(raw, &record); err != nil {
		t.Fatal(err)
	}
	return record
}

// traceMID runs the system map's own registered-MID trace for one MID.
func traceMID(t *testing.T, mid int) string {
	t.Helper()
	command := exec.Command("go", "run", "./tools/system_map_mids", "--trace", strconv.Itoa(mid))
	command.Dir = repoRoot(t)
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("trace MID %d: %v\n%s", mid, err, output)
	}
	return string(output)
}

// midClass is the generated per-MID source evidence used to scope the guards.
type midClass struct {
	MID         int      `json:"mid"`
	System      string   `json:"system"`
	StateWrites []string `json:"state_writes"`
}

func readMIDClasses(t *testing.T) map[int]midClass {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(repoRoot(t), "docs", "architecture", "system_map", "MID_CLASSES.json"))
	if err != nil {
		t.Fatal(err)
	}
	var document struct {
		MIDs []midClass `json:"mids"`
	}
	if err = json.Unmarshal(raw, &document); err != nil {
		t.Fatal(err)
	}
	classes := map[int]midClass{}
	for _, class := range document.MIDs {
		classes[class.MID] = class
	}
	return classes
}

func writesRoom(t *testing.T, classes map[int]midClass, mid int) bool {
	t.Helper()
	class, found := classes[mid]
	if !found {
		t.Fatalf("MID_CLASSES.json has no row for MID %d", mid)
	}
	for _, write := range class.StateWrites {
		if strings.HasPrefix(write, "internal/adapters/postgres/sharedroomstore/store.go:") {
			return true
		}
	}
	return false
}

func TestR5DSingleResultLockScopeRejectsNewEdge(t *testing.T) {
	adventure := readLockRecord(t, "adventure")
	illusion := readLockRecord(t, "illusion")
	illusionSingle := []string{"account_sessions", "accounts", "gameplay_contexts", "illusion_occurrence_results", "illusion_occurrences", "illusion_players", "players"}
	if err := singleResultViolation("lock players FOR UPDATE", adventure.Locks.RowLockMethods, nil); err == nil {
		t.Fatal("an adventure single result player lock was accepted")
	}
	if err := singleResultViolation("lock shared_rooms FOR UPDATE", adventure.Locks.RowLockMethods, nil); err == nil {
		t.Fatal("an adventure single result room lock was accepted")
	}
	if err := singleResultViolation("lock shared_rooms FOR UPDATE", illusion.Locks.RowLockMethods, illusionSingle); err == nil {
		t.Fatal("an illusion single result room lock was accepted")
	}
	if err := singleResultViolation("lock players FOR UPDATE", illusion.Locks.RowLockMethods, illusionSingle); err != nil {
		t.Fatalf("the registered illusion player edge was rejected: %v", err)
	}
	if err := cooperativeViolation("lock players FOR UPDATE\nlock shared_rooms FOR UPDATE", adventure.Locks.RowLockMethods, []string{"players", "shared_rooms"}); err != nil {
		t.Fatalf("the registered cooperative edges were rejected: %v", err)
	}
	if err := cooperativeViolation("lock shared_rooms FOR UPDATE", adventure.Locks.RowLockMethods, []string{"players"}); err == nil {
		t.Fatal("a cooperative path missing the player edge was accepted")
	}
	ranked := lockRecord{}
	ranked.Locks.Ranks = []string{"AttemptLockRank"}
	if err := aggregateViolation(ranked, "", ""); err == nil {
		t.Fatal("a new lock rank was accepted")
	}
}
