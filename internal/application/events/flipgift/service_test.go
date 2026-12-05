package flipgift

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
	d "gxb.local/backend/v2/internal/domain/events/flipgift"
	"gxb.local/backend/v2/internal/domain/grant"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/domain/modes"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

type testTx struct{}

func (testTx) QueryRow(context.Context, string, ...any) tx.Row             { return testRow{} }
func (testTx) Exec(context.Context, string, ...any) (tx.CommandTag, error) { return testTag(1), nil }
func (testTx) Commit(context.Context) error                                { return nil }
func (testTx) Rollback(context.Context) error                              { return nil }

type testRow struct{}

func (testRow) Scan(...any) error { return errors.New("unexpected scan") }

type testTag int64

func (tag testTag) RowsAffected() int64 { return int64(tag) }

type fakeStore struct {
	state d.State
	found bool
	saved d.State
}

func (f *fakeStore) ReadFlipGiftStateTx(context.Context, tx.Queryer, int64, identity.PlayerID) (d.State, bool, error) {
	return f.state, f.found, nil
}

func (f *fakeStore) LockFlipGiftStateTx(context.Context, tx.Tx, int64, identity.PlayerID, d.State, time.Time) (d.State, error) {
	return f.state, nil
}

func (f *fakeStore) SaveFlipGiftStateTx(_ context.Context, _ tx.Tx, _ int64, _ identity.PlayerID, state d.State, _ time.Time) error {
	f.saved = state
	f.state = state
	return nil
}

func (f *fakeStore) PurgeFlipGiftSettledTx(context.Context, tx.Tx, int64, time.Time, int) (int64, error) {
	return 0, nil
}

type fakeCharges struct {
	diamonds int64
	err      error
}

func (f fakeCharges) PlayerChargeTx(context.Context, tx.Queryer, identity.PlayerID, time.Time, time.Time) (int64, error) {
	return f.diamonds, f.err
}

func (fakeCharges) ServerChargeTx(context.Context, tx.Queryer, identity.LogicalServerID, time.Time, time.Time) (int64, error) {
	return 0, nil
}

func (fakeCharges) PlayerChargedTx(context.Context, tx.Queryer, identity.PlayerID, time.Time, time.Time) (bool, error) {
	return false, nil
}

func (fakeCharges) LifetimeChargeTx(context.Context, tx.Queryer, identity.PlayerID) (int64, bool, error) {
	return 0, false, nil
}

type fakeGrant struct {
	calls int
	lines []grant.Line
}

func (f *fakeGrant) SettleGrantTx(_ context.Context, _ tx.Tx, _ identity.ActorContext, plan grant.Plan, _ operation.Context, _ appi5.GrantTxOptions) (appi5.GrantResult, error) {
	f.calls++
	f.lines = append([]grant.Line(nil), plan.Lines...)
	return appi5.GrantResult{}, nil
}

type fakeExchange struct {
	calls int
	cost  appi5.MaterialCost
	lines []grant.Line
}

func (f *fakeExchange) PrepareMaterialExchangeGrantTx(_ context.Context, _ tx.Tx, _ identity.ActorContext, request appi5.MaterialExchangeRequest, _ operation.Context) (*appi5.PreparedMaterialExchange, error) {
	f.calls++
	f.cost = request.Cost
	f.lines = append([]grant.Line(nil), request.Restoration.Lines...)
	return &appi5.PreparedMaterialExchange{}, nil
}

func (f *fakeExchange) ApplyMaterialExchangeTx(context.Context, tx.Tx, *appi5.PreparedMaterialExchange) (appi5.MaterialExchangeResult, error) {
	return appi5.MaterialExchangeResult{}, nil
}

func actorContext() identity.ActorContext {
	return identity.ActorContext{PlayerID: 100001, LogicalServerID: 1}
}

func scopeAt(t *testing.T, at time.Time, activityID int64) appevents.MutationScope {
	t.Helper()
	var id ids.UUID
	id[15] = 9
	timed, err := generation.NewTimedOperation(operation.Context{ID: id, StartedAt: at}, at)
	if err != nil {
		t.Fatal(err)
	}
	end := at.Add(time.Hour)
	return appevents.MutationScope{
		Tx: testTx{}, Actor: actorContext(), TimedOperation: timed,
		Occurrence: events.Occurrence{ID: 55, LogicalServerID: 1, ActivityID: activityID, StartsAt: at.Add(-time.Hour), EndsAt: &end},
		Definition: appevents.DefinitionRecord{ActivityID: activityID, ContentRevision: "content",
			Body: events.Definition{ActivityID: activityID, Revision: 1, Archetype: events.ArchetypeMinigame}},
		ContentRevision: "content", GrantOperation: operation.Context{ID: id, StartedAt: at},
	}
}

func newChild(activityID int64) (*Child, *fakeStore, *fakeGrant, *fakeExchange) {
	store := &fakeStore{}
	grants := &fakeGrant{}
	exchange := &fakeExchange{}
	child := &Child{
		ActivityID: activityID, Store: store,
		Grant: appevents.ChoiceGrant{Grants: grants, Exchange: exchange},
	}
	return child, store, grants, exchange
}

func decodeReply(t *testing.T, raw json.RawMessage) map[string]any {
	t.Helper()
	var reply map[string]any
	if err := json.Unmarshal(raw, &reply); err != nil {
		t.Fatal(err)
	}
	return reply
}

func TestConsumeGiftDetailsTx(t *testing.T) {
	at := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	child, store, _, _ := newChild(d.ConsumeGiftActivityID)
	store.found = true
	store.state = d.State{FlipCount: 35, CatClaimed: 1, LastFreeDay: modes.Day(at)}
	body, err := child.DetailsTx(context.Background(), testTx{}, 100001, scopeAt(t, at, d.ConsumeGiftActivityID).Occurrence, at)
	if err != nil {
		t.Fatal(err)
	}
	if body["free_summon_times"] != int64(0) {
		t.Fatalf("free_summon_times = %#v", body["free_summon_times"])
	}
	record := body["record_info"].(map[string]any)
	if record["cur_num"] != int64(5) || record["record"] != int64(0) {
		t.Fatalf("record_info = %#v", record)
	}
}

func TestChargeGiftDetailsTx(t *testing.T) {
	at := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	child, store, _, _ := newChild(d.ChargeGiftActivityID)
	child.Charges = fakeCharges{diamonds: 350}
	store.found = true
	store.state = d.State{FlipCount: 2, CatClaimed: 0}
	body, err := child.DetailsTx(context.Background(), testTx{}, 100001, scopeAt(t, at, d.ChargeGiftActivityID).Occurrence, at)
	if err != nil {
		t.Fatal(err)
	}
	if body["times"] != int64(1) {
		t.Fatalf("times = %#v", body["times"])
	}
	record := body["record_info"].(map[string]any)
	if record["cur_num"] != int64(2) || record["record"] != int64(0) {
		t.Fatalf("record_info = %#v", record)
	}
}

func TestConsumeGiftFreeFlip(t *testing.T) {
	at := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	child, store, grants, exchange := newChild(d.ConsumeGiftActivityID)
	raw, err := child.summon(context.Background(), scopeAt(t, at, d.ConsumeGiftActivityID), 1)
	if err != nil {
		t.Fatal(err)
	}
	if exchange.calls != 0 || grants.calls != 1 || len(grants.lines) != 1 {
		t.Fatalf("free grant path = exchange %d grants %d lines %+v", exchange.calls, grants.calls, grants.lines)
	}
	if store.saved.FlipCount != 1 || store.saved.LastFreeDay != modes.Day(at) {
		t.Fatalf("state = %+v", store.saved)
	}
	reply := decodeReply(t, raw)
	record := reply["record_info"].(map[string]any)
	if record["cur_num"] != float64(1) || record["record"] != float64(0) || len(reply["awards"].([]any)) != 1 {
		t.Fatalf("reply = %#v", reply)
	}
}

func TestConsumeGiftFreeFlipSpent(t *testing.T) {
	at := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	child, store, _, _ := newChild(d.ConsumeGiftActivityID)
	store.state = d.State{LastFreeDay: modes.Day(at)}
	if _, err := child.summon(context.Background(), scopeAt(t, at, d.ConsumeGiftActivityID), 1); !errors.Is(err, appevents.ErrClaimRejected) {
		t.Fatalf("spent free = %v", err)
	}
}

func TestConsumeGiftFiveDebitsCrystal(t *testing.T) {
	at := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	child, store, _, exchange := newChild(d.ConsumeGiftActivityID)
	raw, err := child.summon(context.Background(), scopeAt(t, at, d.ConsumeGiftActivityID), 3)
	if err != nil {
		t.Fatal(err)
	}
	if exchange.calls != 1 || len(exchange.cost.Scalars) != 1 || exchange.cost.Scalars[0].Amount != d.ConsumeFiveCost ||
		exchange.cost.Scalars[0].ResourceKey != "crystal" {
		t.Fatalf("cost = %+v", exchange.cost)
	}
	if store.saved.FlipCount != 5 || len(exchange.lines) != 5 {
		t.Fatalf("state = %+v lines = %d", store.saved, len(exchange.lines))
	}
	reply := decodeReply(t, raw)
	if len(reply["awards"].([]any)) != 5 {
		t.Fatalf("awards = %#v", reply["awards"])
	}
}

func TestConsumeGiftTicketDebitsTicket(t *testing.T) {
	at := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	child, _, _, exchange := newChild(d.ConsumeGiftActivityID)
	if _, err := child.summon(context.Background(), scopeAt(t, at, d.ConsumeGiftActivityID), 4); err != nil {
		t.Fatal(err)
	}
	if len(exchange.cost.Stacks) != 1 || exchange.cost.Stacks[0].ItemID != d.ConsumeTicketItemID || exchange.cost.Stacks[0].Amount != 1 {
		t.Fatalf("cost = %+v", exchange.cost)
	}
	if len(exchange.cost.Scalars) != 0 {
		t.Fatalf("unexpected crystal cost = %+v", exchange.cost.Scalars)
	}
}

func TestChargeGiftFiveUsesEarnedFlips(t *testing.T) {
	at := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	child, store, grants, exchange := newChild(d.ChargeGiftActivityID)
	child.Charges = fakeCharges{diamonds: 500}
	raw, err := child.summon(context.Background(), scopeAt(t, at, d.ChargeGiftActivityID), 2)
	if err != nil {
		t.Fatal(err)
	}
	if exchange.calls != 0 || grants.calls != 1 || store.saved.FlipCount != 5 || len(grants.lines) != 5 {
		t.Fatalf("state = %+v grants = %d exchange = %d", store.saved, grants.calls, exchange.calls)
	}
	reply := decodeReply(t, raw)
	if len(reply["awards"].([]any)) != 5 {
		t.Fatalf("awards = %#v", reply["awards"])
	}
	if _, present := reply["record_info"]; present {
		t.Fatalf("charge reply carries record_info: %#v", reply)
	}
}

func TestChargeGiftRefusesUnaffordableFive(t *testing.T) {
	at := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	child, _, _, _ := newChild(d.ChargeGiftActivityID)
	child.Charges = fakeCharges{diamonds: 100}
	if _, err := child.summon(context.Background(), scopeAt(t, at, d.ChargeGiftActivityID), 2); !errors.Is(err, appevents.ErrClaimRejected) {
		t.Fatalf("unaffordable = %v", err)
	}
}

func TestSummonRejectsWrongType(t *testing.T) {
	child := &Child{ActivityID: d.ConsumeGiftActivityID}
	if _, err := child.Summon(context.Background(), actorContext(), d.ChargeSummonType, 1, operation.Context{}); !errors.Is(err, d.ErrInvalid) {
		t.Fatalf("wrong type = %v", err)
	}
}

func TestCatClaimGrantsRareAndAdvances(t *testing.T) {
	at := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	child, store, grants, _ := newChild(d.ConsumeGiftActivityID)
	store.state = d.State{FlipCount: 30}
	result, err := child.ClaimRewardTx(context.Background(), scopeAt(t, at, d.ConsumeGiftActivityID),
		appevents.RewardRequest{ActivityID: d.ConsumeGiftActivityID})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Awards) != 1 || store.saved.CatClaimed != 1 || grants.calls != 1 {
		t.Fatalf("claim = %+v state = %+v grants = %d", result, store.saved, grants.calls)
	}
	if len(grants.lines) != 1 || grants.lines[0].ItemID != 60001286 || grants.lines[0].Amount != 50 {
		t.Fatalf("lines = %+v", grants.lines)
	}
}

func TestCatClaimRefusesWithoutRecord(t *testing.T) {
	at := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	child, store, _, _ := newChild(d.ConsumeGiftActivityID)
	store.state = d.State{FlipCount: 29}
	if _, err := child.ClaimRewardTx(context.Background(), scopeAt(t, at, d.ConsumeGiftActivityID),
		appevents.RewardRequest{ActivityID: d.ConsumeGiftActivityID}); !errors.Is(err, appevents.ErrClaimRejected) {
		t.Fatalf("no record = %v", err)
	}
}

func TestCatClaimRejectsAwardID(t *testing.T) {
	at := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	child, _, _, _ := newChild(d.ConsumeGiftActivityID)
	if _, err := child.ClaimRewardTx(context.Background(), scopeAt(t, at, d.ConsumeGiftActivityID),
		appevents.RewardRequest{ActivityID: d.ConsumeGiftActivityID, HasAward: true, AwardID: 2}); !errors.Is(err, appevents.ErrClaimMalformed) {
		t.Fatalf("award id = %v", err)
	}
}

func TestCatalogueGate(t *testing.T) {
	child := &Child{ActivityID: d.ChargeGiftActivityID}
	if err := child.CheckCatalogueTx(context.Background(), testTx{}, d.ChargeGiftActivityID, "rev"); err != nil {
		t.Fatalf("gate = %v", err)
	}
	if err := child.CheckCatalogueTx(context.Background(), testTx{}, d.ChargeGiftActivityID, ""); !errors.Is(err, appevents.ErrCatalogueMissing) {
		t.Fatalf("empty revision = %v", err)
	}
	if err := child.CheckCatalogueTx(context.Background(), testTx{}, 1180, "rev"); !errors.Is(err, appevents.ErrCatalogueMissing) {
		t.Fatalf("wrong activity = %v", err)
	}
}
