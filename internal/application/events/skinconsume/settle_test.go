package skinconsume

import (
	"context"
	"errors"
	"strings"
	"testing"

	appi5 "gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/domain/grant"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/eventskinconsume"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

type settleExchange struct {
	requests []appi5.MaterialExchangeRequest
	applied  int
	err      error
}

func (e *settleExchange) PrepareMaterialExchangeGrantTx(_ context.Context, _ tx.Tx, _ identity.ActorContext, request appi5.MaterialExchangeRequest, _ operation.Context) (*appi5.PreparedMaterialExchange, error) {
	e.requests = append(e.requests, request)
	if e.err != nil {
		return nil, e.err
	}
	return &appi5.PreparedMaterialExchange{}, nil
}

func (e *settleExchange) ApplyMaterialExchangeTx(context.Context, tx.Tx, *appi5.PreparedMaterialExchange) (appi5.MaterialExchangeResult, error) {
	e.applied++
	return appi5.MaterialExchangeResult{}, nil
}

// TestSkinconsumeAwardSettlesDebitAndGrantAsOneUnion proves MID 3106 hands the
// crystal debit and the gift grant to the i5 union instead of a debit followed
// by a grant (D-07).
func TestSkinconsumeAwardSettlesDebitAndGrantAsOneUnion(t *testing.T) {
	exchange := &settleExchange{}
	child := Child{Exchange: exchange}
	actor := identity.ActorContext{PlayerID: 7, LogicalServerID: 1}
	row := eventskinconsume.Row{ID: 2, Consume: 90, Items: []eventskinconsume.Item{{ItemID: 50005195, ItemNum: 1}}}
	lines, awards := giftPlan(row)
	if err := child.settleAward(context.Background(), nil, actor, 900, row, lines, operation.Context{}); err != nil {
		t.Fatal(err)
	}
	if len(exchange.requests) != 1 || exchange.applied != 1 {
		t.Fatalf("exchange calls = %d/%d", len(exchange.requests), exchange.applied)
	}
	request := exchange.requests[0]
	if len(request.Cost.Scalars) != 1 || request.Cost.Scalars[0].ResourceKey != "crystal" || request.Cost.Scalars[0].Amount != 90 {
		t.Fatalf("award cost = %+v", request.Cost)
	}
	if len(request.Restoration.Lines) != 1 || request.Restoration.Lines[0].ItemID != 50005195 {
		t.Fatalf("award restoration = %+v", request.Restoration)
	}
	if !request.AllowOverflowMail {
		t.Fatal("award gift lost overflow mail")
	}
	if !strings.Contains(request.Restoration.Source.BusinessKey, "event:900:7:skin:2") {
		t.Fatalf("award business key = %q", request.Restoration.Source.BusinessKey)
	}
	if len(awards) != 1 || awards[0]["table_id"] != int64(50005195) {
		t.Fatalf("awards = %v", awards)
	}
}

func TestSkinconsumeAwardKeepsThePrepareRefusal(t *testing.T) {
	refused := errors.New("prepared refused")
	child := Child{Exchange: &settleExchange{err: refused}}
	row := eventskinconsume.Row{ID: 1, Consume: 1, Items: []eventskinconsume.Item{{ItemID: 50005195, ItemNum: 1}}}
	if err := child.settleAward(context.Background(), nil, identity.ActorContext{PlayerID: 7}, 900, row, []grant.Line{{Kind: grant.StackItem, ItemID: 50005195, Amount: 1}}, operation.Context{}); !errors.Is(err, refused) {
		t.Fatalf("settle error = %v", err)
	}
}
