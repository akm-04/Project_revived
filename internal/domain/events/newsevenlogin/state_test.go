package newsevenlogin

import (
	"errors"
	"testing"

	d "gxb.local/backend/v2/internal/domain/events/sevenlogin"
)

func TestDetailsFlagsClaimedDays(t *testing.T) {
	details, err := Details(d.State{LoginDays: 3, LastLoginDay: 5}, []int64{2, 1})
	if err != nil {
		t.Fatal(err)
	}
	flags, ok := details["is_award"].([]int64)
	if !ok || int64(len(flags)) != MaxDays {
		t.Fatalf("flags = %#v", details["is_award"])
	}
	if flags[0] != 1 || flags[1] != 1 || flags[2] != 0 {
		t.Fatalf("flags = %#v", flags)
	}
	if details["login_day"] != int64(3) {
		t.Fatalf("login_day = %#v", details["login_day"])
	}
}

func TestClaimDayRejectsUncountedAndDuplicate(t *testing.T) {
	state := d.State{LoginDays: 2, LastLoginDay: 5}
	if err := ClaimDay(state, nil, 3); !errors.Is(err, ErrRefused) {
		t.Fatalf("future day = %v", err)
	}
	if err := ClaimDay(state, []int64{1}, 1); !errors.Is(err, ErrRefused) {
		t.Fatalf("duplicate day = %v", err)
	}
	if err := ClaimDay(state, nil, 0); !errors.Is(err, ErrInvalid) {
		t.Fatalf("zero day = %v", err)
	}
	if err := ClaimDay(state, nil, 2); err != nil {
		t.Fatalf("counted day = %v", err)
	}
}
