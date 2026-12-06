package gmquestion

import (
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/domain/logicalserver"
	"gxb.local/backend/v2/internal/foundation/ids"
)

const MaxMessageBytes = 4096
const HistoryLimit = 100

var ErrQuestion = errors.New("gm question: invalid inquiry")

// ErrNotAllowed is the catcher's permanent refusal: allow-list mode does not
// serve this account.
var ErrNotAllowed = errors.New("gm question: catcher does not serve this player")

type Question struct {
	Operation ids.UUID
	Player    identity.PlayerID
	Server    identity.LogicalServerID
	Message   string
	AskedAt   time.Time
}

func (question Question) Validate() error {
	if question.Operation.IsZero() || !question.Player.Valid() || !question.Server.Valid() || logicalserver.PlayerRegion(question.Player) != question.Server || question.AskedAt.IsZero() || question.AskedAt.Unix() < 0 {
		return ErrQuestion
	}
	if len(question.Message) > MaxMessageBytes || !utf8.ValidString(question.Message) || strings.TrimSpace(question.Message) == "" || strings.ContainsRune(question.Message, 0) {
		return ErrQuestion
	}
	return nil
}

const (
	// TurnedOffAnswer is the automatic reply the owner records for a new
	// question while the catcher is off (owner answer 2026-11-22, G2).
	TurnedOffAnswer = "Functionality turned off!"
	// AutomaticCommand is the answer's command label when no operator sent it.
	AutomaticCommand = "catcher-off"

	ModeOff       = "off"
	ModeAllowList = "allow-list"
	ModeEveryone  = "everyone"

	MaxAnswerBytes = 4096
	// DefaultPageLimit and MaxPageLimit bound the operator inbox page;
	// MaxThreadRows lets a page fetch one row past it to learn there is more.
	DefaultPageLimit = 50
	MaxPageLimit     = 200
	MaxThreadRows    = MaxPageLimit + 1
	// MaxAllowedUIDs bounds one allow-list setting.
	MaxAllowedUIDs = 1000
)

var ErrAnswer = errors.New("gm question: invalid answer")
var ErrCatcher = errors.New("gm question: invalid catcher mode")

// Answer is one owner answer row served after its question in MID 4 with
// talker_id 10000. Command is the operator command key, or AutomaticCommand
// when the catcher wrote it.
type Answer struct {
	Question   ids.UUID
	Message    string
	AnsweredAt time.Time
	Command    string
	Automatic  bool
}

func (answer Answer) Validate() error {
	if answer.Question.IsZero() || answer.AnsweredAt.IsZero() || answer.AnsweredAt.Unix() < 0 {
		return ErrAnswer
	}
	if len(answer.Message) > MaxAnswerBytes || !utf8.ValidString(answer.Message) || strings.TrimSpace(answer.Message) == "" || strings.ContainsRune(answer.Message, 0) {
		return ErrAnswer
	}
	if answer.Command == "" || len(answer.Command) > 128 || !utf8.ValidString(answer.Command) {
		return ErrAnswer
	}
	return nil
}

// CatcherSetting is the one global G2 switch. AllowedUIDs is read only in
// allow-list mode and holds account uids, the identity the GUI and the
// requirement name.
type CatcherSetting struct {
	Mode        string
	AllowedUIDs []string
	UpdatedAt   time.Time
	Command     string
}

func (setting CatcherSetting) Validate() error {
	switch setting.Mode {
	case ModeOff, ModeEveryone:
		if len(setting.AllowedUIDs) != 0 {
			return ErrCatcher
		}
	case ModeAllowList:
		if len(setting.AllowedUIDs) == 0 || len(setting.AllowedUIDs) > MaxAllowedUIDs {
			return ErrCatcher
		}
	default:
		return ErrCatcher
	}
	seen := make(map[string]struct{}, len(setting.AllowedUIDs))
	for _, uid := range setting.AllowedUIDs {
		if uid == "" || len(uid) > 128 || strings.TrimSpace(uid) != uid || !utf8.ValidString(uid) {
			return ErrCatcher
		}
		if _, duplicate := seen[uid]; duplicate {
			return ErrCatcher
		}
		seen[uid] = struct{}{}
	}
	if setting.UpdatedAt.IsZero() || setting.Command == "" || len(setting.Command) > 128 || !utf8.ValidString(setting.Command) {
		return ErrCatcher
	}
	return nil
}

// Allows reports whether the catcher serves this account in allow-list mode.
func (setting CatcherSetting) Allows(accountUID string) bool {
	if setting.Mode != ModeAllowList {
		return setting.Mode == ModeEveryone
	}
	for _, uid := range setting.AllowedUIDs {
		if uid == accountUID {
			return true
		}
	}
	return false
}

// Thread is one question with its answer when one exists. Threads are the
// unit MID 4 and the operator inbox render.
type Thread struct {
	Question Question
	Answer   *Answer
}

// ThreadCursor is the (asked_at, operation) position of the last row, newest
// first.
type ThreadCursor struct {
	AskedAt   time.Time
	Operation ids.UUID
}

// ThreadFilter is the bounded inbox query. A zero Player or Server means any;
// Operation narrows to one question; Answered filters by answer presence.
type ThreadFilter struct {
	Player    identity.PlayerID
	Server    identity.LogicalServerID
	Answered  *bool
	Operation *ids.UUID
	Before    *ThreadCursor
	Limit     int
}

func (filter ThreadFilter) Validate() error {
	if filter.Limit < 1 || filter.Limit > MaxThreadRows {
		return ErrQuestion
	}
	if filter.Player != 0 && !filter.Player.Valid() {
		return ErrQuestion
	}
	if filter.Server != 0 && !filter.Server.Valid() {
		return ErrQuestion
	}
	if filter.Player != 0 && filter.Server != 0 && logicalserver.PlayerRegion(filter.Player) != filter.Server {
		return ErrQuestion
	}
	if filter.Operation != nil && filter.Operation.IsZero() {
		return ErrQuestion
	}
	if filter.Before != nil && (filter.Before.AskedAt.IsZero() || filter.Before.Operation.IsZero()) {
		return ErrQuestion
	}
	return nil
}
