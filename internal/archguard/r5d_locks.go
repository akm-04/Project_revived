package archguard

import (
	"fmt"
	"regexp"
	"slices"
	"sort"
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

var traceLock = regexp.MustCompile(`([a-z_][a-z0-9_]*) FOR (?:NO KEY )?(?:UPDATE|SHARE)`)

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

// singleResultViolation rejects a SINGLE result path that takes an edge outside
// its registered set, so a new lock on that path cannot hide in the aggregate map.
func singleResultViolation(trace string, methods map[string][]string, allowed []string) error {
	for _, table := range registeredTables(lockedTables(trace), methods) {
		if !slices.Contains(allowed, table) {
			return fmt.Errorf("SINGLE result path takes the unregistered %s lock edge", table)
		}
	}
	return nil
}

// cooperativeViolation requires the registered cooperative room/player edges.
func cooperativeViolation(trace string, methods map[string][]string, required []string) error {
	observed := registeredTables(lockedTables(trace), methods)
	for _, table := range required {
		if !slices.Contains(observed, table) {
			return fmt.Errorf("cooperative path no longer takes the registered %s edge", table)
		}
	}
	return nil
}

// aggregateViolation checks that the map's lock edges are exactly the vertices
// observed on the scoped routes, with no new rank.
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
