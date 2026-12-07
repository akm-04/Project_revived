package combat

import (
	"testing"
	"time"

	d "gxb.local/backend/v2/internal/domain/combat"
)

// TestSingleJobKeepsTheFlatDeadline proves batchIndex 0 is unchanged: a single
// issue still expires exactly one job window after the issue time.
func TestSingleJobKeepsTheFlatDeadline(t *testing.T) {
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	tuning := d.DefaultRouteTuning()
	got := clientJobDeadline(now, tuning, now.Add(10*time.Minute), 0)
	if want := now.Add(30 * time.Second); !got.Equal(want) {
		t.Fatalf("single job deadline %s, want %s", got, want)
	}
}

// TestBatchDeadlinesAdvancePerWavePosition proves an eight-job wave gives each
// job a later deadline so a client playing them serially does not lose the
// last one, and that the attempt's result deadline is a hard ceiling.
func TestBatchDeadlinesAdvancePerWavePosition(t *testing.T) {
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	tuning := d.DefaultRouteTuning()
	roomy := now.Add(10 * time.Minute)
	previous := time.Time{}
	for index := 0; index < d.ClientBatchMax; index++ {
		got := clientJobDeadline(now, tuning, roomy, index)
		want := now.Add(time.Duration(30+15*index) * time.Second)
		if !got.Equal(want) {
			t.Fatalf("job %d deadline %s, want %s", index, got, want)
		}
		if !got.After(previous) {
			t.Fatalf("job %d deadline %s is not after %s", index, got, previous)
		}
		previous = got
	}
	ceiling := now.Add(70 * time.Second)
	if got := clientJobDeadline(now, tuning, ceiling, d.ClientBatchMax-1); !got.Equal(ceiling) {
		t.Fatalf("clamped deadline %s, want %s", got, ceiling)
	}
}
