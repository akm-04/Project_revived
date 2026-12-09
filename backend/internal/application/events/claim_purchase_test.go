package events

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"

	appi5 "gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/domain/economy"
	domainevents "gxb.local/backend/v2/internal/domain/events"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

type purchaseSettler struct {
	events     []string
	prepareErr error
	applyErr   error
	request    appi5.MaterialExchangeRequest
	applyCalls int
}

func (settler *purchaseSettler) PrepareMaterialExchangeGrantTx(_ context.Context, _ tx.Tx, _ identity.ActorContext, request appi5.MaterialExchangeRequest, _ operation.Context) (*appi5.PreparedMaterialExchange, error) {
	settler.events = append(settler.events, "prepare")
	settler.request = request
	if settler.prepareErr != nil {
		return nil, settler.prepareErr
	}
	return &appi5.PreparedMaterialExchange{}, nil
}

func (settler *purchaseSettler) ApplyMaterialExchangeTx(_ context.Context, _ tx.Tx, _ *appi5.PreparedMaterialExchange) (appi5.MaterialExchangeResult, error) {
	settler.events = append(settler.events, "apply")
	settler.applyCalls++
	if settler.applyErr != nil {
		return appi5.MaterialExchangeResult{}, settler.applyErr
	}
	return appi5.MaterialExchangeResult{}, nil
}

func purchaseLines() []domainevents.RewardLine {
	return []domainevents.RewardLine{{Kind: domainevents.RewardKindItem, ItemID: 50001003, Amount: 2}}
}

func purchaseCost() appi5.MaterialCost {
	return appi5.MaterialCost{Scalars: []appi5.ScalarMaterialCost{{ResourceKey: "crystal", Amount: 10}}}
}

func TestChoicePurchasePreparesBeforeAnyWrite(t *testing.T) {
	settler := &purchaseSettler{}
	grants := &foundationSettler{}
	granting := ChoiceGrant{Exchange: settler, Grants: grants}
	awards, err := granting.SettlePurchaseTx(context.Background(), stubTx{}, identity.ActorContext{PlayerID: 7}, operation.Context{},
		&domainevents.Occurrence{ID: 9}, purchaseLines(), purchaseCost(), "rev-1", "key", false)
	if err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(settler.events) != "[prepare apply]" {
		t.Fatalf("settle order=%v", settler.events)
	}
	if len(grants.plans) != 0 {
		t.Fatalf("priced purchase used GrantLines: %+v", grants.plans)
	}
	if len(awards) != 1 || len(settler.request.Cost.Scalars) != 1 || len(settler.request.Restoration.Lines) != 1 {
		t.Fatalf("awards=%+v request=%+v", awards, settler.request)
	}
}

func TestChoicePurchaseInsufficientBalanceRefusesWithoutWrite(t *testing.T) {
	settler := &purchaseSettler{prepareErr: economy.InsufficientBalance("crystal")}
	grants := &foundationSettler{}
	granting := ChoiceGrant{Exchange: settler, Grants: grants}
	_, err := granting.SettlePurchaseTx(context.Background(), stubTx{}, identity.ActorContext{PlayerID: 7}, operation.Context{},
		&domainevents.Occurrence{ID: 9}, purchaseLines(), purchaseCost(), "rev-1", "key", false)
	if !errors.Is(err, economy.ErrInsufficientBalance) {
		t.Fatalf("err=%v", err)
	}
	if settler.applyCalls != 0 || len(grants.plans) != 0 {
		t.Fatalf("refused purchase wrote: apply=%d grants=%d", settler.applyCalls, len(grants.plans))
	}
}

func TestChoicePurchaseFreeLinesUseGrantLines(t *testing.T) {
	settler := &purchaseSettler{}
	grants := &foundationSettler{}
	granting := ChoiceGrant{Exchange: settler, Grants: grants}
	lines := []domainevents.RewardLine{
		{Kind: domainevents.RewardKindItem, ItemID: 50001003, Amount: 2},
		{Kind: domainevents.RewardKindCurrency, ResourceKey: "mana", Amount: 30},
	}
	awards, err := granting.SettlePurchaseTx(context.Background(), stubTx{}, identity.ActorContext{PlayerID: 7}, operation.Context{},
		&domainevents.Occurrence{ID: 9}, lines, appi5.MaterialCost{}, "rev-1", "key", false)
	if err != nil {
		t.Fatal(err)
	}
	if len(awards) != 2 || len(grants.plans) != 1 || len(settler.events) != 0 {
		t.Fatalf("awards=%d plans=%d exchange=%v", len(awards), len(grants.plans), settler.events)
	}
}

func TestClaimPurchaseDuplicateReservationDoesNotDebit(t *testing.T) {
	body, version := storedAwardsBody(t, []map[string]any{{"table_id": int64(50001003), "item_num": int64(1)}})
	store := &extensionEntitlementStore{row: &Claim{Choice: 1, AwardBody: body, PayloadVersion: version}}
	settler := &purchaseSettler{}
	service := Entitlements{Claims: store, Grant: ChoiceGrant{Exchange: settler}}
	prepared := 0
	result, err := service.ClaimPurchaseTx(context.Background(), extensionEntitlementScope(), Entitlement{RowID: 1, Period: "permanent", Choice: 1}, purchaseCost(),
		func(context.Context, RewardReadScope) ([]domainevents.RewardLine, error) {
			prepared++
			return purchaseLines(), nil
		})
	if err != nil {
		t.Fatal(err)
	}
	if !result.Duplicate || len(result.Awards) != 1 || prepared != 0 || len(settler.events) != 0 || store.updated {
		t.Fatalf("duplicate debited: result=%+v prepared=%d exchange=%v updated=%v", result, prepared, settler.events, store.updated)
	}
}

func TestRewardRequestAbsentChoiceIDsKeepsLegacyFingerprint(t *testing.T) {
	request := RewardRequest{ActivityID: 1044, AwardID: 2, Choice: 0, HasAward: true}
	legacy, err := json.Marshal(struct {
		ActivityID int64
		AwardID    int64
		Choice     int
		HasAward   bool
	}{request.ActivityID, request.AwardID, request.Choice, request.HasAward})
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(encoded, legacy) {
		t.Fatalf("absent choice_ids changed the fingerprint input: %s != %s", encoded, legacy)
	}
	request.ChoiceIDs = []int64{101, 102}
	encoded, err = json.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(encoded, []byte(`"choice_ids":[101,102]`)) {
		t.Fatalf("choice_ids missing from the fingerprint input: %s", encoded)
	}
}

func TestClaimRejectsChoiceIDsOnNonTransactionalArm(t *testing.T) {
	service := ClaimService{Modules: coreModules(t)}
	_, err := service.Claim(context.Background(), identity.ActorContext{PlayerID: 7, LogicalServerID: 1}, operation.Context{},
		RewardRequest{ActivityID: 1008, AwardID: 1, Choice: 1, HasAward: true, ChoiceIDs: []int64{5}})
	if !errors.Is(err, ErrClaimMalformed) {
		t.Fatalf("err=%v", err)
	}
}
