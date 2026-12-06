// Package wavee11c holds the pure rules of the Wave E11C activities: 1125
// Snow Fight (activity_snowball.lua, SnowBall.lua), 1129 Da Call
// (activity_skin_warmup.lua, Activity1129.lua) and 1152 Party Star Award
// (activity_party_mission.lua, activity_party_timeline.lua, Activity1152.lua).
// It reads no clock, SQL, transaction or wire type.
package wavee11c

const (
	// Activity1125ID is event 1125 (xyd.Activities.SnowBall, SnowBall.lua).
	Activity1125ID int64 = 1125
	// Activity1129ID is event 1129 (xyd.Activities.SkinWarmUp, Activity1129.lua).
	Activity1129ID int64 = 1129
	// Activity1152ID is event 1152 (Activity1152.lua, "Party Star Award").
	Activity1152ID int64 = 1152

	// PolicyID is the contract identity the receipts and grants record.
	PolicyID = "I11A_EVENTS_WAVE_E11C_V1"

	// SnowBallItemID and SnowBallSuperItemID are misc.lua
	// activity_snowball_item and activity_snowball_super_item.
	SnowBallItemID      int64 = 50001462
	SnowBallSuperItemID int64 = 50001463
	// SnowBallBuyCost and SnowBallBuyNum are misc.lua
	// activity_snowball_buy_cost and activity_snowball_buy_num: 2466 sells
	// ten normal snow balls for 100 crystal.
	SnowBallBuyCost int64 = 100
	SnowBallBuyNum  int64 = 10
	// SnowBallModelInitNum is misc.lua activity_snowball_model_init_num, the
	// models details.models carries per load.
	SnowBallModelInitNum int64 = 30
	// SnowBallRankRange and SnowBallRankItemID are misc.lua
	// activity_snowball_rank_reward_range and _item.
	SnowBallRankRange  int64 = 100
	SnowBallRankItemID int64 = 120001073
	// SnowBallHintRateScale is the activity_snowball.lua hit rate scale
	// (8000 of 10000 is eighty percent).
	SnowBallHitRateScale int64 = 10000

	// SnowBallNormalType and SnowBallSuperType are the client snowType values
	// (SnowBallWindow.lua:13-14): the request's sub_award_id selects the item
	// and the hit_rate or super_hit_rate column.
	SnowBallNormalType int64 = 0
	SnowBallSuperType  int64 = 1

	// SupportCost is misc.lua skin_warmup_cost: every support after the free
	// daily one costs 100 crystal.
	SupportCost int64 = 100

	// PartyDays is activity.lua row 1152 days (7); days 1-2 are the first
	// partner, 3-4 the second and 5-6 the third (activity_party_timeline.lua).
	PartyDays int64 = 7
)

// SnowModel is one activity_snowball.lua row. RewardType 1 names an item id
// and 2 a gift.lua row; DailyLimit -1 means no limit (the limit itself has no
// server-visible producer in this wave, see the UNKNOWN note in rules.go).
type SnowModel struct {
	ModelID      int64
	AppearRate   int64
	BaseSpeed    int64
	HitRate      int64
	SuperHitRate int64
	RewardType   int64
	RewardID     int64
	DailyLimit   int64
}

// SnowModels is activity_snowball.lua in row order.
var SnowModels = []SnowModel{
	{ModelID: 10001093, AppearRate: 60, BaseSpeed: 6, HitRate: 8000, SuperHitRate: 10000, RewardType: 1, RewardID: 40001093, DailyLimit: -1},
	{ModelID: 10001105, AppearRate: 60, BaseSpeed: 6, HitRate: 8000, SuperHitRate: 10000, RewardType: 1, RewardID: 40001105, DailyLimit: -1},
	{ModelID: 10001073, AppearRate: 60, BaseSpeed: 6, HitRate: 8000, SuperHitRate: 10000, RewardType: 1, RewardID: 40001073, DailyLimit: -1},
	{ModelID: 10001118, AppearRate: 60, BaseSpeed: 6, HitRate: 8000, SuperHitRate: 10000, RewardType: 1, RewardID: 40001118, DailyLimit: -1},
	{ModelID: 10001137, AppearRate: 60, BaseSpeed: 6, HitRate: 3000, SuperHitRate: 10000, RewardType: 1, RewardID: 40001137, DailyLimit: 200},
	{ModelID: 10001164, AppearRate: 60, BaseSpeed: 6, HitRate: 8000, SuperHitRate: 10000, RewardType: 1, RewardID: 40001164, DailyLimit: -1},
	{ModelID: 10001038, AppearRate: 60, BaseSpeed: 6, HitRate: 8000, SuperHitRate: 10000, RewardType: 1, RewardID: 40001038, DailyLimit: -1},
	{ModelID: 10001030, AppearRate: 60, BaseSpeed: 6, HitRate: 8000, SuperHitRate: 10000, RewardType: 1, RewardID: 40001030, DailyLimit: -1},
	{ModelID: 10001015, AppearRate: 60, BaseSpeed: 6, HitRate: 8000, SuperHitRate: 10000, RewardType: 1, RewardID: 40001015, DailyLimit: -1},
	{ModelID: 10001029, AppearRate: 60, BaseSpeed: 6, HitRate: 8000, SuperHitRate: 10000, RewardType: 1, RewardID: 40001029, DailyLimit: -1},
	{ModelID: 10001017, AppearRate: 60, BaseSpeed: 6, HitRate: 8000, SuperHitRate: 10000, RewardType: 1, RewardID: 40001017, DailyLimit: -1},
	{ModelID: 10001120, AppearRate: 60, BaseSpeed: 6, HitRate: 8000, SuperHitRate: 10000, RewardType: 1, RewardID: 40001120, DailyLimit: -1},
	{ModelID: 10001106, AppearRate: 60, BaseSpeed: 6, HitRate: 8000, SuperHitRate: 10000, RewardType: 1, RewardID: 40001106, DailyLimit: -1},
	{ModelID: 10001051, AppearRate: 60, BaseSpeed: 6, HitRate: 8000, SuperHitRate: 10000, RewardType: 1, RewardID: 40001051, DailyLimit: -1},
	{ModelID: 10001035, AppearRate: 60, BaseSpeed: 6, HitRate: 3000, SuperHitRate: 10000, RewardType: 1, RewardID: 40001035, DailyLimit: 200},
	{ModelID: 10001009, AppearRate: 60, BaseSpeed: 6, HitRate: 8000, SuperHitRate: 10000, RewardType: 1, RewardID: 40001009, DailyLimit: -1},
	{ModelID: 10001094, AppearRate: 60, BaseSpeed: 6, HitRate: 8000, SuperHitRate: 10000, RewardType: 1, RewardID: 40001094, DailyLimit: -1},
	{ModelID: 10001012, AppearRate: 60, BaseSpeed: 6, HitRate: 8000, SuperHitRate: 10000, RewardType: 1, RewardID: 40001012, DailyLimit: -1},
	{ModelID: 10001083, AppearRate: 60, BaseSpeed: 6, HitRate: 8000, SuperHitRate: 10000, RewardType: 1, RewardID: 40001083, DailyLimit: -1},
	{ModelID: 10001060, AppearRate: 60, BaseSpeed: 6, HitRate: 8000, SuperHitRate: 10000, RewardType: 1, RewardID: 40001060, DailyLimit: -1},
	{ModelID: 10001049, AppearRate: 60, BaseSpeed: 6, HitRate: 8000, SuperHitRate: 10000, RewardType: 1, RewardID: 40001049, DailyLimit: -1},
	{ModelID: 10001111, AppearRate: 60, BaseSpeed: 6, HitRate: 8000, SuperHitRate: 10000, RewardType: 1, RewardID: 40001111, DailyLimit: -1},
	{ModelID: 10001097, AppearRate: 60, BaseSpeed: 6, HitRate: 8000, SuperHitRate: 10000, RewardType: 1, RewardID: 40001097, DailyLimit: -1},
	{ModelID: 10001044, AppearRate: 60, BaseSpeed: 6, HitRate: 8000, SuperHitRate: 10000, RewardType: 1, RewardID: 40001044, DailyLimit: -1},
	{ModelID: 10001057, AppearRate: 60, BaseSpeed: 6, HitRate: 8000, SuperHitRate: 10000, RewardType: 1, RewardID: 40001057, DailyLimit: -1},
	{ModelID: 10001039, AppearRate: 60, BaseSpeed: 6, HitRate: 8000, SuperHitRate: 10000, RewardType: 1, RewardID: 40001039, DailyLimit: -1},
	{ModelID: 10001018, AppearRate: 60, BaseSpeed: 6, HitRate: 8000, SuperHitRate: 10000, RewardType: 1, RewardID: 40001018, DailyLimit: -1},
	{ModelID: 10001014, AppearRate: 60, BaseSpeed: 6, HitRate: 8000, SuperHitRate: 10000, RewardType: 1, RewardID: 40001014, DailyLimit: -1},
	{ModelID: 10001050, AppearRate: 60, BaseSpeed: 6, HitRate: 8000, SuperHitRate: 10000, RewardType: 1, RewardID: 40001050, DailyLimit: -1},
	{ModelID: 10001043, AppearRate: 60, BaseSpeed: 6, HitRate: 8000, SuperHitRate: 10000, RewardType: 1, RewardID: 40001043, DailyLimit: -1},
	{ModelID: 10001032, AppearRate: 60, BaseSpeed: 6, HitRate: 3000, SuperHitRate: 10000, RewardType: 1, RewardID: 40001032, DailyLimit: 300},
	{ModelID: 10001045, AppearRate: 60, BaseSpeed: 6, HitRate: 3000, SuperHitRate: 10000, RewardType: 1, RewardID: 40001045, DailyLimit: 80},
	{ModelID: 10001059, AppearRate: 60, BaseSpeed: 6, HitRate: 3000, SuperHitRate: 10000, RewardType: 1, RewardID: 40001059, DailyLimit: 300},
	{ModelID: 10001071, AppearRate: 60, BaseSpeed: 6, HitRate: 3000, SuperHitRate: 10000, RewardType: 1, RewardID: 40001071, DailyLimit: 300},
	{ModelID: 10001077, AppearRate: 60, BaseSpeed: 6, HitRate: 3000, SuperHitRate: 10000, RewardType: 1, RewardID: 40001077, DailyLimit: 80},
	{ModelID: 10001087, AppearRate: 60, BaseSpeed: 6, HitRate: 3000, SuperHitRate: 10000, RewardType: 1, RewardID: 40001087, DailyLimit: 80},
	{ModelID: 10001095, AppearRate: 60, BaseSpeed: 6, HitRate: 3000, SuperHitRate: 10000, RewardType: 1, RewardID: 40001095, DailyLimit: 300},
	{ModelID: 10001100, AppearRate: 60, BaseSpeed: 6, HitRate: 3000, SuperHitRate: 10000, RewardType: 1, RewardID: 40001100, DailyLimit: -1},
	{ModelID: 40001173, AppearRate: 60, BaseSpeed: 6, HitRate: 8000, SuperHitRate: 10000, RewardType: 2, RewardID: 91990080, DailyLimit: -1},
	{ModelID: 40001063, AppearRate: 60, BaseSpeed: 6, HitRate: 7000, SuperHitRate: 10000, RewardType: 2, RewardID: 91990081, DailyLimit: -1},
	{ModelID: 40001096, AppearRate: 60, BaseSpeed: 6, HitRate: 7000, SuperHitRate: 10000, RewardType: 2, RewardID: 91990082, DailyLimit: -1},
	{ModelID: 40001003, AppearRate: 60, BaseSpeed: 6, HitRate: 7000, SuperHitRate: 10000, RewardType: 2, RewardID: 91990083, DailyLimit: -1},
	{ModelID: 40001101, AppearRate: 60, BaseSpeed: 6, HitRate: 7000, SuperHitRate: 10000, RewardType: 2, RewardID: 91990084, DailyLimit: -1},
	{ModelID: 40001021, AppearRate: 60, BaseSpeed: 6, HitRate: 7000, SuperHitRate: 10000, RewardType: 2, RewardID: 91990085, DailyLimit: -1},
	{ModelID: 40001069, AppearRate: 60, BaseSpeed: 6, HitRate: 7000, SuperHitRate: 10000, RewardType: 2, RewardID: 91990086, DailyLimit: -1},
	{ModelID: 40001086, AppearRate: 60, BaseSpeed: 6, HitRate: 7000, SuperHitRate: 10000, RewardType: 2, RewardID: 91990087, DailyLimit: -1},
	{ModelID: 40002002, AppearRate: 60, BaseSpeed: 6, HitRate: 7000, SuperHitRate: 10000, RewardType: 2, RewardID: 91990088, DailyLimit: -1},
	{ModelID: 40001001, AppearRate: 60, BaseSpeed: 6, HitRate: 7000, SuperHitRate: 10000, RewardType: 2, RewardID: 91990089, DailyLimit: -1},
	{ModelID: 12001028, AppearRate: 100, BaseSpeed: 8, HitRate: 1000, SuperHitRate: 10000, RewardType: 2, RewardID: 90001735, DailyLimit: 20},
	{ModelID: 12001029, AppearRate: 100, BaseSpeed: 8, HitRate: 2000, SuperHitRate: 10000, RewardType: 2, RewardID: 90001734, DailyLimit: 50},
}

// SnowGiftIDs is every reward_type 2 gift the definition must ship. The two
// daily-chest rows name random dropbox gifts.
func SnowGiftIDs() []int64 {
	return []int64{
		91990080, 91990081, 91990082, 91990083, 91990084, 91990085, 91990086, 91990087,
		91990088, 91990089, 90001735, 90001734,
	}
}

// SupportRow is one activity_skin_warmup.lua row. ServerCharge is the server
// popularity threshold of the shared discount, Charge the personal popularity
// threshold of the personal row, GiftID the claim reward.
type SupportRow struct {
	ID             int64
	ServerCharge   int64
	ServerDiscount float64
	Charge         int64
	Discount       float64
	GiftID         int64
}

// SupportRows is activity_skin_warmup.lua in row order.
var SupportRows = []SupportRow{
	{ID: 1, ServerCharge: 20000, ServerDiscount: 0.9, Charge: 5, Discount: 0.9, GiftID: 90001730},
	{ID: 2, ServerCharge: 50000, ServerDiscount: 0.8, Charge: 15, Discount: 0.8, GiftID: 90001731},
	{ID: 3, ServerCharge: 75000, ServerDiscount: 0.7, Charge: 30, Discount: 0.6, GiftID: 90001732},
}

// SupportRowOf returns one activity_skin_warmup.lua row.
func SupportRowOf(id int64) (SupportRow, bool) {
	for _, row := range SupportRows {
		if row.ID == id {
			return row, true
		}
	}
	return SupportRow{}, false
}

// SupportGiftIDs is every gift the 1129 claim arm grants.
func SupportGiftIDs() []int64 {
	out := make([]int64, 0, len(SupportRows))
	for _, row := range SupportRows {
		out = append(out, row.GiftID)
	}
	return out
}

// PartyMission is one activity_party_mission.lua row.
type PartyMission struct {
	ID        int64
	Type      int64
	SubType   int64
	Condition int64
	GiftID    int64
}

// PartyMissions is activity_party_mission.lua in row order.
var PartyMissions = []PartyMission{
	{ID: 1001, Type: 1, SubType: 1, Condition: 1, GiftID: 90001795},
	{ID: 1002, Type: 1, SubType: 3, Condition: 10, GiftID: 90001796},
	{ID: 1003, Type: 1, SubType: 3, Condition: 20, GiftID: 90001797},
	{ID: 1004, Type: 1, SubType: 4, Condition: 3000, GiftID: 90001798},
	{ID: 1005, Type: 1, SubType: 4, Condition: 8000, GiftID: 90001799},
	{ID: 2001, Type: 2, SubType: 5, Condition: 4000, GiftID: 90001800},
	{ID: 2002, Type: 2, SubType: 5, Condition: 4000, GiftID: 90001801},
	{ID: 2003, Type: 2, SubType: 5, Condition: 4000, GiftID: 90001802},
	{ID: 2004, Type: 2, SubType: 5, Condition: 8000, GiftID: 90001803},
	{ID: 2005, Type: 2, SubType: 5, Condition: 9000, GiftID: 90001804},
	{ID: 2006, Type: 2, SubType: 5, Condition: 8000, GiftID: 90001805},
	{ID: 2007, Type: 2, SubType: 5, Condition: 10000, GiftID: 90001806},
	{ID: 2008, Type: 2, SubType: 5, Condition: 10000, GiftID: 90001807},
	{ID: 2009, Type: 2, SubType: 5, Condition: 10000, GiftID: 90001808},
	{ID: 2010, Type: 2, SubType: 6, Condition: 9888, GiftID: 90001809},
	{ID: 2011, Type: 2, SubType: 6, Condition: 7888, GiftID: 90001810},
	{ID: 2012, Type: 2, SubType: 6, Condition: 7888, GiftID: 90001811},
}

// PartyMissionOf returns one activity_party_mission.lua row.
func PartyMissionOf(id int64) (PartyMission, bool) {
	for _, mission := range PartyMissions {
		if mission.ID == id {
			return mission, true
		}
	}
	return PartyMission{}, false
}

// PartyStages is activity_party_timeline.lua: partners 10001045 (rows 1-2),
// 10001117 (rows 3-4) and 10001067 (rows 5-6). Row 7 (partner 0) is the
// after-party placeholder.
var PartyStages = []int64{10001045, 10001117, 10001067}

// PartyStageMissionIDs is the nine mission ids of one partner stage, in
// client list order (activity_party_timeline.lua mission_ids).
var PartyStageMissionIDs = [][]int64{
	{1001, 1002, 1003, 1004, 1005, 2001, 2004, 2007, 2010},
	{1001, 1002, 1003, 1004, 1005, 2002, 2005, 2008, 2011},
	{1001, 1002, 1003, 1004, 1005, 2003, 2006, 2009, 2012},
}

// PartyExtraNums and PartyExtraGifts are misc.lua activity_party_extra_num and
// activity_party_extra_gift: the three star thresholds and their gifts.
var (
	PartyExtraNums  = []int64{5, 10, 15}
	PartyExtraGifts = []int64{99991012, 99991013, 99991014}
)

// PartyGiftIDs is every gift 1152 can grant.
func PartyGiftIDs() []int64 {
	out := make([]int64, 0, len(PartyMissions)+len(PartyExtraGifts))
	for _, mission := range PartyMissions {
		out = append(out, mission.GiftID)
	}
	return append(out, PartyExtraGifts...)
}
