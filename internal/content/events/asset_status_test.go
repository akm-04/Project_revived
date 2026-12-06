package eventscontent

import "testing"

// TestShippedAssetStatus pins the generated x43 catalogue the Events page
// reads, including the client name filled from the presentation catalogue.
func TestShippedAssetStatus(t *testing.T) {
	page, err := AssetStatusAll()
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Activities) != 234 {
		t.Fatalf("asset status activities = %d, want 234", len(page.Activities))
	}
	byID := make(map[int64]AssetStatusEntry, len(page.Activities))
	for index, entry := range page.Activities {
		if index > 0 && entry.ActivityID <= page.Activities[index-1].ActivityID {
			t.Fatalf("asset status not sorted at %d", entry.ActivityID)
		}
		byID[entry.ActivityID] = entry
	}
	entry, found := byID[1002]
	if !found {
		t.Fatal("activity 1002 is missing from the asset status")
	}
	if entry.Verdict != "GAPS" || entry.Referenced != 22 || entry.Available != 19 || entry.Missing != 1 || entry.NeedsPublish != 1 {
		t.Fatalf("activity 1002 = %+v", entry)
	}
	if entry.Name == "" {
		t.Fatal("activity 1002 has no client name")
	}
}

// TestAssetStatusAnswersUnknownForAnAbsentActivity proves the read never
// invents an asset verdict for an id the generated file does not carry.
func TestAssetStatusAnswersUnknownForAnAbsentActivity(t *testing.T) {
	entry, err := AssetStatus(999999)
	if err != nil {
		t.Fatal(err)
	}
	if entry.ActivityID != 999999 || entry.Verdict != "UNKNOWN" || entry.Referenced != 0 || entry.Available != 0 {
		t.Fatalf("absent activity = %+v", entry)
	}
	shipped, err := AssetStatus(1001)
	if err != nil {
		t.Fatal(err)
	}
	if shipped.Verdict != "NO_LUA" || shipped.Name == "" {
		t.Fatalf("activity 1001 = %+v", shipped)
	}
}
