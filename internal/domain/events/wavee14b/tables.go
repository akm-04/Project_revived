// Package wavee14b holds the pure rules of event 1132, Snow Brawl (the
// SnowActivity client model and the activity_snowman_* tables), MIDs 2529-2541.
// It reads no clock, SQL, transaction or wire type.
package wavee14b

// ActivityID is event 1132 (activity.lua "雪人大亂鬥", all_server=0).
const ActivityID int64 = 1132

const (
	// PolicyID is the registered contract identity receipts and grants record.
	PolicyID = "I11A_EVENTS_V1"

	// PartnerID is the activity partner the player levels and fields as the
	// snowman (activity.lua:2755 act_partner_id 70001002).
	PartnerID int64 = 70001002
	// LevelItemID is activity_partner.level_item 50001468.
	LevelItemID int64 = 50001468
	// AttrItemID is activity_partner.attr_item 50001469.
	AttrItemID int64 = 50001469
	// ChallengeItemID is misc.snowman_gacha_recharge's challenge item 50001470.
	ChallengeItemID int64 = 50001470
	// RecycleGiftItemID is the recycle gift item 50005146 (gift 90001756).
	RecycleGiftItemID int64 = 50005146

	// LevelItemExp is activity_partner.level_item_exp: one level item is 5000 exp.
	LevelItemExp int64 = 5000
	// MaxLevel is the partner level cap (SnowLevUpWindow.lua:66-90).
	MaxLevel int64 = 100
	// MaxExp is partner_exp.lua totalExp(100).
	MaxExp int64 = 1925095

	// AttrSlots is the seven promotable attribute slots (promote_attr 4..10).
	AttrSlots = 7
	// MaxAttrPoint is the per-slot promotion cap (max_attr_point 10 x7).
	MaxAttrPoint int64 = 10

	// RecycleThreshold is misc.snowman_gacha_recycle_num.
	RecycleThreshold int64 = 200
	// RecycleGiftNum is the number of 50005146 the recycle gift carries.
	RecycleGiftNum int64 = 1

	// MatchCount is how many opponents MID 2534 offers; the client builds three.
	MatchCount = 3
	// DefaultPoint is misc.activity_arena_default_pt, the fresh arena score.
	DefaultPoint int64 = 1000
	// WinPoint and LosePoint are the arena Elo bounds. The exact Elo formula is
	// UNKNOWN; the owner chose a deterministic win/lose delta (see applyFight).
	WinPoint  int64 = 20
	LosePoint int64 = 20
	// RankLimit bounds every rank read.
	RankLimit = 100
	// RecordsKept bounds the battle record list.
	RecordsKept = 20

	// StatePeriod is the one mutable per-player state row.
	StatePeriod = "state"
	// PointPeriod holds one row per point total, tier = the running total.
	PointPeriod = "point"
	// RecordPeriod holds one row per arena fight.
	RecordPeriod = "record"
	// ReportPeriod holds one replayable battle report keyed by tier.
	ReportPeriod = "report"

	// ShardSize is the number of WeightSum points a gacha roll spans.
	WeightSum int64 = 10000

	// CampaignType and BattleID are xyd.CampaignType.SNOW and
	// xyd.MapBattleID.SNOW_ACTIVITY, the report envelope the client replays.
	CampaignType int64 = 66
	BattleID     int64 = 9700000
)

// GachaRow is one activity_snowman_gacha.lua row.
type GachaRow struct {
	ID      int64
	ItemID  int64
	ItemNum int64
	Rarity  int64
	Rate    int64
}

// GachaRows is data/tables/activity_snowman_gacha.lua; the rates sum to 10000.
var GachaRows = []GachaRow{
	{ID: 1, ItemID: 50005146, ItemNum: 1, Rarity: 3, Rate: 33},
	{ID: 2, ItemID: 50001470, ItemNum: 3, Rarity: 2, Rate: 300},
	{ID: 3, ItemID: 50001173, ItemNum: 1, Rarity: 2, Rate: 300},
	{ID: 4, ItemID: 50001476, ItemNum: 1, Rarity: 2, Rate: 250},
	{ID: 5, ItemID: 50001408, ItemNum: 1, Rarity: 2, Rate: 300},
	{ID: 6, ItemID: 50001113, ItemNum: 1, Rarity: 2, Rate: 300},
	{ID: 7, ItemID: 50001181, ItemNum: 1, Rarity: 2, Rate: 300},
	{ID: 8, ItemID: 50001172, ItemNum: 1, Rarity: 2, Rate: 250},
	{ID: 9, ItemID: 50001469, ItemNum: 5, Rarity: 1, Rate: 1600},
	{ID: 10, ItemID: 50001468, ItemNum: 10, Rarity: 1, Rate: 1600},
	{ID: 11, ItemID: 20001091, ItemNum: 1, Rarity: 1, Rate: 1460},
	{ID: 12, ItemID: 50001475, ItemNum: 1, Rarity: 1, Rate: 1400},
	{ID: 13, ItemID: 50001174, ItemNum: 1, Rarity: 1, Rate: 1407},
	{ID: 14, ItemID: 40001043, ItemNum: 30, Rarity: 1, Rate: 500},
}

// ShopRow is one activity_snowman_gacha_shop.lua row.
type ShopRow struct {
	GearID  int64
	CoinNum int64
	Diamond int64
}

// ShopRows are the two token packs (gear_id 1 and 2).
var ShopRows = []ShopRow{
	{GearID: 1, CoinNum: 1, Diamond: 100},
	{GearID: 2, CoinNum: 10, Diamond: 900},
}

// ShopRowFor returns the token pack of one gear id.
func ShopRowFor(gearID int64) (ShopRow, bool) {
	for _, row := range ShopRows {
		if row.GearID == gearID {
			return row, true
		}
	}
	return ShopRow{}, false
}

// Effect is one activity_snowman_effect.lua row. ReqType 1 is level; the other
// requirement types are UNKNOWN in the stock client.
type Effect struct {
	ID      int64
	Name    string
	ReqType int64
	Req     int64
	BuffID  int64
}

// Effects is activity_snowman_effect.lua.
var Effects = []Effect{
	{ID: 1, Name: "Null", ReqType: 0, Req: 0, BuffID: 0},
	{ID: 2, Name: "Rage Fire", ReqType: 1, Req: 50, BuffID: 40011007},
	{ID: 3, Name: "Lightning", ReqType: 1, Req: 100, BuffID: 40011008},
	{ID: 4, Name: "Spring Wind", ReqType: 2, Req: 30, BuffID: 40011009},
	{ID: 5, Name: "Crack Lava", ReqType: 3, Req: 9000, BuffID: 40011010},
	{ID: 6, Name: "Darkest Night", ReqType: 4, Req: 2000, BuffID: 40011011},
}

// EffectFor returns one effect row.
func EffectFor(id int64) (Effect, bool) {
	for _, effect := range Effects {
		if effect.ID == id {
			return effect, true
		}
	}
	return Effect{}, false
}

// ColorThresholds is activity_partner.color_levels: the level at which each
// successive quality (index 1..16) opens.
var ColorThresholds = []int64{0, 30, 50, 60, 65, 70, 72, 74, 76, 78, 80, 84, 88, 92, 96, 100}

// ExpTotals is data/tables/partner_exp.lua total_exp for levels 1..100.
var ExpTotals = []int64{
	25, 55, 95, 155, 235, 335, 465, 615, 795, 975,
	1185, 1405, 1625, 1855, 2095, 2365, 2645, 2935, 3225, 3525,
	3835, 4155, 4485, 4825, 5175, 5535, 5905, 6285, 6675, 7075,
	7605, 8285, 9115, 10095, 11195, 12595, 14295, 16295, 18595, 21195,
	24195, 27495, 31195, 35295, 39795, 44795, 50195, 56095, 62495, 69495,
	76995, 85095, 93795, 103095, 113095, 124095, 135095, 147095, 160095, 174095,
	189095, 204095, 220095, 237095, 255095, 275095, 296095, 318095, 341095, 365095,
	391095, 418095, 446095, 476095, 507095, 540095, 575095, 611095, 649095, 689095,
	731095, 775095, 821095, 869095, 920095, 973095, 1028095, 1085095, 1144095, 1205095,
	1268095, 1333095, 1400095, 1469095, 1540095, 1613095, 1688095, 1765095, 1844095, 1925095,
}

// LevelForExp is the highest level whose total exp is at or below exp, capped
// at MaxLevel.
func LevelForExp(exp int64) int64 {
	if exp <= 0 {
		return 1
	}
	level := int64(1)
	for index, total := range ExpTotals {
		if exp >= total {
			level = int64(index + 1)
		}
	}
	return min(level, MaxLevel)
}

// ColorForLevel maps a level onto color_levels: the count of thresholds met,
// clamped to the table size.
func ColorForLevel(level int64) int64 {
	color := int64(1)
	for index, threshold := range ColorThresholds {
		if level >= threshold {
			color = int64(index + 1)
		}
	}
	return min(color, int64(len(ColorThresholds)))
}

// UnlockedEffects is the flat list MID 229 details unlock_effects carries.
// Only level-gated rows are decidable from the stock tables; requirement types
// 2..4 (stats, attack, points) are UNKNOWN, so those rows stay locked.
func UnlockedEffects(level int64) []int64 {
	out := make([]int64, 0, len(Effects))
	for _, effect := range Effects {
		switch effect.ReqType {
		case 1:
			if level >= effect.Req {
				out = append(out, effect.ID)
			}
		case 0:
			out = append(out, effect.ID)
		}
	}
	return out
}

// EffectAllowed reports whether the level unlocks an effect id.
func EffectAllowed(level, effectID int64) bool {
	for _, id := range UnlockedEffects(level) {
		if id == effectID {
			return true
		}
	}
	return false
}

// GachaIndex picks a zero-based gacha row from a uniform value.
func GachaIndex(value uint64) (int, error) {
	total := int64(0)
	for _, row := range GachaRows {
		if row.Rate < 0 {
			return 0, ErrInvalid
		}
		total += row.Rate
	}
	if total <= 0 {
		return 0, ErrInvalid
	}
	roll := int64(value % uint64(total))
	for index, row := range GachaRows {
		if row.Rate == 0 {
			continue
		}
		if roll < row.Rate {
			return index, nil
		}
		roll -= row.Rate
	}
	return len(GachaRows) - 1, nil
}
