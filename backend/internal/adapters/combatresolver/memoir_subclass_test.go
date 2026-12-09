package combatresolver

import (
	"strings"
	"testing"

	"gxb.local/backend/v2/internal/content/combatcorpus"
	"gxb.local/backend/v2/internal/domain/combat"
)

// Liru_Awaken subclasses Liru through requireFighter, so a transform that
// replaced the factory with a ctor-less wrapper broke it (bench 2026-12-05).
func TestMemoirTransformKeepsSubclassedFightersAndLeavesTheVMClean(t *testing.T) {
	corpus, err := combatcorpus.Load()
	if err != nil {
		t.Fatal(err)
	}
	memoir := templateSnapshot(t, []combat.Actor{TemplateHero(t, 11001013, 5, 100, 2)}, []combat.Actor{TemplateHero(t, 10001002, 3, 20, 2)})
	memoir.Battle.CampaignType = 53
	memoir.Battle.Context = &combat.BattleContext{Transform: "MEMOIR_CARRY_V1"}
	if _, err = Resolve(corpus, memoir, [32]byte{1}); err != nil {
		t.Fatal("awakened subclass under Memoir:", err)
	}
	plain := templateSnapshot(t, []combat.Actor{TemplateHero(t, 10001001, 3, 20, 2)}, []combat.Actor{TemplateHero(t, 10001002, 3, 20, 2)})
	runner, err := NewPreparedRunner(corpus)
	if err != nil {
		t.Fatal(err)
	}
	defer runner.Close()
	for _, snapshot := range []combat.Snapshot{memoir, memoir, plain} {
		prepared, err := PrepareInput(snapshot)
		if err != nil {
			t.Fatal(err)
		}
		result, err := runner.Resolve(prepared.Canonical, [6]uint32{1, 2, 3, 4, 5, 6})
		if err != nil {
			t.Fatal("reused VM:", err)
		}
		if snapshot.Battle.Context == nil && strings.Contains(string(result.Report), "memoir_final_status") {
			t.Fatal("Memoir decoration leaked into a later battle on the same VM")
		}
	}
}
