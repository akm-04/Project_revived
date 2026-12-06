package identitylifecycle

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"gxb.local/backend/v2/internal/application/operator"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/policy"
	"gxb.local/backend/v2/internal/foundation/tx"
)

const (
	// CodeAccountUnknown is accounts.set_password's permanent refusal for a
	// login that does not exist.
	CodeAccountUnknown = "OPERATOR_ACCOUNT_UNKNOWN"
	// CodeAccountGuest is accounts.set_password's permanent refusal for a guest
	// account, which has no password to change.
	CodeAccountGuest = "OPERATOR_ACCOUNT_GUEST"

	SDKPasswordMinimumLength = 6
	SDKPasswordMaximumLength = 128

	defaultSDKLoginLimit = 50
	maxSDKLoginLimit     = 200
)

func readProfile(name string) tx.Profile {
	return tx.Profile{Name: name, AcquireTimeout: 2 * time.Second, LockTimeout: 2 * time.Second, StatementTimeout: 5 * time.Second, TransactionTimeout: 8 * time.Second, CleanupTimeout: 2 * time.Second, ReconcileTimeout: 5 * time.Second, OperationTimeout: 12 * time.Second}
}

// SDKLoginFilter is the bounded accounts.logins query. Search matches the
// display or normalized login case-insensitively; After is the next_after
// cursor of the previous page.
type SDKLoginFilter struct {
	Search string
	After  string
	Limit  int
}

// SDKLoginPlayer is one player id and logical server of a login's account.
type SDKLoginPlayer struct {
	PlayerID int64 `json:"player_id"`
	ServerID int64 `json:"server_id"`
}

// SDKLoginRow is one accounts.logins row. It never carries password material.
type SDKLoginRow struct {
	Login             string           `json:"login"`
	LoginNormalized   string           `json:"-"`
	AccountUID        string           `json:"account_uid"`
	Kind              string           `json:"kind"`
	CreatedAt         time.Time        `json:"created_at"`
	PasswordChangedAt time.Time        `json:"password_changed_at"`
	Players           []SDKLoginPlayer `json:"players"`
}

// SDKLoginPage is the accounts.logins reply.
type SDKLoginPage struct {
	Logins    []SDKLoginRow `json:"logins"`
	NextAfter string        `json:"next_after,omitempty"`
}

// SDKLoginReader is the identity owner's bounded login read port.
type SDKLoginReader interface {
	ListSDKLoginsTx(context.Context, tx.Queryer, SDKLoginFilter) ([]SDKLoginRow, error)
}

// AccountsReadService answers accounts.logins in one read-only transaction.
type AccountsReadService struct {
	Runner     tx.Runner
	Operations operation.Factory
	Store      SDKLoginReader
}

// Logins lists logins with their account and players, one page at a time.
func (s AccountsReadService) Logins(ctx context.Context, filter SDKLoginFilter) (SDKLoginPage, error) {
	if s.Store == nil || s.Runner.DB == nil {
		return SDKLoginPage{}, ErrServicePortsIncomplete
	}
	if filter.Limit == 0 {
		filter.Limit = defaultSDKLoginLimit
	}
	if filter.Limit < 1 || filter.Limit > maxSDKLoginLimit {
		return SDKLoginPage{}, operator.Refuse(operator.CodeReadInvalid, fmt.Sprintf("limit must be between 1 and %d", maxSDKLoginLimit), nil)
	}
	if utf8.RuneCountInString(filter.Search) > 320 {
		return SDKLoginPage{}, operator.Refuse(operator.CodeReadInvalid, "login search is too long", nil)
	}
	requested := filter.Limit
	filter.Limit = requested + 1
	current, err := s.Operations.New(policy.Set{})
	if err != nil {
		return SDKLoginPage{}, err
	}
	var rows []SDKLoginRow
	_, err = s.Runner.Run(ctx, current, readProfile("operator-accounts-logins-v1"), tx.Options{Isolation: tx.RepeatableRead, ReadOnly: true}, tx.RetryPolicy{MaxAttempts: 1}, nil, func(ctx context.Context, scope tx.Scope) error {
		loaded, readErr := s.Store.ListSDKLoginsTx(ctx, scope.Tx, filter)
		if readErr == nil {
			rows = loaded
		}
		return readErr
	})
	if err != nil {
		return SDKLoginPage{}, err
	}
	page := SDKLoginPage{Logins: make([]SDKLoginRow, 0, min(len(rows), requested))}
	if len(rows) > requested {
		rows = rows[:requested]
		page.NextAfter = rows[len(rows)-1].LoginNormalized
	}
	page.Logins = append(page.Logins, rows...)
	return page, nil
}

// SDKPasswordSetter is the identity owner's password-change write port. Every
// method runs in the operator bus transaction.
type SDKPasswordSetter interface {
	FindSDKLoginTx(context.Context, tx.Queryer, string) (*SDKLoginRecord, error)
	LockAccountTx(context.Context, tx.Tx, identity.AccountID) (identity.Account, error)
	UpdateSDKLoginPasswordTx(context.Context, tx.Tx, string, identity.AccountID, string, int, string, string, time.Time) (bool, error)
	ListLiveSessionIDsForAccountTx(context.Context, tx.Queryer, identity.AccountID, identity.SessionID, int) ([]identity.SessionID, error)
	RevokeSessionsTx(context.Context, tx.Tx, []identity.SessionID, time.Time, string) (int64, error)
}

// SetPasswordResult is the accounts.set_password reply. It names the login and
// never the password.
type SetPasswordResult struct {
	Login             string    `json:"login"`
	PasswordChangedAt time.Time `json:"password_changed_at"`
	Revoked           int64     `json:"revoked"`
}

type setPasswordPayload struct {
	Login    string `json:"login"`
	Password string `json:"password"`
}

// SetPasswordCommands applies accounts.set_password.
type SetPasswordCommands struct {
	Store SDKPasswordSetter
}

// Module is the accounts module (G51 F5): the login list and the password
// change command.
func (commands SetPasswordCommands) Module() operator.Module {
	return operator.Module{
		ID:         "accounts",
		Title:      "Accounts",
		Role:       operator.RoleRoot,
		LogChannel: "account",
		Screen:     operator.Screen{Tab: "Accounts", Columns: []string{"login", "account_uid", "kind", "created_at", "password_changed_at"}},
		Reads: []operator.Read{
			{Name: "accounts.logins", Help: "Player logins with their account, kind, dates and player ids/servers; search matches the login text ignoring case.", Fields: []operator.Field{
				operator.NewField("login", operator.FieldString, false, "login text to search, ignoring case"),
				operator.NewField("limit", operator.FieldInt, false, "page size").Bounded(1, maxSDKLoginLimit),
				operator.NewField("cursor", operator.FieldString, false, "next_after of the previous page"),
			}},
		},
		Commands: []operator.CommandSpec{
			{Name: "accounts.set_password", Class: operator.ClassLive, Help: "Set a login's password and revoke every live session of that account. The login must be a normal account.", Fields: []operator.Field{
				operator.NewField("login", operator.FieldString, true, "the login to change"),
				operator.NewField("password", operator.FieldString, true, "6 to 128 characters"),
			}, Handler: commands.setPasswordHandler},
		},
	}
}

// Handlers registers accounts.set_password on the operator bus.
func (commands SetPasswordCommands) Handlers() map[string]operator.Handler {
	return map[string]operator.Handler{"accounts.set_password": commands.setPasswordHandler}
}

func (commands SetPasswordCommands) setPasswordHandler(ctx context.Context, scope tx.Scope, command operator.Command) (any, error) {
	if commands.Store == nil || scope.Tx == nil {
		return nil, operator.ErrUnavailable
	}
	var payload setPasswordPayload
	decoder := json.NewDecoder(bytes.NewReader(command.Payload))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&payload); err != nil {
		return nil, operator.Refuse(operator.CodePayloadInvalid, "the payload must be {login, password}", nil)
	}
	login := strings.TrimSpace(payload.Login)
	if login == "" {
		return nil, operator.Refuse(operator.CodePayloadInvalid, "login is required", nil)
	}
	length := utf8.RuneCountInString(payload.Password)
	if length < SDKPasswordMinimumLength || length > SDKPasswordMaximumLength {
		return nil, operator.Refuse(operator.CodePayloadInvalid, fmt.Sprintf("password must be between %d and %d characters", SDKPasswordMinimumLength, SDKPasswordMaximumLength), nil)
	}
	password, err := newSDKPasswordRecord(payload.Password)
	if err != nil {
		return nil, err
	}
	normalized := NormalizeSDKLogin(login)
	record, err := commands.Store.FindSDKLoginTx(ctx, scope.Tx, normalized)
	if err != nil {
		return nil, err
	}
	if record == nil {
		return nil, operator.Refuse(CodeAccountUnknown, "the login does not exist", nil)
	}
	if record.Account.Kind == SDKAccountKindGuest {
		return nil, operator.Refuse(CodeAccountGuest, "a guest account has no password to change", nil)
	}
	account, err := commands.Store.LockAccountTx(ctx, scope.Tx, record.Account.ID)
	if err != nil {
		return nil, err
	}
	if account.ID != record.Account.ID {
		return nil, errors.New("identity: the login changed account")
	}
	at := scope.Operation.StartedAt.UTC()
	changed, err := commands.Store.UpdateSDKLoginPasswordTx(ctx, scope.Tx, normalized, account.ID, password.algorithm, password.iterations, password.salt, password.hash, at)
	if err != nil {
		return nil, err
	}
	if !changed {
		return nil, operator.Refuse(CodeAccountUnknown, "the login does not exist", nil)
	}
	revoked, err := commands.revokeLiveSessions(ctx, scope.Tx, account.ID, at)
	if err != nil {
		return nil, err
	}
	return SetPasswordResult{Login: record.Display, PasswordChangedAt: at, Revoked: revoked}, nil
}

func (commands SetPasswordCommands) revokeLiveSessions(ctx context.Context, transaction tx.Tx, account identity.AccountID, at time.Time) (int64, error) {
	var revoked int64
	var after identity.SessionID
	for {
		batch, err := commands.Store.ListLiveSessionIDsForAccountTx(ctx, transaction, account, after, LogoutBatchSize)
		if err != nil {
			return 0, err
		}
		if len(batch) == 0 {
			return revoked, nil
		}
		after = batch[len(batch)-1]
		count, err := commands.Store.RevokeSessionsTx(ctx, transaction, batch, at, identity.RevocationReasonOperatorPasswordChange)
		if err != nil {
			return 0, err
		}
		revoked += count
		if len(batch) < LogoutBatchSize {
			return revoked, nil
		}
	}
}
