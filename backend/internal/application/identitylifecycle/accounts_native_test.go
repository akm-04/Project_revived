//go:build postgres

package identitylifecycle_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"gxb.local/backend/v2/internal/adapters/postgres/identitystore"
	appidentity "gxb.local/backend/v2/internal/application/identitylifecycle"
	"gxb.local/backend/v2/internal/application/operator"
	"gxb.local/backend/v2/internal/foundation/clock"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/policy"
	"gxb.local/backend/v2/internal/foundation/tx"
)

func TestSetPasswordNativeEndToEnd(t *testing.T) {
	pool := sdkTestPool(t)
	ctx := context.Background()
	service := sdkTestService(pool)
	login := newSDKTestLogin(t)
	if _, err := service.Register(ctx, appidentity.SDKRegisterRequest{Login: login, Password: "old-secret", Repassword: "old-secret"}); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Login(ctx, appidentity.SDKLoginRequest{Login: login, Password: "old-secret"}); err != nil {
		t.Fatal(err)
	}
	normalized := appidentity.NormalizeSDKLogin(login)
	before := struct {
		hash    string
		changed time.Time
	}{}
	if err := pool.Raw().QueryRow(ctx, `SELECT password_hash,password_changed_at FROM sdk_logins WHERE login_normalized=$1`, normalized).Scan(&before.hash, &before.changed); err != nil {
		t.Fatal(err)
	}
	op, err := operation.Factory{Clock: clock.System{}}.New(policy.Set{})
	if err != nil {
		t.Fatal(err)
	}
	transaction, err := pool.Begin(ctx, tx.Options{Isolation: tx.Serializable})
	if err != nil {
		t.Fatal(err)
	}
	command, err := operator.NewCommand("accounts.set_password", operator.Envelope{Principal: "root", Role: operator.RoleRoot, Scope: "global", Reason: "native test", SemanticKey: "accounts-native"}, json.RawMessage(`{"login":"`+login+`","password":"new-secret"}`))
	if err != nil {
		t.Fatal(err)
	}
	reply, err := appidentity.SetPasswordCommands{Store: identitystore.Store{}}.Handlers()["accounts.set_password"](ctx, tx.Scope{Tx: transaction, Operation: op}, command)
	if err != nil {
		transaction.Rollback(ctx)
		t.Fatal(err)
	}
	if err := transaction.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	result, ok := reply.(appidentity.SetPasswordResult)
	if !ok || result.Login != login || result.Revoked != 1 {
		t.Fatalf("reply = %+v", reply)
	}
	var after struct {
		hash    string
		changed time.Time
	}
	if err := pool.Raw().QueryRow(ctx, `SELECT password_hash,password_changed_at FROM sdk_logins WHERE login_normalized=$1`, normalized).Scan(&after.hash, &after.changed); err != nil {
		t.Fatal(err)
	}
	if after.hash == before.hash || !after.changed.After(before.changed) {
		t.Fatalf("password record did not advance: hash equal=%v changed %v -> %v", after.hash == before.hash, before.changed, after.changed)
	}
	var live int64
	if err := pool.Raw().QueryRow(ctx, `SELECT count(*) FROM account_sessions s JOIN sdk_logins l ON l.account_id=s.account_id WHERE l.login_normalized=$1 AND s.revoked_at IS NULL`, normalized).Scan(&live); err != nil {
		t.Fatal(err)
	}
	if live != 0 {
		t.Fatalf("live sessions after the password change = %d", live)
	}
	if _, err := service.Login(ctx, appidentity.SDKLoginRequest{Login: login, Password: "old-secret"}); !errors.Is(err, appidentity.ErrSDKInvalidAccount) {
		t.Fatalf("the old password still logs in: %v", err)
	}
	if _, err := service.Login(ctx, appidentity.SDKLoginRequest{Login: login, Password: "new-secret"}); err != nil {
		t.Fatalf("the new password was refused: %v", err)
	}
}

func TestAccountsLoginsNativeSearchAndMasking(t *testing.T) {
	pool := sdkTestPool(t)
	ctx := context.Background()
	service := sdkTestService(pool)
	login := newSDKTestLogin(t)
	registered, err := service.Register(ctx, appidentity.SDKRegisterRequest{Login: login, Password: "old-secret", Repassword: "old-secret"})
	if err != nil {
		t.Fatal(err)
	}
	var accountID string
	if err := pool.Raw().QueryRow(ctx, `SELECT account_id::text FROM accounts WHERE account_uid=$1`, registered.UID).Scan(&accountID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Raw().Exec(ctx, `INSERT INTO players(player_id,account_id,logical_server_id,created_at,bootstrap_profile_version)VALUES(100001,$1,1,clock_timestamp(),'i11a-g51f-native')`, accountID); err != nil {
		t.Fatal(err)
	}
	reads := appidentity.AccountsReadService{Runner: tx.Runner{DB: pool}, Operations: operation.Factory{Clock: clock.System{}}, Store: identitystore.Store{}}
	page, err := reads.Logins(ctx, appidentity.SDKLoginFilter{Search: strings.ToUpper(login), Limit: 5})
	if err != nil {
		t.Fatal(err)
	}
	var found *appidentity.SDKLoginRow
	for index := range page.Logins {
		if strings.EqualFold(page.Logins[index].Login, login) {
			found = &page.Logins[index]
			break
		}
	}
	if found == nil {
		t.Fatalf("case-insensitive search did not find %q: %+v", login, page.Logins)
	}
	if found.AccountUID != registered.UID || found.Kind != appidentity.SDKAccountKindNormal || found.PasswordChangedAt.IsZero() {
		t.Fatalf("row = %+v", found)
	}
	if len(found.Players) != 1 || found.Players[0].PlayerID != 100001 || found.Players[0].ServerID != 1 {
		t.Fatalf("players = %+v", found.Players)
	}
	encoded, err := json.Marshal(found)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(strings.ToLower(string(encoded)), "password_hash") || strings.Contains(strings.ToLower(string(encoded)), "password_salt") {
		t.Fatalf("a login row carries password material: %s", encoded)
	}
}
