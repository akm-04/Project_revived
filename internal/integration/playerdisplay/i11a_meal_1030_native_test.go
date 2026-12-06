//go:build postgres

package playerdisplay_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	pg "gxb.local/backend/v2/internal/adapters/postgres"
	"gxb.local/backend/v2/internal/adapters/postgres/campaignstore"
	"gxb.local/backend/v2/internal/adapters/postgres/characterstore"
	"gxb.local/backend/v2/internal/adapters/postgres/contentstore"
	"gxb.local/backend/v2/internal/adapters/postgres/eventstore"
	"gxb.local/backend/v2/internal/adapters/postgres/i4store"
	"gxb.local/backend/v2/internal/adapters/postgres/i5store"
	"gxb.local/backend/v2/internal/adapters/postgres/operatorstore"
	appevents "gxb.local/backend/v2/internal/application/events"
	i5 "gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/application/missioninputs"
	"gxb.local/backend/v2/internal/application/operator"
	domainevents "gxb.local/backend/v2/internal/domain/events"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/domain/objective"
	"gxb.local/backend/v2/internal/foundation/clock"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/tx"
)

type mealTestClock struct{ At time.Time }

func (c *mealTestClock) Now(context.Context) (time.Time, error) { return c.At, nil }

// mealTestModifiers reads the same production hook occurrence rows the API's
// missionMealHooks adapter reads.
type mealTestModifiers struct{ Query appevents.HookQuery }

func (m mealTestModifiers) MealAllDayTx(ctx context.Context, q tx.Queryer, server identity.LogicalServerID, at time.Time) (bool, error) {
	active, err := m.Query.ActiveHookTx(ctx, q, int64(server), domainevents.HookMissionMealAllDay, at)
	if err != nil {
		return false, err
	}
	for _, hook := range active {
		if hook.Scope == "daily_meal" {
			return true, nil
		}
	}
	return false, nil
}

func mealMissionService(p *pg.Pool, at *mealTestClock, meals missioninputs.MealModifiers) i5.Service {
	values, content := i5store.Store{Queryer: p}, contentstore.Store{Queryer: p}
	privileges := privilegeProvider(p)
	owner := compositeI5(p)
	owner.MissionFresh = p
	owner.MissionTime = at
	owner.Missions = &i5.MissionMaterializer{Store: values, Catalog: content, Activity: content,
		Observations: missioninputs.Reader{Spending: values, Heroes: characterstore.Store{Queryer: p}, Progression: values, Campaigns: campaignstore.Store{},
			Privileges: privileges, Books: bookService(p, p), Meals: meals, Servers: i4store.PlayerDirectoryReader{}}}
	return owner
}

func seedMealEnergy(t *testing.T, p *pg.Pool, actor identity.ActorContext, amount int64, anchor time.Time, revision string) {
	t.Helper()
	exec(t, p, `INSERT INTO player_temporal_resources(player_id,resource_key,stored_amount,regen_anchor_at,policy_version,content_revision,state_version,updated_at)
VALUES($1,'energy',$2,$3,$4,$4,1,$3)
ON CONFLICT(player_id,resource_key) DO UPDATE SET stored_amount=excluded.stored_amount,regen_anchor_at=excluded.regen_anchor_at,policy_version=excluded.policy_version,content_revision=excluded.content_revision,state_version=player_temporal_resources.state_version+1,updated_at=excluded.updated_at`, int64(actor.PlayerID), amount, anchor, revision)
}

func mealEnergy(t *testing.T, p *pg.Pool, actor identity.ActorContext) int64 {
	t.Helper()
	var amount int64
	if err := p.QueryRow(ctx, `SELECT stored_amount FROM player_temporal_resources WHERE player_id=$1 AND resource_key='energy'`, int64(actor.PlayerID)).Scan(&amount); err != nil {
		t.Fatal(err)
	}
	return amount
}

func mealMissionRows(t *testing.T, service i5.Service, actor identity.ActorContext) map[int64]map[string]any {
	t.Helper()
	body, err := service.ReadMissions(ctx, actor, objective.Daily, op())
	if err != nil {
		t.Fatal(err)
	}
	rows, ok := body["mission_list"].([]any)
	if !ok {
		t.Fatalf("daily mission_list shape %T %+v", body["mission_list"], body["mission_list"])
	}
	out := map[int64]map[string]any{}
	for _, raw := range rows {
		row, ok := raw.(map[string]any)
		if !ok {
			t.Fatalf("mission row shape %T", raw)
		}
		id, ok := row["table_id"].(int64)
		if !ok {
			t.Fatalf("mission table_id shape %T", row["table_id"])
		}
		out[id] = row
	}
	return out
}

func scheduleMeal1030(t *testing.T, p *pg.Pool, hooks appevents.HookRegistry, server identity.LogicalServerID) {
	t.Helper()
	commands := appevents.Commands{Store: eventstore.Store{}, Coverage: eventsCoverage{}, Gifts: eventstore.ContentGifts{},
		Catalogue: eventstore.ContentCatalogue{}, Hooks: hooks, DisplayUnsafe: appevents.DisplayUnsafeActivities{}, Content: contentstore.Store{Queryer: p}}
	bus := operator.Bus{Runner: tx.Runner{DB: p}, Clock: clock.System{}, Store: operatorstore.Store{}, Handlers: commands.Handlers()}
	raw, err := os.ReadFile("../../../internal/content/events/definitions/1030.json")
	if err != nil {
		t.Fatalf("read 1030.json: %v", err)
	}
	key, err := ids.NewUUID()
	if err != nil {
		t.Fatal(err)
	}
	command, err := operator.NewCommand("events.definition.deploy", operator.Envelope{Principal: "root", Role: operator.RoleRoot, Scope: "global", Reason: "T0076 meal native", SemanticKey: key.String()}, json.RawMessage(raw))
	if err != nil {
		t.Fatal(err)
	}
	outcome, err := bus.Execute(ctx, command)
	if err != nil || outcome.State != operator.StateApplied && !strings.Contains(string(outcome.Result), appevents.CodeRevisionExists) {
		t.Fatalf("deploy 1030: %v %s %s", err, outcome.State, outcome.Result)
	}
	payload, _ := json.Marshal(map[string]any{"activity_id": int64(1030), "logical_server_ids": []int64{int64(server)}, "duration": "3d", "start": time.Now().UTC().Add(-time.Hour).Format(time.RFC3339)})
	key, err = ids.NewUUID()
	if err != nil {
		t.Fatal(err)
	}
	command, err = operator.NewCommand("events.schedule", operator.Envelope{Principal: "root", Role: operator.RoleRoot, Scope: "global", Reason: "T0076 meal native", SemanticKey: key.String()}, payload)
	if err != nil {
		t.Fatal(err)
	}
	outcome, err = bus.Execute(ctx, command)
	if err != nil || outcome.State != operator.StateApplied && !strings.Contains(string(outcome.Result), appevents.CodeOverlap) {
		t.Fatalf("schedule 1030: %v %s %s", err, outcome.State, outcome.Result)
	}
}

func mealHour(day time.Time, hour, minute int) time.Time {
	return day.Add(time.Duration(hour)*time.Hour + time.Duration(minute)*time.Minute)
}

func TestI11aMeal1030WindowNative(t *testing.T) {
	p := pool(t)
	revision := installed(t, p)
	now := time.Now().UTC()
	day := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC).AddDate(0, 0, 2)
	hooks, err := appevents.NewHookRegistry(domainevents.HookMissionMealAllDay)
	if err != nil {
		t.Fatal(err)
	}
	modifiers := mealTestModifiers{Query: appevents.HookQuery{Registry: hooks, Reader: eventstore.Store{}}}

	t.Run("Event 1030 inactive", func(t *testing.T) {
		lunch := mealHour(day, 4, 30) // 12:30 GMT+8
		late := mealHour(day, 6, 30)  // 14:30 GMT+8
		actor := bornActorOn(t, p, 2)
		ticker := &mealTestClock{At: lunch}
		service := mealMissionService(p, ticker, modifiers)
		seedMealEnergy(t, p, actor, 0, lunch, revision)

		rows := mealMissionRows(t, service, actor)
		row, ok := rows[10011]
		if !ok || row["is_complete"] != int64(1) || row["is_reward"] != int64(0) {
			t.Fatalf("12:30 lunch row %+v (present %v), all %v", row, ok, rows)
		}
		for _, id := range []int64{10020, 10021, 10022, 10023} {
			if _, shown := rows[id]; shown {
				t.Fatalf("12:30 lists Condition 118 meal %d while Event 1030 is inactive: %v", id, rows)
			}
		}

		ticker.At = late
		rows = mealMissionRows(t, service, actor)
		if _, shown := rows[10011]; shown {
			t.Fatalf("14:30 still lists lunch 10011: %v", rows)
		}
		if _, err := service.ClaimMission(ctx, actor, 10011, "", op()); !errors.Is(err, i5.ErrMissionRefused) {
			t.Fatalf("14:30 late lunch claim error = %v, want refusal", err)
		}
		if amount := mealEnergy(t, p, actor); amount != 0 {
			t.Fatalf("late lunch claim granted energy: %d", amount)
		}
		var claimState string
		if err := p.QueryRow(ctx, `SELECT claim_state FROM player_mission_instances WHERE player_id=$1 AND objective_id=10011`, int64(actor.PlayerID)).Scan(&claimState); err != nil || claimState != "UNCLAIMED" {
			t.Fatalf("late lunch claim state %q, %v", claimState, err)
		}

		claimable := bornActorOn(t, p, 2)
		claimClock := &mealTestClock{At: lunch}
		claimService := mealMissionService(p, claimClock, modifiers)
		seedMealEnergy(t, p, claimable, 0, lunch, revision)
		if _, err := claimService.ClaimMission(ctx, claimable, 10011, "", op()); err != nil {
			t.Fatalf("12:30 lunch claim: %v", err)
		}
		if amount := mealEnergy(t, p, claimable); amount != 120 {
			t.Fatalf("12:30 lunch grant = %d, want 120", amount)
		}
		// Same-generation replay after the window closes returns the stored receipt without re-granting.
		claimClock.At = late
		if _, err := claimService.ClaimMission(ctx, claimable, 10011, "", op()); err != nil {
			t.Fatalf("14:30 replay of already-claimed lunch: %v", err)
		}
		if amount := mealEnergy(t, p, claimable); amount != 120 {
			t.Fatalf("14:30 replay changed energy = %d, want 120", amount)
		}
	})

	t.Run("Event 1030 active", func(t *testing.T) {
		scheduleMeal1030(t, p, hooks, 4)
		breakfast := mealHour(day, 0, 0) // 08:00 GMT+8
		afternoon := mealHour(day, 7, 0) // 15:00 GMT+8
		actor := bornActorOn(t, p, 4)
		ticker := &mealTestClock{At: breakfast}
		service := mealMissionService(p, ticker, modifiers)
		seedMealEnergy(t, p, actor, 0, breakfast, revision)

		rows := mealMissionRows(t, service, actor)
		row, ok := rows[10020]
		if !ok || row["is_complete"] != int64(1) || row["is_reward"] != int64(0) {
			t.Fatalf("08:00 breakfast row %+v (present %v), all %v", row, ok, rows)
		}
		for _, id := range []int64{10011, 10012, 10013} {
			if _, shown := rows[id]; shown {
				t.Fatalf("08:00 lists Condition 111 meal %d while Event 1030 is active: %v", id, rows)
			}
		}
		if _, err := service.ClaimMission(ctx, actor, 10020, "", op()); err != nil {
			t.Fatalf("08:00 breakfast claim: %v", err)
		}
		if amount := mealEnergy(t, p, actor); amount != 60 {
			t.Fatalf("08:00 breakfast grant = %d, want 60", amount)
		}

		ticker.At = afternoon
		seedMealEnergy(t, p, actor, 60, afternoon, revision)
		rows = mealMissionRows(t, service, actor)
		row, ok = rows[10021]
		if !ok || row["is_complete"] != int64(1) || row["is_reward"] != int64(0) {
			t.Fatalf("15:00 lunch row %+v (present %v), all %v", row, ok, rows)
		}
		if _, err := service.ClaimMission(ctx, actor, 10021, "", op()); err != nil {
			t.Fatalf("15:00 all-day lunch claim: %v", err)
		}
		if amount := mealEnergy(t, p, actor); amount != 180 {
			t.Fatalf("15:00 all-day lunch grant total = %d, want 180", amount)
		}
	})
}
