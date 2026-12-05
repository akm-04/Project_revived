package smallmonthcard

import (
	"errors"
	"testing"
	"time"
)

func day(offset int) time.Time {
	return time.Date(2026, 12, 1+offset, 12, 0, 0, 0, time.UTC)
}

func TestStateCountsWaterAndClaims(t *testing.T) {
	records := []Record{
		{Tier: WaterTier, Period: DayPeriod(day(0))},
		{Tier: WaterTier, Period: DayPeriod(day(1))},
		{Tier: WaterTier, Period: DayPeriod(day(2))},
	}
	state := StateOf(records, day(2))
	if state.GrowDay != 3 || state.Step() != 1 || state.DayCount() != 3 || !state.WateredToday || state.ClaimedToday {
		t.Fatalf("state = %+v", state)
	}
	if err := CheckWater(state); !errors.Is(err, ErrRefused) {
		t.Fatalf("same-day water = %v", err)
	}
	if err := CheckClaim(state); !errors.Is(err, ErrRefused) {
		t.Fatalf("premature claim = %v", err)
	}
	if err := CheckWater(StateOf(records, day(3))); err != nil {
		t.Fatalf("next-day water = %v", err)
	}
}

func TestRipeAfterSevenWaters(t *testing.T) {
	records := make([]Record, 0, GrowDays)
	for offset := 0; int64(offset) < GrowDays; offset++ {
		records = append(records, Record{Tier: WaterTier, Period: DayPeriod(day(offset))})
	}
	state := StateOf(records, day(int(GrowDays)+1))
	if state.Step() != 2 || state.DayCount() != 0 || state.GrowDay != GrowDays {
		t.Fatalf("ripe state = %+v", state)
	}
	if err := CheckWater(state); !errors.Is(err, ErrRefused) {
		t.Fatalf("water after ripe = %v", err)
	}
	if err := CheckClaim(state); err != nil {
		t.Fatalf("ripe claim = %v", err)
	}
	records = append(records, Record{Tier: ClaimTier, Period: DayPeriod(day(int(GrowDays) + 1))})
	claimed := StateOf(records, day(int(GrowDays)+1))
	if claimed.ClaimDays != 1 || !claimed.ClaimedToday || claimed.DayCount() != 1 {
		t.Fatalf("claimed state = %+v", claimed)
	}
	if err := CheckClaim(claimed); !errors.Is(err, ErrRefused) {
		t.Fatalf("same-day claim = %v", err)
	}
}

func TestClaimStopsAtThirtyDays(t *testing.T) {
	records := make([]Record, 0, ClaimDays+1)
	for offset := 0; int64(offset) < ClaimDays; offset++ {
		records = append(records, Record{Tier: ClaimTier, Period: DayPeriod(day(offset))})
	}
	state := StateOf(records, day(int(ClaimDays)+1))
	if state.ClaimDays != ClaimDays {
		t.Fatalf("claims = %d", state.ClaimDays)
	}
	if err := CheckClaim(state); !errors.Is(err, ErrRefused) {
		t.Fatalf("claim past 30 = %v", err)
	}
}

func TestDetailsShape(t *testing.T) {
	details := Details(State{GrowDay: 2, WateredToday: true})
	if details["step"] != int64(1) || details["grow_day"] != int64(2) || details["day_count"] != int64(2) ||
		details["is_login"] != int64(1) || details["is_awarded"] != int64(0) {
		t.Fatalf("details = %#v", details)
	}
	if DailyCrystal != 60 || CrystalKey != "crystal" {
		t.Fatalf("constants = %d %q", DailyCrystal, CrystalKey)
	}
}
