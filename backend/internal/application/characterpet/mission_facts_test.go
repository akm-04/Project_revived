package characterpet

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

type petMissionOpen struct{ events *[]string }

func (o petMissionOpen) LockOpenObjectivesTx(context.Context, tx.Tx, identity.PlayerID) ([]objective.Instance, []appi5.ObjectiveDefinition, error) {
	noteEvent(o.events, "lock-objectives")
	return nil, nil, nil
}

type petMissionRecorder struct {
	facts  []objective.Fact
	txs    []tx.Tx
	events *[]string
}

func (r *petMissionRecorder) ObserveTx(_ context.Context, t tx.Tx, _ operation.Context, facts ...objective.Fact) error {
	r.facts = append(r.facts, facts...)
	r.txs = append(r.txs, t)
	noteEvent(r.events, "record-fact")
	return nil
}

func noteEvent(events *[]string, name string) {
	if events != nil {
		*events = append(*events, name)
	}
}

// petInertMissionStore satisfies the port identity check only: an empty
// mission catalog leaves no instance that would reach an I5 store method.
type petInertMissionStore struct{ appi5.Store }

// petMissionStore is an empty mission catalog: it only proves when the mission
// and objective locks are prepared relative to the owner and I5 locks.
type petMissionStore struct {
	events *[]string
	root   objective.MissionRoot
}

func (m *petMissionStore) LockMissionRootTx(_ context.Context, _ tx.Tx, player identity.PlayerID, at time.Time) (objective.MissionRoot, error) {
	noteEvent(m.events, "lock-mission-root")
	if m.root.StateVersion != 0 {
		return m.root, nil
	}
	root, err := objective.NewMissionRoot(player, at)
	m.root = root
	return root, err
}

func (m *petMissionStore) ReadMissionRootTx(context.Context, tx.Queryer, identity.PlayerID) (objective.MissionRoot, error) {
	return m.root, nil
}

func (m *petMissionStore) SaveMissionRootTx(_ context.Context, _ tx.Tx, root objective.MissionRoot, _ int64) error {
	m.root = root
	return nil
}

func (*petMissionStore) DeletePreviousDailyMissionsTx(context.Context, tx.Tx, identity.PlayerID, string) error {
	return nil
}

func (*petMissionStore) InsertMissionInstanceTx(context.Context, tx.Tx, objective.Instance) error {
	return nil
}

func (*petMissionStore) ListMissionInstancesTx(context.Context, tx.Queryer, identity.PlayerID) ([]objective.Instance, error) {
	return nil, nil
}

func (*petMissionStore) SaveObjectiveTx(context.Context, tx.Tx, objective.Instance, int64) error {
	return nil
}

type petMissionCatalog struct{}

func (petMissionCatalog) MissionDefinitionsTx(context.Context, tx.Queryer, string) ([]objective.MissionDefinition, error) {
	return nil, nil
}

type petMissionObservations struct{}

func (petMissionObservations) MissionRosterTx(context.Context, tx.Queryer, appi5.MissionScope) ([]character.Hero, error) {
	return nil, nil
}

func (petMissionObservations) ObserveMissionTx(context.Context, tx.Queryer, appi5.MissionScope, []character.Hero, objective.MissionDefinition, int64, *appi5.MissionReadMemo) (appi5.MissionObservation, error) {
	return appi5.MissionObservation{}, nil
}

func (petMissionObservations) MealAllDayTx(context.Context, tx.Queryer, appi5.MissionScope) (bool, error) {
	return false, nil
}

type petMissionClock struct{ at time.Time }

func (c petMissionClock) Now(context.Context) (time.Time, error) { return c.at, nil }

func attachPetMissionFacts(svc *Service, events *[]string) *petMissionRecorder {
	recorder := &petMissionRecorder{events: events}
	missions := &appi5.MissionMaterializer{Store: &petMissionStore{events: events}, Catalog: petMissionCatalog{}, Observations: petMissionObservations{}}
	svc.Facts = appi5.ObjectiveFacts{Owner: appi5.Service{Store: petInertMissionStore{}, Receipts: svc.Receipts, Missions: missions}, Open: petMissionOpen{events: events}, Observer: recorder}
	svc.Timed = appgeneration.TimedRunner{Binder: appgeneration.Binder{Time: petMissionClock{at: time.Unix(1000, 0).UTC()}}}
	return recorder
}

type petSaveFailingStore struct{ *caStore }

func (petSaveFailingStore) SavePetStateTx(context.Context, tx.Tx, character.Pet, int64) error {
	return errors.New("pet save refused")
}

func TestFeedEmitsPetFedMissionFactOnce(t *testing.T) {
	svc, _, _, _, _ := progressionFixture(t)
	recorder := attachPetMissionFacts(&svc, nil)
	op := caOp(t, "9a9a9a9a-9a9a-4a9a-8a9a-9a9a9a9a9a9a", 3000)
	if _, err := svc.Feed(context.Background(), caActor(t), 1, 50001087, 1, op); err != nil {
		t.Fatal(err)
	}
	if len(recorder.facts) != 1 {
		t.Fatalf("feed facts %#v", recorder.facts)
	}
	fact := recorder.facts[0]
	if fact.Kind != "PET_FED" || fact.Delta != 1 || fact.SourceDomain != "character-pet" || fact.SourceBusinessKey != op.ID.String() || fact.PlayerID != caActor(t).PlayerID {
		t.Fatalf("feed fact shape %#v", fact)
	}
	if recorder.txs[0] == nil {
		t.Fatal("feed fact was recorded outside a transaction")
	}
	if _, err := svc.Feed(context.Background(), caActor(t), 1, 50001087, 1, op); err != nil {
		t.Fatal(err)
	}
	if len(recorder.facts) != 1 {
		t.Fatalf("receipt replay emitted facts %#v", recorder.facts)
	}
}

func TestFeedDoesNotEmitWhenTheOwnerWriteFails(t *testing.T) {
	svc, st, _, _, _ := progressionFixture(t)
	recorder := attachPetMissionFacts(&svc, nil)
	svc.Store = petSaveFailingStore{caStore: st}
	if _, err := svc.Feed(context.Background(), caActor(t), 1, 50001087, 1, caOp(t, "8b8b8b8b-8b8b-4b8b-8b8b-8b8b8b8b8b8b", 3010)); err == nil {
		t.Fatal("failing owner write reported success")
	}
	if len(recorder.facts) != 0 {
		t.Fatalf("fact escaped a failed transaction %#v", recorder.facts)
	}
}

func TestUseExpItemsDoesNotEmitPetFed(t *testing.T) {
	svc, _, _, _, _ := progressionFixture(t)
	recorder := attachPetMissionFacts(&svc, nil)
	if _, err := svc.UseExpItems(context.Background(), caActor(t), 1, []appi5.PetExpItemDebit{{ItemID: 50001087, Count: 1}}, caOp(t, "7c7c7c7c-7c7c-4c7c-8c7c-7c7c7c7c7c7c", 3020)); err != nil {
		t.Fatal(err)
	}
	if len(recorder.facts) != 0 {
		t.Fatalf("MID134 emitted a feed fact %#v", recorder.facts)
	}
}

type petExpOrdering struct {
	*caPetExp
	events *[]string
}

func (p petExpOrdering) PreparePetExpDebitTx(ctx context.Context, t tx.Tx, pid identity.PlayerID, items []appi5.PetExpItemDebit, op operation.Context) (appi5.PetExpDebitPlan, error) {
	noteEvent(p.events, "prepare-exp")
	return p.caPetExp.PreparePetExpDebitTx(ctx, t, pid, items, op)
}

// I9_4A D172 / PASS417: the mission and objective locks are prepared after the
// Pet owner lock and before any I5 value lock; the fact is recorded after the
// owner state is written, inside the same transaction.
func TestFeedPreparesMissionLocksBeforeI5Grants(t *testing.T) {
	svc, st, _, _, pexp := progressionFixture(t)
	events := []string{}
	st.onLockPet = func() { events = append(events, "lock-pet") }
	attachPetMissionFacts(&svc, &events)
	svc.PetExp = petExpOrdering{caPetExp: pexp, events: &events}
	if _, err := svc.Feed(context.Background(), caActor(t), 1, 50001087, 1, caOp(t, "6d6d6d6d-6d6d-4d6d-8d6d-6d6d6d6d6d6d", 3030)); err != nil {
		t.Fatal(err)
	}
	if len(events) < 4 || events[0] != "lock-pet" || events[len(events)-1] != "record-fact" {
		t.Fatalf("order %v", events)
	}
	position := func(name string) int {
		for i, event := range events {
			if event == name {
				return i
			}
		}
		return len(events)
	}
	if position("lock-mission-root") > position("lock-objectives") || position("lock-objectives") > position("prepare-exp") {
		t.Fatalf("mission locks not prepared before the I5 plan: %v", events)
	}
}
