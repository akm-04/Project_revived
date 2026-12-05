package characterhero

import (
	"context"
	"time"

	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// SkillDiscountHooks reads the active hero skill upgrade discount inside the
// skill-upgrade transaction (I11A_EVENTS_WAVE_E3_V1, 1032).
type SkillDiscountHooks interface {
	SkillDiscountBasisPointsTx(context.Context, tx.Queryer, int64, time.Time) (int64, error)
}

const fullSkillDiscountBasisPoints int64 = 10000

// LowestSkillDiscountBasisPoints returns the smallest active discount in
// [1..10000]; zero means no hook is active.
func LowestSkillDiscountBasisPoints(values []int64) int64 {
	lowest := int64(0)
	for _, value := range values {
		if value < 1 || value > fullSkillDiscountBasisPoints {
			continue
		}
		if lowest == 0 || value < lowest {
			lowest = value
		}
	}
	return lowest
}

func (s HeroSkillLevelService) skillDiscountBasisPointsTx(ctx context.Context, q tx.Queryer, actor identity.ActorContext, at time.Time) (int64, error) {
	configured := s.DiscountBasisPoints
	if configured < 1 || configured > fullSkillDiscountBasisPoints {
		configured = fullSkillDiscountBasisPoints
	}
	if s.SkillDiscountHooks == nil {
		return configured, nil
	}
	active, err := s.SkillDiscountHooks.SkillDiscountBasisPointsTx(ctx, q, int64(actor.LogicalServerID), at)
	if err != nil {
		return 0, err
	}
	if active >= 1 && active <= fullSkillDiscountBasisPoints {
		return active, nil
	}
	return configured, nil
}
