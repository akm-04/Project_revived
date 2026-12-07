package newdate

import (
	"errors"
	"testing"

	"gxb.local/backend/v2/internal/foundation/eventnewdate"
)

func testActivity() eventnewdate.Activity {
	return eventnewdate.Activity{
		ActivityID:      eventnewdate.SecondActivityID,
		DefaultDays:     -1,
		PresentPartners: []int64{10001012, 10001027},
		Rows: []eventnewdate.Row{
			{Day: 1, GiftID: 90001723, ScrollNum: 0},
			{Day: 2, GiftID: 90001724, ScrollNum: 0},
			{Day: 3, GiftID: 90001725, ScrollNum: -1},
		},
	}
}

func TestSelectRejectsSecondPickAndForeignHero(t *testing.T) {
	activity := testActivity()
	if _, err := Select(State{}, activity, 10002000); !errors.Is(err, ErrInvalid) {
		t.Fatalf("foreign hero = %v", err)
	}
	state, err := Select(State{}, activity, 10001012)
	if err != nil || state.HeroID != 10001012 || state.DatingDay != 0 {
		t.Fatalf("select = %+v %v", state, err)
	}
	if _, err := Select(state, activity, 10001027); !errors.Is(err, ErrRefused) {
		t.Fatalf("second pick = %v", err)
	}
}

func TestChangeClearsHeroAndKeepsProgress(t *testing.T) {
	state := State{HeroID: 10001012, DatingDay: 2, LastClaimDay: 41}
	next, err := Change(state)
	if err != nil || next.HeroID != 0 || next.DatingDay != 2 || next.LastClaimDay != 41 {
		t.Fatalf("change = %+v %v", next, err)
	}
	if _, err := Change(next); !errors.Is(err, ErrRefused) {
		t.Fatalf("change without hero = %v", err)
	}
}

func TestChangeRejectsRechooseAfterDaySeven(t *testing.T) {
	state := State{HeroID: 10001012, DatingDay: MaxDays, LastClaimDay: 47}
	if _, err := Change(state); !errors.Is(err, ErrRefused) {
		t.Fatalf("day 7 rechoose = %v", err)
	}
}

func TestClaimRequiresNextDayOncePerGameDay(t *testing.T) {
	activity := testActivity()
	state := State{HeroID: 10001012, DatingDay: 1, LastClaimDay: 40}
	row, next, err := Claim(state, activity, 2, 41)
	if err != nil || row.Day != 2 || next.DatingDay != 2 || next.LastClaimDay != 41 {
		t.Fatalf("claim = %+v %+v %v", row, next, err)
	}
	if _, _, err := Claim(next, activity, 3, 41); !errors.Is(err, ErrRefused) {
		t.Fatalf("same game day = %v", err)
	}
	if _, _, err := Claim(State{HeroID: 10001012, DatingDay: 1, LastClaimDay: 40}, activity, 3, 42); !errors.Is(err, ErrInvalid) {
		t.Fatalf("gap = %v", err)
	}
	if _, _, err := Claim(State{DatingDay: 1, LastClaimDay: 40}, activity, 2, 41); !errors.Is(err, ErrRefused) {
		t.Fatalf("no hero = %v", err)
	}
}

func TestDetailsReportsTodaysClaim(t *testing.T) {
	details, err := Details(State{HeroID: 10001012, DatingDay: 2, LastClaimDay: 41}, 41)
	if err != nil || details["is_login"] != int64(1) || details["dating_day"] != int64(2) {
		t.Fatalf("details = %#v %v", details, err)
	}
	details, err = Details(State{HeroID: 10001012, DatingDay: 2, LastClaimDay: 40}, 41)
	if err != nil || details["is_login"] != int64(0) {
		t.Fatalf("details = %#v %v", details, err)
	}
}
