package eventscontent

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"testing"
)

type shippedRecycleCatalog struct {
	SchemaVersion       int               `json:"schema_version"`
	Sources             []recycleSource   `json:"sources"`
	ExcludedActivityIDs []int64           `json:"excluded_activity_ids"`
	Activities          []recycleActivity `json:"activities"`
}

// TestShippedRecycleCatalog pins the owner ruling: 34 eligible activities,
// activity 1177 redeems at 8000 (not activity_recover_item.lua's 8888), and
// activity 1144 is excluded because its need_recycle flag is 0.
func TestShippedRecycleCatalog(t *testing.T) {
	raw, err := RecycleCatalog()
	if err != nil {
		t.Fatal(err)
	}
	var catalog shippedRecycleCatalog
	if err := json.Unmarshal(raw, &catalog); err != nil {
		t.Fatal(err)
	}
	if catalog.SchemaVersion != 1 || len(catalog.Activities) != 34 {
		t.Fatalf("catalogue = schema %d, %d activities", catalog.SchemaVersion, len(catalog.Activities))
	}
	if len(catalog.ExcludedActivityIDs) != 1 || catalog.ExcludedActivityIDs[0] != 1144 {
		t.Fatalf("excluded = %v, want [1144]", catalog.ExcludedActivityIDs)
	}
	if len(catalog.Sources) != 2 {
		t.Fatalf("sources = %d, want 2", len(catalog.Sources))
	}
	for _, source := range catalog.Sources {
		digest, err := hex.DecodeString(source.SHA256)
		if err != nil || len(digest) != sha256.Size {
			t.Fatalf("source %s sha256 = %q", source.Path, source.SHA256)
		}
	}
	var frosted *recycleActivity
	for index := range catalog.Activities {
		if catalog.Activities[index].ActivityID == 1177 {
			frosted = &catalog.Activities[index]
		}
		if catalog.Activities[index].ActivityID == 1144 {
			t.Fatal("activity 1144 must not be in the active catalogue")
		}
	}
	if frosted == nil || len(frosted.Items) != 5 {
		t.Fatalf("activity 1177 = %+v", frosted)
	}
	for index, item := range frosted.Items {
		if item.ItemID != 50001692+int64(index) || item.Currency != "mana" || item.Price != 8000 {
			t.Fatalf("activity 1177 item %d = %+v", index, item)
		}
	}
	// RecycleCatalog returns a defensive copy; callers cannot mutate the embed.
	raw[0] = 'x'
	again, err := RecycleCatalog()
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(again, []byte("{")) {
		t.Fatal("RecycleCatalog exposed the embedded bytes")
	}
}
