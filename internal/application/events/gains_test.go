package events

import "testing"

func TestGainResourceHelpers(t *testing.T) {
	cases := []struct{ got, want string }{
		{ScalarGainResource("coin"), "scalar:coin"},
		{ItemGainResource(50001317), "item:50001317"},
		{ItemGainResource(-1), "item:-1"},
		{TemporalGainResource("energy"), "temporal:energy"},
	}
	for _, testCase := range cases {
		if testCase.got != testCase.want {
			t.Fatalf("gain resource = %q, want %q", testCase.got, testCase.want)
		}
	}
}
