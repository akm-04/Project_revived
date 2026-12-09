package solarwheel

import (
	"context"
	"errors"
	"testing"
	"time"

	appevents "gxb.local/backend/v2/internal/application/events"
	"gxb.local/backend/v2/internal/application/generation"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/domain/economy"
	"gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/solarwheel"
	"gxb.local/backend/v2/internal/domain/grant"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/eventsolarwheel"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

type phaseTx struct{ tx.Tx }

type phaseStore struct {
	saved bool
}

func (s *phaseStore) ReadSolarWheelStateTx(context.Context, tx.Queryer, int64, identity.PlayerID) (d.State, bool, error) {
	return d.NewState(), false, nil
}

func (s *phaseStore) LockSolarWheelStateTx(context.Context, tx.Tx, int64, identity.PlayerID, d.State, time.Time) (d.State, error) {
	return d.NewState(), nil
}

func (s *phaseStore) SaveSolarWheelStateTx(context.Context, tx.Tx, int64, identity.PlayerID, d.State, time.Time) error {
	s.saved = true
	return nil
}

func (s *phaseStore) PurgeSolarWheelSettledTx(context.Context, tx.Tx, time.Time, int) (int64, error) {
	return 0, nil
}

type phaseContent struct{}

func (phaseContent) EventSolarWheelCatalogTx(context.Context, tx.Queryer, string) (eventsolarwheel.Catalog, error) {
	return eventsolarwheel.Catalog{}, nil
}

type phasePrivileges struct{}

func (phasePrivileges) SnapshotTx(context.Context, tx.Queryer, identity.PlayerID, time.Time) (appi5.PrivilegeSnapshot, error) {
	return appi5.PrivilegeSnapshot{}, nil
}

type phaseStacks struct{}

func (phaseStacks) ReadStackTx(context.Context, tx.Queryer, identity.PlayerID, int64) (economy.StackState, bool, error) {
	return economy.StackState{}, false, nil
}

type phaseGrant struct{}

func (phaseGrant) SettleGrantTx(context.Context, tx.Tx, identity.ActorContext, grant.Plan, operation.Context, appi5.GrantTxOptions) (appi5.GrantResult, error) {
	return appi5.GrantResult{}, nil
}

type phaseExchange struct{}

func (phaseExchange) PrepareMaterialExchangeGrantTx(context.Context, tx.Tx, identity.ActorContext, appi5.MaterialExchangeRequest, operation.Context) (*appi5.PreparedMaterialExchange, error) {
	return nil, nil
}

func (phaseExchange) ApplyMaterialExchangeTx(context.Context, tx.Tx, *appi5.PreparedMaterialExchange) (appi5.MaterialExchangeResult, error) {
	return appi5.MaterialExchangeResult{}, nil
}

func solarScope(t *testing.T, occurrence events.Occurrence, at time.Time) appevents.MutationScope {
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
		Occurrence: occurrence, ContentRevision: "revision",
	}
}

func TestMutationsRejectEndedOccurrence(t *testing.T) {
	at := time.Date(2026, 1, 5, 22, 0, 0, 0, time.UTC)
	ends := at.Add(-time.Minute)
	store := &phaseStore{}
	child := &Child{
		Store: store, Content: phaseContent{}, Privileges: phasePrivileges{}, Stacks: phaseStacks{},
		Grant: appevents.ChoiceGrant{Grants: phaseGrant{}, Exchange: phaseExchange{}},
	}
	occurrence := events.Occurrence{ID: 11, ActivityID: eventsolarwheel.ActivityID, StartsAt: at.Add(-time.Hour), EndsAt: &ends}
	scope := solarScope(t, occurrence, at)
	if _, err := child.ClaimRewardTx(context.Background(), scope, appevents.RewardRequest{ActivityID: eventsolarwheel.ActivityID, AwardID: 1, HasAward: true}); !errors.Is(err, appevents.ErrClaimRejected) {
		t.Fatalf("ended claim err = %v", err)
	}
	if _, err := child.summon(context.Background(), scope, SummonRequest{SummonType: SummonType, SummonIndex: 1}); !errors.Is(err, appevents.ErrClaimRejected) {
		t.Fatalf("ended summon err = %v", err)
	}
	if store.saved {
		t.Fatal("ended mutation wrote state")
	}
}
