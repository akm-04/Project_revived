package events_test

import (
	"testing"

	"gxb.local/backend/v2/internal/domain/events"
)

// TestMinigameDefinitionKeepsShapeRules is EA-17 section 4: the domain owns the
// shape, while "has a built owner" moved to the application module list.
func TestMinigameDefinitionKeepsShapeRules(t *testing.T) {
	built := events.Definition{ActivityID: 1083, Revision: 1, Archetype: events.ArchetypeMinigame}
	if err := built.Validate(); err != nil {
		t.Fatalf("built MINIGAME refused: %v", err)
	}
	other := events.Definition{ActivityID: 1084, Revision: 1, Archetype: events.ArchetypeMinigame}
	if err := other.Validate(); err != nil {
		t.Fatalf("the built-owner rule belongs to the application now: %v", err)
	}
	withHook := events.Definition{ActivityID: 1083, Revision: 1, Archetype: events.ArchetypeMinigame, Hooks: []events.Hook{{Kind: events.HookCampaignDropMultiplier, Scope: "normal", ItemKinds: []int64{1}, Multiplier: 2}}}
	if err := withHook.Validate(); err == nil {
		t.Fatal("MINIGAME with hooks accepted")
	}
	withTier := events.Definition{ActivityID: 1083, Revision: 1, Archetype: events.ArchetypeMinigame, Tiers: []events.Tier{{ID: 1, Requirement: events.Requirement{Kind: events.RequirementPlayerLevel}, Choices: []events.Choice{{Lines: []events.RewardLine{{Kind: events.RewardKindItem, ItemID: 1, Amount: 1}}}}}}}
	if err := withTier.Validate(); err == nil {
		t.Fatal("MINIGAME with tiers accepted")
	}
}
