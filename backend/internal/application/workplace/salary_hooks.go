package workplace

import (
	"context"
	"time"

	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// SalaryHook is one active Workplace salary modifier read from the events
// owner.
type SalaryHook struct {
	Scope      string
	Multiplier int64
}

// SalaryModifiers reads the active Workplace salary hooks inside the dispatch
// transaction (I11A_EVENTS_WAVE_E3_V1, 1015).
type SalaryModifiers interface {
	SalaryHooksTx(context.Context, tx.Queryer, int64, time.Time) ([]SalaryHook, error)
}

const salaryScopeNormalAward = "normal_award"

// salaryMultiplier returns the largest active multiplier for scope. Values of
// one or less are no-ops (I11A_EVENTS_WAVE_E3_V1 section 2).
func salaryMultiplier(hooks []SalaryHook, scope string) int64 {
	multiplier := int64(1)
	for _, hook := range hooks {
		if hook.Scope == scope && hook.Multiplier > multiplier {
			multiplier = hook.Multiplier
		}
	}
	return multiplier
}

func (s Mode) salaryQuantityMultiplier(c context.Context, q tx.Queryer, server identity.LogicalServerID, at time.Time) (int64, error) {
	if s.SalaryHooks == nil {
		return 1, nil
	}
	hooks, err := s.SalaryHooks.SalaryHooksTx(c, q, int64(server), at)
	if err != nil {
		return 0, err
	}
	return salaryMultiplier(hooks, salaryScopeNormalAward), nil
}
