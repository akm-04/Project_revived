package characterhero

import (
	"context"
	"testing"
	"time"

	"gxb.local/backend/v2/internal/application/characterasset"
	"gxb.local/backend/v2/internal/domain/grant"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

type fakePromotionRefundHooks struct {
	hooks  []PromotionRefundHook
	server int64
	at     time.Time
}

func (hooks *fakePromotionRefundHooks) PromotionRefundHooksTx(_ context.Context, _ tx.Queryer, server int64, at time.Time) ([]PromotionRefundHook, error) {
	hooks.server, hooks.at = server, at
	return hooks.hooks, nil
}

func heroRestorationOwner() characterasset.RestorationOwner {
	return characterasset.RestorationOwner{Family: "HERO", InstanceID: 11, FromColor: 1, ToColor: 2}
}

func TestPromotionRefundModifierDoublesHeroLines(t *testing.T) {
	provider := &fakePromotionRefundHooks{hooks: []PromotionRefundHook{{Scope: "hero", Multiplier: 2}}}
	modifier := PromotionRefundModifier{Hooks: provider}
	at := time.Unix(1700000000, 0).UTC()
	out, err := modifier.ModifyRestorationScoped(context.Background(), nil, 7, at, heroRestorationOwner(), []grant.Line{{Kind: grant.StackItem, ItemID: 101, Amount: 3}}, operation.Context{})
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != 1 || out[0].Amount != 6 {
		t.Fatalf("lines = %+v, want amount 6", out)
	}
	if provider.server != 7 || !provider.at.Equal(at) {
		t.Fatalf("read = server %d at %v", provider.server, provider.at)
	}
}

func TestPromotionRefundModifierLargestWins(t *testing.T) {
	provider := &fakePromotionRefundHooks{hooks: []PromotionRefundHook{{Scope: "hero", Multiplier: 2}, {Scope: "hero", Multiplier: 3}, {Scope: "other", Multiplier: 50}}}
	out, err := (PromotionRefundModifier{Hooks: provider}).ModifyRestorationScoped(context.Background(), nil, 7, time.Now(), heroRestorationOwner(), []grant.Line{{Kind: grant.StackItem, ItemID: 101, Amount: 2}}, operation.Context{})
	if err != nil {
		t.Fatal(err)
	}
	if out[0].Amount != 6 {
		t.Fatalf("amount = %d, want 6", out[0].Amount)
	}
}

func TestPromotionRefundModifierIdentityWhenInactive(t *testing.T) {
	lines := []grant.Line{{Kind: grant.StackItem, ItemID: 101, Amount: 3}}
	for name, modifier := range map[string]PromotionRefundModifier{
		"nil provider": {Hooks: nil},
		"empty hooks":  {Hooks: &fakePromotionRefundHooks{}},
	} {
		out, err := modifier.ModifyRestorationScoped(context.Background(), nil, 7, time.Now(), heroRestorationOwner(), lines, operation.Context{})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if len(out) != 1 || out[0].Amount != 3 {
			t.Fatalf("%s: lines = %+v, want amount 3", name, out)
		}
	}
}

func TestPromotionRefundModifierLeavesPetLinesUnchanged(t *testing.T) {
	provider := &fakePromotionRefundHooks{hooks: []PromotionRefundHook{{Scope: "hero", Multiplier: 2}}}
	owner := characterasset.RestorationOwner{Family: "PET", InstanceID: 12, FromColor: 1, ToColor: 2}
	out, err := (PromotionRefundModifier{Hooks: provider}).ModifyRestorationScoped(context.Background(), nil, 7, time.Now(), owner, []grant.Line{{Kind: grant.StackItem, ItemID: 101, Amount: 3}}, operation.Context{})
	if err != nil {
		t.Fatal(err)
	}
	if out[0].Amount != 3 {
		t.Fatalf("amount = %d, want 3", out[0].Amount)
	}
}
