package topfloor

import (
	"context"
	"time"

	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// DailyHook is one active Top Floor daily reward modifier read from the events
// owner.
type DailyHook struct {
	Scope      string
	Multiplier int64
}

// DailyModifiers reads the active Top Floor daily hooks inside the settlement
// transaction (I11A_EVENTS_WAVE_E3_V1, 1014).
type DailyModifiers interface {
	DailyHooksTx(context.Context, tx.Queryer, int64, time.Time) ([]DailyHook, error)
}

const dailyScopeArenaCoin = "arena_coin"

// dailyMultiplier returns the largest active multiplier for scope. Values of
// one or less are no-ops (I11A_EVENTS_WAVE_E3_V1 section 2).
func dailyMultiplier(hooks []DailyHook, scope string) int64 {
	multiplier := int64(1)
	for _, hook := range hooks {
		if hook.Scope == scope && hook.Multiplier > multiplier {
			multiplier = hook.Multiplier
		}
	}
	return multiplier
}

func (s Service) dailyArenaCoinMultiplier(c context.Context, q tx.Queryer, server identity.LogicalServerID, at time.Time) (int64, error) {
	if s.DailyHooks == nil {
		return 1, nil
	}
	hooks, err := s.DailyHooks.DailyHooksTx(c, q, int64(server), at)
	if err != nil {
		return 0, err
	}
	return dailyMultiplier(hooks, dailyScopeArenaCoin), nil
}
