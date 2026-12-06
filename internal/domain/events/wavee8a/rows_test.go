package wavee8a

import (
	"errors"
	"testing"

	"gxb.local/backend/v2/internal/domain/events/sevenlogin"
)

func TestSpringDetailsProjectsAwardCountAndAwardedFlag(t *testing.T) {
	day1 := sevenlogin.State{LoginDays: 1, LastLoginDay: 100}
	details, err := Details(SpringLoginActivityID, day1, nil)
	if err != nil {
		t.Fatal(err)
	}
	if details["award_count"] != int64(0) || details["can_award"] != int64(1) || details["is_awarded"] != int64(0) {
		t.Fatalf("day1 details = %#v", details)
	}
	day2 := sevenlogin.State{LoginDays: 2, LastLoginDay: 101}
	details, err = Details(SpringLoginActivityID, day2, []int64{1})
	if err != nil {
		t.Fatal(err)
	}
	if details["award_count"] != int64(1) || details["can_award"] != int64(1) || details["is_awarded"] != int64(0) {
		t.Fatalf("day2 details = %#v", details)
	}
	details, err = Details(SpringLoginActivityID, day2, []int64{1, 2})
	if err != nil {
		t.Fatal(err)
	}
	if details["award_count"] != int64(2) || details["can_award"] != int64(0) || details["is_awarded"] != int64(1) {
		t.Fatalf("day2 claimed details = %#v", details)
	}
}

func TestPeaceAndSakuraDetailsFlagEveryRow(t *testing.T) {
	state := sevenlogin.State{LoginDays: 3, LastLoginDay: 102}
	peace, err := Details(PeaceLoginActivityID, state, []int64{1})
	if err != nil {
		t.Fatal(err)
	}
	if peace["day_count"] != int64(3) || peace["can_award"] != int64(1) || peace["is_awarded"] != int64(0) || peace["is_awards"] != "1|0|0" {
		t.Fatalf("peace details = %#v", peace)
	}
	sakura, err := Details(SakuraLoginActivityID, state, []int64{1, 2})
	if err != nil {
		t.Fatal(err)
	}
	if sakura["day_count"] != int64(3) || sakura["award_count"] != int64(2) || sakura["can_award"] != int64(1) ||
		sakura["is_awarded"] != int64(0) || sakura["is_awards"] != "1|1|0|0|0|0|0" {
		t.Fatalf("sakura details = %#v", sakura)
	}
}

func TestNextRowStopsAtTheLoginDayAndAtTheEndOfTheTable(t *testing.T) {
	state := sevenlogin.State{LoginDays: 2, LastLoginDay: 101}
	row, ok, err := NextRow(SpringLoginActivityID, state, []int64{1})
	if err != nil || !ok || row.ID != 2 || row.GiftID != 90006002 {
		t.Fatalf("next row = %#v ok=%v err=%v", row, ok, err)
	}
	if _, ok, err = NextRow(SpringLoginActivityID, state, []int64{1, 2}); err != nil || ok {
		t.Fatalf("claimed through login day must not offer another row: ok=%v err=%v", ok, err)
	}
	full := sevenlogin.State{LoginDays: 7, LastLoginDay: 106}
	if _, ok, err = NextRow(PeaceLoginActivityID, full, []int64{1, 2, 3}); err != nil || ok {
		t.Fatalf("exhausted peace table must stop: ok=%v err=%v", ok, err)
	}
	peace, err := Details(PeaceLoginActivityID, full, []int64{1, 2, 3})
	if err != nil {
		t.Fatal(err)
	}
	if peace["is_awarded"] != int64(1) || peace["can_award"] != int64(0) || peace["is_awards"] != "1|1|1" {
		t.Fatalf("exhausted peace details = %#v", peace)
	}
}

func TestSequentialClaimsMustBeAnInTablePrefix(t *testing.T) {
	state := sevenlogin.State{LoginDays: 2, LastLoginDay: 101}
	for _, claimed := range [][]int64{{2}, {1, 1}, {4}} {
		if _, _, err := NextRow(SpringLoginActivityID, state, claimed); !errors.Is(err, ErrInvalid) {
			t.Fatalf("claimed %v err = %v, want ErrInvalid", claimed, err)
		}
	}
}

func TestPeaceClaimsTheCurrentDayAndKeepsExpiredHoles(t *testing.T) {
	state := sevenlogin.State{LoginDays: 2, LastLoginDay: 101}
	details, err := Details(PeaceLoginActivityID, state, []int64{2})
	if err != nil {
		t.Fatalf("a hole left by an expired day must be accepted: %v", err)
	}
	if details["is_awards"] != "0|1|0" || details["can_award"] != int64(0) || details["is_awarded"] != int64(1) {
		t.Fatalf("peace hole details = %#v", details)
	}
	if _, ok, err := NextRow(PeaceLoginActivityID, state, []int64{2}); err != nil || ok {
		t.Fatalf("the claimed current day must offer nothing: ok=%v err=%v", ok, err)
	}
	state = sevenlogin.State{LoginDays: 3, LastLoginDay: 102}
	row, ok, err := NextRow(PeaceLoginActivityID, state, []int64{1})
	if err != nil || !ok || row.ID != 3 {
		t.Fatalf("peace claims the current day: %#v ok=%v err=%v", row, ok, err)
	}
}

func TestRowOfGiftMatchesOnlyItsOwnTable(t *testing.T) {
	if row, ok := RowOfGift(SpringLoginActivityID, 90006007); !ok || row.ID != 7 {
		t.Fatalf("spring gift 90006007 = %#v ok=%v", row, ok)
	}
	if _, ok := RowOfGift(SpringLoginActivityID, 90006011); ok {
		t.Fatal("a peace gift must not resolve in the spring table")
	}
}
