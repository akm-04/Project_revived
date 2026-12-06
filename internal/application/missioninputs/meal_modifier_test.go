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

func TestReaderMealAllDayModifierOffersTheCondition118SetOnly(t *testing.T) {
	rows := definitions(t)
	meals, servers := &mealCalls{active: true}, &serverRows{server: 3}
	reader := Reader{Progression: progressionRows{player.Progression{Level: 1}}, Meals: meals, Servers: servers}
	scope := i5.MissionScope{PlayerID: 100001, DecisionAt: mealTime(8, 0)}
	memo := &i5.MissionReadMemo{}
	got, err := reader.ObserveMissionTx(context.Background(), nil, scope, nil, rows[10020], 0, memo)
	if err != nil || !got.GatePassed || got.Value != 1 {
		t.Fatalf("an active daily meal hook opens 10020 at 07:00: %+v %v", got, err)
	}
	for _, id := range []int64{10011, 10012, 10013} {
		if other, err := reader.ObserveMissionTx(context.Background(), nil, scope, nil, rows[id], 0, memo); err != nil || other.GatePassed {
			t.Fatalf("condition 111 definition %d must not be offered while the all-day set runs: %+v %v", id, other, err)
		}
	}
	for _, id := range []int64{10021, 10022, 10023} {
		if other, err := reader.ObserveMissionTx(context.Background(), nil, scope, nil, rows[id], 0, memo); err != nil || !other.GatePassed || other.Value != 0 {
			t.Fatalf("definition %d is offered but not claimable at 08:00: %+v %v", id, other, err)
		}
	}
	if meals.server != 3 || !meals.at.Equal(scope.DecisionAt) || servers.calls != 1 {
		t.Fatalf("hook read = server %d at %s, server reads %d", meals.server, meals.at, servers.calls)
	}
}

func TestReaderMealSetsFollowTheHookState(t *testing.T) {
	rows := definitions(t)
	normal := Reader{Progression: progressionRows{player.Progression{Level: 1}}, Meals: &mealCalls{active: false}, Servers: &serverRows{server: 1}}
	scope := i5.MissionScope{PlayerID: 100001, DecisionAt: mealTime(12, 30)}
	if got, err := normal.ObserveMissionTx(context.Background(), nil, scope, nil, rows[10011], 0, nil); err != nil || !got.GatePassed || got.Value != 1 {
		t.Fatalf("condition 111 must open inside 12:00-14:00 while Event 1030 is inactive: %+v %v", got, err)
	}
	for _, id := range []int64{10020, 10021, 10022, 10023} {
		if other, err := normal.ObserveMissionTx(context.Background(), nil, scope, nil, rows[id], 0, nil); err != nil || other.GatePassed {
			t.Fatalf("definition %d must not be offered while Event 1030 is inactive: %+v %v", id, other, err)
		}
	}

	allDay := Reader{Progression: progressionRows{player.Progression{Level: 1}}, Meals: &mealCalls{active: true}, Servers: &serverRows{server: 1}}
	lunch := i5.MissionScope{PlayerID: 100001, DecisionAt: mealTime(15, 0)}
	if got, err := allDay.ObserveMissionTx(context.Background(), nil, lunch, nil, rows[10021], 0, nil); err != nil || !got.GatePassed || got.Value != 1 {
		t.Fatalf("10021 stays claimable at 15:00 while Event 1030 is active: %+v %v", got, err)
	}
	closed := i5.MissionScope{PlayerID: 100001, DecisionAt: mealTime(6, 0)}
	if got, err := allDay.ObserveMissionTx(context.Background(), nil, closed, nil, rows[10020], 0, nil); err != nil || !got.GatePassed || got.Value != 0 {
		t.Fatalf("10020 stays closed at 06:00: %+v %v", got, err)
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
