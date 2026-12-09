package operatorgrant

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	appi5 "gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/application/operator"
	"gxb.local/backend/v2/internal/application/operatorcatalog"
	"gxb.local/backend/v2/internal/application/playerdirectory"
	"gxb.local/backend/v2/internal/domain/economy"
	"gxb.local/backend/v2/internal/domain/grant"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/domain/player"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

const removeTestRevision = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

type removeTestContent struct{}

func (removeTestContent) ActiveRevision(context.Context, tx.Queryer) (string, error) {
	return removeTestRevision, nil
}
func (removeTestContent) ResolveResourceTx(context.Context, tx.Queryer, string, grant.Line) (appi5.ResourcePolicy, error) {
	return appi5.ResourcePolicy{}, errors.New("unexpected resource resolution")
}
func (removeTestContent) ResolveProgressionPolicyTx(context.Context, tx.Queryer, string) (player.ProgressionPolicy, error) {
	return player.ProgressionPolicy{}, errors.New("unexpected progression resolution")
}
func (removeTestContent) ResolveFunctionGatePolicyTx(context.Context, tx.Queryer, string) (appi5.FunctionGatePolicy, error) {
	return appi5.FunctionGatePolicy{}, errors.New("unexpected gate resolution")
}
func (removeTestContent) ResolvePetStarterPolicyTx(context.Context, tx.Queryer, string) (appi5.PetStarterPolicy, error) {
	return appi5.PetStarterPolicy{}, errors.New("unexpected pet resolution")
}
func (removeTestContent) ResolveObjective(context.Context, string, string, int64, string) (appi5.ObjectiveDefinition, error) {
	return appi5.ObjectiveDefinition{}, errors.New("unexpected objective resolution")
}
func (removeTestContent) ResolveObjectiveTx(context.Context, tx.Queryer, string, string, int64, string) (appi5.ObjectiveDefinition, error) {
	return appi5.ObjectiveDefinition{}, errors.New("unexpected objective resolution")
}

type removeTestDirectory struct{ missing int64 }

func (removeTestDirectory) FindPlayersTx(context.Context, tx.Queryer, playerdirectory.OperatorFind) ([]playerdirectory.OperatorPlayer, error) {
	return nil, nil
}
func (directory removeTestDirectory) OperatorPlayerTx(_ context.Context, _ tx.Queryer, player identity.PlayerID) (playerdirectory.OperatorPlayer, bool, error) {
	if int64(player) == directory.missing {
		return playerdirectory.OperatorPlayer{}, false, nil
	}
	return playerdirectory.OperatorPlayer{PlayerID: player}, true, nil
}
func (removeTestDirectory) OperatorPlayersTx(context.Context, tx.Queryer, []identity.PlayerID) ([]playerdirectory.OperatorPlayer, error) {
	return nil, nil
}

type removeTestSessions struct{ live []identity.SessionID }

func (sessions removeTestSessions) FindLiveSessionIDsForPlayersTx(context.Context, tx.Queryer, []identity.PlayerID) ([]identity.SessionID, error) {
	return sessions.live, nil
}

type removeTestStacks struct {
	order *[]string
	held  map[int64]int64
	err   error
}

func (stacks removeTestStacks) AdjustStackTx(_ context.Context, _ tx.Tx, _ identity.ActorContext, _ grant.SourceIdentity, itemID, delta int64, _ operation.Context) (appi5.StackOwnerAdjustmentResult, error) {
	*stacks.order = append(*stacks.order, "stack:"+strconv.FormatInt(itemID, 10))
	if stacks.err != nil {
		return appi5.StackOwnerAdjustmentResult{}, stacks.err
	}
	before := stacks.held[itemID]
	return appi5.StackOwnerAdjustmentResult{ItemID: itemID, Delta: delta, BeforeQuantity: before, AfterQuantity: before + delta, ReceiptID: "receipt-" + strconv.FormatInt(itemID, 10)}, nil
}

type removeTestScalars struct {
	order *[]string
	held  map[string]int64
}

func (scalars removeTestScalars) DebitScalarTx(_ context.Context, _ tx.Tx, _ identity.PlayerID, key string, amount int64, _ time.Time) (economy.ScalarBalance, error) {
	*scalars.order = append(*scalars.order, "scalar:"+key)
	held := scalars.held[key]
	if held < amount {
		return economy.ScalarBalance{}, &economy.InsufficientBalanceError{ResourceKey: key, Held: held, Asked: amount}
	}
	scalars.held[key] = held - amount
	return economy.ScalarBalance{ResourceKey: key, Amount: held - amount, StateVersion: 2}, nil
}

type removeTestTemporals struct {
	order *[]string
	held  map[string]int64
}

func (temporals removeTestTemporals) DebitTemporalTx(_ context.Context, _ tx.Tx, _ identity.PlayerID, key string, amount int64, _ operation.Context) (economy.TemporalState, error) {
	*temporals.order = append(*temporals.order, "temporal:"+key)
	held := temporals.held[key]
	if held < amount {
		return economy.TemporalState{}, &economy.InsufficientBalanceError{ResourceKey: key, Held: held, Asked: amount}
	}
	temporals.held[key] = held - amount
	return economy.TemporalState{ResourceKey: key, StoredAmount: held - amount, StateVersion: 2}, nil
}

func (removeTestTemporals) TemporalBalanceTx(context.Context, tx.Tx, identity.PlayerID, string, operation.Context) (int64, error) {
	return 0, errors.New("unexpected temporal balance")
}

type removeTestTransaction struct{ statements []string }

func (transaction *removeTestTransaction) QueryRow(context.Context, string, ...any) tx.Row {
	return fakeRow{}
}
func (transaction *removeTestTransaction) Exec(_ context.Context, statement string, params ...any) (tx.CommandTag, error) {
	transaction.statements = append(transaction.statements, statement)
	return fakeTag(0), nil
}
func (transaction *removeTestTransaction) Commit(context.Context) error   { return nil }
func (transaction *removeTestTransaction) Rollback(context.Context) error { return nil }

func removeTestCatalogue(t *testing.T) operatorcatalog.Document {
	t.Helper()
	document, err := operatorcatalog.Build([]operatorcatalog.Resource{
		{DefinitionKey: "stack_item:50001010", Class: "STACK_ITEM", Activation: "ENABLED_R4", ItemID: 50001010},
		{DefinitionKey: "scalar_currency:mana", Class: "SCALAR_CURRENCY", Activation: "ENABLED_R4", ResourceKey: "mana"},
		{DefinitionKey: "temporal:energy", Class: "TEMPORAL", Activation: "ENABLED_R5", ResourceKey: "energy"},
		{DefinitionKey: "player_exp:exp", Class: "PLAYER_EXP", Activation: "ENABLED_R5", ResourceKey: "exp"},
	}, nil, time.Unix(100, 0))
	if err != nil {
		t.Fatal(err)
	}
	return document
}

func removeTestCommand(t *testing.T, payload any) operator.Command {
	t.Helper()
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	command, err := operator.NewCommand(CommandRemoveItems, removeTestEnvelope(), raw)
	if err != nil {
		t.Fatal(err)
	}
	return command
}

func removeTestEnvelope() operator.Envelope {
	return operator.Envelope{Principal: "root-op", Role: operator.RoleRoot, Scope: "global", Reason: "native removal", SemanticKey: "remove-items-1"}
}

func removeTestScope(transaction tx.Tx) tx.Scope {
	return tx.Scope{Tx: transaction, Operation: operation.Context{StartedAt: time.Unix(500, 0)}}
}

func removeTestCommands(t *testing.T, order *[]string, stacks removeTestStacks, scalars removeTestScalars, temporals removeTestTemporals, sessions RemoveSessionReader) RemoveCommands {
	t.Helper()
	return RemoveCommands{Catalogue: removeTestCatalogue(t), Directory: removeTestDirectory{missing: 99}, Content: removeTestContent{}, Stacks: stacks, Scalars: scalars, Temporals: temporals, Sessions: sessions}
}

func removeTestPayload(logout *bool) map[string]any {
	return map[string]any{
		"player_id": int64(1),
		"lines": []map[string]any{
			{"resource_key": "stack_item:50001010", "quantity": int64(3)},
			{"resource_key": "temporal:energy", "quantity": int64(2)},
			{"resource_key": "scalar_currency:mana", "quantity": int64(5)},
		},
		"logout": logout,
	}
}

func TestRemoveItemsAppliesLinesInOwnerLockOrderAndAnswersByPayloadIndex(t *testing.T) {
	order := []string{}
	commands := removeTestCommands(t, &order, removeTestStacks{order: &order, held: map[int64]int64{50001010: 10}}, removeTestScalars{order: &order, held: map[string]int64{"mana": 20}}, removeTestTemporals{order: &order, held: map[string]int64{"energy": 7}}, removeTestSessions{live: []identity.SessionID{}})
	result, err := commands.removeHandler(context.Background(), removeTestScope(&removeTestTransaction{}), removeTestCommand(t, removeTestPayload(nil)))
	if err != nil {
		t.Fatal(err)
	}
	removal := result.(RemoveItemsResult)
	if strings.Join(order, ",") != "scalar:mana,temporal:energy,stack:50001010" {
		t.Fatalf("owner order = %v", order)
	}
	if removal.Logout != true || removal.SessionRevoked != false || removal.SemanticKey != "remove-items-1" {
		t.Fatalf("result = %+v", removal)
	}
	if len(removal.Lines) != 3 || removal.Lines[0].Balance != 7 || removal.Lines[1].Balance != 5 || removal.Lines[2].Balance != 15 {
		t.Fatalf("lines = %+v", removal.Lines)
	}
	if removal.Lines[0].ReceiptID != "receipt-50001010" {
		t.Fatalf("stack receipt = %q", removal.Lines[0].ReceiptID)
	}
}

func TestRemoveItemsRefusesOverHeldAndRollsBackEveryLine(t *testing.T) {
	order := []string{}
	stackErr := &economy.InsufficientBalanceError{ResourceKey: "stack_item:50001010", Held: 2, Asked: 3}
	transaction := &removeTestTransaction{}
	commands := removeTestCommands(t, &order, removeTestStacks{order: &order, err: stackErr}, removeTestScalars{order: &order, held: map[string]int64{"mana": 20}}, removeTestTemporals{order: &order, held: map[string]int64{"energy": 7}}, removeTestSessions{})
	_, err := commands.removeHandler(context.Background(), removeTestScope(transaction), removeTestCommand(t, removeTestPayload(nil)))
	var refusal *operator.Refusal
	if !errors.As(err, &refusal) || refusal.Code != CodeRemoveHeld {
		t.Fatalf("error = %v, want %s", err, CodeRemoveHeld)
	}
	detail, ok := refusal.Detail.(map[string]any)
	if !ok || detail["held"] != int64(2) || detail["asked"] != int64(3) || detail["resource_key"] != "stack_item:50001010" {
		t.Fatalf("detail = %+v", refusal.Detail)
	}
	if strings.Join(transaction.statements, ",") != "SAVEPOINT operator_remove_items,ROLLBACK TO SAVEPOINT operator_remove_items,RELEASE SAVEPOINT operator_remove_items" {
		t.Fatalf("statements = %v", transaction.statements)
	}
}

func TestRemoveItemsRefusesInvalidPayloads(t *testing.T) {
	order := []string{}
	commands := removeTestCommands(t, &order, removeTestStacks{order: &order}, removeTestScalars{order: &order}, removeTestTemporals{order: &order}, nil)
	base := func(lines []map[string]any) map[string]any {
		return map[string]any{"player_id": int64(1), "lines": lines}
	}
	line := func(key string, quantity int64) map[string]any {
		return map[string]any{"resource_key": key, "quantity": quantity}
	}
	tooMany := make([]map[string]any, 0, RemoveItemsMaxLines+1)
	for index := 0; index <= RemoveItemsMaxLines; index++ {
		tooMany = append(tooMany, line("stack_item:50001010", 1))
	}
	cases := []struct {
		name    string
		payload map[string]any
		code    string
	}{
		{"no lines", base(nil), CodeRemoveLines},
		{"too many lines", base(tooMany), CodeRemoveLines},
		{"zero quantity", base([]map[string]any{line("stack_item:50001010", 0)}), CodeRemoveQuantity},
		{"over maximum quantity", base([]map[string]any{line("stack_item:50001010", RemoveItemsMaxQuantity+1)}), CodeRemoveQuantity},
		{"duplicate key", base([]map[string]any{line("stack_item:50001010", 1), line("stack_item:50001010", 2)}), CodeRemoveKey},
		{"unknown key", base([]map[string]any{line("stack_item:404", 1)}), CodeRemoveKey},
		{"not removable", base([]map[string]any{line("player_exp:exp", 1)}), CodeRemoveKind},
		{"unknown player", map[string]any{"player_id": int64(99), "lines": []map[string]any{line("stack_item:50001010", 1)}}, operator.CodePlayerUnknown},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			_, err := commands.removeHandler(context.Background(), removeTestScope(&removeTestTransaction{}), removeTestCommand(t, testCase.payload))
			var refusal *operator.Refusal
			if !errors.As(err, &refusal) || refusal.Code != testCase.code {
				t.Fatalf("error = %v, want %s", err, testCase.code)
			}
		})
	}
}

func TestRemoveItemsSkipsTheSessionCheckWhenLogoutIsFalse(t *testing.T) {
	order := []string{}
	commands := removeTestCommands(t, &order, removeTestStacks{order: &order, held: map[int64]int64{50001010: 10}}, removeTestScalars{order: &order, held: map[string]int64{"mana": 20}}, removeTestTemporals{order: &order, held: map[string]int64{"energy": 7}}, nil)
	logout := false
	result, err := commands.removeHandler(context.Background(), removeTestScope(&removeTestTransaction{}), removeTestCommand(t, removeTestPayload(&logout)))
	if err != nil {
		t.Fatal(err)
	}
	if removal := result.(RemoveItemsResult); removal.Logout || removal.SessionRevoked {
		t.Fatalf("result = %+v", removal)
	}
}

func TestRemoveModuleDeclaresThePlayerCommand(t *testing.T) {
	module := RemoveCommands{}.Module()
	if module.ID != "player" || len(module.Commands) != 1 || module.Commands[0].Name != CommandRemoveItems || module.Commands[0].Handler != nil {
		t.Fatalf("module = %+v", module)
	}
	if _, registered := (RemoveCommands{}).Handlers()[CommandRemoveItems]; !registered {
		t.Fatal("player.remove_items is not registered")
	}
}
