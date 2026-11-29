package hero

import (
	"gxb.local/backend/v2/internal/domain/character"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/domain/librarylocal"
	"testing"
	"time"
)

func fixture(kind character.HeroKind) character.Hero {
	now := time.Unix(1, 0).UTC()
	return character.Hero{RawSkills: character.NewHeroRawSkillSeed(), PlayerID: identity.PlayerID(1), PartnerID: 7, TableID: 11001, OriginTableID: 11001, Kind: kind, Star: 2, Level: 3, Exp: 4, Color: 1, CreationContentRevision: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", StateVersion: 1, CreatedAt: now, UpdatedAt: now}
}
func TestStockHeroNeutralShapesAndSpiritOmission(t *testing.T) {
	m, err := StockHero(fixture(character.SuperHero))
	if err != nil {
		t.Fatal(err)
	}
	if m["partner_type"] != int64(2) {
		t.Fatalf("partner_type=%v", m["partner_type"])
	}
	if m["star"] != int64(2) || m["lev"] != int64(3) || m["exp"] != int64(4) {
		t.Fatalf("persisted progression projection star=%v lev=%v exp=%v", m["star"], m["lev"], m["exp"])
	}
	if _, ok := m["spirit_item"]; ok {
		t.Fatal("spirit_item must be omitted")
	}
	for _, k := range []string{"equips", "fumos", "skill_ids"} {
		if got := len(m[k].([]any)); got != 6 {
			t.Fatalf("%s len=%d", k, got)
		}
	}
	if got := len(m["practice_attr"].([]any)); got != 3 {
		t.Fatal(got)
	}
	for i, v := range m["skills"].([]any) {
		if v != int64(1) {
			t.Fatalf("skills[%d]=%v, want neutral 1", i, v)
		}
	}
}

func TestStockAwardHeroCarriesRosterSeedFields(t *testing.T) {
	h := fixture(character.NormalHero)
	m, err := StockAwardHero(h)
	if err != nil {
		t.Fatal(err)
	}
	if m["house_id"] != int64(0) || m["house_table_id"] != int64(0) || m["house_comfort"] != int64(0) || m["house_expand_lev"] != int64(0) {
		t.Fatalf("dorm block %#v", m)
	}
	if m["house_equips"] != [5]int64{} {
		t.Fatalf("house_equips=%#v", m["house_equips"])
	}
	if m["favor_degree"] != int64(0) || m["is_married"] != int64(0) || m["is_board"] != int64(0) || m["board_card"] != int64(1) || m["board_model_id"] != int64(0) {
		t.Fatalf("library block %#v", m)
	}
	if m["feed_attrs"] != (librarylocal.FeedAttrs{}) || m["collect_quality_stage"] != int64(0) || m["collect_star_stage"] != int64(0) {
		t.Fatalf("library facts %#v", m)
	}
	if _, ok := m["skill_book_info"].(map[string]int64); !ok {
		t.Fatalf("skill_book_info=%#v", m["skill_book_info"])
	}
	if m["book_shelf_lev"] != int64(1) {
		t.Fatalf("book_shelf_lev=%#v", m["book_shelf_lev"])
	}
	if got, ok := m["inscript_items"].([]int64); !ok || len(got) != 0 {
		t.Fatalf("inscript_items=%#v", m["inscript_items"])
	}
	if got, ok := m["courses"].([]int64); !ok || len(got) != 0 {
		t.Fatalf("courses=%#v", m["courses"])
	}
	if m["spirit_equip"] != [6]int64{} {
		t.Fatalf("spirit_equip=%#v", m["spirit_equip"])
	}
	if items, ok := m["spirit_item"].([6]map[string]any); !ok || len(items) != 6 {
		t.Fatalf("spirit_item=%#v", m["spirit_item"])
	} else {
		for index := range items {
			if items[index] == nil || len(items[index]) != 0 {
				t.Fatalf("spirit_item[%d]=%#v", index, items[index])
			}
		}
	}
	if m["element_equips"] != [4]int64{} || m["element_levels"] != [4]int64{} {
		t.Fatalf("element block %#v", m)
	}
	if m["evo_stage"] != int64(1) || m["twice_awake_stage"] != int64(0) || m["region_arena_times"] != int64(0) {
		t.Fatalf("lifecycle block %#v", m)
	}
	if m["current_skin_id"] != int64(0) || m["illusion_skin_id"] != int64(0) {
		t.Fatalf("appearance block %#v", m)
	}
	if got, ok := m["fumo_levels"].([]any); !ok || len(got) != 6 {
		t.Fatalf("fumo_levels=%#v", m["fumo_levels"])
	}
}

func TestStockHeroDetailAddsQualifiedAppearanceAndTwiceAwake(t *testing.T) {
	h := fixture(character.NormalHero)
	expires := time.Unix(500, 0).UTC()
	stage := int64(3)
	appearance := AppearanceView{OwnerStateVersion: h.StateVersion, CurrentSkinID: 40001001, IllusionSkinID: -1,
		Skins: []QualifiedSkinView{{ModelID: 40001001}, {ModelID: 40001002, ExpiresAt: &expires}}}
	m, err := StockHeroDetail(h, &appearance, &stage)
	if err != nil {
		t.Fatal(err)
	}
	if m["current_skin_id"] != int64(40001001) || m["illusion_skin_id"] != int64(0) || m["twice_awake_stage"] != int64(3) {
		t.Fatalf("detail selectors %#v", m)
	}
	if skins := m["skin_ids"].(map[string]any); skins["40001001"] != int64(-1) || skins["40001002"] != expires.Unix() {
		t.Fatalf("skin_ids=%#v", skins)
	}
	m, err = StockHeroDetail(h, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := m["current_skin_id"]; ok {
		t.Fatal("an unqualified appearance must not be invented")
	}
	if _, ok := m["twice_awake_stage"]; ok {
		t.Fatal("an unknown twice-awake stage must not be invented")
	}
}

func TestStockRosterUsesPartnerIDMap(t *testing.T) {
	body, err := StockRoster(0, []character.Hero{fixture(character.NormalHero)})
	if err != nil {
		t.Fatal(err)
	}
	heroes, ok := body["heros"].(map[string]any)
	if !ok {
		t.Fatalf("heros shape %T", body["heros"])
	}
	if _, ok := heroes["7"]; !ok {
		t.Fatalf("partner-id key missing: %#v", heroes)
	}
}

func TestStockHeroProjectsDurableEquipmentValues(t *testing.T) {
	h := fixture(character.SuperHero)
	h.Equipment = character.HeroEquipmentSlots{0, 1, 2, 3, 0, 7}
	m, err := StockHero(h)
	if err != nil {
		t.Fatal(err)
	}
	got := m["equips"].([]any)
	want := []any{int64(0), int64(1), int64(2), int64(3), int64(0), int64(7)}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("equips[%d]=%v want=%v", i, got[i], want[i])
		}
	}
}

func TestStockHeroProjectsDurableFumoValues(t *testing.T) {
	h := fixture(character.NormalHero)
	h.Fumo = character.HeroFumoSlots{0, 20, 160, 1120, 1680, 3210}
	m, err := StockHero(h)
	if err != nil {
		t.Fatal(err)
	}
	got := m["fumos"].([]any)
	want := []any{int64(0), int64(20), int64(160), int64(1120), int64(1680), int64(3210)}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("fumos[%d]=%v want=%v", i, got[i], want[i])
		}
	}
	if _, ok := m["fumo_levels"]; ok {
		t.Fatal("general reload must not invent durable fumo_levels authority")
	}
}

func TestStockRosterViewProjectsSixDerivedFumoLevelsForNormalHeroOnly(t *testing.T) {
	normal := fixture(character.NormalHero)
	normal.PartnerID = 7
	super := fixture(character.SuperHero)
	super.PartnerID = 8
	body, err := StockRosterView(0, []RosterHeroView{{Hero: normal, FumoLevels: character.HeroFumoSlots{0, 1, 2, 3, 4, 5}, Appearance: AppearanceView{OwnerStateVersion: normal.StateVersion, CurrentSkinID: normal.CurrentSkinID, IllusionSkinID: normal.IllusionSkinID}}, {Hero: super, Appearance: AppearanceView{OwnerStateVersion: super.StateVersion, CurrentSkinID: super.CurrentSkinID, IllusionSkinID: super.IllusionSkinID}}})
	if err != nil {
		t.Fatal(err)
	}
	rows := body["heros"].(map[string]any)
	n := rows["7"].(map[string]any)
	got, ok := n["fumo_levels"].([]any)
	if !ok || len(got) != 6 {
		t.Fatalf("fumo_levels=%#v", n["fumo_levels"])
	}
	for i, want := range []any{int64(0), int64(1), int64(2), int64(3), int64(4), int64(5)} {
		if got[i] != want {
			t.Fatalf("level[%d]=%v want=%v", i, got[i], want)
		}
	}
	if _, ok := rows["8"].(map[string]any)["fumo_levels"]; ok {
		t.Fatal("SuperHero must not project Normal-Hero fumo_levels")
	}
}

func TestStockRosterViewProjectsEmptyLIVEAsStockSafeEmptyStrings(t *testing.T) {
	h := fixture(character.NormalHero)
	body, err := StockRosterView(0, []RosterHeroView{{Hero: h, FumoLevels: character.HeroFumoSlots{}, Appearance: AppearanceView{OwnerStateVersion: h.StateVersion, CurrentSkinID: h.CurrentSkinID, IllusionSkinID: h.IllusionSkinID}}})
	if err != nil {
		t.Fatal(err)
	}
	wire := body["heros"].(map[string]any)["7"].(map[string]any)
	if wire["unlocked_dynamic_card"] != "" || wire["dynamic_card_state"] != "" {
		t.Fatalf("empty LIVE wire=%#v/%#v", wire["unlocked_dynamic_card"], wire["dynamic_card_state"])
	}
}

func TestStockRosterViewProjectsQualifiedAppearanceWire(t *testing.T) {
	h := fixture(character.NormalHero)
	h.CurrentSkinID = 40001001
	h.IllusionSkinID = -1
	expires := time.Unix(500, 0).UTC()
	appearance := AppearanceView{
		OwnerStateVersion: h.StateVersion,
		CurrentSkinID:     h.CurrentSkinID,
		IllusionSkinID:    h.IllusionSkinID,
		Skins:             []QualifiedSkinView{{ModelID: 40001001}, {ModelID: 40001002, ExpiresAt: &expires}},
		LIVE:              []QualifiedLIVEView{{ModelID: 40001003, IsShow: true}, {ModelID: 40001004, IsShow: false}},
	}
	body, err := StockRosterView(0, []RosterHeroView{{Hero: h, FumoLevels: character.HeroFumoSlots{}, Appearance: appearance}})
	if err != nil {
		t.Fatal(err)
	}
	wire := body["heros"].(map[string]any)["7"].(map[string]any)
	if wire["current_skin_id"] != int64(40001001) || wire["illusion_skin_id"] != int64(0) {
		t.Fatalf("selectors=%#v/%#v", wire["current_skin_id"], wire["illusion_skin_id"])
	}
	skins := wire["skin_ids"].(map[string]any)
	if skins["40001001"] != int64(-1) || skins["40001002"] != int64(500) {
		t.Fatalf("skin_ids=%#v", skins)
	}
	if wire["unlocked_dynamic_card"] != "40001003|40001004" || wire["dynamic_card_state"] != "1|0" {
		t.Fatalf("LIVE wire=%#v/%#v", wire["unlocked_dynamic_card"], wire["dynamic_card_state"])
	}
}

func TestStockRosterViewMapsDefaultIllusionSkinByAwakening(t *testing.T) {
	for _, testCase := range []struct {
		name   string
		table  int64
		origin int64
		want   int64
	}{
		{"normal", 11001, 11001, 0},
		{"awakened", 11002, 11001, 1},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			h := fixture(character.NormalHero)
			h.TableID, h.OriginTableID = testCase.table, testCase.origin
			appearance := AppearanceView{OwnerStateVersion: h.StateVersion, CurrentSkinID: 0, IllusionSkinID: -1}
			body, err := StockRosterView(0, []RosterHeroView{{Hero: h, FumoLevels: character.HeroFumoSlots{}, Appearance: appearance}})
			if err != nil {
				t.Fatal(err)
			}
			if got := body["heros"].(map[string]any)["7"].(map[string]any)["illusion_skin_id"]; got != testCase.want {
				t.Fatalf("illusion_skin_id=%v want %v", got, testCase.want)
			}
		})
	}
}
