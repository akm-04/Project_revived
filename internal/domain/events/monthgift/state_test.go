package monthgift

import (
	"errors"
	"testing"
	"time"
)

func TestRowsMatchActivityMonthGiftTable(t *testing.T) {
	rows := Rows()
	if len(rows) != int(RowCount) {
		t.Fatalf("rows = %d, want %d", len(rows), RowCount)
	}
	for index, row := range rows {
		if row.ID != int64(index+1) || row.GiftID != 90001768+int64(index) {
			t.Fatalf("row %d = %+v", index, row)
		}
	}
	if row, found := RowOf(5); !found || row.GiftID != 90001772 {
		t.Fatalf("RowOf(5) = %+v found=%v", row, found)
	}
	if _, found := RowOf(0); found {
		t.Fatal("RowOf(0) exists")
	}
	if _, found := RowOf(6); found {
		t.Fatal("RowOf(6) exists")
	}
}

func TestTierAtBucketsWeeklyAndRefusesOutsideWindow(t *testing.T) {
	start := time.Date(2026, 12, 1, 5, 0, 0, 0, time.UTC)
	end := start.Add(30 * 24 * time.Hour)
	cases := []struct {
		name string
		at   time.Time
		want int64
		err  error
	}{
		{name: "start", at: start, want: 1},
		{name: "last second of week one", at: start.Add(604799 * time.Second), want: 1},
		{name: "first second of week two", at: start.Add(604800 * time.Second), want: 2},
		{name: "week five start", at: start.Add(28 * 24 * time.Hour), want: 5},
		{name: "end instant", at: end, want: 5},
		{name: "before start", at: start.Add(-time.Second), err: ErrRefused},
		{name: "after end", at: end.Add(time.Second), err: ErrRefused},
	}
	for _, test := range cases {
		tier, err := TierAt(test.at, start, &end)
		if test.err != nil {
			if !errors.Is(err, test.err) {
				t.Fatalf("%s: err = %v, want %v", test.name, err, test.err)
			}
			continue
		}
		if err != nil || tier != test.want {
			t.Fatalf("%s: tier = %d err = %v, want %d", test.name, tier, err, test.want)
		}
	}
	if _, err := TierAt(time.Time{}, start, &end); !errors.Is(err, ErrInvalid) {
		t.Fatalf("zero at err = %v, want %v", err, ErrInvalid)
	}
	if _, err := TierAt(start, time.Time{}, &end); !errors.Is(err, ErrInvalid) {
		t.Fatalf("zero start err = %v, want %v", err, ErrInvalid)
	}
	if _, err := TierAt(start, start, nil); err != nil {
		t.Fatalf("permanent occurrence: %v", err)
	}
	if _, err := TierAt(start.Add(35*24*time.Hour), start, nil); !errors.Is(err, ErrRefused) {
		t.Fatalf("week six err = %v", err)
	}
}

func TestCheckClaimRefusesMissingRows(t *testing.T) {
	if err := CheckClaim(1, true, nil); err != nil {
		t.Fatalf("eligible claim: %v", err)
	}
	if err := CheckClaim(6, true, nil); !errors.Is(err, ErrRefused) {
		t.Fatalf("tier six err = %v", err)
	}
	if err := CheckClaim(2, false, nil); !errors.Is(err, ErrRefused) {
		t.Fatalf("unbought err = %v", err)
	}
	if err := CheckClaim(3, true, []int64{1, 3}); !errors.Is(err, ErrRefused) {
		t.Fatalf("duplicate week err = %v", err)
	}
}

func TestDetailsProjectsPurchaseAndWeeks(t *testing.T) {
	details, err := Details(true, []int64{1, 3, 5})
	if err != nil {
		t.Fatal(err)
	}
	flags, ok := details["is_award"].([]int64)
	if !ok || len(flags) != 5 || details["is_buy"] != int64(1) {
		t.Fatalf("details = %#v", details)
	}
	want := []int64{1, 0, 1, 0, 1}
	for index := range want {
		if flags[index] != want[index] {
			t.Fatalf("flags = %v, want %v", flags, want)
		}
	}
	unbought, err := Details(false, nil)
	if err != nil {
		t.Fatal(err)
	}
	if unbought["is_buy"] != int64(0) {
		t.Fatalf("unbought = %#v", unbought)
	}
	if _, err := Details(false, []int64{6}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("claimed tier six err = %v", err)
	}
}
