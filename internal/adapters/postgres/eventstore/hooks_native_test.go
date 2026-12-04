//go:build postgres

package eventstore_test

import (
	"context"
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"gxb.local/backend/v2/internal/adapters/postgres/eventstore"
	appevents "gxb.local/backend/v2/internal/application/events"
	"gxb.local/backend/v2/internal/application/operator"
	domainevents "gxb.local/backend/v2/internal/domain/events"
)

func hookDefinitionJSON(activityID, multiplier int64) json.RawMessage {
	return json.RawMessage(`{"activity_id":` + strconv.FormatInt(activityID, 10) +
		`,"revision":1,"archetype":"RULE_MODIFIER","client_requirements":{},"hooks":[{"hook":"campaign.drop_multiplier","scope":"normal","item_kinds":[1],"multiplier":` +
		strconv.FormatInt(multiplier, 10) + `}]}`)
}

func TestHookQueryActiveHookTxAgainstOpenIndex(t *testing.T) {
	pool := e1Pool(t)
	bus := e1Bus(t, pool)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second).Add(-time.Minute)

	definitions := []struct {
		activityID int64
		multiplier int64
	}{
		{1991, 2}, // RUNNING
		{1992, 3}, // CLAIM_WINDOW
		{1993, 4}, // cancelled
		{1994, 5}, // settled
		{1995, 6}, // permanent
	}
	for _, definition := range definitions {
		outcome := e1Execute(t, bus, e1Command(t, "events.definition.deploy", nil, "global", hookDefinitionJSON(definition.activityID, definition.multiplier)))
		if outcome.State != operator.StateApplied {
			t.Fatalf("deploy %d: %s %s", definition.activityID, outcome.State, outcome.Result)
		}
	}

	if _, err := pool.Raw().Exec(ctx, `DELETE FROM event_occurrences WHERE activity_id BETWEEN 1991 AND 1995`); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = pool.Raw().Exec(context.Background(), `DELETE FROM event_occurrences WHERE activity_id BETWEEN 1991 AND 1995`)
	})
	var commandKey string
	if err := pool.Raw().QueryRow(ctx, `SELECT semantic_key FROM operator_commands LIMIT 1`).Scan(&commandKey); err != nil {
		t.Fatal(err)
	}
	insert := `INSERT INTO event_occurrences(logical_server_id,activity_id,definition_revision,starts_at,ends_at,claim_until,source,revision,created_at,cancelled_at,cancelled_by_command,settled_at)
		VALUES(1,$1,1,$2,$3,$4,'CYCLE',1,$5,$6,$7,$8)`
	rows := []struct {
		activityID int64
		starts     time.Time
		ends       *time.Time
		claimUntil *time.Time
		cancelled  *time.Time
		settled    *time.Time
	}{
		{1991, now.Add(-time.Hour), timePtr(now.Add(time.Hour)), timePtr(now.Add(2 * time.Hour)), nil, nil},
		{1992, now.Add(-3 * time.Hour), timePtr(now.Add(-time.Hour)), timePtr(now.Add(2 * time.Hour)), nil, nil},
		{1993, now.Add(-time.Hour), timePtr(now.Add(time.Hour)), timePtr(now.Add(2 * time.Hour)), timePtr(now), nil},
		{1994, now.Add(-time.Hour), timePtr(now.Add(time.Hour)), timePtr(now.Add(2 * time.Hour)), nil, timePtr(now)},
		{1995, now.Add(-2 * time.Hour), nil, nil, nil, nil},
	}
	for _, row := range rows {
		cancelledBy := any(nil)
		if row.cancelled != nil {
			cancelledBy = commandKey
		}
		if _, err := pool.Raw().Exec(ctx, insert, row.activityID, row.starts, row.ends, row.claimUntil, now, row.cancelled, cancelledBy, row.settled); err != nil {
			t.Fatalf("insert %d: %v", row.activityID, err)
		}
	}

	registry, err := appevents.NewHookRegistry(domainevents.HookCampaignDropMultiplier)
	if err != nil {
		t.Fatal(err)
	}
	query := appevents.HookQuery{Registry: registry, Reader: eventstore.Store{}}

	hooks, err := query.ActiveHookTx(ctx, pool, 1, domainevents.HookCampaignDropMultiplier, now)
	if err != nil {
		t.Fatal(err)
	}
	if got := hookMultipliers(hooks); !slices.Equal(got, []int64{2, 6}) {
		t.Fatalf("active multipliers = %v, want RUNNING 2 and permanent 6", got)
	}

	claimBoundary := now.Add(-time.Hour)
	boundaryHooks, err := query.ActiveHookTx(ctx, pool, 1, domainevents.HookCampaignDropMultiplier, claimBoundary)
	if err != nil {
		t.Fatal(err)
	}
	if got := hookMultipliers(boundaryHooks); !slices.Equal(got, []int64{2, 6}) {
		t.Fatalf("boundary multipliers = %v, want the CLAIM_WINDOW row excluded", got)
	}

	emptyHooks, err := query.ActiveHookTx(ctx, pool, 1, domainevents.HookCampaignDropMultiplier, now.Add(-6*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if emptyHooks == nil || len(emptyHooks) != 0 {
		t.Fatalf("empty hooks = %#v, want a non-nil empty slice", emptyHooks)
	}

	var indexDefinition string
	if err := pool.Raw().QueryRow(ctx, `SELECT indexdef FROM pg_indexes WHERE tablename='event_occurrences' AND indexname='event_occurrences_open_server'`).Scan(&indexDefinition); err != nil {
		t.Fatalf("partial index missing: %v", err)
	}
	if !strings.Contains(indexDefinition, "WHERE") {
		t.Fatalf("index is not partial: %s", indexDefinition)
	}
}

func hookMultipliers(hooks []domainevents.Hook) []int64 {
	multipliers := make([]int64, 0, len(hooks))
	for _, hook := range hooks {
		multipliers = append(multipliers, hook.Multiplier)
	}
	return multipliers
}
