package characterhero

import (
	"context"
	"errors"
	"math"
	"time"

	"gxb.local/backend/v2/internal/application/characterasset"
	"gxb.local/backend/v2/internal/domain/grant"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// PromotionRefundHook is one active heroine promotion refund modifier read from
// the events owner.
type PromotionRefundHook struct {
	Scope      string
	Multiplier int64
}

// PromotionRefundModifiers reads the active promotion refund hooks inside the
// promotion transaction (I11A_EVENTS_WAVE_E3_V1, 1016).
type PromotionRefundModifiers interface {
	PromotionRefundHooksTx(context.Context, tx.Queryer, int64, time.Time) ([]PromotionRefundHook, error)
}

const promotionRefundScopeHero = "hero"

// PromotionRefundModifier is the events-aware RestorationModifier. Pet
// promotion keeps the identity modifier, so only HERO lines are ever scaled.
type PromotionRefundModifier struct {
	Hooks PromotionRefundModifiers
}

// ModifyRestoration keeps the portable RestorationModifier contract for callers
// that have no server-scoped hook read (it is the identity behaviour).
func (m PromotionRefundModifier) ModifyRestoration(ctx context.Context, q tx.Queryer, owner characterasset.RestorationOwner, lines []grant.Line, op operation.Context) ([]grant.Line, error) {
	return characterasset.IdentityRestorationModifier{}.ModifyRestoration(ctx, q, owner, lines, op)
}

// ModifyRestorationScoped applies the largest active hero multiplier.
func (m PromotionRefundModifier) ModifyRestorationScoped(ctx context.Context, q tx.Queryer, server identity.LogicalServerID, at time.Time, owner characterasset.RestorationOwner, lines []grant.Line, op operation.Context) ([]grant.Line, error) {
	if err := owner.Validate(); err != nil {
		return nil, err
	}
	multiplier := int64(1)
	if owner.Family == "HERO" && m.Hooks != nil {
		hooks, err := m.Hooks.PromotionRefundHooksTx(ctx, q, int64(server), at)
		if err != nil {
			return nil, err
		}
		multiplier = largestPromotionRefundMultiplier(hooks)
	}
	out := append([]grant.Line(nil), lines...)
	for index := range out {
		if out[index].Kind != grant.StackItem || out[index].Validate() != nil {
			return nil, errors.New("character hero: restoration modifier received non-stack line")
		}
		if multiplier > 1 && out[index].Amount > math.MaxInt64/multiplier {
			return nil, errors.New("character hero: promotion refund multiplier overflow")
		}
		out[index].Amount *= multiplier
	}
	return out, nil
}

// largestPromotionRefundMultiplier returns the largest active hero multiplier.
// Values of one or less are no-ops (I11A_EVENTS_WAVE_E3_V1 section 2).
func largestPromotionRefundMultiplier(hooks []PromotionRefundHook) int64 {
	multiplier := int64(1)
	for _, hook := range hooks {
		if hook.Scope == promotionRefundScopeHero && hook.Multiplier > multiplier {
			multiplier = hook.Multiplier
		}
	}
	return multiplier
}
