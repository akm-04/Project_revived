package combat

import (
	"os"
	"testing"

	"gxb.local/backend/v2/internal/adapters/combatresolver"
	d "gxb.local/backend/v2/internal/domain/combat"
)

// fixtureModeKey is the test-only event registration the route status and bench
// tests switch: it proves a runtime row reaches the operator surface without a
// combat edit (EVENT_BATTLE_BRIDGE_V1 section 5 item 5).
const fixtureModeKey d.ModeKey = "EVT_9999_ROUTE_FIXTURE"

var fixtureModeRow = d.ModeRegistration{
	Key: fixtureModeKey, Family: "EVT_9999_ROUTE_FIXTURE", DisplayName: "Route Fixture",
	Source: "event:9999", Trust: d.ServerReport, OnChoiceChange: d.ChoiceReplaysFrozen,
	Replay: d.ReplaySpec{Response: d.ReplayStoredReport}, Producer: d.ProducerProfileID,
	ClientCapable: true,
}

// TestMain registers the fixture row then freezes, exactly as composition does
// after an event family registers its modes.
func TestMain(m *testing.M) {
	if err := d.RegisterModes(fixtureModeRow); err != nil {
		panic(err)
	}
	if err := d.FreezeModes(combatresolver.RegisteredTransformIDs()); err != nil {
		panic(err)
	}
	os.Exit(m.Run())
}

func fixtureRegisteredModes() int {
	return len(d.RegisteredModeKeys())
}
