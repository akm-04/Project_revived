package growthfund

import (
	"errors"
	"testing"
	"time"
)

func TestRowsMatchActivityFundTable(t *testing.T) {
	rows := Rows()
	if len(rows) != 7 {
		t.Fatalf("rows = %d, want 7", len(rows))
	}
	wantLevels := []int64{15, 25, 35, 45, 55, 65, 75}
	for index, row := range rows {
		if row.ID != int64(index+1) || row.Level != wantLevels[index] || row.GiftID != 90001012+int64(index) {
			t.Fatalf("row %d = %+v", index, row)
		}
	}
	if row, found := RowOf(4); !found || row.Level != 45 || row.GiftID != 90001015 {
		t.Fatalf("RowOf(4) = %+v found=%v", row, found)
	}
	if _, found := RowOf(0); found {
		t.Fatal("RowOf(0) exists")
	}
	if _, found := RowOf(8); found {
		t.Fatal("RowOf(8) exists")
	}
}

func TestDetailsProjectsPurchaseAndClaimFlags(t *testing.T) {
	boughtAt := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	details, err := Details(State{IsBuy: true, BoughtAt: &boughtAt}, []int64{1, 3, 7})
	if err != nil {
		t.Fatal(err)
	}
	if details["is_buy"] != int64(1) || details["is_awards"] != "1|0|1|0|0|0|1" {
		t.Fatalf("details = %#v", details)
	}
	unbought, err := Details(NewState(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if unbought["is_buy"] != int64(0) || unbought["is_awards"] != "0|0|0|0|0|0|0" {
		t.Fatalf("unbought = %#v", unbought)
	}
	if _, err := Details(NewState(), []int64{8}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("claim 8 err = %v", err)
	}
}

func TestStateValidateRefusesDisagreement(t *testing.T) {
	boughtAt := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	if err := NewState().Validate(); err != nil {
		t.Fatal(err)
	}
	if err := (State{IsBuy: true, BoughtAt: &boughtAt}).Validate(); err != nil {
		t.Fatal(err)
	}
	if err := (State{BoughtAt: &boughtAt}).Validate(); !errors.Is(err, ErrInvalid) {
		t.Fatalf("unbought with time err = %v", err)
	}
	if err := (State{IsBuy: true}).Validate(); !errors.Is(err, ErrInvalid) {
		t.Fatalf("bought without time err = %v", err)
	}
}
