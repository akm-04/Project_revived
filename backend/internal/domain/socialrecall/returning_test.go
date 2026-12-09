package socialrecall

import (
	"testing"
	"time"
)

func TestReturningEligible(t *testing.T) {
	at := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	limits := Limits{RequiredOffline: 7 * 24 * time.Hour, MaxActiveTasks: 3}
	sevenDays := at.Add(-7 * 24 * time.Hour)
	cases := []struct {
		name     string
		summoned bool
		lastSeen time.Time
		limits   Limits
		want     bool
	}{
		{"a task targets the player", true, time.Time{}, limits, true},
		{"gap beyond the offline limit", false, sevenDays.Add(-time.Hour), limits, true},
		{"gap exactly at the limit", false, sevenDays, limits, false},
		{"active player", false, at.Add(-time.Hour), limits, false},
		{"no prior offline transition", false, time.Time{}, limits, false},
		{"last seen in the future", false, at.Add(time.Hour), limits, false},
		{"missing offline limit", false, sevenDays.Add(-time.Hour), Limits{}, false},
	}
	for _, test := range cases {
		if got := ReturningEligible(test.summoned, test.lastSeen, test.limits, at); got != test.want {
			t.Fatalf("%s: ReturningEligible = %v, want %v", test.name, got, test.want)
		}
	}
}
