//go:build postgres

package playerdisplay_test

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	pg "gxb.local/backend/v2/internal/adapters/postgres"
	"gxb.local/backend/v2/internal/adapters/postgres/contentstore"
	"gxb.local/backend/v2/internal/adapters/postgres/eventstore"
	"gxb.local/backend/v2/internal/adapters/postgres/i4store"
	"gxb.local/backend/v2/internal/adapters/postgres/operatorstore"
	"gxb.local/backend/v2/internal/adapters/stockruntime"
	"gxb.local/backend/v2/internal/application/activitydirectory"
	appevents "gxb.local/backend/v2/internal/application/events"
	"gxb.local/backend/v2/internal/application/operator"
	eventscontent "gxb.local/backend/v2/internal/content/events"
	domainevents "gxb.local/backend/v2/internal/domain/events"
	"gxb.local/backend/v2/internal/foundation/clock"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/tx"
)

var waveE8BActivityIDs = []int64{1005, 1006, 1012, 1013, 1021, 1025, 1027, 1033, 1077, 1088}

func waveE8BNumber(t *testing.T, value any) int64 {
	t.Helper()
	switch number := value.(type) {
	case int:
		return int64(number)
	case int64:
		return number
	case float64:
		return int64(number)
	case json.Number:
		parsed, err := number.Int64()
		if err != nil {
			t.Fatalf("reply number %q: %v", number, err)
		}
		return parsed
	default:
		t.Fatalf("reply number = %#v", value)
		return 0
	}
}

// TestEventWaveE8BNative deploys and schedules the ten shipped DISPLAY
// definitions through the operator commands production uses, then reads both
// MID 229 and MID 234 with the shipped display-unsafe catalogue injected.
func TestEventWaveE8BNative(t *testing.T) {
	p := pool(t)
	installed(t, p)
	a := bornActor(t, p)
	for _, activityID := range waveE8BActivityIDs {
		extensionReset(t, p, activityID)
	}

	catalogue, err := eventscontent.DisplayUnsafeActivityMap()
	if err != nil {
		t.Fatal(err)
	}
	displayUnsafe := appevents.DisplayUnsafeActivities(catalogue)
	for _, activityID := range waveE8BActivityIDs {
		if _, unsafe := catalogue[activityID]; unsafe {
			t.Fatalf("activity %d is display-unsafe; a Wave E8B DISPLAY definition must deploy", activityID)
		}
	}

	modules, err := appevents.NewModules()
	if err != nil {
		t.Fatal(err)
	}
	files, err := eventscontent.Definitions()
	if err != nil {
		t.Fatal(err)
	}
	bodies := make(map[int64]json.RawMessage, len(waveE8BActivityIDs))
	days := make(map[int64]int64, len(waveE8BActivityIDs))
	for _, file := range files {
		definition, err := domainevents.ParseDefinition(file.Body)
		if err != nil {
			t.Fatalf("%s: %v", file.Name, err)
		}
		bodies[definition.ActivityID] = json.RawMessage(file.Body)
		days[definition.ActivityID] = definition.DefaultDays
	}

	hooks, err := appevents.NewHookRegistry()
	if err != nil {
		t.Fatal(err)
	}
	commands := appevents.Commands{
		Store: eventstore.Store{}, Coverage: eventsCoverage{}, Gifts: eventstore.ContentGifts{},
		Catalogue: eventstore.ContentCatalogue{}, Hooks: hooks, DisplayUnsafe: displayUnsafe,
		Content: contentstore.Store{Queryer: p}, Modules: modules,
	}
	bus := operator.Bus{Runner: tx.Runner{DB: p}, Clock: clock.System{}, Store: operatorstore.Store{}, Handlers: commands.Handlers()}
	start := time.Now().UTC().Add(-time.Hour).Format(time.RFC3339)
	for _, activityID := range waveE8BActivityIDs {
		body, found := bodies[activityID]
		if !found {
			t.Fatalf("no shipped definition %d.json", activityID)
		}
		key, err := ids.NewUUID()
		if err != nil {
			t.Fatal(err)
		}
		deploy, err := operator.NewCommand("events.definition.deploy",
			operator.Envelope{Principal: "root", Role: operator.RoleRoot, Scope: "global", Reason: "wave e8b native", SemanticKey: key.String()}, body)
		if err != nil {
			t.Fatal(err)
		}
		outcome, err := bus.Execute(ctx, deploy)
		if err != nil || outcome.State != operator.StateApplied {
			t.Fatalf("deploy %d: %v %s %s", activityID, err, outcome.State, outcome.Result)
		}

		duration := "permanent"
		if days[activityID] > 0 {
			duration = fmt.Sprintf("%dh", days[activityID]*24)
		}
		payload, err := json.Marshal(map[string]any{
			"activity_id": activityID, "logical_server_ids": []int64{1}, "duration": duration, "start": start,
		})
		if err != nil {
			t.Fatal(err)
		}
		key, err = ids.NewUUID()
		if err != nil {
			t.Fatal(err)
		}
		schedule, err := operator.NewCommand("events.schedule",
			operator.Envelope{Principal: "root", Role: operator.RoleRoot, Scope: "global", Reason: "wave e8b native", SemanticKey: key.String()}, payload)
		if err != nil {
			t.Fatal(err)
		}
		outcome, err = bus.Execute(ctx, schedule)
		if err != nil || outcome.State != operator.StateApplied {
			t.Fatalf("schedule %d: %v %s %s", activityID, err, outcome.State, outcome.Result)
		}
	}

	registrations := appevents.ActivityRegistrations(eventstore.Store{}, p, displayUnsafe, modules, waveE8BActivityIDs)
	registry, err := activitydirectory.NewRegistry(registrations, nil)
	if err != nil {
		t.Fatal(err)
	}
	runtime := activitydirectory.Runtime{Directory: activitydirectory.Directory{Registry: registry}, Time: pg.AuthoritativeTime{Queryer: p}}
	activity := stockruntime.ActivityDispatcher{Authority: playtestAuthority{a}, Service: runtime, Reads: tx.Runner{DB: p}, Levels: i4store.PlayerDirectoryReader{}}

	requireOpen := func(row map[string]any, activityID int64, source string) {
		t.Helper()
		if got := waveE8BNumber(t, row["table_id"]); got != activityID {
			t.Fatalf("%s table_id = %d, want %d: %#v", source, got, activityID, row)
		}
		if got := waveE8BNumber(t, row["is_open"]); got != 1 {
			t.Fatalf("%s(%d) is_open = %d: %#v", source, activityID, got, row)
		}
		startAt := waveE8BNumber(t, row["start_time"])
		endAt := waveE8BNumber(t, row["end_time"])
		if startAt <= 0 || endAt <= startAt {
			t.Fatalf("%s(%d) window = %d..%d: %#v", source, activityID, startAt, endAt, row)
		}
		if got := waveE8BNumber(t, row["days"]); got != days[activityID] {
			t.Fatalf("%s(%d) days = %d, want %d: %#v", source, activityID, got, days[activityID], row)
		}
	}

	list := waveE1BReply(t, activity.Dispatch(ctx, playtestRequest(a, 229, map[string]any{})))
	rows, ok := list["list"].([]any)
	if !ok {
		t.Fatalf("MID 229 list = %#v", list)
	}
	listed := make(map[int64]map[string]any, len(rows))
	for _, element := range rows {
		row, ok := element.(map[string]any)
		if !ok {
			t.Fatalf("MID 229 row = %#v", element)
		}
		listed[waveE8BNumber(t, row["table_id"])] = row
	}

	for _, activityID := range waveE8BActivityIDs {
		row, found := listed[activityID]
		if !found {
			t.Fatalf("MID 229 does not list activity %d", activityID)
		}
		requireOpen(row, activityID, "MID 229")
		detail := waveE1BReply(t, activity.Dispatch(ctx, playtestRequestOp(a, 234, map[string]any{"activity_id": activityID}, op())))
		requireOpen(detail, activityID, "MID 234")
	}
}
