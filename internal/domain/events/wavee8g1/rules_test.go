package wavee8g1

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestCompiledQuizTable(t *testing.T) {
	if len(quizAnswers) != 249 {
		t.Fatalf("quiz rows = %d, want 249", len(quizAnswers))
	}
	for id := int64(1); id <= 249; id++ {
		answer, known := QuizAnswerOf(id)
		if !known || answer != 1 {
			t.Fatalf("question %d answer = %d known=%v, want 1", id, answer, known)
		}
	}
	if _, known := QuizAnswerOf(0); known {
		t.Fatal("question 0 is in the table")
	}
	if _, known := QuizAnswerOf(250); known {
		t.Fatal("question 250 is in the table")
	}
}

func TestNormalizeWish(t *testing.T) {
	if _, err := NormalizeWish(strings.Repeat("祝", 50)); err != nil {
		t.Fatalf("50 runes refused: %v", err)
	}
	if _, err := NormalizeWish(strings.Repeat("祝", 51)); !errors.Is(err, ErrInvalid) {
		t.Fatalf("51 runes err = %v", err)
	}
	for _, raw := range []string{"", "   ", "a\nb", string([]byte{0xff})} {
		if _, err := NormalizeWish(raw); !errors.Is(err, ErrInvalid) {
			t.Fatalf("wish %q err = %v", raw, err)
		}
	}
}

func TestPrayerWindow(t *testing.T) {
	starts := time.Date(2026, 12, 5, 0, 0, 0, 0, time.UTC)
	if PrayerOpen(starts, starts.Add(time.Hour-time.Second)) {
		t.Fatal("claim opened before activity_pray_timespan")
	}
	if !PrayerOpen(starts, starts.Add(time.Hour)) {
		t.Fatal("claim closed at activity_pray_timespan")
	}
	if gift := PrayerGiftID(starts, starts.Add(time.Hour)); gift != OnlineGiftID {
		t.Fatalf("online gift = %d", gift)
	}
	if gift := PrayerGiftID(starts, starts.Add(2*time.Hour+time.Second)); gift != OfflineGiftID {
		t.Fatalf("offline gift = %d", gift)
	}
}

func TestQuizFlow(t *testing.T) {
	day := int64(20000)
	draw := func(string, uint64) uint64 { return 0 }
	state := NewQuizState(day)
	if state.LeftTimes != 1 || state.QuizCount != 0 {
		t.Fatalf("fresh state = %#v", state)
	}
	started, err := StartQuiz(state, day, draw)
	if err != nil {
		t.Fatal(err)
	}
	if started.QuizCount != 1 || started.LeftTimes != 0 || len(started.QuizIDs) != 5 {
		t.Fatalf("started = %#v", started)
	}
	if _, err := StartQuiz(started, day, draw); !errors.Is(err, ErrRefused) {
		t.Fatalf("restart err = %v", err)
	}
	seen := map[int64]bool{}
	for _, id := range started.QuizIDs {
		if seen[id] || id < 1 || id > 249 {
			t.Fatalf("question ids = %v", started.QuizIDs)
		}
		seen[id] = true
	}
	state = started
	for question := int64(1); question <= 5; question++ {
		next, replyCount, mana, err := AnswerQuiz(state, day, 1)
		if err != nil {
			t.Fatalf("answer %d: %v", question, err)
		}
		if question < 5 {
			if replyCount != question+1 || mana != 0 || next.QuizCount != question+1 {
				t.Fatalf("answer %d reply=%d mana=%d state=%#v", question, replyCount, mana, next)
			}
		} else {
			if replyCount != QuizFeedbackCount || mana != QuizManaLimit || next.QuizCount != 0 {
				t.Fatalf("last answer reply=%d mana=%d state=%#v", replyCount, mana, next)
			}
		}
		state = next
	}
	if _, _, _, err := AnswerQuiz(state, day, 1); !errors.Is(err, ErrRefused) {
		t.Fatalf("answer after finish err = %v", err)
	}
	if _, err := StartQuiz(state, day, draw); !errors.Is(err, ErrRefused) {
		t.Fatalf("second paper err = %v", err)
	}
	if nextDay := state.ForDay(day + 1); nextDay.LeftTimes != 1 || nextDay.QuizCount != 0 {
		t.Fatalf("next day state = %#v", nextDay)
	}
}

func TestQuizWrongAnswersEarnNothing(t *testing.T) {
	day := int64(20000)
	state, err := StartQuiz(NewQuizState(day), day, func(string, uint64) uint64 { return 0 })
	if err != nil {
		t.Fatal(err)
	}
	for question := int64(1); question <= 5; question++ {
		var mana int64
		state, _, mana, err = AnswerQuiz(state, day, 2)
		if err != nil {
			t.Fatal(err)
		}
		if question < 5 && mana != 0 {
			t.Fatalf("mana before the last answer = %d", mana)
		}
		if question == 5 && mana != 0 {
			t.Fatalf("five wrong answers earned %d mana", mana)
		}
	}
}

func TestDailyPartnersAreSixDistinctCvs(t *testing.T) {
	first := DailyPartners(77, 100001, 20000)
	if len(first) != 6 {
		t.Fatalf("partners = %v", first)
	}
	seen := map[string]bool{}
	for _, id := range first {
		cv, known := CvName(id)
		if !known || seen[cv] {
			t.Fatalf("partner %d cv %q known=%v distinct=%v", id, cv, known, !seen[cv])
		}
		seen[cv] = true
	}
	again := DailyPartners(77, 100001, 20000)
	for index := range first {
		if first[index] != again[index] {
			t.Fatalf("selection changed: %v != %v", first, again)
		}
	}
}

func TestValidateCvLinkAnswer(t *testing.T) {
	ids := DailyPartners(77, 100001, 20000)
	names := make([]string, len(ids))
	for index, id := range ids {
		names[index], _ = CvName(id)
	}
	state, err := ValidateCvLinkAnswer(77, 100001, 20000, ids, names)
	if err != nil {
		t.Fatal(err)
	}
	if state.Correct != 6 || !state.Answered(20000) || state.Record() == "" {
		t.Fatalf("state = %#v", state)
	}
	wrong := append([]string(nil), names...)
	wrong[0], wrong[1] = wrong[1], wrong[0]
	if wrong[0] == wrong[1] {
		t.Fatal("fixture names are equal")
	}
	state, err = ValidateCvLinkAnswer(77, 100001, 20000, ids, wrong)
	if err != nil || state.Correct != 4 {
		t.Fatalf("wrong swap = %#v err=%v", state, err)
	}
	if _, err := ValidateCvLinkAnswer(77, 100001, 20000, ids[:5], names[:5]); !errors.Is(err, ErrInvalid) {
		t.Fatalf("short answer err = %v", err)
	}
	other := DailyPartners(78, 100001, 20000)
	if _, err := ValidateCvLinkAnswer(77, 100001, 20000, other, names); !errors.Is(err, ErrRefused) {
		t.Fatalf("foreign ids err = %v", err)
	}
}
func TestDetailsShapes(t *testing.T) {
	blessing := NewYearBlessingDetails(true, false)
	if flagValue, ok := blessing["is_awarded"].(int64); !ok || flagValue != 1 {
		t.Fatalf("1085 is_awarded = %#v", blessing)
	}
	if flagValue, ok := blessing["is_send"].(int64); !ok || flagValue != 0 {
		t.Fatalf("1085 is_send = %#v", blessing)
	}
	quiz := QuizDetails(NewQuizState(20000), 20000)
	base, _ := quiz["base_info"].(map[string]any)
	if base == nil || base["left_times"] != int64(1) || base["quiz_count"] != int64(0) {
		t.Fatalf("1147 details = %#v", quiz)
	}
	cv := CvLinkDetails(77, 100001, 20000, CvLinkState{})
	base, _ = cv["base_info"].(map[string]any)
	ids, _ := base["daily_ids"].([]int64)
	if len(ids) != 6 || base["is_daily_answer"] != int64(0) {
		t.Fatalf("1170 details = %#v", cv)
	}
	if !strings.HasPrefix(cv["url"].(string), "http") || !strings.Contains(cv["url"].(string), "player_id=100001") {
		t.Fatalf("1170 url = %q", cv["url"])
	}
}
