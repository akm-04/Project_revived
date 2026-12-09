package operator

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"gxb.local/backend/v2/internal/application/playerdata"
	"gxb.local/backend/v2/internal/foundation/tx"
)

type fakeAccountCloner struct {
	request playerdata.CloneRequest
	result  playerdata.CloneResult
	err     error
}

func (fake *fakeAccountCloner) Clone(_ context.Context, _ tx.Tx, request playerdata.CloneRequest, _ time.Time) (playerdata.CloneResult, error) {
	fake.request = request
	return fake.result, fake.err
}

func callAccountClone(t *testing.T, cloner AccountCloner, payload string) (any, error) {
	t.Helper()
	return CloneAccountHandler(cloner)(context.Background(), tx.Scope{Tx: inventoryTx{}}, Command{Payload: []byte(payload)})
}

func TestAccountCloneHandlerPassesTheFiveFields(t *testing.T) {
	cloner := &fakeAccountCloner{result: playerdata.CloneResult{PlayerID: 200042, AccountUID: "uid", LogicalServerID: 2, Name: "Clone", Tables: 3, Rows: 9}}
	result, err := callAccountClone(t, cloner, `{"source_player_id":100001,"target_server":2,"login":"clone-one","password":"secret-1","name":"Clone"}`)
	if err != nil {
		t.Fatal(err)
	}
	if cloner.request.SourcePlayerID != 100001 || cloner.request.TargetServerID != 2 || cloner.request.Login != "clone-one" || cloner.request.Password != "secret-1" || cloner.request.Name != "Clone" {
		t.Fatalf("cloner saw %+v", cloner.request)
	}
	clone, ok := result.(playerdata.CloneResult)
	if !ok || clone.PlayerID != 200042 || clone.Name != "Clone" {
		t.Fatalf("result = %+v", result)
	}
}

func TestAccountCloneHandlerRefusesWithOwnerCodes(t *testing.T) {
	cases := map[string]struct {
		err  error
		code string
	}{
		"source": {playerdata.ErrCloneSourceUnknown, CodePlayerUnknown},
		"server": {playerdata.ErrCloneTargetServerGone, CodeServerNotFound},
		"closed": {playerdata.ErrCloneTargetServerClosed, CodeCloneRefused},
		"login":  {playerdata.ErrCloneLoginExists, CodeLoginExists},
		"name":   {playerdata.ErrCloneNameInvalid, CodeCloneRefused},
		"input":  {&playerdata.CloneRefusal{Reason: "password must be 6 to 128 characters"}, CodeCloneRefused},
	}
	for name, testCase := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := callAccountClone(t, &fakeAccountCloner{err: testCase.err}, `{"source_player_id":1,"target_server":2,"login":"a","password":"secret-1","name":"Aa"}`)
			var refusal *Refusal
			if !errors.As(err, &refusal) || refusal.Code != testCase.code || refusal.Message == "" {
				t.Fatalf("err = %v, want refusal %s", err, testCase.code)
			}
		})
	}
}

func TestAccountCloneHandlerRejectsUnknownPayloadFields(t *testing.T) {
	_, err := callAccountClone(t, &fakeAccountCloner{}, `{"source_player_id":1,"target_server":2,"login":"a","password":"secret-1","name":"Aa","extra":1}`)
	var refusal *Refusal
	if !errors.As(err, &refusal) || refusal.Code != CodePayloadInvalid {
		t.Fatalf("err = %v", err)
	}
}

func TestAccountCloneHandlerNeverEchoesThePassword(t *testing.T) {
	cloner := &fakeAccountCloner{result: playerdata.CloneResult{PlayerID: 1}}
	result, err := callAccountClone(t, cloner, `{"source_player_id":1,"target_server":2,"login":"a","password":"hunter2-secret","name":"Aa"}`)
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encoded), "hunter2-secret") {
		t.Fatalf("reply leaked the password: %s", encoded)
	}
}

func TestAccountsModuleDeclaresClone(t *testing.T) {
	module := AccountsModule()
	index := commandIndex(module.Commands, "accounts.clone")
	if index < 0 {
		t.Fatalf("accounts.clone is not declared: %+v", module.Commands)
	}
	command := module.Commands[index]
	if command.Class != ClassLive || len(command.Fields) != 5 {
		t.Fatalf("accounts.clone = %+v", command)
	}
	if module.ID != "accounts" || module.Title != "Accounts" {
		t.Fatalf("module = %+v", module)
	}
}
