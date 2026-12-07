package growthfund

import (
	"context"
	"errors"
	"testing"
	"time"

	appevents "gxb.local/backend/v2/internal/application/events"
	"gxb.local/backend/v2/internal/application/generation"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/growthfund"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

type phaseTx struct{ tx.Tx }

type phaseStore struct {
	state d.State
	saved bool
}

func (s *phaseStore) ReadGrowthFundStateTx(context.Context, tx.Queryer, int64, identity.PlayerID) (d.State, bool, error) {
	return s.state, true, nil
}

func (s *phaseStore) LockGrowthFundStateTx(context.Context, tx.Tx, int64, identity.PlayerID, d.State, time.Time) (d.State, error) {
	return s.state, nil
}

func (s *phaseStore) SaveGrowthFundStateTx(_ context.Context, _ tx.Tx, _ int64, _ identity.PlayerID, state d.State, _ time.Time) error {
	s.state = state
	s.saved = true
	return nil
}

func (s *phaseStore) PurgeGrowthFundSettledTx(context.Context, tx.Tx, time.Time, int) (int64, error) {
	return 0, nil
}

type phaseLevels struct{}

func (phaseLevels) PlayerLevelTx(context.Context, tx.Queryer, identity.PlayerID) (int64, bool, error) {
	return d.LevelRequirement, true, nil
}

type phasePrivileges struct{}

func (phasePrivileges) SnapshotTx(context.Context, tx.Queryer, identity.PlayerID, time.Time) (appi5.PrivilegeSnapshot, error) {
	return appi5.PrivilegeSnapshot{VIPLevel: d.VIPRequirement}, nil
}

type phaseDebiter struct{}

func (phaseDebiter) DebitMaterialCostTx(context.Context, tx.Tx, identity.PlayerID, appi5.MaterialCost, operation.Context) (appi5.MaterialDebitResult, error) {
	return appi5.MaterialDebitResult{}, nil
}

func growthFundScope(t *testing.T, occurrence events.Occurrence, at time.Time) appevents.MutationScope {
	t.Helper()
	id, err := ids.NewUUID()
	if err != nil {
		t.Fatal(err)
	}
	timed, err := generation.NewTimedOperation(operation.Context{ID: id, StartedAt: at}, at)
	if err != nil {
		t.Fatal(err)
	}
	return appevents.MutationScope{
		Tx: phaseTx{}, Actor: identity.ActorContext{PlayerID: 7, LogicalServerID: 1}, TimedOperation: timed,
		Occurrence: occurrence, Definition: appevents.DefinitionRecord{Body: events.Definition{Archetype: events.ArchetypeMinigame}},
	}
}

func TestBuyRejectsEndedOccurrence(t *testing.T) {
	starts := time.Date(2026, 12, 6, 5, 0, 0, 0, time.UTC)
	ends := starts.Add(time.Hour)
	store := &phaseStore{}
	child := &Child{Store: store, Levels: phaseLevels{}, Privileges: phasePrivileges{}, Debiter: phaseDebiter{}}
	ended := events.Occurrence{ID: 11, ActivityID: d.ActivityID, StartsAt: starts, EndsAt: &ends}
	if _, err := child.buy(context.Background(), growthFundScope(t, ended, starts.Add(2*time.Hour))); !errors.Is(err, appevents.ErrClaimRejected) {
		t.Fatalf("ended purchase err = %v", err)
	}
	if store.saved {
		t.Fatal("ended purchase wrote state")
	}
	running := events.Occurrence{ID: 11, ActivityID: d.ActivityID, StartsAt: starts}
	if _, err := child.buy(context.Background(), growthFundScope(t, running, starts.Add(time.Hour))); err != nil {
		t.Fatalf("running purchase err = %v", err)
	}
	if !store.state.IsBuy {
		t.Fatal("running purchase did not set is_buy")
	}
}
