package recharge

import (
	"strconv"
	"testing"
	"time"

	"gxb.local/backend/v2/internal/content/builtin"
	"gxb.local/backend/v2/internal/domain/modes"
	"gxb.local/backend/v2/internal/foundation/eventrecharge"
)

func board(t *testing.T, activityID int64) eventrecharge.Activity {
	t.Helper()
	catalog, err := builtin.Load()
	if err != nil {
		t.Fatal(err)
	}
	activity, found := catalog.EventRecharge.Catalog.Board(activityID)
	if !found {
		t.Fatalf("activity %d missing from the generated catalogue", activityID)
	}
	return activity
}

func TestDetailsMizhuListsEveryRow(t *testing.T) {
	activity := board(t, eventrecharge.MizhuActivityID)
	details := Details(activity, Facts{
		PersonalCharge:  1500,
		ServerCharge:    100000,
		ClaimedPersonal: map[int64]bool{1001: true},
	})
	want := map[string]any{
		"charge_count":       int64(1500),
		"whole_charge_count": int64(100000),
		"self_awarded": map[string]any{
			"1001": int64(1), "1002": int64(0), "1003": int64(0), "1004": int64(0), "1005": int64(0), "1006": int64(0), "1007": int64(0),
		},
		"whole_awarded": map[string]any{
			"1008": int64(0), "1009": int64(0), "1010": int64(0), "1011": int64(0), "1012": int64(0), "1013": int64(0),
		},
	}
	assertDetails(t, details, want)
}

func TestDetailsGoddessListsEveryRow(t *testing.T) {
	activity := board(t, eventrecharge.GoddessActivityID)
	details := Details(activity, Facts{
		PersonalCharge:  3500,
		TotalPoint:      11,
		ClaimedPersonal: map[int64]bool{1002: true},
		ClaimedWhole:    map[int64]bool{1010: true},
	})
	want := map[string]any{
		"total_point":        int64(11),
		"daily_charge_count": int64(3500),
		"daily_awarded": map[string]any{
			"1001": int64(0), "1002": int64(1), "1003": int64(0), "1004": int64(0), "1005": int64(0),
		},
		"whole_awarded": map[string]any{
			"1006": int64(0), "1007": int64(0), "1008": int64(0), "1009": int64(0), "1010": int64(1), "1011": int64(0), "1012": int64(0), "1013": int64(0), "1014": int64(0),
		},
	}
	assertDetails(t, details, want)
}

func assertDetails(t *testing.T, got, want map[string]any) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("details keys = %d, want %d: %#v", len(got), len(want), got)
	}
	for key, expected := range want {
		switch typed := expected.(type) {
		case map[string]any:
			actual, ok := got[key].(map[string]any)
			if !ok || len(actual) != len(typed) {
				t.Fatalf("%s = %#v, want %d ids", key, got[key], len(typed))
			}
			for id, value := range typed {
				if actual[id] != value {
					t.Fatalf("%s[%s] = %v, want %v", key, id, actual[id], value)
				}
			}
		default:
			if got[key] != expected {
				t.Fatalf("%s = %#v, want %#v", key, got[key], expected)
			}
		}
	}
}

func rowOf(t *testing.T, activity eventrecharge.Activity, id int64) eventrecharge.Row {
	t.Helper()
	row, found := activity.RowOf(id)
	if !found {
		t.Fatalf("row %d missing", id)
	}
	return row
}

func TestEligibleMizhuPersonalGate(t *testing.T) {
	activity := board(t, eventrecharge.MizhuActivityID)
	personal := rowOf(t, activity, 1002)
	if err := Eligible(eventrecharge.MizhuActivityID, personal, Facts{PersonalCharge: 999}); err == nil {
		t.Fatal("a personal tier below its threshold must be refused")
	}
	if err := Eligible(eventrecharge.MizhuActivityID, personal, Facts{PersonalCharge: 1000}); err != nil {
		t.Fatalf("personal tier at threshold refused: %v", err)
	}
	whole := rowOf(t, activity, 1008)
	if err := Eligible(eventrecharge.MizhuActivityID, whole, Facts{PersonalCharge: 0, ServerCharge: 1_000_000}); err == nil {
		t.Fatal("a server tier without any personal recharge must be refused")
	}
	if err := Eligible(eventrecharge.MizhuActivityID, whole, Facts{PersonalCharge: 1, ServerCharge: 99_999}); err == nil {
		t.Fatal("a server tier below the server threshold must be refused")
	}
	if err := Eligible(eventrecharge.MizhuActivityID, whole, Facts{PersonalCharge: 1, ServerCharge: 100_000}); err != nil {
		t.Fatalf("server tier at threshold refused: %v", err)
	}
}

func TestEligibleGoddessTabs(t *testing.T) {
	activity := board(t, eventrecharge.GoddessActivityID)
	daily := rowOf(t, activity, 1005)
	if err := Eligible(eventrecharge.GoddessActivityID, daily, Facts{PersonalCharge: 3499}); err == nil {
		t.Fatal("a daily tier below its diamond threshold must be refused")
	}
	if err := Eligible(eventrecharge.GoddessActivityID, daily, Facts{PersonalCharge: 3500}); err != nil {
		t.Fatalf("daily tier at threshold refused: %v", err)
	}
	total := rowOf(t, activity, 1014)
	if err := Eligible(eventrecharge.GoddessActivityID, total, Facts{TotalPoint: 77}); err == nil {
		t.Fatal("a total tier below its point threshold must be refused")
	}
	if err := Eligible(eventrecharge.GoddessActivityID, total, Facts{TotalPoint: 78}); err != nil {
		t.Fatalf("total tier at threshold refused: %v", err)
	}
}

func TestPointTotalSumsEachDayTierOnce(t *testing.T) {
	activity := board(t, eventrecharge.GoddessActivityID)
	if got := PointTotal(activity, []int64{0, 500, 3500}); got != 3+26 {
		t.Fatalf("point total = %d, want 29 (0 + 1+2 + 1+2+5+8+10)", got)
	}
	if got := PointTotal(activity, []int64{1000, 1000}); got != 16 {
		t.Fatalf("point total = %d, want 16", got)
	}
	if got := PointTotal(activity, nil); got != 0 {
		t.Fatalf("empty window point total = %d", got)
	}
}

func TestDayWindowsFollowTheGameDayBoundary(t *testing.T) {
	// 05:00 GMT+8 is 21:00 UTC of the previous day.
	dayBegin := time.Date(2026, 11, 1, 21, 0, 0, 0, time.UTC)
	before := dayBegin.Add(-time.Minute)
	after := dayBegin.Add(time.Minute)

	windows, err := DayWindows(before, after)
	if err != nil {
		t.Fatal(err)
	}
	if len(windows) != 2 {
		t.Fatalf("a window across 05:00 GMT+8 = %d days, want 2: %#v", len(windows), windows)
	}
	if !windows[0].From.Equal(before) || !windows[0].To.Equal(dayBegin) {
		t.Fatalf("first day range = %#v", windows[0])
	}
	if !windows[1].From.Equal(dayBegin) || !windows[1].To.Equal(after) {
		t.Fatalf("second day range = %#v", windows[1])
	}

	oneDay, err := DayWindows(dayBegin, dayBegin.Add(24*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if len(oneDay) != 1 || !oneDay[0].From.Equal(dayBegin) || !oneDay[0].To.Equal(dayBegin.Add(24*time.Hour)) {
		t.Fatalf("a window ending exactly on the next boundary = %#v", oneDay)
	}

	wide, err := DayWindows(dayBegin.Add(-35*24*time.Hour), dayBegin)
	if err != nil {
		t.Fatal(err)
	}
	if len(wide) != 35 {
		t.Fatalf("a 35-day window must keep every day, got %d", len(wide))
	}
	if !wide[0].From.Equal(dayBegin.Add(-35*24*time.Hour)) || !wide[len(wide)-1].To.Equal(dayBegin) {
		t.Fatalf("the 35-day window spans %v..%v", wide[0], wide[len(wide)-1])
	}
}

func TestPeriodsAndClaimWindow(t *testing.T) {
	at := time.Date(2026, 11, 1, 21, 30, 0, 0, time.UTC)
	wantDay := "day:" + strconv.FormatInt(modes.Day(at), 10)
	if got := Period(eventrecharge.GoddessActivityID, eventrecharge.TypePersonal, at); got != wantDay {
		t.Fatalf("daily period = %q, want %q", got, wantDay)
	}
	if got := Period(eventrecharge.GoddessActivityID, eventrecharge.TypeWhole, at); got != PermanentPeriod {
		t.Fatalf("total period = %q", got)
	}
	if got := Period(eventrecharge.MizhuActivityID, eventrecharge.TypeWhole, at); got != PermanentPeriod {
		t.Fatalf("mizhu period = %q", got)
	}
	if ClaimWindowOpen(eventrecharge.GoddessActivityID, false, true) {
		t.Fatal("1103 must not accept a claim in the claim window")
	}
	if !ClaimWindowOpen(eventrecharge.GoddessActivityID, true, true) {
		t.Fatal("1103 must accept a running claim")
	}
	if !ClaimWindowOpen(eventrecharge.MizhuActivityID, false, true) {
		t.Fatal("1102 must accept the 24 h claim grace day")
	}
	if ClaimWindowOpen(eventrecharge.MizhuActivityID, false, false) {
		t.Fatal("1102 must refuse after claim_until")
	}
}
