package campaign

import (
	"testing"

	d "gxb.local/backend/v2/internal/domain/campaign"
)

// TestDropMultipliersMergesEventAndOverlaySources proves the campaign law takes
// the largest multiplier per kind across an event hook and an operator overlay
// row, never their product.
func TestDropMultipliersMergesEventAndOverlaySources(t *testing.T) {
	hooks := []DropHook{
		{Scope: "normal", ItemKinds: []int64{1, 2}, Multiplier: 2},
		{Scope: "normal", ItemKinds: []int64{2, 3}, Multiplier: 3},
		{Scope: "elite", ItemKinds: []int64{4}, Multiplier: 5},
	}
	modifiers := dropMultipliers(hooks, "normal")
	items := []d.Item{{ItemID: 10, Num: 2}, {ItemID: 11, Num: 2}, {ItemID: 12, Num: 2}, {ItemID: 13, Num: 2}}
	kinds := map[int64]int64{10: 1, 11: 2, 12: 3, 13: 4}
	applyDropMultiplier(items, modifiers, kinds)
	want := map[int64]int64{10: 4, 11: 6, 12: 6, 13: 2}
	for _, item := range items {
		if item.Num != want[item.ItemID] {
			t.Fatalf("item %d = %d, want %d", item.ItemID, item.Num, want[item.ItemID])
		}
	}
}

// TestDropMultipliersEveryKindCoversUnlistedKinds proves an overlay row with no
// item_kinds multiplies every rolled item, and a larger per-kind hook still
// wins for its kind.
func TestDropMultipliersEveryKindCoversUnlistedKinds(t *testing.T) {
	modifiers := dropMultipliers([]DropHook{
		{Scope: "normal", ItemKinds: []int64{2}, Multiplier: 4},
		{Scope: "normal", Multiplier: 2},
		{Scope: "normal", Multiplier: 1},
	}, "normal")
	items := []d.Item{{ItemID: 10, Num: 1}, {ItemID: 11, Num: 1}, {ItemID: 12, Num: 1}, {ItemID: 13, Num: 1}}
	kinds := map[int64]int64{10: 1, 11: 2, 12: 3}
	applyDropMultiplier(items, modifiers, kinds)
	want := map[int64]int64{10: 2, 11: 4, 12: 2, 13: 2}
	for _, item := range items {
		if item.Num != want[item.ItemID] {
			t.Fatalf("item %d = %d, want %d", item.ItemID, item.Num, want[item.ItemID])
		}
	}
}

func TestDropMultipliersIgnoresOtherScopesAndNoOpMultipliers(t *testing.T) {
	if modifiers := dropMultipliers([]DropHook{{Scope: "elite", Multiplier: 3}}, "normal"); !modifiers.empty() {
		t.Fatalf("elite hook leaked into normal: %+v", modifiers)
	}
	if modifiers := dropMultipliers([]DropHook{{Scope: "normal", Multiplier: 1}}, "normal"); !modifiers.empty() {
		t.Fatalf("multiplier 1 is not a no-op: %+v", modifiers)
	}
}
