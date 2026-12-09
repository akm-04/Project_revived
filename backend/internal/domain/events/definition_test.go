package events_test

import (
	"errors"
	"fmt"
	"os"
	"reflect"
	"testing"

	"gxb.local/backend/v2/internal/domain/events"
)

// waveE3Hooks is the contract table of I11A_EVENTS_WAVE_E3_V1 section 1.
var waveE3Hooks = map[int64]events.Hook{
	1007: {Kind: events.HookCampaignDropMultiplier, Scope: "elite", ItemKinds: []int64{3}, Multiplier: 2},
	1009: {Kind: events.HookCampaignDropMultiplier, Scope: "elite", ItemKinds: []int64{1, 2, 5, 6}, Multiplier: 2},
	1010: {Kind: events.HookMarchRewardMultiplier, Scope: "mana", Multiplier: 2},
	1011: {Kind: events.HookMarchRewardMultiplier, Scope: "march_coin", Multiplier: 2},
	1014: {Kind: events.HookTopFloorDailyMultiplier, Scope: "arena_coin", Multiplier: 2},
	1015: {Kind: events.HookWorkplaceSalaryMultiplier, Scope: "normal_award", Multiplier: 2},
	1016: {Kind: events.HookHeroPromotionRefundMultiplier, Scope: "hero", Multiplier: 2},
	1030: {Kind: events.HookMissionMealAllDay, Scope: "daily_meal", Multiplier: 1},
	1032: {Kind: events.HookHeroSkillDiscount, Scope: "skill_upgrade", BasisPoints: 5000},
	1078: {Kind: events.HookTrialAttemptsMultiplier, Scope: "prophecy", Multiplier: 2},
	1079: {Kind: events.HookTrialAttemptsMultiplier, Scope: "sky_city", Multiplier: 2},
	1080: {Kind: events.HookTrialAllOpen, Scope: "sky_city", Multiplier: 1},
}

var waveE3Days = map[int64]int64{1030: 7, 1032: 7}

func TestShippedWaveE3DefinitionsParse(t *testing.T) {
	for activityID, want := range waveE3Hooks {
		t.Run(fmt.Sprint(activityID), func(t *testing.T) {
			raw, err := os.ReadFile(fmt.Sprintf("../../../internal/content/events/definitions/%d.json", activityID))
			if err != nil {
				t.Fatal(err)
			}
			definition, err := events.ParseDefinition(raw)
			if err != nil {
				t.Fatal(err)
			}
			if definition.ActivityID != activityID || definition.Revision != 1 || definition.Archetype != events.ArchetypeRuleModifier {
				t.Fatalf("identity = %+v", definition)
			}
			if len(definition.Hooks) != 1 || !reflect.DeepEqual(definition.Hooks[0], want) {
				t.Fatalf("hooks = %+v, want %+v", definition.Hooks, want)
			}
			wantDays := waveE3Days[activityID]
			if wantDays == 0 {
				wantDays = 3
			}
			if definition.DefaultDays != wantDays {
				t.Fatalf("default_days = %d, want %d", definition.DefaultDays, wantDays)
			}
			if len(definition.ClientRequirements.ClientPaths) != 0 || len(definition.ClientRequirements.LazyAssets) != 0 {
				t.Fatalf("a stand-in asset must never be required: %+v", definition.ClientRequirements)
			}
		})
	}
}

func TestWaveE3HookValidation(t *testing.T) {
	valid := func(hook events.Hook) events.Definition {
		return events.Definition{ActivityID: 1, Revision: 1, Archetype: events.ArchetypeRuleModifier, Hooks: []events.Hook{hook}}
	}
	cases := []struct {
		name string
		hook events.Hook
		ok   bool
	}{
		{"march mana", events.Hook{Kind: events.HookMarchRewardMultiplier, Scope: "mana", Multiplier: 2}, true},
		{"march coin maximum", events.Hook{Kind: events.HookMarchRewardMultiplier, Scope: "march_coin", Multiplier: 100}, true},
		{"march wrong scope", events.Hook{Kind: events.HookMarchRewardMultiplier, Scope: "hero", Multiplier: 2}, false},
		{"march no-op multiplier", events.Hook{Kind: events.HookMarchRewardMultiplier, Scope: "mana", Multiplier: 1}, false},
		{"march overflow multiplier", events.Hook{Kind: events.HookMarchRewardMultiplier, Scope: "mana", Multiplier: 101}, false},

		{"topfloor", events.Hook{Kind: events.HookTopFloorDailyMultiplier, Scope: "arena_coin", Multiplier: 2}, true},
		{"topfloor wrong scope", events.Hook{Kind: events.HookTopFloorDailyMultiplier, Scope: "elite", Multiplier: 2}, false},
		{"topfloor no-op multiplier", events.Hook{Kind: events.HookTopFloorDailyMultiplier, Scope: "arena_coin", Multiplier: 0}, false},

		{"workplace", events.Hook{Kind: events.HookWorkplaceSalaryMultiplier, Scope: "normal_award", Multiplier: 2}, true},
		{"workplace wrong scope", events.Hook{Kind: events.HookWorkplaceSalaryMultiplier, Scope: "normal", Multiplier: 2}, false},
		{"workplace overflow", events.Hook{Kind: events.HookWorkplaceSalaryMultiplier, Scope: "normal_award", Multiplier: 101}, false},

		{"promotion refund", events.Hook{Kind: events.HookHeroPromotionRefundMultiplier, Scope: "hero", Multiplier: 2}, true},
		{"promotion refund wrong scope", events.Hook{Kind: events.HookHeroPromotionRefundMultiplier, Scope: "pet", Multiplier: 2}, false},
		{"promotion refund no-op", events.Hook{Kind: events.HookHeroPromotionRefundMultiplier, Scope: "hero", Multiplier: 1}, false},

		{"meal multiplier one", events.Hook{Kind: events.HookMissionMealAllDay, Scope: "daily_meal", Multiplier: 1}, true},
		{"meal multiplier absent", events.Hook{Kind: events.HookMissionMealAllDay, Scope: "daily_meal"}, true},
		{"meal wrong scope", events.Hook{Kind: events.HookMissionMealAllDay, Scope: "elite", Multiplier: 1}, false},
		{"meal multiplier two", events.Hook{Kind: events.HookMissionMealAllDay, Scope: "daily_meal", Multiplier: 2}, false},

		{"skill discount", events.Hook{Kind: events.HookHeroSkillDiscount, Scope: "skill_upgrade", BasisPoints: 5000}, true},
		{"skill discount full basis", events.Hook{Kind: events.HookHeroSkillDiscount, Scope: "skill_upgrade", BasisPoints: 10000}, true},
		{"skill discount zero", events.Hook{Kind: events.HookHeroSkillDiscount, Scope: "skill_upgrade", BasisPoints: 0}, false},
		{"skill discount overflow", events.Hook{Kind: events.HookHeroSkillDiscount, Scope: "skill_upgrade", BasisPoints: 10001}, false},
		{"skill discount wrong scope", events.Hook{Kind: events.HookHeroSkillDiscount, Scope: "hero", BasisPoints: 5000}, false},

		{"trial prophecy", events.Hook{Kind: events.HookTrialAttemptsMultiplier, Scope: "prophecy", Multiplier: 2}, true},
		{"trial sky city", events.Hook{Kind: events.HookTrialAttemptsMultiplier, Scope: "sky_city", Multiplier: 2}, true},
		{"trial wrong scope", events.Hook{Kind: events.HookTrialAttemptsMultiplier, Scope: "elite", Multiplier: 2}, false},
		{"trial no-op", events.Hook{Kind: events.HookTrialAttemptsMultiplier, Scope: "prophecy", Multiplier: 1}, false},

		{"all open", events.Hook{Kind: events.HookTrialAllOpen, Scope: "sky_city", Multiplier: 1}, true},
		{"all open absent multiplier", events.Hook{Kind: events.HookTrialAllOpen, Scope: "sky_city"}, true},
		{"all open wrong scope", events.Hook{Kind: events.HookTrialAllOpen, Scope: "prophecy", Multiplier: 1}, false},
		{"all open doubled", events.Hook{Kind: events.HookTrialAllOpen, Scope: "sky_city", Multiplier: 2}, false},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			err := valid(testCase.hook).Validate()
			if testCase.ok && err != nil {
				t.Fatalf("valid hook refused: %v", err)
			}
			if !testCase.ok && !errors.Is(err, events.ErrInvalidDefinition) {
				t.Fatalf("invalid hook must be ErrInvalidDefinition, got %v", err)
			}
		})
	}
}

func TestCurrencyCarryoverPolicyValidation(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		ok   bool
	}{
		{"omitted defaults to keep", `{"activity_id":1,"revision":1,"archetype":"DISPLAY","client_requirements":{}}`, true},
		{"explicit keep", `{"activity_id":1,"revision":1,"archetype":"DISPLAY","client_requirements":{},"currency_carryover":"KEEP"}`, true},
		{"clear with item ids", `{"activity_id":1,"revision":1,"archetype":"DISPLAY","client_requirements":{},"currency_carryover":"CLEAR","currency_item_ids":[50001692,50001693]}`, true},
		{"convert is refused", `{"activity_id":1,"revision":1,"archetype":"DISPLAY","client_requirements":{},"currency_carryover":"CONVERT"}`, false},
		{"lowercase keep is refused", `{"activity_id":1,"revision":1,"archetype":"DISPLAY","client_requirements":{},"currency_carryover":"keep"}`, false},
		{"clear needs item ids", `{"activity_id":1,"revision":1,"archetype":"DISPLAY","client_requirements":{},"currency_carryover":"CLEAR"}`, false},
		{"clear refuses a zero item id", `{"activity_id":1,"revision":1,"archetype":"DISPLAY","client_requirements":{},"currency_carryover":"CLEAR","currency_item_ids":[0]}`, false},
		{"clear refuses a duplicate item id", `{"activity_id":1,"revision":1,"archetype":"DISPLAY","client_requirements":{},"currency_carryover":"CLEAR","currency_item_ids":[50001692,50001692]}`, false},
		{"keep refuses an item list", `{"activity_id":1,"revision":1,"archetype":"DISPLAY","client_requirements":{},"currency_carryover":"KEEP","currency_item_ids":[50001692]}`, false},
		{"omitted refuses an item list", `{"activity_id":1,"revision":1,"archetype":"DISPLAY","client_requirements":{},"currency_item_ids":[50001692]}`, false},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			_, err := events.ParseDefinition([]byte(testCase.raw))
			if testCase.ok && err != nil {
				t.Fatalf("valid definition refused: %v", err)
			}
			if !testCase.ok && !errors.Is(err, events.ErrInvalidDefinition) {
				t.Fatalf("invalid definition must be ErrInvalidDefinition, got %v", err)
			}
		})
	}
}
