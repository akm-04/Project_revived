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

func TestRechargePacketTiersDecomposesEveryRow(t *testing.T) {
	for _, test := range []struct {
		name    string
		charges map[int64]int64
		want    map[int64]int64
	}{
		{"ten separate 300 rows earn ten 300-tier packets", map[int64]int64{300: 10}, map[int64]int64{1: 10}},
		{"one 3000 row and two 300 rows", map[int64]int64{3000: 1, 300: 2}, map[int64]int64{4: 1, 1: 2}},
		{"no rows", map[int64]int64{}, map[int64]int64{}},
	} {
		if got := RechargePacketTiers(test.charges); !reflect.DeepEqual(got, test.want) {
			t.Fatalf("%s: RechargePacketTiers(%v) = %v, want %v", test.name, test.charges, got, test.want)
		}
	}
}
