// Package wavee14c holds the pure rules of Wave E14C activity 1203 (Dusk of
// the Gods / Ragnarok, MIDs 2928-2959). It reads no clock, SQL, transaction or
// wire type. All ids and costs below come from the stock client tables named
// on each row (data/tables/activity_ragnarok_*.lua, app/common/tables/misc.lua
// 8710-8800 and 9022), never from a guess.
package wavee14c

const (
	// ActivityID is event 1203 (activity.lua, Activity1203.lua).
	ActivityID int64 = 1203

	// PolicyID is the in-force contract identity the receipts record.
	PolicyID = "I11A_EVENTS_V1"

	// StatePeriod is the one mutable per-(occurrence, player) state row.
	StatePeriod = "state"
	// RoomPeriod holds one row per open co-op room, tier = room id.
	RoomPeriod = "room"
	// ScorePeriod is the single-boss settlement score board.
	ScorePeriod = "score"
	// CarryPeriod is the team-fight carry score board.
	CarryPeriod = "carry"

	// GachaTicketItemID is misc.activity_ragnarok_gacha_coin (50001947).
	GachaTicketItemID int64 = 50001947
	// ShopCoinItemID is misc.activity_ragnarok_shop_item (50001948).
	ShopCoinItemID int64 = 50001948
	// BossTicketItemID is misc.activity_ragnarok_boss_ticket (50001949).
	BossTicketItemID int64 = 50001949
	// GachaShopCoinItemID is misc.activity_ragnarok_shop_item2 (50002050).
	GachaShopCoinItemID int64 = 50002050
	// MissionGiftID is misc.activity_ragnarok_mission_gift (91203125).
	MissionGiftID int64 = 91203125
	// UnlockCampaignID is misc.activity_ragnarok_function_unlock (1006). The
	// star of that campaign unlocks the task/gacha/boss buttons
	// (Ragnarok.lua:1367-1383).
	UnlockCampaignID int64 = 1006

	// GachaCrystalCost is misc.activity_ragnarok_gacha_cost (100 crystal per
	// missing ticket, RagnarokGachaWindow.lua:169, 214).
	GachaCrystalCost int64 = 100
	// BossEnergyCost is misc.activity_ragnarok_boss_energy_cost (24).
	BossEnergyCost int64 = 24
	// BossTimeLimit is misc.activity_ragnarok_boss_time_limit (420 s).
	BossTimeLimit int64 = 420

	// RankLimit bounds every board read.
	RankLimit = 100
	// RoomMemberLimit is the three stock member slots (RagnarokPrepareWindow.lua:3).
	RoomMemberLimit = 3
	// RoomListLimit is the three rooms the select window shows
	// (RagnarokSelectModelWindow.lua:18).
	RoomListLimit = 3
	// RoomScanLimit bounds one room-list query.
	RoomScanLimit = 64

	// SingleMonsterCount is the three single-boss monsters
	// (activity_ragnarok_boss_single.lua).
	SingleMonsterCount = 3
	// TeamMonsterCount is the three co-op monsters
	// (activity_ragnarok_boss_team.lua).
	TeamMonsterCount = 3

	// MaxShopRows is activity_ragnarok_shop.lua rows.
	MaxShopRows = 16
	// MaxGachaShopRows is activity_ragnarok_shop2.lua rows.
	MaxGachaShopRows = 4

	// MaxPurchaseNum bounds one shop exchange. The client's stepper never asks
	// for more than a few dozen; the cap keeps num*price inside int64.
	MaxPurchaseNum int64 = 1000

	// BossKillDamage is the stock boss defeat threshold: the top bracket of
	// activity_ragnarok_award.lua (500000). The exact monster HP is not in the
	// client, so the top settlement bracket bounds "passed".
	// shortcut: boss HP is not in the client, use the top award bracket until
	// the battle table is authoritative.
	BossKillDamage int64 = 500000
)

// Campaign is one activity_ragnarok_campaign.lua row.
type Campaign struct {
	CampaignID     int64
	Name           string
	FirstItemID    int64
	FirstNum       int64
	FightID        int64
	LastCampaignID int64
	NextCampaignID int64
	MonsterIDs     []int64
}

// Campaigns are data/tables/activity_ragnarok_campaign.lua rows 1001-1006.
var Campaigns = []Campaign{
	{CampaignID: 1001, Name: "Conspiracy", FirstItemID: 50001947, FirstNum: 1, FightID: 120311, LastCampaignID: 0, NextCampaignID: 1002,
		MonsterIDs: []int64{12031121, 12031122, 12031123, 12031124, 12031125}},
	{CampaignID: 1002, Name: "Revival", FirstItemID: 50001947, FirstNum: 2, FightID: 120312, LastCampaignID: 1001, NextCampaignID: 1003,
		MonsterIDs: []int64{12031221, 12031222, 12031223, 12031224, 12031225}},
	{CampaignID: 1003, Name: "Betrayal", FirstItemID: 50001948, FirstNum: 50, FightID: 120313, LastCampaignID: 1002, NextCampaignID: 1004,
		MonsterIDs: []int64{12031321, 12031322, 12031323, 12031324, 12031325}},
	{CampaignID: 1004, Name: "Awakening", FirstItemID: 50001949, FirstNum: 1, FightID: 120314, LastCampaignID: 1003, NextCampaignID: 1005,
		MonsterIDs: []int64{12031421, 12031422, 12031423, 12031424, 12031425}},
	{CampaignID: 1005, Name: "History", FirstItemID: 50001949, FirstNum: 1, FightID: 120315, LastCampaignID: 1004, NextCampaignID: 1006,
		MonsterIDs: []int64{12031521, 12031522, 12031523, 12031524, 12031525}},
	{CampaignID: 1006, Name: "In the End", FirstItemID: 50001949, FirstNum: 2, FightID: 120316, LastCampaignID: 1005, NextCampaignID: 0,
		MonsterIDs: []int64{12031621, 12031622, 12031623, 12031624, 12031625}},
}

// CampaignFor returns the campaign row.
func CampaignFor(campaignID int64) (Campaign, bool) {
	for _, campaign := range Campaigns {
		if campaign.CampaignID == campaignID {
			return campaign, true
		}
	}
	return Campaign{}, false
}

// Mission is one activity_ragnarok_mission.lua row; Conditions are the three
// per-level thresholds the task window indexes by mission level.
type Mission struct {
	ID         int64
	Conditions []int64
}

// Missions are data/tables/activity_ragnarok_mission.lua rows 1-8.
var Missions = []Mission{
	{ID: 1, Conditions: []int64{2, 3, 4}},
	{ID: 2, Conditions: []int64{4, 6, 8}},
	{ID: 3, Conditions: []int64{400, 500, 600}},
	{ID: 4, Conditions: []int64{6, 9, 12}},
	{ID: 5, Conditions: []int64{4, 6, 8}},
	{ID: 6, Conditions: []int64{300, 400, 500}},
	{ID: 7, Conditions: []int64{20, 30, 40}},
	{ID: 8, Conditions: []int64{200, 250, 300}},
}

// MissionFor returns the mission row.
func MissionFor(id int64) (Mission, bool) {
	for _, mission := range Missions {
		if mission.ID == id {
			return mission, true
		}
	}
	return Mission{}, false
}

// Condition returns the threshold of one mission at a 1-based level.
func (mission Mission) Condition(level int64) (int64, bool) {
	if level < 1 || level > int64(len(mission.Conditions)) {
		return 0, false
	}
	return mission.Conditions[level-1], true
}

// GachaRow is one activity_ragnarok_gacha.lua row. DropRate is the stock
// integer weight; the sum decides the deterministic pick.
type GachaRow struct {
	ID          int64
	ItemID      int64
	Num         int64
	Previsible  bool
	DropRate    int64
	BalloonType int64
}

// GachaRows are data/tables/activity_ragnarok_gacha.lua rows 1-14.
var GachaRows = []GachaRow{
	{ID: 1, ItemID: 40001258, Num: 40, Previsible: true, DropRate: 100, BalloonType: 1},
	{ID: 2, ItemID: 40001258, Num: 20, Previsible: true, DropRate: 250, BalloonType: 2},
	{ID: 3, ItemID: 50001949, Num: 1, Previsible: true, DropRate: 1300, BalloonType: 4},
	{ID: 4, ItemID: 50002050, Num: 1, Previsible: false, DropRate: 1300, BalloonType: 5},
	{ID: 5, ItemID: 50001011, Num: 1, Previsible: true, DropRate: 900, BalloonType: 5},
	{ID: 6, ItemID: 50005148, Num: 3, Previsible: false, DropRate: 1000, BalloonType: 5},
	{ID: 7, ItemID: 50001475, Num: 1, Previsible: false, DropRate: 800, BalloonType: 5},
	{ID: 8, ItemID: 50001087, Num: 2, Previsible: false, DropRate: 800, BalloonType: 5},
	{ID: 9, ItemID: 50001375, Num: 1, Previsible: false, DropRate: 700, BalloonType: 5},
	{ID: 10, ItemID: 60001498, Num: 25, Previsible: true, DropRate: 750, BalloonType: 3},
	{ID: 11, ItemID: 60001483, Num: 20, Previsible: true, DropRate: 600, BalloonType: 3},
	{ID: 12, ItemID: 50009292, Num: 1, Previsible: false, DropRate: 800, BalloonType: 3},
	{ID: 13, ItemID: 40001258, Num: 5, Previsible: true, DropRate: 600, BalloonType: 3},
	{ID: 14, ItemID: 50009122, Num: 1, Previsible: true, DropRate: 100, BalloonType: 2},
}

// ShopRow is one activity_ragnarok_shop.lua or activity_ragnarok_shop2.lua row.
// HeroItem marks a row whose client id is a hero id; the grant uses the hero
// acquisition item (id+30000000, e.g. hero 10001113 -> item 40001113), the
// value content_catalog's acquisition_items records.
type ShopRow struct {
	ID       int64
	ItemID   int64
	Num      int64
	LimitNum int64
	Price    int64
	HeroItem bool
}

// GrantItemID is the item the row grants.
func (row ShopRow) GrantItemID() int64 {
	if row.HeroItem {
		return row.ItemID + 30000000
	}
	return row.ItemID
}

// ShopRows are data/tables/activity_ragnarok_shop.lua rows 1-16. Rows 2, 4, 6
// and 8 carry hero ids 10001113, 10001215, 10001251 and 10001209.
var ShopRows = []ShopRow{
	{ID: 1, ItemID: 50005161, Num: 1, LimitNum: 1, Price: 153},
	{ID: 2, ItemID: 10001113, Num: 1, LimitNum: 1, Price: 161, HeroItem: true},
	{ID: 3, ItemID: 50001953, Num: 1, LimitNum: 1, Price: 135},
	{ID: 4, ItemID: 10001215, Num: 1, LimitNum: 1, Price: 132, HeroItem: true},
	{ID: 5, ItemID: 50002088, Num: 1, LimitNum: 1, Price: 161},
	{ID: 6, ItemID: 10001251, Num: 1, LimitNum: 1, Price: 135, HeroItem: true},
	{ID: 7, ItemID: 50001803, Num: 1, LimitNum: 1, Price: 122},
	{ID: 8, ItemID: 10001209, Num: 1, LimitNum: 1, Price: 98, HeroItem: true},
	{ID: 9, ItemID: 240001016, Num: 1, LimitNum: 100, Price: 10},
	{ID: 10, ItemID: 240001017, Num: 1, LimitNum: 100, Price: 10},
	{ID: 11, ItemID: 230001016, Num: 1, LimitNum: 1, Price: 50},
	{ID: 12, ItemID: 230001017, Num: 1, LimitNum: 1, Price: 50},
	{ID: 13, ItemID: 50001947, Num: 1, LimitNum: 10, Price: 20},
	{ID: 14, ItemID: 50009122, Num: 1, LimitNum: 4, Price: 403},
	{ID: 15, ItemID: 50005165, Num: 1, LimitNum: 2, Price: 177},
	{ID: 16, ItemID: 50001545, Num: 1, LimitNum: 2, Price: 132},
}

// GachaShopRows are data/tables/activity_ragnarok_shop2.lua rows 1-4. A
// negative LimitNum means the stock -1 "no limit".
var GachaShopRows = []ShopRow{
	{ID: 1, ItemID: 50002144, Num: 4, LimitNum: -1, Price: 1},
	{ID: 2, ItemID: 50002164, Num: 2, LimitNum: 10, Price: 1},
	{ID: 3, ItemID: 50002165, Num: 1, LimitNum: 10, Price: 1},
	{ID: 4, ItemID: 60001516, Num: 3, LimitNum: 10, Price: 2},
}

// ShopFor returns a 1-based activity_ragnarok_shop.lua row.
func ShopFor(index int64) (ShopRow, bool) {
	if index < 1 || index > int64(len(ShopRows)) {
		return ShopRow{}, false
	}
	return ShopRows[index-1], true
}

// GachaShopFor returns a 1-based activity_ragnarok_shop2.lua row.
func GachaShopFor(index int64) (ShopRow, bool) {
	if index < 1 || index > int64(len(GachaShopRows)) {
		return ShopRow{}, false
	}
	return GachaShopRows[index-1], true
}

// Gift is one data/tables/gift.lua row expanded to its item lines.
type Gift struct {
	ItemIDs []int64
	Nums    []int64
}

var giftTable = map[int64]Gift{
	91203101: {[]int64{50005165, 50005149}, []int64{1, 60}},
	91203102: {[]int64{50005164, 50005149}, []int64{1, 50}},
	91203103: {[]int64{50005163, 50005149}, []int64{1, 40}},
	91203104: {[]int64{50035018, 50005149}, []int64{1, 30}},
	91203105: {[]int64{50035018, 50005149}, []int64{1, 20}},
	91203106: {[]int64{50035018, 50005149}, []int64{1, 15}},
	91203107: {[]int64{50001173, 50001172}, []int64{15, 10}},
	91203108: {[]int64{50001173, 50001172}, []int64{10, 8}},
	91203109: {[]int64{40001258, 50001172, 110009258}, []int64{120, 50, 1}},
	91203110: {[]int64{40001258, 50001172, 110009258}, []int64{110, 40, 1}},
	91203111: {[]int64{40001258, 50001172, 110009258}, []int64{80, 30, 1}},
	91203112: {[]int64{40001258, 50001173}, []int64{60, 30}},
	91203113: {[]int64{50001476, 50001173}, []int64{10, 20}},
	91203114: {[]int64{50001476, 50001173}, []int64{6, 20}},
	91203115: {[]int64{50001178, 50001005}, []int64{8, 20}},
	91203116: {[]int64{50001178, 50001005}, []int64{6, 15}},
	91203117: {[]int64{50001948}, []int64{18}},
	91203118: {[]int64{50001948}, []int64{20}},
	91203119: {[]int64{50001948}, []int64{22}},
	91203120: {[]int64{50001948}, []int64{24}},
	91203121: {[]int64{50001948}, []int64{26}},
	91203122: {[]int64{50001948}, []int64{28}},
	91203123: {[]int64{50001948}, []int64{30}},
	91203124: {[]int64{50001948}, []int64{32}},
	91203125: {[]int64{50001949, 50001948}, []int64{1, 5}},
}

// GiftFor returns an expanded gift row.
func GiftFor(id int64) (Gift, bool) {
	gift, found := giftTable[id]
	return gift, found
}

// bossAwards is activity_ragnarok_award.lua: a score range maps to a gift id.
type scoreGift struct {
	Range  int64
	GiftID int64
}

var bossAwards = []scoreGift{
	{80000, 91203117}, {100000, 91203118}, {120000, 91203119}, {140000, 91203120},
	{160000, 91203121}, {180000, 91203122}, {200000, 91203123}, {250000, 91203124},
	{300000, 91203117}, {400000, 91203117}, {500000, 91203117},
}

// scoreAwards and carryAwards are activity_ragnarok_rank_score.lua and
// activity_ragnarok_rank_carry.lua; the first range covering the rank wins.
var scoreAwards = []scoreGift{
	{1, 91203101}, {2, 91203102}, {3, 91203103}, {5, 91203104}, {10, 91203105},
	{20, 91203106}, {50, 91203107}, {100, 91203108},
}

var carryAwards = []scoreGift{
	{1, 91203109}, {2, 91203110}, {3, 91203111}, {5, 91203112}, {10, 91203113},
	{20, 91203114}, {50, 91203115}, {100, 91203116},
}

// BossAwardGift returns the settlement gift for a damage score: the greatest
// bracket whose range the score reaches (activity_ragnarok_award.lua).
func BossAwardGift(score int64) (int64, bool) {
	var chosen int64
	for _, row := range bossAwards {
		if score >= row.Range {
			chosen = row.GiftID
		}
	}
	return chosen, chosen != 0
}

// RankGift returns the score or carry rank settlement gift of one rank. The
// first range covering the rank wins; ranks beyond 100 earn nothing.
func RankGift(carry bool, rank int64) (int64, bool) {
	table := scoreAwards
	if carry {
		table = carryAwards
	}
	if rank <= 0 {
		return 0, false
	}
	for _, row := range table {
		if rank <= row.Range {
			return row.GiftID, true
		}
	}
	return 0, false
}

// SingleMonsterIDs are activity_ragnarok_boss_single.lua rows 1-3.
var SingleMonsterIDs = []int64{12030201, 12030202, 12030203}

// TeamMonsterIDs are activity_ragnarok_boss_team.lua rows 1-3.
var TeamMonsterIDs = []int64{12030204, 12030205, 12030206}
