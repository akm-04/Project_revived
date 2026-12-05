package stoneexchange

import (
	"errors"
	"testing"
)

func TestRowsMatchActivityDeExchange(t *testing.T) {
	want := []Row{
		{ID: 1, PartnerID: 10001001, Limit: 20},
		{ID: 2, PartnerID: 10001002, Limit: 3},
		{ID: 3, PartnerID: 10001003, Limit: 1, IsSX: true},
		{ID: 4, PartnerID: 10001004, Limit: 3, IsSX: true},
		{ID: 5, PartnerID: 10001005, Limit: 3},
		{ID: 6, PartnerID: 10001006, Limit: 3},
		{ID: 7, PartnerID: 10001007, Limit: 3},
		{ID: 8, PartnerID: 10001008, Limit: 3},
	}
	got := Rows()
	if len(got) != RowCount {
		t.Fatalf("rows = %d", len(got))
	}
	for index, expected := range want {
		if got[index] != expected {
			t.Fatalf("row %d = %+v, want %+v", index, got[index], expected)
		}
		if row, found := RowOf(expected.ID); !found || row != expected {
			t.Fatalf("RowOf(%d) = %+v %v", expected.ID, row, found)
		}
	}
	if _, found := RowOf(9); found {
		t.Fatal("row 9 exists")
	}
	if TicketID(want[0]) != NormalTicketID || TicketID(want[2]) != SXTicketID {
		t.Fatalf("tickets = %d %d", TicketID(want[0]), TicketID(want[2]))
	}
}

func TestPeriodAndCounts(t *testing.T) {
	if period := BuyPeriod(3); period != "ex:3" {
		t.Fatalf("period = %q", period)
	}
	counts := Counts([]Record{
		{Tier: 1, Period: BuyPeriod(1)},
		{Tier: 1, Period: BuyPeriod(2)},
		{Tier: 1, Period: BuyPeriod(3)},
		{Tier: 1, Period: BuyPeriod(4)},
		{Tier: 1, Period: BuyPeriod(5)},
		{Tier: 3, Period: BuyPeriod(1)},
		{Tier: 9, Period: BuyPeriod(1)},
		{Tier: 2, Period: "permanent"},
	})
	if counts[0] != 5 || counts[2] != 1 || counts[1] != 0 {
		t.Fatalf("counts = %v", counts)
	}
}

func TestValidateBuy(t *testing.T) {
	row, _ := RowOf(2)
	if err := ValidateBuy(row, 0, 0); !errors.Is(err, ErrRefused) {
		t.Fatalf("zero = %v", err)
	}
	if err := ValidateBuy(row, 4, 0); !errors.Is(err, ErrRefused) {
		t.Fatalf("over limit = %v", err)
	}
	if err := ValidateBuy(row, 2, 2); !errors.Is(err, ErrRefused) {
		t.Fatalf("bought = %v", err)
	}
	if err := ValidateBuy(row, 2, 1); err != nil {
		t.Fatal(err)
	}
	if err := ValidateBuy(row, 2, 0); err != nil {
		t.Fatal(err)
	}
}

func TestDetailsShape(t *testing.T) {
	counts := make([]int64, RowCount)
	counts[0] = 5
	counts[2] = 1
	details, err := Details(counts)
	if err != nil {
		t.Fatal(err)
	}
	buyTimes, ok := details["buy_times"].([]int64)
	if !ok || len(buyTimes) != RowCount || buyTimes[0] != 5 || buyTimes[2] != 1 {
		t.Fatalf("buy_times = %#v", details["buy_times"])
	}
	if _, err := Details(counts[:3]); err == nil {
		t.Fatal("short counts accepted")
	}
}
