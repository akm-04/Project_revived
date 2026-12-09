//go:build postgres

package main

import (
	"context"
	"time"

	appcampaign "gxb.local/backend/v2/internal/application/campaign"
	apphero "gxb.local/backend/v2/internal/application/characterhero"
	appevents "gxb.local/backend/v2/internal/application/events"
	appmarch "gxb.local/backend/v2/internal/application/march"
	apptopfloor "gxb.local/backend/v2/internal/application/topfloor"
	appworkplace "gxb.local/backend/v2/internal/application/workplace"
	domainevents "gxb.local/backend/v2/internal/domain/events"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// Wave E3 owner-side adapters: the events owner's typed hooks decoded into each
// gameplay owner's port shape (I11A_EVENTS_WAVE_E3_V1).

type marchRewardHooks struct{ Hooks appevents.HookQuery }

func (hooks marchRewardHooks) RewardHooksTx(ctx context.Context, q tx.Queryer, server int64, at time.Time) ([]appmarch.RewardHook, error) {
	active, err := hooks.Hooks.ActiveHookTx(ctx, q, server, domainevents.HookMarchRewardMultiplier, at)
	if err != nil {
		return nil, err
	}
	decoded := make([]appmarch.RewardHook, 0, len(active))
	for _, hook := range active {
		decoded = append(decoded, appmarch.RewardHook{Scope: hook.Scope, Multiplier: hook.Multiplier})
	}
	return decoded, nil
}

type topFloorDailyHooks struct{ Hooks appevents.HookQuery }

func (hooks topFloorDailyHooks) DailyHooksTx(ctx context.Context, q tx.Queryer, server int64, at time.Time) ([]apptopfloor.DailyHook, error) {
	active, err := hooks.Hooks.ActiveHookTx(ctx, q, server, domainevents.HookTopFloorDailyMultiplier, at)
	if err != nil {
		return nil, err
	}
	decoded := make([]apptopfloor.DailyHook, 0, len(active))
	for _, hook := range active {
		decoded = append(decoded, apptopfloor.DailyHook{Scope: hook.Scope, Multiplier: hook.Multiplier})
	}
	return decoded, nil
}

type workplaceSalaryHooks struct{ Hooks appevents.HookQuery }

func (hooks workplaceSalaryHooks) SalaryHooksTx(ctx context.Context, q tx.Queryer, server int64, at time.Time) ([]appworkplace.SalaryHook, error) {
	active, err := hooks.Hooks.ActiveHookTx(ctx, q, server, domainevents.HookWorkplaceSalaryMultiplier, at)
	if err != nil {
		return nil, err
	}
	decoded := make([]appworkplace.SalaryHook, 0, len(active))
	for _, hook := range active {
		decoded = append(decoded, appworkplace.SalaryHook{Scope: hook.Scope, Multiplier: hook.Multiplier})
	}
	return decoded, nil
}

type heroPromotionRefundHooks struct{ Hooks appevents.HookQuery }

func (hooks heroPromotionRefundHooks) PromotionRefundHooksTx(ctx context.Context, q tx.Queryer, server int64, at time.Time) ([]apphero.PromotionRefundHook, error) {
	active, err := hooks.Hooks.ActiveHookTx(ctx, q, server, domainevents.HookHeroPromotionRefundMultiplier, at)
	if err != nil {
		return nil, err
	}
	decoded := make([]apphero.PromotionRefundHook, 0, len(active))
	for _, hook := range active {
		decoded = append(decoded, apphero.PromotionRefundHook{Scope: hook.Scope, Multiplier: hook.Multiplier})
	}
	return decoded, nil
}

type heroSkillDiscountHooks struct{ Hooks appevents.HookQuery }

func (hooks heroSkillDiscountHooks) SkillDiscountBasisPointsTx(ctx context.Context, q tx.Queryer, server int64, at time.Time) (int64, error) {
	active, err := hooks.Hooks.ActiveHookTx(ctx, q, server, domainevents.HookHeroSkillDiscount, at)
	if err != nil {
		return 0, err
	}
	values := make([]int64, 0, len(active))
	for _, hook := range active {
		if hook.Scope == "skill_upgrade" {
			values = append(values, hook.BasisPoints)
		}
	}
	return apphero.LowestSkillDiscountBasisPoints(values), nil
}

type missionMealHooks struct{ Hooks appevents.HookQuery }

func (hooks missionMealHooks) MealAllDayTx(ctx context.Context, q tx.Queryer, server identity.LogicalServerID, at time.Time) (bool, error) {
	active, err := hooks.Hooks.ActiveHookTx(ctx, q, int64(server), domainevents.HookMissionMealAllDay, at)
	if err != nil {
		return false, err
	}
	for _, hook := range active {
		if hook.Scope == "daily_meal" {
			return true, nil
		}
	}
	return false, nil
}

type campaignTrialHooks struct{ Hooks appevents.HookQuery }

func (hooks campaignTrialHooks) TrialHooksTx(ctx context.Context, q tx.Queryer, server int64, at time.Time) ([]appcampaign.TrialHook, error) {
	attempts, err := hooks.Hooks.ActiveHookTx(ctx, q, server, domainevents.HookTrialAttemptsMultiplier, at)
	if err != nil {
		return nil, err
	}
	allOpen, err := hooks.Hooks.ActiveHookTx(ctx, q, server, domainevents.HookTrialAllOpen, at)
	if err != nil {
		return nil, err
	}
	decoded := make([]appcampaign.TrialHook, 0, len(attempts)+len(allOpen))
	for _, hook := range attempts {
		decoded = append(decoded, appcampaign.TrialHook{Scope: hook.Scope, Multiplier: hook.Multiplier})
	}
	for _, hook := range allOpen {
		decoded = append(decoded, appcampaign.TrialHook{Scope: hook.Scope, AllOpen: true})
	}
	return decoded, nil
}
