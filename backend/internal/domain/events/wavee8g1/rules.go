// Package wavee8g1 holds the pure rules of three commerce-independent dated
// activities: 1085 New Year Blessing (跨年祈願送祝福), 1147 Cao Zhi's Exam Paper
// (曹植的考卷) and 1170 Voice Actor Quiz (聲優競猜). The tables are compiled
// from the stock client's own data files; no rule here reads a clock,
// transaction or wire type.
package wavee8g1

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"gxb.local/backend/v2/internal/domain/modes"
)

const (
	// NewYearBlessingActivityID is event 1085 (activity.lua:1767-1786).
	NewYearBlessingActivityID int64 = 1085
	// TextPaperQuizActivityID is event 1147 (activity.lua:3069-3088).
	TextPaperQuizActivityID int64 = 1147
	// CvLinkActivityID is event 1170 (activity.lua:3552-3571).
	CvLinkActivityID int64 = 1170
)

const (
	// PolicyID is the contract identity every receipt records.
	PolicyID = "I11A_EVENTS_WAVE_E8G1_V1"

	// PrayerDelay is misc.lua activity_pray_timespan (3600): the client opens
	// the claim at the prayer instant, one hour after the occurrence starts
	// (Activity1085.lua:248-254).
	PrayerDelay int64 = 3600
	// PrayerAwardWindow is activity_pray_award_time minus activity_pray_time
	// (1514739600-1514736000): the online award window.
	PrayerAwardWindow int64 = 3600
	// OnlineGiftID is misc.lua activity_pray_online (90001584).
	OnlineGiftID int64 = 90001584
	// OfflineGiftID is misc.lua activity_pray_offline (90001585).
	OfflineGiftID int64 = 90001585
	// BulletScreenLimit is misc.lua activity_pray_bullet_screen_num (60).
	BulletScreenLimit int64 = 60
	// WishRunes is the client's own 50-rune input bound
	// (InputNewYearBlessingWindow.lua:104-105).
	WishRunes = 50

	// QuizQuestions is misc.lua activity_test_paper_num (5).
	QuizQuestions int64 = 5
	// QuizManaPerCorrect is the rule text's 20000 mana for each correct answer
	// (translation.lua ACTIVITY_TEXT_PAPER_RULE_TEXT).
	QuizManaPerCorrect int64 = 20000
	// QuizManaLimit is the rule text's 100000 mana cap.
	QuizManaLimit int64 = 100000
	// QuizAnswerOptions is the four choices the window renders
	// (ActivityTextPaperQuizWindow.lua:6-11,124-130).
	QuizAnswerOptions int64 = 4

	// CvLinkPartners is misc.lua activity_cv_link_girls_nums (6): the six
	// partner slots the window lays out (CvLinkWindow.lua:141-143,187).
	CvLinkPartners int64 = 6
	// CvLinkGiftID is misc.lua activity_cv_link_gift (90001981).
	CvLinkGiftID int64 = 90001981
	// CvLinkGiftThreshold is misc.lua activity_cv_link_gift_times (3): the
	// right-answer count the window rewards (CvLinkWindow.lua:207-209).
	CvLinkGiftThreshold int64 = 3
	// CvLinkNameRunes bounds a submitted CV name at the wire boundary.
	CvLinkNameRunes = 32
	// CvLinkURLTemplate is misc.lua activity_cv_link_guess. Its sign argument
	// is UNKNOWN: no client or server source in the tree computes it.
	CvLinkURLTemplate = "https://girls.game168.com.tw/activities_new/girls_audio_actor_activity?player_id=%d&sign=%s"
)

var (
	// ErrInvalid is a request, state or table the rules cannot express.
	ErrInvalid = errors.New("wave e8g1 invalid")
	// ErrRefused is one permanent rule refusal.
	ErrRefused = errors.New("wave e8g1 refused")
)

// Draw supplies retry-stable operation entropy.
type Draw func(label string, ordinal uint64) uint64

// NormalizeWish applies the stock input bound at the trust boundary: valid
// UTF-8, one to fifty runes, not blank and no control characters. The client
// also filters words locally; that filter list is client data and is not
// reproduced here.
func NormalizeWish(raw string) (string, error) {
	if !utf8.ValidString(raw) {
		return "", fmt.Errorf("%w: the wish is not UTF-8", ErrInvalid)
	}
	count := utf8.RuneCountInString(raw)
	if count < 1 || count > WishRunes {
		return "", fmt.Errorf("%w: the wish has %d runes", ErrInvalid, count)
	}
	if strings.TrimSpace(raw) == "" {
		return "", fmt.Errorf("%w: the wish is blank", ErrInvalid)
	}
	for _, character := range raw {
		if unicode.IsControl(character) {
			return "", fmt.Errorf("%w: the wish has a control character", ErrInvalid)
		}
	}
	return raw, nil
}

// PrayerOpensAt is the instant the client lets the award be claimed: the
// occurrence start plus activity_pray_timespan.
func PrayerOpensAt(startsAt time.Time) time.Time {
	return startsAt.Add(time.Duration(PrayerDelay) * time.Second)
}

// PrayerAwardEndsAt is the end of the online award window.
func PrayerAwardEndsAt(startsAt time.Time) time.Time {
	return startsAt.Add(time.Duration(PrayerDelay+PrayerAwardWindow) * time.Second)
}

// PrayerOpen reports whether the claim is open at at.
func PrayerOpen(startsAt, at time.Time) bool {
	return !at.Before(PrayerOpensAt(startsAt))
}

// PrayerGiftID picks the online gift inside activity_pray_time..
// activity_pray_award_time and the offline gift after it. The stock constants
// are absolute 2018 instants; the occurrence-relative mapping is this port's
// documented interpretation (misc.lua:3220-3249).
func PrayerGiftID(startsAt, at time.Time) int64 {
	if !at.After(PrayerAwardEndsAt(startsAt)) {
		return OnlineGiftID
	}
	return OfflineGiftID
}

// Wish is one stored event 1085 blessing: its author, text and send instant.
type Wish struct {
	PlayerID int64
	Msg      string
	SentAt   time.Time
}

// NewYearBlessingDetails is the MID 229 object Activity1085.lua reads:
// details.is_awarded (:247) and details.is_send (:135).
func NewYearBlessingDetails(awarded, sent bool) map[string]any {
	return map[string]any{"is_awarded": flag(awarded), "is_send": flag(sent)}
}

// QuizState is one player's paper in one occurrence: the game day it belongs
// to, the five question ids, the five submitted answers (0 = unanswered), the
// index of the question the window shows next (0 when none is in progress) and
// the remaining papers today.
type QuizState struct {
	Day       int64
	QuizIDs   []int64
	QuizAns   []int64
	QuizCount int64
	LeftTimes int64
}

// NewQuizState is the fresh state of one game day: one paper, no questions yet.
func NewQuizState(day int64) QuizState {
	return QuizState{Day: day, LeftTimes: 1, QuizAns: make([]int64, QuizQuestions)}
}

// Normalize fills the fixed-width vectors a stored row may omit.
func (s QuizState) Normalize() QuizState {
	ids := s.QuizIDs
	if len(ids) != int(QuizQuestions) {
		ids = make([]int64, 0, QuizQuestions)
	}
	answers := make([]int64, QuizQuestions)
	copy(answers, s.QuizAns)
	s.QuizIDs = ids
	s.QuizAns = answers
	if s.LeftTimes < 0 {
		s.LeftTimes = 0
	}
	if s.LeftTimes > 1 {
		s.LeftTimes = 1
	}
	if s.QuizCount < 0 {
		s.QuizCount = 0
	}
	if s.QuizCount > QuizQuestions {
		s.QuizCount = QuizQuestions
	}
	return s
}

// ForDay resets a state from an earlier game day.
func (s QuizState) ForDay(day int64) QuizState {
	if s.Day != day {
		return NewQuizState(day)
	}
	return s.Normalize()
}

// QuizBaseInfo is the base_info block the 1147 windows read: left_times (:88),
// quiz_count (:50,:92) and the two five-entry vectors (:113,:160).
func QuizBaseInfo(state QuizState, day int64) map[string]any {
	state = state.ForDay(day)
	return map[string]any{
		"left_times": state.LeftTimes,
		"quiz_count": state.QuizCount,
		"quiz_ids":   state.QuizIDs,
		"quiz_ans":   state.QuizAns,
	}
}

// QuizDetails is the MID 229 object Activity1147.lua reads from
// details.base_info.
func QuizDetails(state QuizState, day int64) map[string]any {
	return map[string]any{"base_info": QuizBaseInfo(state, day)}
}

// QuizFeedbackCount is the quiz_count the answer reply carries after the fifth
// answer: the window's update(true) reads quiz_ids[count-1] to show the last
// question's result, and its next update(false) sees a value above five and
// draws the award screen (ActivityTextPaperQuizWindow.lua:101-113,180-194).
const QuizFeedbackCount = QuizQuestions + 1

// StartQuiz consumes today's paper and draws five distinct questions. A paper
// already in progress is not restarted. QuizCount is the index of the question
// the window shows next, so the first one is 1 (the window prints it as
// "1/5", ActivityTextPaperQuizWindow.lua:113-116).
func StartQuiz(state QuizState, day int64, draw Draw) (QuizState, error) {
	state = state.ForDay(day)
	if state.QuizCount > 0 {
		return state, fmt.Errorf("%w: a paper is already in progress", ErrRefused)
	}
	if state.LeftTimes <= 0 {
		return state, fmt.Errorf("%w: there is no paper left today", ErrRefused)
	}
	ids, err := drawQuestions(draw)
	if err != nil {
		return state, err
	}
	state.QuizIDs = ids
	state.QuizAns = make([]int64, QuizQuestions)
	state.QuizCount = 1
	state.LeftTimes = 0
	return state, nil
}

// AnswerQuiz records one option for the current question and advances. It
// returns the persisted state, the quiz_count the reply carries and the mana
// the paper earned (only on the fifth answer). After the last answer the
// persisted count is 0 because the paper is finished, while the reply count is
// QuizFeedbackCount so the window still renders the last result.
func AnswerQuiz(state QuizState, day int64, answer int64) (QuizState, int64, int64, error) {
	state = state.ForDay(day)
	if answer < 1 || answer > QuizAnswerOptions {
		return state, 0, 0, fmt.Errorf("%w: answer %d is not one of four options", ErrInvalid, answer)
	}
	if state.QuizCount < 1 || state.QuizCount > QuizQuestions || len(state.QuizIDs) != int(QuizQuestions) {
		return state, 0, 0, fmt.Errorf("%w: no paper is in progress", ErrRefused)
	}
	index := state.QuizCount - 1
	state.QuizAns[index] = answer
	next := state.QuizCount + 1
	if next > QuizQuestions {
		state.QuizCount = 0
		return state, QuizFeedbackCount, QuizMana(state.QuizIDs, state.QuizAns), nil
	}
	state.QuizCount = next
	return state, next, 0, nil
}

// QuizMana is 20000 mana per correct answer, capped at 100000.
func QuizMana(ids, answers []int64) int64 {
	mana := QuizCorrectCount(ids, answers) * QuizManaPerCorrect
	if mana > QuizManaLimit {
		return QuizManaLimit
	}
	return mana
}

// QuizCorrectCount compares each submitted answer with the compiled answer.
func QuizCorrectCount(ids, answers []int64) int64 {
	correct := int64(0)
	for index, id := range ids {
		if index >= len(answers) {
			break
		}
		want, known := QuizAnswerOf(id)
		if known && answers[index] == want {
			correct++
		}
	}
	return correct
}

// QuizAnswerOf returns the stock answer option of one question id.
func QuizAnswerOf(questionID int64) (int64, bool) {
	if questionID < 1 || questionID > int64(len(quizAnswers)) {
		return 0, false
	}
	return quizAnswers[questionID-1], true
}

// drawQuestions is a partial Fisher-Yates over every question id.
func drawQuestions(draw Draw) ([]int64, error) {
	if draw == nil {
		return nil, fmt.Errorf("%w: no draw source", ErrInvalid)
	}
	pool := make([]int64, len(quizAnswers))
	for index := range pool {
		pool[index] = int64(index + 1)
	}
	out := make([]int64, 0, QuizQuestions)
	for index := int64(0); index < QuizQuestions; index++ {
		remaining := int64(len(pool)) - index
		pick := index + int64(draw("wavee8g1-quiz", uint64(index))%uint64(remaining))
		pool[index], pool[pick] = pool[pick], pool[index]
		out = append(out, pool[index])
	}
	return out, nil
}

// CvLinkState is one answered daily puzzle: the six partner ids the client
// sent, the six CV names it submitted and the right-answer count.
type CvLinkState struct {
	Day     int64
	IDs     []int64
	Names   []string
	Correct int64
}

// CvName returns the compiled voice actor of one partner id.
func CvName(partnerID int64) (string, bool) {
	for _, row := range cvPartners {
		if row.PartnerID == partnerID {
			return row.CV, true
		}
	}
	return "", false
}

// cvGroups is the first partner of every distinct CV in table order; six
// partners of distinct CVs make the six-name matching puzzle solvable.
var cvGroups = buildCvGroups()

func buildCvGroups() []int64 {
	seen := make(map[string]struct{}, len(cvPartners))
	out := make([]int64, 0, len(cvPartners))
	for _, row := range cvPartners {
		if _, found := seen[row.CV]; found {
			continue
		}
		seen[row.CV] = struct{}{}
		out = append(out, row.PartnerID)
	}
	return out
}

// DailyPartners is the deterministic six-partner selection of one player, day
// and occurrence. The same inputs always answer the same ids, so details and
// the answer command agree without a selection row.
func DailyPartners(occurrenceID, playerID, day int64) []int64 {
	if len(cvGroups) == 0 {
		return nil
	}
	count := int64(len(cvGroups))
	start := occurrenceID*31 + playerID*7 + day*13
	out := make([]int64, 0, CvLinkPartners)
	for index := int64(0); index < CvLinkPartners; index++ {
		out = append(out, cvGroups[(start+index)%count])
	}
	return out
}

// ValidateCvLinkAnswer applies the window's six ids and six names and returns
// the right-answer count. The ids must be the player's own daily selection.
func ValidateCvLinkAnswer(occurrenceID, playerID, day int64, ids []int64, names []string) (CvLinkState, error) {
	expected := DailyPartners(occurrenceID, playerID, day)
	if len(ids) != len(expected) || len(names) != len(expected) {
		return CvLinkState{}, fmt.Errorf("%w: the answer needs six ids and six names", ErrInvalid)
	}
	for index := range expected {
		if ids[index] != expected[index] {
			return CvLinkState{}, fmt.Errorf("%w: the partner ids are not today's selection", ErrRefused)
		}
	}
	state := CvLinkState{Day: day, IDs: append([]int64(nil), ids...), Names: make([]string, len(names))}
	for index, name := range names {
		if !utf8.ValidString(name) || utf8.RuneCountInString(name) < 1 || utf8.RuneCountInString(name) > CvLinkNameRunes {
			return CvLinkState{}, fmt.Errorf("%w: a submitted CV name is out of bounds", ErrInvalid)
		}
		state.Names[index] = name
		want, known := CvName(ids[index])
		if known && name == want {
			state.Correct++
		}
	}
	return state, nil
}

// CvLinkAnswered reports whether a state belongs to day.
func (s CvLinkState) Answered(day int64) bool {
	return s.Day == day && len(s.IDs) == int(CvLinkPartners)
}

// CvLinkRecord is the JSON string the client decodes with json.decode
// (CvLinkWindow.lua:41-44).
func (s CvLinkState) Record() string {
	raw, err := json.Marshal(struct {
		IDs   []int64  `json:"ids"`
		Names []string `json:"names"`
	}{IDs: s.IDs, Names: s.Names})
	if err != nil {
		return ""
	}
	return string(raw)
}

// CvLinkBaseInfo is the base_info block the CV Link window reads
// (CvLinkWindow.lua:21,40,41).
func CvLinkBaseInfo(occurrenceID, playerID, day int64, state CvLinkState) map[string]any {
	ids := DailyPartners(occurrenceID, playerID, day)
	answered := int64(0)
	record := ""
	if state.Answered(day) {
		ids = state.IDs
		answered = 1
		record = state.Record()
	}
	return map[string]any{"daily_ids": ids, "is_daily_answer": answered, "record": record}
}

// CvLinkDetails is the MID 229/234 object CvLinkWindow.lua reads: details.url
// (:164) and details.base_info.
func CvLinkDetails(occurrenceID, playerID, day int64, state CvLinkState) map[string]any {
	return map[string]any{"url": CvLinkURL(playerID), "base_info": CvLinkBaseInfo(occurrenceID, playerID, day, state)}
}

// CvLinkURL fills the stock template's player id. The sign argument is UNKNOWN:
// no source in the tree computes it, so it stays empty rather than invented.
func CvLinkURL(playerID int64) string {
	return fmt.Sprintf(CvLinkURLTemplate, playerID, "")
}

// CvLinkAward reports whether a right-answer count reaches the reward.
func CvLinkAward(correct int64) bool { return correct >= CvLinkGiftThreshold }

func flag(value bool) int64 {
	if value {
		return 1
	}
	return 0
}

// Day is the 05:00 GMT+8 game day of at.
func Day(at time.Time) int64 { return modes.Day(at) }
