package petgift

import (
	"testing"

	"gxb.local/backend/v2/internal/domain/grant"
	"gxb.local/backend/v2/internal/foundation/eventpetgift"
)

func planCatalog() eventpetgift.Catalog {
	return eventpetgift.Catalog{DropGroups: []eventpetgift.DropGroup{{GroupID: eventpetgift.GroupPetEssence,
		Entries: []eventpetgift.Drop{{ItemID: 90001001, ItemNum: 10, Rate: 5000}, {ItemID: 90001012, ItemNum: 10, Rate: 5000}}}}}
}

func TestRewardPlanFixedAndMana(t *testing.T) {
	fixed := eventpetgift.Row{ID: 3, Items: []eventpetgift.Item{{ItemID: 50001174, ItemNum: 10}}}
	lines, awards, err := rewardPlan(planCatalog(), fixed, "operation-1")
	if err != nil || len(lines) != 1 || len(awards) != 1 {
		t.Fatalf("fixed = %v %v %v", lines, awards, err)
	}
	if lines[0].Kind != grant.StackItem || lines[0].ItemID != 50001174 || lines[0].Amount != 10 {
		t.Fatalf("fixed line = %#v", lines[0])
	}
	if awards[0]["table_id"] != int64(50001174) || awards[0]["item_num"] != int64(10) {
		t.Fatalf("fixed award = %#v", awards[0])
	}

	mana := eventpetgift.Row{ID: 4, Mana: 2880000}
	lines, awards, err = rewardPlan(planCatalog(), mana, "operation-1")
	if err != nil || len(lines) != 1 || len(awards) != 1 {
		t.Fatalf("mana = %v %v %v", lines, awards, err)
	}
	if lines[0].Kind != grant.ScalarCurrency || lines[0].ResourceKey != "mana" || lines[0].Amount != 2880000 {
		t.Fatalf("mana line = %#v", lines[0])
	}
	if awards[0]["table_id"] != int64(-1) || awards[0]["mana"] != int64(2880000) {
		t.Fatalf("mana award = %#v", awards[0])
	}
}

func TestRewardPlanDrawIsOperationBound(t *testing.T) {
	row := eventpetgift.Row{ID: 1, DropGroupID: eventpetgift.GroupPetEssence}
	lines, awards, err := rewardPlan(planCatalog(), row, "operation-a")
	if err != nil || len(lines) != 1 || len(awards) != 1 {
		t.Fatalf("draw = %v %v %v", lines, awards, err)
	}
	if lines[0].Kind != grant.StackItem || lines[0].Amount != 10 {
		t.Fatalf("draw line = %#v", lines[0])
	}
	againLines, againAwards, err := rewardPlan(planCatalog(), row, "operation-a")
	if err != nil {
		t.Fatal(err)
	}
	if lines[0].ItemID != againLines[0].ItemID || awards[0]["table_id"] != againAwards[0]["table_id"] {
		t.Fatalf("draw re-rolled: %#v vs %#v", lines[0], againLines[0])
	}
	if _, _, err := rewardPlan(planCatalog(), row, ""); err == nil {
		t.Fatal("empty operation id accepted")
	}
}
