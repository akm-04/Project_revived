//go:build postgres

package playerdisplay_test

import (
	"context"
	"encoding/json"
	"reflect"
	"strconv"
	"testing"

	"gxb.local/backend/v2/internal/adapters/operatorcatalog"
	pg "gxb.local/backend/v2/internal/adapters/postgres"
	"gxb.local/backend/v2/internal/adapters/postgres/contentstore"
	"gxb.local/backend/v2/internal/adapters/postgres/i4store"
	"gxb.local/backend/v2/internal/adapters/postgres/i5store"
	"gxb.local/backend/v2/internal/adapters/postgres/identitystore"
	"gxb.local/backend/v2/internal/adapters/postgres/kernelstore"
	"gxb.local/backend/v2/internal/adapters/postgres/operatorstore"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/application/operator"
	"gxb.local/backend/v2/internal/application/operatorgrant"
	"gxb.local/backend/v2/internal/domain/grant"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/clock"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/receipt"
	"gxb.local/backend/v2/internal/foundation/tx"
)

const m5StackItemID = int64(50001010)

func m5RemoveCommands(t *testing.T, p *pg.Pool) operatorgrant.RemoveCommands {
	t.Helper()
	catalogue, err := operatorcatalog.Load(clock.System{}.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	return operatorgrant.RemoveCommands{
		Catalogue: catalogue,
		Directory: i4store.PlayerDirectoryReader{Queryer: p},
		Content:   contentstore.Store{Queryer: p},
		Stacks:    compositeI5(p),
		Scalars:   appi5.CrossOwner{Store: i5store.Store{Queryer: p}, FloorPolicies: contentstore.Store{Queryer: p}},
		Temporals: compositeI5(p),
		Sessions:  identitystore.Store{},
	}
}

func m5Command(t *testing.T, key string, payload any) operator.Command {
	t.Helper()
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	command, err := operator.NewCommand(operatorgrant.CommandRemoveItems, operator.Envelope{Principal: "root-op", Role: operator.RoleRoot, Scope: "global", Reason: "M5 native removal", SemanticKey: key}, raw)
	if err != nil {
		t.Fatal(err)
	}
	return command
}

func m5ScalarBalance(t *testing.T, p *pg.Pool, player identity.PlayerID, key string) int64 {
	t.Helper()
	balance, found, err := (i5store.Store{}).ReadScalarTx(context.Background(), p, player, key)
	if err != nil || !found {
		t.Fatalf("scalar %s = %+v found=%v err=%v", key, balance, found, err)
	}
	return balance.Amount
}

func m5TemporalBalance(t *testing.T, p *pg.Pool, player identity.PlayerID, key string) int64 {
	t.Helper()
	state, found, err := (i5store.Store{}).ReadTemporalTx(context.Background(), p, player, key)
	if err != nil || !found {
		t.Fatalf("temporal %s = %+v found=%v err=%v", key, state, found, err)
	}
	return state.StoredAmount
}

func TestI11AM5RemoveItemsSettlesEveryOwnerAndReplays(t *testing.T) {
	p := pool(t)
	revision := installed(t, p)
	player := bornActor(t, p)
	if _, err := compositeI5(p).AdminGrant(ctx, authority().Operator, player.PlayerID, "m5-seed", "I11A_M5_NATIVE", []grant.Line{
		{Kind: grant.StackItem, ItemID: m5StackItemID, Amount: 5},
		{Kind: grant.ScalarCurrency, ResourceKey: "mana", Amount: 100},
		{Kind: grant.Temporal, ResourceKey: "energy", Amount: 10},
	}, opPinned(revision)); err != nil {
		t.Fatalf("seed grant: %v", err)
	}
	energyBefore := m5TemporalBalance(t, p, player.PlayerID, "energy")
	commands := m5RemoveCommands(t, p)
	bus := operator.Bus{Runner: tx.Runner{DB: p}, Clock: clock.System{}, Store: operatorstore.Store{}, Handlers: commands.Handlers()}
	key, err := ids.NewUUID()
	if err != nil {
		t.Fatal(err)
	}
	command := m5Command(t, key.String(), map[string]any{
		"player_id": int64(player.PlayerID),
		"lines": []map[string]any{
			{"resource_key": "stack_item:50001010", "quantity": int64(2)},
			{"resource_key": "scalar_currency:mana", "quantity": int64(30)},
			{"resource_key": "temporal:energy", "quantity": int64(2)},
		},
		"logout": false,
	})
	outcome, err := bus.Execute(ctx, command)
	if err != nil {
		t.Fatal(err)
	}
	var result operatorgrant.RemoveItemsResult
	if err := json.Unmarshal(outcome.Result, &result); err != nil {
		t.Fatal(err)
	}
	if outcome.Replayed || result.Logout || result.PlayerID != int64(player.PlayerID) || len(result.Lines) != 3 {
		t.Fatalf("first result = %+v replayed=%v", result, outcome.Replayed)
	}
	if result.Lines[0].Balance != 3 || result.Lines[1].Balance != 70 || result.Lines[2].Balance != energyBefore-2 {
		t.Fatalf("line balances = %+v energyBefore=%d", result.Lines, energyBefore)
	}
	if got := stackQuantity(t, p, player.PlayerID, m5StackItemID); got != 3 {
		t.Fatalf("stack = %d", got)
	}
	if got := m5ScalarBalance(t, p, player.PlayerID, "mana"); got != 70 {
		t.Fatalf("mana = %d", got)
	}
	if got := m5TemporalBalance(t, p, player.PlayerID, "energy"); got != energyBefore-2 {
		t.Fatalf("energy = %d, want %d", got, energyBefore-2)
	}
	source := grant.SourceIdentity{Domain: "operator", Operation: "remove-items", BusinessKey: key.String(), Occurrence: "0", PolicyVersion: operatorgrant.RemoveItemsPolicyVersion}
	stackReceiptIdentity := receipt.Identity{OwnerKind: "player", OwnerKey: strconv.FormatInt(int64(player.PlayerID), 10), Domain: "stack", Operation: "adjust", SemanticKey: source.SemanticKey() + ":" + strconv.FormatInt(m5StackItemID, 10)}
	saved, found, err := (kernelstore.Reader{Queryer: p}).Find(ctx, stackReceiptIdentity)
	var receiptResult appi5.StackOwnerAdjustmentResult
	if err != nil || !found || json.Unmarshal(saved.ResultPayload, &receiptResult) != nil || saved.ID.String() != result.Lines[0].ReceiptID || receiptResult.AfterQuantity != 3 || receiptResult.BeforeQuantity != 5 {
		t.Fatalf("stack receipt = %+v found=%v err=%v payload=%s", saved, found, err, saved.ResultPayload)
	}
	for resource, want := range map[string]int64{"scalar:mana": 30, "temporal:energy": 2} {
		var spent int64
		if err := p.QueryRow(ctx, "SELECT COALESCE(SUM(amount),0) FROM player_spend_events WHERE player_id=$1 AND resource=$2", int64(player.PlayerID), resource).Scan(&spent); err != nil {
			t.Fatal(err)
		}
		if spent != want {
			t.Fatalf("%s spend ledger = %d, want %d", resource, spent, want)
		}
	}

	replay, err := bus.Execute(ctx, command)
	if err != nil {
		t.Fatal(err)
	}
	var replayedResult operatorgrant.RemoveItemsResult
	if err := json.Unmarshal(replay.Result, &replayedResult); err != nil {
		t.Fatal(err)
	}
	if !replay.Replayed || !reflect.DeepEqual(replayedResult, result) {
		t.Fatalf("replay = %+v result=%+v", replayedResult, result)
	}
	if got := stackQuantity(t, p, player.PlayerID, m5StackItemID); got != 3 {
		t.Fatalf("replay restacked to %d", got)
	}
	if got := m5ScalarBalance(t, p, player.PlayerID, "mana"); got != 70 {
		t.Fatalf("replay re-debited mana to %d", got)
	}
	if got := m5TemporalBalance(t, p, player.PlayerID, "energy"); got != energyBefore-2 {
		t.Fatalf("replay re-debited energy to %d, want %d", got, energyBefore-2)
	}
}

func TestI11AM5RemoveItemsRefusesOverHeldWithoutPartialSettlement(t *testing.T) {
	p := pool(t)
	revision := installed(t, p)
	player := bornActor(t, p)
	if _, err := compositeI5(p).AdminGrant(ctx, authority().Operator, player.PlayerID, "m5-refusal-seed", "I11A_M5_NATIVE", []grant.Line{
		{Kind: grant.StackItem, ItemID: m5StackItemID, Amount: 3},
		{Kind: grant.ScalarCurrency, ResourceKey: "mana", Amount: 50},
	}, opPinned(revision)); err != nil {
		t.Fatalf("seed grant: %v", err)
	}
	commands := m5RemoveCommands(t, p)
	bus := operator.Bus{Runner: tx.Runner{DB: p}, Clock: clock.System{}, Store: operatorstore.Store{}, Handlers: commands.Handlers()}
	key, err := ids.NewUUID()
	if err != nil {
		t.Fatal(err)
	}
	payload := map[string]any{
		"player_id": int64(player.PlayerID),
		"lines": []map[string]any{
			{"resource_key": "scalar_currency:mana", "quantity": int64(10)},
			{"resource_key": "stack_item:50001010", "quantity": int64(4)},
		},
		"logout": false,
	}
	outcome, err := bus.Execute(ctx, m5Command(t, key.String(), payload))
	if err != nil {
		t.Fatal(err)
	}
	if outcome.State != operator.StateRefused {
		t.Fatalf("state = %s result=%s", outcome.State, outcome.Result)
	}
	var refusal operator.Refusal
	if err := json.Unmarshal(outcome.Result, &refusal); err != nil {
		t.Fatal(err)
	}
	if refusal.Code != operatorgrant.CodeRemoveHeld {
		t.Fatalf("refusal = %+v", refusal)
	}
	detail, ok := refusal.Detail.(map[string]any)
	if !ok || detail["resource_key"] != "stack_item:50001010" || detail["held"] != float64(3) || detail["asked"] != float64(4) {
		t.Fatalf("detail = %+v", refusal.Detail)
	}
	if got := m5ScalarBalance(t, p, player.PlayerID, "mana"); got != 50 {
		t.Fatalf("refused command kept the mana debit: %d", got)
	}
	if got := stackQuantity(t, p, player.PlayerID, m5StackItemID); got != 3 {
		t.Fatalf("refused command changed the stack: %d", got)
	}
}

func TestI11AM5PlayerInventoryReadsAllThreeSections(t *testing.T) {
	p := pool(t)
	revision := installed(t, p)
	player := bornActor(t, p)
	if _, err := compositeI5(p).AdminGrant(ctx, authority().Operator, player.PlayerID, "m5-inventory-seed", "I11A_M5_NATIVE", []grant.Line{
		{Kind: grant.StackItem, ItemID: m5StackItemID, Amount: 2},
		{Kind: grant.ScalarCurrency, ResourceKey: "mana", Amount: 12},
		{Kind: grant.Temporal, ResourceKey: "energy", Amount: 6},
	}, opPinned(revision)); err != nil {
		t.Fatalf("seed grant: %v", err)
	}
	energyBefore := m5TemporalBalance(t, p, player.PlayerID, "energy")
	catalogue, err := operatorcatalog.Load(clock.System{}.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	service := operator.PlayerInventoryService{
		Runner:     tx.Runner{DB: p},
		Operations: operation.Factory{Clock: clock.System{}},
		Directory:  i4store.PlayerDirectoryReader{Queryer: p},
		Inventory:  appi5.OperatorInventoryService{Store: i5store.Store{Queryer: p}, Content: contentstore.Store{Queryer: p}, Privileges: privilegeProvider(p)},
		CatalogueName: func(id string) string {
			if entry, found := catalogue.Lookup(id); found {
				return entry.Name
			}
			return ""
		},
	}
	reply, err := service.Read(ctx, int64(player.PlayerID))
	if err != nil {
		t.Fatal(err)
	}
	if reply.PlayerID != int64(player.PlayerID) || len(reply.Stacks) != 1 || reply.Stacks[0].CatalogueID != "stack_item:50001010" || reply.Stacks[0].Count != 2 {
		t.Fatalf("stacks = %+v player=%d", reply.Stacks, reply.PlayerID)
	}
	manaFound := false
	for _, scalar := range reply.Scalars {
		if scalar.CatalogueID == "scalar_currency:mana" {
			manaFound = true
			if scalar.Balance != 12 {
				t.Fatalf("mana balance = %d", scalar.Balance)
			}
		}
	}
	if !manaFound {
		t.Fatalf("inventory has no mana row: %+v", reply.Scalars)
	}
	energyFound := false
	for _, temporal := range reply.Temporals {
		if temporal.CatalogueID == "temporal:energy" {
			energyFound = true
			if temporal.Balance < energyBefore {
				t.Fatalf("energy balance = %d, want at least %d", temporal.Balance, energyBefore)
			}
		}
	}
	if !energyFound {
		t.Fatalf("inventory has no energy row: %+v", reply.Temporals)
	}
	if reply.StacksError != "" || reply.ScalarsError != "" || reply.TemporalsError != "" {
		t.Fatalf("section errors = %q %q %q", reply.StacksError, reply.ScalarsError, reply.TemporalsError)
	}
}
