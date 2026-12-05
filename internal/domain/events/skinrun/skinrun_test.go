package skinrun

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"

	"gxb.local/backend/v2/internal/domain/events/academymarket"
	"gxb.local/backend/v2/internal/foundation/eventwavee5"
)

const (
	snowElfSkin   int64 = 50001950
	manjusakaSkin int64 = 50001529
	topAtkPack    int64 = 50009443
	topDefPack    int64 = 50009445
)

func testArtProbe(role string, width, height int) ArtProbe {
	sum := sha256.Sum256([]byte("art:" + role))
	return ArtProbe{Role: role, SHA256: hex.EncodeToString(sum[:]), Width: width, Height: height, Decoded: true}
}

func snowElfEnvironment() Environment {
	return Environment{
		Items: map[int64]ItemFacts{
			snowElfSkin:   {ID: snowElfSkin, Name: "Snow Elf", SubType: SkinItemSubType, Exists: true},
			manjusakaSkin: {ID: manjusakaSkin, Name: "Manjusaka", SubType: SkinItemSubType, Exists: true},
			topAtkPack:    {ID: topAtkPack, Name: "TOP Atk Pack A", SubType: 0, Exists: true},
			topDefPack:    {ID: topDefPack, Name: "TOP Def Pack A", SubType: 0, Exists: true},
		},
		Art: map[string]ArtProbe{
			RoleBackground:  testArtProbe(RoleBackground, 1280, 720),
			RoleLeft:        testArtProbe(RoleLeft, 832, 661),
			RoleRight:       testArtProbe(RoleRight, 832, 661),
			RoleTab:         testArtProbe(RoleTab, 199, 104),
			RoleSelectedTab: testArtProbe(RoleSelectedTab, 229, 125),
		},
	}
}

func loadSnowElf(t *testing.T) (Definition, Environment) {
	t.Helper()
	raw, err := os.ReadFile("testdata/snow_elf_run.json")
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	definition, err := ParseDefinition(raw)
	if err != nil {
		t.Fatalf("parse fixture: %v", err)
	}
	environment := snowElfEnvironment()
	return ResolveArt(Defaults(definition, environment), environment), environment
}

func TestSnowElfRunCompiles(t *testing.T) {
	definition, environment := loadSnowElf(t)
	compiled, err := Compile(definition, environment)
	if err != nil {
		t.Fatalf("compile: %v", err)
	}
	rows := compiled.Catalogue.Rows
	if len(rows) != 3 {
		t.Fatalf("catalogue rows = %d", len(rows))
	}
	want := []struct {
		name    string
		consume int64
		items   []int64
	}{
		{"Snow Elf", 9388, []int64{snowElfSkin, topAtkPack}},
		{"Bundle", 15820, []int64{snowElfSkin, topAtkPack, manjusakaSkin, topDefPack}},
		{"Manjusaka", 10388, []int64{manjusakaSkin, topDefPack}},
	}
	for index, expected := range want {
		row := rows[index]
		if row.ID != int64(index+1) || row.Name != expected.name || row.Consume != expected.consume {
			t.Fatalf("row %d = %+v, want %s at %d", index+1, row, expected.name, expected.consume)
		}
		if len(row.Items) != len(expected.items) {
			t.Fatalf("row %d items = %v", row.ID, row.Items)
		}
		for itemIndex, itemID := range expected.items {
			if row.Items[itemIndex].ItemID != itemID || row.Items[itemIndex].ItemNum != 1 {
				t.Fatalf("row %d item %d = %+v, want %d x1", row.ID, itemIndex, row.Items[itemIndex], itemID)
			}
		}
	}
	if definition.Labels.Left != "Snow Elf" || definition.Labels.Mid != TemplateStockMIDLabel() || definition.Labels.Right != "Manjusaka" {
		t.Fatalf("labels = %+v", definition.Labels)
	}
	if len(compiled.Patches) != 6 {
		t.Fatalf("patches = %d, want 6", len(compiled.Patches))
	}
	if !strings.HasPrefix(string(compiled.ClientTable), "\uFEFF") {
		t.Fatal("the client table has no BOM")
	}
	if !strings.Contains(string(compiled.ClientTable), "\"Snow Elf\"") || !strings.Contains(string(compiled.ClientTable), "\"15820\"") {
		t.Fatal("the client table does not carry the run rows")
	}
}

// TemplateStockMIDLabel exposes the template's bundle label for the acceptance
// test without duplicating the literal.
func TemplateStockMIDLabel() string {
	template, _ := TemplateOf(TemplateSkinConsumePair)
	return template.StockMIDLabel
}

func TestSnowElfClientTableRoundTrips(t *testing.T) {
	definition, environment := loadSnowElf(t)
	compiled, err := Compile(definition, environment)
	if err != nil {
		t.Fatalf("compile: %v", err)
	}
	parsed, err := ParseClientTable(compiled.ClientTable)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if len(parsed.Rows) != 3 {
		t.Fatalf("parsed rows = %d", len(parsed.Rows))
	}
	expected := [][]string{
		{"1", "Snow Elf", "9388", "2", "99990011", "0"},
		{"2", "Bundle", "15820", "1|3", "99990012", "0"},
		{"3", "Manjusaka", "10388", "2", "99990013", "0"},
	}
	for index, row := range parsed.Rows {
		if strings.Join(row, "|") != strings.Join(expected[index], "|") {
			t.Fatalf("row %d = %v, want %v", index, row, expected[index])
		}
	}
}

func TestCompileRefusesEachRule(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*Definition, *Environment)
		code   string
		rule   error
	}{
		{"unknown template", func(def *Definition, _ *Environment) { def.Template = "skin_charge_pair" }, "RUN_TEMPLATE_UNKNOWN", ErrTemplate},
		{"wrong row order", func(def *Definition, _ *Environment) { def.Rows[0], def.Rows[1] = def.Rows[1], def.Rows[0] }, "RUN_ROW_IDS", ErrRowIDs},
		{"zero consume", func(def *Definition, _ *Environment) { def.Rows[0].Consume = 0 }, "RUN_ROW_PRICE", ErrRowIDs},
		{"negative vip", func(def *Definition, _ *Environment) { def.Rows[0].VIPLimit = -1 }, "RUN_ROW_VIP", ErrRowIDs},
		{"skin item is not a skin", func(def *Definition, _ *Environment) { def.Rows[0].SkinItemID = topAtkPack }, "RUN_SKIN_ITEM", ErrSkinItem},
		{"bundle carries a skin item", func(def *Definition, _ *Environment) { def.Rows[1].SkinItemID = snowElfSkin }, "RUN_SKIN_ITEM", ErrSkinItem},
		{"same skins", func(def *Definition, _ *Environment) { def.Rows[2].SkinItemID = snowElfSkin }, "RUN_SKIN_PAIR", ErrSkinPair},
		{"unknown gift", func(def *Definition, env *Environment) {
			def.Rows[0].GiftItems = append(def.Rows[0].GiftItems, GiftItem{ItemID: 1, Num: 1})
		}, "RUN_GIFT_ITEM", ErrGiftItem},
		{"duplicate gift line", func(def *Definition, _ *Environment) {
			def.Rows[0].GiftItems[1] = def.Rows[0].GiftItems[0]
		}, "RUN_GIFT_ITEM", ErrGiftItem},
		{"bundle gift not the union", func(def *Definition, _ *Environment) { def.Rows[1].GiftItems = def.Rows[1].GiftItems[:2] }, "RUN_BUNDLE_GIFT", ErrBundleGift},
		{"empty name", func(def *Definition, _ *Environment) { def.Name = "" }, "RUN_NAME", ErrName},
		{"long name", func(def *Definition, _ *Environment) { def.Name = strings.Repeat("a", MaxNameRunes+1) }, "RUN_NAME", ErrName},
		{"empty label", func(def *Definition, _ *Environment) { def.Labels.Mid = "" }, "RUN_LABEL", ErrName},
		{"art with both kinds", func(def *Definition, _ *Environment) { def.Art.Left.Path = "windows/activities/1149/1149.png" }, "RUN_ART", ErrArt},
		{"art wrong size", func(def *Definition, env *Environment) {
			probe := env.Art[RoleLeft]
			probe.Width = 800
			env.Art[RoleLeft] = probe
			def.Art.Left.Width = 800
			def.Art.Left.SHA256 = probe.SHA256
		}, "RUN_ART", ErrArt},
		{"art probe missing", func(def *Definition, env *Environment) { delete(env.Art, RoleTab) }, "RUN_ART", ErrArt},
		{"art probe undecoded", func(def *Definition, env *Environment) {
			probe := env.Art[RoleRight]
			probe.Decoded = false
			env.Art[RoleRight] = probe
		}, "RUN_ART", ErrArt},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			definition, environment := loadSnowElf(t)
			testCase.mutate(&definition, &environment)
			definition = ResolveArt(definition, environment)
			_, err := Compile(definition, environment)
			if err == nil {
				t.Fatal("compile accepted an invalid run")
			}
			var refusal *Refusal
			if !errors.As(err, &refusal) {
				t.Fatalf("error %v is not a named refusal", err)
			}
			if refusal.Code != testCase.code {
				t.Fatalf("code = %s, want %s (%v)", refusal.Code, testCase.code, err)
			}
			if !errors.Is(err, testCase.rule) {
				t.Fatalf("error %v does not wrap %v", err, testCase.rule)
			}
		})
	}
}

func TestDefaultsFillRuleThreeValues(t *testing.T) {
	raw, err := os.ReadFile("testdata/snow_elf_run.json")
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	definition, err := ParseDefinition(raw)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	for index := range definition.Rows {
		definition.Rows[index].Name = ""
	}
	definition.Labels = Labels{}
	definition.Art.Background = ArtRef{}
	environment := snowElfEnvironment()
	filled := Defaults(definition, environment)
	if filled.Rows[0].Name != "Snow Elf" || filled.Rows[1].Name != "Bundle" || filled.Rows[2].Name != "Manjusaka" {
		t.Fatalf("row names = %q %q %q", filled.Rows[0].Name, filled.Rows[1].Name, filled.Rows[2].Name)
	}
	if filled.Labels.Left != "Snow Elf" || filled.Labels.Mid != "Bundle" || filled.Labels.Right != "Manjusaka" {
		t.Fatalf("labels = %+v", filled.Labels)
	}
	if filled.Art.Background.Path != "windows/activities/1149/1149_bg.png" {
		t.Fatalf("background = %+v", filled.Art.Background)
	}
}

func TestGiftAnchorsAreTheStockRows(t *testing.T) {
	template, err := TemplateOf(TemplateSkinConsumePair)
	if err != nil {
		t.Fatalf("template: %v", err)
	}
	anchor := string(renderGiftRow(template, 99990011, template.StockGiftRows[99990011].Description, stockGiftItems(template.StockGiftRows[99990011])))
	want := "\t\t{\n" +
		"\t\t\t\"99990011\",\n" +
		"\t\t\t\"皮肤消费组合1\",\n" +
		"\t\t\t\"50005195|50009443\",\n" +
		"\t\t\t\"1|1\",\n" +
		"\t\t\t\"0\",\n\t\t\t\"0\",\n\t\t\t\"0\",\n\t\t\t\"0\",\n\t\t\t\"0\",\n\t\t\t\"0\",\n" +
		"\t\t\t\"0\",\n\t\t\t\"0\",\n\t\t\t\"0\",\n\t\t\t\"0\",\n" +
		"\t\t\t\"\",\n\t\t\t\"\",\n" +
		"\t\t\t\"0\",\n\t\t\t\"0\",\n\t\t\t\"0\",\n\t\t\t\"0\",\n\t\t\t\"0\",\n" +
		"\t\t\t\"\",\n\t\t\t\"\",\n\t\t\t\"0\",\n\t\t\t\"\"\n\t\t}"
	if anchor != want {
		t.Fatalf("gift anchor differs from the stock row:\n%s", anchor)
	}
	label := string(renderTranslationRow("ACTIVITY_1149_LEFT", "Red Rose"))
	labelWant := "\t\t{\n\t\t\t\"ACTIVITY_1149_LEFT\",\n\t\t\t\"Red Rose\"\n\t\t}"
	if label != labelWant {
		t.Fatalf("label anchor = %q", label)
	}
}

func TestPlanAtlasKeepsStockUIFrames(t *testing.T) {
	template, err := TemplateOf(TemplateSkinConsumePair)
	if err != nil {
		t.Fatalf("template: %v", err)
	}
	plan := PlanAtlas(template)
	if len(plan.Frames) != len(template.AtlasFrames) {
		t.Fatalf("frames = %d", len(plan.Frames))
	}
	for _, frame := range template.AtlasFrames {
		if frame.Name == LeftFrameName || frame.Name == RightFrameName {
			continue
		}
		found := false
		for _, planned := range plan.Frames {
			if planned.Name == frame.Name {
				found = true
				if planned.Rect != frame.Rect || planned.Rotated != frame.Rotated || planned.SourceSize != frame.SourceSize {
					t.Fatalf("UI frame %s changed: %+v", frame.Name, planned)
				}
			}
		}
		if !found {
			t.Fatalf("UI frame %s missing", frame.Name)
		}
	}
	left, found := plan.PersonRect(LeftFrameName)
	if !found || left.Width != 832 || left.Height != 661 {
		t.Fatalf("left person rect = %+v", left)
	}
	right, found := plan.PersonRect(RightFrameName)
	if !found || right.Width != 832 || right.Height != 661 || right.X <= left.X {
		t.Fatalf("right person rect = %+v", right)
	}
	if plan.Width < right.X+right.Width || plan.Height < left.Y+left.Height {
		t.Fatalf("atlas %dx%d does not contain %+v and %+v", plan.Width, plan.Height, left, right)
	}
	parsed, err := ParsePlist(RenderPlist(plan))
	if err != nil {
		t.Fatalf("parse rendered plist: %v", err)
	}
	if parsed.Width != plan.Width || parsed.Height != plan.Height || len(parsed.Frames) != len(plan.Frames) {
		t.Fatalf("round trip = %dx%d with %d frames", parsed.Width, parsed.Height, len(parsed.Frames))
	}
	for index, frame := range plan.Frames {
		if parsed.Frames[index] != frame {
			t.Fatalf("frame %d = %+v, want %+v", index, parsed.Frames[index], frame)
		}
	}
}

func TestParseStockPlistShape(t *testing.T) {
	const fixture = "\uFEFF<?xml version=\"1.0\" encoding=\"utf-8\"?>\n" +
		"<plist version=\"1.0\">\n\t<dict>\n\t\t<key>frames</key>\n\t\t<dict>\n" +
		"\t\t\t<key>windows/activities/1149/button.png</key>\n\t\t\t<dict>\n" +
		"\t\t\t\t<key>frame</key>\n\t\t\t\t<string>{{391,806},{187,60}}</string>\n" +
		"\t\t\t\t<key>offset</key>\n\t\t\t\t<string>{0,0}</string>\n" +
		"\t\t\t\t<key>rotated</key>\n\t\t\t\t<true />\n" +
		"\t\t\t\t<key>sourceSize</key>\n\t\t\t\t<string>{187,60}</string>\n" +
		"\t\t\t</dict>\n\t\t</dict>\n" +
		"\t\t<key>metadata</key>\n\t\t<dict>\n\t\t\t<key>format</key>\n\t\t\t<integer>2</integer>\n" +
		"\t\t\t<key>textureFileName</key>\n\t\t\t<string>1149.png</string>\n" +
		"\t\t\t<key>size</key>\n\t\t\t<string>{1326,1024}</string>\n\t\t</dict>\n" +
		"\t\t<key>texture</key>\n\t\t<dict>\n\t\t\t<key>width</key>\n\t\t\t<integer>1326</integer>\n" +
		"\t\t\t<key>height</key>\n\t\t\t<integer>1024</integer>\n\t\t</dict>\n\t</dict>\n</plist>"
	plist, err := ParsePlist([]byte(fixture))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if plist.Width != 1326 || plist.Height != 1024 || len(plist.Frames) != 1 {
		t.Fatalf("plist = %+v", plist)
	}
	frame := plist.Frames[0]
	if frame.Rect != (Rect{X: 391, Y: 806, Width: 187, Height: 60}) || !frame.Rotated || frame.SourceSize != (Size{Width: 187, Height: 60}) {
		t.Fatalf("frame = %+v", frame)
	}
}

func academyEnvironment(items []eventwavee5.MarketItem) Environment {
	environment := Environment{Items: make(map[int64]ItemFacts, len(items)), Heroes: make(map[int64]string)}
	for _, item := range items {
		itemType := int64(0)
		if item.Hero {
			itemType = -1
			environment.Heroes[item.ItemID] = item.Name
		}
		environment.Items[item.ItemID] = ItemFacts{ID: item.ItemID, Name: item.Name, ItemType: itemType, Exists: true}
	}
	return environment
}

func academyDefinition(items []eventwavee5.MarketItem) Definition {
	rows := make([]MarketRow, 0, len(items))
	for _, item := range items {
		rows = append(rows, MarketRow{
			ID: item.ID, ItemID: item.ItemID, Name: item.Name, Num: item.Num, Price: item.Price,
			PersonalLimit: item.PersonalLimit, AllserverLimit: item.AllserverLimit, Hero: item.Hero,
		})
	}
	return Definition{Template: TemplateAcademyMarket, ActivityID: ActivityAcademyMarket, Name: DefaultAcademyMarketName, MarketRows: rows}
}

func TestAcademyMarketShippedRowsCompile(t *testing.T) {
	shipped := academymarket.Items()
	definition := academyDefinition(shipped)
	environment := academyEnvironment(shipped)
	compiled, err := Compile(definition, environment)
	if err != nil {
		t.Fatalf("compile: %v", err)
	}
	if len(compiled.MarketCatalogue) != len(shipped) {
		t.Fatalf("catalogue rows = %d, want %d", len(compiled.MarketCatalogue), len(shipped))
	}
	if !reflect.DeepEqual(compiled.MarketCatalogue, shipped) {
		t.Fatalf("catalogue differs from the shipped rows:\n got %+v\nwant %+v", compiled.MarketCatalogue, shipped)
	}
	table := compiled.ClientTable
	if !strings.HasPrefix(string(table), "\uFEFFreturn {") {
		t.Fatal("the client table has no BOM and return")
	}
	if !strings.Contains(string(table), "\r\n") {
		t.Fatal("the client table is not CRLF")
	}
	parsed, err := ParseClientTable(table)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if len(parsed.Rows) != len(shipped) {
		t.Fatalf("parsed rows = %d", len(parsed.Rows))
	}
	if strings.Join(parsed.Keys, ",") != "id,item_id,name,num,price,personal_limit_num,allserver_limit_num" {
		t.Fatalf("keys = %v", parsed.Keys)
	}
	first := []string{"1", "50005021", "Snow Shoveler", "1", "4388", "1", "-1"}
	if strings.Join(parsed.Rows[0], ",") != strings.Join(first, ",") {
		t.Fatalf("first row = %v", parsed.Rows[0])
	}
	hero := []string{"2", "10001035", "Sonya", "1", "4388", "1", "-1"}
	if strings.Join(parsed.Rows[1], ",") != strings.Join(hero, ",") {
		t.Fatalf("hero row = %v", parsed.Rows[1])
	}
	items, err := MarketCatalogueOf(definition)
	if err != nil {
		t.Fatalf("catalogue: %v", err)
	}
	if err := CheckMarketCatalogue(definition, items); err != nil {
		t.Fatalf("check: %v", err)
	}
}

func TestAcademyMarketShippedRowsValidateWithoutHeroFacts(t *testing.T) {
	shipped := academymarket.Items()
	environment := academyEnvironment(shipped)
	for _, item := range shipped {
		if item.Hero {
			delete(environment.Items, item.ItemID)
		}
	}
	if _, err := Compile(academyDefinition(shipped), environment); err != nil {
		t.Fatalf("compile: %v", err)
	}
}

func TestAcademyMarketDefaultsFillNameAndHero(t *testing.T) {
	shipped := academymarket.Items()
	definition := academyDefinition(shipped)
	definition.Name = ""
	for index := range definition.MarketRows {
		definition.MarketRows[index].Name = ""
		definition.MarketRows[index].Hero = false
	}
	filled := Defaults(definition, academyEnvironment(shipped))
	if filled.Name != DefaultAcademyMarketName {
		t.Fatalf("name = %q", filled.Name)
	}
	if filled.MarketRows[0].Name != "Snow Shoveler" || filled.MarketRows[0].Hero {
		t.Fatalf("row 1 = %+v", filled.MarketRows[0])
	}
	if filled.MarketRows[1].Name != "Sonya" || !filled.MarketRows[1].Hero {
		t.Fatalf("row 2 = %+v", filled.MarketRows[1])
	}
}

// TestAcademyMarketHeroIDMustBeKnown proves a hero goods slot is accepted only
// for an id the hero catalogue carries, not for any id the item catalogue
// omitted, and that Defaults names it.
func TestAcademyMarketHeroIDMustBeKnown(t *testing.T) {
	definition := Definition{
		Template: TemplateAcademyMarket, ActivityID: ActivityAcademyMarket, Name: DefaultAcademyMarketName,
		MarketRows: []MarketRow{{ID: 1, ItemID: 10001035, Num: 1, Price: 4388, PersonalLimit: 1, AllserverLimit: -1, Hero: true}},
	}
	environment := Environment{Heroes: map[int64]string{10001035: "Sonya"}}
	named := Defaults(definition, environment)
	if named.MarketRows[0].Name != "Sonya" {
		t.Fatalf("default hero name = %q", named.MarketRows[0].Name)
	}
	if err := ValidateWithEnvironment(named, environment); err != nil {
		t.Fatalf("known hero refused: %v", err)
	}
	named.MarketRows[0].ItemID = 99999999
	err := ValidateWithEnvironment(named, environment)
	var refusal *Refusal
	if !errors.As(err, &refusal) || refusal.Code != "RUN_GIFT_ITEM" || !errors.Is(err, ErrGiftItem) || !strings.Contains(refusal.Message, "99999999") {
		t.Fatalf("unknown hero error = %v", err)
	}
}

func TestAcademyMarketRefusesEachRule(t *testing.T) {
	shipped := academymarket.Items()
	cases := []struct {
		name   string
		mutate func(*Definition)
		code   string
		rule   error
	}{
		{"no rows", func(def *Definition) { def.MarketRows = nil }, "RUN_ROW_IDS", ErrRowIDs},
		{"non-contiguous ids", func(def *Definition) { def.MarketRows[1].ID = 9 }, "RUN_ROW_IDS", ErrRowIDs},
		{"zero num", func(def *Definition) { def.MarketRows[0].Num = 0 }, "RUN_ROW_NUM", ErrRowIDs},
		{"num above max", func(def *Definition) { def.MarketRows[0].Num = MaxMarketNum + 1 }, "RUN_ROW_NUM", ErrRowIDs},
		{"zero price", func(def *Definition) { def.MarketRows[0].Price = 0 }, "RUN_ROW_PRICE", ErrRowIDs},
		{"price above max", func(def *Definition) { def.MarketRows[0].Price = MaxMarketPrice + 1 }, "RUN_ROW_PRICE", ErrRowIDs},
		{"zero personal limit", func(def *Definition) { def.MarketRows[0].PersonalLimit = 0 }, "RUN_ROW_LIMIT", ErrRowIDs},
		{"zero allserver limit", func(def *Definition) { def.MarketRows[0].AllserverLimit = 0 }, "RUN_ROW_LIMIT", ErrRowIDs},
		{"personal above allserver", func(def *Definition) {
			def.MarketRows[0].PersonalLimit = 5
			def.MarketRows[0].AllserverLimit = 2
		}, "RUN_ROW_LIMIT", ErrRowIDs},
		{"unknown item", func(def *Definition) { def.MarketRows[0].ItemID = 1 }, "RUN_GIFT_ITEM", ErrGiftItem},
		{"hero flag mismatch", func(def *Definition) { def.MarketRows[0].Hero = true }, "RUN_GIFT_ITEM", ErrGiftItem},
		{"skin rows present", func(def *Definition) { def.Rows = []Row{{ID: 1}} }, "RUN_ROW_IDS", ErrRowIDs},
		{"labels present", func(def *Definition) { def.Labels.Left = "x" }, "RUN_LABEL", ErrName},
		{"empty name", func(def *Definition) { def.Name = "" }, "RUN_NAME", ErrName},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			definition := academyDefinition(shipped)
			testCase.mutate(&definition)
			_, err := Compile(definition, academyEnvironment(shipped))
			if err == nil {
				t.Fatal("compile accepted an invalid market run")
			}
			var refusal *Refusal
			if !errors.As(err, &refusal) {
				t.Fatalf("error %v is not a named refusal", err)
			}
			if refusal.Code != testCase.code {
				t.Fatalf("code = %s, want %s (%v)", refusal.Code, testCase.code, err)
			}
			if !errors.Is(err, testCase.rule) {
				t.Fatalf("error %v does not wrap %v", err, testCase.rule)
			}
		})
	}
}

func TestAcademyMarketRefusesMoreThanMaxSlots(t *testing.T) {
	rows := make([]MarketRow, MaxMarketSlots+1)
	items := make([]eventwavee5.MarketItem, MaxMarketSlots+1)
	for index := range rows {
		rows[index] = MarketRow{ID: int64(index + 1), ItemID: 50005021, Name: "Item", Num: 1, Price: 1, PersonalLimit: 1, AllserverLimit: -1}
		items[index] = eventwavee5.MarketItem{ID: int64(index + 1), ItemID: 50005021, Name: "Item", Num: 1, Price: 1, PersonalLimit: 1, AllserverLimit: -1}
	}
	definition := Definition{Template: TemplateAcademyMarket, ActivityID: ActivityAcademyMarket, Name: DefaultAcademyMarketName, MarketRows: rows}
	_, err := Compile(definition, academyEnvironment(items))
	var refusal *Refusal
	if !errors.As(err, &refusal) || refusal.Code != "RUN_ROW_IDS" {
		t.Fatalf("error = %v", err)
	}
}
