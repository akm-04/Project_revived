package builtin

import (
	"encoding/json"
	"testing"
)

func TestGeneratedWaveE2Catalog(t *testing.T) {
	catalog, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if err := catalog.EventWaveE2.Validate(); err != nil {
		t.Fatal(err)
	}
	expected := map[int64]struct {
		table string
		kind  string
		first int64
		gift  int64
		tiers int
	}{
		1022: {"activity_charge", "charge", 6980, 90001027, 5},
		1208: {"activity_charge2", "charge", 500, 98791014, 10},
		1023: {"activity_consume", "spend", 2000, 90001033, 5},
		1131: {"activity_consume2", "spend", 500, 98791024, 10},
		1209: {"activity_consume2", "spend", 500, 98791024, 10},
		1224: {"activity_consume_item", "spend", 10, 91203126, 7},
		1074: {"activity_new_consume", "spend", 500, 90001451, 7},
		1035: {"activity", "lifetime_charge", 980, 90001067, 1},
	}
	for activityID, want := range expected {
		activity, found := catalog.EventWaveE2.Activity(activityID)
		if !found || activity.SourceTable != want.table || activity.Kind != want.kind || len(activity.Tiers) != want.tiers {
			t.Fatalf("wave e2 activity %d = %+v", activityID, activity)
		}
		if activity.Tiers[0].Threshold != want.first || activity.Tiers[0].GiftID != want.gift {
			t.Fatalf("wave e2 activity %d first tier = %+v", activityID, activity.Tiers[0])
		}
	}
}

func TestWaveE2GiftRowsAreCompiled(t *testing.T) {
	catalog, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	raw, err := GeneratedFile("daily_buy_input_catalog.json")
	if err != nil {
		t.Fatal(err)
	}
	var daily DailyBuyInputCatalog
	if err := json.Unmarshal(raw, &daily); err != nil {
		t.Fatal(err)
	}
	present := make(map[int64]struct{}, len(daily.Gifts))
	for _, gift := range daily.Gifts {
		present[gift.ID] = struct{}{}
	}
	for _, activity := range catalog.EventWaveE2.Activities {
		for _, tier := range activity.Tiers {
			if _, found := present[tier.GiftID]; !found {
				t.Fatalf("wave e2 activity %d gift %d is not in the compiled daily-buy gifts", activity.ActivityID, tier.GiftID)
			}
		}
	}
}
