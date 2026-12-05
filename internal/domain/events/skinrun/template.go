// Package skinrun holds the pure event skin-run builder rules
// (I11A_SKIN_EVENT_BUILDER_V1): the template registry, the run definition, the
// rule 4 validation and the compiler from a validated run into the client Lua
// rows, the backend catalogue and the 1149 atlas layout. It performs no IO, so
// the same compile runs in the operator command handler and in the OTA build.
package skinrun

import "fmt"

const (
	// ContractID is the builder contract these rules implement.
	ContractID = "I11A_SKIN_EVENT_BUILDER_V1"

	// TemplateSkinConsumePair is the one template V1 builds: activity 1149's
	// three-row spend page (Activity1149.lua, activity_skin_consume_set.lua).
	TemplateSkinConsumePair = "skin_consume_pair"

	// ActivitySkinConsume is the client activity id of that template.
	ActivitySkinConsume int64 = 1149

	// TemplateAcademyMarket builds activity 1185's Academy Supermarket goods
	// page (activity_market_item.lua). It is code-only: no art slot exists.
	TemplateAcademyMarket = "academy_market"

	// ActivityAcademyMarket is the client activity id of that template.
	ActivityAcademyMarket int64 = 1185

	// MaxMarketSlots bounds one Academy Supermarket run's goods rows.
	MaxMarketSlots = 100

	// MaxMarketRowNameRunes bounds one goods row's name.
	MaxMarketRowNameRunes = 64

	// MaxMarketPrice bounds one goods row's price (1 billion crystals), so a
	// bill's price times quantity stays inside int64.
	MaxMarketPrice int64 = 1_000_000_000

	// MaxMarketNum bounds one goods row's quantity per purchase, so a bill's
	// item count times quantity stays inside int64.
	MaxMarketNum int64 = 1_000_000

	// DefaultAcademyMarketName is the run name the GUI and CLI fill when the
	// operator leaves it empty.
	DefaultAcademyMarketName = "Academy Supermarket"

	// SkinItemSubType is item.lua's consumable subtype for a skin.
	SkinItemSubType = 8

	// MaxNameRunes is the contract's name length bound (rule 4).
	MaxNameRunes = 32

	// MaxConsume is the int64-safe price bound the catalogue accepts.
	MaxConsume = 1 << 62
)

// Size is one exact pixel size a frame or a template declares.
type Size struct {
	Width  int
	Height int
}

// ImageRoles are the five art slots of one run.
const (
	RoleBackground  = "background"
	RoleLeft        = "left"
	RoleRight       = "right"
	RoleTab         = "tab"
	RoleSelectedTab = "selected_tab"
)

// Roles lists the art roles in the order validation and the compiler report
// them.
var Roles = []string{RoleBackground, RoleLeft, RoleRight, RoleTab, RoleSelectedTab}

// Person frame names inside the 1149 page atlas (Activity1149.lua:254-255).
const (
	LeftFrameName  = "windows/activities/1149/bg_person_left.png"
	RightFrameName = "windows/activities/1149/bg_person_right.png"
)

// StockGiftRow is one stock gift.lua row the builder patches. The values are
// the official 1.631 bytes (gift.lua rows 99990011-13), used as the exact
// anchor of the replace_exact patch.
type StockGiftRow struct {
	ID          int64
	Description string
	ItemIDs     []int64
	ItemNums    []int64
}

// Template is one page template the registry exposes. V1 carries only
// skin_consume_pair; later charge templates are new entries, not rewrites.
type Template struct {
	ID         string
	ActivityID int64
	// Rows are the client row ids in table order.
	Rows []int64
	// Exclude is the fixed exclusion each row carries (rule 3).
	Exclude map[int64][]int64
	// PersonFrame is the exact cutout size the page atlas draws (832x661).
	PersonFrame Size
	// TabFrame and SelectedTabFrame are the list tab sizes (199x104 and
	// 229x125 for 1149).
	TabFrame         Size
	SelectedTabFrame Size
	// LabelKeys is row id -> translation key (ACTIVITY_1149_LEFT/MID/RIGHT).
	LabelKeys map[int64]string
	// MIDLabelKey is the bundle row's translation key.
	MIDLabelKey string
	// StockMIDLabel is the stock value of the bundle label ("Bundle").
	StockMIDLabel string
	// ClientTablePath is the whole client table the code lane ships.
	ClientTablePath string
	// GiftPath and TranslationPath are the patch targets of the three gift
	// rows and the three labels.
	GiftPath        string
	TranslationPath string
	// GiftIDs maps row id to its fixed client gift id (99990011-13).
	GiftIDs map[int64]int64
	// StockGiftRows and StockTranslations are the official 1.631 values the
	// patches anchor on.
	StockGiftRows     map[int64]StockGiftRow
	StockTranslations map[string]string
	// Stock file sha256 pins; a patch refuses a different stock source.
	StockTableSHA256       string
	StockGiftSHA256        string
	StockTranslationSHA256 string
	// AtlasFrames is the stock 1149.plist layout in file order. The two person
	// frames keep their stock names and are replaced by the compiler plan.
	AtlasFrames []AtlasFrame
	AtlasSize   Size
	// DefaultBackgroundPath is the current 1149_bg.png in the configured res
	// tree (rule 3 default background).
	DefaultBackgroundPath string
	// TableKeys is the client table's key order in the stock file.
	TableKeys []string
	// GiftKeys is gift.lua's key order, needed to render the patched rows.
	GiftKeys []string
	// CodeOnly marks a template that ships a client table and no art or assets
	// overlay (academy_market).
	CodeOnly bool
}

// DefaultRowName returns the default row name: the left and right rows use the
// skin's item name, the bundle uses the stock MID label.
func (template Template) DefaultRowName(rowID int64, skinName string) string {
	if rowID == 2 {
		return template.StockMIDLabel
	}
	return skinName
}

// LabelKey returns the translation key of one row.
func (template Template) LabelKey(rowID int64) (string, bool) {
	key, found := template.LabelKeys[rowID]
	return key, found
}

// GiftID returns the fixed client gift id of one row.
func (template Template) GiftID(rowID int64) (int64, bool) {
	id, found := template.GiftIDs[rowID]
	return id, found
}

// PersonFrameNames returns the two atlas frame names an atlas plan replaces.
func (template Template) PersonFrameNames() [2]string {
	return [2]string{LeftFrameName, RightFrameName}
}

var templates = map[string]Template{
	TemplateSkinConsumePair: skinConsumePair,
	TemplateAcademyMarket:   academyMarket,
}

// TemplateOf returns one registered template.
func TemplateOf(id string) (Template, error) {
	template, found := templates[id]
	if !found {
		return Template{}, fmt.Errorf("%w: template %q is not registered", ErrTemplate, id)
	}
	return template, nil
}

// TemplateIDs lists the registered template ids in a stable order.
func TemplateIDs() []string {
	return []string{TemplateSkinConsumePair, TemplateAcademyMarket}
}

// academyMarket is activity 1185's goods page. The operator picks the rows;
// the client table is the only shipped file, so every art field stays zero.
var academyMarket = Template{
	ID:              TemplateAcademyMarket,
	ActivityID:      ActivityAcademyMarket,
	ClientTablePath: "data/tables/activity_market_item.lua",
	TableKeys:       []string{"id", "item_id", "name", "num", "price", "personal_limit_num", "allserver_limit_num"},
	CodeOnly:        true,
}

// skinConsumePair is the official 1.631 activity 1149 page. Gift and
// translation rows are pinned at the decompiled stock source (data/tables).
var skinConsumePair = Template{
	ID:               TemplateSkinConsumePair,
	ActivityID:       ActivitySkinConsume,
	Rows:             []int64{1, 2, 3},
	Exclude:          map[int64][]int64{1: {2}, 2: {1, 3}, 3: {2}},
	PersonFrame:      Size{Width: 832, Height: 661},
	TabFrame:         Size{Width: 199, Height: 104},
	SelectedTabFrame: Size{Width: 229, Height: 125},
	LabelKeys: map[int64]string{
		1: "ACTIVITY_1149_LEFT",
		2: "ACTIVITY_1149_MID",
		3: "ACTIVITY_1149_RIGHT",
	},
	MIDLabelKey:     "ACTIVITY_1149_MID",
	StockMIDLabel:   "Bundle",
	ClientTablePath: "data/tables/activity_skin_consume_set.lua",
	GiftPath:        "data/tables/gift.lua",
	TranslationPath: "data/tables/translation.lua",
	GiftIDs:         map[int64]int64{1: 99990011, 2: 99990012, 3: 99990013},
	StockGiftRows: map[int64]StockGiftRow{
		99990011: {ID: 99990011, Description: "皮肤消费组合1", ItemIDs: []int64{50005195, 50009443}, ItemNums: []int64{1, 1}},
		99990012: {ID: 99990012, Description: "皮肤消费组合2", ItemIDs: []int64{50005195, 50009443, 50005248, 50009445}, ItemNums: []int64{1, 1, 1, 1}},
		99990013: {ID: 99990013, Description: "皮肤消费组合3", ItemIDs: []int64{50005248, 50009445}, ItemNums: []int64{1, 1}},
	},
	StockTranslations: map[string]string{
		"ACTIVITY_1149_LEFT":  "Red Rose",
		"ACTIVITY_1149_MID":   "Bundle",
		"ACTIVITY_1149_RIGHT": "Smirk Dance",
	},
	StockTableSHA256:       "e594ec2d5d4ae939cd7ca4ce6f91c105dab6682c6afcf9087f6b31c11e8f045a",
	StockGiftSHA256:        "8c87dfdc116242afcdebd011cf898d61b08e2cf54ea7d0a11a5f69fabade2ac7",
	StockTranslationSHA256: "734790d99e4022575ebb3bb3e229cac21ffcf26c84d22dee28c76082dcaf8a36",
	AtlasSize:              Size{Width: 1326, Height: 1024},
	AtlasFrames: []AtlasFrame{
		{Name: "windows/activities/1149/bg_message_bottom.png", Rect: Rect{X: 1, Y: 841, Width: 100, Height: 100}, Offset: Point{}, Rotated: false, SourceSize: Size{Width: 100, Height: 100}},
		{Name: LeftFrameName, Rect: Rect{X: 664, Y: 1, Width: 684, Height: 661}, Offset: Point{X: -15, Y: 0}, Rotated: true, SourceSize: Size{Width: 832, Height: 661}},
		{Name: "windows/activities/1149/button.png", Rect: Rect{X: 391, Y: 806, Width: 187, Height: 60}, Offset: Point{}, Rotated: true, SourceSize: Size{Width: 187, Height: 60}},
		{Name: "windows/activities/1149/button_buy.png", Rect: Rect{X: 39, Y: 943, Width: 169, Height: 58}, Offset: Point{}, Rotated: false, SourceSize: Size{Width: 169, Height: 58}},
		{Name: "windows/activities/1149/icon_yuanbao.png", Rect: Rect{X: 1, Y: 995, Width: 28, Height: 26}, Offset: Point{}, Rotated: true, SourceSize: Size{Width: 28, Height: 26}},
		{Name: "windows/activities/1149/word_spend.png", Rect: Rect{X: 1, Y: 806, Width: 388, Height: 33}, Offset: Point{}, Rotated: false, SourceSize: Size{Width: 388, Height: 33}},
		{Name: RightFrameName, Rect: Rect{X: 1, Y: 1, Width: 803, Height: 661}, Offset: Point{X: 14, Y: 0}, Rotated: true, SourceSize: Size{Width: 832, Height: 661}},
		{Name: "windows/activities/1149/btn_rule.png", Rect: Rect{X: 1, Y: 943, Width: 36, Height: 36}, Offset: Point{}, Rotated: false, SourceSize: Size{Width: 36, Height: 36}},
	},
	DefaultBackgroundPath: "windows/activities/1149/1149_bg.png",
	TableKeys:             []string{"id", "name", "consume", "exclude", "gift", "vip_limit"},
	GiftKeys: []string{"id", "desc", "items", "item_nums", "drops", "crystal", "mana", "energy", "vip_exp", "arena_coin",
		"march_coin", "lucky_coin", "friendship_coin", "skin_fragment", "summon_id", "summon_init_time", "equip", "exp",
		"badge", "soul", "vip", "ex_badge", "tutor_coin", "skin_coin", "spirit_energy"},
}
