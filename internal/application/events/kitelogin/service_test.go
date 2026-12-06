package kitelogin

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	appevents "gxb.local/backend/v2/internal/application/events"
	"gxb.local/backend/v2/internal/application/generation"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/sevenlogin"
	"gxb.local/backend/v2/internal/domain/grant"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

type fakeQueryer struct{ tx.Tx }

type fakeStore struct {
	state d.State
	found bool
}

func (s *fakeStore) ReadSevenLoginStateTx(context.Context, tx.Queryer, identity.PlayerID, int64) (d.State, bool, error) {
	return s.state, s.found, nil
}
func (s *fakeStore) LockSevenLoginStateTx(_ context.Context, _ tx.Tx, _ identity.PlayerID, _ int64, state d.State, _ time.Time) (d.State, error) {
	s.state, s.found = state, true
	return state, nil
}
func (s *fakeStore) SaveSevenLoginStateTx(_ context.Context, _ tx.Tx, _ identity.PlayerID, _ int64, state d.State, _ time.Time) error {
	s.state = state
	return nil
}
func (s *fakeStore) PurgeSevenLoginSettledTx(context.Context, tx.Tx, time.Time, int) (int64, error) {
	return 0, nil
}

type fakeClaims struct {
	claims []appevents.Claim
}

func (c *fakeClaims) ClaimsForPlayerTx(context.Context, tx.Queryer, int64, int64, int) ([]appevents.Claim, error) {
	return c.claims, nil
}

type fakeGifts struct {
	missing int64
}

func (g *fakeGifts) GiftTxAtRevision(_ context.Context, _ tx.Queryer, _ string, giftID int64) ([]events.RewardLine, bool, error) {
	if giftID == g.missing {
		return nil, false, nil
	}
	return []events.RewardLine{{Kind: events.RewardKindItem, ItemID: 50001015, Amount: 1}}, true, nil
}

type fakeEntitlementStore struct{}

func (fakeEntitlementStore) ClaimTx(context.Context, tx.Queryer, int64, int64, int64, string) (*appevents.Claim, error) {
	return nil, nil
}
func (fakeEntitlementStore) InsertClaimTx(context.Context, tx.Tx, appevents.Claim) (appevents.Claim, bool, error) {
	return appevents.Claim{}, false, nil
}
func (fakeEntitlementStore) UpdateClaimReplyTx(context.Context, tx.Tx, appevents.Claim, json.RawMessage) error {
	return nil
}

type fakeSettler struct{}

func (fakeSettler) SettleGrantTx(context.Context, tx.Tx, identity.ActorContext, grant.Plan, operation.Context, appi5.GrantTxOptions) (appi5.GrantResult, error) {
	return appi5.GrantResult{}, nil
}

func TestDetailsProjectsLoginAndClaimState(t *testing.T) {
	occurrence := events.Occurrence{ID: 3, ActivityID: d.KiteActivityID, StartsAt: time.Now().UTC()}
	child := &Child{
		Store:  &fakeStore{state: d.State{LoginDays: 2, LastLoginDay: 100}, found: true},
		Claims: &fakeClaims{claims: []appevents.Claim{{Tier: 1, Period: appevents.ClaimPeriodPermanent}}},
	}
	details, err := child.DetailsTx(context.Background(), fakeQueryer{}, 7, occurrence, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	if details["award_count"] != int64(1) || details["can_award"] != int64(1) || details["is_awarded"] != int64(0) ||
		details["is_awards"] != "1|0|0|0|0|0|0" {
		t.Fatalf("details = %#v", details)
	}
}

func TestClaimRefusesWhenTheLoginDayWasNeverCounted(t *testing.T) {
	timed, err := generation.NewTimedOperation(operation.Context{ID: mustID(t), StartedAt: time.Now().UTC()}, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	occurrence := events.Occurrence{ID: 3, ActivityID: d.KiteActivityID, StartsAt: time.Now().UTC()}
	child := &Child{
		Store: &fakeStore{}, Claims: &fakeClaims{}, Gifts: &fakeGifts{},
		Entitlements: appevents.Entitlements{Claims: fakeEntitlementStore{}, Grant: appevents.ChoiceGrant{Grants: fakeSettler{}}},
	}
	scope := appevents.MutationScope{Tx: fakeQueryer{}, TimedOperation: timed, Occurrence: occurrence,
		Actor: identity.ActorContext{PlayerID: 7, LogicalServerID: 1}}
	if _, err := child.ClaimRewardTx(context.Background(), scope, appevents.RewardRequest{ActivityID: d.KiteActivityID}); !errors.Is(err, appevents.ErrClaimRejected) {
		t.Fatalf("claim err = %v", err)
	}
}

func TestCheckCatalogueRefusesMissingGift(t *testing.T) {
	child := &Child{Gifts: &fakeGifts{missing: 90006024}}
	if err := child.CheckCatalogueTx(context.Background(), fakeQueryer{}, d.KiteActivityID, "rev"); !errors.Is(err, appevents.ErrCatalogueMissing) {
		t.Fatalf("catalogue err = %v", err)
	}
	child.Gifts = &fakeGifts{}
	if err := child.CheckCatalogueTx(context.Background(), fakeQueryer{}, d.KiteActivityID, "rev"); err != nil {
		t.Fatalf("catalogue err = %v", err)
	}
}

func TestModuleRegisters(t *testing.T) {
	child := &Child{}
	if _, err := appevents.NewModules(append(appevents.CoreModules(), Module(child))...); err != nil {
		t.Fatal(err)
	}
}

func mustID(t *testing.T) ids.UUID {
	t.Helper()
	id, err := ids.NewUUID()
	if err != nil {
		t.Fatal(err)
	}
	return id
}
