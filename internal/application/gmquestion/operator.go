package gmquestion

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"gxb.local/backend/v2/internal/application/operator"
	"gxb.local/backend/v2/internal/application/playerdirectory"
	domain "gxb.local/backend/v2/internal/domain/gmquestion"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/policy"
	"gxb.local/backend/v2/internal/foundation/tx"
)

const (
	// ModuleID is the operator module the GM screens bind to.
	ModuleID = "gm"

	CommandAnswer      = "gm.answer"
	CommandCatcherMode = "gm.catcher_mode"
	ReadList           = "gm.list"

	// CodeQuestionUnknown is gm.answer's permanent refusal for an id that
	// names no stored question.
	CodeQuestionUnknown = "OPERATOR_GM_QUESTION_UNKNOWN"
	// CodeCatcherMode is gm.catcher_mode's permanent refusal for an invalid
	// mode, allow-list or scope.
	CodeCatcherMode = "OPERATOR_GM_CATCHER_MODE"

	inboxStatusAll        = "all"
	inboxStatusAnswered   = "answered"
	inboxStatusUnanswered = "unanswered"
)

// OperatorCommands applies gm.answer and gm.catcher_mode on the bus.
type OperatorCommands struct {
	Store Owner
}

// AnswerResult is gm.answer's reply.
type AnswerResult struct {
	QuestionID string    `json:"question_id"`
	AnsweredAt time.Time `json:"answered_at"`
	Replaced   bool      `json:"replaced"`
}

// CatcherResult is gm.catcher_mode's reply.
type CatcherResult struct {
	Mode      string    `json:"mode"`
	Players   []string  `json:"players"`
	UpdatedAt time.Time `json:"updated_at"`
}

func (commands OperatorCommands) Handlers() map[string]operator.Handler {
	return map[string]operator.Handler{CommandAnswer: commands.answer, CommandCatcherMode: commands.catcherMode}
}

// Module is the GM module (CPO-13): the question inbox read, the answer and the
// catcher-mode switch.
func (commands OperatorCommands) Module() operator.Module {
	return operator.Module{
		ID:         ModuleID,
		Title:      "GM questions",
		Role:       operator.RoleRoot,
		LogChannel: "gm",
		Screen:     operator.Screen{Tab: "GM", Columns: []string{"question_id", "player_id", "logical_server_id", "asked_at", "answered"}},
		Commands: []operator.CommandSpec{
			{Name: CommandAnswer, Class: operator.ClassLive, Help: "Answer one player GM question; the player reads it in the in-game GM chat. A second answer replaces the first and the audit log keeps both.", Fields: []operator.Field{
				operator.NewField("question_id", operator.FieldString, true, "question_id of a gm.list row"),
				operator.NewField("text", operator.FieldString, true, "answer text, 1 to 4096 characters").Bounded(1, domain.MaxAnswerBytes),
			}, Handler: commands.answer},
			{Name: CommandCatcherMode, Class: operator.ClassLive, Help: "Set the command catcher: off answers new questions with the turned-off reply, allow-list serves only the listed account uids, everyone serves all.", Fields: []operator.Field{
				operator.NewField("mode", operator.FieldString, true, "off, allow-list or everyone").WithEnum(domain.ModeOff, domain.ModeAllowList, domain.ModeEveryone),
				operator.NewField("players", operator.FieldArray, false, "account uids for allow-list mode; empty or omitted otherwise"),
			}, Handler: commands.catcherMode},
		},
		Reads: []operator.Read{
			{Name: ReadList, Help: "Player GM questions across servers, newest first, with the answer when one exists, plus the catcher mode and the account uids its allow-list stores.", Fields: []operator.Field{
				operator.NewField("status", operator.FieldString, false, "all, unanswered or answered").WithEnum(inboxStatusAll, inboxStatusUnanswered, inboxStatusAnswered).WithDefault(inboxStatusAll),
				operator.NewField("server_id", operator.FieldInt, false, "logical server id filter"),
				operator.NewField("player_id", operator.FieldInt, false, "player id filter"),
				operator.NewField("limit", operator.FieldInt, false, "page size").Bounded(1, domain.MaxPageLimit).WithDefault(domain.DefaultPageLimit),
				operator.NewField("cursor", operator.FieldString, false, "next_cursor of the previous page"),
			}},
		},
	}
}

type answerPayload struct {
	QuestionID string `json:"question_id"`
	Text       string `json:"text"`
}

func (commands OperatorCommands) answer(ctx context.Context, scope tx.Scope, command operator.Command) (any, error) {
	if commands.Store == nil || scope.Tx == nil {
		return nil, operator.ErrUnavailable
	}
	var payload answerPayload
	if err := decodeOperatorPayload(command.Payload, &payload); err != nil {
		return nil, operator.Refuse(operator.CodePayloadInvalid, err.Error(), nil)
	}
	identifier, err := ids.ParseUUID(payload.QuestionID)
	if err != nil {
		return nil, operator.Refuse(CodeQuestionUnknown, "question_id is not a stored question id", nil)
	}
	answer := domain.Answer{Question: identifier, Message: payload.Text, AnsweredAt: scope.Operation.StartedAt.UTC(), Command: command.Envelope.SemanticKey}
	if answer.Validate() != nil {
		return nil, operator.Refuse(operator.CodePayloadInvalid, "the answer must be 1 to 4096 characters of valid UTF-8 and not blank", nil)
	}
	threads, err := commands.Store.ListThreadsTx(ctx, scope.Tx, domain.ThreadFilter{Operation: &identifier, Limit: 1})
	if err != nil {
		return nil, err
	}
	if len(threads) != 1 {
		return nil, operator.Refuse(CodeQuestionUnknown, "question_id does not name a stored question", nil)
	}
	replaced := threads[0].Answer != nil
	if err := commands.Store.InsertAnswerTx(ctx, scope.Tx, answer); err != nil {
		return nil, err
	}
	return AnswerResult{QuestionID: identifier.String(), AnsweredAt: answer.AnsweredAt, Replaced: replaced}, nil
}

type catcherModePayload struct {
	Mode    string   `json:"mode"`
	Players []string `json:"players"`
}

func (commands OperatorCommands) catcherMode(ctx context.Context, scope tx.Scope, command operator.Command) (any, error) {
	if commands.Store == nil || scope.Tx == nil {
		return nil, operator.ErrUnavailable
	}
	var payload catcherModePayload
	if err := decodeOperatorPayload(command.Payload, &payload); err != nil {
		return nil, operator.Refuse(operator.CodePayloadInvalid, err.Error(), nil)
	}
	if command.Envelope.Scope != "global" {
		return nil, operator.Refuse(CodeCatcherMode, "the catcher mode is one global switch; send scope global", nil)
	}
	setting := domain.CatcherSetting{Mode: normalizeCatcherMode(payload.Mode), AllowedUIDs: payload.Players, UpdatedAt: scope.Operation.StartedAt.UTC(), Command: command.Envelope.SemanticKey}
	if err := setting.Validate(); err != nil {
		return nil, operator.Refuse(CodeCatcherMode, catcherModeMessage(setting.Mode), nil)
	}
	if err := commands.Store.SaveCatcherSettingTx(ctx, scope.Tx, setting); err != nil {
		return nil, err
	}
	players := setting.AllowedUIDs
	if players == nil {
		players = []string{}
	}
	return CatcherResult{Mode: setting.Mode, Players: players, UpdatedAt: setting.UpdatedAt}, nil
}

// normalizeCatcherMode accepts the task's allow_list spelling as well as the
// GUI's and the owner answer's allow-list.
func normalizeCatcherMode(mode string) string {
	return strings.ReplaceAll(strings.TrimSpace(mode), "_", "-")
}

func catcherModeMessage(mode string) string {
	if mode == domain.ModeAllowList {
		return "allow-list mode needs 1 to 1000 distinct account uids and the other modes list none"
	}
	return "mode must be off, allow-list or everyone, and off or everyone lists no players"
}

func decodeOperatorPayload(payload json.RawMessage, target any) error {
	decoder := json.NewDecoder(bytes.NewReader(payload))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return err
	}
	var extra any
	if decoder.Decode(&extra) != io.EOF {
		return errors.New("trailing data after the payload")
	}
	return nil
}

// InboxFilter is the gm.list query.
type InboxFilter struct {
	Status   string
	ServerID int64
	PlayerID int64
	Limit    int
	Cursor   *domain.ThreadCursor
}

// InboxRow is one gm.list question with its player identity and answer.
type InboxRow struct {
	QuestionID      string     `json:"question_id"`
	PlayerID        int64      `json:"player_id"`
	AccountUID      string     `json:"account_uid"`
	PlayerName      string     `json:"player_name"`
	LogicalServerID int64      `json:"logical_server_id"`
	Message         string     `json:"message"`
	AskedAt         time.Time  `json:"asked_at"`
	Answered        bool       `json:"answered"`
	Answer          string     `json:"answer,omitempty"`
	AnsweredAt      *time.Time `json:"answered_at,omitempty"`
	Automatic       bool       `json:"automatic,omitempty"`
}

// InboxPage is the gm.list reply, newest first, plus the current catcher mode
// and the allow-list it stores, which the GM screen shows.
type InboxPage struct {
	Questions   []InboxRow `json:"questions"`
	NextCursor  string     `json:"next_cursor,omitempty"`
	CatcherMode string     `json:"catcher_mode"`
	AllowList   []string   `json:"allow_list"`
}

// OperatorReadService answers gm.list through the gmquestion store and the
// directory owner in one read-only transaction.
type OperatorReadService struct {
	Runner     tx.Runner
	Operations operation.Factory
	Store      Owner
	Directory  playerdirectory.OperatorReader
}

func (service OperatorReadService) Inbox(ctx context.Context, filter InboxFilter) (InboxPage, error) {
	if service.Runner.DB == nil || service.Store == nil || service.Directory == nil {
		return InboxPage{}, ErrUnavailable
	}
	if filter.Limit == 0 {
		filter.Limit = domain.DefaultPageLimit
	}
	if filter.Limit < 1 || filter.Limit > domain.MaxPageLimit {
		return InboxPage{}, operator.Refuse(operator.CodeReadInvalid, fmt.Sprintf("limit must be between 1 and %d", domain.MaxPageLimit), nil)
	}
	var answered *bool
	switch filter.Status {
	case "", inboxStatusAll:
	case inboxStatusUnanswered:
		value := false
		answered = &value
	case inboxStatusAnswered:
		value := true
		answered = &value
	default:
		return InboxPage{}, operator.Refuse(operator.CodeReadInvalid, "status must be all, unanswered or answered", nil)
	}
	query := domain.ThreadFilter{Answered: answered, Before: filter.Cursor, Limit: filter.Limit + 1}
	if filter.ServerID != 0 {
		query.Server = identity.LogicalServerID(filter.ServerID)
	}
	if filter.PlayerID != 0 {
		query.Player = identity.PlayerID(filter.PlayerID)
	}
	if query.Validate() != nil {
		return InboxPage{}, operator.Refuse(operator.CodeReadInvalid, "server_id and player_id must name a valid player on that server", nil)
	}
	current, err := service.Operations.New(policy.Set{})
	if err != nil {
		return InboxPage{}, err
	}
	var page InboxPage
	_, err = service.Runner.Run(ctx, current, readProfile("operator-gm-inbox-v1"), tx.Options{Isolation: tx.RepeatableRead, ReadOnly: true}, tx.RetryPolicy{MaxAttempts: 1}, nil, func(ctx context.Context, scope tx.Scope) error {
		page = InboxPage{}
		setting, err := service.Store.CatcherSettingTx(ctx, scope.Tx)
		if err != nil {
			return err
		}
		page.CatcherMode = setting.Mode
		page.AllowList = []string{}
		if setting.Mode == domain.ModeAllowList {
			page.AllowList = append(page.AllowList, setting.AllowedUIDs...)
		}
		threads, err := service.Store.ListThreadsTx(ctx, scope.Tx, query)
		if err != nil {
			return err
		}
		if len(threads) > filter.Limit {
			threads = threads[:filter.Limit]
			last := threads[len(threads)-1].Question
			page.NextCursor = formatInboxCursor(domain.ThreadCursor{AskedAt: last.AskedAt, Operation: last.Operation})
		}
		ids := make([]identity.PlayerID, 0, len(threads))
		seen := make(map[identity.PlayerID]struct{}, len(threads))
		for _, thread := range threads {
			if _, duplicate := seen[thread.Question.Player]; duplicate {
				continue
			}
			seen[thread.Question.Player] = struct{}{}
			ids = append(ids, thread.Question.Player)
		}
		players := make([]playerdirectory.OperatorPlayer, 0, len(ids))
		if len(ids) > 0 {
			loaded, err := service.Directory.OperatorPlayersTx(ctx, scope.Tx, ids)
			if err != nil {
				return err
			}
			if len(loaded) != len(ids) {
				return fmt.Errorf("gm question: a question names a missing player")
			}
			players = loaded
		}
		byPlayer := make(map[identity.PlayerID]playerdirectory.OperatorPlayer, len(players))
		for _, player := range players {
			byPlayer[player.PlayerID] = player
		}
		rows := make([]InboxRow, 0, len(threads))
		for _, thread := range threads {
			player := byPlayer[thread.Question.Player]
			row := InboxRow{
				QuestionID:      thread.Question.Operation.String(),
				PlayerID:        int64(thread.Question.Player),
				AccountUID:      player.AccountUID,
				PlayerName:      player.Name,
				LogicalServerID: int64(thread.Question.Server),
				Message:         thread.Question.Message,
				AskedAt:         thread.Question.AskedAt.UTC(),
			}
			if thread.Answer != nil {
				answeredAt := thread.Answer.AnsweredAt.UTC()
				row.Answered = true
				row.Answer = thread.Answer.Message
				row.AnsweredAt = &answeredAt
				row.Automatic = thread.Answer.Automatic
			}
			rows = append(rows, row)
		}
		page.Questions = rows
		return nil
	})
	return page, err
}

// ParseInboxCursor reads the opaque position gm.list returned.
func ParseInboxCursor(text string) (*domain.ThreadCursor, error) {
	when, operation, found := strings.Cut(text, "|")
	if !found || operation == "" {
		return nil, operator.Refuse(operator.CodeReadInvalid, "cursor is not an (asked_at, question_id) position", nil)
	}
	askedAt, err := time.Parse(time.RFC3339Nano, when)
	if err != nil {
		return nil, operator.Refuse(operator.CodeReadInvalid, fmt.Sprintf("cursor time %q is not RFC3339: %v", when, err), nil)
	}
	identifier, err := ids.ParseUUID(operation)
	if err != nil {
		return nil, operator.Refuse(operator.CodeReadInvalid, "cursor question id is not a UUID", nil)
	}
	return &domain.ThreadCursor{AskedAt: askedAt.UTC(), Operation: identifier}, nil
}

func formatInboxCursor(cursor domain.ThreadCursor) string {
	return cursor.AskedAt.UTC().Format(time.RFC3339Nano) + "|" + cursor.Operation.String()
}

func readProfile(name string) tx.Profile {
	return tx.Profile{Name: name, AcquireTimeout: 500 * time.Millisecond, LockTimeout: 500 * time.Millisecond, StatementTimeout: 1500 * time.Millisecond, TransactionTimeout: 2 * time.Second, CleanupTimeout: 500 * time.Millisecond, ReconcileTimeout: 500 * time.Millisecond, OperationTimeout: 3 * time.Second}
}
