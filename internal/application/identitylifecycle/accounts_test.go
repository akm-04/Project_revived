package identitylifecycle

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"gxb.local/backend/v2/internal/application/operator"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/clock"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

type fakeAccountsStore struct {
	readRows    []SDKLoginRow
	lastFilter  SDKLoginFilter
	record      *SDKLoginRecord
	account     identity.Account
	changed     bool
	updateCalls int
	update      struct {
		normalized string
		account    identity.AccountID
		algorithm  string
		iterations int
		salt       string
		hash       string
		at         time.Time
	}
	lastFind   string
	sessions   []identity.SessionID
	lastList   identity.AccountID
	revokeCall struct {
		ids    []identity.SessionID
		reason string
	}
}

func (store *fakeAccountsStore) ListSDKLoginsTx(_ context.Context, _ tx.Queryer, filter SDKLoginFilter) ([]SDKLoginRow, error) {
	store.lastFilter = filter
	return store.readRows, nil
}

func (store *fakeAccountsStore) FindSDKLoginTx(_ context.Context, _ tx.Queryer, normalized string) (*SDKLoginRecord, error) {
	store.lastFind = normalized
	return store.record, nil
}

func (store *fakeAccountsStore) LockAccountTx(context.Context, tx.Tx, identity.AccountID) (identity.Account, error) {
	return store.account, nil
}

func (store *fakeAccountsStore) UpdateSDKLoginPasswordTx(_ context.Context, _ tx.Tx, normalized string, account identity.AccountID, algorithm string, iterations int, saltHex, hashHex string, at time.Time) (bool, error) {
	store.updateCalls++
	store.update = struct {
		normalized string
		account    identity.AccountID
		algorithm  string
		iterations int
		salt       string
		hash       string
		at         time.Time
	}{normalized, account, algorithm, iterations, saltHex, hashHex, at}
	return store.changed, nil
}

func (store *fakeAccountsStore) ListLiveSessionIDsForAccountTx(_ context.Context, _ tx.Queryer, account identity.AccountID, _ identity.SessionID, limit int) ([]identity.SessionID, error) {
	store.lastList = account
	if len(store.sessions) > limit {
		return store.sessions[:limit], nil
	}
	batch := store.sessions
	store.sessions = nil
	return batch, nil
}

func (store *fakeAccountsStore) RevokeSessionsTx(_ context.Context, _ tx.Tx, sessions []identity.SessionID, _ time.Time, reason string) (int64, error) {
	store.revokeCall.ids = append(store.revokeCall.ids, sessions...)
	store.revokeCall.reason = reason
	return int64(len(sessions)), nil
}

func accountsTestScope(at time.Time) tx.Scope {
	return tx.Scope{Tx: &testTx{}, Operation: operation.Context{StartedAt: at}}
}

func accountsTestCommand(t *testing.T, payload string) operator.Command {
	t.Helper()
	command, err := operator.NewCommand("accounts.set_password", operator.Envelope{Principal: "root", Role: operator.RoleRoot, Scope: "global", Reason: "test", SemanticKey: "accounts-key"}, json.RawMessage(payload))
	if err != nil {
		t.Fatal(err)
	}
	return command
}

func TestSetPasswordRefusesInvalidPayloads(t *testing.T) {
	at := time.Unix(1000, 0).UTC()
	cases := map[string]struct {
		payload string
		store   *fakeAccountsStore
		code    string
	}{
		"empty login":         {`{"login":"","password":"secret-1"}`, &fakeAccountsStore{}, operator.CodePayloadInvalid},
		"short password":      {`{"login":"a@b","password":"12345"}`, &fakeAccountsStore{}, operator.CodePayloadInvalid},
		"long password":       {`{"login":"a@b","password":"` + strings.Repeat("x", 129) + `"}`, &fakeAccountsStore{}, operator.CodePayloadInvalid},
		"unknown field":       {`{"login":"a@b","password":"secret-1","extra":1}`, &fakeAccountsStore{}, operator.CodePayloadInvalid},
		"unknown login":       {`{"login":"a@b","password":"secret-1"}`, &fakeAccountsStore{}, CodeAccountUnknown},
		"guest login":         {`{"login":"a@b","password":"secret-1"}`, &fakeAccountsStore{record: &SDKLoginRecord{Account: SDKAccountRecord{Kind: SDKAccountKindGuest}}}, CodeAccountGuest},
		"update lost the row": {`{"login":"a@b","password":"secret-1"}`, &fakeAccountsStore{record: &SDKLoginRecord{Account: SDKAccountRecord{Kind: SDKAccountKindNormal}}, changed: false}, CodeAccountUnknown},
	}
	for name, testCase := range cases {
		commands := SetPasswordCommands{Store: testCase.store}
		_, err := commands.setPasswordHandler(context.Background(), accountsTestScope(at), accountsTestCommand(t, testCase.payload))
		var refusal *operator.Refusal
		if !errors.As(err, &refusal) || refusal.Code != testCase.code {
			t.Fatalf("%s: err = %v, want %s", name, err, testCase.code)
		}
	}
}

func TestSetPasswordWritesTheRecordAndRevokesLiveSessions(t *testing.T) {
	at := time.Unix(1000, 0).UTC()
	accountUUID, err := ids.NewUUID()
	if err != nil {
		t.Fatal(err)
	}
	firstUUID, err := ids.NewUUID()
	if err != nil {
		t.Fatal(err)
	}
	secondUUID, err := ids.NewUUID()
	if err != nil {
		t.Fatal(err)
	}
	accountID, err := identity.AccountIDFrom(accountUUID)
	if err != nil {
		t.Fatal(err)
	}
	firstSession, err := identity.SessionIDFrom(firstUUID)
	if err != nil {
		t.Fatal(err)
	}
	secondSession, err := identity.SessionIDFrom(secondUUID)
	if err != nil {
		t.Fatal(err)
	}
	store := &fakeAccountsStore{
		record:   &SDKLoginRecord{Display: "Player@Example.com", Account: SDKAccountRecord{ID: accountID, Kind: SDKAccountKindNormal}},
		account:  identity.Account{ID: accountID},
		changed:  true,
		sessions: []identity.SessionID{firstSession, secondSession},
	}
	commands := SetPasswordCommands{Store: store}
	reply, err := commands.setPasswordHandler(context.Background(), accountsTestScope(at), accountsTestCommand(t, `{"login":"  Player@Example.COM ","password":"new-secret"}`))
	if err != nil {
		t.Fatal(err)
	}
	result, ok := reply.(SetPasswordResult)
	if !ok {
		t.Fatalf("reply = %T", reply)
	}
	if result.Login != "Player@Example.com" || result.Revoked != 2 || !result.PasswordChangedAt.Equal(at) {
		t.Fatalf("result = %+v", result)
	}
	if store.lastFind != "player@example.com" || store.update.normalized != "player@example.com" {
		t.Fatalf("login was not normalized: find=%q update=%q", store.lastFind, store.update.normalized)
	}
	if store.update.account != accountID || store.update.algorithm != SDKPasswordAlgorithm || store.update.iterations != SDKPasswordIterations {
		t.Fatalf("update = %+v", store.update)
	}
	if store.update.salt == "" || store.update.hash == "" || store.revokeCall.reason != identity.RevocationReasonOperatorPasswordChange {
		t.Fatalf("salt/hash/reason = %q %q %q", store.update.salt, store.update.hash, store.revokeCall.reason)
	}
	if len(store.revokeCall.ids) != 2 {
		t.Fatalf("revoked = %+v", store.revokeCall.ids)
	}
	audit, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(audit), "new-secret") || strings.Contains(strings.ToLower(string(audit)), "password_hash") {
		t.Fatalf("the bus audit carries password material: %s", audit)
	}
}

func TestAccountsLoginsPagesAndFillsTheCursor(t *testing.T) {
	store := &fakeAccountsStore{readRows: []SDKLoginRow{
		{Login: "a@example.com", LoginNormalized: "a@example.com"},
		{Login: "b@example.com", LoginNormalized: "b@example.com"},
		{Login: "c@example.com", LoginNormalized: "c@example.com"},
	}}
	service := AccountsReadService{Runner: tx.Runner{DB: &testBeginner{}}, Operations: operation.Factory{Clock: clock.System{}}, Store: store}
	page, err := service.Logins(context.Background(), SDKLoginFilter{Limit: 2})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Logins) != 2 || page.NextAfter != "b@example.com" {
		t.Fatalf("page = %+v", page)
	}
	if store.lastFilter.Limit != 3 {
		t.Fatalf("store limit = %d, want the page size plus one", store.lastFilter.Limit)
	}
}

func TestAccountsLoginsRefusesAnOutOfRangeLimit(t *testing.T) {
	service := AccountsReadService{Runner: tx.Runner{DB: &testBeginner{}}, Operations: operation.Factory{Clock: clock.System{}}, Store: &fakeAccountsStore{}}
	for _, limit := range []int{-1, maxSDKLoginLimit + 1} {
		_, err := service.Logins(context.Background(), SDKLoginFilter{Limit: limit})
		var refusal *operator.Refusal
		if !errors.As(err, &refusal) || refusal.Code != operator.CodeReadInvalid {
			t.Fatalf("limit %d err = %v", limit, err)
		}
	}
}

func TestAccountsModuleDeclaresTheLoginsReadAndSetPassword(t *testing.T) {
	module := SetPasswordCommands{}.Module()
	if module.ID != "accounts" || len(module.Reads) != 1 || module.Reads[0].Name != "accounts.logins" {
		t.Fatalf("module = %+v", module)
	}
	if len(module.Commands) != 1 || module.Commands[0].Name != "accounts.set_password" || module.Commands[0].Class != operator.ClassLive {
		t.Fatalf("commands = %+v", module.Commands)
	}
	if len(module.Commands[0].Fields) != 2 || module.Commands[0].Fields[0].Name != "login" || !module.Commands[0].Fields[0].Required || module.Commands[0].Fields[1].Name != "password" || !module.Commands[0].Fields[1].Required {
		t.Fatalf("fields = %+v", module.Commands[0].Fields)
	}
	if _, err := module.BindCommands(SetPasswordCommands{}.Handlers()); err != nil {
		t.Fatalf("the declared command has no handler: %v", err)
	}
}
