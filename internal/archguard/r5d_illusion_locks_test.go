package archguard

import (
	"slices"
	"testing"
)

// R5D keeps illusion on the shared attempt record. The result path's lock
// edges are read from its own trace; the aggregate map's added shared_rooms
// edge is the registered cooperative/admission path and is checked separately.
func TestR5DIllusionSystemMapLocksUnchanged(t *testing.T) {
	record := readLockRecord(t, "illusion")
	single := traceMID(t, 1347)
	cooperative := traceMID(t, 1358)
	if err := aggregateViolation(record, single, cooperative); err != nil {
		t.Fatal(err)
	}
	singleEdges := []string{"account_sessions", "accounts", "gameplay_contexts", "illusion_occurrence_results", "illusion_occurrences", "illusion_players", "players"}
	if err := singleResultViolation(single, record.Locks.RowLockMethods, singleEdges); err != nil {
		t.Fatal(err)
	}
	if err := cooperativeViolation(cooperative, record.Locks.RowLockMethods, []string{"players", "shared_rooms"}); err != nil {
		t.Fatal(err)
	}
	for table, method := range map[string]string{
		"account_sessions":            "i5store.FenceActorTx",
		"accounts":                    "i5store.FenceActorTx",
		"gameplay_contexts":           "i5store.FenceActorTx",
		"illusion_occurrence_results": "illusionstore.LockResultTx",
		"illusion_occurrences":        "illusionstore.LockOccurrenceTx",
		"illusion_players":            "illusionstore.LockPlayerTx",
		"players":                     "i4store.LockPlayerRootsTx",
		"shared_rooms":                "sharedroomstore.LockRoomTx",
	} {
		if !slices.Contains(record.Locks.RowLockMethods[table], method) {
			t.Fatalf("illusion %s edge is %v, want %s", table, record.Locks.RowLockMethods[table], method)
		}
	}
	for _, tables := range [][]string{record.Tables.Read, record.Tables.Written} {
		if slices.Contains(tables, "illusion_attempts") || !slices.Contains(tables, "illusion_attempt_settlements") {
			t.Fatalf("illusion is not on the shared attempt record: %v", tables)
		}
	}
	classes := readMIDClasses(t)
	for _, mid := range []int{1346, 1347} {
		if writesRoom(t, classes, mid) {
			t.Fatalf("single MID %d writes a cooperative room row", mid)
		}
	}
	for _, mid := range []int{1349, 1358} {
		if !writesRoom(t, classes, mid) {
			t.Fatalf("registered cooperative MID %d no longer writes the shared room", mid)
		}
	}
}
