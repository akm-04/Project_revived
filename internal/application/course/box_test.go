package course

import (
	"context"
	"testing"
	"time"

	i5 "gxb.local/backend/v2/internal/application/i5"
	course "gxb.local/backend/v2/internal/domain/course"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

type giftBoxContent struct{ ContentPort }

func (giftBoxContent) CourseGiftBoxRuleTx(context.Context, tx.Queryer, string, int64) (course.GiftBoxRule, bool, error) {
	return course.GiftBoxRule{ItemID: 50001419, DropboxID: 600004, Rolls: []course.GiftBoxDrop{
		{ID: 1, ItemID: 50001420, ItemNum: 2, Rate: 10000},
	}}, true, nil
}

type giftBoxExchange struct {
	requests []i5.MaterialExchangeRequest
	applied  int
}

func (e *giftBoxExchange) PrepareMaterialExchangeGrantTx(_ context.Context, _ tx.Tx, _ identity.ActorContext, request i5.MaterialExchangeRequest, _ operation.Context) (*i5.PreparedMaterialExchange, error) {
	e.requests = append(e.requests, request)
	return &i5.PreparedMaterialExchange{}, nil
}

func (e *giftBoxExchange) ApplyMaterialExchangeTx(context.Context, tx.Tx, *i5.PreparedMaterialExchange) (i5.MaterialExchangeResult, error) {
	e.applied++
	return i5.MaterialExchangeResult{Restoration: i5.GrantResult{Awards: []i5.Award{{TableID: 50001420, ItemNum: 2}}}}, nil
}

// TestPurchasedGiftBoxDebitsAndGrantsThroughOneUnion proves the purchased 2141
// box settles its box-item debit and its drop through the i5 union instead of a
// debit followed by a grant (D-07).
func TestPurchasedGiftBoxDebitsAndGrantsThroughOneUnion(t *testing.T) {
	at := time.Date(2026, 11, 16, 12, 0, 0, 0, time.UTC)
	actor := identity.ActorContext{PlayerID: 7, LogicalServerID: 1}
	service := Service{Content: giftBoxContent{}}
	exchange := &giftBoxExchange{}
	service.Exchange = exchange
	admission := Admission{
		Operation:       operation.Context{ID: ids.UUID{1}, StartedAt: at},
		DecisionAt:      at,
		Command:         Command{Family: GiftBox, ItemID: 50001419},
		ContentRevision: "revision",
	}
	body, err := service.applyGiftBox(context.Background(), nil, actor, admission, course.Root{Player: actor.PlayerID})
	if err != nil {
		t.Fatal(err)
	}
	if len(exchange.requests) != 1 || exchange.applied != 1 {
		t.Fatalf("exchange calls = %d/%d", len(exchange.requests), exchange.applied)
	}
	request := exchange.requests[0]
	if len(request.Cost.Stacks) != 1 || request.Cost.Stacks[0].ItemID != 50001419 || request.Cost.Stacks[0].Amount != 1 {
		t.Fatalf("box cost = %+v", request.Cost)
	}
	if len(request.Restoration.Lines) != 1 || request.Restoration.Lines[0].ItemID != 50001420 || request.Restoration.Lines[0].Amount != 2 {
		t.Fatalf("box restoration = %+v", request.Restoration)
	}
	if !request.AllowOverflowMail {
		t.Fatal("box drop lost overflow mail")
	}
	if rows, ok := body["awards"].([]any); !ok || len(rows) != 1 {
		t.Fatalf("awards = %v", body["awards"])
	}
	if body["is_has_gift"] != int64(1) {
		t.Fatalf("is_has_gift = %v", body["is_has_gift"])
	}
}
