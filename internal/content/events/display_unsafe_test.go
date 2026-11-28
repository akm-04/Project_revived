package eventscontent

import (
	"strings"
	"testing"
)

// TestDisplayUnsafeActivityIDs pins the lobby-reading ids: a DISPLAY definition
// is refused for each of them. 1109 is the observed crash; 1083 only reads
// details when tapped, so it must stay deployable.
func TestDisplayUnsafeActivityIDs(t *testing.T) {
	entries, err := loadDisplayUnsafeActivities()
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 31 {
		t.Fatalf("display unsafe entries = %d, want 31", len(entries))
	}
	wanted := map[int64]bool{1109: false, 1083: true}
	for _, entry := range entries {
		if _, found := wanted[entry.ActivityID]; found {
			if entry.ActivityID == 1083 {
				t.Fatal("1083 only reads details when tapped and must not be refused")
			}
			wanted[entry.ActivityID] = true
		}
	}
	if !wanted[1109] {
		t.Fatal("1109 must be refused for DISPLAY")
	}
	entry, err := DisplayUnsafeActivityFor(1109)
	if err != nil || entry == nil || entry.Reads != "details.base_info.is_passed" || entry.Lua != "app/model/Activities.lua:1340" {
		t.Fatalf("1109 entry = %+v err %v", entry, err)
	}
	if entry, err := DisplayUnsafeActivityFor(1083); err != nil || entry != nil {
		t.Fatalf("1083 = %+v err %v, want no entry", entry, err)
	}
}

// TestDisplayUnsafeActivityMap pins the injected form: the same ids, each with
// the refusal explanation composition passes to the events owner.
func TestDisplayUnsafeActivityMap(t *testing.T) {
	catalogue, err := DisplayUnsafeActivityMap()
	if err != nil {
		t.Fatal(err)
	}
	if len(catalogue) != 31 {
		t.Fatalf("display unsafe map entries = %d, want 31", len(catalogue))
	}
	explanation, found := catalogue[1109]
	if !found {
		t.Fatal("1109 must be in the display unsafe map")
	}
	if !strings.Contains(explanation, "details.base_info.is_passed") || !strings.Contains(explanation, "app/model/Activities.lua:1340") || !strings.Contains(explanation, DisplayUnsafeActivityIDsFile) {
		t.Fatalf("1109 explanation = %q", explanation)
	}
	if _, found := catalogue[1083]; found {
		t.Fatal("1083 must not be in the display unsafe map")
	}
}
