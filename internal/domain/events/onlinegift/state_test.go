package onlinegift

import (
	"errors"
	"testing"
	"time"
)

func TestRowsMatchActivityOnlineTable(t *testing.T) {
	rows := Rows()
	if len(rows) != 4 {
		t.Fatalf("rows = %d, want 4", len(rows))
	}
	wantSeconds := []int64{300, 900, 2400, 5400}
	for index, row := range rows {
		if row.Index != int64(index+1) || row.Seconds != wantSeconds[index] || row.GiftID != 90001063+int64(index) {
			t.Fatalf("row %d = %+v", index, row)
		}
	}
	if row, found := RowOfGift(90001065); !found || row.Index != 3 || row.Seconds != 2400 {
		t.Fatalf("RowOfGift = %+v found=%v", row, found)
	}
	if _, found := RowOfGift(90001067); found {
		t.Fatal("unknown gift exists")
	}
}

func TestInitialDetailsStartAtOccurrence(t *testing.T) {
	startsAt := time.Date(2026, 12, 5, 5, 0, 0, 0, time.UTC)
	now := startsAt.Add(42 * time.Second)
	details, err := Details(Initial(startsAt), now)
	if err != nil {
		t.Fatal(err)
	}
	if details["gift_times"] != int64(0) || details["award_time"] != startsAt.Unix() || details["server_time"] != now.Unix() {
		t.Fatalf("details = %#v", details)
	}
}

func TestClaimRequiresNextTierAndElapsedTime(t *testing.T) {
	startsAt := time.Date(2026, 12, 5, 5, 0, 0, 0, time.UTC)
	state := Initial(startsAt)
	if _, _, err := Claim(state, 90001064, startsAt.Add(time.Hour)); !errors.Is(err, ErrRefused) {
		t.Fatalf("second gift first err = %v", err)
	}
	if _, _, err := Claim(state, 90001063, startsAt.Add(299*time.Second)); !errors.Is(err, ErrRefused) {
		t.Fatalf("early claim err = %v", err)
	}
	row, next, err := Claim(state, 90001063, startsAt.Add(300*time.Second))
	if err != nil || row.Index != 1 || next.GiftTimes != 1 || !next.AwardTime.Equal(startsAt.Add(300*time.Second)) {
		t.Fatalf("first claim = %+v %+v %v", row, next, err)
	}
	if _, _, err := Claim(next, 90001063, startsAt.Add(700*time.Second)); !errors.Is(err, ErrRefused) {
		t.Fatalf("repeat gift err = %v", err)
	}
	_, second, err := Claim(next, 90001064, startsAt.Add(300*time.Second+900*time.Second))
	if err != nil || second.GiftTimes != 2 {
		t.Fatalf("second claim = %+v %v", second, err)
	}
	if _, _, err := Claim(second, 90001066, startsAt.Add(time.Hour)); !errors.Is(err, ErrRefused) {
		t.Fatalf("out of order gift err = %v", err)
	}
	_, third, err := Claim(second, 90001065, second.AwardTime.Add(2400*time.Second))
	if err != nil || third.GiftTimes != 3 {
		t.Fatalf("third claim = %+v %v", third, err)
	}
	_, fourth, err := Claim(third, 90001066, third.AwardTime.Add(5400*time.Second))
	if err != nil || fourth.GiftTimes != 4 {
		t.Fatalf("fourth claim = %+v %v", fourth, err)
	}
	if _, _, err := Claim(fourth, 90001066, fourth.AwardTime.Add(5400*time.Second)); !errors.Is(err, ErrRefused) {
		t.Fatalf("fifth claim err = %v", err)
	}
}

// TestClaimComparesWholeUnixSeconds pins the client's integer comparison: the
// server floors both times to Unix seconds (Activity1029.lua:97), so a stored
// award time with a sub-second part still frees the row on the exact second.
func TestClaimComparesWholeUnixSeconds(t *testing.T) {
	base := time.Date(2026, 12, 5, 5, 0, 0, 0, time.UTC)
	state := State{GiftTimes: 0, AwardTime: base.Add(900 * time.Millisecond)}
	if _, _, err := Claim(state, 90001063, base.Add(300*time.Second)); err != nil {
		t.Fatalf("claim on the exact second = %v", err)
	}
	if _, _, err := Claim(state, 90001063, base.Add(299*time.Second+999*time.Millisecond)); !errors.Is(err, ErrRefused) {
		t.Fatalf("claim one millisecond early = %v", err)
	}
	if _, _, err := Claim(state, 90001063, base.Add(299*time.Second)); !errors.Is(err, ErrRefused) {
		t.Fatalf("claim one second early = %v", err)
	}
}

func TestStateValidateRefusesOutOfRange(t *testing.T) {
	at := time.Date(2026, 12, 5, 5, 0, 0, 0, time.UTC)
	if err := Initial(at).Validate(); err != nil {
		t.Fatal(err)
	}
	if err := (State{GiftTimes: 5, AwardTime: at}).Validate(); !errors.Is(err, ErrInvalid) {
		t.Fatalf("gift times 5 err = %v", err)
	}
	if err := (State{GiftTimes: 1}).Validate(); !errors.Is(err, ErrInvalid) {
		t.Fatalf("missing timer err = %v", err)
	}
}
