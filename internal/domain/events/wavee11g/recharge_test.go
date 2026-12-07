package wavee11g

import (
	"reflect"
	"testing"
)

func TestRechargePacketsFollowsTheRuleText(t *testing.T) {
	for _, test := range []struct {
		charge int64
		want   map[int64]int64
	}{
		{0, map[int64]int64{}},
		{299, map[int64]int64{}},
		{300, map[int64]int64{1: 1}},
		{10000, map[int64]int64{1: 1, 2: 1, 5: 1, 4: 1}},
		{20000, map[int64]int64{5: 3, 2: 1, 3: 1}},
	} {
		if got := RechargePackets(test.charge); !reflect.DeepEqual(got, test.want) {
			t.Fatalf("RechargePackets(%d) = %v, want %v", test.charge, got, test.want)
		}
	}
}
