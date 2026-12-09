package librarylocal

import (
	"context"
	"testing"
	"time"

	i5 "gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/domain/economy"
	"gxb.local/backend/v2/internal/domain/identity"
	lib "gxb.local/backend/v2/internal/domain/librarylocal"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

type giftBuyExchange struct {
	requests []i5.MaterialExchangeRequest
	applied  int
}

func (e *giftBuyExchange) PrepareMaterialExchangeGrantTx(_ context.Context, _ tx.Tx, _ identity.ActorContext, request i5.MaterialExchangeRequest, _ operation.Context) (*i5.PreparedMaterialExchange, error) {
	e.requests = append(e.requests, request)
	return &i5.PreparedMaterialExchange{}, nil
}

func (e *giftBuyExchange) ApplyMaterialExchangeTx(context.Context, tx.Tx, *i5.PreparedMaterialExchange) (i5.MaterialExchangeResult, error) {
	e.applied++
	return i5.MaterialExchangeResult{}, nil
}

type giftBuyStacks struct{ quantity int64 }

func (s giftBuyStacks) ReadStackTx(context.Context, tx.Queryer, identity.PlayerID, int64) (economy.StackState, bool, error) {
	return economy.StackState{Quantity: s.quantity}, true, nil
}

// TestBuyGiftDebitsAndGrantsThroughOneUnion proves MID 839 settles the crystal
// price and the gift stack through the i5 union instead of a debit followed by a
// grant (D-07).
func TestBuyGiftDebitsAndGrantsThroughOneUnion(t *testing.T) {
	at := time.Date(2026, 11, 16, 12, 0, 0, 0, time.UTC)
	actor := identity.ActorContext{PlayerID: 7, LogicalServerID: 1}
	op := operation.Context{ID: ids.UUID{1}, StartedAt: at}
	exchange := &giftBuyExchange{}
	service := Service{Exchange: exchange, Stacks: giftBuyStacks{quantity: 4}}
	catalog := lib.Catalog{Gifts: map[int64]lib.GiftRule{50001001: {ItemID: 50001001, PriceCrystal: 20}}}
	giftID, owned, err := service.buyGiftTx(context.Background(), nil, actor, Admission{Operation: op, Command: Command{Value: 50001001}}, catalog, op)
	if err != nil {
		t.Fatal(err)
	}
	if len(exchange.requests) != 1 || exchange.applied != 1 {
		t.Fatalf("exchange calls = %d/%d", len(exchange.requests), exchange.applied)
	}
	request := exchange.requests[0]
	if len(request.Cost.Scalars) != 1 || request.Cost.Scalars[0].ResourceKey != "crystal" || request.Cost.Scalars[0].Amount != 20 {
		t.Fatalf("gift cost = %+v", request.Cost)
	}
	if len(request.Restoration.Lines) != 1 || request.Restoration.Lines[0].ItemID != 50001001 || request.Restoration.Lines[0].Amount != 1 {
		t.Fatalf("gift restoration = %+v", request.Restoration)
	}
	if !request.AllowOverflowMail {
		t.Fatal("gift grant lost overflow mail")
	}
	if giftID != 50001001 || owned != 4 {
		t.Fatalf("reply = %d/%d", giftID, owned)
	}
}

func TestBuyGiftRefusesWithoutTheExchangeSeam(t *testing.T) {
	service := Service{Stacks: giftBuyStacks{quantity: 1}}
	catalog := lib.Catalog{Gifts: map[int64]lib.GiftRule{50001001: {ItemID: 50001001, PriceCrystal: 20}}}
	if _, _, err := service.buyGiftTx(context.Background(), nil, identity.ActorContext{PlayerID: 7}, Admission{Operation: operation.Context{ID: ids.UUID{1}, StartedAt: time.Unix(1700000000, 0)}, Command: Command{Value: 50001001}}, catalog, operation.Context{}); err != ErrUnavailable {
		t.Fatalf("missing exchange = %v", err)
	}
}
