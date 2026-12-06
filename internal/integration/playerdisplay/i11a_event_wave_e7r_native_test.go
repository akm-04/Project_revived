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

var waveE7RActivityIDs = []int64{1199, 1226}

// waveE7RDays is data/tables/activity.lua:1199 14 days, 1226 7 days.
var waveE7RDays = map[int64]int64{1199: 14, 1226: 7}

func TestEventWaveE7RNative(t *testing.T) {
	p := pool(t)
	installed(t, p)
	a := bornActor(t, p)
	for _, activityID := range waveE7RActivityIDs {
		extensionReset(t, p, activityID)
	}

	catalogue, err := eventscontent.DisplayUnsafeActivityMap()
	if err != nil {
		t.Fatal(err)
	}
	displayUnsafe := appevents.DisplayUnsafeActivities(catalogue)
	for _, activityID := range waveE7RActivityIDs {
		if _, unsafe := catalogue[activityID]; unsafe {
			t.Fatalf("activity %d is display-unsafe", activityID)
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
	bodies := make(map[int64]json.RawMessage, len(waveE7RActivityIDs))
	days := make(map[int64]int64, len(waveE7RActivityIDs))
	for _, file := range files {
		definition, err := domainevents.ParseDefinition(file.Body)
		if err != nil {
			t.Fatalf("%s: %v", file.Name, err)
		}
		wanted := false
		for _, activityID := range waveE7RActivityIDs {
			if definition.ActivityID == activityID {
				wanted = true
			}
		}
		if !wanted {
			continue
		}
		if definition.Archetype != domainevents.ArchetypeDisplay {
			t.Fatalf("%s archetype = %q, want DISPLAY", file.Name, definition.Archetype)
		}
		bodies[definition.ActivityID] = json.RawMessage(file.Body)
		days[definition.ActivityID] = definition.DefaultDays
	}
	for _, activityID := range waveE7RActivityIDs {
		if _, found := bodies[activityID]; !found {
			t.Fatalf("no shipped definition %d.json", activityID)
		}
		if days[activityID] != waveE7RDays[activityID] {
			t.Fatalf("definition %d days = %d, want %d", activityID, days[activityID], waveE7RDays[activityID])
		}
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
	for _, activityID := range waveE7RActivityIDs {
		key, err := ids.NewUUID()
		if err != nil {
			t.Fatal(err)
		}
		deploy, err := operator.NewCommand("events.definition.deploy",
			operator.Envelope{Principal: "root", Role: operator.RoleRoot, Scope: "global", Reason: "wave e7r native", SemanticKey: key.String()}, bodies[activityID])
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
			operator.Envelope{Principal: "root", Role: operator.RoleRoot, Scope: "global", Reason: "wave e7r native", SemanticKey: key.String()}, payload)
		if err != nil {
			t.Fatal(err)
		}
		outcome, err = bus.Execute(ctx, schedule)
		if err != nil || outcome.State != operator.StateApplied {
			t.Fatalf("schedule %d: %v %s %s", activityID, err, outcome.State, outcome.Result)
		}
	}

	registrations := appevents.ActivityRegistrations(eventstore.Store{}, p, displayUnsafe, modules, waveE7RActivityIDs)
	registry, err := activitydirectory.NewRegistry(registrations, nil)
	if err != nil {
		t.Fatal(err)
	}
	runtime := activitydirectory.Runtime{Directory: activitydirectory.Directory{Registry: registry}, Time: pg.AuthoritativeTime{Queryer: p}}
	activity := stockruntime.ActivityDispatcher{Authority: playtestAuthority{a}, Service: runtime, Reads: tx.Runner{DB: p}, Levels: i4store.PlayerDirectoryReader{}}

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

	for _, activityID := range waveE7RActivityIDs {
		row, found := listed[activityID]
		if !found {
			t.Fatalf("MID 229 does not list activity %d", activityID)
		}
		if got := waveE8BNumber(t, row["is_open"]); got != 1 {
			t.Fatalf("MID 229(%d) is_open = %d: %#v", activityID, got, row)
		}
		startAt := waveE8BNumber(t, row["start_time"])
		endAt := waveE8BNumber(t, row["end_time"])
		if startAt <= 0 || endAt <= startAt {
			t.Fatalf("MID 229(%d) window = %d..%d: %#v", activityID, startAt, endAt, row)
		}
		if got := waveE8BNumber(t, row["days"]); got != days[activityID] {
			t.Fatalf("MID 229(%d) days = %d, want %d: %#v", activityID, got, days[activityID], row)
		}
	}

	// Nothing produces a Polar Night damage or fish-gambling score yet, so both
	// entry MIDs (2880/3009) and rank MIDs (2892/3011) must stay unserved until
	// the I10 minigame wave lands a source.
	for _, mid := range []uint16{2880, 2892, 3009, 3011} {
		served := false
		for _, inactive := range stockruntime.InactiveModeMIDs {
			if inactive == mid {
				served = true
			}
		}
		if !served {
			t.Fatalf("MID %d is no longer inactive; E7R has no score producer", mid)
		}
	}
}
