package archguard

import (
	"slices"
	"testing"
)

// R5D keeps the adventure single result on the shared attempt record. The
// aggregate map also carries the newer START/cooperative room edges, so the
// result guard is scoped by the generated per-MID trace and the map's
// registered shared-room edge is checked separately.
func TestR5DAdventureSystemMapLocksUnchanged(t *testing.T) {
	record := readLockRecord(t, "adventure")
	single := traceMID(t, 2422)
	cooperative := traceMID(t, 2423)
	if err := aggregateViolation(record, single, cooperative); err != nil {
		t.Fatal(err)
	}
	if err := singleResultViolation(single, record.Locks.RowLockMethods, nil); err != nil {
		t.Fatal(err)
	}
	if err := cooperativeViolation(cooperative, record.Locks.RowLockMethods, []string{"players", "shared_rooms"}); err != nil {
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
	classes := readMIDClasses(t)
	if writesRoom(t, classes, 2422) {
		t.Fatal("the single result writes a cooperative room row")
	}
	for _, mid := range []int{2423, 2428, 2431} {
		if !writesRoom(t, classes, mid) {
			t.Fatalf("registered cooperative MID %d no longer writes the shared room", mid)
		}
	}
}
