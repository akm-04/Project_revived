package archguard

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// lockRecord is the generated system-map lock view of one system.
type lockRecord struct {
	Locks struct {
		Ranks          []string            `json:"ranks"`
		RowLocks       []string            `json:"row_locks"`
		RowLockMethods map[string][]string `json:"row_lock_methods"`
	} `json:"locks"`
	Tables struct {
		Read    []string `json:"read"`
		Written []string `json:"written"`
	} `json:"tables"`
}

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

var traceLock = regexp.MustCompile(`([a-z_][a-z0-9_]*) FOR (?:NO KEY )?(?:UPDATE|SHARE)`)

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

// lockedTables lists the tables a trace takes a row lock on.
func lockedTables(trace string) []string {
	seen := map[string]bool{}
	for _, match := range traceLock.FindAllStringSubmatch(trace, -1) {
		seen[match[1]] = true
	}
	tables := make([]string, 0, len(seen))
	for table := range seen {
		tables = append(tables, table)
	}
	sort.Strings(tables)
	return tables
}

// registeredTables keeps only the tables the generated map attributes to this
// system, so a route's combat and grant locks are not mistaken for its own edges.
func registeredTables(tables []string, methods map[string][]string) []string {
	kept := []string{}
	for _, table := range tables {
		if _, registered := methods[table]; registered {
			kept = append(kept, table)
		}
	}
	return kept
}

func singleResultViolation(trace string, methods map[string][]string, allowed []string) error {
	for _, table := range registeredTables(lockedTables(trace), methods) {
		if !slices.Contains(allowed, table) {
			return fmt.Errorf("SINGLE result path takes the unregistered %s lock edge", table)
		}
	}
	return nil
}

func cooperativeViolation(trace string, methods map[string][]string, required []string) error {
	observed := registeredTables(lockedTables(trace), methods)
	for _, table := range required {
		if !slices.Contains(observed, table) {
			return fmt.Errorf("cooperative path no longer takes the registered %s edge", table)
		}
	}
	return nil
}

func aggregateViolation(record lockRecord, single, cooperative string) error {
	if len(record.Locks.Ranks) != 0 {
		return fmt.Errorf("a new lock rank appeared: %v", record.Locks.Ranks)
	}
	union := lockedTables(single + "\n" + cooperative)
	union = registeredTables(union, record.Locks.RowLockMethods)
	if !slices.Equal(union, record.Locks.RowLocks) {
		return fmt.Errorf("system map edges %v are not the single plus cooperative edges %v", record.Locks.RowLocks, union)
	}
	return nil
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
