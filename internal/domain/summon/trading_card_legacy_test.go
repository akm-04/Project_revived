package summon

import (
	"encoding/json"
	"testing"
)

func TestTradingCardPolicyReadsLegacySmallField(t *testing.T) {
	var legacy TradingCardPolicy
	if e := json.Unmarshal([]byte(`{"small_per_10_pulls":1,"medium_paid_per_pull":1,"rule":"r"}`), &legacy); e != nil {
		t.Fatal(e)
	}
	if legacy.SmallPerTwentyPulls != 1 || legacy.MediumPaidPerPull != 1 || legacy.Rule != "r" {
		t.Fatalf("legacy decode %+v", legacy)
	}
	var current TradingCardPolicy
	if e := json.Unmarshal([]byte(`{"small_per_20_pulls":2}`), &current); e != nil || current.SmallPerTwentyPulls != 2 {
		t.Fatalf("current decode %+v %v", current, e)
	}
	if e := json.Unmarshal([]byte(`{"small_per_30_pulls":1}`), &current); e == nil {
		t.Fatal("unknown field accepted")
	}
	out, _ := json.Marshal(legacy)
	if string(out) != `{"small_per_20_pulls":1,"medium_paid_per_pull":1,"ticket_per_pull":0,"medium_free_per_pull":0,"sx_per_pull":0,"magic_per_pull":0,"gachapon_per_pull":0,"rule":"r"}` {
		t.Fatalf("marshal %s", out)
	}
}
