package sevenlogin

import (
	"errors"
	"testing"
)

func TestAdvanceCountsDistinctGameDays(t *testing.T) {
	state, err := Initial(100)
	if err != nil || state.LoginDays != 1 || state.LastLoginDay != 100 {
		t.Fatalf("initial = %+v %v", state, err)
	}
	same, changed, err := Advance(state, 100)
	if err != nil || changed || same != state {
		t.Fatalf("same day advanced: %+v %v %v", same, changed, err)
	}
	next, changed, err := Advance(state, 101)
	if err != nil || !changed || next.LoginDays != 2 || next.LastLoginDay != 101 {
		t.Fatalf("next day = %+v %v %v", next, changed, err)
	}
	back, changed, err := Advance(next, 99)
	if err != nil || changed || back != next {
		t.Fatalf("rollback reset: %+v %v %v", back, changed, err)
	}
	gap, changed, err := Advance(next, 130)
	if err != nil || !changed || gap.LoginDays != 3 {
		t.Fatalf("a gap must count one day: %+v %v %v", gap, changed, err)
	}
}

func TestAdvanceCapsAtSeven(t *testing.T) {
	state := State{LoginDays: MaxDays, LastLoginDay: 10}
	for day := int64(11); day < 15; day++ {
		next, changed, err := Advance(state, day)
		if err != nil || !changed || next.LoginDays != MaxDays || next.LastLoginDay != day {
			t.Fatalf("day %d = %+v %v %v", day, next, changed, err)
		}
		state = next
	}
}

func TestNextDayFollowsClaimedPrefix(t *testing.T) {
	state := State{LoginDays: 3, LastLoginDay: 12}
	day, claimable, err := NextDay(state, nil)
	if err != nil || !claimable || day != 1 {
		t.Fatalf("first day = %d %v %v", day, claimable, err)
	}
	day, claimable, err = NextDay(state, []int64{1, 2})
	if err != nil || !claimable || day != 3 {
		t.Fatalf("third day = %d %v %v", day, claimable, err)
	}
	_, claimable, err = NextDay(state, []int64{1, 2, 3})
	if err != nil || claimable {
		t.Fatalf("all counted days claimed = %v %v", claimable, err)
	}
	if _, _, err := NextDay(state, []int64{2}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("gap accepted: %v", err)
	}
	if _, _, err := NextDay(state, []int64{1, 1}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("duplicate accepted: %v", err)
	}
}

func TestDetailsMirrorClientFlags(t *testing.T) {
	details, err := Details(State{LoginDays: 2, LastLoginDay: 12}, []int64{1})
	if err != nil {
		t.Fatal(err)
	}
	if details["day_count"] != int64(2) || details["sign_times"] != int64(1) || details["can_award"] != int64(1) || details["is_awarded"] != int64(0) || details["is_awards"] != "1|0|0|0|0|0|0" {
		t.Fatalf("claimable details = %#v", details)
	}
	details, err = Details(State{LoginDays: 2, LastLoginDay: 12}, []int64{1, 2})
	if err != nil {
		t.Fatal(err)
	}
	if details["can_award"] != int64(0) || details["is_awarded"] != int64(1) {
		t.Fatalf("claimed details = %#v", details)
	}
	details, err = Details(State{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if details["day_count"] != int64(0) || details["is_awarded"] != int64(0) || details["is_awards"] != "0|0|0|0|0|0|0" {
		t.Fatalf("empty details = %#v", details)
	}
}

func TestInvalidStateRefused(t *testing.T) {
	for _, state := range []State{{LoginDays: 8, LastLoginDay: 1}, {LoginDays: 1}, {LastLoginDay: 4}, {LoginDays: -1, LastLoginDay: 1}} {
		if err := state.Validate(); !errors.Is(err, ErrInvalid) {
			t.Fatalf("state %+v accepted: %v", state, err)
		}
	}
}
