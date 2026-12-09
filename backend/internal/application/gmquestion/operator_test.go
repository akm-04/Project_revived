package gmquestion

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"gxb.local/backend/v2/internal/application/operator"
	"gxb.local/backend/v2/internal/application/playerdirectory"
	domain "gxb.local/backend/v2/internal/domain/gmquestion"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/clock"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/policy"
	"gxb.local/backend/v2/internal/foundation/tx"
)

type fakeOwner struct {
	threads []domain.Thread
	setting domain.CatcherSetting
	filter  domain.ThreadFilter
	answers []domain.Answer
	saved   *domain.CatcherSetting
	err     error
}

func (owner *fakeOwner) InsertQuestionTx(context.Context, tx.Tx, domain.Question) error {
	return owner.err
}

func (owner *fakeOwner) ListThreadsTx(_ context.Context, _ tx.Queryer, filter domain.ThreadFilter) ([]domain.Thread, error) {
	owner.filter = filter
	return owner.threads, owner.err
}

func (owner *fakeOwner) InsertAnswerTx(_ context.Context, _ tx.Tx, answer domain.Answer) error {
	owner.answers = append(owner.answers, answer)
	return owner.err
}

func (owner *fakeOwner) CatcherSettingTx(context.Context, tx.Queryer) (domain.CatcherSetting, error) {
	return owner.setting, owner.err
}

func (owner *fakeOwner) SaveCatcherSettingTx(_ context.Context, _ tx.Tx, setting domain.CatcherSetting) error {
	copied := setting
	owner.saved = &copied
	return owner.err
}

type fakeTx struct{}

type fakeTag struct{}

func (fakeTag) RowsAffected() int64 { return 1 }

func (fakeTx) QueryRow(context.Context, string, ...any) tx.Row { return nil }
func (fakeTx) Exec(context.Context, string, ...any) (tx.CommandTag, error) {
	return fakeTag{}, nil
}
func (fakeTx) Commit(context.Context) error   { return nil }
func (fakeTx) Rollback(context.Context) error { return nil }

type fakeBeginner struct{}

func (fakeBeginner) Begin(context.Context, tx.Options) (tx.Tx, error) { return fakeTx{}, nil }

type fakeDirectory struct {
	players []playerdirectory.OperatorPlayer
	err     error
}

func (fakeDirectory) FindPlayersTx(context.Context, tx.Queryer, playerdirectory.OperatorFind) ([]playerdirectory.OperatorPlayer, error) {
	return nil, errors.New("unused")
}

func (fakeDirectory) OperatorPlayerTx(context.Context, tx.Queryer, identity.PlayerID) (playerdirectory.OperatorPlayer, bool, error) {
	return playerdirectory.OperatorPlayer{}, false, errors.New("unused")
}

func (directory fakeDirectory) OperatorPlayersTx(context.Context, tx.Queryer, []identity.PlayerID) ([]playerdirectory.OperatorPlayer, error) {
	return directory.players, directory.err
}

func testScope(t *testing.T) tx.Scope {
	t.Helper()
	current, err := (operation.Factory{Clock: clock.System{}}).New(policy.Set{})
	if err != nil {
		t.Fatal(err)
	}
	return tx.Scope{Tx: fakeTx{}, Operation: current}
}

func testCommand(t *testing.T, name, scope string, payload any) operator.Command {
	t.Helper()
	encoded, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	return operator.Command{ModuleCommand: name, Envelope: operator.Envelope{Scope: scope, SemanticKey: "command-key"}, Payload: encoded}
}

func testQuestion(t *testing.T) domain.Question {
	t.Helper()
	identifier, err := ids.NewUUID()
	if err != nil {
		t.Fatal(err)
	}
	return domain.Question{Operation: identifier, Player: 125001, Server: 1, Message: "help", AskedAt: time.Unix(100, 0).UTC()}
}

func TestOperatorAnswerStoresAndReportsReplacement(t *testing.T) {
	owner := &fakeOwner{}
	commands := OperatorCommands{Store: owner}
	scope := testScope(t)
	question := testQuestion(t)
	owner.threads = []domain.Thread{{Question: question}}
	result, err := commands.answer(context.Background(), scope, testCommand(t, CommandAnswer, "global", map[string]any{"question_id": question.Operation.String(), "text": "an answer"}))
	if err != nil {
		t.Fatal(err)
	}
	answer, ok := result.(AnswerResult)
	if !ok || answer.Replaced || answer.QuestionID != question.Operation.String() || len(owner.answers) != 1 || owner.answers[0].Message != "an answer" || owner.answers[0].Command != "command-key" {
		t.Fatalf("answer result = %+v answers = %+v", result, owner.answers)
	}
	if owner.filter.Operation == nil || *owner.filter.Operation != question.Operation || owner.filter.Limit != 1 {
		t.Fatalf("question lookup = %+v", owner.filter)
	}

	owner.answers = nil
	owner.threads = []domain.Thread{{Question: question, Answer: &domain.Answer{Question: question.Operation, Message: "old", AnsweredAt: time.Unix(101, 0).UTC(), Command: "old-key"}}}
	result, err = commands.answer(context.Background(), scope, testCommand(t, CommandAnswer, "global", map[string]any{"question_id": question.Operation.String(), "text": "new"}))
	if err != nil {
		t.Fatal(err)
	}
	if answer, ok := result.(AnswerResult); !ok || !answer.Replaced {
		t.Fatalf("replacement result = %+v", result)
	}
}

func TestOperatorAnswerRefusesUnknownQuestionAndBadText(t *testing.T) {
	commands := OperatorCommands{Store: &fakeOwner{}}
	scope := testScope(t)
	question := testQuestion(t)
	for name, payload := range map[string]map[string]any{
		"unknown":     {"question_id": question.Operation.String(), "text": "answer"},
		"not-uuid":    {"question_id": "not-a-uuid", "text": "answer"},
		"blank":       {"question_id": question.Operation.String(), "text": "   "},
		"unknown-key": {"question_id": question.Operation.String(), "text": "answer", "extra": true},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := commands.answer(context.Background(), scope, testCommand(t, CommandAnswer, "global", payload))
			var refusal *operator.Refusal
			if !errors.As(err, &refusal) {
				t.Fatalf("err = %v", err)
			}
		})
	}
}

func TestOperatorCatcherModeValidatesAndSaves(t *testing.T) {
	owner := &fakeOwner{}
	commands := OperatorCommands{Store: owner}
	scope := testScope(t)
	if _, err := commands.catcherMode(context.Background(), scope, testCommand(t, CommandCatcherMode, "global", map[string]any{"mode": "off"})); err != nil {
		t.Fatal(err)
	}
	if owner.saved == nil || owner.saved.Mode != domain.ModeOff || len(owner.saved.AllowedUIDs) != 0 {
		t.Fatalf("off setting = %+v", owner.saved)
	}
	if _, err := commands.catcherMode(context.Background(), scope, testCommand(t, CommandCatcherMode, "global", map[string]any{"mode": "allow_list", "players": []string{"uid-b", "uid-a"}})); err != nil {
		t.Fatal(err)
	}
	if owner.saved.Mode != domain.ModeAllowList || len(owner.saved.AllowedUIDs) != 2 || owner.saved.AllowedUIDs[1] != "uid-a" {
		t.Fatalf("allow-list setting = %+v", owner.saved)
	}
	for name, testCase := range map[string]struct {
		scope   string
		payload map[string]any
	}{
		"allow-list-empty": {"global", map[string]any{"mode": "allow-list"}},
		"off-players":      {"global", map[string]any{"mode": "off", "players": []string{"uid"}}},
		"unknown-mode":     {"global", map[string]any{"mode": "sometimes"}},
		"duplicate-uid":    {"global", map[string]any{"mode": "allow-list", "players": []string{"uid", "uid"}}},
		"server-scope":     {"server:1", map[string]any{"mode": "everyone"}},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := commands.catcherMode(context.Background(), scope, testCommand(t, CommandCatcherMode, testCase.scope, testCase.payload))
			var refusal *operator.Refusal
			if !errors.As(err, &refusal) || refusal.Code != CodeCatcherMode {
				t.Fatalf("err = %v", err)
			}
		})
	}
}

func TestOperatorModuleDeclaresTheGMCommandsAndRead(t *testing.T) {
	module := (OperatorCommands{}).Module()
	if module.ID != ModuleID || module.Planned != "" || len(module.Commands) != 2 || len(module.Reads) != 1 {
		t.Fatalf("module = %+v", module)
	}
	names := map[string]bool{}
	for _, command := range module.Commands {
		names[command.Name] = command.Handler != nil
	}
	if !names[CommandAnswer] || !names[CommandCatcherMode] {
		t.Fatalf("commands = %+v", module.Commands)
	}
	if module.Reads[0].Name != ReadList || len(module.Reads[0].Fields) != 5 {
		t.Fatalf("read = %+v", module.Reads[0])
	}
}

func inboxThread(t *testing.T, player identity.PlayerID, server identity.LogicalServerID, at time.Time, message string) domain.Thread {
	t.Helper()
	identifier, err := ids.NewUUID()
	if err != nil {
		t.Fatal(err)
	}
	return domain.Thread{Question: domain.Question{Operation: identifier, Player: player, Server: server, Message: message, AskedAt: at.UTC()}}
}

func TestOperatorInboxPagesNewestFirstWithTheCatcherMode(t *testing.T) {
	first := inboxThread(t, 125001, 1, time.Unix(300, 0), "third")
	second := inboxThread(t, 125001, 1, time.Unix(200, 0), "second")
	third := inboxThread(t, 125001, 1, time.Unix(100, 0), "first")
	owner := &fakeOwner{threads: []domain.Thread{first, second, third}, setting: domain.CatcherSetting{Mode: domain.ModeEveryone, UpdatedAt: time.Unix(50, 0).UTC(), Command: "factory"}}
	directory := fakeDirectory{players: []playerdirectory.OperatorPlayer{{PlayerID: 125001, AccountUID: "acct", Name: "Player One", LogicalServerID: 1}}}
	service := OperatorReadService{Runner: tx.Runner{DB: fakeBeginner{}}, Operations: operation.Factory{Clock: clock.System{}}, Store: owner, Directory: directory}
	page, err := service.Inbox(context.Background(), InboxFilter{Status: inboxStatusUnanswered, Limit: 2})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Questions) != 2 || page.Questions[0].QuestionID != first.Question.Operation.String() || page.Questions[1].QuestionID != second.Question.Operation.String() {
		t.Fatalf("page = %+v", page)
	}
	if page.NextCursor == "" || page.CatcherMode != domain.ModeEveryone {
		t.Fatalf("page metadata = %+v", page)
	}
	if page.AllowList == nil || len(page.AllowList) != 0 {
		t.Fatalf("everyone mode allow_list = %+v", page.AllowList)
	}
	if owner.filter.Limit != 3 || owner.filter.Answered == nil || *owner.filter.Answered {
		t.Fatalf("owner filter = %+v", owner.filter)
	}
	if page.Questions[0].AccountUID != "acct" || page.Questions[0].PlayerName != "Player One" {
		t.Fatalf("identity = %+v", page.Questions[0])
	}
	for name, filter := range map[string]InboxFilter{
		"bad-status": {Status: "maybe"},
		"bad-limit":  {Limit: domain.MaxPageLimit + 1},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := service.Inbox(context.Background(), filter)
			var refusal *operator.Refusal
			if !errors.As(err, &refusal) || refusal.Code != operator.CodeReadInvalid {
				t.Fatalf("err = %v", err)
			}
		})
	}
}

func TestOperatorInboxCarriesTheStoredAllowList(t *testing.T) {
	owner := &fakeOwner{setting: domain.CatcherSetting{Mode: domain.ModeAllowList, AllowedUIDs: []string{"uid-b", "uid-a"}, UpdatedAt: time.Unix(50, 0).UTC(), Command: "factory"}}
	service := OperatorReadService{Runner: tx.Runner{DB: fakeBeginner{}}, Operations: operation.Factory{Clock: clock.System{}}, Store: owner, Directory: fakeDirectory{}}
	page, err := service.Inbox(context.Background(), InboxFilter{})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.AllowList) != 2 || page.AllowList[0] != "uid-b" || page.AllowList[1] != "uid-a" {
		t.Fatalf("allow-list mode = %+v", page.AllowList)
	}
	owner.setting = domain.CatcherSetting{Mode: domain.ModeOff, UpdatedAt: time.Unix(50, 0).UTC(), Command: "factory"}
	page, err = service.Inbox(context.Background(), InboxFilter{})
	if err != nil {
		t.Fatal(err)
	}
	if page.AllowList == nil || len(page.AllowList) != 0 {
		t.Fatalf("off mode = %+v", page.AllowList)
	}
}

func TestOperatorInboxFailsWhenAQuestionNamesAMissingPlayer(t *testing.T) {
	thread := inboxThread(t, 125001, 1, time.Unix(100, 0), "question")
	owner := &fakeOwner{threads: []domain.Thread{thread}, setting: domain.CatcherSetting{Mode: domain.ModeOff, UpdatedAt: time.Unix(50, 0).UTC(), Command: "factory"}}
	service := OperatorReadService{Runner: tx.Runner{DB: fakeBeginner{}}, Operations: operation.Factory{Clock: clock.System{}}, Store: owner, Directory: fakeDirectory{}}
	if _, err := service.Inbox(context.Background(), InboxFilter{}); err == nil {
		t.Fatal("a missing player directory row was accepted")
	}
}
