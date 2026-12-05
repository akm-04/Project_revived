package rechargeboard

import (
	"errors"
	"strconv"
	"testing"
	"time"

	"gxb.local/backend/v2/internal/content/builtin"
	"gxb.local/backend/v2/internal/domain/events"
	"gxb.local/backend/v2/internal/domain/modes"
	"gxb.local/backend/v2/internal/foundation/eventrechargeboard"
)

func board(t *testing.T, activityID int64) eventrechargeboard.Activity {
	t.Helper()
	catalog, err := builtin.Load()
	if err != nil {
		t.Fatal(err)
	}
	activity, found := catalog.EventRechargeboard.Catalog.Board(activityID)
	if !found {
		t.Fatalf("activity %d missing from the generated catalogue", activityID)
	}
	return activity
}

func rowOf(t *testing.T, activity eventrechargeboard.Activity, id int64) eventrechargeboard.Row {
	t.Helper()
	row, found := activity.RowOf(id)
	if !found {
		t.Fatalf("activity %d row %d missing", activity.ActivityID, id)
	}
	return row
}

func openFacts(day, level, charge int64) Facts {
	return Facts{ChargeCount: charge, Claimed: map[int64]bool{}, DayIndex: day, Level: level, LevelKnown: true, ClaimOpen: true}
}

func TestDetailsPetDayUsesDisplayPositions(t *testing.T) {
	activity := board(t, eventrechargeboard.PetDayActivityID)
	cases := []struct {
		name      string
		facts     Facts
		canAward  string
		isAwarded string
	}{
		{"day one unclaimed", openFacts(1, 10, 300), "1|0|0", "0|0|0"},
		{"day one below threshold", openFacts(1, 10, 299), "0|0|0", "0|0|0"},
		{"day two", openFacts(2, 10, 980), "0|1|0", "0|0|0"},
		{"day three sparse row", openFacts(3, 10, 300), "0|0|1", "0|0|0"},
		{"claimed sparse row", factsClaimed(openFacts(3, 10, 300), 8), "0|0|0", "0|0|1"},
		{"level below requirement", openFacts(1, 9, 300), "0|0|0", "0|0|0"},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			details := Details(activity, test.facts)
			if details["charge_count"] != test.facts.ChargeCount || details["award_ids"] != "1|2|8" {
				t.Fatalf("details = %#v", details)
			}
			if details["can_award"] != test.canAward || details["is_awarded"] != test.isAwarded {
				t.Fatalf("can_award/is_awarded = %#v/%#v, want %s/%s", details["can_award"], details["is_awarded"], test.canAward, test.isAwarded)
			}
		})
	}
}

func factsClaimed(facts Facts, rows ...int64) Facts {
	if facts.Claimed == nil {
		facts.Claimed = map[int64]bool{}
	}
	for _, row := range rows {
		facts.Claimed[row] = true
	}
	return facts
}

func TestDetailsDailyAndCumulativeBoards(t *testing.T) {
	daily := board(t, eventrechargeboard.NewDayChargeActivityID)
	dailyDetails := Details(daily, factsClaimed(openFacts(1, 10, 2000), 3, 6))
	if dailyDetails["charge_count"] != int64(2000) {
		t.Fatalf("1072 charge_count = %#v", dailyDetails["charge_count"])
	}
	if dailyDetails["is_awards"] != "0|0|1|0|0|1" {
		t.Fatalf("1072 is_awards = %#v, want six display slots", dailyDetails["is_awards"])
	}
	if _, nested := dailyDetails["is_awards"].(map[string]any); nested {
		t.Fatal("1072 is_awards must be a pipe string, not an object")
	}

	cumulative := board(t, eventrechargeboard.NewChargeActivityID)
	cumulativeDetails := Details(cumulative, factsClaimed(openFacts(1, 10, 13800), 1, 10))
	if cumulativeDetails["charge_count"] != int64(13800) {
		t.Fatalf("1073 charge_count = %#v", cumulativeDetails["charge_count"])
	}
	if cumulativeDetails["is_awards"] != "1|0|0|0|0|0|0|0|0|1" {
		t.Fatalf("1073 is_awards = %#v, want ten display slots", cumulativeDetails["is_awards"])
	}
}

func TestEligibleEnforcesDayLevelThresholdAndWindow(t *testing.T) {
	petDay := board(t, eventrechargeboard.PetDayActivityID)
	first := rowOf(t, petDay, 1)
	if err := Eligible(eventrechargeboard.PetDayActivityID, first, openFacts(2, 10, 1000)); !errors.Is(err, ErrRefused) {
		t.Fatalf("a day-1 row on day 2 err = %v, want refusal", err)
	}
	if err := Eligible(eventrechargeboard.PetDayActivityID, first, openFacts(1, 9, 1000)); !errors.Is(err, ErrRefused) {
		t.Fatalf("level 9 err = %v, want refusal", err)
	}
	if err := Eligible(eventrechargeboard.PetDayActivityID, first, openFacts(1, 10, 299)); !errors.Is(err, ErrRefused) {
		t.Fatalf("299 charge err = %v, want refusal", err)
	}
	if err := Eligible(eventrechargeboard.PetDayActivityID, first, openFacts(1, 10, 300)); err != nil {
		t.Fatalf("day one at threshold refused: %v", err)
	}
	closed := openFacts(1, 10, 300)
	closed.ClaimOpen = false
	if err := Eligible(eventrechargeboard.PetDayActivityID, first, closed); !errors.Is(err, ErrRefused) {
		t.Fatalf("a closed occurrence err = %v, want refusal", err)
	}

	daily := board(t, eventrechargeboard.NewDayChargeActivityID)
	dailyFirst := rowOf(t, daily, 1)
	if err := Eligible(eventrechargeboard.NewDayChargeActivityID, dailyFirst, openFacts(5, 10, 99)); !errors.Is(err, ErrRefused) {
		t.Fatalf("1072 below threshold err = %v, want refusal", err)
	}
	if err := Eligible(eventrechargeboard.NewDayChargeActivityID, dailyFirst, openFacts(5, 10, 100)); err != nil {
		t.Fatalf("1072 at threshold on any occurrence day refused: %v", err)
	}

	cumulative := board(t, eventrechargeboard.NewChargeActivityID)
	last := rowOf(t, cumulative, 10)
	if err := Eligible(eventrechargeboard.NewChargeActivityID, last, openFacts(1, 10, 13799)); !errors.Is(err, ErrRefused) {
		t.Fatalf("1073 below threshold err = %v, want refusal", err)
	}
	if err := Eligible(eventrechargeboard.NewChargeActivityID, last, openFacts(1, 10, 13800)); err != nil {
		t.Fatalf("1073 at its last threshold refused: %v", err)
	}
}

func TestPeriodAndOccurrenceDayAnchor(t *testing.T) {
	start := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	dayStart := modes.DayBegins(modes.Day(start))
	anchored := start
	if dayStart.After(anchored) {
		anchored = dayStart.Add(2 * time.Hour)
	}
	if got := DayIndex(anchored, anchored); got != 1 {
		t.Fatalf("day of the occurrence start = %d, want 1", got)
	}
	if got := DayIndex(anchored, anchored.Add(24*time.Hour)); got != 2 {
		t.Fatalf("next game day = %d, want 2", got)
	}
	if got := Period(eventrechargeboard.PetDayActivityID, anchored); got != PermanentPeriod {
		t.Fatalf("1058 period = %q", got)
	}
	if got := Period(eventrechargeboard.NewChargeActivityID, anchored); got != PermanentPeriod {
		t.Fatalf("1073 period = %q", got)
	}
	wantDay := "day:" + formatInt(modes.Day(anchored))
	if got := Period(eventrechargeboard.NewDayChargeActivityID, anchored); got != wantDay {
		t.Fatalf("1072 period = %q, want %q", got, wantDay)
	}

	occurrence := events.Occurrence{StartsAt: anchored}
	from, to := ChargeWindow(eventrechargeboard.PetDayActivityID, occurrence, anchored.Add(time.Hour))
	if !from.Equal(anchored) || !to.Equal(anchored.Add(time.Hour)) {
		t.Fatalf("day-one window = %s..%s, want the occurrence-clipped day", from, to)
	}
	nextDay := anchored.Add(24 * time.Hour)
	from, _ = ChargeWindow(eventrechargeboard.PetDayActivityID, occurrence, nextDay)
	if !from.Equal(modes.DayBegins(modes.Day(nextDay))) {
		t.Fatalf("day-two window starts %s, want its game-day boundary", from)
	}
	from, to = ChargeWindow(eventrechargeboard.NewChargeActivityID, occurrence, nextDay)
	if !from.Equal(anchored) || !to.Equal(nextDay) {
		t.Fatalf("1073 window = %s..%s, want the whole occurrence", from, to)
	}
	end := anchored.Add(2 * time.Hour)
	bounded := events.Occurrence{StartsAt: anchored, EndsAt: &end}
	if _, to = ChargeWindow(eventrechargeboard.NewChargeActivityID, bounded, anchored.Add(5*time.Hour)); !to.Equal(end) {
		t.Fatalf("the occurrence end must bound the charge read: %s", to)
	}
	if ClaimOpen(bounded, end) || !ClaimOpen(bounded, end.Add(-time.Second)) {
		t.Fatal("D5: claims close at the occurrence end")
	}
}

func TestChoiceAndRewardLines(t *testing.T) {
	cumulative := board(t, eventrechargeboard.NewChargeActivityID)
	first := rowOf(t, cumulative, 1)
	if len(first.Choices) != 10 {
		t.Fatalf("1073 row 1 has %d choices, want 10", len(first.Choices))
	}
	if _, err := Choice(first, 10); err != nil {
		t.Fatalf("choice 10 refused: %v", err)
	}
	for _, position := range []int{0, 11} {
		if _, err := Choice(first, position); !errors.Is(err, ErrInvalid) {
			t.Fatalf("choice %d err = %v, want invalid", position, err)
		}
	}
	single := rowOf(t, cumulative, 2)
	if _, err := Choice(single, 2); !errors.Is(err, ErrInvalid) {
		t.Fatal("a one-choice row must refuse choice 2")
	}
	choice, err := Choice(first, 1)
	if err != nil {
		t.Fatal(err)
	}
	lines := RewardLines(choice)
	if len(lines) != 3 || lines[0].Kind != events.RewardKindHero || lines[1].Kind != events.RewardKindItem || lines[2].Kind != events.RewardKindCurrency || lines[2].ResourceKey != "mana" {
		t.Fatalf("reward lines = %#v", lines)
	}
}

func formatInt(value int64) string {
	return strconv.FormatInt(value, 10)
}
