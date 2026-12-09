package itemsenergy

import (
	"context"

	gen "gxb.local/backend/v2/internal/application/generation"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/domain/identity"
	d "gxb.local/backend/v2/internal/domain/itemsenergy"
	"gxb.local/backend/v2/internal/foundation/operation"
)

// HeroSellAward answers MID 1051: open one chosen hero-sell gift. The owning
// pack item the client selected it from is debited in the same transaction, so
// a replay with no stack left is refused.
func (s Service) HeroSellAward(c context.Context, actor identity.ActorContext, giftID int64, op operation.Context) (map[string]any, error) {
	if giftID <= 0 {
		return nil, d.ErrInvalid
	}
	request := map[string]any{"gift_id": giftID}
	return s.execute(c, actor, op, "hero_sell_award", request, func(c context.Context, sc gen.TimedScope, catalog d.Catalog) (map[string]any, error) {
		if len(catalog.HeroSellAwards.Gifts) == 0 {
			return nil, d.ErrUnavailable
		}
		award, err := catalog.HeroSellAwards.Resolve(giftID)
		if err != nil {
			return nil, err
		}
		gift, found := catalog.Gift(giftID)
		if !found {
			return nil, d.ErrRefused
		}
		if err = catalog.HeroSellAwards.ValidateGift(gift); err != nil {
			return nil, err
		}
		if err = s.heroSellEligible(c, sc, catalog, actor.PlayerID, giftID); err != nil {
			return nil, err
		}
		owner, err := s.heroSellOwner(c, sc, actor.PlayerID, award.Owners)
		if err != nil {
			return nil, err
		}
		rewards, err := catalog.GiftRewards(gift, 1)
		if err != nil {
			return nil, err
		}
		heroAwards, heroIDs, err := s.resolveHeroRewards(c, sc, actor.PlayerID, catalog, rewards.Heroes)
		if err != nil {
			return nil, err
		}
		lines := rewardLines(rewards)
		lines = append(lines, heroAwards.lines...)
		if len(lines) == 0 && len(heroIDs) == 0 {
			return nil, d.ErrRefused
		}
		cost := appi5.MaterialCost{Stacks: []appi5.StackMaterialCost{{ItemID: owner, Amount: 1}}}
		if err = s.requireStacks(c, sc, actor.PlayerID, cost.Stacks); err != nil {
			return nil, err
		}
		if len(lines) == 0 {
			if s.Debiter == nil {
				return nil, d.ErrUnavailable
			}
			prepared, err := s.Debiter.PrepareMaterialDebitTx(c, sc.Tx, actor.PlayerID, cost, sc.Operation.Operation())
			if err != nil {
				return nil, err
			}
			debit, err := s.Debiter.ApplyMaterialDebitTx(c, sc.Tx, prepared)
			if err != nil {
				return nil, err
			}
			recordDebit(c, debit)
		} else {
			exchange := exchangePlan{cost: cost, restoration: rewardPlan(actor.PlayerID, "hero_sell_award", sc.Operation.Operation(), lines)}
			if _, err = s.settle(c, sc, actor, exchange, true); err != nil {
				return nil, err
			}
		}
		awards := rewardAwards(rewards)
		awards = append(awards, heroAwards.awards...)
		if err = s.materializeHeroes(c, sc, actor.PlayerID, catalog, heroIDs, &awards); err != nil {
			return nil, err
		}
		if awards == nil {
			awards = []any{}
		}
		return map[string]any{"awards": awards}, nil
	})
}

// heroSellEligible applies the D476 overlay only for a gated gift, so an
// ungated command does not read the privilege and progression owners.
func (s Service) heroSellEligible(c context.Context, sc gen.TimedScope, catalog d.Catalog, pid identity.PlayerID, giftID int64) error {
	if _, gated := catalog.HeroSellAwards.Rule(giftID); !gated {
		return nil
	}
	level, err := s.level(c, sc, pid)
	if err != nil {
		return err
	}
	privileges, err := s.snapshot(c, sc, pid, sc.Operation.DecisionAt())
	if err != nil {
		return err
	}
	return catalog.HeroSellAwards.Eligible(giftID, privileges.VIPLevel, level)
}

func (s Service) heroSellOwner(c context.Context, sc gen.TimedScope, pid identity.PlayerID, owners []int64) (int64, error) {
	for _, owner := range owners {
		state, exists, err := s.Balances.ReadStackTx(c, sc.Tx, pid, owner)
		if err != nil {
			return 0, err
		}
		if exists && state.Quantity >= 1 {
			return owner, nil
		}
	}
	return 0, d.ErrStaleState
}
