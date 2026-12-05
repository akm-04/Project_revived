package pointexchange

import (
	"errors"
	"testing"
	"time"
)

func TestRowsMatchActivityIntegral(t *testing.T) {
	want := []ExchangeRow{
		{ID: 10001, GiftID: 90003004, PointCost: 25, ExchangeLimit: 1, BeginDay: 7},
		{ID: 10002, GiftID: 90003007, PointCost: 35, ExchangeLimit: 1, BeginDay: 3},
		{ID: 10003, GiftID: 90003002, PointCost: 5},
		{ID: 10004, GiftID: 90003005, PointCost: 10},
		{ID: 10005, GiftID: 90003001, PointCost: 15},
		{ID: 10006, GiftID: 90003003, PointCost: 15},
		{ID: 10007, GiftID: 90003006, PointCost: 15},
	}
	rows := Rows()
	if len(rows) != ExchangeRowCount {
		t.Fatalf("rows = %d", len(rows))
	}
	for index, expected := range want {
		if rows[index] != expected {
			t.Fatalf("row %d = %+v, want %+v", index, rows[index], expected)
		}
		if got, found := RowOf(expected.ID); !found || got != expected {
			t.Fatalf("RowOf(%d) = %+v %v", expected.ID, got, found)
		}
	}
	if _, found := RowOf(10008); found {
		t.Fatal("row 10008 exists")
	}
	if gifts := GiftIDs(); len(gifts) != ExchangeRowCount || gifts[0] != 90003004 {
		t.Fatalf("gifts = %v", gifts)
	}
}

func TestMissionsMatchActivityMission(t *testing.T) {
	want := []MissionRow{
		{ID: 10001, Target: 1, Points: 5},
		{ID: 10002, Target: 2, Points: 5},
		{ID: 10003, Target: 3, Points: 5},
		{ID: 10004, Target: 3, Points: 5},
		{ID: 10005, Target: 1, Points: 5},
	}
	got := Missions()
	if len(got) != MissionRowCount {
		t.Fatalf("missions = %d", len(got))
	}
	for index, expected := range want {
		if got[index] != expected {
			t.Fatalf("mission %d = %+v, want %+v", index, got[index], expected)
		}
	}
	if ids := MissionIDs(); len(ids) != MissionRowCount || ids[0] != 10001 || ids[4] != 10005 {
		t.Fatalf("ids = %v", ids)
	}
}

func TestDayCountAndWindow(t *testing.T) {
	gmt8 := time.FixedZone("GMT+8", 8*3600)
	starts := time.Date(2026, 12, 1, 5, 0, 0, 0, gmt8)
	if day := DayCount(starts, starts.Add(30*time.Minute)); day != 1 {
		t.Fatalf("day = %d", day)
	}
	if day := DayCount(starts, starts.Add(8*24*time.Hour)); day != 9 {
		t.Fatalf("day = %d", day)
	}
	from, to := DayWindow(starts, 1)
	if !from.Equal(starts) || !to.Equal(starts.Add(24*time.Hour)) {
		t.Fatalf("window = %v..%v", from, to)
	}
	from, to = DayWindow(starts, 2)
	if !from.Equal(starts.Add(24*time.Hour)) || !to.Equal(starts.Add(48*time.Hour)) {
		t.Fatalf("window 2 = %v..%v", from, to)
	}
}

func TestEarnedPointsUsesCompletedMissions(t *testing.T) {
	day := func(values ...int64) []int64 { return values }
	if points := DailyPoints(CompletedMissions(day(1, 2, 3, 3, 1))); points != MaxDailyPoints {
		t.Fatalf("full day = %d", points)
	}
	perDay := [][]int64{
		day(1, 2, 3, 3, 1),
		day(1, 1, 0, 0, 1),
	}
	if earned := EarnedPoints(perDay); earned != 25+10 {
		t.Fatalf("earned = %d", earned)
	}
	tooMany := make([][]int64, EarnDays+3)
	for index := range tooMany {
		tooMany[index] = day(1, 2, 3, 3, 1)
	}
	if earned := EarnedPoints(tooMany); earned != MaxDailyPoints*EarnDays {
		t.Fatalf("beyond day 7 = %d", earned)
	}
}

func TestExchangeCountsAndSpentPoints(t *testing.T) {
	records := []Record{
		{Tier: 10001, Period: ExchangePeriod(1)},
		{Tier: 10003, Period: ExchangePeriod(1)},
		{Tier: 10003, Period: ExchangePeriod(2)},
		{Tier: 10003, Period: "permanent"},
	}
	counts := ExchangeCounts(records)
	if counts[0] != 1 || counts[2] != 2 || counts[1] != 0 {
		t.Fatalf("counts = %v", counts)
	}
	if spent := SpentPoints(records); spent != 25+5+5 {
		t.Fatalf("spent = %d", spent)
	}
}

func TestCheckExchange(t *testing.T) {
	row, _ := RowOf(10002)
	if err := CheckExchange(row, 2, 0, 35); !errors.Is(err, ErrRefused) {
		t.Fatalf("day = %v", err)
	}
	if err := CheckExchange(row, 3, 1, 35); !errors.Is(err, ErrRefused) {
		t.Fatalf("limit = %v", err)
	}
	if err := CheckExchange(row, 3, 0, 34); !errors.Is(err, ErrInsufficientPoints) {
		t.Fatalf("points = %v", err)
	}
	if err := CheckExchange(row, 3, 0, 35); err != nil {
		t.Fatal(err)
	}
}

func TestDetailsShape(t *testing.T) {
	exchanges := make([]int64, ExchangeRowCount)
	exchanges[0] = 1
	missions := make([]int64, MissionRowCount)
	missions[1] = 2
	details, err := Details(4, 5, 20, 1700000000, exchanges, missions)
	if err != nil {
		t.Fatal(err)
	}
	if details["day_count"] != int64(4) || details["daily_integral"] != int64(5) || details["integral"] != int64(20) {
		t.Fatalf("details = %#v", details)
	}
	if details["end_time"] != int64(1700000000) {
		t.Fatalf("end_time = %#v", details["end_time"])
	}
	awards, ok := details["award_ids"].([]int64)
	if !ok || len(awards) != ExchangeRowCount || awards[0] != 10001 || awards[6] != 10007 {
		t.Fatalf("award_ids = %#v", details["award_ids"])
	}
	if got := details["exchange_nums"].([]int64); got[0] != 1 {
		t.Fatalf("exchange_nums = %v", got)
	}
	if got := details["mission_ids"].([]int64); len(got) != MissionRowCount || got[2] != 10003 {
		t.Fatalf("mission_ids = %v", got)
	}
	if got := details["mission_nums"].([]int64); got[1] != 2 {
		t.Fatalf("mission_nums = %v", got)
	}
	if _, err := Details(1, 0, 0, 1, exchanges[:2], missions); err == nil {
		t.Fatal("short vectors accepted")
	}
}
