package eventscontent

import "testing"

// TestShippedActivityPresentations pins the client activity names the Events
// page shows instead of a bare id (BR12): every activity id has one, and the
// shipped names are the client table's.
func TestShippedActivityPresentations(t *testing.T) {
	ids, err := ActivityIDs()
	if err != nil {
		t.Fatal(err)
	}
	names, err := loadActivityNames()
	if err != nil {
		t.Fatal(err)
	}
	if len(names) != len(ids) {
		t.Fatalf("activity names = %d, ids = %d", len(names), len(ids))
	}
	for _, activityID := range ids {
		if names[activityID] == "" {
			t.Fatalf("activity %d has no client name", activityID)
		}
	}
	if name, found := ActivityName(1001); !found || name != "首儲活動" {
		t.Fatalf("activity 1001 name = %q, found %t", name, found)
	}
	if _, found := ActivityName(999999); found {
		t.Fatal("an absent activity must not have a name")
	}
}
