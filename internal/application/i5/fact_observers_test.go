package i5

import (
	"context"
	"errors"
	"testing"

	"gxb.local/backend/v2/internal/domain/objective"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

type orderedObserver struct {
	name  string
	order *[]string
	facts *int
	err   error
}

func (o orderedObserver) ObserveTx(_ context.Context, _ tx.Tx, _ operation.Context, facts ...objective.Fact) error {
	*o.order = append(*o.order, o.name)
	*o.facts += len(facts)
	return o.err
}

func TestFactObserversFanOutInOrderOncePerBatch(t *testing.T) {
	var order []string
	var facts int
	observers := FactObservers{
		orderedObserver{name: "first", order: &order, facts: &facts},
		nil,
		orderedObserver{name: "second", order: &order, facts: &facts},
	}
	batch := []objective.Fact{{Kind: objective.CampaignSweepKind}, {Kind: objective.PVPFightKind}}
	if err := observers.ObserveTx(context.Background(), nil, operation.Context{}, batch...); err != nil {
		t.Fatal(err)
	}
	if len(order) != 2 || order[0] != "first" || order[1] != "second" {
		t.Fatalf("order = %v", order)
	}
	if facts != 4 {
		t.Fatalf("fanned facts = %d, want 4", facts)
	}
}

func TestFactObserversAbortOnFirstError(t *testing.T) {
	stop := errors.New("observer refused")
	var order []string
	var facts int
	observers := FactObservers{
		orderedObserver{name: "error", order: &order, facts: &facts, err: stop},
		orderedObserver{name: "after", order: &order, facts: &facts},
	}
	err := observers.ObserveTx(context.Background(), nil, operation.Context{}, objective.Fact{Kind: objective.CampaignSweepKind})
	if !errors.Is(err, stop) {
		t.Fatalf("err = %v", err)
	}
	if len(order) != 1 || order[0] != "error" {
		t.Fatalf("a later observer ran after the error: %v", order)
	}
}

func TestFactObserversEmptyChainIsNil(t *testing.T) {
	if err := (FactObservers{}).ObserveTx(context.Background(), nil, operation.Context{}); err != nil {
		t.Fatal(err)
	}
	if err := (FactObservers{nil}).ObserveTx(context.Background(), nil, operation.Context{}); err != nil {
		t.Fatal(err)
	}
}
