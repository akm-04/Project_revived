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
	if len(entries) != 35 {
		t.Fatalf("display unsafe entries = %d, want 35", len(entries))
	}
	for _, entry := range entries {
		if entry.ActivityID == 1136 {
			t.Fatal("1136 ships details.award_infos and must not be refused")
		}
	}
	wanted := map[int64]bool{1081: false, 1109: false, 1083: true}
	for _, entry := range entries {
		if _, found := wanted[entry.ActivityID]; found {
			if entry.ActivityID == 1083 {
				t.Fatal("1083 only reads details when tapped and must not be refused")
			}
			wanted[entry.ActivityID] = true
		}
	}
	if !wanted[1081] || !wanted[1109] {
		t.Fatal("1081 and 1109 must be refused for DISPLAY")
	}
}

// TestDisplayUnsafeActivityMap pins the injected form: the same ids, each with
// the refusal explanation composition passes to the events owner.
func TestDisplayUnsafeActivityMap(t *testing.T) {
	catalogue, err := DisplayUnsafeActivityMap()
	if err != nil {
		t.Fatal(err)
	}
	if len(catalogue) != 35 {
		t.Fatalf("display unsafe map entries = %d, want 35", len(catalogue))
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
