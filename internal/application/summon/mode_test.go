package summon

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"testing"
	"time"

	"gxb.local/backend/v2/internal/application/generation"
	"gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/domain/economy"
	"gxb.local/backend/v2/internal/domain/identity"
	d "gxb.local/backend/v2/internal/domain/summon"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

type refusingCosts struct{ err error }

func (c refusingCosts) DebitMaterialCostTx(context.Context, tx.Tx, identity.PlayerID, i5.MaterialCost, operation.Context) (i5.MaterialDebitResult, error) {
	return i5.MaterialDebitResult{}, c.err
}

type recordingCosts struct {
	cost  i5.MaterialCost
	calls int
	err   error
}

func (costs *recordingCosts) DebitMaterialCostTx(_ context.Context, _ tx.Tx, _ identity.PlayerID, cost i5.MaterialCost, _ operation.Context) (i5.MaterialDebitResult, error) {
	costs.cost, costs.calls = cost, costs.calls+1
	return i5.MaterialDebitResult{}, costs.err
}

func TestTunedPullCostIsTheDebitedAmount(t *testing.T) {
	raw, err := os.ReadFile("../../content/builtin/generated/summon_catalog.json")
	if err != nil {
		t.Fatal(err)
	}
	var catalog d.Catalog
	if err = json.Unmarshal(raw, &catalog); err != nil {
		t.Fatal(err)
	}
	if err = catalog.Validate(); err != nil {
		t.Fatal(err)
	}
	tuned, err := catalog.Tune(d.Tuning{Version: 1, SmallSingleCost: 12345, SmallTenCost: 111111, MediumSingleCost: 300, MediumTenCost: 2600, SXSingleCost: 400, MagicSingleCost: 600, MagicTenCost: 6000})
	if err != nil {
		t.Fatal(err)
	}
	at := time.Unix(1000, 0).UTC()
	timed, err := generation.NewTimedOperation(operation.Context{ID: ids.UUID{1}, StartedAt: at}, at)
	if err != nil {
		t.Fatal(err)
	}
	scope := generation.TimedScope{Operation: timed}
	cases := []struct {
		kind, index int64
		resource    string
		amount      int64
	}{
		{1, 2, "mana", 12345},
		{1, 3, "mana", 111111},
		{2, 1, "crystal", 300},
		{2, 2, "crystal", 2600},
		{4, 1, "crystal", 400},
		{33, 1, "crystal", 600},
		{33, 2, "crystal", 6000},
	}
	for _, want := range cases {
		button, known := tuned.Button(want.kind, want.index)
		if !known {
			t.Fatalf("missing button %d/%d", want.kind, want.index)
		}
		costs := &recordingCosts{}
		mode := Mode{Costs: costs}
		if err := mode.debit(context.Background(), scope, identity.PlayerID(1), button); err != nil {
			t.Fatalf("button %d/%d debit: %v", want.kind, want.index, err)
		}
		if costs.calls != 1 || len(costs.cost.Scalars) != 1 || costs.cost.Scalars[0].ResourceKey != want.resource || costs.cost.Scalars[0].Amount != want.amount || len(costs.cost.Stacks) != 0 {
			t.Fatalf("button %d/%d debited %+v, want %s %d", want.kind, want.index, costs.cost, want.resource, want.amount)
		}
	}
}

func TestDebitPreservesNamedBalance(t *testing.T) {
	at := time.Unix(1000, 0).UTC()
	timed, err := generation.NewTimedOperation(operation.Context{ID: ids.UUID{1}, StartedAt: at}, at)
	if err != nil {
		t.Fatal(err)
	}
	scope := generation.TimedScope{Operation: timed}
	for _, tc := range []struct {
		button   d.Button
		resource string
	}{{d.Button{Mana: 100}, "mana"}, {d.Button{Crystal: 288}, "crystal"}} {
		mode := Mode{Costs: refusingCosts{err: economy.InsufficientBalance(tc.resource)}}
		got := mode.debit(context.Background(), scope, identity.PlayerID(1), tc.button)
		var balance *economy.InsufficientBalanceError
		if !errors.Is(got, economy.ErrInsufficientBalance) || !errors.As(got, &balance) || balance.ResourceKey != tc.resource {
			t.Fatalf("%s debit lost the named balance: %v", tc.resource, got)
		}
	}
}
