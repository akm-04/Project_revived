package eventscontent

import "testing"

// TestShippedActivityIDs pins the client table's every id: the events
// directory registers a provider for each unowned id (LQ-20).
func TestShippedActivityIDs(t *testing.T) {
	ids, err := ActivityIDs()
	if err != nil {
		t.Fatal(err)
	}
	if len(ids) != 234 || ids[0] != 1001 || ids[len(ids)-1] != 1235 {
		t.Fatalf("activity ids = %d entries, first %d last %d", len(ids), ids[0], ids[len(ids)-1])
	}
	wanted := map[int64]bool{1008: false, 1032: false, 1071: false}
	for index, activityID := range ids {
		if index > 0 && activityID <= ids[index-1] {
			t.Fatalf("activity ids not strictly ascending at %d", activityID)
		}
		if _, found := wanted[activityID]; found {
			wanted[activityID] = true
		}
	}
	for activityID, found := range wanted {
		if !found {
			t.Fatalf("activity id %d is missing", activityID)
		}
	}
}
