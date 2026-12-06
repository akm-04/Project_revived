package sevenlogin

import (
	"errors"
	"testing"
)

func TestKiteRowsMatchActivityTable(t *testing.T) {
	rows := KiteRows()
	if len(rows) != 7 {
		t.Fatalf("rows = %d, want 7", len(rows))
	}
	for index, row := range rows {
		if row.ID != int64(index+1) || row.GiftID != 90006021+int64(index) {
			t.Fatalf("row %d = %+v", index, row)
		}
	}
	if row, found := KiteRowOf(7); !found || row.GiftID != 90006027 {
		t.Fatalf("KiteRowOf(7) = %+v found=%v", row, found)
	}
	if _, found := KiteRowOf(8); found {
		t.Fatal("KiteRowOf(8) exists")
	}
}

func TestKiteDetailsProjectsLoginAndClaimState(t *testing.T) {
	empty, err := KiteDetails(State{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if empty["award_count"] != int64(0) || empty["can_award"] != int64(0) || empty["is_awarded"] != int64(0) ||
		empty["is_awards"] != "0|0|0|0|0|0|0" {
		t.Fatalf("empty = %#v", empty)
	}
	first, err := KiteDetails(State{LoginDays: 3, LastLoginDay: 100}, []int64{1})
	if err != nil {
		t.Fatal(err)
	}
	if first["award_count"] != int64(1) || first["can_award"] != int64(1) || first["is_awarded"] != int64(0) ||
		first["is_awards"] != "1|0|0|0|0|0|0" {
		t.Fatalf("first = %#v", first)
	}
	done, err := KiteDetails(State{LoginDays: 3, LastLoginDay: 100}, []int64{1, 2, 3})
	if err != nil {
		t.Fatal(err)
	}
	if done["award_count"] != int64(3) || done["can_award"] != int64(0) || done["is_awarded"] != int64(1) ||
		done["is_awards"] != "1|1|1|0|0|0|0" {
		t.Fatalf("done = %#v", done)
	}
	if _, err := KiteDetails(State{LoginDays: 3, LastLoginDay: 100}, []int64{2}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("non-prefix claim err = %v", err)
	}
}

func TestKiteClaimRowFollowsLoginDays(t *testing.T) {
	if _, claimable, err := KiteClaimRow(State{}, nil); err != nil || claimable {
		t.Fatalf("no login days: claimable=%v err=%v", claimable, err)
	}
	row, claimable, err := KiteClaimRow(State{LoginDays: 2, LastLoginDay: 100}, []int64{1})
	if err != nil || !claimable || row != 2 {
		t.Fatalf("next row=%d claimable=%v err=%v", row, claimable, err)
	}
	if _, claimable, err := KiteClaimRow(State{LoginDays: 2, LastLoginDay: 100}, []int64{1, 2}); err != nil || claimable {
		t.Fatalf("all claimed: claimable=%v err=%v", claimable, err)
	}
}
