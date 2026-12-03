package archguard

import (
	"slices"
	"testing"
)

// R5D keeps the adventure single result on the shared attempt record. The
// aggregate map also carries the newer START/cooperative room edges, so the
// result guard is scoped by the generated per-MID trace and the map's
// registered shared-room edge is checked separately. The trace is a static
// lower bound: a foreign owner's unregistered edge is outside this guard.
func TestR5DAdventureSystemMapLocksUnchanged(t *testing.T) {
	record := readLockRecord(t, "adventure")
	owners := readTableOwners(t)
	single := traceMID(t, 2422)
	cooperative := traceMID(t, 2423)
	if err := aggregateViolation(record, owners, "adventure", adventureBoundary, single, cooperative); err != nil {
		t.Fatal(err)
	}
	if err := singleResultViolation(single, owners, "adventure", adventureBoundary, nil); err != nil {
		t.Fatal(err)
	}
	if err := cooperativeViolation(cooperative, adventureBoundary); err != nil {
		t.Fatal(err)
	}
	for table, method := range map[string]string{"players": "i4store.LockPlayerRootsTx", "shared_rooms": "sharedroomstore.LockRoomTx"} {
		if !slices.Contains(record.Locks.RowLockMethods[table], method) {
			t.Fatalf("adventure %s edge is %v, want %s", table, record.Locks.RowLockMethods[table], method)
		}
	}
	for _, tables := range [][]string{record.Tables.Read, record.Tables.Written} {
		if slices.Contains(tables, "adventure_single_attempts") || !slices.Contains(tables, "adventure_attempt_settlements") {
			t.Fatalf("adventure is not on the shared attempt record: %v", tables)
		}
	}
}
