package operator

import (
	"context"
	"errors"
	"testing"
	"time"

	appi5 "gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/application/playerdirectory"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/tx"
)

type fakeInventoryDirectory struct{}

func (fakeInventoryDirectory) FindPlayersTx(context.Context, tx.Queryer, playerdirectory.OperatorFind) ([]playerdirectory.OperatorPlayer, error) {
	return nil, nil
}
func (fakeInventoryDirectory) OperatorPlayerTx(_ context.Context, _ tx.Queryer, player identity.PlayerID) (playerdirectory.OperatorPlayer, bool, error) {
	if player != 100001 {
		return playerdirectory.OperatorPlayer{}, false, nil
	}
	return playerdirectory.OperatorPlayer{PlayerID: player, Name: "Alice"}, true, nil
}
func (fakeInventoryDirectory) OperatorPlayersTx(context.Context, tx.Queryer, []identity.PlayerID) ([]playerdirectory.OperatorPlayer, error) {
	return nil, nil
}

type fakeOperatorInventory struct{}

func (fakeOperatorInventory) OperatorInventoryTx(context.Context, tx.Queryer, identity.PlayerID, time.Time) (appi5.OperatorInventory, error) {
	return appi5.OperatorInventory{
		Stacks:          []appi5.OperatorInventoryStack{{ItemID: 50001010, Quantity: 3}},
		Scalars:         []appi5.OperatorInventoryBalance{{Key: "mana", Balance: 1234}},
		Temporals:       []appi5.OperatorInventoryBalance{{Key: "energy", Balance: 20}},
		StacksTruncated: true,
		ScalarsError:    "scalar owner unavailable",
	}, nil
}

func TestPlayerInventoryNamesEveryOwnerRow(t *testing.T) {
	service := PlayerInventoryService{Runner: tx.Runner{DB: inventoryRunner{}}, Operations: operationForInventoryTest(), Directory: fakeInventoryDirectory{}, Inventory: fakeOperatorInventory{}, CatalogueName: func(id string) string {
		names := map[string]string{"stack_item:50001010": "Iron Sword", "scalar_currency:mana": "Mana", "temporal:energy": "Energy"}
		return names[id]
	}}
	reply, err := service.Read(context.Background(), 100001)
	if err != nil {
		t.Fatal(err)
	}
	if reply.PlayerID != 100001 || !reply.StacksTruncated || reply.ScalarsError != "scalar owner unavailable" {
		t.Fatalf("reply = %+v", reply)
	}
	if len(reply.Stacks) != 1 || reply.Stacks[0].CatalogueID != "stack_item:50001010" || reply.Stacks[0].Name != "Iron Sword" || reply.Stacks[0].Count != 3 {
		t.Fatalf("stacks = %+v", reply.Stacks)
	}
	if len(reply.Scalars) != 1 || reply.Scalars[0].CatalogueID != "scalar_currency:mana" || reply.Scalars[0].Balance != 1234 || reply.Scalars[0].Name != "Mana" {
		t.Fatalf("scalars = %+v", reply.Scalars)
	}
	if len(reply.Temporals) != 1 || reply.Temporals[0].CatalogueID != "temporal:energy" || reply.Temporals[0].Name != "Energy" || reply.Temporals[0].Balance != 20 {
		t.Fatalf("temporals = %+v", reply.Temporals)
	}
}

func TestPlayerInventoryRefusesUnknownPlayersAndBadIds(t *testing.T) {
	service := PlayerInventoryService{Runner: tx.Runner{DB: inventoryRunner{}}, Operations: operationForInventoryTest(), Directory: fakeInventoryDirectory{}, Inventory: fakeOperatorInventory{}}
	if _, err := service.Read(context.Background(), 42); err == nil {
		t.Fatal("an unknown player was accepted")
	} else {
		var refusal *Refusal
		if !errors.As(err, &refusal) || refusal.Code != CodePlayerUnknown {
			t.Fatalf("error = %v", err)
		}
	}
	if _, err := service.Read(context.Background(), 0); err == nil {
		t.Fatal("player id 0 was accepted")
	}
}
