package march

import (
	"context"
	"testing"
	"time"
)

func TestRewardMultiplierLargestWinsPerScope(t *testing.T) {
	hooks := []RewardHook{
		{Scope: "mana", Multiplier: 2},
		{Scope: "mana", Multiplier: 3},
		{Scope: "march_coin", Multiplier: 2},
	}
	if got := rewardMultiplier(hooks, "mana"); got != 3 {
		t.Fatalf("mana multiplier = %d, want 3", got)
	}
	if got := rewardMultiplier(hooks, "march_coin"); got != 2 {
		t.Fatalf("march_coin multiplier = %d, want 2", got)
	}
	if got := rewardMultiplier(hooks, "unknown"); got != 1 {
		t.Fatalf("default multiplier = %d, want 1", got)
	}
}

func TestRewardMultiplierIgnoresNoOps(t *testing.T) {
	hooks := []RewardHook{{Scope: "mana", Multiplier: 1}, {Scope: "mana", Multiplier: 0}}
	if got := rewardMultiplier(hooks, "mana"); got != 1 {
		t.Fatalf("multiplier = %d, want 1", got)
	}
}

func TestRewardMultipliersNilProviderDefaultsToIdentity(t *testing.T) {
	mana, marchCoin, err := (Mode{}).rewardMultipliers(context.Background(), nil, 7, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if mana != 1 || marchCoin != 1 {
		t.Fatalf("multipliers = %d/%d, want 1/1", mana, marchCoin)
	}
}
