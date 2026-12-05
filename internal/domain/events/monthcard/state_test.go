package monthcard

import (
	"testing"
	"time"
)

func TestWindowIsThreeGameDays(t *testing.T) {
	gmt8 := time.FixedZone("GMT+8", 8*3600)
	first := time.Date(2026, 12, 1, 5, 0, 0, 0, gmt8)
	start := WindowStart(first)
	last := start.Add(3*24*time.Hour - time.Second)
	next := start.Add(3 * 24 * time.Hour)
	if WindowIndex(start) != WindowIndex(last) {
		t.Fatalf("window split early: %d %d", WindowIndex(start), WindowIndex(last))
	}
	if WindowIndex(next) != WindowIndex(start)+1 {
		t.Fatalf("next window = %d", WindowIndex(next))
	}
	if WindowPeriod(start) == WindowPeriod(next) {
		t.Fatal("period repeated")
	}
	if !WindowStart(start).Equal(start) {
		t.Fatalf("start = %v", WindowStart(start))
	}
}

func TestDetailsCreatedTimeAndFlag(t *testing.T) {
	at := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	details := Details(at, true)
	if details["is_awarded"] != int64(1) {
		t.Fatalf("details = %#v", details)
	}
	if details["created_time"] != WindowStart(at).Unix() {
		t.Fatalf("created_time = %#v", details["created_time"])
	}
	if Details(at, false)["is_awarded"] != int64(0) {
		t.Fatal("unclaimed flag")
	}
}
