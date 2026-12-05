package i5

import (
	"context"
	"encoding/json"
	"os"
	"testing"
	"time"

	"gxb.local/backend/v2/internal/domain/objective"
	"gxb.local/backend/v2/internal/foundation/policy"
)

func catalogMissionDefinition(t *testing.T, id int64) objective.MissionDefinition {
	t.Helper()
	raw, err := os.ReadFile("../../content/builtin/generated/objective_catalog.json")
	if err != nil {
		t.Fatal(err)
	}
	var catalog struct {
		Definitions []objective.MissionDefinition `json:"definitions"`
	}
	if err = json.Unmarshal(raw, &catalog); err != nil {
		t.Fatal(err)
	}
	for _, definition := range catalog.Definitions {
		if definition.ObjectiveID == id {
			return definition
		}
	}
	t.Fatalf("mission %d missing from the shipped catalog", id)
	return objective.MissionDefinition{}
}

// N-03a/N-03b: MID58 FeedFumo and MID787 Feed now emit their fact, so the
// shipped daily rows 10008/10026 must leave the I9-11 deferral.
func TestPetFeedAndEquipmentEnchantDailyMissionsAreActive(t *testing.T) {
	materializer := MissionMaterializer{}
	cases := map[int64]string{10008: "EQUIPMENT_ENCHANTED", 10026: "PET_FED"}
	for id, kind := range cases {
		definition := catalogMissionDefinition(t, id)
		if definition.AcceptedFactKind != kind || definition.Strategy != "COMMITTED_DELTA" || definition.Target != 1 || definition.GenerationKind != "DAY" {
			t.Fatalf("mission %d catalog drift: %+v", id, definition)
		}
		if definition.Presentation.Hidden {
			t.Fatalf("mission %d must stay visible to players", id)
		}
		if !materializer.bindingAvailable(definition) {
			t.Fatalf("mission %d (%s) still excluded from active bindings", id, kind)
		}
	}
	if definition := catalogMissionDefinition(t, 10008); definition.Huoyue != 5 || definition.Presentation.BattlepassScore != 5 {
		t.Fatalf("mission 10008 activity weights drift: %+v", definition)
	}
}

// One producer fact completes the target-1 daily row, and the resulting row is
// exactly what MID161 accepts.
func TestPetFedFactCompletesMission10026Once(t *testing.T) {
	at := time.Unix(2000, 0).UTC()
	definition := catalogMissionDefinition(t, 10026)
	core, err := definition.Definition()
	if err != nil {
		t.Fatal(err)
	}
	actor := testActor(t)
	svc := Service{Store: &testStore{}, Receipts: newMemoryReceipts()}
	source := testOperation(212)
	refs, err := policy.NewSet(policy.Ref{Name: contentPolicyRefName, Version: testContentRevisionA})
	if err != nil {
		t.Fatal(err)
	}
	source.Policies = refs
	instance := objective.Instance{PlayerID: actor.PlayerID, ProgramID: definition.ProgramID, ObjectiveID: definition.ObjectiveID, GenerationID: "daily:test", DefinitionRevision: definition.DefinitionRevision, ContentRevision: testContentRevisionA, ClaimState: objective.Unclaimed, StateVersion: 1}
	bound := ObjectiveDefinition{Family: definition.Family, Definition: core, Reward: definition.Reward, Huoyue: definition.Huoyue}
	fact := objective.Fact{PlayerID: actor.PlayerID, SourceDomain: "character-pet", SourceBusinessKey: "feed-1", Kind: "PET_FED", Delta: 1}
	next, changed, err := svc.applyMissionFactTx(context.Background(), &testTx{}, bound, instance, fact, source, at)
	if err != nil || !changed || next.Progress != 1 || next.CompletedAt == nil {
		t.Fatalf("PET_FED fact did not complete 10026: %+v changed=%v err=%v", next, changed, err)
	}
	claimed, err := objective.Claim(next, at)
	if err != nil {
		t.Fatalf("10026 is not claimable after the feed: %v", err)
	}
	if again, err := objective.Claim(claimed, at); err != nil || again.StateVersion != claimed.StateVersion || again.ClaimState != objective.Claimed {
		t.Fatalf("10026 claim replayed as a second settlement: %+v %v", again, err)
	}
	if _, changed, err := svc.applyMissionFactTx(context.Background(), &testTx{}, bound, next, fact, source, at); err != nil || changed {
		t.Fatalf("fact replay moved a completed row: changed=%v err=%v", changed, err)
	}
}
