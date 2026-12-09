package march

import (
	"context"
	"time"

	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// RewardHook is one active March reward modifier read from the events owner.
type RewardHook struct {
	Scope      string
	Multiplier int64
}

// RewardModifiers reads the active March reward hooks inside the settlement
// transaction (I11A_EVENTS_WAVE_E3_V1, 1010/1011).
type RewardModifiers interface {
	RewardHooksTx(context.Context, tx.Queryer, int64, time.Time) ([]RewardHook, error)
}

const (
	rewardScopeMana      = "mana"
	rewardScopeMarchCoin = "march_coin"
)

// rewardMultiplier returns the largest active multiplier for scope. Values of
// one or less are no-ops (I11A_EVENTS_WAVE_E3_V1 section 2).
func rewardMultiplier(hooks []RewardHook, scope string) int64 {
	multiplier := int64(1)
	for _, hook := range hooks {
		if hook.Scope == scope && hook.Multiplier > multiplier {
			multiplier = hook.Multiplier
		}
	}
	return multiplier
}

func (s Mode) rewardMultipliers(c context.Context, q tx.Queryer, server identity.LogicalServerID, at time.Time) (int64, int64, error) {
	if s.Rewards == nil {
		return 1, 1, nil
	}
	hooks, err := s.Rewards.RewardHooksTx(c, q, int64(server), at)
	if err != nil {
		return 0, 0, err
	}
	return rewardMultiplier(hooks, rewardScopeMana), rewardMultiplier(hooks, rewardScopeMarchCoin), nil
}
