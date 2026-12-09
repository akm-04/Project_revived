package campaign

import (
	"context"
	"testing"
	"time"

	d "gxb.local/backend/v2/internal/domain/campaign"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/tx"
)

func TestTrialGroupScopeMapsTheTwoEventScopes(t *testing.T) {
	for id := int64(16); id <= 21; id++ {
		if got := TrialGroupScope(id); got != "prophecy" {
			t.Fatalf("group %d scope = %q", id, got)
		}
	}
	for _, id := range []int64{40, 41, 42} {
		if got := TrialGroupScope(id); got != "sky_city" {
			t.Fatalf("group %d scope = %q", id, got)
		}
	}
	for _, id := range []int64{0, 11, 15, 22, 39, 43} {
		if got := TrialGroupScope(id); got != "" {
			t.Fatalf("group %d must have no event scope, got %q", id, got)
		}
	}
}

func TestTrialModifiersStackLargestAndOr(t *testing.T) {
	stacked := trialModifiers([]TrialHook{
		{Scope: "sky_city", Multiplier: 2},
		{Scope: "sky_city", Multiplier: 3, AllOpen: true},
		{Scope: "sky_city", Multiplier: 1},
		{Scope: "prophecy", Multiplier: 2},
		{Scope: "", Multiplier: 9, AllOpen: true},
	})
	if got := stacked["sky_city"]; got.AttemptsMultiplier != 3 || !got.AllOpen {
		t.Fatalf("sky city stack = %+v", got)
	}
	if got := stacked["prophecy"]; got.AttemptsMultiplier != 2 || got.AllOpen {
		t.Fatalf("prophecy stack = %+v", got)
	}
	if _, ok := stacked[""]; ok {
		t.Fatal("a scopeless hook must not stack")
	}
}

func TestNilTrialHooksLeaveGroupsUnchanged(t *testing.T) {
	v := view{}
	if v.trialModifier(d.TrialGroup{ID: 40}) != (d.TrialModifier{}) {
		t.Fatal("a nil hook set must leave a group unmodified")
	}
	stacked, err := (Mode{}).trialModifiersTx(context.Background(), nil, 1, time.Unix(0, 0))
	if err != nil || stacked != nil {
		t.Fatalf("nil provider = %v, %v", stacked, err)
	}
}

type trialHookRows struct {
	hooks  []TrialHook
	server int64
	at     time.Time
}

func (rows *trialHookRows) TrialHooksTx(_ context.Context, _ tx.Queryer, server int64, at time.Time) ([]TrialHook, error) {
	rows.server, rows.at = server, at
	return rows.hooks, nil
}

func TestTrialModifierReadUsesTheLogicalServerAndDecisionInstant(t *testing.T) {
	at := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	rows := &trialHookRows{hooks: []TrialHook{{Scope: "sky_city", Multiplier: 2, AllOpen: true}}}
	mode := Mode{TrialHooks: rows}
	stacked, err := mode.trialModifiersTx(context.Background(), nil, identity.LogicalServerID(7), at)
	if err != nil {
		t.Fatal(err)
	}
	if rows.server != 7 || !rows.at.Equal(at) {
		t.Fatalf("hook read = server %d at %s", rows.server, rows.at)
	}
	v := view{trialModifiers: stacked}
	if got := v.trialModifier(d.TrialGroup{ID: 41}); got.AttemptsMultiplier != 2 || !got.AllOpen {
		t.Fatalf("sky city modifier = %+v", got)
	}
	if got := v.trialModifier(d.TrialGroup{ID: 16}); got != (d.TrialModifier{}) {
		t.Fatalf("prophecy must not inherit the sky city hook: %+v", got)
	}
}
