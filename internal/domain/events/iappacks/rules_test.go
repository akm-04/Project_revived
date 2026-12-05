package iappacks

import (
	"reflect"
	"testing"

	"gxb.local/backend/v2/internal/content/builtin"
)

func TestCensus(t *testing.T) {
	expected := map[int64]struct {
		kind  string
		packs int
		first int64
		limit int64
	}{
		TimeLimit1115ActivityID:  {KindSingle, 1, 80003001, 1},
		TimeLimit1176ActivityID:  {KindSingle, 1, 80003002, 1},
		TimeLimit1191ActivityID:  {KindSingle, 1, 80003003, 1},
		MonthLimit1150ActivityID: {KindRows, 4, 80005001, 1},
		MonthLimit1172ActivityID: {KindRows, 2, 80007032, 1},
		MonthLimit1204ActivityID: {KindRows, 3, 80007041, 1},
		Select1233ActivityID:     {KindSelect, 2, 81006001, 1},
	}
	for activityID, want := range expected {
		rule, found := RuleOf(activityID)
		if !found || rule.Kind != want.kind || len(rule.Packs) != want.packs {
			t.Fatalf("RuleOf(%d) = %+v %v", activityID, rule, found)
		}
		if rule.Packs[0].ChargeID != want.first || rule.Packs[0].BuyLimit != want.limit {
			t.Fatalf("RuleOf(%d) first pack = %+v", activityID, rule.Packs[0])
		}
	}
	if _, found := RuleOf(1044); found {
		t.Fatal("1044 is the sibling leaf's crystal pack, not an IAP pack")
	}
	if rule, pack, found := RuleOfCharge(80007033); !found || rule.ActivityID != MonthLimit1172ActivityID || pack.BuyLimit != 20 {
		t.Fatalf("RuleOfCharge(80007033) = %+v %+v %v", rule, pack, found)
	}
}

func TestDetailsSingle(t *testing.T) {
	rule, _ := RuleOf(TimeLimit1115ActivityID)
	if got := rule.Details(nil); !reflect.DeepEqual(got, map[string]any{"is_can_buy": int64(1)}) {
		t.Fatalf("1115 fresh details = %#v", got)
	}
	if got := rule.Details(map[int64]int64{80003001: 1}); !reflect.DeepEqual(got, map[string]any{"is_can_buy": int64(0)}) {
		t.Fatalf("1115 bought details = %#v", got)
	}
}

func TestDetailsRowsUsesChargeIDs(t *testing.T) {
	rule, _ := RuleOf(MonthLimit1150ActivityID)
	if got := rule.Details(map[int64]int64{80005004: 3})["base_info"]; !reflect.DeepEqual(got, map[string]any{
		"award_ids": []int64{80005001, 80005002, 80005003, 80005004},
		"buy_times": []int64{0, 0, 0, 3},
	}) {
		t.Fatalf("1150 base_info = %#v", got)
	}
}

func TestDetailsSelect(t *testing.T) {
	rule, _ := RuleOf(Select1233ActivityID)
	if got := rule.Details(nil)["buy_id"]; got != int64(0) {
		t.Fatalf("1233 fresh buy_id = %#v", got)
	}
	if got := rule.Details(map[int64]int64{81006002: 1})["buy_id"]; got != int64(81006002) {
		t.Fatalf("1233 bought buy_id = %#v", got)
	}
}

func TestBuyableHonoursTheBuyLimit(t *testing.T) {
	rule, _ := RuleOf(MonthLimit1150ActivityID)
	if !rule.Buyable(map[int64]int64{80005004: 9}, 80005004) {
		t.Fatal("C4 must allow the tenth purchase")
	}
	if rule.Buyable(map[int64]int64{80005004: 10}, 80005004) {
		t.Fatal("C4 must refuse an eleventh purchase")
	}
	if rule.Buyable(nil, 99999999) {
		t.Fatal("an unowned charge id is never buyable")
	}
	selectRule, found := RuleOf(Select1233ActivityID)
	if !found {
		t.Fatal("1233 rule missing")
	}
	if !selectRule.Buyable(nil, 81006001) || !selectRule.Buyable(nil, 81006002) {
		t.Fatal("1233 choices should both be buyable before any purchase")
	}
	if selectRule.Buyable(map[int64]int64{81006001: 1}, 81006001) {
		t.Fatal("1233 bought choice must not remain buyable")
	}
	if selectRule.Buyable(map[int64]int64{81006001: 1}, 81006002) {
		t.Fatal("1233 other choice must not remain buyable after one choice is bought")
	}
	if selectRule.Buyable(map[int64]int64{81006002: 1}, 81006001) {
		t.Fatal("1233 first choice must not remain buyable after second choice is bought")
	}
}

// TestCompiledCatalogueParity proves the domain rules and the generated
// catalogue carry the same source rows.
func TestCompiledCatalogueParity(t *testing.T) {
	catalog, err := builtin.Load()
	if err != nil {
		t.Fatal(err)
	}
	for _, rule := range Rules() {
		activity, found := catalog.EventWaveE4.Activity(rule.ActivityID)
		if !found || activity.Kind != rule.Kind || len(activity.Packs) != len(rule.Packs) {
			t.Fatalf("catalogue activity %d = %+v %v", rule.ActivityID, activity, found)
		}
		for index, pack := range rule.Packs {
			compiled := activity.Packs[index]
			if compiled.ChargeID != pack.ChargeID || compiled.GiftID != pack.GiftID ||
				compiled.Diamond != pack.Diamond || compiled.BuyLimit != pack.BuyLimit {
				t.Fatalf("activity %d pack %d drift: compiled %+v rule %+v", rule.ActivityID, index, compiled, pack)
			}
		}
		if len(rule.GiftIDs()) != len(moduleGifts(activity)) {
			t.Fatalf("activity %d gift census = %v", rule.ActivityID, rule.GiftIDs())
		}
	}
	weekly, found := catalog.EventWaveE4.Activity(1044)
	if !found || len(weekly.Rows) != 13 || weekly.Rows[0].GiftID != 91990170 || weekly.Rows[12].GiftID != 91990185 {
		t.Fatalf("1044 rows = %+v", weekly.Rows)
	}
}

func moduleGifts(activity builtin.EventWaveE4Activity) []int64 {
	seen := make(map[int64]struct{}, len(activity.Packs))
	for _, pack := range activity.Packs {
		seen[pack.GiftID] = struct{}{}
	}
	out := make([]int64, 0, len(seen))
	for giftID := range seen {
		out = append(out, giftID)
	}
	return out
}
