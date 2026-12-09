package march

import (
	"context"
	"testing"
	"time"

	"gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/domain/identity"
	d "gxb.local/backend/v2/internal/domain/march"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

type extraBoxContent struct{ startChoiceContent }

func (extraBoxContent) MarchCatalogTx(context.Context, tx.Queryer, string) (d.Catalog, error) {
	return d.Catalog{Pools: map[string][][3]int64{"200015": {{50001001, 2, 10000}}}}, nil
}

type extraExchange struct {
	requests []i5.MaterialExchangeRequest
	applied  int
}

func (e *extraExchange) PrepareMaterialExchangeGrantTx(_ context.Context, _ tx.Tx, _ identity.ActorContext, request i5.MaterialExchangeRequest, _ operation.Context) (*i5.PreparedMaterialExchange, error) {
	e.requests = append(e.requests, request)
	return &i5.PreparedMaterialExchange{}, nil
}

func (e *extraExchange) ApplyMaterialExchangeTx(context.Context, tx.Tx, *i5.PreparedMaterialExchange) (i5.MaterialExchangeResult, error) {
	e.applied++
	return i5.MaterialExchangeResult{}, nil
}

// TestExtraDebitsAndGrantsThroughOneUnion proves the paid Extra claim settles its
// 50-crystal cost and its reward through the i5 union instead of a debit
// followed by a grant (D-07).
func TestExtraDebitsAndGrantsThroughOneUnion(t *testing.T) {
	at := time.Date(2026, 11, 16, 12, 0, 0, 0, time.UTC)
	actor := identity.ActorContext{PlayerID: 7, LogicalServerID: 1}
	run := startChoiceRun()
	run.Passed = 9
	store := &startChoiceStore{run: run}
	mode := startChoiceMode(at, store, &startChoiceCombat{})
	mode.Content = extraBoxContent{}
	exchange := &extraExchange{}
	mode.Exchange = exchange
	if _, err := mode.Extra(context.Background(), actor, startChoiceOperation(t, ids.UUID{1}, at)); err != nil {
		t.Fatal(err)
	}
	if len(exchange.requests) != 1 || exchange.applied != 1 {
		t.Fatalf("exchange calls = %d/%d", len(exchange.requests), exchange.applied)
	}
	request := exchange.requests[0]
	if len(request.Cost.Scalars) != 1 || request.Cost.Scalars[0].ResourceKey != "crystal" || request.Cost.Scalars[0].Amount != 50 {
		t.Fatalf("extra cost = %+v", request.Cost)
	}
	if len(request.Restoration.Lines) != 3 {
		t.Fatalf("extra restoration = %+v", request.Restoration)
	}
	for _, line := range request.Restoration.Lines {
		if line.ItemID != 50001001 || line.Amount != 2 {
			t.Fatalf("extra restoration line = %+v", line)
		}
	}
	if !request.AllowOverflowMail {
		t.Fatal("extra reward lost overflow mail")
	}
	if !store.run.Extra {
		t.Fatal("settled Extra did not mark the run claimed")
	}
}
