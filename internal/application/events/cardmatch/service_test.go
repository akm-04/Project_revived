package cardmatch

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
	d "gxb.local/backend/v2/internal/domain/events/cardmatch"
	"gxb.local/backend/v2/internal/domain/grant"
	"gxb.local/backend/v2/internal/domain/identity"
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

func (f *fakeStore) ReadCardMatchStateTx(context.Context, tx.Queryer, int64, identity.PlayerID) (d.State, bool, error) {
	return f.state.Normalize(), f.found, nil
}

func (f *fakeStore) LockCardMatchStateTx(context.Context, tx.Tx, int64, identity.PlayerID, d.State, time.Time) (d.State, error) {
	return f.state.Normalize(), nil
}

func (f *fakeStore) SaveCardMatchStateTx(_ context.Context, _ tx.Tx, _ int64, _ identity.PlayerID, state d.State, _ time.Time) error {
	f.saved, f.state = state, state
	return nil
}

func (f *fakeStore) PurgeCardMatchSettledTx(context.Context, tx.Tx, time.Time, int) (int64, error) {
	return 0, nil
}

type fakeCosts struct {
	calls int
	cost  appi5.MaterialCost
}

func (f *fakeCosts) DebitMaterialCostTx(_ context.Context, _ tx.Tx, _ identity.PlayerID, cost appi5.MaterialCost, _ operation.Context) (appi5.MaterialDebitResult, error) {
	f.calls++
	f.cost = cost
	return appi5.MaterialDebitResult{}, nil
}

type fakeGrant struct {
	calls int
	cost  appi5.MaterialCost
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
}

func (f *fakeExchange) PrepareMaterialExchangeGrantTx(_ context.Context, _ tx.Tx, _ identity.ActorContext, request appi5.MaterialExchangeRequest, _ operation.Context) (*appi5.PreparedMaterialExchange, error) {
	f.calls++
	f.cost = request.Cost
	return &appi5.PreparedMaterialExchange{}, nil
}

func (f *fakeExchange) ApplyMaterialExchangeTx(context.Context, tx.Tx, *appi5.PreparedMaterialExchange) (appi5.MaterialExchangeResult, error) {
	return appi5.MaterialExchangeResult{}, nil
}

func scopeAt(t *testing.T, at time.Time) appevents.MutationScope {
	t.Helper()
	var id ids.UUID
	id[15] = 9
	timed, err := generation.NewTimedOperation(operation.Context{ID: id, StartedAt: at}, at)
	if err != nil {
		t.Fatal(err)
	}
	end := at.Add(time.Hour)
	return appevents.MutationScope{
		Tx: testTx{}, Actor: identity.ActorContext{PlayerID: 100001, LogicalServerID: 1}, TimedOperation: timed,
		Occurrence: events.Occurrence{ID: 55, LogicalServerID: 1, ActivityID: d.ActivityID, StartsAt: at.Add(-time.Hour), EndsAt: &end},
		Definition: appevents.DefinitionRecord{ActivityID: d.ActivityID, ContentRevision: "content",
			Body: events.Definition{ActivityID: d.ActivityID, Revision: 1, Archetype: events.ArchetypeMinigame}},
		ContentRevision: "content", GrantOperation: operation.Context{ID: id, StartedAt: at},
	}
}

func newChild() (*Child, *fakeStore, *fakeCosts, *fakeGrant, *fakeExchange) {
	store := &fakeStore{}
	costs := &fakeCosts{}
	grants := &fakeGrant{}
	exchange := &fakeExchange{}
	return &Child{
		Store: store, Costs: costs,
		Grant: appevents.ChoiceGrant{Grants: grants, Exchange: exchange},
	}, store, costs, grants, exchange
}

func TestDetailsShowAnEmptyBoardBeforeTheFirstFlip(t *testing.T) {
	at := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	child, _, _, _, _ := newChild()
	body, err := child.DetailsTx(context.Background(), testTx{}, 100001, scopeAt(t, at).Occurrence, at)
	if err != nil {
		t.Fatal(err)
	}
	if len(body["cards"].([]int64)) != 0 || len(body["record"].([]int64)) != d.BoardSlots {
		t.Fatalf("details = %#v", body)
	}
	if len(body["exchange_times"].([]int64)) != d.ShopRows {
		t.Fatalf("exchange_times = %#v", body["exchange_times"])
	}
}

func TestExactDetailsRefusesAnUnpinnedRevision(t *testing.T) {
	at := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	child, _, _, _, _ := newChild()
	scope := scopeAt(t, at)
	definition := scope.Definition
	definition.ContentRevision = ""
	if _, err := child.ExactDetailsTx(context.Background(), testTx{}, 100001, scope.Occurrence, definition, at); !errors.Is(err, appevents.ErrCatalogueMissing) {
		t.Fatalf("unpinned revision err = %v", err)
	}
}

func TestFirstFlipIsFreeAndCreatesTheBoard(t *testing.T) {
	at := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	child, store, costs, _, _ := newChild()
	body, err := child.flip(context.Background(), scopeAt(t, at), FlipRequest{Pos: 1})
	if err != nil {
		t.Fatal(err)
	}
	if costs.calls != 0 {
		t.Fatalf("first flip debited %d times", costs.calls)
	}
	if store.saved.Revealed() != 1 || len(store.saved.Cards) != d.CardKinds {
		t.Fatalf("saved = %#v", store.saved)
	}
	var reply map[string]any
	if err := json.Unmarshal(body, &reply); err != nil {
		t.Fatal(err)
	}
	if reply["get_card"] != float64(store.saved.Cards[0]) {
		t.Fatalf("get_card = %#v cards[0] = %d", reply["get_card"], store.saved.Cards[0])
	}
	if _, ok := reply["awards"]; ok {
		t.Fatalf("a miss carried awards: %#v", reply)
	}
}

func TestPricedFlipDebitsCrystals(t *testing.T) {
	at := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	child, store, costs, _, _ := newChild()
	store.state.Cards = []int64{3, 4, 5, 6, 7, 8, 9, 10, 11}
	store.state.Record[0], store.state.Record[2], store.state.Record[4] = 3, 4, 5
	if _, err := child.flip(context.Background(), scopeAt(t, at), FlipRequest{Pos: 7}); err != nil {
		t.Fatal(err)
	}
	if costs.calls != 1 || len(costs.cost.Scalars) != 1 || costs.cost.Scalars[0].ResourceKey != "crystal" || costs.cost.Scalars[0].Amount != 200 {
		t.Fatalf("cost = %#v calls %d", costs.cost, costs.calls)
	}
}

func TestMatchingFlipGrantsTheCardItemAndItsCostTogether(t *testing.T) {
	at := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	child, store, costs, grants, exchange := newChild()
	store.state.Cards = []int64{3, 4, 5, 6, 7, 8, 9, 10, 11}
	store.state.Record[0], store.state.Record[2], store.state.Record[4] = 3, 4, 5
	body, err := child.flip(context.Background(), scopeAt(t, at), FlipRequest{Pos: 2})
	if err != nil {
		t.Fatal(err)
	}
	if costs.calls != 0 || exchange.calls != 1 {
		t.Fatalf("match route costs=%d exchange=%d", costs.calls, exchange.calls)
	}
	var reply map[string]any
	if err := json.Unmarshal(body, &reply); err != nil {
		t.Fatal(err)
	}
	awards, ok := reply["awards"].([]any)
	if !ok || len(awards) != 1 {
		t.Fatalf("awards = %#v", reply["awards"])
	}
	entry := awards[0].(map[string]any)
	if entry["table_id"] != float64(50001007) || entry["item_num"] != float64(1) {
		t.Fatalf("award = %#v", entry)
	}
	base := reply["base_info"].(map[string]any)
	if base["record"].([]any)[1] != float64(3) {
		t.Fatalf("base_info.record = %#v", base["record"])
	}
	_ = grants
}

func TestSpecialPairRepliesWithTheRefreshedScores(t *testing.T) {
	at := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	child, store, _, _, _ := newChild()
	store.state.Cards = []int64{3, 4, 5, 6, 7, 8, d.SpecialCardID, 10, 11}
	store.state.Record[12] = d.SpecialCardID
	body, err := child.flip(context.Background(), scopeAt(t, at), FlipRequest{Pos: 14})
	if err != nil {
		t.Fatal(err)
	}
	var reply map[string]any
	if err := json.Unmarshal(body, &reply); err != nil {
		t.Fatal(err)
	}
	if _, ok := reply["awards"]; ok {
		t.Fatalf("special pair carried awards: %#v", reply)
	}
	base := reply["base_info"].(map[string]any)
	if base["scores"] != float64(1) {
		t.Fatalf("scores = %#v", base["scores"])
	}
}

func TestFlipRefusesARevealedSlotAndAnOffBoardPosition(t *testing.T) {
	at := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	child, store, _, _, _ := newChild()
	store.state.Cards = []int64{3, 4, 5, 6, 7, 8, 9, 10, 11}
	store.state.Record[0] = 3
	if _, err := child.flip(context.Background(), scopeAt(t, at), FlipRequest{Pos: 1}); !errors.Is(err, appevents.ErrClaimRejected) {
		t.Fatalf("revealed slot err = %v", err)
	}
	if _, err := child.Flip(context.Background(), identity.ActorContext{PlayerID: 100001}, FlipRequest{Pos: 19}, operation.Context{}); !errors.Is(err, appevents.ErrClaimMalformed) {
		t.Fatalf("slot 19 err = %v", err)
	}
}

func TestNewTurnIsFreeOnAnEmptyBoardAndChargedAfterAFlip(t *testing.T) {
	at := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	child, store, costs, _, _ := newChild()
	if _, err := child.newTurn(context.Background(), scopeAt(t, at)); err != nil {
		t.Fatal(err)
	}
	if costs.calls != 0 || len(store.saved.Cards) != d.CardKinds {
		t.Fatalf("free turn costs=%d cards=%d", costs.calls, len(store.saved.Cards))
	}
	store.state.Record[0] = store.state.Cards[0]
	if _, err := child.newTurn(context.Background(), scopeAt(t, at)); err != nil {
		t.Fatal(err)
	}
	if costs.calls != 1 || costs.cost.Scalars[0].Amount != d.ResetCost {
		t.Fatalf("paid turn cost = %#v", costs.cost)
	}
}

func TestShopSpendsScoresAndHonoursTheLimit(t *testing.T) {
	at := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	child, store, _, grants, exchange := newChild()
	store.state.Scores = 3
	result, err := child.ClaimRewardTx(context.Background(), scopeAt(t, at), appevents.RewardRequest{ActivityID: d.ActivityID, HasAward: true, AwardID: 1})
	if err != nil {
		t.Fatal(err)
	}
	if result.Counters["scores"] != 1 || store.saved.Exchange[0] != 1 {
		t.Fatalf("result = %#v saved = %#v", result.Counters, store.saved.Exchange)
	}
	if exchange.calls != 0 || grants.calls != 1 {
		t.Fatalf("free exchange path exchange=%d grants=%d", exchange.calls, grants.calls)
	}
	if _, err := child.ClaimRewardTx(context.Background(), scopeAt(t, at), appevents.RewardRequest{ActivityID: d.ActivityID, HasAward: true, AwardID: 1}); !errors.Is(err, appevents.ErrClaimRejected) {
		t.Fatalf("sold out err = %v", err)
	}
}

func TestShopRefusesAnEmptyScorePurse(t *testing.T) {
	at := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	child, _, _, _, _ := newChild()
	if _, err := child.ClaimRewardTx(context.Background(), scopeAt(t, at), appevents.RewardRequest{ActivityID: d.ActivityID, HasAward: true, AwardID: 4}); !errors.Is(err, appevents.ErrClaimRejected) {
		t.Fatalf("no score err = %v", err)
	}
	if _, err := child.ClaimRewardTx(context.Background(), scopeAt(t, at), appevents.RewardRequest{ActivityID: d.ActivityID, HasAward: true, AwardID: 8}); !errors.Is(err, appevents.ErrClaimMalformed) {
		t.Fatalf("row 8 err = %v", err)
	}
	if _, err := child.ClaimRewardTx(context.Background(), scopeAt(t, at), appevents.RewardRequest{ActivityID: d.ActivityID}); !errors.Is(err, appevents.ErrClaimMalformed) {
		t.Fatalf("award-less err = %v", err)
	}
}
