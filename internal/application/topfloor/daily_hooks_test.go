package topfloor

import (
	"context"
	"testing"
	"time"

	"gxb.local/backend/v2/internal/domain/grant"
	d "gxb.local/backend/v2/internal/domain/topfloor"
)

func TestDailyMultiplierLargestWins(t *testing.T) {
	hooks := []DailyHook{{Scope: "arena_coin", Multiplier: 2}, {Scope: "arena_coin", Multiplier: 4}, {Scope: "other", Multiplier: 9}}
	if got := dailyMultiplier(hooks, "arena_coin"); got != 4 {
		t.Fatalf("multiplier = %d, want 4", got)
	}
	if got := dailyMultiplier(nil, "arena_coin"); got != 1 {
		t.Fatalf("default multiplier = %d, want 1", got)
	}
}

func TestDailyLinesWithMultiplierScalesOnlyArenaCoin(t *testing.T) {
	catalog := d.Catalog{Rewards: []d.Reward{{Range: 3, DailyCrystal: 5, DailyMana: 10, DailyArenaCoin: 20, Items: [][2]int64{{101, 3}}}}}
	lines, err := dailyLinesWithMultiplier(catalog, 1, 2)
	if err != nil {
		t.Fatal(err)
	}
	amounts := map[string]int64{}
	for _, line := range lines {
		if line.Kind == grant.ScalarCurrency {
			amounts[line.ResourceKey] = line.Amount
		}
	}
	if amounts["arena_coin"] != 40 {
		t.Fatalf("arena_coin = %d, want 40", amounts["arena_coin"])
	}
	if amounts["crystal"] != 5 || amounts["mana"] != 10 {
		t.Fatalf("non-arena scalars = %d/%d, want 5/10", amounts["crystal"], amounts["mana"])
	}
}

func TestDailyArenaCoinMultiplierNilProviderDefaultsToIdentity(t *testing.T) {
	multiplier, err := (Service{}).dailyArenaCoinMultiplier(context.Background(), nil, 7, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if multiplier != 1 {
		t.Fatalf("multiplier = %d, want 1", multiplier)
	}
}
