package i5

import (
	"context"
	"errors"
	"time"

	"gxb.local/backend/v2/internal/domain/economy"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/domain/player"
	"gxb.local/backend/v2/internal/foundation/tx"
)

const (
	OperatorInventoryStackLimit   = 2000
	operatorInventoryBalanceLimit = 2000
)

type OperatorInventoryStack struct {
	ItemID   int64
	Quantity int64
}

type OperatorInventoryBalance struct {
	Key     string
	Balance int64
}

// OperatorInventory is the raw owner answer behind player.inventory. A section
// that could not be read carries its error instead of staying blank.
type OperatorInventory struct {
	Stacks          []OperatorInventoryStack
	StacksTruncated bool
	Scalars         []OperatorInventoryBalance
	Temporals       []OperatorInventoryBalance
	StacksError     string
	ScalarsError    string
	TemporalsError  string
}

type OperatorInventoryReader interface {
	OperatorInventoryTx(context.Context, tx.Queryer, identity.PlayerID, time.Time) (OperatorInventory, error)
}

type OperatorInventoryStore interface {
	ListOperatorStacksTx(context.Context, tx.Queryer, identity.PlayerID, int) ([]economy.StackState, error)
	ListOperatorScalarsTx(context.Context, tx.Queryer, identity.PlayerID, int) ([]economy.ScalarBalance, error)
	ListOperatorTemporalsTx(context.Context, tx.Queryer, identity.PlayerID, int) ([]economy.TemporalState, error)
	ReadScalarTx(context.Context, tx.Queryer, identity.PlayerID, string) (economy.ScalarBalance, bool, error)
	ReadProgressionTx(context.Context, tx.Queryer, identity.PlayerID) (player.Progression, error)
}

// OperatorInventoryService reads the three inventory sections through their I5
// owner rows. It never writes and never persists a materialized temporal.
type OperatorInventoryService struct {
	Store      OperatorInventoryStore
	Content    ContentRuntime
	Privileges PrivilegeSnapshotProvider
}

func (s OperatorInventoryService) OperatorInventoryTx(ctx context.Context, query tx.Queryer, playerID identity.PlayerID, at time.Time) (OperatorInventory, error) {
	if s.Store == nil || query == nil || !playerID.Valid() || at.IsZero() {
		return OperatorInventory{}, errors.New("i5 operator inventory: invalid input")
	}
	now := at.UTC()
	out := OperatorInventory{}
	if stacks, err := s.Store.ListOperatorStacksTx(ctx, query, playerID, OperatorInventoryStackLimit+1); err != nil {
		out.StacksError = err.Error()
	} else {
		out.StacksTruncated = len(stacks) > OperatorInventoryStackLimit
		if out.StacksTruncated {
			stacks = stacks[:OperatorInventoryStackLimit]
		}
		out.Stacks = make([]OperatorInventoryStack, 0, len(stacks))
		for _, stack := range stacks {
			out.Stacks = append(out.Stacks, OperatorInventoryStack{ItemID: stack.ItemID, Quantity: stack.Quantity})
		}
	}
	if scalars, err := s.Store.ListOperatorScalarsTx(ctx, query, playerID, operatorInventoryBalanceLimit); err != nil {
		out.ScalarsError = err.Error()
	} else {
		out.Scalars = make([]OperatorInventoryBalance, 0, len(scalars))
		for _, scalar := range scalars {
			balance := scalar.Amount
			if scalar.ResourceKey == GlueResourceKey {
				effective, effectiveErr := EffectiveScalarTx(ctx, query, s.Store, s.Content, playerID, scalar.ResourceKey, now)
				if effectiveErr != nil {
					out.ScalarsError = effectiveErr.Error()
				} else {
					balance = effective
				}
			}
			out.Scalars = append(out.Scalars, OperatorInventoryBalance{Key: scalar.ResourceKey, Balance: balance})
		}
	}
	s.readTemporals(ctx, query, playerID, now, &out)
	return out, nil
}

func (s OperatorInventoryService) readTemporals(ctx context.Context, query tx.Queryer, playerID identity.PlayerID, now time.Time, out *OperatorInventory) {
	temporals, err := s.Store.ListOperatorTemporalsTx(ctx, query, playerID, operatorInventoryBalanceLimit)
	if err != nil {
		out.TemporalsError = err.Error()
		return
	}
	out.Temporals = make([]OperatorInventoryBalance, 0, len(temporals))
	if len(temporals) == 0 {
		return
	}
	if s.Content == nil {
		out.TemporalsError = "i5 content runtime unavailable"
		return
	}
	progression, err := s.Store.ReadProgressionTx(ctx, query, playerID)
	if err != nil {
		out.TemporalsError = err.Error()
		return
	}
	for _, state := range temporals {
		balance := state.StoredAmount
		// Rows pinned to an immutable revision materialize under that same
		// revision; a legacy row with no revision shows its stored amount.
		if state.ContentRevision != "" {
			policy, policyErr := temporalPolicyAtTx(ctx, query, s.Content, s.Privileges, playerID, state.ResourceKey, state.ContentRevision, progression.Level, now)
			if policyErr != nil {
				out.TemporalsError = policyErr.Error()
				break
			}
			materialized, materializeErr := state.Materialize(now, policy)
			if materializeErr != nil {
				out.TemporalsError = materializeErr.Error()
				break
			}
			balance = materialized.Amount
		}
		out.Temporals = append(out.Temporals, OperatorInventoryBalance{Key: state.ResourceKey, Balance: balance})
	}
}

var _ OperatorInventoryReader = OperatorInventoryService{}
