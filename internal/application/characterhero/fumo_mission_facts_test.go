package characterhero

import (
	"context"
	"errors"
	"testing"
	"time"

	appgeneration "gxb.local/backend/v2/internal/application/generation"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/domain/character"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/domain/objective"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

type fumoMissionOpen struct{}

func (fumoMissionOpen) LockOpenObjectivesTx(context.Context, tx.Tx, identity.PlayerID) ([]objective.Instance, []appi5.ObjectiveDefinition, error) {
	return nil, nil, nil
}

type fumoMissionRecorder struct {
	facts []objective.Fact
	txs   []tx.Tx
}

func (r *fumoMissionRecorder) ObserveTx(_ context.Context, t tx.Tx, _ operation.Context, facts ...objective.Fact) error {
	r.facts = append(r.facts, facts...)
	r.txs = append(r.txs, t)
	return nil
}

// fumoInertMissionStore satisfies the port identity check only: no mission
// materializer is composed, so no I5 store method is reached.
type fumoInertMissionStore struct{ appi5.Store }

type fumoMissionClock struct{ at time.Time }

func (c fumoMissionClock) Now(context.Context) (time.Time, error) { return c.at, nil }

type fumoFailingProgressionStore struct{ *progStore }

func (fumoFailingProgressionStore) SaveHeroStateTx(context.Context, tx.Tx, character.Hero, int64) error {
	return errors.New("hero save refused")
}

func attachFumoMissionFacts(svc *Service) *fumoMissionRecorder {
	recorder := &fumoMissionRecorder{}
	svc.Facts = appi5.ObjectiveFacts{Owner: appi5.Service{Store: fumoInertMissionStore{}, Receipts: svc.Receipts}, Open: fumoMissionOpen{}, Observer: recorder}
	svc.Timed = appgeneration.TimedRunner{Binder: appgeneration.Binder{Time: fumoMissionClock{at: time.Unix(1, 0).UTC()}}}
	return recorder
}

func equippedFumoHero(t *testing.T, fumo int64) (Service, *progStore, *equipmentI5Store) {
	t.Helper()
	now := time.Unix(1, 0).UTC()
	h := heroAt(11, 1001, 1001, 3, 10, 0, now)
	h.Equipment[4] = 1
	h.Fumo[4] = fumo
	return fumoFixture(t, h, 10000, map[int64]int64{20001038: 1}, 20001016, true)
}

func TestFeedFumoEmitsEquipmentEnchantedMissionFactOnce(t *testing.T) {
	svc, _, _ := equippedFumoHero(t, 0)
	recorder := attachFumoMissionFacts(&svc)
	op := testOp(t, "5a5a5a5a-5a5a-4a5a-8a5a-5a5a5a5a5a5a")
	if _, err := svc.FeedFumo(context.Background(), testActor(t), 11, 5, []int64{20001038}, op); err != nil {
		t.Fatal(err)
	}
	if len(recorder.facts) != 1 {
		t.Fatalf("feed fumo facts %#v", recorder.facts)
	}
	fact := recorder.facts[0]
	if fact.Kind != "EQUIPMENT_ENCHANTED" || fact.Delta != 1 || fact.SourceDomain != "character-hero" || fact.SourceBusinessKey != op.ID.String() || fact.PlayerID != testActor(t).PlayerID {
		t.Fatalf("feed fumo fact shape %#v", fact)
	}
	if recorder.txs[0] == nil {
		t.Fatal("feed fumo fact was recorded outside a transaction")
	}
	if _, err := svc.FeedFumo(context.Background(), testActor(t), 11, 5, []int64{20001038}, op); err != nil {
		t.Fatal(err)
	}
	if len(recorder.facts) != 1 {
		t.Fatalf("receipt replay emitted facts %#v", recorder.facts)
	}
}

func TestQuickFumoEmitsEquipmentEnchantedMissionFactOnce(t *testing.T) {
	svc, _, _ := equippedFumoHero(t, 0)
	recorder := attachFumoMissionFacts(&svc)
	svc.Timed.Runner = tx.Runner{DB: fakeDB{}}
	svc.DailyConsume = &quickFumoCounters{}
	svc.MaterialCosts = quickFumoDebit{}
	op := testOp(t, "6b6b6b6b-6b6b-4b6b-8b6b-6b6b6b6b6b6b")
	if _, err := svc.QuickFumo(context.Background(), testActor(t), 11, 5, op); err != nil {
		t.Fatal(err)
	}
	if len(recorder.facts) != 1 {
		t.Fatalf("quick fumo facts %#v", recorder.facts)
	}
	fact := recorder.facts[0]
	if fact.Kind != "EQUIPMENT_ENCHANTED" || fact.Delta != 1 || fact.SourceDomain != "character-hero" || fact.SourceBusinessKey != op.ID.String() || fact.PlayerID != testActor(t).PlayerID {
		t.Fatalf("quick fumo fact shape %#v", fact)
	}
	if recorder.txs[0] == nil {
		t.Fatal("quick fumo fact was recorded outside a transaction")
	}
}

func TestFeedFumoDoesNotEmitWhenTheOwnerWriteFails(t *testing.T) {
	svc, ps, _ := equippedFumoHero(t, 0)
	recorder := attachFumoMissionFacts(&svc)
	svc.ProgressionStore = fumoFailingProgressionStore{progStore: ps}
	if _, err := svc.FeedFumo(context.Background(), testActor(t), 11, 5, []int64{20001038}, testOp(t, "4b4b4b4b-4b4b-4b4b-8b4b-4b4b4b4b4b4b")); err == nil {
		t.Fatal("failing owner write reported success")
	}
	if len(recorder.facts) != 0 {
		t.Fatalf("fact escaped a failed transaction %#v", recorder.facts)
	}
}
