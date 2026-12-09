package moonwheel

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	appevents "gxb.local/backend/v2/internal/application/events"
	"gxb.local/backend/v2/internal/application/generation"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/domain/economy"
	"gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/moonwheel"
	"gxb.local/backend/v2/internal/domain/grant"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/eventmoonwheel"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

type testTx struct{}

func (testTx) QueryRow(context.Context, string, ...any) tx.Row             { return nil }
func (testTx) Exec(context.Context, string, ...any) (tx.CommandTag, error) { return nil, nil }
func (testTx) Commit(context.Context) error                                { return nil }
func (testTx) Rollback(context.Context) error                              { return nil }

type fakeStore struct {
	state map[identity.PlayerID]d.State
}

func (f *fakeStore) ReadMoonWheelStateTx(_ context.Context, _ tx.Queryer, _ int64, playerID identity.PlayerID) (d.State, bool, error) {
	state, found := f.state[playerID]
	return state, found, nil
}

func (f *fakeStore) LockMoonWheelStateTx(_ context.Context, _ tx.Tx, _ int64, playerID identity.PlayerID, initial d.State, _ time.Time) (d.State, error) {
	if f.state == nil {
		f.state = map[identity.PlayerID]d.State{}
	}
	state, found := f.state[playerID]
	if !found {
		state = initial
		f.state[playerID] = state
	}
	return state, nil
}

func (f *fakeStore) SaveMoonWheelStateTx(_ context.Context, _ tx.Tx, _ int64, playerID identity.PlayerID, state d.State, _ time.Time) error {
	if f.state == nil {
		f.state = map[identity.PlayerID]d.State{}
	}
	f.state[playerID] = state
	return nil
}

func (f *fakeStore) PurgeMoonWheelSettledTx(context.Context, tx.Tx, time.Time, int) (int64, error) {
	return 0, nil
}

type fakeContent struct{ catalog eventmoonwheel.Catalog }

func (f fakeContent) EventMoonWheelCatalogTx(context.Context, tx.Queryer, string) (eventmoonwheel.Catalog, error) {
	return f.catalog, nil
}

type fakePrivileges struct{ vip int64 }

func (f fakePrivileges) SnapshotTx(context.Context, tx.Queryer, identity.PlayerID, time.Time) (appi5.PrivilegeSnapshot, error) {
	return appi5.PrivilegeSnapshot{VIPLevel: f.vip}, nil
}

type fakeStacks struct{ quantity int64 }

func (f fakeStacks) ReadStackTx(context.Context, tx.Queryer, identity.PlayerID, int64) (economy.StackState, bool, error) {
	return economy.StackState{Quantity: f.quantity}, true, nil
}

type fakeCharges struct {
	appevents.ChargeReads
	amount int64
}

func (f fakeCharges) PlayerChargeTx(context.Context, tx.Queryer, identity.PlayerID, time.Time, time.Time) (int64, error) {
	return f.amount, nil
}

type fakeGrant struct{}

func (fakeGrant) SettleGrantTx(context.Context, tx.Tx, identity.ActorContext, grant.Plan, operation.Context, appi5.GrantTxOptions) (appi5.GrantResult, error) {
	return appi5.GrantResult{}, nil
}

type fakeExchange struct{}

func (fakeExchange) PrepareMaterialExchangeGrantTx(context.Context, tx.Tx, identity.ActorContext, appi5.MaterialExchangeRequest, operation.Context) (*appi5.PreparedMaterialExchange, error) {
	return nil, nil
}

func (fakeExchange) ApplyMaterialExchangeTx(context.Context, tx.Tx, *appi5.PreparedMaterialExchange) (appi5.MaterialExchangeResult, error) {
	return appi5.MaterialExchangeResult{}, nil
}

func applicationCatalog() eventmoonwheel.Catalog {
	slots := make([]eventmoonwheel.Slot, eventmoonwheel.WheelSlots)
	for index := range slots {
		slots[index] = eventmoonwheel.Slot{ID: int64(index + 1), ItemID: int64(60000000 + index), Name: "slot", ItemNum: 1}
	}
	slots[eventmoonwheel.RareSlot-1] = eventmoonwheel.Slot{ID: eventmoonwheel.RareSlot, ItemID: eventmoonwheel.EssenceItemID, Name: "essence", ItemNum: 1, IsRare: true}
	normal := make([]eventmoonwheel.Outcome, 13)
	for index := range normal {
		normal[index] = eventmoonwheel.Outcome{ID: int64(70000001 + index), ItemID: int64(60000000 + index), ItemNum: 1, Rate: 10000 / 13}
	}
	normal[0].Rate += eventmoonwheel.RateScale - 13*(10000/13)
	shop := make([]eventmoonwheel.ShopRow, eventmoonwheel.ShopRows)
	for index := range shop {
		shop[index] = eventmoonwheel.ShopRow{ID: int64(index + 1), ItemID: int64(61000000 + index), ItemNum: 1, Cost: 2, Times: 1}
	}
	return eventmoonwheel.Catalog{
		SchemaVersion: 1, ContractID: eventmoonwheel.ContractID, PolicyID: eventmoonwheel.PolicyID, PolicyVersion: eventmoonwheel.PolicyVersion,
		ActivityID: eventmoonwheel.ActivityID, DefaultDays: eventmoonwheel.DefaultDays, EssenceItemID: eventmoonwheel.EssenceItemID,
		Slots: slots, NormalPool: normal,
		RarePool: []eventmoonwheel.Outcome{{ID: 70009001, ItemID: eventmoonwheel.EssenceItemID, ItemNum: 1, Rate: eventmoonwheel.RateScale}},
		Shop:     shop,
		Summon: eventmoonwheel.Summon{Costs: []int64{0, 0, 0}, Counts: []int64{1, 1, 5}, NormalDropbox: eventmoonwheel.NormalDropbox,
			RareDropbox: eventmoonwheel.RareDropbox, RateStep: eventmoonwheel.RateStep, IsReset: true},
	}
}

func applicationScope(t *testing.T) appevents.MutationScope {
	t.Helper()
	at := time.Date(2026, 1, 5, 22, 0, 0, 0, time.UTC)
	uuid, err := ids.NewUUID()
	if err != nil {
		t.Fatal(err)
	}
	op := operation.Context{ID: uuid, StartedAt: at, EntropySeed: [32]byte{1}}
	timed, err := generation.NewTimedOperation(op, at)
	if err != nil {
		t.Fatal(err)
	}
	return appevents.MutationScope{
		Tx: testTx{}, Actor: identity.ActorContext{PlayerID: 7, LogicalServerID: 1}, TimedOperation: timed,
		Occurrence:      events.Occurrence{ID: 11, ActivityID: eventmoonwheel.ActivityID, StartsAt: at.Add(-time.Hour)},
		Definition:      appevents.DefinitionRecord{Body: events.Definition{DefaultDays: eventmoonwheel.DefaultDays}},
		ContentRevision: "revision", GrantOperation: op,
	}
}

func applicationChild() *Child {
	return &Child{
		Store: &fakeStore{}, Content: fakeContent{catalog: applicationCatalog()},
		Privileges: fakePrivileges{}, Stacks: fakeStacks{quantity: 42}, Charges: fakeCharges{},
		Grant: appevents.ChoiceGrant{Grants: fakeGrant{}, Exchange: fakeExchange{}},
	}
}

func TestDetailsProjection(t *testing.T) {
	child := applicationChild()
	scope := applicationScope(t)
	details, err := child.DetailsTx(context.Background(), testTx{}, scope.Actor.PlayerID, scope.Occurrence, scope.TimedOperation.DecisionAt())
	if err != nil {
		t.Fatal(err)
	}
	if details["free_summon_times"] != int64(1) || details["normal"] != int64(0) || details["super"] != int64(0) ||
		details["summon_times"] != int64(0) || details["lucky_star"] != int64(42) || details["is_awards"] != "" ||
		details["exchange_times"] != "0|0|0|0|0|0|0|0|0" {
		t.Fatalf("details = %+v", details)
	}
	child.Charges = fakeCharges{amount: 250}
	child.Store.(*fakeStore).state = map[identity.PlayerID]d.State{scope.Actor.PlayerID: {SummonTimes: 1, ExchangeCounts: make([]int64, d.ExchangeRows)}}
	details, err = child.DetailsTx(context.Background(), testTx{}, scope.Actor.PlayerID, scope.Occurrence, scope.TimedOperation.DecisionAt())
	if err != nil {
		t.Fatal(err)
	}
	if details["free_summon_times"] != int64(2) {
		t.Fatalf("recharged free_summon_times = %+v", details)
	}
}

func TestSummonReplyUsesSummonTimes(t *testing.T) {
	child := applicationChild()
	scope := applicationScope(t)
	raw, err := child.summon(context.Background(), scope, SummonRequest{SummonType: SummonType, SummonIndex: 2})
	if err != nil {
		t.Fatal(err)
	}
	var reply map[string]any
	if err := json.Unmarshal(raw, &reply); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"awards", "free_summon_times", "lucky_star", "normal", "summon_times", "super"} {
		if _, present := reply[key]; !present {
			t.Fatalf("reply key %q missing: %+v", key, reply)
		}
	}
	if _, present := reply["score"]; present {
		t.Fatalf("reply carries the 1100 score key: %+v", reply)
	}
	if reply["summon_times"] != float64(1) || reply["normal"] != float64(eventmoonwheel.RateStep) {
		t.Fatalf("reply = %+v", reply)
	}
	if state := child.Store.(*fakeStore).state[scope.Actor.PlayerID]; state.SummonTimes != 1 {
		t.Fatalf("saved state = %+v", state)
	}
}

func TestSummonRejectsWrongIndex(t *testing.T) {
	child := applicationChild()
	scope := applicationScope(t)
	if _, err := child.summon(context.Background(), scope, SummonRequest{SummonType: SummonType, SummonIndex: 5}); !errors.Is(err, appevents.ErrClaimMalformed) {
		t.Fatalf("index 5 error = %v", err)
	}
}

func TestMutationsRejectEndedOccurrence(t *testing.T) {
	child := applicationChild()
	scope := applicationScope(t)
	ends := scope.TimedOperation.DecisionAt().Add(-time.Minute)
	scope.Occurrence.EndsAt = &ends
	if _, err := child.ClaimRewardTx(context.Background(), scope, appevents.RewardRequest{ActivityID: eventmoonwheel.ActivityID, AwardID: 1, HasAward: true}); !errors.Is(err, appevents.ErrClaimRejected) {
		t.Fatalf("ended claim err = %v", err)
	}
	if _, err := child.summon(context.Background(), scope, SummonRequest{SummonType: SummonType, SummonIndex: 2}); !errors.Is(err, appevents.ErrClaimRejected) {
		t.Fatalf("ended summon err = %v", err)
	}
	if _, found := child.Store.(*fakeStore).state[scope.Actor.PlayerID]; found {
		t.Fatal("ended mutation wrote state")
	}
}

func TestExactDetailsUsesDefinitionDefaultDays(t *testing.T) {
	child := applicationChild()
	scope := applicationScope(t)
	at := scope.TimedOperation.DecisionAt()
	occurrence := scope.Occurrence
	occurrence.StartsAt = at.Add(-10 * 24 * time.Hour)
	definition := appevents.DefinitionRecord{
		Body: events.Definition{ActivityID: eventmoonwheel.ActivityID, Revision: 1, DefaultDays: 2}, ContentRevision: "revision",
	}
	details, err := child.ExactDetailsTx(context.Background(), testTx{}, scope.Actor.PlayerID, occurrence, definition, at)
	if err != nil {
		t.Fatal(err)
	}
	if details["free_summon_times"] != int64(2) {
		t.Fatalf("definition default days not applied: %+v", details)
	}
}

func TestClaimRewardIncrementsExchangeCount(t *testing.T) {
	child := applicationChild()
	scope := applicationScope(t)
	result, err := child.ClaimRewardTx(context.Background(), scope, appevents.RewardRequest{ActivityID: eventmoonwheel.ActivityID, AwardID: 1, HasAward: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Awards) != 1 || result.LuckyStar == nil {
		t.Fatalf("claim result = %+v", result)
	}
	state := child.Store.(*fakeStore).state[scope.Actor.PlayerID]
	if state.ExchangeCounts[0] != 1 {
		t.Fatalf("exchange counts = %+v", state.ExchangeCounts)
	}
	if _, err := child.ClaimRewardTx(context.Background(), scope, appevents.RewardRequest{ActivityID: eventmoonwheel.ActivityID, AwardID: 1, HasAward: true}); !errors.Is(err, appevents.ErrClaimRejected) {
		t.Fatalf("second claim error = %v", err)
	}
}
