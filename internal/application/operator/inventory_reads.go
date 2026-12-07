package operator

import (
	"context"
	"strconv"

	appi5 "gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/application/playerdirectory"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/policy"
	"gxb.local/backend/v2/internal/foundation/tx"
)

type InventoryStackRow struct {
	ItemID      int64  `json:"item_id"`
	CatalogueID string `json:"catalogue_id"`
	Name        string `json:"name"`
	Count       int64  `json:"count"`
}

type InventoryBalanceRow struct {
	Key         string `json:"key"`
	CatalogueID string `json:"catalogue_id"`
	Name        string `json:"name"`
	Balance     int64  `json:"balance"`
}

// PlayerInventory is the player.inventory reply: the three owner sections of
// M5 ruling 1, each with its own failure field.
type PlayerInventory struct {
	PlayerID        int64                 `json:"player_id"`
	Stacks          []InventoryStackRow   `json:"stacks"`
	Scalars         []InventoryBalanceRow `json:"scalars"`
	Temporals       []InventoryBalanceRow `json:"temporals"`
	StacksTruncated bool                  `json:"stacks_truncated"`
	StacksError     string                `json:"stacks_error,omitempty"`
	ScalarsError    string                `json:"scalars_error,omitempty"`
	TemporalsError  string                `json:"temporals_error,omitempty"`
}

// PlayerInventoryService answers player.inventory in one read-only transaction
// through the I5 owner read and names every row from the operator catalogue.
type PlayerInventoryService struct {
	Runner     tx.Runner
	Operations operation.Factory
	Directory  playerdirectory.OperatorReader
	Inventory  appi5.OperatorInventoryReader
	// CatalogueName resolves a catalogue id to its display name; a miss is
	// empty, never invented.
	CatalogueName func(string) string
}

func (s PlayerInventoryService) Read(ctx context.Context, playerID int64) (PlayerInventory, error) {
	if s.Directory == nil || s.Inventory == nil || s.Runner.DB == nil {
		return PlayerInventory{}, ErrUnavailable
	}
	if playerID <= 0 {
		return PlayerInventory{}, Refuse(CodeReadInvalid, "player_id must be a positive id", nil)
	}
	var reply PlayerInventory
	found := false
	current, err := s.Operations.New(policy.Set{})
	if err != nil {
		return PlayerInventory{}, err
	}
	_, err = s.Runner.Run(ctx, current, readProfile("operator-player-inventory-v1"), tx.Options{Isolation: tx.RepeatableRead, ReadOnly: true}, tx.RetryPolicy{MaxAttempts: 1}, nil, func(ctx context.Context, scope tx.Scope) error {
		if _, exists, readErr := s.Directory.OperatorPlayerTx(ctx, scope.Tx, identity.PlayerID(playerID)); readErr != nil || !exists {
			return readErr
		}
		found = true
		raw, inventoryErr := s.Inventory.OperatorInventoryTx(ctx, scope.Tx, identity.PlayerID(playerID), scope.Operation.StartedAt)
		if inventoryErr != nil {
			return inventoryErr
		}
		reply = s.rowsOf(raw)
		reply.PlayerID = playerID
		return nil
	})
	if err != nil {
		return PlayerInventory{}, err
	}
	if !found {
		return PlayerInventory{}, Refuse(CodePlayerUnknown, "the player does not exist", map[string]int64{"player_id": playerID})
	}
	return reply, nil
}

func (s PlayerInventoryService) rowsOf(raw appi5.OperatorInventory) PlayerInventory {
	reply := PlayerInventory{
		Stacks:          make([]InventoryStackRow, 0, len(raw.Stacks)),
		Scalars:         make([]InventoryBalanceRow, 0, len(raw.Scalars)),
		Temporals:       make([]InventoryBalanceRow, 0, len(raw.Temporals)),
		StacksTruncated: raw.StacksTruncated,
		StacksError:     raw.StacksError,
		ScalarsError:    raw.ScalarsError,
		TemporalsError:  raw.TemporalsError,
	}
	for _, stack := range raw.Stacks {
		id := "stack_item:" + strconv.FormatInt(stack.ItemID, 10)
		reply.Stacks = append(reply.Stacks, InventoryStackRow{ItemID: stack.ItemID, CatalogueID: id, Name: s.nameOf(id), Count: stack.Quantity})
	}
	for _, scalar := range raw.Scalars {
		id := "scalar_currency:" + scalar.Key
		reply.Scalars = append(reply.Scalars, InventoryBalanceRow{Key: scalar.Key, CatalogueID: id, Name: s.nameOf(id), Balance: scalar.Balance})
	}
	for _, temporal := range raw.Temporals {
		id := "temporal:" + temporal.Key
		reply.Temporals = append(reply.Temporals, InventoryBalanceRow{Key: temporal.Key, CatalogueID: id, Name: s.nameOf(id), Balance: temporal.Balance})
	}
	return reply
}

func (s PlayerInventoryService) nameOf(catalogueID string) string {
	if s.CatalogueName == nil {
		return ""
	}
	return s.CatalogueName(catalogueID)
}
