package wavee2

import (
	"testing"

	"gxb.local/backend/v2/internal/content/builtin"
)

func TestRulesCensus(t *testing.T) {
	expected := map[int64]struct {
		kind  string
		first int64
		gift  int64
		tiers int
	}{
		Recharge1022ActivityID:  {KindCharge, 6980, 90001027, 5},
		Recharge1208ActivityID:  {KindCharge, 500, 98791014, 10},
		Spend1023ActivityID:     {KindSpend, 2000, 90001033, 5},
		Spend1131ActivityID:     {KindSpend, 500, 98791024, 10},
		Spend1209ActivityID:     {KindSpend, 500, 98791024, 10},
		SpendItem1224ActivityID: {KindSpend, 10, 91203126, 7},
		Spend1074ActivityID:     {KindSpend, 500, 90001451, 7},
		CumulativeActivityID:    {KindLifetimeCharge, 980, 90001067, 1},
	}
	for activityID, want := range expected {
		rule, found := RuleOf(activityID)
		if !found || rule.Kind != want.kind || len(rule.Tiers) != want.tiers {
			t.Fatalf("RuleOf(%d) = %+v %v", activityID, rule, found)
		}
		if rule.Tiers[0].Threshold != want.first || rule.Tiers[0].GiftID != want.gift {
			t.Fatalf("RuleOf(%d) first tier = %+v", activityID, rule.Tiers[0])
		}
		if got := rule.GiftIDs(); len(got) != want.tiers {
			t.Fatalf("GiftIDs(%d) = %v", activityID, got)
		}
	}
	if _, found := RuleOf(1228); found {
		t.Fatal("1228 belongs to the sibling leaf")
	}
}

func TestSpendResourceKeys(t *testing.T) {
	diamond, _ := RuleOf(Spend1023ActivityID)
	if diamond.Resource != "scalar:crystal" {
		t.Fatalf("diamond spend resource = %q", diamond.Resource)
	}
	item, _ := RuleOf(SpendItem1224ActivityID)
	if item.Resource != "item:50001317" {
		t.Fatalf("1224 spend resource = %q", item.Resource)
	}
}

func TestDetailsVectors(t *testing.T) {
	charge, _ := RuleOf(Recharge1022ActivityID)
	fresh := charge.Details(6980, nil)
	if fresh["charge_count"] != int64(6980) || fresh["is_awards"] != "0|0|0|0|0" || fresh["is_awarded"] != int64(0) {
		t.Fatalf("1022 fresh details = %#v", fresh)
	}
	claimed := charge.Details(6980, []int64{1, 3})
	if claimed["is_awards"] != "1|0|1|0|0" || claimed["is_awarded"] != int64(1) {
		t.Fatalf("1022 claimed details = %#v", claimed)
	}

	spend, _ := RuleOf(SpendItem1224ActivityID)
	details := spend.Details(70, []int64{2})
	if details["consume_count"] != int64(70) || details["is_awards"] != "0|1|0|0|0|0|0" || details["is_awarded"] != int64(1) {
		t.Fatalf("1224 details = %#v", details)
	}

	cumulative, _ := RuleOf(CumulativeActivityID)
	if got := cumulative.Details(0, nil); got["charge"] != int64(0) || got["is_awarded"] != int64(0) || got["award_id"] != int64(1) {
		t.Fatalf("1035 fresh details = %#v", got)
	}
	if got := cumulative.Details(1200, []int64{1}); got["charge"] != int64(1200) || got["is_awarded"] != int64(1) {
		t.Fatalf("1035 claimed details = %#v", got)
	}
}

func TestTierOfRejectsOutOfRange(t *testing.T) {
	rule, _ := RuleOf(Recharge1022ActivityID)
	if _, found := rule.TierOf(0); found {
		t.Fatal("tier 0 accepted")
	}
	if _, found := rule.TierOf(6); found {
		t.Fatal("tier 6 accepted")
	}
	if tier, found := rule.TierOf(5); !found || tier.GiftID != 90001031 {
		t.Fatalf("tier 5 = %+v %v", tier, found)
	}
}

func TestRulesMatchCompiledWaveE2Catalog(t *testing.T) {
	catalog, err := builtin.Load()
	if err != nil {
		t.Fatalf("builtin.Load: %v", err)
	}
	if len(catalog.EventWaveE2.Activities) != len(rules) {
		t.Fatalf("compiled activity count = %d, runtime count = %d", len(catalog.EventWaveE2.Activities), len(rules))
	}
	for _, compiled := range catalog.EventWaveE2.Activities {
		rule, found := RuleOf(compiled.ActivityID)
		if !found {
			t.Fatalf("runtime missing compiled activity %d", compiled.ActivityID)
		}
		if rule.Kind != compiled.Kind {
			t.Fatalf("activity %d kind = %q, compiled = %q", compiled.ActivityID, rule.Kind, compiled.Kind)
		}
		wantResource := compiled.Resource
		if wantResource == "crystal" {
			wantResource = ResourceDiamonds
		}
		if rule.Resource != wantResource {
			t.Fatalf("activity %d resource = %q, compiled = %q (expected %q)", compiled.ActivityID, rule.Resource, compiled.Resource, wantResource)
		}
		if len(rule.Tiers) != len(compiled.Tiers) {
			t.Fatalf("activity %d tier count = %d, compiled = %d", compiled.ActivityID, len(rule.Tiers), len(compiled.Tiers))
		}
		for i, want := range compiled.Tiers {
			got := rule.Tiers[i]
			if got.ID != want.ID || got.Threshold != want.Threshold || got.GiftID != want.GiftID {
				t.Fatalf("activity %d tier[%d] = %+v, compiled = %+v", compiled.ActivityID, i, got, want)
			}
		}
	}
}
