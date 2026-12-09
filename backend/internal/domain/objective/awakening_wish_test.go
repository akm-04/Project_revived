package objective

import (
	"encoding/json"
	"os"
	"slices"
	"testing"
)

const (
	wishBottleItem       = 50005037
	ordinaryWishMission  = 1001001
	ordinaryWishMaterial = 50001019
)

var sourceWishExcludedItems = []int64{50001321, 50001397, 50001411, 50001524, 50001526, 50001665, 50001978, 50002024, 50002022, 50002008, 50002082}

var sourceWishExcludedMissions = []int64{1041001, 1144001, 1122001, 1158001, 1157001, 1200001, 1260001, 1262001, 1232001, 1041003, 1144003, 1122003, 1158003, 1157003, 1200003, 1260002, 1262002, 1232002, 1242001, 1242002, 1258001, 1258002}

func loadBuiltinAwakeCatalog(t *testing.T) AwakeCatalog {
	t.Helper()
	raw, err := os.ReadFile("../../content/builtin/generated/objective_catalog.json")
	if err != nil {
		t.Fatal(err)
	}
	var catalog struct {
		Awakening AwakeCatalog `json:"awakening"`
	}
	if err = json.Unmarshal(raw, &catalog); err != nil {
		t.Fatal(err)
	}
	if err = catalog.Awakening.Validate(); err != nil {
		t.Fatal(err)
	}
	return catalog.Awakening
}

func TestAwakeningWishSourceCatalogPinsBlacklists(t *testing.T) {
	c := loadBuiltinAwakeCatalog(t)
	if c.WishItem != wishBottleItem {
		t.Fatalf("wish item = %d, want %d", c.WishItem, wishBottleItem)
	}
	if !slices.Equal(c.WishExcludedItems, sourceWishExcludedItems) {
		t.Fatalf("wish excluded items = %v, want %v", c.WishExcludedItems, sourceWishExcludedItems)
	}
	if !slices.Equal(c.WishExcludedMissions, sourceWishExcludedMissions) {
		t.Fatalf("wish excluded missions = %v, want %v", c.WishExcludedMissions, sourceWishExcludedMissions)
	}

	excludedItems := map[int64]bool{}
	for _, item := range c.WishExcludedItems {
		excludedItems[item] = true
	}
	excludedMissions := map[int64]bool{}
	for _, mission := range c.WishExcludedMissions {
		excludedMissions[mission] = true
	}
	stageOne, stageTwo := 0, 0
	for _, mission := range c.WishExcludedMissions {
		definition, ok := c.Definition(mission)
		if !ok {
			t.Fatalf("excluded mission %d is not a definition", mission)
		}
		if definition.Type != 1 {
			t.Fatalf("excluded mission %d has type %d", mission, definition.Type)
		}
		switch definition.Stage {
		case 1:
			stageOne++
			if !excludedItems[definition.Material] {
				t.Fatalf("stage-1 mission %d material %d is not excluded", mission, definition.Material)
			}
		case 2:
			stageTwo++
			if definition.Material != 0 {
				t.Fatalf("stage-2 mission %d material = %d, want 0", mission, definition.Material)
			}
		default:
			t.Fatalf("excluded mission %d has stage %d", mission, definition.Stage)
		}
	}
	if stageOne != 11 || stageTwo != 11 {
		t.Fatalf("excluded mission stages = %d stage 1, %d stage 2, want 11 and 11", stageOne, stageTwo)
	}

	uses := map[int64]int{}
	for _, definition := range c.Definitions {
		if !excludedItems[definition.Material] {
			continue
		}
		uses[definition.Material]++
		if !excludedMissions[definition.ID] {
			t.Fatalf("definition %d uses excluded material %d outside the mission blacklist", definition.ID, definition.Material)
		}
	}
	for _, item := range c.WishExcludedItems {
		if uses[item] != 1 {
			t.Fatalf("excluded material %d is used by %d definitions, want 1", item, uses[item])
		}
	}
}

func TestAwakeCatalogWishAllowedTable(t *testing.T) {
	c := loadBuiltinAwakeCatalog(t)
	if !c.WishAllowed(AwakeDefinition{ID: ordinaryWishMission, Type: 1, Stage: 1, Material: ordinaryWishMaterial}) {
		t.Fatal("ordinary wish definition is not allowed")
	}
	ordinary, ok := c.Definition(ordinaryWishMission)
	if !ok || ordinary.Material != ordinaryWishMaterial {
		t.Fatalf("ordinary definition %+v present=%v", ordinary, ok)
	}
	for _, item := range c.WishExcludedItems {
		for _, definition := range c.Definitions {
			if definition.Material == item && c.WishAllowed(definition) {
				t.Fatalf("excluded material %d allowed through definition %d", item, definition.ID)
			}
		}
	}
	for _, mission := range c.WishExcludedMissions {
		definition, ok := c.Definition(mission)
		if !ok {
			t.Fatalf("excluded mission %d is not a definition", mission)
		}
		if c.WishAllowed(definition) {
			t.Fatalf("excluded mission %d allowed", mission)
		}
	}

	table := []struct {
		name       string
		definition AwakeDefinition
		want       bool
	}{
		{"ordinary", AwakeDefinition{ID: ordinaryWishMission, Type: 1, Stage: 1, Material: ordinaryWishMaterial}, true},
		{"stage two", AwakeDefinition{ID: 1001003, Type: 1, Stage: 2, Material: ordinaryWishMaterial}, false},
		{"blood", AwakeDefinition{ID: 2001001, Type: 2, Stage: 1, Material: ordinaryWishMaterial}, false},
		{"pet", AwakeDefinition{ID: 3001001, Type: 3, Stage: 1, Material: ordinaryWishMaterial}, false},
		{"no material", AwakeDefinition{ID: 1001002, Type: 1, Stage: 1}, false},
		{"excluded item", AwakeDefinition{ID: 1001004, Type: 1, Stage: 1, Material: 50001321}, false},
		{"excluded mission", AwakeDefinition{ID: 1041001, Type: 1, Stage: 1, Material: ordinaryWishMaterial}, false},
	}
	policy := AwakeCatalog{WishExcludedItems: []int64{50001321}, WishExcludedMissions: []int64{1041001}}
	for _, testCase := range table {
		t.Run(testCase.name, func(t *testing.T) {
			if got := policy.WishAllowed(testCase.definition); got != testCase.want {
				t.Fatalf("WishAllowed(%+v) = %v, want %v", testCase.definition, got, testCase.want)
			}
		})
	}
}
