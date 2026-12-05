package events

import "testing"

func TestSpendResourceHelpers(t *testing.T) {
	cases := []struct{ got, want string }{
		{ScalarSpendResource("crystal"), "scalar:crystal"},
		{ItemSpendResource(50001317), "item:50001317"},
		{ItemSpendResource(-1), "item:-1"},
		{TemporalSpendResource("energy"), "temporal:energy"},
	}
	for _, testCase := range cases {
		if testCase.got != testCase.want {
			t.Fatalf("spend resource = %q, want %q", testCase.got, testCase.want)
		}
	}
}
