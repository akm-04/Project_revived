package i5

import (
	"context"
	"errors"
	"testing"
	"time"

	"gxb.local/backend/v2/internal/domain/economy"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/domain/player"
	"gxb.local/backend/v2/internal/foundation/tx"
)

type operatorInventoryStore struct {
	stacks     []economy.StackState
	scalars    []economy.ScalarBalance
	temporals  []economy.TemporalState
	stacksErr  error
	scalarsErr error
}

func (store operatorInventoryStore) ListOperatorStacksTx(_ context.Context, _ tx.Queryer, _ identity.PlayerID, limit int) ([]economy.StackState, error) {
	if store.stacksErr != nil {
		return nil, store.stacksErr
	}
	if len(store.stacks) > limit {
		return store.stacks[:limit], nil
	}
	return store.stacks, nil
}

func (store operatorInventoryStore) ListOperatorScalarsTx(context.Context, tx.Queryer, identity.PlayerID, int) ([]economy.ScalarBalance, error) {
	if store.scalarsErr != nil {
		return nil, store.scalarsErr
	}
	return store.scalars, nil
}

func (store operatorInventoryStore) ListOperatorTemporalsTx(context.Context, tx.Queryer, identity.PlayerID, int) ([]economy.TemporalState, error) {
	return store.temporals, nil
}

func (store operatorInventoryStore) ReadScalarTx(context.Context, tx.Queryer, identity.PlayerID, string) (economy.ScalarBalance, bool, error) {
	return economy.ScalarBalance{}, false, errors.New("unexpected scalar read")
}

func (store operatorInventoryStore) ReadProgressionTx(context.Context, tx.Queryer, identity.PlayerID) (player.Progression, error) {
	return player.Progression{Level: 1}, nil
}

func operatorInventoryStackRows(count int) []economy.StackState {
	at := time.Unix(700, 0).UTC()
	rows := make([]economy.StackState, 0, count)
	for index := 0; index < count; index++ {
		rows = append(rows, economy.StackState{PlayerID: 9, ItemID: int64(index + 1), Quantity: 1, StateVersion: 1, AcquiredAt: at, UpdatedAt: at})
	}
	return rows
}

func TestOperatorInventoryCapsStacksAtTwoThousand(t *testing.T) {
	service := OperatorInventoryService{Store: operatorInventoryStore{stacks: operatorInventoryStackRows(OperatorInventoryStackLimit + 1)}}
	inventory, err := service.OperatorInventoryTx(context.Background(), inventoryQueryer{}, 9, time.Unix(800, 0))
	if err != nil {
		t.Fatal(err)
	}
	if len(inventory.Stacks) != OperatorInventoryStackLimit || !inventory.StacksTruncated {
		t.Fatalf("stacks = %d truncated=%v", len(inventory.Stacks), inventory.StacksTruncated)
	}
}

func TestOperatorInventoryKeepsOtherSectionsWhenOneOwnerFails(t *testing.T) {
	at := time.Unix(700, 0).UTC()
	service := OperatorInventoryService{Store: operatorInventoryStore{
		stacksErr: errors.New("stack owner down"),
		scalars:   []economy.ScalarBalance{{PlayerID: 9, ResourceKey: "mana", Amount: 12, StateVersion: 1, UpdatedAt: at}},
	}}
	inventory, err := service.OperatorInventoryTx(context.Background(), inventoryQueryer{}, 9, time.Unix(800, 0))
	if err != nil {
		t.Fatal(err)
	}
	if inventory.StacksError != "stack owner down" || len(inventory.Stacks) != 0 {
		t.Fatalf("stacks = %+v error=%q", inventory.Stacks, inventory.StacksError)
	}
	if inventory.ScalarsError != "" || len(inventory.Scalars) != 1 || inventory.Scalars[0].Key != "mana" || inventory.Scalars[0].Balance != 12 {
		t.Fatalf("scalars = %+v error=%q", inventory.Scalars, inventory.ScalarsError)
	}
}

type inventoryQueryer struct{}

func (inventoryQueryer) QueryRow(context.Context, string, ...any) tx.Row {
	return operatorInventoryRow{err: errors.New("unexpected query")}
}

type operatorInventoryRow struct{ err error }

func (row operatorInventoryRow) Scan(...any) error { return row.err }
