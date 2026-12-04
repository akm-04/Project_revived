package campaign

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"gxb.local/backend/v2/internal/application/i5"
	d "gxb.local/backend/v2/internal/domain/campaign"
	"gxb.local/backend/v2/internal/domain/economy"
	"gxb.local/backend/v2/internal/domain/grant"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

type recordingTemporalExchange struct {
	requests []i5.TemporalGrantRequest
	applied  int
	grant    i5.GrantResult
	err      error
}

func (e *recordingTemporalExchange) PrepareTemporalGrantTx(_ context.Context, _ tx.Tx, _ identity.ActorContext, request i5.TemporalGrantRequest, _ operation.Context) (*i5.PreparedTemporalGrant, error) {
	e.requests = append(e.requests, request)
	if e.err != nil {
		return nil, e.err
	}
	return &i5.PreparedTemporalGrant{}, nil
}

func (e *recordingTemporalExchange) ApplyTemporalGrantTx(context.Context, tx.Tx, *i5.PreparedTemporalGrant) (i5.TemporalGrantResult, error) {
	e.applied++
	return i5.TemporalGrantResult{Grant: e.grant}, nil
}

func campaignResultPlan(pid identity.PlayerID) grant.Plan {
	return grant.Plan{PlayerID: pid, Source: grant.SourceIdentity{Domain: "campaign", Operation: "result", BusinessKey: "campaign:attempt:attempt-1", Occurrence: "occurrence-1", PolicyVersion: d.ContractID}, Lines: []grant.Line{{Kind: grant.ScalarCurrency, ResourceKey: "mana", Amount: 5}}}
}

func TestCampaignResultSpendsEnergyAndGrantAsOneUnion(t *testing.T) {
	exchange := &recordingTemporalExchange{grant: i5.GrantResult{Awards: []i5.Award{{TableID: 50001001, ItemNum: 1}}}}
	mode := Mode{Exchange: exchange}
	actor := identity.ActorContext{PlayerID: 7, LogicalServerID: 1}
	options := i5.GrantTxOptions{AllowOverflowMail: true, CommittedCampaignFirstClears: []int64{100018}}
	got, err := mode.settleWin(context.Background(), awardScope(t), actor, 6, campaignResultPlan(actor.PlayerID), operation.Context{}, options)
	if err != nil {
		t.Fatal(err)
	}
	if len(exchange.requests) != 1 || exchange.applied != 1 {
		t.Fatalf("exchange calls = %d/%d", len(exchange.requests), exchange.applied)
	}
	request := exchange.requests[0]
	if request.TemporalKey != campaignEnergy || request.TemporalAmount != 6 {
		t.Fatalf("temporal request = %+v", request)
	}
	if request.Restoration.PlayerID != actor.PlayerID || len(request.Restoration.Lines) != 1 {
		t.Fatalf("restoration = %+v", request.Restoration)
	}
	if !reflect.DeepEqual(request.Options, options) {
		t.Fatalf("grant options = %+v", request.Options)
	}
	if len(got.Awards) != 1 {
		t.Fatalf("granted = %+v", got)
	}
}

func TestCampaignResultWithoutEnergyUsesThePlainGrant(t *testing.T) {
	grants := &awardGrants{}
	exchange := &recordingTemporalExchange{}
	mode := Mode{Grants: grants, Exchange: exchange}
	actor := identity.ActorContext{PlayerID: 7}
	if _, err := mode.settleWin(context.Background(), awardScope(t), actor, 0, campaignResultPlan(actor.PlayerID), operation.Context{}, i5.GrantTxOptions{AllowOverflowMail: true}); err != nil {
		t.Fatal(err)
	}
	if len(grants.plans) != 1 || len(exchange.requests) != 0 {
		t.Fatalf("plain grant used = %d exchange = %d", len(grants.plans), len(exchange.requests))
	}
}

func TestCampaignSweepSpendsEnergyCostAndRewardAsOneUnion(t *testing.T) {
	exchange := &recordingTemporalExchange{}
	mode := Mode{Exchange: exchange}
	actor := identity.ActorContext{PlayerID: 7}
	cost := i5.MaterialCost{Scalars: []i5.ScalarMaterialCost{{ResourceKey: "crystal", Amount: 40}}}
	plan := grant.Plan{PlayerID: actor.PlayerID, Source: grant.SourceIdentity{Domain: "campaign", Operation: "sweep", BusinessKey: "campaign:sweep:x", Occurrence: "x", PolicyVersion: d.PolicyID}, Lines: []grant.Line{{Kind: grant.StackItem, ItemID: 50001001, Amount: 2}}}
	if err := mode.sweepSpend(context.Background(), awardScope(t), actor, 24, cost, plan, operation.Context{}); err != nil {
		t.Fatal(err)
	}
	if len(exchange.requests) != 1 || exchange.applied != 1 {
		t.Fatalf("exchange calls = %d/%d", len(exchange.requests), exchange.applied)
	}
	request := exchange.requests[0]
	if request.TemporalKey != campaignEnergy || request.TemporalAmount != 24 {
		t.Fatalf("temporal request = %+v", request)
	}
	if len(request.Cost.Scalars) != 1 || request.Cost.Scalars[0].Amount != 40 || len(request.Restoration.Lines) != 1 {
		t.Fatalf("sweep request = %+v", request)
	}
}

func TestCampaignSweepSpendKeepsTheRefusalMapping(t *testing.T) {
	mode := Mode{Exchange: &recordingTemporalExchange{err: economy.ErrUnknownResource}}
	plan := grant.Plan{PlayerID: 7, Source: grant.SourceIdentity{Domain: "campaign", Operation: "sweep", BusinessKey: "k", Occurrence: "o", PolicyVersion: d.PolicyID}, Lines: []grant.Line{{Kind: grant.StackItem, ItemID: 50001001, Amount: 1}}}
	err := mode.sweepSpend(context.Background(), awardScope(t), identity.ActorContext{PlayerID: 7}, 1, i5.MaterialCost{Stacks: []i5.StackMaterialCost{{ItemID: 50001013, Amount: 1}}}, plan, operation.Context{})
	if !errors.Is(err, d.ErrRefused) {
		t.Fatalf("unknown sweep resource = %v, want a rule refusal", err)
	}
}
