package operator

import (
	"context"
	"errors"
	"testing"
	"time"

	"gxb.local/backend/v2/internal/application/playerdirectory"
	appplayerdisplay "gxb.local/backend/v2/internal/application/playerdisplay"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

type playerRenameFakeDirectory struct {
	player playerdirectory.OperatorPlayer
	exists bool
	err    error
}

func (fake playerRenameFakeDirectory) FindPlayersTx(context.Context, tx.Queryer, playerdirectory.OperatorFind) ([]playerdirectory.OperatorPlayer, error) {
	return nil, errors.New("unused")
}

func (playerRenameFakeDirectory) OperatorPlayersTx(context.Context, tx.Queryer, []identity.PlayerID) ([]playerdirectory.OperatorPlayer, error) {
	return nil, nil
}

func (fake playerRenameFakeDirectory) OperatorPlayerTx(context.Context, tx.Queryer, identity.PlayerID) (playerdirectory.OperatorPlayer, bool, error) {
	return fake.player, fake.exists, fake.err
}

type playerRenameFakeWriter struct {
	result appplayerdisplay.OperatorRenameResult
	err    error
	got    struct {
		server identity.LogicalServerID
		player identity.PlayerID
		name   string
		at     time.Time
	}
}

func (fake *playerRenameFakeWriter) OperatorRenameTx(_ context.Context, _ tx.Tx, server identity.LogicalServerID, playerID identity.PlayerID, name string, at time.Time) (appplayerdisplay.OperatorRenameResult, error) {
	fake.got.server, fake.got.player, fake.got.name, fake.got.at = server, playerID, name, at
	return fake.result, fake.err
}

type playerRenameNopTx struct{}

func (playerRenameNopTx) QueryRow(context.Context, string, ...any) tx.Row { panic("unused") }
func (playerRenameNopTx) Exec(context.Context, string, ...any) (tx.CommandTag, error) {
	panic("unused")
}
func (playerRenameNopTx) Commit(context.Context) error   { return nil }
func (playerRenameNopTx) Rollback(context.Context) error { return nil }

func playerRenameScope(at time.Time) tx.Scope {
	return tx.Scope{Tx: playerRenameNopTx{}, Operation: operation.Context{StartedAt: at}}
}

func playerRenameCommand(t *testing.T, payload string) Command {
	t.Helper()
	command, err := NewCommand("player.rename", Envelope{Principal: "root", Role: RoleRoot, Scope: "global", Reason: "test", SemanticKey: "rename-key"}, []byte(payload))
	if err != nil {
		t.Fatal(err)
	}
	return command
}

func TestPlayerRenameHandlerPassesTheServerAndBothNames(t *testing.T) {
	at := time.Unix(5000, 0).UTC()
	directory := playerRenameFakeDirectory{exists: true, player: playerdirectory.OperatorPlayer{PlayerID: identity.PlayerID(700001), LogicalServerID: identity.LogicalServerID(7)}}
	writer := &playerRenameFakeWriter{result: appplayerdisplay.OperatorRenameResult{PlayerID: 700001, OldName: "Before", NewName: "After"}}
	handler := PlayerRenameHandler(directory, writer)
	reply, err := handler(context.Background(), playerRenameScope(at), playerRenameCommand(t, `{"player_id":700001,"name":"After"}`))
	if err != nil {
		t.Fatal(err)
	}
	result, ok := reply.(appplayerdisplay.OperatorRenameResult)
	if !ok || result.OldName != "Before" || result.NewName != "After" {
		t.Fatalf("reply = %+v", reply)
	}
	if writer.got.server != identity.LogicalServerID(7) || writer.got.player != identity.PlayerID(700001) || writer.got.name != "After" || !writer.got.at.Equal(at) {
		t.Fatalf("writer received %+v", writer.got)
	}
}

func TestPlayerRenameHandlerRefusesUnknownPlayersAndBadPayloads(t *testing.T) {
	cases := map[string]struct {
		payload   string
		directory playerRenameFakeDirectory
		writer    *playerRenameFakeWriter
		code      string
	}{
		"unknown player": {`{"player_id":700001,"name":"After"}`, playerRenameFakeDirectory{}, &playerRenameFakeWriter{}, CodePlayerUnknown},
		"zero player id": {`{"player_id":0,"name":"After"}`, playerRenameFakeDirectory{}, &playerRenameFakeWriter{}, CodePayloadInvalid},
		"unknown field":  {`{"player_id":7,"name":"After","cost":0}`, playerRenameFakeDirectory{exists: true}, &playerRenameFakeWriter{}, CodePayloadInvalid},
		"invalid name":   {`{"player_id":7,"name":"x"}`, playerRenameFakeDirectory{exists: true, player: playerdirectory.OperatorPlayer{PlayerID: 7, LogicalServerID: 1}}, &playerRenameFakeWriter{err: appplayerdisplay.ErrRequest}, CodePayloadInvalid},
		"display moved":  {`{"player_id":7,"name":"After"}`, playerRenameFakeDirectory{exists: true, player: playerdirectory.OperatorPlayer{PlayerID: 7, LogicalServerID: 1}}, &playerRenameFakeWriter{err: appplayerdisplay.ErrConflict}, CodePlayerRenameConflict},
	}
	for name, testCase := range cases {
		handler := PlayerRenameHandler(testCase.directory, testCase.writer)
		_, err := handler(context.Background(), playerRenameScope(time.Unix(5000, 0).UTC()), playerRenameCommand(t, testCase.payload))
		var refusal *Refusal
		if !errors.As(err, &refusal) || refusal.Code != testCase.code {
			t.Fatalf("%s: err = %v, want %s", name, err, testCase.code)
		}
	}
}

func TestPlayerModuleDeclaresTheRenameCommand(t *testing.T) {
	module := PlayerModule()
	index := commandIndex(module.Commands, "player.rename")
	if index < 0 {
		t.Fatalf("player.rename is not declared: %+v", module.Commands)
	}
	command := module.Commands[index]
	if command.Class != ClassLive || len(command.Fields) != 2 || command.Fields[0].Name != "player_id" || !command.Fields[0].Required || command.Fields[1].Name != "name" || !command.Fields[1].Required {
		t.Fatalf("player.rename = %+v", command)
	}
	if _, err := module.BindCommands(map[string]Handler{"player.rename": PlayerRenameHandler(nil, nil)}); err != nil {
		t.Fatalf("the declared command has no handler: %v", err)
	}
}
