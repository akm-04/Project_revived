package events_test

import (
	"testing"

	"gxb.local/backend/v2/internal/domain/events"
)

func TestMinigameDefinitionNeedsBuiltChild(t *testing.T) {
	built := events.Definition{ActivityID: 1083, Revision: 1, Archetype: events.ArchetypeMinigame}
	if err := built.Validate(); err != nil {
		t.Fatalf("built MINIGAME refused: %v", err)
	}
	other := events.Definition{ActivityID: 1084, Revision: 1, Archetype: events.ArchetypeMinigame}
	if err := other.Validate(); err == nil {
		t.Fatal("MINIGAME without a built child accepted")
	}
	withHook := events.Definition{ActivityID: 1083, Revision: 1, Archetype: events.ArchetypeMinigame, Hooks: []events.Hook{{Kind: events.HookCampaignDropMultiplier, Scope: "normal", ItemKinds: []int64{1}, Multiplier: 2}}}
	if err := withHook.Validate(); err == nil {
		t.Fatal("MINIGAME with hooks accepted")
	}
}
