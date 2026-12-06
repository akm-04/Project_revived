package operator

import (
	"context"
	"errors"
	"testing"
	"time"

	"gxb.local/backend/v2/internal/domain/logicalserver"
	"gxb.local/backend/v2/internal/foundation/tx"
)

type fakeServerLifecycle struct {
	creation    ServerCreation
	retirement  ServerRetirement
	created     ServerCreate
	retired     ServerRetire
	createErr   error
	retireErr   error
	createCalls int
	retireCalls int
}

func (fake *fakeServerLifecycle) CreateServerTx(_ context.Context, _ tx.Tx, request ServerCreation) (ServerCreate, error) {
	fake.createCalls++
	fake.creation = request
	return fake.created, fake.createErr
}

func (fake *fakeServerLifecycle) RetireServerTx(_ context.Context, _ tx.Tx, request ServerRetirement) (ServerRetire, error) {
	fake.retireCalls++
	fake.retirement = request
	return fake.retired, fake.retireErr
}

func lifecycleHandlers(store ServerLifecycleWriter, at time.Time) map[string]Handler {
	return ServerLifecycleCommands{Store: store, Clock: func() time.Time { return at }}.Handlers()
}

func TestServerCreateHandlerCreatesInsideTheTransaction(t *testing.T) {
	at := time.Unix(1_800_000_000, 0).UTC()
	store := &fakeServerLifecycle{created: ServerCreate{ServerID: 5, Name: "Sakura", Visible: true, TimeZone: "GMT+8"}}
	result, err := lifecycleHandlers(store, at)["server.create"](context.Background(), tx.Scope{Tx: inventoryTx{}}, Command{Payload: []byte(`{"name":" Sakura ","visible":true}`)})
	if err != nil {
		t.Fatal(err)
	}
	if store.creation.Name != "Sakura" || !store.creation.Visible || store.creation.TimeZone != logicalserver.DefaultTimeZone || !store.creation.At.Equal(at) {
		t.Fatalf("owner saw %+v", store.creation)
	}
	created, ok := result.(ServerCreate)
	if !ok || created.ServerID != 5 || created.TimeZone != "GMT+8" {
		t.Fatalf("result = %+v", result)
	}
}

func TestServerCreateHandlerRefusesBadPayloads(t *testing.T) {
	cases := map[string]string{
		"missing name":    `{"visible":true}`,
		"blank name":      `{"name":"   ","visible":true}`,
		"too long":        `{"name":"abcdefghijklmnopq","visible":true}`,
		"missing visible": `{"name":"Alpha"}`,
		"unknown field":   `{"name":"Alpha","visible":true,"extra":1}`,
		"not an object":   `[]`,
	}
	for name, payload := range cases {
		t.Run(name, func(t *testing.T) {
			store := &fakeServerLifecycle{}
			_, err := lifecycleHandlers(store, time.Unix(1, 0))["server.create"](context.Background(), tx.Scope{Tx: inventoryTx{}}, Command{Payload: []byte(payload)})
			var refusal *Refusal
			if !errors.As(err, &refusal) || refusal.Code != CodePayloadInvalid {
				t.Fatalf("payload %s: err = %v", payload, err)
			}
			if store.createCalls != 0 {
				t.Fatal("the owner was called for a refused payload")
			}
		})
	}
}

func TestServerRetireHandlerRetiresInsideTheTransaction(t *testing.T) {
	at := time.Unix(1_800_000_000, 0).UTC()
	retiredAt := at
	store := &fakeServerLifecycle{retired: ServerRetire{ServerID: 5, Name: "Sakura", RetiredAt: retiredAt, VisibleServers: 4}}
	result, err := lifecycleHandlers(store, at)["server.retire"](context.Background(), tx.Scope{Tx: inventoryTx{}}, Command{Payload: []byte(`{"server_id":5,"confirm_name":"Sakura"}`)})
	if err != nil {
		t.Fatal(err)
	}
	if store.retirement.ServerID != 5 || store.retirement.ConfirmName != "Sakura" || !store.retirement.At.Equal(at) {
		t.Fatalf("owner saw %+v", store.retirement)
	}
	retired, ok := result.(ServerRetire)
	if !ok || retired.VisibleServers != 4 {
		t.Fatalf("result = %+v", result)
	}
}

func TestServerRetireHandlerRefusesBadPayloads(t *testing.T) {
	cases := map[string]string{
		"zero id":         `{"server_id":0,"confirm_name":"Sakura"}`,
		"missing confirm": `{"server_id":5}`,
		"empty confirm":   `{"server_id":5,"confirm_name":""}`,
		"unknown field":   `{"server_id":5,"confirm_name":"Sakura","extra":1}`,
	}
	for name, payload := range cases {
		t.Run(name, func(t *testing.T) {
			store := &fakeServerLifecycle{}
			_, err := lifecycleHandlers(store, time.Unix(1, 0))["server.retire"](context.Background(), tx.Scope{Tx: inventoryTx{}}, Command{Payload: []byte(payload)})
			var refusal *Refusal
			if !errors.As(err, &refusal) || refusal.Code != CodePayloadInvalid {
				t.Fatalf("payload %s: err = %v", payload, err)
			}
			if store.retireCalls != 0 {
				t.Fatal("the owner was called for a refused payload")
			}
		})
	}
}

func TestServerRetireHandlerMapsOwnerRefusals(t *testing.T) {
	cases := []struct {
		name string
		err  error
		code string
	}{
		{name: "minimum visible", err: &logicalserver.MinimumVisibleServersError{Minimum: 4, Visible: 4}, code: CodeServerMinimumVisible},
		{name: "name mismatch", err: ErrServerNameMismatch, code: CodePayloadInvalid},
		{name: "missing server", err: &ServerNotFoundError{ServerID: 5}, code: CodeServerNotFound},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			store := &fakeServerLifecycle{retireErr: test.err}
			_, err := lifecycleHandlers(store, time.Unix(1, 0))["server.retire"](context.Background(), tx.Scope{Tx: inventoryTx{}}, Command{Payload: []byte(`{"server_id":5,"confirm_name":"Sakura"}`)})
			var refusal *Refusal
			if !errors.As(err, &refusal) || refusal.Code != test.code {
				t.Fatalf("err = %v", err)
			}
		})
	}
}

func TestServerModuleDeclaresCreateAndRetire(t *testing.T) {
	module := ServerModule()
	create := module.Commands[commandIndex(module.Commands, "server.create")]
	if create.Class != ClassLive || len(create.Fields) != 2 || !create.Fields[0].Required || create.Fields[1].Type != FieldBool || !create.Fields[1].Required {
		t.Fatalf("server.create = %+v", create)
	}
	retire := module.Commands[commandIndex(module.Commands, "server.retire")]
	if retire.Class != ClassMaintenance || len(retire.Fields) != 2 || !retire.Fields[0].Required || retire.Fields[1].Name != "confirm_name" || !retire.Fields[1].Required {
		t.Fatalf("server.retire = %+v", retire)
	}
}
