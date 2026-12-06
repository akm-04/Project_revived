//go:build postgres

package playerdisplay_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	pg "gxb.local/backend/v2/internal/adapters/postgres"
	"gxb.local/backend/v2/internal/adapters/postgres/characterbirth"
	"gxb.local/backend/v2/internal/adapters/postgres/characterstore"
	"gxb.local/backend/v2/internal/adapters/postgres/contentstore"
	"gxb.local/backend/v2/internal/adapters/postgres/eventstore"
	"gxb.local/backend/v2/internal/adapters/postgres/i4store"
	"gxb.local/backend/v2/internal/adapters/postgres/i5store"
	"gxb.local/backend/v2/internal/adapters/postgres/kernelstore"
	"gxb.local/backend/v2/internal/adapters/postgres/operatorstore"
	"gxb.local/backend/v2/internal/adapters/stockruntime"
	"gxb.local/backend/v2/internal/application/activitydirectory"
	apphero "gxb.local/backend/v2/internal/application/characterhero"
	appevents "gxb.local/backend/v2/internal/application/events"
	appeventswavee8g1 "gxb.local/backend/v2/internal/application/events/wavee8g1"
	appgen "gxb.local/backend/v2/internal/application/generation"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/application/operator"
	d "gxb.local/backend/v2/internal/domain/events/wavee8g1"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/clock"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
	heroproj "gxb.local/backend/v2/internal/projection/hero"
	"gxb.local/backend/v2/internal/protocol/replyconformance"
)

type waveE8G1Fixture struct {
	modules  appevents.Modules
	activity stockruntime.ActivityDispatcher
	reward   stockruntime.ActivityRewardDispatcher
	wish     stockruntime.WaveE8G1Dispatcher
	quiz     stockruntime.WaveE8G1Dispatcher
	cv       stockruntime.WaveE8G1Dispatcher
}

var waveE8G1AllIDs = []int64{1085, 1147, 1170}

func waveE8G1Services(t *testing.T, p *pg.Pool) waveE8G1Fixture {
	t.Helper()
	content := contentstore.Store{Queryer: p}
	values := i5store.Store{Queryer: p}
	runner := tx.Runner{DB: p}
	receipts := kernelstore.Store{}
	i5svc := compositeI5(p)
	heroDB := characterstore.Store{Queryer: p}
	heroSvc := apphero.Service{AcquisitionStore: heroDB, Acquisition: content,
		CollectionAdmission: apphero.CatalogCollectionAdmission{Content: content},
		FreshFacets:         characterbirth.FreshHeroFacets(), Content: content, Progression: content,
		ProgressionStore: heroDB, Economy: appi5.HeroProgressionDebiter{Store: values, Content: content}}
	choiceGrant := appevents.ChoiceGrant{HeroContent: content, Heroes: heroSvc, Fragments: content, Grants: i5svc,
		HeroWire: heroproj.StockAwardHero, Exchange: i5svc}

	newChild := func(activityID int64) *appeventswavee8g1.Child {
		return &appeventswavee8g1.Child{
			ActivityID: activityID, Claims: eventstore.Store{}, Gifts: eventstore.ContentGifts{},
			Profiles: i4store.PlayerDirectoryReader{}, Wishes: eventstore.Store{}, Quiz: eventstore.Store{},
			CvLink: eventstore.Store{}, Events: eventstore.Store{}, Clock: pg.AuthoritativeTime{Queryer: p},
			Reads: runner, Entitlements: appevents.Entitlements{Claims: eventstore.Store{}, Grant: choiceGrant},
		}
	}
	wish := newChild(d.NewYearBlessingActivityID)
	quiz := newChild(d.TextPaperQuizActivityID)
	cv := newChild(d.CvLinkActivityID)
	modules, err := appevents.NewModules(
		appeventswavee8g1.Module(wish),
		appeventswavee8g1.Module(quiz),
		appeventswavee8g1.Module(cv),
	)
	if err != nil {
		t.Fatal(err)
	}
	mutations := appevents.MutationRunner{
		Timed:  appgen.TimedRunner{Binder: appgen.Binder{Time: pg.AuthoritativeTime{Queryer: p}}, Runner: runner},
		Events: eventstore.Store{}, Fence: values, Players: i4store.PlayerRootLocker{},
		Receipts: receipts, ReceiptRead: kernelstore.Reader{Queryer: p}, Modules: modules,
	}
	wish.Mutations = &mutations
	quiz.Mutations = &mutations
	cv.Mutations = &mutations

	claims, err := appevents.NewClaimService(appevents.ClaimService{
		Runner: runner, Store: eventstore.Store{}, Fence: values, Players: i4store.PlayerRootLocker{},
		Levels: i4store.PlayerDirectoryReader{}, Content: content,
		Modules: modules, Mutations: mutations, ChoiceGrant: choiceGrant,
	})
	if err != nil {
		t.Fatal(err)
	}
	registrations := appevents.ActivityRegistrations(eventstore.Store{}, p, nil, modules, waveE8G1AllIDs)
	registry, err := activitydirectory.NewRegistry(registrations, nil)
	if err != nil {
		t.Fatal(err)
	}
	runtime := activitydirectory.Runtime{Directory: activitydirectory.Directory{Registry: registry}, Time: pg.AuthoritativeTime{Queryer: p}}

	return waveE8G1Fixture{
		modules:  modules,
		activity: stockruntime.ActivityDispatcher{Service: runtime, Reads: runner, Levels: i4store.PlayerDirectoryReader{}},
		reward:   stockruntime.ActivityRewardDispatcher{Service: claims},
		wish:     stockruntime.WaveE8G1Dispatcher{Service: wish},
		quiz:     stockruntime.WaveE8G1Dispatcher{Service: quiz},
		cv:       stockruntime.WaveE8G1Dispatcher{Service: cv},
	}
}

func (f waveE8G1Fixture) as(actor identity.ActorContext) waveE8G1Fixture {
	f.activity.Authority = playtestAuthority{actor}
	f.reward.Authority = playtestAuthority{actor}
	f.wish.Authority = playtestAuthority{actor}
	f.quiz.Authority = playtestAuthority{actor}
	f.cv.Authority = playtestAuthority{actor}
	return f
}

func e8g1Messages(value any) []map[string]any {
	switch rows := value.(type) {
	case []map[string]any:
		return rows
	case []any:
		out := make([]map[string]any, 0, len(rows))
		for _, row := range rows {
			if message, ok := row.(map[string]any); ok {
				out = append(out, message)
			}
		}
		return out
	default:
		return nil
	}
}

func e8g1Award(t *testing.T, body map[string]any, itemID int64) map[string]any {
	t.Helper()
	for _, award := range waveE1BAwards(t, body["awards"]) {
		if e7bNumber(t, award["table_id"]) == itemID {
			return award
		}
	}
	t.Fatalf("award item %d missing from %#v", itemID, body["awards"])
	return nil
}

func TestEventWaveE8G1Native(t *testing.T) {
	p := pool(t)
	_ = installed(t, p)
	a := bornActor(t, p)
	b := bornActor(t, p)
	f := waveE8G1Services(t, p).as(a)
	exec(t, p, `UPDATE player_directory_profiles SET name='祝福者' WHERE player_id=$1`, int64(b.PlayerID))

	hooks, err := appevents.NewHookRegistry()
	if err != nil {
		t.Fatal(err)
	}
	commands := appevents.Commands{
		Store: eventstore.Store{}, Coverage: eventsCoverage{}, Gifts: eventstore.ContentGifts{},
		Catalogue: eventstore.ContentCatalogue{}, Hooks: hooks, DisplayUnsafe: appevents.DisplayUnsafeActivities{},
		Content: contentstore.Store{Queryer: p}, Modules: f.modules,
	}
	bus := operator.Bus{Runner: tx.Runner{DB: p}, Clock: clock.System{}, Store: operatorstore.Store{}, Handlers: commands.Handlers()}
	start := time.Now().UTC().Add(-48 * time.Hour).Format(time.RFC3339)
	for _, activityID := range waveE8G1AllIDs {
		raw, err := os.ReadFile(fmt.Sprintf("../../../internal/content/events/definitions/%d.json", activityID))
		if err != nil {
			t.Fatalf("read %d.json: %v", activityID, err)
		}
		key, _ := ids.NewUUID()
		cmd, err := operator.NewCommand("events.definition.deploy", operator.Envelope{Principal: "root", Role: operator.RoleRoot, Scope: "global", Reason: "wave e8g1 native", SemanticKey: key.String()}, json.RawMessage(raw))
		if err != nil {
			t.Fatal(err)
		}
		outcome, err := bus.Execute(ctx, cmd)
		if err != nil {
			t.Fatalf("deploy %d: %v", activityID, err)
		}
		if outcome.State != operator.StateApplied && !strings.Contains(string(outcome.Result), appevents.CodeRevisionExists) {
			t.Fatalf("deploy %d: %s %s", activityID, outcome.State, outcome.Result)
		}
		scheduleBody, _ := json.Marshal(map[string]any{"activity_id": activityID, "logical_server_ids": []int64{1}, "duration": "7d", "start": start})
		sKey, _ := ids.NewUUID()
		scmd, err := operator.NewCommand("events.schedule", operator.Envelope{Principal: "root", Role: operator.RoleRoot, Scope: "global", Reason: "wave e8g1 native", SemanticKey: sKey.String()}, json.RawMessage(scheduleBody))
		if err != nil {
			t.Fatal(err)
		}
		soutcome, err := bus.Execute(ctx, scmd)
		if err != nil {
			t.Fatalf("schedule %d: %v", activityID, err)
		}
		if soutcome.State != operator.StateApplied && !strings.Contains(string(soutcome.Result), appevents.CodeOverlap) {
			t.Fatalf("schedule %d: %s %s", activityID, soutcome.State, soutcome.Result)
		}
	}

	detailsOf := func(activityID int64) map[string]any {
		t.Helper()
		response := f.activity.Dispatch(ctx, playtestRequestOp(a, 234, map[string]any{"activity_id": activityID}, op()))
		body := waveE1BReply(t, response)
		replyconformance.Check(t, 234, body)
		details, _ := body["details"].(map[string]any)
		if details == nil {
			t.Fatalf("MID 234(%d) missing details: %#v", activityID, body)
		}
		return details
	}

	// Event 1085: one wish per player, the newest wishes on the bullet screen,
	// then one award carrying the offline gift and the wish author's profile.
	details := detailsOf(d.NewYearBlessingActivityID)
	if waveE1BNumber(t, details["is_awarded"]) != 0 || waveE1BNumber(t, details["is_send"]) != 0 {
		t.Fatalf("1085 initial details = %#v", details)
	}
	wishDispatcher := f.wish
	wishDispatcher.Authority = playtestAuthority{b}
	wishOp := op()
	wishRequest := playtestRequestOp(b, stockruntime.AddNewYearWishMID, map[string]any{"msg": "新年快樂"}, wishOp)
	wishResponse := wishDispatcher.Dispatch(ctx, wishRequest)
	wishBody := waveE1BReply(t, wishResponse)
	replyconformance.Check(t, stockruntime.AddNewYearWishMID, wishBody)
	// The same operation replays its receipt; a fresh operation refuses a second wish.
	if response := wishDispatcher.Dispatch(ctx, playtestRequestOp(b, stockruntime.AddNewYearWishMID, map[string]any{"msg": "新年快樂"}, wishOp)); response.HTTPStatus != http.StatusOK {
		t.Fatalf("1085 wish replay = %d %#v", response.HTTPStatus, response.Body)
	}
	if response := wishDispatcher.Dispatch(ctx, playtestRequestOp(b, stockruntime.AddNewYearWishMID, map[string]any{"msg": "再來一次"}, op())); response.HTTPStatus == http.StatusOK {
		t.Fatalf("1085 second wish accepted: %#v", response.Body)
	}

	bulletResponse := f.wish.Dispatch(ctx, playtestRequestOp(a, stockruntime.GetBulletScreenMID, map[string]any{}, op()))
	bulletBody := waveE1BReply(t, bulletResponse)
	replyconformance.Check(t, stockruntime.GetBulletScreenMID, bulletBody)
	messages := e8g1Messages(bulletBody["messages"])
	if len(messages) != 1 {
		t.Fatalf("1085 bullet screen = %#v", bulletBody)
	}
	if messages[0]["name"] != "祝福者" || messages[0]["msg"] != "新年快樂" {
		t.Fatalf("1085 bullet message = %#v", messages[0])
	}

	var itemsBefore int64
	if err := p.Raw().QueryRow(ctx, `SELECT COALESCE((SELECT quantity FROM player_item_stacks WHERE player_id=$1 AND item_id=50001014),0)`, int64(a.PlayerID)).Scan(&itemsBefore); err != nil {
		t.Fatal(err)
	}
	claimOp := op()
	claimBody := waveE1BReply(t, f.reward.Dispatch(ctx, playtestRequestOp(a, 231, map[string]any{"activity_id": int64(1085)}, claimOp)))
	replyconformance.Check(t, 231, claimBody)
	if claimBody["pray_msg"] != "新年快樂" {
		t.Fatalf("1085 pray_msg = %#v", claimBody["pray_msg"])
	}
	prayPlayer, _ := claimBody["pray_player"].(map[string]any)
	if prayPlayer == nil || prayPlayer["player_name"] != "祝福者" || waveE1BNumber(t, prayPlayer["region"]) != 1 {
		t.Fatalf("1085 pray_player = %#v", claimBody["pray_player"])
	}
	if award := e8g1Award(t, claimBody, 50001014); e7bNumber(t, award["item_num"]) != 8 {
		t.Fatalf("1085 offline gift = %#v", claimBody["awards"])
	}
	replayBody := waveE1BReply(t, f.reward.Dispatch(ctx, playtestRequestOp(a, 231, map[string]any{"activity_id": int64(1085)}, claimOp)))
	first, _ := json.Marshal(claimBody)
	second, _ := json.Marshal(replayBody)
	if string(first) != string(second) {
		t.Fatalf("1085 exact replay changed: %s != %s", first, second)
	}
	// A fresh operation on the already-claimed row answers the stored awards
	// again (EA-7) without granting a second gift.
	again := waveE1BReply(t, f.reward.Dispatch(ctx, playtestRequestOp(a, 231, map[string]any{"activity_id": int64(1085)}, op())))
	if award := e8g1Award(t, again, 50001014); e7bNumber(t, award["item_num"]) != 8 {
		t.Fatalf("1085 duplicate claim awards = %#v", again["awards"])
	}
	var itemsAfter int64
	if err := p.Raw().QueryRow(ctx, `SELECT COALESCE((SELECT quantity FROM player_item_stacks WHERE player_id=$1 AND item_id=50001014),0)`, int64(a.PlayerID)).Scan(&itemsAfter); err != nil {
		t.Fatal(err)
	}
	if itemsAfter != itemsBefore+8 {
		t.Fatalf("1085 duplicate claim granted again: %d -> %d", itemsBefore, itemsAfter)
	}
	if details = detailsOf(d.NewYearBlessingActivityID); waveE1BNumber(t, details["is_awarded"]) != 1 {
		t.Fatalf("1085 details after claim = %#v", details)
	}

	// Event 1147: one five-question paper, answered from the compiled table.
	quizDetails := detailsOf(d.TextPaperQuizActivityID)
	base, _ := quizDetails["base_info"].(map[string]any)
	if base == nil || waveE1BNumber(t, base["left_times"]) != 1 || waveE1BNumber(t, base["quiz_count"]) != 0 {
		t.Fatalf("1147 initial details = %#v", quizDetails)
	}
	startBody := waveE1BReply(t, f.quiz.Dispatch(ctx, playtestRequestOp(a, stockruntime.TextPaperQuizStartMID, map[string]any{}, op())))
	replyconformance.Check(t, stockruntime.TextPaperQuizStartMID, startBody)
	base, _ = startBody["base_info"].(map[string]any)
	ids, _ := base["quiz_ids"].([]any)
	if len(ids) != 5 || waveE1BNumber(t, base["quiz_count"]) != 1 || waveE1BNumber(t, base["left_times"]) != 0 {
		t.Fatalf("1147 start = %#v", startBody)
	}
	questionIDs := make([]int64, len(ids))
	for index, value := range ids {
		questionIDs[index] = e7bNumber(t, value)
	}
	var lastBody map[string]any
	var lastAnswerOp operation.Context
	var lastAnswer int64
	for question := 1; question <= 5; question++ {
		answer, known := d.QuizAnswerOf(questionIDs[question-1])
		if !known {
			t.Fatalf("1147 question %d is not in the table", questionIDs[question-1])
		}
		lastAnswer = answer
		lastAnswerOp = op()
		lastBody = waveE1BReply(t, f.quiz.Dispatch(ctx, playtestRequestOp(a, stockruntime.TextPaperQuizAnswerMID, map[string]any{"answer_id": answer}, lastAnswerOp)))
		replyconformance.Check(t, stockruntime.TextPaperQuizAnswerMID, lastBody)
		replyBase, _ := lastBody["base_info"].(map[string]any)
		wantCount := int64(question + 1)
		if question == 5 {
			wantCount = d.QuizFeedbackCount
		}
		if waveE1BNumber(t, replyBase["quiz_count"]) != wantCount {
			t.Fatalf("1147 answer %d quiz_count = %v, want %d", question, replyBase["quiz_count"], wantCount)
		}
	}
	if award := e8g1Award(t, lastBody, -1); e7bNumber(t, award["mana"]) != 100000 {
		t.Fatalf("1147 final award = %#v", lastBody["awards"])
	}
	replayQuiz := waveE1BReply(t, f.quiz.Dispatch(ctx, playtestRequestOp(a, stockruntime.TextPaperQuizAnswerMID, map[string]any{"answer_id": lastAnswer}, lastAnswerOp)))
	before, _ := json.Marshal(lastBody)
	after, _ := json.Marshal(replayQuiz)
	if string(before) != string(after) {
		t.Fatalf("1147 exact replay changed: %s != %s", before, after)
	}
	if response := f.quiz.Dispatch(ctx, playtestRequestOp(a, stockruntime.TextPaperQuizAnswerMID, map[string]any{"answer_id": int64(1)}, op())); response.HTTPStatus == http.StatusOK {
		t.Fatalf("1147 answered after finish: %#v", response.Body)
	}
	quizDetails = detailsOf(d.TextPaperQuizActivityID)
	base, _ = quizDetails["base_info"].(map[string]any)
	if waveE1BNumber(t, base["quiz_count"]) != 0 || waveE1BNumber(t, base["left_times"]) != 0 {
		t.Fatalf("1147 details after finish = %#v", quizDetails)
	}

	// Event 1170: six distinct CVs, a full right answer and the daily gift.
	cvDetails := detailsOf(d.CvLinkActivityID)
	cvBase, _ := cvDetails["base_info"].(map[string]any)
	dailyIDs, _ := cvBase["daily_ids"].([]any)
	if len(dailyIDs) != 6 || waveE1BNumber(t, cvBase["is_daily_answer"]) != 0 {
		t.Fatalf("1170 initial details = %#v", cvDetails)
	}
	if url, _ := cvDetails["url"].(string); !strings.Contains(url, "player_id=") {
		t.Fatalf("1170 url = %q", cvDetails["url"])
	}
	cvIDs := make([]any, len(dailyIDs))
	cvNames := make([]any, len(dailyIDs))
	for index, value := range dailyIDs {
		id := e7bNumber(t, value)
		name, known := d.CvName(id)
		if !known {
			t.Fatalf("1170 partner %d is not in the table", id)
		}
		cvIDs[index] = id
		cvNames[index] = name
	}
	cvOp := op()
	cvBody := waveE1BReply(t, f.cv.Dispatch(ctx, playtestRequestOp(a, stockruntime.CvLinkAnswerMID, map[string]any{"ids": cvIDs, "names": cvNames}, cvOp)))
	replyconformance.Check(t, stockruntime.CvLinkAnswerMID, cvBody)
	if award := e8g1Award(t, cvBody, 50005148); e7bNumber(t, award["item_num"]) != 5 {
		t.Fatalf("1170 gift = %#v", cvBody["awards"])
	}
	cvReplyBase, _ := cvBody["base_info"].(map[string]any)
	if waveE1BNumber(t, cvReplyBase["is_daily_answer"]) != 1 {
		t.Fatalf("1170 answer base_info = %#v", cvReplyBase)
	}
	record, _ := cvReplyBase["record"].(string)
	var decoded struct {
		IDs   []int64  `json:"ids"`
		Names []string `json:"names"`
	}
	if err := json.Unmarshal([]byte(record), &decoded); err != nil || len(decoded.IDs) != 6 || len(decoded.Names) != 6 {
		t.Fatalf("1170 record = %q err=%v", record, err)
	}
	if response := f.cv.Dispatch(ctx, playtestRequestOp(a, stockruntime.CvLinkAnswerMID, map[string]any{"ids": cvIDs, "names": cvNames}, op())); response.HTTPStatus == http.StatusOK {
		t.Fatalf("1170 answered twice: %#v", response.Body)
	}
	replayCv := waveE1BReply(t, f.cv.Dispatch(ctx, playtestRequestOp(a, stockruntime.CvLinkAnswerMID, map[string]any{"ids": cvIDs, "names": cvNames}, cvOp)))
	cvFirst, _ := json.Marshal(cvBody)
	cvSecond, _ := json.Marshal(replayCv)
	if string(cvFirst) != string(cvSecond) {
		t.Fatalf("1170 exact replay changed: %s != %s", cvFirst, cvSecond)
	}
	cvDetails = detailsOf(d.CvLinkActivityID)
	cvBase, _ = cvDetails["base_info"].(map[string]any)
	if waveE1BNumber(t, cvBase["is_daily_answer"]) != 1 {
		t.Fatalf("1170 details after answer = %#v", cvDetails)
	}
}
