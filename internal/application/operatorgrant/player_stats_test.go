package operatorgrant

import (
	"context"
	"errors"
	"testing"
	"time"

	"gxb.local/backend/v2/internal/application/commerceprivilege"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/application/operator"
	"gxb.local/backend/v2/internal/application/playerdirectory"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

type statsDirectory struct {
	player playerdirectory.OperatorPlayer
	exists bool
}

func (statsDirectory) FindPlayersTx(context.Context, tx.Queryer, playerdirectory.OperatorFind) ([]playerdirectory.OperatorPlayer, error) {
	return nil, errors.New("unused")
}

func (statsDirectory) OperatorPlayersTx(context.Context, tx.Queryer, []identity.PlayerID) ([]playerdirectory.OperatorPlayer, error) {
	return nil, nil
}

func (fake statsDirectory) OperatorPlayerTx(context.Context, tx.Queryer, identity.PlayerID) (playerdirectory.OperatorPlayer, bool, error) {
	return fake.player, fake.exists, nil
}

type statsProgressionOwner struct {
	result appi5.OperatorProgressionResult
	err    error
	got    struct {
		admin      appi5.AdminOperator
		player     identity.PlayerID
		level      int64
		exp        *int64
		commandKey string
	}
}

func (fake *statsProgressionOwner) OperatorSetProgressionTx(_ context.Context, _ tx.Tx, admin appi5.AdminOperator, playerID identity.PlayerID, level int64, exp *int64, commandKey string, _ operation.Context) (appi5.OperatorProgressionResult, error) {
	fake.got.admin, fake.got.player, fake.got.level, fake.got.exp, fake.got.commandKey = admin, playerID, level, exp, commandKey
	return fake.result, fake.err
}

type statsVIPOwner struct {
	result commerceprivilege.OperatorVIPResult
	err    error
	got    struct {
		admin      appi5.AdminOperator
		player     identity.PlayerID
		server     identity.LogicalServerID
		level      int64
		commandKey string
	}
}

func (fake *statsVIPOwner) OperatorSetVIPTx(_ context.Context, _ tx.Tx, admin appi5.AdminOperator, playerID identity.PlayerID, serverID identity.LogicalServerID, level int64, commandKey string, _ operation.Context) (commerceprivilege.OperatorVIPResult, error) {
	fake.got.admin, fake.got.player, fake.got.server, fake.got.level, fake.got.commandKey = admin, playerID, serverID, level, commandKey
	return fake.result, fake.err
}

type statsNopTx struct{}

func (statsNopTx) QueryRow(context.Context, string, ...any) tx.Row { panic("unused") }
func (statsNopTx) Exec(context.Context, string, ...any) (tx.CommandTag, error) {
	panic("unused")
}
func (statsNopTx) Commit(context.Context) error   { return nil }
func (statsNopTx) Rollback(context.Context) error { return nil }

func statsScope() tx.Scope {
	return tx.Scope{Tx: statsNopTx{}, Operation: operation.Context{StartedAt: time.Unix(5000, 0).UTC()}}
}

func statsCommand(t *testing.T, name, payload string) operator.Command {
	t.Helper()
	command, err := operator.NewCommand(name, operator.Envelope{Principal: "root", Role: operator.RoleRoot, Scope: "global", Reason: "test", SemanticKey: "stats-key"}, []byte(payload))
	if err != nil {
		t.Fatal(err)
	}
	return command
}

func statsFixturePlayer() statsDirectory {
	return statsDirectory{exists: true, player: playerdirectory.OperatorPlayer{PlayerID: 700001, LogicalServerID: 7}}
}

func TestSetLevelHandlerAppliesTheTargetAndPassesTheCommandKey(t *testing.T) {
	owner := &statsProgressionOwner{result: appi5.OperatorProgressionResult{PlayerID: 700001, Level: 12, Exp: 300, Direction: "UP"}}
	commands := PlayerStatsCommands{Directory: statsFixturePlayer(), Progression: owner}
	reply, err := commands.setLevelHandler(context.Background(), statsScope(), statsCommand(t, CommandSetLevel, `{"target":{"player_ids":[700001]},"level":12,"exp":300}`))
	if err != nil {
		t.Fatal(err)
	}
	result, ok := reply.(appi5.OperatorProgressionResult)
	if !ok || result.Level != 12 || result.Direction != "UP" {
		t.Fatalf("reply = %+v", reply)
	}
	if owner.got.player != 700001 || owner.got.level != 12 || owner.got.exp == nil || *owner.got.exp != 300 || owner.got.commandKey != "stats-key" || owner.got.admin.ReasonCode != "test" {
		t.Fatalf("owner received %+v", owner.got)
	}
}

func TestSetLevelHandlerOmitsAnAbsentExp(t *testing.T) {
	owner := &statsProgressionOwner{}
	commands := PlayerStatsCommands{Directory: statsFixturePlayer(), Progression: owner}
	if _, err := commands.setLevelHandler(context.Background(), statsScope(), statsCommand(t, CommandSetLevel, `{"target":{"player_ids":[700001]},"level":5}`)); err != nil {
		t.Fatal(err)
	}
	if owner.got.exp != nil {
		t.Fatalf("absent exp passed as %d", *owner.got.exp)
	}
}

func TestSetLevelHandlerRefusesBadPayloadsAndOwnerRanges(t *testing.T) {
	cases := map[string]struct {
		payload string
		dir     statsDirectory
		owner   *statsProgressionOwner
		code    string
	}{
		"zero player":    {`{"target":{"player_ids":[0]},"level":5}`, statsFixturePlayer(), &statsProgressionOwner{}, operator.CodePayloadInvalid},
		"bulk target":    {`{"target":{"player_ids":[700001,700002]},"level":5}`, statsFixturePlayer(), &statsProgressionOwner{}, operator.CodePayloadInvalid},
		"server target":  {`{"target":{"server_id":7},"level":5}`, statsFixturePlayer(), &statsProgressionOwner{}, operator.CodePayloadInvalid},
		"missing target": {`{"level":5}`, statsFixturePlayer(), &statsProgressionOwner{}, operator.CodePayloadInvalid},
		"unknown field":  {`{"target":{"player_ids":[700001]},"level":5,"vip":1}`, statsFixturePlayer(), &statsProgressionOwner{}, operator.CodePayloadInvalid},
		"unknown player": {`{"target":{"player_ids":[700001]},"level":5}`, statsDirectory{}, &statsProgressionOwner{}, operator.CodePlayerUnknown},
		"level low":      {`{"target":{"player_ids":[700001]},"level":0}`, statsFixturePlayer(), &statsProgressionOwner{}, CodeSetLevelRange},
		"level high":     {`{"target":{"player_ids":[700001]},"level":101}`, statsFixturePlayer(), &statsProgressionOwner{}, CodeSetLevelRange},
		"exp negative":   {`{"target":{"player_ids":[700001]},"level":5,"exp":-1}`, statsFixturePlayer(), &statsProgressionOwner{}, CodeSetLevelExp},
		"exp above cap":  {`{"target":{"player_ids":[700001]},"level":5,"exp":613615}`, statsFixturePlayer(), &statsProgressionOwner{}, CodeSetLevelExp},
		"owner level":    {`{"target":{"player_ids":[700001]},"level":100}`, statsFixturePlayer(), &statsProgressionOwner{err: appi5.ErrOperatorProgressionLevel}, CodeSetLevelRange},
		"owner exp":      {`{"target":{"player_ids":[700001]},"level":5,"exp":1}`, statsFixturePlayer(), &statsProgressionOwner{err: appi5.ErrOperatorProgressionExp}, CodeSetLevelExp},
	}
	for name, testCase := range cases {
		commands := PlayerStatsCommands{Directory: testCase.dir, Progression: testCase.owner}
		_, err := commands.setLevelHandler(context.Background(), statsScope(), statsCommand(t, CommandSetLevel, testCase.payload))
		var refusal *operator.Refusal
		if !errors.As(err, &refusal) || refusal.Code != testCase.code {
			t.Fatalf("%s: err = %v, want %s", name, err, testCase.code)
		}
	}
}

func TestSetVIPHandlerPassesTheServerAndTargetLevel(t *testing.T) {
	owner := &statsVIPOwner{result: commerceprivilege.OperatorVIPResult{PlayerID: 700001, VIPLevel: 5, Charge: 3000}}
	commands := PlayerStatsCommands{Directory: statsFixturePlayer(), VIP: owner}
	reply, err := commands.setVIPHandler(context.Background(), statsScope(), statsCommand(t, CommandSetVIP, `{"target":{"player_ids":[700001]},"vip_level":5}`))
	if err != nil {
		t.Fatal(err)
	}
	result, ok := reply.(commerceprivilege.OperatorVIPResult)
	if !ok || result.VIPLevel != 5 || result.Charge != 3000 {
		t.Fatalf("reply = %+v", reply)
	}
	if owner.got.player != 700001 || owner.got.server != 7 || owner.got.level != 5 || owner.got.commandKey != "stats-key" {
		t.Fatalf("owner received %+v", owner.got)
	}
}

func TestSetVIPHandlerRefusesBadLevels(t *testing.T) {
	cases := map[string]struct {
		payload string
		owner   *statsVIPOwner
		code    string
	}{
		"above catalog":  {`{"target":{"player_ids":[700001]},"vip_level":16}`, &statsVIPOwner{}, CodeSetVIPRange},
		"below zero":     {`{"target":{"player_ids":[700001]},"vip_level":-1}`, &statsVIPOwner{}, CodeSetVIPRange},
		"owner range":    {`{"target":{"player_ids":[700001]},"vip_level":15}`, &statsVIPOwner{err: commerceprivilege.ErrOperatorVIPLevel}, CodeSetVIPRange},
		"owner conflict": {`{"target":{"player_ids":[700001]},"vip_level":3}`, &statsVIPOwner{err: commerceprivilege.ErrOperatorVIPConflict}, CodeSetVIPConflict},
	}
	for name, testCase := range cases {
		commands := PlayerStatsCommands{Directory: statsFixturePlayer(), VIP: testCase.owner}
		_, err := commands.setVIPHandler(context.Background(), statsScope(), statsCommand(t, CommandSetVIP, testCase.payload))
		var refusal *operator.Refusal
		if !errors.As(err, &refusal) || refusal.Code != testCase.code {
			t.Fatalf("%s: err = %v, want %s", name, err, testCase.code)
		}
	}
}

func TestPlayerStatsModuleMergesIntoPlayers(t *testing.T) {
	module := operator.MergeModules([]operator.Module{operator.PlayerModule()}, []operator.Module{PlayerStatsCommands{}.Module()})[0]
	bound, err := module.BindCommands(PlayerStatsCommands{}.Handlers())
	if err != nil {
		t.Fatal(err)
	}
	found := map[string]bool{}
	for _, command := range bound.Commands {
		if command.Name == CommandSetLevel || command.Name == CommandSetVIP {
			if command.Handler == nil {
				t.Fatalf("%s has no handler", command.Name)
			}
			found[command.Name] = true
		}
	}
	if !found[CommandSetLevel] || !found[CommandSetVIP] {
		t.Fatalf("merged module commands = %+v", bound.Commands)
	}
}
