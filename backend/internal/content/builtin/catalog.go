package builtin

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"

	"reflect"
	"sort"
	"strings"
)

const (
	SchemaVersion               = 1
	ExpectedSourceArchiveSHA256 = "c7e98789524713f75da147be2037edd20fc86c8d03a90ab112df7fed7cf4abcf"
	PolicyRefName               = "content"
)

//go:embed generated/*.json
var generatedFS embed.FS

type Source struct {
	Path   string `json:"path"`
	Role   string `json:"role"`
	SHA256 string `json:"sha256"`
}

type Manifest struct {
	ArtifactSHA256s     map[string]string   `json:"artifact_sha256s"`
	CompilerVersion     string              `json:"compiler_version"`
	Dependencies        map[string][]string `json:"dependencies"`
	Diagnostics         map[string]int      `json:"diagnostics"`
	EnabledCapabilities []string            `json:"enabled_capabilities"`
	ParserVersion       string              `json:"parser_version"`
	RevisionDigestScope string              `json:"revision_digest_scope"`
	RevisionID          string              `json:"revision_id"`
	SchemaVersion       int                 `json:"schema_version"`
	SourceArchiveSHA256 string              `json:"source_archive_sha256"`
	Sources             []Source            `json:"sources"`
}

type ResourceDefinition struct {
	CapRule              string `json:"cap_rule,omitempty"`
	CatalogStatus        string `json:"catalog_status"`
	Class                string `json:"class"`
	DefinitionKey        string `json:"definition_key"`
	ItemID               int64  `json:"item_id,omitempty"`
	ItemType             int64  `json:"item_type,omitempty"`
	OverflowToMail       bool   `json:"overflow_to_mail,omitempty"`
	PartnerID            int64  `json:"partner_id,omitempty"`
	Reason               string `json:"reason,omitempty"`
	RegenAmount          int64  `json:"regen_amount,omitempty"`
	RegenSeconds         int64  `json:"regen_seconds,omitempty"`
	ResourceKey          string `json:"resource_key,omitempty"`
	SettlementActivation string `json:"settlement_activation"`
	SourceAssetID        *int64 `json:"source_asset_id,omitempty"`
	SpecializedOwner     string `json:"specialized_owner,omitempty"`
	StackCap             int64  `json:"stack_cap,omitempty"`
	StaticCap            int64  `json:"static_cap,omitempty"`
}

type ResourceCatalog struct {
	Resources     []ResourceDefinition `json:"resources"`
	SchemaVersion int                  `json:"schema_version"`
}

// ItemPresentation is one compiled item.lua display row: the operator
// catalogue joins it by item id for the name and the res-relative icon path.
type ItemPresentation struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	Icon string `json:"icon"`
	// Quality is item.lua's quality column (0 means unset, 1..6 is the star
	// rarity the client draws).
	Quality int64 `json:"quality"`
	// SubType is item.lua's consumable subtype; 8 is a skin and zero is absent.
	SubType int64 `json:"sub_type,omitempty"`
}

type ItemPresentationCatalog struct {
	Items         []ItemPresentation `json:"items"`
	SchemaVersion int                `json:"schema_version"`
	Source        string             `json:"source"`
}

func (c ItemPresentationCatalog) Validate() error {
	if c.SchemaVersion != SchemaVersion || c.Source != "data/tables/item.lua" || len(c.Items) == 0 {
		return errors.New("builtin content: invalid item presentation catalogue")
	}
	last := int64(0)
	for _, item := range c.Items {
		if item.ID <= last || item.Name == "" || item.Quality < 0 || item.Quality > 6 || item.SubType < 0 {
			return errors.New("builtin content: invalid item presentation row")
		}
		last = item.ID
	}
	return nil
}

type PlayerProgressionRow struct {
	AwardEnergy    int64 `json:"award_energy"`
	Energy         int64 `json:"energy"`
	Exp            int64 `json:"exp"`
	ExpeditionMana int64 `json:"expedition_mana"`
	HeroLev        int64 `json:"hero_lev"`
	Lev            int64 `json:"lev"`
	Power          int64 `json:"power"`
	TotalExp       int64 `json:"total_exp"`
}

type PlayerProgressionCatalog struct {
	Rows          []PlayerProgressionRow `json:"rows"`
	SchemaVersion int                    `json:"schema_version"`
	Source        string                 `json:"source"`
}

type FunctionGate struct {
	AnnouncementCapability string `json:"announcement_capability"`
	FunctionID             int64  `json:"function_id"`
	GateKind               string `json:"gate_kind"`
	RawOpenValue           string `json:"raw_open_value"`
	RequiredLevel          *int64 `json:"required_level"`
	SourceFactKey          string `json:"source_fact_key"`
}

type FunctionGateCatalog struct {
	Gates         []FunctionGate `json:"gates"`
	SchemaVersion int            `json:"schema_version"`
	Source        string         `json:"source"`
}

type ObjectiveRewardPlan struct {
	Source struct{ PolicyVersion string }
	Lines  []struct {
		Kind        string
		ResourceKey string `json:",omitempty"`
		ItemID      int64  `json:",omitempty"`
		Amount      int64
		Domain      string            `json:",omitempty"`
		Metadata    map[string]string `json:",omitempty"`
	}
}
type ObjectivePrerequisite struct {
	Gate              []int64 `json:"gate"`
	Previous          int64   `json:"previous"`
	DeferredUntil     string  `json:"deferred_until"`
	UnavailableReason string  `json:"unavailable_reason"`
}
type ObjectivePresentation struct {
	DetailType      int64               `json:"detail_type"`
	Condition       int64               `json:"condition"`
	Parameters      []int64             `json:"parameters"`
	Next            int64               `json:"next"`
	DeferredUntil   string              `json:"deferred_until"`
	BaseReward      ObjectiveRewardPlan `json:"base_reward"`
	BattlepassScore int64               `json:"battlepass_score"`
	VIPSweepReward  bool                `json:"vip_sweep_reward"`
	VIPSweepItemID  int64               `json:"vip_sweep_item_id"`
	VIPSweepByLevel []int64             `json:"vip_sweep_by_level,omitempty"`
	InscriptionPool []struct {
		ItemID int64 `json:"item_id"`
		Weight int64 `json:"weight"`
	} `json:"inscription_pool"`
}
type ObjectiveDefinition struct {
	ProgramID          string                `json:"program_id"`
	Family             int64                 `json:"stock_family"`
	ObjectiveID        int64                 `json:"objective_id"`
	DefinitionRevision string                `json:"definition_revision"`
	Strategy           string                `json:"strategy"`
	AcceptedFactKind   string                `json:"accepted_fact_kind"`
	Target             int64                 `json:"target"`
	GenerationKind     string                `json:"generation_kind"`
	Prerequisite       ObjectivePrerequisite `json:"prerequisite_policy"`
	Reward             ObjectiveRewardPlan   `json:"reward_plan"`
	Huoyue             int64                 `json:"huoyue"`
	Presentation       ObjectivePresentation `json:"presentation"`
}

type ActivityRule struct {
	Period    string `json:"period"`
	Index     int64  `json:"index"`
	Medal     int64  `json:"medal"`
	GiftEXP   int64  `json:"gift_exp"`
	GiftMarch int64  `json:"gift_march"`
}
type ActivityGift struct {
	ID           int64               `json:"id"`
	Plan         ObjectiveRewardPlan `json:"plan"`
	VIPThreshold int64               `json:"vip_threshold"`
	VIPBonus     int64               `json:"vip_bonus"`
}
type ActivityCatalog struct {
	Rules []ActivityRule `json:"rules"`
	Gifts []ActivityGift `json:"gifts"`
}
type SignAward struct {
	ItemID    int64 `json:"award_item_id"`
	ItemNum   int64 `json:"award_item_num"`
	Crystal   int64 `json:"award_crystal"`
	DoubleVIP int64 `json:"double_vip_lv"`
}
type SignMonth struct {
	SourceYear int64       `json:"source_year"`
	Month      int64       `json:"month"`
	PartnerID  int64       `json:"partner_id"`
	IsSkin     int64       `json:"is_skin"`
	Awards     []SignAward `json:"awards"`
}
type SignCatalog struct {
	Months []SignMonth `json:"months"`
}
type ObjectiveCatalog struct {
	Awakening      json.RawMessage       `json:"awakening,omitempty"`
	MonthlySignIn  *SignCatalog          `json:"monthly_signin,omitempty"`
	ActivityChests *ActivityCatalog      `json:"activity_chests,omitempty"`
	Definitions    []ObjectiveDefinition `json:"definitions"`
	SchemaVersion  int                   `json:"schema_version"`
	Status         string                `json:"status"`
}

type HeroSkillSlot struct {
	DefaultID   int64   `json:"default_id"`
	ChoiceIDs   []int64 `json:"choice_ids"`
	BookItemIDs []int64 `json:"book_item_ids"`
}
type HeroTemplate struct {
	SkillSlots    []HeroSkillSlot `json:"skill_slots"`
	AwakenTableID int64           `json:"awaken_table_id"`
	FirstTableID  int64           `json:"first_table_id"`
	HeroKind      string          `json:"hero_kind"`
	InitialStar   int64           `json:"initial_star"`
	OriginTableID int64           `json:"origin_table_id"`
	StoneItemID   int64           `json:"stone_item_id"`
	TableID       int64           `json:"table_id"`
}
type HeroExpRow struct {
	Level    int64 `json:"level"`
	ExpDelta int64 `json:"exp_delta"`
	TotalExp int64 `json:"total_exp"`
}
type HeroExpItem struct {
	ItemID   int64 `json:"item_id"`
	ExpValue int64 `json:"exp_value"`
}
type HeroNormalStarRow struct {
	Star       int64 `json:"star"`
	EvolveNum  int64 `json:"evolve_num"`
	EvolveMana int64 `json:"evolve_mana"`
	SummonNum  int64 `json:"summon_num"`
	SummonMana int64 `json:"summon_mana"`
}
type HeroSuperStarRow struct {
	Star                     int64 `json:"star"`
	ManaCost                 int64 `json:"mana_cost"`
	StoneCost                int64 `json:"stone_cost"`
	NeedHeroNum              int64 `json:"need_hero_num"`
	EffectiveClientReachable bool  `json:"effective_client_reachable"`
}
type HeroPrerequisite struct {
	SuperTableID  int64 `json:"super_table_id"`
	Ordinal       int64 `json:"ordinal"`
	OriginTableID int64 `json:"origin_table_id"`
}
type HeroAcquisitionItem struct {
	ItemID        int64 `json:"item_id"`
	OriginTableID int64 `json:"origin_table_id"`
}
type HeroCoreCatalog struct {
	RawSkillSeedPolicyID string                `json:"raw_skill_seed_policy_id"`
	ChoicePolicyID       string                `json:"choice_policy_id"`
	AcquisitionItems     []HeroAcquisitionItem `json:"acquisition_items"`
	ExpItems             []HeroExpItem         `json:"exp_items"`
	ExpRows              []HeroExpRow          `json:"exp_rows"`
	NormalStarRows       []HeroNormalStarRow   `json:"normal_star_rows"`
	SchemaVersion        int                   `json:"schema_version"`
	Source               string                `json:"source"`
	SuperPrerequisites   []HeroPrerequisite    `json:"super_prerequisites"`
	SuperStarRows        []HeroSuperStarRow    `json:"super_star_rows"`
	Templates            []HeroTemplate        `json:"templates"`
}

type PetTemplate struct {
	TableID       int64 `json:"table_id"`
	OriginTableID int64 `json:"origin_table_id"`
	IsAwakened    bool  `json:"is_awakened"`
	AwakenTableID int64 `json:"awaken_table_id"`
	InitialStar   int64 `json:"initial_star"`
}

type PetCoreCatalog struct {
	SchemaVersion int           `json:"schema_version"`
	Source        string        `json:"source"`
	Templates     []PetTemplate `json:"templates"`
}

type PetAcquisitionTemplate struct {
	EggItemID     int64 `json:"egg_item_id"`
	EssenceItemID int64 `json:"essence_item_id"`
	FragmentCount int64 `json:"fragment_count"`
	HatchSeconds  int64 `json:"hatch_seconds"`
	InitialStar   int64 `json:"initial_star"`
	OriginTableID int64 `json:"origin_table_id"`
	SummonType    int64 `json:"summon_type"`
	TableID       int64 `json:"table_id"`
}

type PetAcquisitionPolicy struct {
	FragmentCostsByInitialStar map[string]int64 `json:"fragment_costs_by_initial_star"`
	HatchCostParam             int64            `json:"hatch_cost_param"`
	StarterEggItemID           int64            `json:"starter_egg_item_id"`
}

type PetAcquisitionCatalog struct {
	Policy        PetAcquisitionPolicy     `json:"policy"`
	SchemaVersion int                      `json:"schema_version"`
	Source        string                   `json:"source"`
	Templates     []PetAcquisitionTemplate `json:"templates"`
}

type PetProgressionTemplate struct {
	StoneItemID int64 `json:"stone_item_id"`
	TableID     int64 `json:"table_id"`
}
type PetSkillSlot struct {
	Slot          int64 `json:"slot"`
	SourceSkillID int64 `json:"source_skill_id"`
	StarBonus     int64 `json:"star_bonus"`
	TableID       int64 `json:"table_id"`
}
type PetExpRow struct {
	ExpDelta int64 `json:"exp_delta"`
	Level    int64 `json:"level"`
	TotalExp int64 `json:"total_exp"`
}
type PetExpItem struct {
	ExpValue int64 `json:"exp_value"`
	ItemID   int64 `json:"item_id"`
}
type PetSkillBookRow struct {
	BookCount      int64 `json:"book_count"`
	EffectiveLevel int64 `json:"effective_level"`
}
type PetSkillSlotPolicy struct {
	EffectiveOffset  int64 `json:"effective_offset"`
	MinColor         int64 `json:"min_color"`
	RequiresAwakened bool  `json:"requires_awakened"`
	Slot             int64 `json:"slot"`
}
type PetEvolutionRow struct {
	StoneCount int64 `json:"stone_count"`
	TargetStar int64 `json:"target_star"`
}
type PetProgressionPolicy struct {
	SkillBookItemID int64 `json:"skill_book_item_id"`
}
type PetProgressionCatalog struct {
	EvolutionRows []PetEvolutionRow        `json:"evolution_rows"`
	ExpItems      []PetExpItem             `json:"exp_items"`
	ExpRows       []PetExpRow              `json:"exp_rows"`
	Policy        PetProgressionPolicy     `json:"policy"`
	SchemaVersion int                      `json:"schema_version"`
	SkillBooks    []PetSkillBookRow        `json:"skill_books"`
	SkillSlots    []PetSkillSlot           `json:"skill_slots"`
	SlotPolicy    []PetSkillSlotPolicy     `json:"slot_policy"`
	Source        string                   `json:"source"`
	Templates     []PetProgressionTemplate `json:"templates"`
}

type EquipmentPrimitive struct {
	ComposeMana    int64 `json:"compose_mana"`
	ItemID         int64 `json:"item_id"`
	RequiredLevel  int64 `json:"required_level"`
	SourceItemType int64 `json:"source_item_type"`
}

type EquipmentRecipeEdge struct {
	ComponentCount  int64 `json:"component_count"`
	ComponentItemID int64 `json:"component_item_id"`
	Ordinal         int64 `json:"ordinal"`
	ParentItemID    int64 `json:"parent_item_id"`
}

type EquipmentPrimitivesCatalog struct {
	Items         []EquipmentPrimitive  `json:"items"`
	RecipeEdges   []EquipmentRecipeEdge `json:"recipe_edges"`
	RootItemIDs   []int64               `json:"root_item_ids"`
	SchemaVersion int                   `json:"schema_version"`
	Source        string                `json:"source"`
}

type HeroEquipmentPosition struct {
	Color            int64 `json:"color"`
	HeroTableID      int64 `json:"hero_table_id"`
	ItemID           int64 `json:"item_id"`
	OrdinaryEligible bool  `json:"ordinary_eligible"`
	Slot             int64 `json:"slot"`
}

type HeroEquipmentCatalog struct {
	Positions     []HeroEquipmentPosition `json:"positions"`
	SchemaVersion int                     `json:"schema_version"`
	Source        string                  `json:"source"`
}

type SuperEquipmentPosition struct {
	HeroTableID int64 `json:"hero_table_id"`
	ItemID      int64 `json:"item_id"`
	Slot        int64 `json:"slot"`
}

type SuperEquipmentEnhancementCap struct {
	EffectiveClientReachable bool  `json:"effective_client_reachable"`
	MaxEnhancement           int64 `json:"max_enhancement"`
	Star                     int64 `json:"star"`
}

type SuperEquipmentEnhancementTier struct {
	DuplicateCount           int64 `json:"duplicate_count"`
	EffectiveClientReachable bool  `json:"effective_client_reachable"`
	MinStar                  int64 `json:"min_star"`
	Tier                     int64 `json:"tier"`
}

type SuperEquipmentCatalog struct {
	EnhancementCaps  []SuperEquipmentEnhancementCap  `json:"enhancement_caps"`
	EnhancementTiers []SuperEquipmentEnhancementTier `json:"enhancement_tiers"`
	Positions        []SuperEquipmentPosition        `json:"positions"`
	SchemaVersion    int                             `json:"schema_version"`
	Source           string                          `json:"source"`
}

type PetEquipmentPosition struct {
	Classification string `json:"classification"`
	Color          int64  `json:"color"`
	ItemID         int64  `json:"item_id"`
	PetTableID     int64  `json:"pet_table_id"`
	Slot           int64  `json:"slot"`
}

type PetEquipmentCatalog struct {
	Positions     []PetEquipmentPosition `json:"positions"`
	SchemaVersion int                    `json:"schema_version"`
	Source        string                 `json:"source"`
}

type PetPromotionRestorationEquipment struct {
	EquipmentItemID int64 `json:"equipment_item_id"`
	SourceQuality   int64 `json:"source_quality"`
}

type PetPromotionRestorationCatalog struct {
	EligibleEquipment []PetPromotionRestorationEquipment `json:"eligible_equipment"`
	SchemaVersion     int                                `json:"schema_version"`
	Source            string                             `json:"source"`
}

type HeroFumoTarget struct {
	AttrIDs             []int64             `json:"attr_ids"`
	ItemID              int64               `json:"item_id"`
	ManaPerFumo         int64               `json:"mana_per_fumo"`
	StageDeltaByAttr    []map[string]string `json:"stage_delta_by_attr"`
	ThresholdIncrements []int64             `json:"threshold_increments"`
	TotalCap            int64               `json:"total_cap"`
}
type HeroFumoMaterial struct {
	ItemID   int64 `json:"item_id"`
	ItemType int64 `json:"item_type"`
	Moneng   int64 `json:"moneng"`
}
type HeroFumoCatalog struct {
	Materials     []HeroFumoMaterial `json:"materials"`
	SchemaVersion int                `json:"schema_version"`
	Source        string             `json:"source"`
	Targets       []HeroFumoTarget   `json:"targets"`
}

type HeroPromotionRestorationEquipment struct {
	EquipmentItemID int64 `json:"equipment_item_id"`
	SourceQuality   int64 `json:"source_quality"`
}
type HeroPromotionRestorationFraction struct {
	Denominator int64 `json:"denominator"`
	Numerator   int64 `json:"numerator"`
	Quality     int64 `json:"quality"`
}
type HeroPromotionRestorationDenomination struct {
	ItemID  int64 `json:"item_id"`
	Ordinal int64 `json:"ordinal"`
	Value   int64 `json:"value"`
}
type HeroPromotionRestorationCatalog struct {
	Denominations     []HeroPromotionRestorationDenomination `json:"denominations"`
	EligibleEquipment []HeroPromotionRestorationEquipment    `json:"eligible_equipment"`
	QualityFractions  []HeroPromotionRestorationFraction     `json:"quality_fractions"`
	SchemaVersion     int                                    `json:"schema_version"`
	Source            string                                 `json:"source"`
}

type AppearanceSkinDefinition struct {
	HeroOriginTableID int64 `json:"hero_origin_table_id"`
	ModelID           int64 `json:"model_id"`
	SkinSkillID       int64 `json:"skin_skill_id"`
	SourceSkinID      int64 `json:"source_skin_id"`
}

type AppearanceSkinAcquisitionItem struct {
	DurationSeconds   *int64 `json:"duration_seconds"`
	HeroOriginTableID int64  `json:"hero_origin_table_id"`
	ItemID            int64  `json:"item_id"`
	ModelID           int64  `json:"model_id"`
}

type AppearancePaidLIVEDefinition struct {
	ActivationItemCount int64 `json:"activation_item_count"`
	ActivationItemID    int64 `json:"activation_item_id"`
	CrystalCost         int64 `json:"crystal_cost"`
	HeroOriginTableID   int64 `json:"hero_origin_table_id"`
	ModelID             int64 `json:"model_id"`
}

type AppearancePetHomeStyleDefinition struct {
	PetOriginTableID int64 `json:"pet_origin_table_id"`
	StyleItemID      int64 `json:"style_item_id"`
}

type AppearanceCatalog struct {
	PaidLIVEDefinitions           []AppearancePaidLIVEDefinition     `json:"paid_live_definitions"`
	PetHomeStyleDefinitions       []AppearancePetHomeStyleDefinition `json:"pet_home_style_definitions"`
	QualifiedSkinAcquisitionItems []AppearanceSkinAcquisitionItem    `json:"qualified_skin_acquisition_items"`
	QualifiedSkinDefinitions      []AppearanceSkinDefinition         `json:"qualified_skin_definitions"`
	SchemaVersion                 int                                `json:"schema_version"`
	Source                        string                             `json:"source"`
}

type PracticeMethod struct {
	MethodID     int64 `json:"method_id"`
	CurrencyType int64 `json:"currency_type"`
	BaseCost     int64 `json:"base_cost"`
	VIPMin       int64 `json:"vip_min"`
}

type PracticeLock struct {
	LockCount     int64 `json:"lock_count"`
	ManaStep      int64 `json:"mana_step"`
	CrystalStep   int64 `json:"crystal_step"`
	BlessCost     int64 `json:"bless_cost"`
	SourceUpLimit int64 `json:"source_up_limit"`
}

type PracticeVIPBless struct {
	VIPLevel   int64 `json:"vip_level"`
	BlessValue int64 `json:"bless_value"`
}

type HeroPracticeThreshold struct {
	HeroTableID    int64 `json:"hero_table_id"`
	Ordinal        int64 `json:"ordinal"`
	NeedValue      int64 `json:"need_value"`
	TargetAttrType int64 `json:"target_attr_type"`
	BonusValue     int64 `json:"bonus_value"`
}

type PetPracticeThreshold struct {
	PetTableID     int64 `json:"pet_table_id"`
	Ordinal        int64 `json:"ordinal"`
	NeedValue      int64 `json:"need_value"`
	TargetAttrType int64 `json:"target_attr_type"`
	BonusValue     int64 `json:"bonus_value"`
}

type PracticePolicyFacts struct {
	UnlockLevel         int64 `json:"unlock_level"`
	AttrCap             int64 `json:"attr_cap"`
	FreeIntervalSeconds int64 `json:"free_interval_seconds"`
	LegendaryVIPMin     int64 `json:"legendary_vip_min"`
	TicketItemID        int64 `json:"ticket_item_id"`
	TicketAddStr        int64 `json:"ticket_add_str"`
	TicketAddInt        int64 `json:"ticket_add_int"`
	TicketAddAgi        int64 `json:"ticket_add_agi"`
}

type PracticeCatalog struct {
	HeroThresholds []HeroPracticeThreshold `json:"hero_thresholds"`
	Locks          []PracticeLock          `json:"locks"`
	Methods        []PracticeMethod        `json:"methods"`
	PetThresholds  []PetPracticeThreshold  `json:"pet_thresholds"`
	PolicyFacts    PracticePolicyFacts     `json:"policy_facts"`
	SchemaVersion  int                     `json:"schema_version"`
	Source         string                  `json:"source"`
	VIPBless       []PracticeVIPBless      `json:"vip_bless"`
}

type EmoticonDefinition struct {
	ID     int64 `json:"id"`
	ItemID int64 `json:"item_id"`
}
type EmoticonCatalog struct {
	Definitions   []EmoticonDefinition `json:"definitions"`
	SchemaVersion int                  `json:"schema_version"`
	Source        string               `json:"source"`
}
type Catalog struct {
	GodsTrial                GodsTrialCatalog
	Adventure                AdventureCatalog
	Dodgeball                DodgeballCatalog
	Memoir                   MemoirCatalog
	PetCampaign              PetCampaignCatalog
	Workplace                WorkplaceCatalog
	March                    MarchCatalog
	Campaign                 CampaignCatalog
	Summon                   SummonCatalog
	TopFloor                 TopFloorCatalog
	OneOnOne                 OneOnOneCatalog
	League                   LeagueCatalog
	Arena                    ArenaCatalog
	ConquerMode              ConquerModeCatalog
	Achievement              AchievementCatalog
	Privilege                PrivilegeCatalog
	StatInputs               StatInputCatalog
	StatRules                StatRuleCatalog
	ConquerInputs            ConquerInputCatalog
	EvolutionInputs          EvolutionInputCatalog
	SpiritInputs             SpiritInputCatalog
	ElementInputs            ElementInputCatalog
	InscriptionInputs        InscriptionInputCatalog
	CourseInputs             CourseInputCatalog
	BookInputs               BookInputCatalog
	Workshop                 WorkshopInputCatalog
	Administrator            AdministratorInputCatalog
	DormInputs               DormInputCatalog
	LibraryInputs            LibraryInputCatalog
	PlayerDisplay            PlayerDisplayCatalog
	PublicShowcase           PublicShowcasePolicy
	PublicProfile            PublicProfilePolicy
	GuildInvite              GuildInvitePolicy
	GuildBroadcast           GuildBroadcastPolicy
	SocialGift               SocialGiftCatalog
	SocialInputs             SocialInputCatalog
	Emoticons                EmoticonCatalog
	EventLvbu                EventLvbuCatalog
	EventRecharge            EventRechargeCatalog
	EventRechargeboard       EventRechargeboardCatalog
	EventWaveE2              EventWaveE2Catalog
	EventWaveE4              EventWaveE4Catalog
	EventWaveE5              EventWaveE5Catalog
	EventSevenLogin          EventSevenLoginCatalog
	EventOpenService         EventOpenServiceCatalog
	EventSkinconsume         EventSkinconsumeCatalog
	EventSolarwheel          EventSolarwheelCatalog
	EventMoonwheel           EventMoonwheelCatalog
	EventPetgift             EventPetgiftCatalog
	EventNewDate             EventNewDateCatalog
	EventNewSevenLogin       EventNewSevenLoginCatalog
	EventZhuge               EventZhugeCatalog
	Manifest                 Manifest
	Resources                ResourceCatalog
	ItemPresentation         ItemPresentationCatalog
	PlayerProgression        PlayerProgressionCatalog
	FunctionGates            FunctionGateCatalog
	Objectives               ObjectiveCatalog
	HeroCore                 HeroCoreCatalog
	PetCore                  PetCoreCatalog
	PetAcquisition           PetAcquisitionCatalog
	PetProgression           PetProgressionCatalog
	EquipmentPrimitives      EquipmentPrimitivesCatalog
	HeroEquipment            HeroEquipmentCatalog
	SuperEquipment           SuperEquipmentCatalog
	PetEquipment             PetEquipmentCatalog
	PetPromotionRestoration  PetPromotionRestorationCatalog
	HeroFumo                 HeroFumoCatalog
	HeroPromotionRestoration HeroPromotionRestorationCatalog
	Practice                 PracticeCatalog
	Appearance               AppearanceCatalog
}

func GeneratedFile(name string) ([]byte, error) {
	if strings.Contains(name, "/") || strings.Contains(name, "\\") || name == "" {
		return nil, fmt.Errorf("builtin content: invalid generated filename %q", name)
	}
	b, err := generatedFS.ReadFile("generated/" + name)
	if err != nil {
		return nil, fmt.Errorf("builtin content: read %s: %w", name, err)
	}
	return b, nil
}

func Load() (*Catalog, error) {
	manifestBytes, err := GeneratedFile("manifest.json")
	if err != nil {
		return nil, err
	}
	var manifest Manifest
	if err := json.Unmarshal(manifestBytes, &manifest); err != nil {
		return nil, fmt.Errorf("builtin content: decode manifest: %w", err)
	}
	if err := validateManifest(manifestBytes, &manifest); err != nil {
		return nil, err
	}

	var resources ResourceCatalog
	if err := decodeAndVerify("resource_catalog.json", manifest.ArtifactSHA256s, &resources); err != nil {
		return nil, err
	}
	var itemPresentation ItemPresentationCatalog
	if err := decodeAndVerify("item_presentation_catalog.json", manifest.ArtifactSHA256s, &itemPresentation); err != nil {
		return nil, err
	}
	var progression PlayerProgressionCatalog
	if err := decodeAndVerify("player_progression.json", manifest.ArtifactSHA256s, &progression); err != nil {
		return nil, err
	}
	var functions FunctionGateCatalog
	if err := decodeAndVerify("function_gates.json", manifest.ArtifactSHA256s, &functions); err != nil {
		return nil, err
	}
	var objectives ObjectiveCatalog
	if err := decodeAndVerify("objective_catalog.json", manifest.ArtifactSHA256s, &objectives); err != nil {
		return nil, err
	}
	var heroCore HeroCoreCatalog
	if err := decodeAndVerify("hero_core_catalog.json", manifest.ArtifactSHA256s, &heroCore); err != nil {
		return nil, err
	}
	var petCore PetCoreCatalog
	if err := decodeAndVerify("pet_core_catalog.json", manifest.ArtifactSHA256s, &petCore); err != nil {
		return nil, err
	}
	var petAcquisition PetAcquisitionCatalog
	if err := decodeAndVerify("pet_acquisition_catalog.json", manifest.ArtifactSHA256s, &petAcquisition); err != nil {
		return nil, err
	}
	var petProgression PetProgressionCatalog
	if err := decodeAndVerify("pet_progression_catalog.json", manifest.ArtifactSHA256s, &petProgression); err != nil {
		return nil, err
	}
	var equipmentPrimitives EquipmentPrimitivesCatalog
	if err := decodeAndVerify("equipment_primitives_catalog.json", manifest.ArtifactSHA256s, &equipmentPrimitives); err != nil {
		return nil, err
	}
	var heroEquipment HeroEquipmentCatalog
	if err := decodeAndVerify("hero_equipment_catalog.json", manifest.ArtifactSHA256s, &heroEquipment); err != nil {
		return nil, err
	}
	var superEquipment SuperEquipmentCatalog
	if err := decodeAndVerify("super_equipment_catalog.json", manifest.ArtifactSHA256s, &superEquipment); err != nil {
		return nil, err
	}
	var petEquipment PetEquipmentCatalog
	if err := decodeAndVerify("pet_equipment_catalog.json", manifest.ArtifactSHA256s, &petEquipment); err != nil {
		return nil, err
	}
	var petPromotionRestoration PetPromotionRestorationCatalog
	if err := decodeAndVerify("pet_promotion_restoration_catalog.json", manifest.ArtifactSHA256s, &petPromotionRestoration); err != nil {
		return nil, err
	}
	var heroFumo HeroFumoCatalog
	if err := decodeAndVerify("hero_fumo_catalog.json", manifest.ArtifactSHA256s, &heroFumo); err != nil {
		return nil, err
	}
	var heroPromotionRestoration HeroPromotionRestorationCatalog
	if err := decodeAndVerify("hero_promotion_restoration_catalog.json", manifest.ArtifactSHA256s, &heroPromotionRestoration); err != nil {
		return nil, err
	}
	var practice PracticeCatalog
	if err := decodeAndVerify("practice_catalog.json", manifest.ArtifactSHA256s, &practice); err != nil {
		return nil, err
	}
	var appearance AppearanceCatalog
	if err := decodeAndVerify("appearance_catalog.json", manifest.ArtifactSHA256s, &appearance); err != nil {
		return nil, err
	}

	var godsTrial GodsTrialCatalog
	if err := decodeAndVerify("gods_trial_catalog.json", manifest.ArtifactSHA256s, &godsTrial); err != nil {
		return nil, err
	}
	var adventure AdventureCatalog
	if err := decodeAndVerify("adventure_catalog.json", manifest.ArtifactSHA256s, &adventure); err != nil {
		return nil, err
	}
	var memoir MemoirCatalog
	if err := decodeAndVerify("memoir_catalog.json", manifest.ArtifactSHA256s, &memoir); err != nil {
		return nil, err
	}
	var dodgeball DodgeballCatalog
	if err := decodeAndVerify("dodgeball_catalog.json", manifest.ArtifactSHA256s, &dodgeball); err != nil {
		return nil, err
	}
	var petCampaign PetCampaignCatalog
	if err := decodeAndVerify("pet_campaign_catalog.json", manifest.ArtifactSHA256s, &petCampaign); err != nil {
		return nil, err
	}
	var workplace WorkplaceCatalog
	if err := decodeAndVerify("workplace_catalog.json", manifest.ArtifactSHA256s, &workplace); err != nil {
		return nil, err
	}
	var march MarchCatalog
	if err := decodeAndVerify("march_catalog.json", manifest.ArtifactSHA256s, &march); err != nil {
		return nil, err
	}
	var campaign CampaignCatalog
	if err := decodeAndVerify("campaign_catalog.json", manifest.ArtifactSHA256s, &campaign); err != nil {
		return nil, err
	}
	var summon SummonCatalog
	if err := decodeAndVerify("summon_catalog.json", manifest.ArtifactSHA256s, &summon); err != nil {
		return nil, err
	}
	var topFloor TopFloorCatalog
	if err := decodeAndVerify("top_floor_catalog.json", manifest.ArtifactSHA256s, &topFloor); err != nil {
		return nil, err
	}
	var oneOnOne OneOnOneCatalog
	if err := decodeAndVerify("one_on_one_catalog.json", manifest.ArtifactSHA256s, &oneOnOne); err != nil {
		return nil, err
	}
	var league LeagueCatalog
	if err := decodeAndVerify("league_catalog.json", manifest.ArtifactSHA256s, &league); err != nil {
		return nil, err
	}
	var arena ArenaCatalog
	if err := decodeAndVerify("arena_catalog.json", manifest.ArtifactSHA256s, &arena); err != nil {
		return nil, err
	}
	var conquerMode ConquerModeCatalog
	if err := decodeAndVerify("conquer_mode_catalog.json", manifest.ArtifactSHA256s, &conquerMode); err != nil {
		return nil, err
	}
	var achievement AchievementCatalog
	if err := decodeAndVerify("achievement_catalog.json", manifest.ArtifactSHA256s, &achievement); err != nil {
		return nil, err
	}
	var privilege PrivilegeCatalog
	if err := decodeAndVerify("privilege_catalog.json", manifest.ArtifactSHA256s, &privilege); err != nil {
		return nil, err
	}
	var statInputs StatInputCatalog
	if err := decodeAndVerify("stat_input_catalog.json", manifest.ArtifactSHA256s, &statInputs); err != nil {
		return nil, err
	}
	var statRules StatRuleCatalog
	if err := decodeAndVerify("stat_rule_catalog.json", manifest.ArtifactSHA256s, &statRules); err != nil {
		return nil, err
	}
	var conquerInputs ConquerInputCatalog
	if err := decodeAndVerify("conquer_input_catalog.json", manifest.ArtifactSHA256s, &conquerInputs); err != nil {
		return nil, err
	}
	var evolutionInputs EvolutionInputCatalog
	if err := decodeAndVerify("evolution_input_catalog.json", manifest.ArtifactSHA256s, &evolutionInputs); err != nil {
		return nil, err
	}
	var spiritInputs SpiritInputCatalog
	if err := decodeAndVerify("spirit_input_catalog.json", manifest.ArtifactSHA256s, &spiritInputs); err != nil {
		return nil, err
	}
	var elementInputs ElementInputCatalog
	if err := decodeAndVerify("element_input_catalog.json", manifest.ArtifactSHA256s, &elementInputs); err != nil {
		return nil, err
	}
	var inscriptionInputs InscriptionInputCatalog
	if err := decodeAndVerify("inscription_input_catalog.json", manifest.ArtifactSHA256s, &inscriptionInputs); err != nil {
		return nil, err
	}
	var courseInputs CourseInputCatalog
	if err := decodeAndVerify("course_input_catalog.json", manifest.ArtifactSHA256s, &courseInputs); err != nil {
		return nil, err
	}
	var bookInputs BookInputCatalog
	if err := decodeAndVerify("book_input_catalog.json", manifest.ArtifactSHA256s, &bookInputs); err != nil {
		return nil, err
	}
	var workshopInputs WorkshopInputCatalog
	if err := decodeAndVerify("workshop_input_catalog.json", manifest.ArtifactSHA256s, &workshopInputs); err != nil {
		return nil, err
	}
	var administratorInputs AdministratorInputCatalog
	if err := decodeAndVerify("administrator_input_catalog.json", manifest.ArtifactSHA256s, &administratorInputs); err != nil {
		return nil, err
	}
	var dormInputs DormInputCatalog
	if err := decodeAndVerify("dorm_input_catalog.json", manifest.ArtifactSHA256s, &dormInputs); err != nil {
		return nil, err
	}
	var libraryInputs LibraryInputCatalog
	if err := decodeAndVerify("library_input_catalog.json", manifest.ArtifactSHA256s, &libraryInputs); err != nil {
		return nil, err
	}
	var playerDisplay PlayerDisplayCatalog
	if err := decodeAndVerify("player_display_catalog.json", manifest.ArtifactSHA256s, &playerDisplay); err != nil {
		return nil, err
	}
	var publicShowcase PublicShowcasePolicy
	if err := decodeAndVerify("public_showcase_policy.json", manifest.ArtifactSHA256s, &publicShowcase); err != nil {
		return nil, err
	}
	var publicProfile PublicProfilePolicy
	if err := decodeAndVerify("public_profile_policy.json", manifest.ArtifactSHA256s, &publicProfile); err != nil {
		return nil, err
	}
	var invite GuildInvitePolicy
	if err := decodeAndVerify("guild_invite_policy.json", manifest.ArtifactSHA256s, &invite); err != nil {
		return nil, err
	}
	var broadcast GuildBroadcastPolicy
	if err := decodeAndVerify("guild_broadcast_policy.json", manifest.ArtifactSHA256s, &broadcast); err != nil {
		return nil, err
	}
	var socialGift SocialGiftCatalog
	if err := decodeAndVerify("social_gift_catalog.json", manifest.ArtifactSHA256s, &socialGift); err != nil {
		return nil, err
	}
	var socialInputs SocialInputCatalog
	if err := decodeAndVerify("social_input_catalog.json", manifest.ArtifactSHA256s, &socialInputs); err != nil {
		return nil, err
	}
	var emoticons EmoticonCatalog
	if err := decodeAndVerify("emoticon_catalog.json", manifest.ArtifactSHA256s, &emoticons); err != nil {
		return nil, err
	}
	var eventLvbu EventLvbuCatalog
	if err := decodeAndVerify("event_lvbu_catalog.json", manifest.ArtifactSHA256s, &eventLvbu); err != nil {
		return nil, err
	}
	var eventRecharge EventRechargeCatalog
	if err := decodeAndVerify("event_recharge_catalog.json", manifest.ArtifactSHA256s, &eventRecharge); err != nil {
		return nil, err
	}
	var eventRechargeboard EventRechargeboardCatalog
	if err := decodeAndVerify("event_rechargeboard_catalog.json", manifest.ArtifactSHA256s, &eventRechargeboard); err != nil {
		return nil, err
	}
	var eventWaveE2 EventWaveE2Catalog
	if err := decodeAndVerify("event_wave_e2_catalog.json", manifest.ArtifactSHA256s, &eventWaveE2); err != nil {
		return nil, err
	}
	var eventWaveE4 EventWaveE4Catalog
	if err := decodeAndVerify("event_wave_e4_catalog.json", manifest.ArtifactSHA256s, &eventWaveE4); err != nil {
		return nil, err
	}
	var eventWaveE5 EventWaveE5Catalog
	if err := decodeAndVerify("event_wave_e5_catalog.json", manifest.ArtifactSHA256s, &eventWaveE5); err != nil {
		return nil, err
	}
	var eventSevenLogin EventSevenLoginCatalog
	if err := decodeAndVerify("event_sevenlogin_catalog.json", manifest.ArtifactSHA256s, &eventSevenLogin); err != nil {
		return nil, err
	}
	var eventOpenService EventOpenServiceCatalog
	if err := decodeAndVerify("event_openservice_catalog.json", manifest.ArtifactSHA256s, &eventOpenService); err != nil {
		return nil, err
	}
	var eventSkinconsume EventSkinconsumeCatalog
	if err := decodeAndVerify("event_skinconsume_catalog.json", manifest.ArtifactSHA256s, &eventSkinconsume); err != nil {
		return nil, err
	}
	var eventSolarwheel EventSolarwheelCatalog
	if err := decodeAndVerify("event_solarwheel_catalog.json", manifest.ArtifactSHA256s, &eventSolarwheel); err != nil {
		return nil, err
	}
	var eventMoonwheel EventMoonwheelCatalog
	if err := decodeAndVerify("event_moonwheel_catalog.json", manifest.ArtifactSHA256s, &eventMoonwheel); err != nil {
		return nil, err
	}
	var eventPetgift EventPetgiftCatalog
	if err := decodeAndVerify("event_petgift_catalog.json", manifest.ArtifactSHA256s, &eventPetgift); err != nil {
		return nil, err
	}
	var eventNewDate EventNewDateCatalog
	if err := decodeAndVerify("event_newdate_catalog.json", manifest.ArtifactSHA256s, &eventNewDate); err != nil {
		return nil, err
	}
	var eventNewSevenLogin EventNewSevenLoginCatalog
	if err := decodeAndVerify("event_newsevenlogin_catalog.json", manifest.ArtifactSHA256s, &eventNewSevenLogin); err != nil {
		return nil, err
	}
	var eventZhuge EventZhugeCatalog
	if err := decodeAndVerify("event_zhuge_catalog.json", manifest.ArtifactSHA256s, &eventZhuge); err != nil {
		return nil, err
	}
	catalog := &Catalog{
		GodsTrial:                godsTrial,
		Adventure:                adventure,
		Dodgeball:                dodgeball,
		Memoir:                   memoir,
		PetCampaign:              petCampaign,
		Workplace:                workplace,
		March:                    march,
		Campaign:                 campaign,
		Summon:                   summon,
		TopFloor:                 topFloor,
		OneOnOne:                 oneOnOne,
		League:                   league,
		Arena:                    arena,
		ConquerMode:              conquerMode,
		Achievement:              achievement,
		Privilege:                privilege,
		StatInputs:               statInputs,
		StatRules:                statRules,
		ConquerInputs:            conquerInputs,
		EvolutionInputs:          evolutionInputs,
		SpiritInputs:             spiritInputs,
		ElementInputs:            elementInputs,
		InscriptionInputs:        inscriptionInputs,
		CourseInputs:             courseInputs,
		BookInputs:               bookInputs,
		Workshop:                 workshopInputs,
		Administrator:            administratorInputs,
		DormInputs:               dormInputs,
		LibraryInputs:            libraryInputs,
		PlayerDisplay:            playerDisplay,
		PublicShowcase:           publicShowcase,
		PublicProfile:            publicProfile,
		GuildInvite:              invite,
		GuildBroadcast:           broadcast,
		SocialGift:               socialGift,
		SocialInputs:             socialInputs,
		Emoticons:                emoticons,
		EventLvbu:                eventLvbu,
		EventRecharge:            eventRecharge,
		EventRechargeboard:       eventRechargeboard,
		EventWaveE2:              eventWaveE2,
		EventWaveE4:              eventWaveE4,
		EventWaveE5:              eventWaveE5,
		EventSevenLogin:          eventSevenLogin,
		EventOpenService:         eventOpenService,
		EventSkinconsume:         eventSkinconsume,
		EventSolarwheel:          eventSolarwheel,
		EventMoonwheel:           eventMoonwheel,
		EventPetgift:             eventPetgift,
		EventNewDate:             eventNewDate,
		EventNewSevenLogin:       eventNewSevenLogin,
		EventZhuge:               eventZhuge,
		Manifest:                 manifest,
		Resources:                resources,
		ItemPresentation:         itemPresentation,
		PlayerProgression:        progression,
		FunctionGates:            functions,
		Objectives:               objectives,
		HeroCore:                 heroCore,
		PetCore:                  petCore,
		PetAcquisition:           petAcquisition,
		PetProgression:           petProgression,
		EquipmentPrimitives:      equipmentPrimitives,
		HeroEquipment:            heroEquipment,
		SuperEquipment:           superEquipment,
		PetEquipment:             petEquipment,
		PetPromotionRestoration:  petPromotionRestoration,
		HeroFumo:                 heroFumo,
		HeroPromotionRestoration: heroPromotionRestoration,
		Practice:                 practice,
		Appearance:               appearance,
	}
	if err := validateCatalog(catalog); err != nil {
		return nil, err
	}
	return catalog, nil
}

func decodeAndVerify(name string, hashes map[string]string, dst any) error {
	want, ok := hashes[name]
	if !ok || want == "" {
		return fmt.Errorf("builtin content: manifest missing hash for %s", name)
	}
	b, err := GeneratedFile(name)
	if err != nil {
		return err
	}
	sum := sha256.Sum256(b)
	if got := hex.EncodeToString(sum[:]); got != want {
		return fmt.Errorf("builtin content: %s SHA-256 mismatch: want %s got %s", name, want, got)
	}
	if err := json.Unmarshal(b, dst); err != nil {
		return fmt.Errorf("builtin content: decode %s: %w", name, err)
	}
	return nil
}

func validateManifest(raw []byte, manifest *Manifest) error {
	if manifest.SchemaVersion != SchemaVersion {
		return fmt.Errorf("builtin content: unsupported manifest schema %d", manifest.SchemaVersion)
	}
	if manifest.SourceArchiveSHA256 != ExpectedSourceArchiveSHA256 {
		return fmt.Errorf("builtin content: source archive drift: %s", manifest.SourceArchiveSHA256)
	}
	if manifest.CompilerVersion == "" || manifest.ParserVersion == "" {
		return errors.New("builtin content: compiler/parser version missing")
	}
	if manifest.RevisionDigestScope != "canonical_manifest_without_revision_id" {
		return fmt.Errorf("builtin content: unsupported revision digest scope %q", manifest.RevisionDigestScope)
	}
	if len(manifest.RevisionID) != 64 {
		return fmt.Errorf("builtin content: invalid revision id length %d", len(manifest.RevisionID))
	}
	if _, err := hex.DecodeString(manifest.RevisionID); err != nil || strings.ToLower(manifest.RevisionID) != manifest.RevisionID {
		return fmt.Errorf("builtin content: revision id must be lowercase SHA-256 hex")
	}
	expectedSources, expectedArtifacts := 71, 23
	if manifest.CompilerVersion == "i7b6a-player-display" {
		expectedSources, expectedArtifacts = 75, 24
	}
	if manifest.CompilerVersion == "i7c2b-library-inputs" {
		expectedSources, expectedArtifacts = 85, 25
	}
	if manifest.CompilerVersion == "i7c2c-dorm-inputs" {
		expectedSources, expectedArtifacts = 94, 26
	}
	if manifest.CompilerVersion == "i7c2d-book-inputs" {
		expectedSources, expectedArtifacts = 112, 27
	}
	if manifest.CompilerVersion == "i7c2e-course-inputs" {
		expectedSources, expectedArtifacts = 143, 28
	}
	if manifest.CompilerVersion == "i7c2f-inscription-inputs" {
		expectedSources, expectedArtifacts = 158, 29
	}
	if manifest.CompilerVersion == "i7c2g-element-inputs" {
		expectedSources, expectedArtifacts = 167, 30
	}
	if manifest.CompilerVersion == "i7c2h-spirit-inputs" {
		expectedSources, expectedArtifacts = 194, 31
	}
	if manifest.CompilerVersion == "i7c2i-evolution-inputs" {
		expectedSources, expectedArtifacts = 198, 32
	}
	if manifest.CompilerVersion == "i7c2j-conquer-inputs" {
		expectedSources, expectedArtifacts = 208, 33
	}
	if manifest.CompilerVersion == "i7c3a-stat-rules" {
		expectedSources, expectedArtifacts = 219, 34
	}
	if manifest.CompilerVersion == "i7c3b-stat-inputs" {
		expectedSources, expectedArtifacts = 220, 35
	}
	if manifest.CompilerVersion == "i7c4a-cosmetic-privilege" {
		expectedSources, expectedArtifacts = 220, 36
	}
	if manifest.CompilerVersion == "i7c4b-achievement-facts" {
		expectedSources, expectedArtifacts = 229, 37
	}
	if manifest.CompilerVersion == "i7c5b-top-floor" {
		expectedSources, expectedArtifacts = 239, 38
	}
	if manifest.CompilerVersion == "i7c5c-one-on-one" {
		expectedSources, expectedArtifacts = 250, 39
	}
	if manifest.CompilerVersion == "i7c5d-arena" {
		expectedSources, expectedArtifacts = 266, 40
	}
	if manifest.CompilerVersion == "i7c5f-league" {
		expectedSources, expectedArtifacts = 286, 42
	}
	if manifest.CompilerVersion == "i7c4fa-achievement-ap" {
		expectedSources, expectedArtifacts = 286, 42
	}
	if manifest.CompilerVersion == "i7c6-cosmetic-origins" {
		expectedSources, expectedArtifacts = 286, 42
	}
	if manifest.CompilerVersion == "i9-3a-campaign" || manifest.CompilerVersion == "i9-3c-campaign-awards" {
		expectedSources, expectedArtifacts = 291, 43
	}
	if manifest.CompilerVersion == "i7c5e-conquer" {
		expectedSources, expectedArtifacts = 267, 41
	}
	if manifest.CompilerVersion == "i9-3d-campaign-trials" {
		expectedSources, expectedArtifacts = 303, 43
	}
	if manifest.CompilerVersion == "i9-3e-gacha" || manifest.CompilerVersion == "i9-3f-premium-gacha" || manifest.CompilerVersion == "i9-3-vending-juice" {
		expectedSources, expectedArtifacts = 309, 44
	}
	if manifest.CompilerVersion == "i9-4a-missions" || manifest.CompilerVersion == "i9-4a-mission-reconciliation" {
		expectedSources, expectedArtifacts = 314, 44
	}
	if manifest.CompilerVersion == "i9-4b-activity" || manifest.CompilerVersion == "i9-4b-inscription-missions" {
		expectedSources, expectedArtifacts = 319, 44
	}
	if manifest.CompilerVersion == "i9-4d-awakening" {
		expectedSources, expectedArtifacts = 332, 44
	}
	if manifest.CompilerVersion == "i9-4c-signin" {
		expectedSources, expectedArtifacts = 324, 44
	}
	if manifest.CompilerVersion == "i9-7a-top-floor-task" {
		expectedSources, expectedArtifacts = 380, 50
	}
	if manifest.CompilerVersion == "i9-6-memoir-report-wave" {
		expectedSources, expectedArtifacts = 377, 50
	}
	if manifest.CompilerVersion == "i9-6b-dodgeball" {
		expectedSources, expectedArtifacts = 361, 49
	}
	if manifest.CompilerVersion == "i9-6a-gods-trial" {
		expectedSources, expectedArtifacts = 350, 48
	}
	if manifest.CompilerVersion == "i9-5c-petcampaign" {
		expectedSources, expectedArtifacts = 350, 47
	}
	if manifest.CompilerVersion == "i9-5b-workplace" {
		expectedSources, expectedArtifacts = 343, 46
	}
	if manifest.CompilerVersion == "i9-5a-march" {
		expectedSources, expectedArtifacts = 335, 45
	}
	if manifest.CompilerVersion == "i9-7-stage-merge" || manifest.CompilerVersion == "i9-7b-tournament-casual" || manifest.CompilerVersion == "i9-7c-friend-fight" || manifest.CompilerVersion == "i9-7d-pvp-residuals" {
		expectedSources, expectedArtifacts = 384, 50
	}
	if manifest.CompilerVersion == "i9-8a-world-boss" {
		expectedSources, expectedArtifacts = 386, 51
	}
	if manifest.CompilerVersion == "i9-8b-illusion" {
		expectedSources, expectedArtifacts = 389, 52
	}
	if manifest.CompilerVersion == "i9-8c-occult" {
		expectedSources, expectedArtifacts = 391, 53
	}
	if manifest.CompilerVersion == "i9-8d-adventure" || manifest.CompilerVersion == "i9-9a-guild-tea" {
		expectedSources, expectedArtifacts = 395, 54
	}
	if manifest.CompilerVersion == "i9-9c-guild-campaign" {
		expectedSources, expectedArtifacts = 404, 55
	}
	if manifest.CompilerVersion == "i9-10b-dialog-metadata" {
		expectedSources, expectedArtifacts = 545, 55
	}
	if manifest.CompilerVersion == "i9-10e-social-content" {
		expectedSources, expectedArtifacts = 407, 56
	}
	if manifest.CompilerVersion == "i9-10-social-library-integration" {
		expectedSources, expectedArtifacts = 548, 56
	}
	if manifest.CompilerVersion == "i9-10-event-centre-buildings" {
		expectedSources, expectedArtifacts = 422, 55
	}
	if manifest.CompilerVersion == "i9-10a-workshop-integration" {
		expectedSources, expectedArtifacts = 566, 58
	}
	if manifest.CompilerVersion == "i9-10f-occult-score" {
		expectedSources, expectedArtifacts = 566, 58
	}
	if manifest.CompilerVersion == "repair-l1-campaign-assist" {
		expectedSources, expectedArtifacts = 566, 58
	}
	if manifest.CompilerVersion == "i9-11b-items-energy" {
		expectedSources, expectedArtifacts = 566, 59
	}
	if manifest.CompilerVersion == "i9-11a-hero-assets" {
		expectedSources, expectedArtifacts = 566, 59
	}
	if manifest.CompilerVersion == "i9-11c-core-shops" {
		expectedSources, expectedArtifacts = 597, 60
	}
	if manifest.CompilerVersion == "i9-11d-compat" {
		expectedSources, expectedArtifacts = 598, 61
	}
	if manifest.CompilerVersion == "i11a-events-gifts" {
		expectedSources, expectedArtifacts = 598, 61
	}
	if manifest.CompilerVersion == "i11a-operator-catalogue" || manifest.CompilerVersion == "i11a-operator-catalogue-skins" || manifest.CompilerVersion == "repair-a225-hidden-mission-badges" || manifest.CompilerVersion == "i11a-awakening-stopgap" {
		expectedSources, expectedArtifacts = 598, 62
	}
	if manifest.CompilerVersion == "i11a-event-lvbu-l1" {
		expectedSources, expectedArtifacts = 609, 63
	}
	if manifest.CompilerVersion == "i11a-event-recharge-l1" {
		expectedSources, expectedArtifacts = 611, 64
	}
	if manifest.CompilerVersion == "i11a-event-skinconsume-l1" {
		expectedSources, expectedArtifacts = 612, 65
	}
	if manifest.CompilerVersion == "i11a-event-zhuge-l1" {
		expectedSources, expectedArtifacts = 623, 65
	}
	if manifest.CompilerVersion == "i11a-event-skinconsume-zhuge-l1" {
		expectedSources, expectedArtifacts = 624, 66
	}
	if manifest.CompilerVersion == "i11a-event-rechargeboard-content-v1" {
		expectedSources, expectedArtifacts = 627, 67
	}
	if manifest.CompilerVersion == "i11a-event-x33-complete-v1" {
		expectedSources, expectedArtifacts = 636, 70
	}
	if manifest.CompilerVersion == "i11a-event-wave-e1-complete-v1" || manifest.CompilerVersion == "i11a-event-wave-e2b-v1" {
		expectedSources, expectedArtifacts = 640, 73
	}
	if manifest.CompilerVersion == "i11a-event-wave-e2a-v1" || manifest.CompilerVersion == "i11a-event-wave-e2-complete-v1" {
		expectedSources, expectedArtifacts = 646, 74
	}
	if manifest.CompilerVersion == "i11a-event-wave-e4-complete-v1" {
		expectedSources, expectedArtifacts = 652, 75
	}
	if manifest.CompilerVersion == "i11a-event-wave-e5-complete-v1" {
		expectedSources, expectedArtifacts = 661, 76
	}
	if manifest.CompilerVersion == "i11a-event-wave-e6-moonwheel-v1" {
		expectedSources, expectedArtifacts = 666, 77
	}
	if manifest.CompilerVersion == "i10-hero-sell-award-v1" {
		expectedSources, expectedArtifacts = 666, 78
	}
	if manifest.CompilerVersion == "i10-vip-giftbag-v1" {
		expectedSources, expectedArtifacts = 670, 78
	}
	if len(manifest.Sources) != expectedSources {
		return fmt.Errorf("builtin content: expected %d source records, got %d", expectedSources, len(manifest.Sources))
	}
	if len(manifest.ArtifactSHA256s) != expectedArtifacts {
		return fmt.Errorf("builtin content: expected %d hashed payload artifacts, got %d", expectedArtifacts, len(manifest.ArtifactSHA256s))
	}

	var basis map[string]any
	if err := json.Unmarshal(raw, &basis); err != nil {
		return fmt.Errorf("builtin content: decode manifest basis: %w", err)
	}
	delete(basis, "revision_id")
	canonical, err := json.Marshal(basis)
	if err != nil {
		return fmt.Errorf("builtin content: encode manifest basis: %w", err)
	}
	sum := sha256.Sum256(canonical)
	if got := hex.EncodeToString(sum[:]); got != manifest.RevisionID {
		return fmt.Errorf("builtin content: revision digest mismatch: want %s got %s", manifest.RevisionID, got)
	}
	return nil
}

func validateCatalog(c *Catalog) error {
	if err := c.ItemPresentation.Validate(); err != nil {
		return err
	}
	if err := c.GodsTrial.Validate(); err != nil {
		return err
	}
	if err := c.Adventure.Validate(); err != nil {
		return err
	}
	if err := c.Memoir.Validate(); err != nil {
		return err
	}
	if err := c.Dodgeball.Validate(); err != nil {
		return err
	}
	if err := c.PetCampaign.Validate(); err != nil {
		return err
	}
	if err := c.Workplace.Validate(); err != nil {
		return err
	}
	if err := c.March.Validate(); err != nil {
		return err
	}
	if err := c.Campaign.Validate(); err != nil {
		return err
	}
	if err := c.Summon.Validate(); err != nil {
		return err
	}
	if err := c.TopFloor.Validate(); err != nil {
		return err
	}
	if err := c.OneOnOne.Validate(); err != nil {
		return err
	}
	if err := c.League.Validate(); err != nil {
		return err
	}
	if err := c.Arena.Validate(); err != nil {
		return err
	}
	if err := c.ConquerMode.Validate(); err != nil {
		return err
	}
	if err := c.Achievement.Validate(); err != nil {
		return err
	}
	if err := c.Privilege.Validate(); err != nil {
		return err
	}
	if err := c.StatInputs.Validate(); err != nil {
		return err
	}
	if err := c.StatRules.Validate(); err != nil {
		return err
	}
	if err := c.ConquerInputs.Validate(); err != nil {
		return err
	}
	if err := c.EvolutionInputs.Validate(); err != nil {
		return err
	}
	if err := c.SpiritInputs.Validate(); err != nil {
		return err
	}
	if err := c.ElementInputs.Validate(); err != nil {
		return err
	}
	if err := c.InscriptionInputs.Validate(); err != nil {
		return err
	}
	if err := c.CourseInputs.Validate(); err != nil {
		return err
	}
	if err := c.Workshop.Validate(); err != nil {
		return err
	}
	if err := c.Administrator.Validate(); err != nil {
		return err
	}
	if err := c.BookInputs.Validate(); err != nil {
		return err
	}
	if err := c.DormInputs.Validate(); err != nil {
		return err
	}
	if err := c.LibraryInputs.Validate(); err != nil {
		return err
	}
	if e := c.PlayerDisplay.Validate(); e != nil {
		return e
	}
	if e := c.PublicShowcase.Validate(); e != nil {
		return e
	}
	if e := c.PublicProfile.Validate(); e != nil {
		return e
	}
	if err := c.GuildInvite.Validate(); err != nil {
		return err
	}
	if err := c.GuildBroadcast.Validate(); err != nil {
		return err
	}
	if err := c.SocialGift.Validate(); err != nil {
		return err
	}
	if err := c.SocialInputs.Validate(); err != nil {
		return err
	}
	if err := c.EventLvbu.Validate(); err != nil {
		return err
	}
	if err := c.EventRecharge.Validate(); err != nil {
		return err
	}
	if err := c.EventRechargeboard.Validate(); err != nil {
		return err
	}
	if err := c.EventWaveE2.Validate(); err != nil {
		return err
	}
	if err := c.EventWaveE4.Validate(); err != nil {
		return err
	}
	if err := c.EventSevenLogin.Validate(); err != nil {
		return err
	}
	if err := c.EventOpenService.Validate(); err != nil {
		return err
	}
	if err := c.EventSkinconsume.Validate(); err != nil {
		return err
	}
	if err := c.EventSolarwheel.Validate(); err != nil {
		return err
	}
	if err := c.EventMoonwheel.Validate(); err != nil {
		return err
	}
	if err := c.EventPetgift.Validate(); err != nil {
		return err
	}
	if err := c.EventNewDate.Validate(); err != nil {
		return err
	}
	if err := c.EventNewSevenLogin.Validate(); err != nil {
		return err
	}
	if err := c.EventZhuge.Validate(); err != nil {
		return err
	}

	if c.Emoticons.SchemaVersion != SchemaVersion || c.Emoticons.Source != "data/tables/emoticon.lua" || len(c.Emoticons.Definitions) != 85 {
		return errors.New("builtin content: emoticon schema/source/count drift")
	}
	lastEmoticon := int64(0)
	free := 0
	paidItems := map[int64]bool{}
	for _, e := range c.Emoticons.Definitions {
		if e.ID <= lastEmoticon || e.ItemID < 0 {
			return errors.New("builtin content: emoticon identity drift")
		}
		lastEmoticon = e.ID
		if e.ItemID == 0 {
			free++
			continue
		}
		qualified := false
		for _, r := range c.Resources.Resources {
			if r.ItemID == e.ItemID && r.Class == "STACK_ITEM" && r.SettlementActivation == "ENABLED_R4" && r.StackCap == 1 {
				qualified = true
			}
		}
		if !qualified {
			return errors.New("builtin content: emoticon item unqualified")
		}
		paidItems[e.ItemID] = true
	}
	if free != 25 || len(paidItems) != 47 {
		return errors.New("builtin content: emoticon entitlement counts drift")
	}

	if c.Resources.SchemaVersion != SchemaVersion || c.PlayerProgression.SchemaVersion != SchemaVersion || c.FunctionGates.SchemaVersion != SchemaVersion || c.Objectives.SchemaVersion != SchemaVersion || c.HeroCore.SchemaVersion != SchemaVersion || c.PetCore.SchemaVersion != SchemaVersion || c.PetAcquisition.SchemaVersion != SchemaVersion || c.PetProgression.SchemaVersion != SchemaVersion || c.EquipmentPrimitives.SchemaVersion != SchemaVersion || c.HeroEquipment.SchemaVersion != SchemaVersion || c.SuperEquipment.SchemaVersion != SchemaVersion || c.PetEquipment.SchemaVersion != SchemaVersion || c.PetPromotionRestoration.SchemaVersion != SchemaVersion || c.HeroFumo.SchemaVersion != SchemaVersion || c.HeroPromotionRestoration.SchemaVersion != SchemaVersion || c.Practice.SchemaVersion != SchemaVersion || c.Appearance.SchemaVersion != SchemaVersion {
		return errors.New("builtin content: payload schema version mismatch")
	}
	if c.Appearance.Source != "CA7 exact src_64 Character appearance content facts" || len(c.Appearance.QualifiedSkinDefinitions) != 262 || len(c.Appearance.QualifiedSkinAcquisitionItems) != 264 || len(c.Appearance.PaidLIVEDefinitions) != 12 || len(c.Appearance.PetHomeStyleDefinitions) != 4 {
		return errors.New("builtin content: CA7 appearance source/count drift")
	}
	lastAppearanceModel := int64(0)
	skillBearingAppearance := 0
	appearanceModels := make(map[int64]int64, 262)
	for _, row := range c.Appearance.QualifiedSkinDefinitions {
		if row.ModelID <= lastAppearanceModel || row.HeroOriginTableID <= 0 || row.SourceSkinID <= 0 || row.SkinSkillID < 0 {
			return errors.New("builtin content: invalid/sort-drift CA7 skin definition")
		}
		lastAppearanceModel = row.ModelID
		appearanceModels[row.ModelID] = row.HeroOriginTableID
		if row.SkinSkillID > 0 {
			skillBearingAppearance++
		}
	}
	if skillBearingAppearance != 225 {
		return errors.New("builtin content: CA7 skin-skill count drift")
	}
	lastAppearanceItem := int64(0)
	timedAppearanceItems := 0
	for _, row := range c.Appearance.QualifiedSkinAcquisitionItems {
		if row.ItemID <= lastAppearanceItem || row.ModelID <= 0 || row.HeroOriginTableID <= 0 || appearanceModels[row.ModelID] != row.HeroOriginTableID {
			return errors.New("builtin content: invalid/sort-drift CA7 skin acquisition item")
		}
		lastAppearanceItem = row.ItemID
		if row.DurationSeconds != nil {
			if *row.DurationSeconds != 259200 {
				return errors.New("builtin content: CA7 timed skin duration drift")
			}
			timedAppearanceItems++
		}
	}
	if timedAppearanceItems != 2 {
		return errors.New("builtin content: CA7 timed skin item count drift")
	}
	lastLIVEModel := int64(0)
	for _, row := range c.Appearance.PaidLIVEDefinitions {
		if row.ModelID <= lastLIVEModel || row.HeroOriginTableID <= 0 || row.CrystalCost <= 0 || row.ActivationItemID != 50005171 || row.ActivationItemCount <= 0 {
			return errors.New("builtin content: invalid/sort-drift CA7 paid LIVE definition")
		}
		lastLIVEModel = row.ModelID
	}
	lastPetStyle := int64(0)
	for _, row := range c.Appearance.PetHomeStyleDefinitions {
		if row.StyleItemID <= lastPetStyle || row.PetOriginTableID <= 0 {
			return errors.New("builtin content: invalid/sort-drift CA7 Pet-style definition")
		}
		lastPetStyle = row.StyleItemID
	}

	if c.PlayerProgression.Source != "data/tables/player.lua" {
		return fmt.Errorf("builtin content: unexpected progression source %q", c.PlayerProgression.Source)
	}
	if c.FunctionGates.Source != "data/tables/function.lua" {
		return fmt.Errorf("builtin content: unexpected function source %q", c.FunctionGates.Source)
	}
	if err := validateMissions(c.Objectives); err != nil {
		return err
	}
	if c.HeroCore.Source != "CA2 exact src_64 Hero core" || len(c.HeroCore.Templates) != 568 || len(c.HeroCore.ExpItems) != 5 || len(c.HeroCore.ExpRows) != 100 || len(c.HeroCore.NormalStarRows) != 5 || len(c.HeroCore.SuperStarRows) != 10 || len(c.HeroCore.SuperPrerequisites) != 70 || len(c.HeroCore.AcquisitionItems) != 291 {
		return errors.New("builtin content: CA2 Hero core source/count drift")
	}
	lastHero := int64(0)
	origins := make(map[int64]struct{}, 291)
	if c.HeroCore.RawSkillSeedPolicyID != "I7C2A_V1_RAW_SKILL_SEED_V1" || c.HeroCore.ChoicePolicyID != "I7C2A_V1_KONGMING_CHOICE_V1" {
		return errors.New("builtin content: raw Hero skill policy drift")
	}
	for _, h := range c.HeroCore.Templates {
		if len(h.SkillSlots) != 6 {
			return errors.New("builtin content: Hero skill slot shape")
		}
		for _, slot := range h.SkillSlots {
			if len(slot.ChoiceIDs) == 0 || len(slot.ChoiceIDs) != len(slot.BookItemIDs) || slot.DefaultID != slot.ChoiceIDs[0] {
				return errors.New("builtin content: Hero skill choices shape")
			}
			for i, id := range slot.ChoiceIDs {
				if id < 0 || slot.BookItemIDs[i] < 0 {
					return errors.New("builtin content: negative Hero skill ID")
				}
			}
		}
		if h.TableID <= lastHero || h.OriginTableID <= 0 || (h.HeroKind != "NORMAL" && h.HeroKind != "SUPER") || h.InitialStar <= 0 {
			return errors.New("builtin content: invalid/sort-drift Hero template")
		}
		lastHero = h.TableID
		if h.TableID == h.OriginTableID {
			origins[h.OriginTableID] = struct{}{}
		}
	}
	for _, a := range c.HeroCore.AcquisitionItems {
		if a.ItemID <= 0 || a.OriginTableID <= 0 {
			return errors.New("builtin content: invalid Hero acquisition mapping")
		}
	}
	wantHeroExp := []HeroExpItem{{50001001, 60}, {50001002, 300}, {50001004, 1500}, {50001005, 7500}, {50005182, 10000}}
	for i, x := range c.HeroCore.ExpItems {
		if i >= len(wantHeroExp) || x != wantHeroExp[i] {
			return errors.New("builtin content: Hero EXP item/value drift")
		}
	}
	if c.PetCore.Source != "CA3-1 exact src_64 Pet core" || len(c.PetCore.Templates) != 54 {
		return errors.New("builtin content: CA3-1 Pet core source/count drift")
	}
	lastPet := int64(0)
	petOrigins := make(map[int64]int, 27)
	baseAwaken := make(map[int64]int64, 27)
	for _, x := range c.PetCore.Templates {
		if x.TableID <= lastPet || x.OriginTableID <= 0 || x.InitialStar <= 0 || x.InitialStar > 5 {
			return errors.New("builtin content: invalid/sort-drift Pet template")
		}
		lastPet = x.TableID
		if x.IsAwakened {
			if x.TableID == x.OriginTableID || x.AwakenTableID != 0 {
				return errors.New("builtin content: invalid awakened Pet lineage")
			}
		} else {
			if x.TableID != x.OriginTableID || x.AwakenTableID <= 0 {
				return errors.New("builtin content: invalid base Pet lineage")
			}
			baseAwaken[x.OriginTableID] = x.AwakenTableID
		}
		petOrigins[x.OriginTableID]++
	}
	if len(petOrigins) != 27 || len(baseAwaken) != 27 {
		return errors.New("builtin content: Pet origin-family drift")
	}
	for _, x := range c.PetCore.Templates {
		if petOrigins[x.OriginTableID] != 2 {
			return errors.New("builtin content: Pet lineage member-count drift")
		}
		if x.IsAwakened && baseAwaken[x.OriginTableID] != x.TableID {
			return errors.New("builtin content: Pet awaken-pair drift")
		}
	}
	if c.PetAcquisition.Source != "CA3-2 exact src_64 Pet acquisition/incubation" || len(c.PetAcquisition.Templates) != 27 {
		return errors.New("builtin content: CA3-2 Pet acquisition source/count drift")
	}
	wantFragmentCosts := map[string]int64{"1": 10, "2": 30, "3": 80, "4": 180, "5": 330}
	if len(c.PetAcquisition.Policy.FragmentCostsByInitialStar) != len(wantFragmentCosts) {
		return errors.New("builtin content: Pet fragment-cost policy drift")
	}
	for k, want := range wantFragmentCosts {
		if c.PetAcquisition.Policy.FragmentCostsByInitialStar[k] != want {
			return errors.New("builtin content: Pet fragment-cost policy drift")
		}
	}
	if c.PetAcquisition.Policy.StarterEggItemID != 50001050 || c.PetAcquisition.Policy.HatchCostParam != 12960000 {
		return errors.New("builtin content: Pet starter/hatch policy drift")
	}
	baseByID := make(map[int64]PetTemplate, 27)
	for _, x := range c.PetCore.Templates {
		if !x.IsAwakened {
			baseByID[x.TableID] = x
		}
	}
	lastAcquisitionPet := int64(0)
	seenAcquisitionOrigins := make(map[int64]struct{}, 27)
	starterFound := false
	for _, x := range c.PetAcquisition.Templates {
		base, ok := baseByID[x.TableID]
		if !ok || x.TableID <= lastAcquisitionPet || x.OriginTableID != x.TableID || x.OriginTableID != base.OriginTableID || x.InitialStar != base.InitialStar {
			return errors.New("builtin content: invalid/sort-drift Pet acquisition template")
		}
		lastAcquisitionPet = x.TableID
		if _, exists := seenAcquisitionOrigins[x.OriginTableID]; exists {
			return errors.New("builtin content: duplicate Pet acquisition origin")
		}
		seenAcquisitionOrigins[x.OriginTableID] = struct{}{}
		if x.EggItemID <= 0 || x.EssenceItemID <= 0 || x.FragmentCount != wantFragmentCosts[fmt.Sprint(x.InitialStar)] || x.HatchSeconds != 86400 || x.SummonType != 4 {
			return errors.New("builtin content: Pet acquisition field drift")
		}
		if x.EggItemID == c.PetAcquisition.Policy.StarterEggItemID {
			starterFound = true
		}
	}
	if len(seenAcquisitionOrigins) != 27 || !starterFound {
		return errors.New("builtin content: Pet acquisition origin/starter drift")
	}

	if c.PetProgression.Source != "CA3-3 exact src_64 Pet progression" || len(c.PetProgression.Templates) != 54 || len(c.PetProgression.SkillSlots) != 270 || len(c.PetProgression.ExpRows) != 100 || len(c.PetProgression.ExpItems) != 3 || len(c.PetProgression.SkillBooks) != 130 || len(c.PetProgression.SlotPolicy) != 5 || len(c.PetProgression.EvolutionRows) != 4 {
		return errors.New("builtin content: CA3-3 Pet progression source/count drift")
	}
	if c.PetProgression.Policy.SkillBookItemID != 50001090 {
		return errors.New("builtin content: Pet Skill Book item drift")
	}
	for i, row := range c.PetProgression.ExpRows {
		if row.Level != int64(i+1) || row.TotalExp < 0 || (i > 0 && row.TotalExp < c.PetProgression.ExpRows[i-1].TotalExp) {
			return errors.New("builtin content: Pet EXP progression drift")
		}
	}
	if c.PetProgression.ExpRows[99].TotalExp != 1980095 {
		return errors.New("builtin content: Pet EXP cap drift")
	}
	for i, row := range c.PetProgression.SkillBooks {
		lev := int64(i + 1)
		if row.EffectiveLevel != lev || row.BookCount != (lev+9)/10 {
			return errors.New("builtin content: Pet Skill Book curve drift")
		}
	}
	wantSlot := []PetSkillSlotPolicy{{0, 1, false, 1}, {0, 2, false, 2}, {20, 4, false, 3}, {40, 7, false, 4}, {60, 0, true, 5}}
	for i, want := range wantSlot {
		if c.PetProgression.SlotPolicy[i] != want {
			return errors.New("builtin content: Pet skill-slot policy drift")
		}
	}
	wantEvolution := []PetEvolutionRow{{20, 2}, {50, 3}, {100, 4}, {150, 5}}
	for i, want := range wantEvolution {
		if c.PetProgression.EvolutionRows[i] != want {
			return errors.New("builtin content: Pet evolution curve drift")
		}
	}
	forms := make(map[int64]PetProgressionTemplate, 54)
	for _, row := range c.PetProgression.Templates {
		if row.TableID <= 0 || row.StoneItemID <= 0 {
			return errors.New("builtin content: invalid Pet progression template")
		}
		forms[row.TableID] = row
	}
	counts := make(map[int64]int, 54)
	for _, row := range c.PetProgression.SkillSlots {
		if _, ok := forms[row.TableID]; !ok || row.Slot < 1 || row.Slot > 5 || row.SourceSkillID < 0 || (row.StarBonus != 0 && row.StarBonus != 10) {
			return errors.New("builtin content: invalid Pet source-skill slot")
		}
		counts[row.TableID]++
	}
	for id := range forms {
		if counts[id] != 5 {
			return errors.New("builtin content: Pet source-skill arity drift")
		}
	}

	lastKey := ""
	seenItems := make(map[int64]struct{})
	byKey := make(map[string]ResourceDefinition, len(c.Resources.Resources))
	for i, row := range c.Resources.Resources {
		if row.DefinitionKey == "" || row.Class == "" || row.CatalogStatus == "" || row.SettlementActivation == "" {
			return fmt.Errorf("builtin content: incomplete resource row %d", i)
		}
		if i > 0 && row.DefinitionKey <= lastKey {
			return fmt.Errorf("builtin content: resource definitions not strictly sorted at %q", row.DefinitionKey)
		}
		lastKey = row.DefinitionKey
		if _, exists := byKey[row.DefinitionKey]; exists {
			return fmt.Errorf("builtin content: duplicate definition key %q", row.DefinitionKey)
		}
		byKey[row.DefinitionKey] = row
		if row.ItemID != 0 {
			if _, exists := seenItems[row.ItemID]; exists {
				return fmt.Errorf("builtin content: duplicate item id %d", row.ItemID)
			}
			seenItems[row.ItemID] = struct{}{}
		}
	}

	mustResource := func(key, class, activation string) (ResourceDefinition, error) {
		row, ok := byKey[key]
		if !ok {
			return ResourceDefinition{}, fmt.Errorf("builtin content: missing required resource %q", key)
		}
		if row.Class != class || row.SettlementActivation != activation {
			return ResourceDefinition{}, fmt.Errorf("builtin content: resource %q class/activation drift", key)
		}
		return row, nil
	}
	coin, err := mustResource("scalar_currency:friendship_coin", "SCALAR_CURRENCY", "ENABLED_R4")
	if err != nil || coin.SourceAssetID != nil || coin.ItemID != 0 {
		return errors.New("builtin content: named Friendship Coin identity drift")
	}
	mana, err := mustResource("scalar_currency:mana", "SCALAR_CURRENCY", "ENABLED_R4")
	if err != nil {
		return err
	}
	crystal, err := mustResource("scalar_currency:crystal", "SCALAR_CURRENCY", "ENABLED_R4")
	if err != nil {
		return err
	}
	if mana.SourceAssetID == nil || *mana.SourceAssetID != -2 || crystal.SourceAssetID == nil || *crystal.SourceAssetID != -1 {
		return errors.New("builtin content: Mana/Crystal source asset identity drift")
	}
	energy, err := mustResource("temporal:energy", "TEMPORAL", "ENABLED_R5")
	if err != nil {
		return err
	}
	spirit, err := mustResource("temporal:spirit_energy", "TEMPORAL", "ENABLED_R5")
	if err != nil {
		return err
	}
	skill, err := mustResource("temporal:skill_point", "TEMPORAL", "ENABLED_R5")
	if err != nil {
		return err
	}
	invitation, err := mustResource("temporal:invitation", "TEMPORAL", "FAIL_CLOSED")
	if err != nil {
		return err
	}
	if energy.RegenSeconds != 300 || energy.CapRule != "PLAYER_LEVEL_ENERGY" {
		return errors.New("builtin content: Energy temporal definition drift")
	}
	if spirit.RegenSeconds != 360 || spirit.CapRule != "STATIC" || spirit.StaticCap != 180 {
		return errors.New("builtin content: Spirit Energy temporal definition drift")
	}
	if skill.RegenSeconds != 300 || skill.CapRule != "VIP_PLUS_MONTHLY_PRIVILEGE" {
		return errors.New("builtin content: Skill Point temporal definition drift")
	}
	if invitation.RegenSeconds != 1800 || invitation.CapRule != "UNRESOLVED" {
		return errors.New("builtin content: Invitation temporal definition drift")
	}

	rows := c.PlayerProgression.Rows
	if len(rows) == 0 {
		return errors.New("builtin content: empty player progression")
	}
	var lastTotal int64 = -1
	for i, row := range rows {
		if row.Lev != int64(i+1) {
			return fmt.Errorf("builtin content: non-contiguous player level at index %d: %d", i, row.Lev)
		}
		if row.TotalExp < lastTotal {
			return fmt.Errorf("builtin content: non-monotonic total EXP at level %d", row.Lev)
		}
		lastTotal = row.TotalExp
	}

	exp, err := mustResource("player_exp:exp", "PLAYER_EXP", "ENABLED_R5")
	if err != nil {
		return err
	}
	_ = exp

	if len(c.FunctionGates.Gates) != 99 {
		return fmt.Errorf("builtin content: function gate count drift: %d", len(c.FunctionGates.Gates))
	}
	lastFunctionID := int64(0)
	for _, gate := range c.FunctionGates.Gates {
		if gate.FunctionID <= lastFunctionID || gate.SourceFactKey == "" || gate.RawOpenValue == "" {
			return errors.New("builtin content: invalid function gate catalog")
		}
		if gate.FunctionID == 38 {
			if gate.AnnouncementCapability != "PET_STARTER_CA3" || gate.RequiredLevel == nil || *gate.RequiredLevel != 40 || gate.GateKind != "PURE_LEVEL" {
				return errors.New("builtin content: Pet Function 38 announcement/gate drift")
			}
		} else if gate.FunctionID == 33 {
			if gate.AnnouncementCapability != "CAMPAIGN_FIRST_CLEAR:100007" || gate.RequiredLevel == nil || *gate.RequiredLevel != 7 || gate.GateKind != "PURE_LEVEL" {
				return errors.New("builtin content: Skill Function 33 announcement/gate drift")
			}
		} else if gate.AnnouncementCapability != "NONE" {
			return errors.New("builtin content: unexpected function announcement capability")
		}
		lastFunctionID = gate.FunctionID
		switch gate.GateKind {
		case "PURE_LEVEL":
			if gate.RequiredLevel == nil || *gate.RequiredLevel <= 0 {
				return errors.New("builtin content: invalid pure-level function gate")
			}
		case "UNSUPPORTED_COMPOSITE":
			if gate.RequiredLevel != nil {
				return errors.New("builtin content: composite function gate unexpectedly has level")
			}
		default:
			return fmt.Errorf("builtin content: unknown function gate kind %q", gate.GateKind)
		}
	}

	if c.EquipmentPrimitives.Source != "CA4-1 authoritative app-assets item.lua equipment/composition closure" || len(c.EquipmentPrimitives.RootItemIDs) != 604 || len(c.EquipmentPrimitives.Items) != 1176 || len(c.EquipmentPrimitives.RecipeEdges) != 1934 {
		return errors.New("builtin content: CA4-1 equipment primitive source/count drift")
	}
	itemSet := make(map[int64]EquipmentPrimitive, len(c.EquipmentPrimitives.Items))
	lastEquipmentItem := int64(0)
	rootCount := 0
	for _, x := range c.EquipmentPrimitives.Items {
		if x.ItemID <= lastEquipmentItem || x.ItemID <= 0 || x.RequiredLevel < 0 || x.ComposeMana < 0 {
			return errors.New("builtin content: invalid/sort-drift equipment primitive")
		}
		lastEquipmentItem = x.ItemID
		itemSet[x.ItemID] = x
		if x.SourceItemType == 1 || x.SourceItemType == 8 {
			rootCount++
		}
	}
	if rootCount != 604 {
		return errors.New("builtin content: equipment root type count drift")
	}
	if len(c.EquipmentPrimitives.RootItemIDs) != rootCount {
		return errors.New("builtin content: equipment root list count drift")
	}
	for i, id := range c.EquipmentPrimitives.RootItemIDs {
		if i > 0 && id <= c.EquipmentPrimitives.RootItemIDs[i-1] {
			return errors.New("builtin content: equipment roots not strictly sorted")
		}
		x, ok := itemSet[id]
		if !ok || (x.SourceItemType != 1 && x.SourceItemType != 8) {
			return errors.New("builtin content: invalid equipment root")
		}
	}
	parents := make(map[int64]map[int64]struct{})
	repeatedParents := make(map[int64]struct{})
	lastParent, lastOrdinal := int64(0), int64(0)
	for _, e := range c.EquipmentPrimitives.RecipeEdges {
		if e.ParentItemID <= 0 || e.ComponentItemID <= 0 || e.Ordinal <= 0 || e.ComponentCount <= 0 {
			return errors.New("builtin content: invalid equipment recipe edge")
		}
		if _, ok := itemSet[e.ParentItemID]; !ok {
			return errors.New("builtin content: equipment recipe parent outside closure")
		}
		if _, ok := itemSet[e.ComponentItemID]; !ok {
			return errors.New("builtin content: equipment recipe component outside closure")
		}
		if e.ParentItemID < lastParent || (e.ParentItemID == lastParent && e.Ordinal <= lastOrdinal) {
			return errors.New("builtin content: equipment recipe order drift")
		}
		if e.ParentItemID != lastParent {
			lastParent, lastOrdinal = e.ParentItemID, 0
		}
		lastOrdinal = e.Ordinal
		m := parents[e.ParentItemID]
		if m == nil {
			m = map[int64]struct{}{}
			parents[e.ParentItemID] = m
		}
		if _, exists := m[e.ComponentItemID]; exists {
			repeatedParents[e.ParentItemID] = struct{}{}
		}
		m[e.ComponentItemID] = struct{}{}
	}
	if len(parents) != 797 || len(repeatedParents) != 29 {
		return errors.New("builtin content: equipment recipe topology drift")
	}

	if c.HeroEquipment.Source != "CA4-2 exact src_64 partner.lua Normal-Hero equipment mapping" || len(c.HeroEquipment.Positions) != 53280 {
		return errors.New("builtin content: CA4-2 Hero equipment source/count drift")
	}
	lastHeroTable, lastColor, lastSlot := int64(0), int64(0), int64(0)
	zeroPositions, ordinaryPositions, specialPositions := 0, 0, 0
	ordinaryIDs, specialIDs := map[int64]struct{}{}, map[int64]struct{}{}
	perHero := map[int64]int{}
	for _, x := range c.HeroEquipment.Positions {
		if x.HeroTableID <= 0 || x.Color < 1 || x.Color > 16 || x.Slot < 1 || x.Slot > 6 || x.ItemID < 0 {
			return errors.New("builtin content: invalid Hero equipment position")
		}
		if x.HeroTableID < lastHeroTable || (x.HeroTableID == lastHeroTable && (x.Color < lastColor || (x.Color == lastColor && x.Slot <= lastSlot))) {
			return errors.New("builtin content: Hero equipment positions not strictly sorted")
		}
		if x.HeroTableID != lastHeroTable {
			lastHeroTable, lastColor, lastSlot = x.HeroTableID, 0, 0
		}
		if x.Color != lastColor {
			lastColor, lastSlot = x.Color, 0
		}
		lastSlot = x.Slot
		perHero[x.HeroTableID]++
		if x.ItemID == 0 {
			if x.OrdinaryEligible {
				return errors.New("builtin content: zero Hero equipment position cannot be ordinary-eligible")
			}
			zeroPositions++
			continue
		}
		if _, ok := itemSet[x.ItemID]; !ok {
			return errors.New("builtin content: Hero equipment item outside CA4-1 primitive closure")
		}
		if x.OrdinaryEligible {
			ordinaryPositions++
			ordinaryIDs[x.ItemID] = struct{}{}
		} else {
			specialPositions++
			specialIDs[x.ItemID] = struct{}{}
		}
	}
	if len(perHero) != 555 || zeroPositions != 1130 || ordinaryPositions != 50504 || specialPositions != 1646 || len(ordinaryIDs) != 214 || len(specialIDs) != 164 {
		return errors.New("builtin content: Hero equipment topology drift")
	}
	for _, n := range perHero {
		if n != 96 {
			return errors.New("builtin content: Hero equipment row arity drift")
		}
	}

	if c.SuperEquipment.Source != "CA4-5 exact src_64 Super Hero fixed equipment topology and enhancement policy" || len(c.SuperEquipment.Positions) != 84 || len(c.SuperEquipment.EnhancementCaps) != 10 || len(c.SuperEquipment.EnhancementTiers) != 6 {
		return errors.New("builtin content: CA4-5 Super equipment source/count drift")
	}
	perSuper := map[int64]int{}
	baseIDs := map[int64]struct{}{}
	lastSuper, lastSuperSlot := int64(0), int64(0)
	for _, x := range c.SuperEquipment.Positions {
		if x.HeroTableID < 11001 || x.HeroTableID > 11014 || x.Slot < 1 || x.Slot > 6 || x.ItemID < 20001366 || x.ItemID > 20001377 {
			return errors.New("builtin content: invalid CA4-5 Super equipment position")
		}
		if x.HeroTableID < lastSuper || (x.HeroTableID == lastSuper && x.Slot <= lastSuperSlot) {
			return errors.New("builtin content: CA4-5 Super equipment positions not strictly sorted")
		}
		if x.HeroTableID != lastSuper {
			lastSuper, lastSuperSlot = x.HeroTableID, 0
		}
		lastSuperSlot = x.Slot
		primitive, ok := itemSet[x.ItemID]
		if !ok || primitive.SourceItemType != 1 || primitive.RequiredLevel != 89 {
			return errors.New("builtin content: CA4-5 Super base item primitive drift")
		}
		perSuper[x.HeroTableID]++
		baseIDs[x.ItemID] = struct{}{}
	}
	if len(perSuper) != 14 || len(baseIDs) != 12 {
		return errors.New("builtin content: CA4-5 Super topology drift")
	}
	for _, n := range perSuper {
		if n != 6 {
			return errors.New("builtin content: CA4-5 Super slot arity drift")
		}
	}
	wantSuperCaps := []int64{10, 10, 10, 10, 10, 20, 30, 40, 50, 60}
	for i, x := range c.SuperEquipment.EnhancementCaps {
		if x.Star != int64(i+1) || x.MaxEnhancement != wantSuperCaps[i] || x.EffectiveClientReachable != (x.Star <= 8) {
			return errors.New("builtin content: CA4-5 Super enhancement cap drift")
		}
	}
	wantTierStar := []int64{1, 6, 7, 8, 9, 10}
	wantTierCount := []int64{1, 1, 1, 1, 2, 2}
	for i, x := range c.SuperEquipment.EnhancementTiers {
		if x.Tier != int64(i+1) || x.MinStar != wantTierStar[i] || x.DuplicateCount != wantTierCount[i] || x.EffectiveClientReachable != (x.MinStar <= 8) {
			return errors.New("builtin content: CA4-5 Super enhancement tier drift")
		}
	}

	if c.PetEquipment.Source != "CA4-4A exact src_64 pet.lua Pet equipment mapping" || len(c.PetEquipment.Positions) != 2592 {
		return errors.New("builtin content: CA4-4A Pet equipment source/count drift")
	}
	lastPetTable, lastPetColor, lastPetSlot := int64(0), int64(0), int64(0)
	petZero, petOrdinary, petSpecial := 0, 0, 0
	petOrdinaryIDs, petSpecialIDs := map[int64]struct{}{}, map[int64]struct{}{}
	perPet := map[int64]int{}
	petTopology := map[int64][]PetEquipmentPosition{}
	for _, x := range c.PetEquipment.Positions {
		if x.PetTableID <= 0 || x.Color < 1 || x.Color > 16 || x.Slot < 1 || x.Slot > 3 || x.ItemID < 0 {
			return errors.New("builtin content: invalid Pet equipment position")
		}
		if x.PetTableID < lastPetTable || (x.PetTableID == lastPetTable && (x.Color < lastPetColor || (x.Color == lastPetColor && x.Slot <= lastPetSlot))) {
			return errors.New("builtin content: Pet equipment positions not strictly sorted")
		}
		if x.PetTableID != lastPetTable {
			lastPetTable, lastPetColor, lastPetSlot = x.PetTableID, 0, 0
		}
		if x.Color != lastPetColor {
			lastPetColor, lastPetSlot = x.Color, 0
		}
		lastPetSlot = x.Slot
		perPet[x.PetTableID]++
		petTopology[x.PetTableID] = append(petTopology[x.PetTableID], x)
		switch x.Classification {
		case "EMPTY":
			if x.ItemID != 0 {
				return errors.New("builtin content: nonzero Pet equipment classified EMPTY")
			}
			petZero++
		case "ORDINARY":
			primitive, ok := itemSet[x.ItemID]
			if !ok || primitive.SourceItemType != 8 {
				return errors.New("builtin content: ordinary Pet equipment outside type-8 CA4-1 roots")
			}
			petOrdinary++
			petOrdinaryIDs[x.ItemID] = struct{}{}
		case "AWAKENING":
			primitive, ok := itemSet[x.ItemID]
			if !ok || primitive.SourceItemType != 8 || x.Slot != 1 || x.Color < 12 || primitive.RequiredLevel != 90 {
				return errors.New("builtin content: invalid Pet Awakening equipment position")
			}
			petSpecial++
			petSpecialIDs[x.ItemID] = struct{}{}
		default:
			return errors.New("builtin content: invalid Pet equipment classification")
		}
	}
	if len(perPet) != 54 || petZero != 70 || petOrdinary != 2322 || petSpecial != 200 || len(petOrdinaryIDs) != 73 || len(petSpecialIDs) != 20 {
		return errors.New("builtin content: Pet equipment topology drift")
	}
	for _, n := range perPet {
		if n != 48 {
			return errors.New("builtin content: Pet equipment row arity drift")
		}
	}
	for baseID, awakeID := range baseAwaken {
		b, bok := petTopology[baseID]
		a, aok := petTopology[awakeID]
		if !bok || !aok || len(b) != len(a) {
			return errors.New("builtin content: Pet equipment awaken-pair missing")
		}
		for i := range b {
			if b[i].Color != a[i].Color || b[i].Slot != a[i].Slot || b[i].ItemID != a[i].ItemID || b[i].Classification != a[i].Classification {
				return errors.New("builtin content: Pet equipment base/awaken topology drift")
			}
		}
	}

	if c.HeroFumo.Source != "CA4-3A exact src_64 Hero Fumo target/material policy" || len(c.HeroFumo.Targets) != 359 || len(c.HeroFumo.Materials) != 516 {
		return errors.New("builtin content: CA4-3A Hero Fumo source/count drift")
	}
	lastFumoTarget := int64(0)
	for _, x := range c.HeroFumo.Targets {
		if x.ItemID <= lastFumoTarget || x.ItemID <= 0 || len(x.ThresholdIncrements) == 0 || len(x.StageDeltaByAttr) != len(x.ThresholdIncrements) || x.TotalCap <= 0 || x.ManaPerFumo < 0 {
			return errors.New("builtin content: invalid/sort-drift Hero Fumo target")
		}
		lastFumoTarget = x.ItemID
		total := int64(0)
		for _, v := range x.ThresholdIncrements {
			if v <= 0 {
				return errors.New("builtin content: invalid Hero Fumo threshold")
			}
			total += v
		}
		if total != x.TotalCap {
			return errors.New("builtin content: Hero Fumo total cap drift")
		}
	}
	lastFumoMaterial := int64(0)
	for _, x := range c.HeroFumo.Materials {
		if x.ItemID <= lastFumoMaterial || x.ItemID <= 0 || x.Moneng <= 0 || (x.ItemType != 1 && x.ItemType != 2 && x.ItemType != 4 && x.ItemType != 5 && x.ItemType != 6) {
			return errors.New("builtin content: invalid/sort-drift Hero Fumo material")
		}
		lastFumoMaterial = x.ItemID
	}

	caps := append([]string(nil), c.Manifest.EnabledCapabilities...)
	sort.Strings(caps)
	wantCaps := []string{"MEMOIR_I9_6C", "DODGEBALL_I9_6B", "GODS_TRIAL_I9_6A", "WORLD_BOSS_I9_8A", "ILLUSION_I9_8B", "OCCULT_I9_8C", "ADVENTURE_I9_8D", "PET_CAMPAIGN_I9_5C", "WORKPLACE_I9_5B", "CHAMPION_MARCH_I9_5A", "AWAKENING_MISSIONS_I9_4D", "MONTHLY_SIGNIN_I9_4C", "MISSION_CATALOG_I9_4A", "SCALAR_MARCH_COIN_I9_4A", "MISSION_ACTIVITY_I9_4B", "SCALAR_GUILD_COIN_I9_4B", "DODGE_TICKET_STACK_I9_4B", "SUMMON_GACHA_I9_3E", "COMMERCE_CHARGE_I9_10G", "CAMPAIGN_MODE_I9_3A", "COSMETIC_TITLE_CONDITION_I7C6", "ACHIEVEMENT_CATALOG_I7C4FA", "CHAMPIONS_LEAGUE_I7C5F", "CONQUER_MODE_I7C5E", "ARENA_MODE_I7C5D", "ONE_ON_ONE_MODE_I7C5C", "TOP_FLOOR_MODE_I7C5B", "ACHIEVEMENT_TIER_FACTS_I7C4B", "COSMETIC_PRIVILEGE_I7C4A", "STAT_INPUTS_I7C3B", "STAT_RULES_I7C3A", "CONQUER_INPUTS_I7C2J", "EVOLUTION_INPUTS_I7C2I", "SPIRIT_INPUTS_I7C2H", "ELEMENT_INPUTS_I7C2G", "INSCRIPTION_INPUTS_I7C2F", "COURSE_INPUTS_I7C2E", "BOOK_INPUTS_I7C2D", "DORM_INPUTS_I7C2C", "LIBRARY_INPUTS_I7C2B", "CHARACTER_APPEARANCE_CA7", "EQUIPMENT_PRIMITIVES_CA4", "FRIEND_DM_EMOTICON_I7A6A", "FUNCTION_LEVEL_ELIGIBILITY_R5", "GUILD_BROADCAST_I7A8A", "GUILD_INVITE_PRESENTATION_I7A8B", "HERO_CORE_CA2", "HERO_EQUIPMENT_CA4_2", "HERO_FUMO_CA4_3A", "HERO_PROGRESSION_CA2", "HERO_PROMOTION_RESTORATION_CA4_3B", "HERO_RAW_SKILLS_I7C2A", "PET_ACQUISITION_CA3", "PET_CORE_CA3", "PET_EQUIPMENT_CA4_4A", "PET_PROGRESSION_CA3", "PET_PROMOTION_RESTORATION_CA4_4B", "PLAYER_DISPLAY_I7B6A", "PLAYER_EXP_R5", "PRACTICE_CA6", "PUBLIC_PROFILE_PREFERENCES_I7B2B", "PUBLIC_PROFILE_SHOWCASE_SELECTION_I7B3A", "QUALIFIED_ORDINARY_STACK_ITEM_DEFINITIONS", "SCALAR_CRYSTAL", "SCALAR_MANA", "SOCIAL_GIFT_I7A7A", "SOCIAL_CONTENT_I9_10E", "COMPAT_MESSAGE_PUSH_I9_11D", "SUPER_EQUIPMENT_CA4_5", "TEMPORAL_ENERGY_R5", "TEMPORAL_SKILL_POINT_R5", "TEMPORAL_SPIRIT_ENERGY_R5", "DAILY_BUY_INPUTS_I9_11B", "HERO_SELL_AWARD_I10", "CORE_SHOPS_I9_11C", "EVENT_LVBU_I11A", "EVENT_RECHARGE_I11A", "EVENT_RECHARGEBOARD_I11A", "EVENT_ZHUGE_I11A", "EVENT_SKINCONSUME_I11A", "EVENT_SEVENLOGIN_I11A", "EVENT_PETGIFT_I11A", "EVENT_SOLARWHEEL_I11A", "EVENT_MOONWHEEL_I11A", "EVENT_OPENSERVICE_I11A", "EVENT_NEWDATE_I11A", "EVENT_NEWSEVENLOGIN_I11A"}
	sort.Strings(wantCaps)
	if len(caps) != len(wantCaps) {
		return fmt.Errorf("builtin content: enabled capability count drift: %v", caps)
	}
	for i := range wantCaps {
		if caps[i] != wantCaps[i] {
			return fmt.Errorf("builtin content: enabled capability drift: %v", caps)
		}
	}
	if c.PetPromotionRestoration.Source != "CA4-4B exact src_64 Pet ordinary promotion-restoration eligibility" || len(c.PetPromotionRestoration.EligibleEquipment) != 73 {
		return errors.New("builtin content: CA4-4B Pet promotion restoration eligibility drift")
	}
	petRestoreSeen := map[int64]bool{}
	petRestoreQualities := map[int64]int{}
	for _, row := range c.PetPromotionRestoration.EligibleEquipment {
		if row.EquipmentItemID <= 0 || row.SourceQuality < 1 || row.SourceQuality > 6 || petRestoreSeen[row.EquipmentItemID] {
			return errors.New("builtin content: invalid CA4-4B Pet promotion restoration row")
		}
		petRestoreSeen[row.EquipmentItemID] = true
		petRestoreQualities[row.SourceQuality]++
	}
	wantPetRestoreQualities := map[int64]int{1: 3, 2: 13, 3: 11, 4: 24, 5: 15, 6: 7}
	if !reflect.DeepEqual(petRestoreQualities, wantPetRestoreQualities) {
		return errors.New("builtin content: CA4-4B Pet promotion restoration quality distribution drift")
	}
	for _, id := range []int64{80001001, 80001006, 80001010} {
		if !petRestoreSeen[id] {
			return errors.New("builtin content: CA4-4B Pet q1 restoration identity missing")
		}
	}

	if c.HeroPromotionRestoration.Source != "CA4-3B exact src_64 Normal-Hero promotion restoration source facts" || len(c.HeroPromotionRestoration.EligibleEquipment) != 195 || len(c.HeroPromotionRestoration.QualityFractions) != 5 || len(c.HeroPromotionRestoration.Denominations) != 3 {
		return errors.New("builtin content: CA4-3B Hero promotion restoration source/count drift")
	}
	qualityCounts := map[int64]int{}
	lastRestorationItem := int64(0)
	for _, row := range c.HeroPromotionRestoration.EligibleEquipment {
		if row.EquipmentItemID <= lastRestorationItem || row.SourceQuality < 2 || row.SourceQuality > 6 {
			return errors.New("builtin content: invalid/sort-drift CA4-3B restoration equipment")
		}
		lastRestorationItem = row.EquipmentItemID
		qualityCounts[row.SourceQuality]++
	}
	wantQualityCounts := map[int64]int{2: 35, 3: 35, 4: 65, 5: 42, 6: 18}
	for q, want := range wantQualityCounts {
		if qualityCounts[q] != want {
			return errors.New("builtin content: CA4-3B restoration quality distribution drift")
		}
	}
	wantFractions := []HeroPromotionRestorationFraction{{1, 1, 2}, {8, 3, 3}, {50, 9, 4}, {100, 9, 5}, {200, 9, 6}}
	for i, want := range wantFractions {
		if c.HeroPromotionRestoration.QualityFractions[i] != want {
			return errors.New("builtin content: CA4-3B restoration fraction drift")
		}
	}
	wantDenoms := []HeroPromotionRestorationDenomination{{50001007, 0, 200}, {50001006, 1, 60}, {50001003, 2, 10}}
	for i, want := range wantDenoms {
		if c.HeroPromotionRestoration.Denominations[i] != want {
			return errors.New("builtin content: CA4-3B restoration denomination drift")
		}
	}

	if c.Practice.Source != "CA6 exact src_64 Practice source facts; RNG compatibility policy excluded" || len(c.Practice.Methods) != 3 || len(c.Practice.Locks) != 3 || len(c.Practice.VIPBless) != 16 || len(c.Practice.HeroThresholds) != 1704 || len(c.Practice.PetThresholds) != 162 {
		return errors.New("builtin content: CA6 Practice source/count drift")
	}
	if c.Practice.PolicyFacts.UnlockLevel != 90 || c.Practice.PolicyFacts.AttrCap != 200 || c.Practice.PolicyFacts.FreeIntervalSeconds != 79200 || c.Practice.PolicyFacts.LegendaryVIPMin != 5 || c.Practice.PolicyFacts.TicketItemID != 50001181 || c.Practice.PolicyFacts.TicketAddStr != 1 || c.Practice.PolicyFacts.TicketAddInt != 1 || c.Practice.PolicyFacts.TicketAddAgi != 1 {
		return errors.New("builtin content: CA6 Practice policy source facts drift")
	}
	for i, m := range c.Practice.Methods {
		if m.MethodID != int64(i+1) || m.CurrencyType < 1 || m.CurrencyType > 2 || m.BaseCost < 0 || m.VIPMin < 0 {
			return errors.New("builtin content: invalid CA6 Practice method row")
		}
	}
	for i, l := range c.Practice.Locks {
		if l.LockCount != int64(i+1) || l.ManaStep < 0 || l.CrystalStep < 0 || l.BlessCost < 0 || l.SourceUpLimit < 0 {
			return errors.New("builtin content: invalid CA6 Practice lock row")
		}
	}
	for i, v := range c.Practice.VIPBless {
		if v.VIPLevel != int64(i) || v.BlessValue < 0 {
			return errors.New("builtin content: invalid CA6 Practice VIP Bless row")
		}
	}

	return nil
}

func (c *Catalog) RevisionID() string {
	if c == nil {
		return ""
	}
	return c.Manifest.RevisionID
}

func (c *Catalog) ResourceByDefinitionKey(key string) (ResourceDefinition, bool) {
	if c == nil || key == "" {
		return ResourceDefinition{}, false
	}
	i := sort.Search(len(c.Resources.Resources), func(i int) bool {
		return c.Resources.Resources[i].DefinitionKey >= key
	})
	if i >= len(c.Resources.Resources) || c.Resources.Resources[i].DefinitionKey != key {
		return ResourceDefinition{}, false
	}
	return c.Resources.Resources[i], true
}
