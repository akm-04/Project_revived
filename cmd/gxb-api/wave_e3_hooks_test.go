//go:build postgres

package main

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	appevents "gxb.local/backend/v2/internal/application/events"
	domainevents "gxb.local/backend/v2/internal/domain/events"
	"gxb.local/backend/v2/internal/foundation/tx"
)

type waveE3HookReader struct {
	payloads []json.RawMessage
	server   int64
	kind     string
}

func (reader *waveE3HookReader) ActiveHooksTx(_ context.Context, _ tx.Queryer, server int64, _ time.Time, kind string) ([]json.RawMessage, error) {
	reader.server, reader.kind = server, kind
	return reader.payloads, nil
}

type waveE3Queryer struct{}

func (waveE3Queryer) QueryRow(context.Context, string, ...any) tx.Row { return nil }

func waveE3Registry(t *testing.T, kinds ...string) appevents.HookRegistry {
	t.Helper()
	registry, err := appevents.NewHookRegistry(kinds...)
	if err != nil {
		t.Fatal(err)
	}
	return registry
}

func TestWaveE3MarchHooksReadsTypedKind(t *testing.T) {
	reader := &waveE3HookReader{payloads: []json.RawMessage{json.RawMessage(`{"hook":"march.reward_multiplier","scope":"mana","multiplier":2}`)}}
	hooks := marchRewardHooks{Hooks: appevents.HookQuery{Registry: waveE3Registry(t, domainevents.HookMarchRewardMultiplier), Reader: reader}}
	decoded, err := hooks.RewardHooksTx(context.Background(), waveE3Queryer{}, 4, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if len(decoded) != 1 || decoded[0].Scope != "mana" || decoded[0].Multiplier != 2 {
		t.Fatalf("decoded = %+v", decoded)
	}
	if reader.server != 4 || reader.kind != domainevents.HookMarchRewardMultiplier {
		t.Fatalf("read = server %d kind %q", reader.server, reader.kind)
	}
}

func TestWaveE3HeroPromotionHookReadsTypedKind(t *testing.T) {
	reader := &waveE3HookReader{payloads: []json.RawMessage{json.RawMessage(`{"hook":"hero.promotion_refund_multiplier","scope":"hero","multiplier":2}`)}}
	hooks := heroPromotionRefundHooks{Hooks: appevents.HookQuery{Registry: waveE3Registry(t, domainevents.HookHeroPromotionRefundMultiplier), Reader: reader}}
	decoded, err := hooks.PromotionRefundHooksTx(context.Background(), waveE3Queryer{}, 4, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if len(decoded) != 1 || decoded[0].Scope != "hero" || decoded[0].Multiplier != 2 {
		t.Fatalf("decoded = %+v", decoded)
	}
}

func TestWaveE3SkillDiscountTakesLowestActiveBasisPoints(t *testing.T) {
	reader := &waveE3HookReader{payloads: []json.RawMessage{
		json.RawMessage(`{"hook":"hero.skill_discount","scope":"skill_upgrade","basis_points":7500}`),
		json.RawMessage(`{"hook":"hero.skill_discount","scope":"skill_upgrade","basis_points":5000}`),
	}}
	hooks := heroSkillDiscountHooks{Hooks: appevents.HookQuery{Registry: waveE3Registry(t, domainevents.HookHeroSkillDiscount), Reader: reader}}
	basisPoints, err := hooks.SkillDiscountBasisPointsTx(context.Background(), waveE3Queryer{}, 4, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if basisPoints != 5000 {
		t.Fatalf("basis points = %d, want 5000", basisPoints)
	}
}

func TestWaveE3TopFloorHooksReadsTypedKind(t *testing.T) {
	reader := &waveE3HookReader{payloads: []json.RawMessage{json.RawMessage(`{"hook":"topfloor.daily_multiplier","scope":"arena_coin","multiplier":2}`)}}
	hooks := topFloorDailyHooks{Hooks: appevents.HookQuery{Registry: waveE3Registry(t, domainevents.HookTopFloorDailyMultiplier), Reader: reader}}
	decoded, err := hooks.DailyHooksTx(context.Background(), waveE3Queryer{}, 4, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if len(decoded) != 1 || decoded[0].Scope != "arena_coin" || decoded[0].Multiplier != 2 {
		t.Fatalf("decoded = %+v", decoded)
	}
}

func TestWaveE3WorkplaceHooksReadsTypedKind(t *testing.T) {
	reader := &waveE3HookReader{payloads: []json.RawMessage{json.RawMessage(`{"hook":"workplace.salary_multiplier","scope":"normal_award","multiplier":2}`)}}
	hooks := workplaceSalaryHooks{Hooks: appevents.HookQuery{Registry: waveE3Registry(t, domainevents.HookWorkplaceSalaryMultiplier), Reader: reader}}
	decoded, err := hooks.SalaryHooksTx(context.Background(), waveE3Queryer{}, 4, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if len(decoded) != 1 || decoded[0].Scope != "normal_award" || decoded[0].Multiplier != 2 {
		t.Fatalf("decoded = %+v", decoded)
	}
}

func TestWaveE3MissionMealHooksReadsTypedKind(t *testing.T) {
	reader := &waveE3HookReader{payloads: []json.RawMessage{json.RawMessage(`{"hook":"mission.meal_all_day","scope":"daily_meal","multiplier":1}`)}}
	hooks := missionMealHooks{Hooks: appevents.HookQuery{Registry: waveE3Registry(t, domainevents.HookMissionMealAllDay), Reader: reader}}
	active, err := hooks.MealAllDayTx(context.Background(), waveE3Queryer{}, 4, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if !active || reader.server != 4 || reader.kind != domainevents.HookMissionMealAllDay {
		t.Fatalf("active=%v server=%d kind=%q", active, reader.server, reader.kind)
	}
}

type waveE3MultiHookReader struct {
	byKind map[string][]json.RawMessage
}

func (reader waveE3MultiHookReader) ActiveHooksTx(_ context.Context, _ tx.Queryer, _ int64, _ time.Time, kind string) ([]json.RawMessage, error) {
	return reader.byKind[kind], nil
}

func TestWaveE3CampaignTrialHooksReadsBothKinds(t *testing.T) {
	reader := waveE3MultiHookReader{byKind: map[string][]json.RawMessage{
		domainevents.HookTrialAttemptsMultiplier: {json.RawMessage(`{"hook":"campaign.trial_attempts_multiplier","scope":"prophecy","multiplier":2}`)},
		domainevents.HookTrialAllOpen:            {json.RawMessage(`{"hook":"campaign.trial_all_open","scope":"sky_city","multiplier":1}`)},
	}}
	hooks := campaignTrialHooks{Hooks: appevents.HookQuery{Registry: waveE3Registry(t, domainevents.HookTrialAttemptsMultiplier, domainevents.HookTrialAllOpen), Reader: reader}}
	decoded, err := hooks.TrialHooksTx(context.Background(), waveE3Queryer{}, 4, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if len(decoded) != 2 || decoded[0].Scope != "prophecy" || decoded[0].Multiplier != 2 || decoded[1].Scope != "sky_city" || !decoded[1].AllOpen {
		t.Fatalf("decoded = %+v", decoded)
	}
}
