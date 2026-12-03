package archguard

import (
	"slices"
	"testing"
)

// R5D keeps illusion on the shared attempt record. The result path's lock
// edges are read from its own trace; the aggregate map's added shared_rooms
// edge is the registered cooperative/admission path and is checked separately.
// The trace is a static lower bound: a foreign owner's unregistered edge is
// outside this guard.
func TestR5DIllusionSystemMapLocksUnchanged(t *testing.T) {
	record := readLockRecord(t, "illusion")
	owners := readTableOwners(t)
	single := traceMID(t, 1347)
	cooperative := traceMID(t, 1358)
	if err := aggregateViolation(record, owners, "illusion", illusionBoundary, single, cooperative); err != nil {
		t.Fatal(err)
	}
	singleEdges := []string{"account_sessions", "accounts", "gameplay_contexts", "illusion_occurrence_results", "illusion_occurrences", "illusion_players", "players"}
	if err := singleResultViolation(single, owners, "illusion", illusionBoundary, singleEdges); err != nil {
		t.Fatal(err)
	}
	if err := cooperativeViolation(cooperative, illusionBoundary); err != nil {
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
}
