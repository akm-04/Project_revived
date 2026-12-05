package missioninputs

import (
	"context"
	"testing"
	"time"

	"gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/domain/player"
	"gxb.local/backend/v2/internal/foundation/tx"
)

type progressionRows struct{ player.Progression }

func (p progressionRows) ReadProgressionTx(context.Context, tx.Queryer, identity.PlayerID) (player.Progression, error) {
	return p.Progression, nil
}

type mealCalls struct {
	active bool
	calls  int
	server identity.LogicalServerID
	at     time.Time
}

func (m *mealCalls) MealAllDayTx(_ context.Context, _ tx.Queryer, server identity.LogicalServerID, at time.Time) (bool, error) {
	m.calls++
	m.server, m.at = server, at
	return m.active, nil
}

type serverRows struct {
	server identity.LogicalServerID
	calls  int
}

func (s *serverRows) ServerTx(context.Context, tx.Queryer, identity.PlayerID) (identity.LogicalServerID, bool, error) {
	s.calls++
	return s.server, true, nil
}

func mealTime(hour, minute int) time.Time {
	return time.Date(2026, 10, 26, hour, minute, 0, 0, time.FixedZone("GMT+8", 8*3600))
}

func TestReaderWithoutMealModifierKeepsTheSourceWindow(t *testing.T) {
	rows := definitions(t)
	reader := Reader{Progression: progressionRows{player.Progression{Level: 1}}}
	scope := i5.MissionScope{PlayerID: 100001, DecisionAt: mealTime(8, 0)}
	got, err := reader.ObserveMissionTx(context.Background(), nil, scope, nil, rows[10011], 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !got.GatePassed || got.Value != 0 {
		t.Fatalf("a nil meal provider must keep the 12:00-14:00 source window: %+v", got)
	}
}

func TestReaderMealAllDayModifierOpensTheSevenToFiveWindow(t *testing.T) {
	rows := definitions(t)
	meals, servers := &mealCalls{active: true}, &serverRows{server: 3}
	reader := Reader{Progression: progressionRows{player.Progression{Level: 1}}, Meals: meals, Servers: servers}
	scope := i5.MissionScope{PlayerID: 100001, DecisionAt: mealTime(8, 0)}
	got, err := reader.ObserveMissionTx(context.Background(), nil, scope, nil, rows[10011], 0, nil)
	if err != nil || !got.GatePassed || got.Value != 1 {
		t.Fatalf("an active daily meal hook opens 07:00-05:00: %+v %v", got, err)
	}
	if meals.server != 3 || !meals.at.Equal(scope.DecisionAt) || servers.calls != 1 {
		t.Fatalf("hook read = server %d at %s, server reads %d", meals.server, meals.at, servers.calls)
	}
}

func TestReaderMealAllDayModifierStillClosesAtFiveToSeven(t *testing.T) {
	rows := definitions(t)
	reader := Reader{Progression: progressionRows{player.Progression{Level: 1}}, Meals: &mealCalls{active: true}, Servers: &serverRows{server: 1}}
	scope := i5.MissionScope{PlayerID: 100001, DecisionAt: mealTime(6, 0)}
	for _, id := range []int64{10011, 10020} {
		got, err := reader.ObserveMissionTx(context.Background(), nil, scope, nil, rows[id], 0, nil)
		if err != nil || !got.GatePassed || got.Value != 0 {
			t.Fatalf("definition %d stays closed at 06:00: %+v %v", id, got, err)
		}
	}
}

func TestReaderMealModifierReadsOncePerMissionBatch(t *testing.T) {
	rows := definitions(t)
	meals := &mealCalls{active: true}
	reader := Reader{Progression: progressionRows{player.Progression{Level: 1}}, Meals: meals, Servers: &serverRows{server: 1}}
	scope := i5.MissionScope{PlayerID: 100001, DecisionAt: mealTime(8, 0)}
	memo := &i5.MissionReadMemo{}
	for _, id := range []int64{10011, 10020, 10021} {
		if _, err := reader.ObserveMissionTx(context.Background(), nil, scope, nil, rows[id], 0, memo); err != nil {
			t.Fatal(err)
		}
	}
	if meals.calls != 1 {
		t.Fatalf("meal hook read %d times, want one per transaction memo", meals.calls)
	}
}

func TestReaderMealModifierNeedsTheServerPort(t *testing.T) {
	rows := definitions(t)
	meals := &mealCalls{active: true}
	reader := Reader{Progression: progressionRows{player.Progression{Level: 1}}, Meals: meals}
	scope := i5.MissionScope{PlayerID: 100001, DecisionAt: mealTime(8, 0)}
	got, err := reader.ObserveMissionTx(context.Background(), nil, scope, nil, rows[10011], 0, nil)
	if err != nil || !got.GatePassed || got.Value != 0 || meals.calls != 0 {
		t.Fatalf("an unresolvable server keeps the source window: %+v %v calls=%d", got, err, meals.calls)
	}
}
