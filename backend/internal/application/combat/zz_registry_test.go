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

// fixtureExcludedModeKey is the runtime row with the bench exclusion the event
// registry derives for ZHUGE_ENEMY; it keeps the excluded and owner-scoped
// checks on a row that does not depend on a built-in event mode.
const fixtureExcludedModeKey d.ModeKey = "EVT_9999_BENCH_EXCLUDED"

var fixtureExcludedModeRow = d.ModeRegistration{
	Key: fixtureExcludedModeKey, Family: "EVT_9999_BENCH_EXCLUDED", DisplayName: "Bench Excluded Fixture",
	Source: "event:9999", Trust: d.ServerReport, OnChoiceChange: d.ChoiceReplaysFrozen,
	Replay: d.ReplaySpec{Response: d.ReplayStoredReport}, Producer: d.ProducerProfileID,
	Bench: d.BenchPolicy{Excluded: true, OwnerScoped: true, Reason: "fixture keeps the excluded bench path"},
}

// TestMain registers the fixture rows then freezes, exactly as composition does
// after an event family registers its modes.
func TestMain(m *testing.M) {
	if err := d.RegisterModes(fixtureModeRow, fixtureExcludedModeRow); err != nil {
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
