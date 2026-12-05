package campaign

import (
	"context"
	"time"

	d "gxb.local/backend/v2/internal/domain/campaign"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// TrialHook is one active event trial modifier (Wave E3 1078/1079/1080).
// Campaign owns the scope and stacking law; the adapter only decodes the hook
// the events owner serves.
type TrialHook struct {
	Scope      string
	Multiplier int64
	AllOpen    bool
}

// TrialModifiers reads the trial hooks active on a server at one instant,
// inside the campaign transaction.
type TrialModifiers interface {
	TrialHooksTx(context.Context, tx.Queryer, int64, time.Time) ([]TrialHook, error)
}

// TrialGroupScope maps a trial group to its event hook scope: groups 16..21 are
// the Prophecy rotation, groups 40..42 Sky City. Any other group has none.
func TrialGroupScope(groupID int64) string {
	switch {
	case groupID >= 16 && groupID <= 21:
		return "prophecy"
	case groupID == 40 || groupID == 41 || groupID == 42:
		return "sky_city"
	default:
		return ""
	}
}

// trialModifiers stacks the hooks per scope: the largest attempts multiplier
// wins (never the product, values <= 1 are no-ops) and all-open is a logical OR.
func trialModifiers(hooks []TrialHook) map[string]d.TrialModifier {
	stacked := map[string]d.TrialModifier{}
	for _, hook := range hooks {
		if hook.Scope == "" {
			continue
		}
		modifier := stacked[hook.Scope]
		if hook.Multiplier > 1 && hook.Multiplier > modifier.AttemptsMultiplier {
			modifier.AttemptsMultiplier = hook.Multiplier
		}
		modifier.AllOpen = modifier.AllOpen || hook.AllOpen
		stacked[hook.Scope] = modifier
	}
	return stacked
}

// trialModifiersTx reads and stacks the active trial hooks once per campaign
// request. A nil provider leaves every group unchanged.
func (s Mode) trialModifiersTx(c context.Context, q tx.Queryer, server identity.LogicalServerID, at time.Time) (map[string]d.TrialModifier, error) {
	if s.TrialHooks == nil {
		return nil, nil
	}
	hooks, err := s.TrialHooks.TrialHooksTx(c, q, int64(server), at)
	if err != nil {
		return nil, err
	}
	return trialModifiers(hooks), nil
}
