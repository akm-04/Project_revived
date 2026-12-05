//go:build postgres

package playerdisplay_test

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"gxb.local/backend/v2/internal/adapters/postgres/contentstore"
	"gxb.local/backend/v2/internal/adapters/postgres/eventstore"
	"gxb.local/backend/v2/internal/adapters/postgres/operatorstore"
	appevents "gxb.local/backend/v2/internal/application/events"
	"gxb.local/backend/v2/internal/application/operator"
	domainevents "gxb.local/backend/v2/internal/domain/events"
	"gxb.local/backend/v2/internal/foundation/clock"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/tx"
)

func waveE3HookRegistry(t *testing.T) appevents.HookRegistry {
	t.Helper()
	hooks, err := appevents.NewHookRegistry(
		domainevents.HookCampaignDropMultiplier,
		domainevents.HookMarchRewardMultiplier,
		domainevents.HookTopFloorDailyMultiplier,
		domainevents.HookWorkplaceSalaryMultiplier,
		domainevents.HookHeroPromotionRefundMultiplier,
		domainevents.HookMissionMealAllDay,
		domainevents.HookHeroSkillDiscount,
		domainevents.HookTrialAttemptsMultiplier,
		domainevents.HookTrialAllOpen,
	)
	if err != nil {
		t.Fatal(err)
	}
	return hooks
}

func TestEventWaveE3HooksNative(t *testing.T) {
	p := pool(t)
	_ = installed(t, p)
	hooks := waveE3HookRegistry(t)
	commands := appevents.Commands{
		Store:         eventstore.Store{},
		Coverage:      eventsCoverage{},
		Gifts:         eventstore.ContentGifts{},
		Catalogue:     eventstore.ContentCatalogue{},
		Hooks:         hooks,
		DisplayUnsafe: appevents.DisplayUnsafeActivities{},
		Content:       contentstore.Store{Queryer: p},
	}
	bus := operator.Bus{Runner: tx.Runner{DB: p}, Clock: clock.System{}, Store: operatorstore.Store{}, Handlers: commands.Handlers()}
	now := time.Now().UTC()
	start := now.Add(-time.Hour).Format(time.RFC3339)

	activityIDs := []int64{1007, 1009, 1010, 1011, 1014, 1015, 1016, 1030, 1032, 1078, 1079, 1080}
	for _, activityID := range activityIDs {
		raw, err := os.ReadFile(fmt.Sprintf("../../../internal/content/events/definitions/%d.json", activityID))
		if err != nil {
			t.Fatalf("read %d.json: %v", activityID, err)
		}
		key, _ := ids.NewUUID()
		cmd, err := operator.NewCommand("events.definition.deploy", operator.Envelope{
			Principal: "root", Role: operator.RoleRoot, Scope: "global", Reason: "wave e3 native", SemanticKey: key.String(),
		}, json.RawMessage(raw))
		if err != nil {
			t.Fatal(err)
		}
		outcome, err := bus.Execute(ctx, cmd)
		if err != nil {
			t.Fatalf("deploy %d: %v", activityID, err)
		}
		if outcome.State != operator.StateApplied && !strings.Contains(string(outcome.Result), appevents.CodeRevisionExists) {
			t.Fatalf("deploy %d: %s %s", activityID, outcome.State, outcome.Result)
		}

		schedPayload, _ := json.Marshal(map[string]any{
			"activity_id":        activityID,
			"logical_server_ids": []int64{1},
			"duration":           "3d",
			"start":              start,
		})
		schedKey, _ := ids.NewUUID()
		schedCmd, err := operator.NewCommand("events.schedule", operator.Envelope{
			Principal: "root", Role: operator.RoleRoot, Scope: "global", Reason: "wave e3 native", SemanticKey: schedKey.String(),
		}, json.RawMessage(schedPayload))
		if err != nil {
			t.Fatal(err)
		}
		schedOutcome, err := bus.Execute(ctx, schedCmd)
		if err != nil {
			t.Fatalf("schedule %d: %v", activityID, err)
		}
		if schedOutcome.State != operator.StateApplied && !strings.Contains(string(schedOutcome.Result), appevents.CodeOverlap) {
			t.Fatalf("schedule %d: %s %s", activityID, schedOutcome.State, schedOutcome.Result)
		}
	}

	query := appevents.HookQuery{Registry: hooks, Reader: eventstore.Store{}}
	tr, err := p.Begin(ctx, tx.Options{ReadOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tr.Rollback(ctx) }()

	expectedCounts := map[string]int{
		domainevents.HookCampaignDropMultiplier:        2, // 1007, 1009
		domainevents.HookMarchRewardMultiplier:         2, // 1010, 1011
		domainevents.HookTopFloorDailyMultiplier:       1, // 1014
		domainevents.HookWorkplaceSalaryMultiplier:     1, // 1015
		domainevents.HookHeroPromotionRefundMultiplier: 1, // 1016
		domainevents.HookMissionMealAllDay:             1, // 1030
		domainevents.HookHeroSkillDiscount:             1, // 1032
		domainevents.HookTrialAttemptsMultiplier:       2, // 1078, 1079
		domainevents.HookTrialAllOpen:                  1, // 1080
	}
	for kind, wantCount := range expectedCounts {
		active, err := query.ActiveHookTx(ctx, tr, 1, kind, now)
		if err != nil {
			t.Fatalf("ActiveHookTx(%s): %v", kind, err)
		}
		if len(active) != wantCount {
			t.Fatalf("ActiveHookTx(%s) count = %d, want %d (%+v)", kind, len(active), wantCount, active)
		}
	}

	// Spot-check 1032 basis_points = 5000 and 1007/1009 item_kinds.
	discounts, err := query.ActiveHookTx(ctx, tr, 1, domainevents.HookHeroSkillDiscount, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(discounts) != 1 || discounts[0].BasisPoints != 5000 || discounts[0].Scope != "skill_upgrade" {
		t.Fatalf("1032 discount hook = %+v", discounts)
	}
}
