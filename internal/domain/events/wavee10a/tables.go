// Package wavee10a holds the pure rules of the Wave E10A activities:
// 1037 Spring Dial (a ten-row weighted wheel), 1068 Gashapon (two compiled
// drop pools, a 20-pull pity), 1086 VIP Box Draw (a VIP-gated hero chest with a
// magic-card scroll bonus), 1160 Pet Grow Up (five sequential bag tiers),
// 1175 Magic Vending Machine (a display-only summon target) and 1227 Alice Box
// 2 (three daily points tiers). It reads no clock, SQL, transaction or wire
// type; the client tables it compiles are cited on each table below.
package wavee10a

const (
	// SpringDialActivityID is event 1037 (activity.lua:1037, 春節大轉盤).
	SpringDialActivityID int64 = 1037
	// GashaponActivityID is event 1068 (activity.lua:1068, Gacha).
	GashaponActivityID int64 = 1068
	// VIPBoxDrawActivityID is event 1086 (activity.lua:1086, 英_聖誕節抽卡活動;
	// enums.lua:1774 xyd.Activities.VipBoxDraw).
	VIPBoxDrawActivityID int64 = 1086
	// PetGrowUpActivityID is event 1160 (activity.lua:1160, 萌寵成長大禮包;
	// enums.lua:1824 xyd.Activities.PetGrowUpSell).
	PetGrowUpActivityID int64 = 1160
	// MagicVendingActivityID is event 1175 (activity.lua:1175, 魔法販賣機).
	MagicVendingActivityID int64 = 1175
	// AliceBox2ActivityID is event 1227 (activity.lua:1227, 愛麗絲糖果盒子复刻;
	// enums.lua:1867 xyd.Activities.AliceBox2).
	AliceBox2ActivityID int64 = 1227

	// PolicyID is the contract identity the claim receipts record.
	PolicyID = "I11A_EVENT_WAVE_E10A_POLICY_V1"

	// SpringDialFreeChances is rule 1 of NEWYEAR_TRUNTABLE_RULE_TEXT: logging in
	// during the event earns one free Lucky Wheel time.
	SpringDialFreeChances int64 = 1
	// SpringDialDiamondsPerChance is rule 2/3: each separate paid row of 300
	// diamonds earns one chance and rows are never accumulated.
	SpringDialDiamondsPerChance int64 = 300
	// SpringDialTotalWeight is activity_turntable_gift.lua's drop_rate sum.
	SpringDialTotalWeight int64 = 10000
	// SpringDialStarItemID is the client's lucky-star pseudo item id it renders
	// from award.lucky_star (AlertAwardWindow.lua:171-172).
	SpringDialStarItemID int64 = -100

	// GashaponLoginCoinsPerDay is ANNIVERSARY_GACHA_RULE_TEXT rule 3: the first
	// login of a game day grants one Gashapon coin.
	GashaponLoginCoinsPerDay int64 = 1
	// GashaponMedalPerCoin is rule 3: 150 daily-quest active medals grant one coin.
	GashaponMedalPerCoin int64 = 150
	// GashaponDiamondsPerCoin is rule 4: each separate paid row of 300 diamonds
	// earns one coin (400 and 200 charged separately earn one, not two).
	GashaponDiamondsPerCoin int64 = 300
	// GashaponPityThreshold is misc.lua gacha_max_gift_time (20).
	GashaponPityThreshold int64 = 20
	// GashaponPityGiftID is gift.lua 90001772, whose only content is one roll of
	// dropbox 470009.
	GashaponPityGiftID int64 = 90001772
	// GashaponNormalRows and GashaponPityRows are dropbox.lua's row census.
	GashaponNormalRows = 35
	GashaponPityRows   = 3
	// GashaponPoolWeight is both groups' drop_rate sum.
	GashaponPoolWeight int64 = 10000

	// VIPBoxCrystalCost is misc.lua activity_en_christmas_new_chest/old_chest
	// (4888 each).
	VIPBoxCrystalCost int64 = 4888
	// VIPBoxFirstLevel and VIPBoxSecondLevel are VipBoxDrawWindow.lua:6-9's
	// required VIP for box 1 and box 2.
	VIPBoxFirstLevel  int64 = 9
	VIPBoxSecondLevel int64 = 5
	// VIPBoxMagicCardSides is ACTIVITY_VIP_BOX_DRAW_TEXT rule 3: the magic card
	// shows 0..5.
	VIPBoxMagicCardSides int64 = 6
	// VIPBoxScrollItemOffset maps a hero id to the hero's 契約書 item
	// (10001071 -> 40001071, item.lua type 3).
	VIPBoxScrollItemOffset int64 = 30000000

	// PetGrowUpBagCount is activity_petgrowup.lua's row count.
	PetGrowUpBagCount int64 = 5
	// PetGrowUpCrystalResource is the i5 scalar the bags cost.
	PetGrowUpCrystalResource = "crystal"

	// AliceBox2RatePerPoint is misc.lua activity_alice_box2_rate (0.1): ten
	// spent diamonds are one point.
	AliceBox2DiamondsPerPoint int64 = 10
	// AliceBox2TierCount is activity_alice_box2.lua's row count.
	AliceBox2TierCount int64 = 3
)

// Drop is one compiled dropbox.lua row.
type Drop struct {
	ItemID int64
	Amount int64
	Rate   int64
	Hero   bool
}

// GashaponNormalPool is dropbox.lua group 470008 扭蛋普通库.
var GashaponNormalPool = []Drop{
	{ItemID: 50001702, Amount: 1, Rate: 400},
	{ItemID: 10001237, Amount: 1, Rate: 300, Hero: true},
	{ItemID: 10001189, Amount: 1, Rate: 300, Hero: true},
	{ItemID: 10001207, Amount: 1, Rate: 300, Hero: true},
	{ItemID: 10001108, Amount: 1, Rate: 300, Hero: true},
	{ItemID: 90001027, Amount: 5, Rate: 300},
	{ItemID: 41012, Amount: 40, Rate: 200},
	{ItemID: 41013, Amount: 40, Rate: 200},
	{ItemID: 41003, Amount: 40, Rate: 300},
	{ItemID: 41005, Amount: 40, Rate: 300},
	{ItemID: 41004, Amount: 40, Rate: 300},
	{ItemID: 41006, Amount: 40, Rate: 300},
	{ItemID: 41007, Amount: 40, Rate: 300},
	{ItemID: 41009, Amount: 40, Rate: 300},
	{ItemID: 41010, Amount: 40, Rate: 300},
	{ItemID: 41011, Amount: 40, Rate: 300},
	{ItemID: 41008, Amount: 40, Rate: 300},
	{ItemID: 50001113, Amount: 1, Rate: 50},
	{ItemID: 50001046, Amount: 1, Rate: 50},
	{ItemID: 50005011, Amount: 5, Rate: 350},
	{ItemID: 50001475, Amount: 5, Rate: 300},
	{ItemID: 50001005, Amount: 10, Rate: 300},
	{ItemID: 50001089, Amount: 10, Rate: 350},
	{ItemID: 50001704, Amount: 1, Rate: 300},
	{ItemID: 50001705, Amount: 1, Rate: 300},
	{ItemID: 50001703, Amount: 1, Rate: 300},
	{ItemID: 50001885, Amount: 1, Rate: 400},
	{ItemID: 50001181, Amount: 1, Rate: 150},
	{ItemID: 50001375, Amount: 2, Rate: 400},
	{ItemID: 50001013, Amount: 100, Rate: 300},
	{ItemID: 50001011, Amount: 10, Rate: 300},
	{ItemID: 50001090, Amount: 20, Rate: 300},
	{ItemID: 50001174, Amount: 1, Rate: 400},
	{ItemID: 50001175, Amount: 1, Rate: 100},
	{ItemID: 50001015, Amount: 6, Rate: 350},
}

// GashaponPityPool is dropbox.lua group 470009 扭蛋高级库, the three rarest
// rows of activity_anniversary_gacha.lua.
var GashaponPityPool = []Drop{
	{ItemID: 50001701, Amount: 1, Rate: 4000},
	{ItemID: 10001260, Amount: 1, Rate: 3000, Hero: true},
	{ItemID: 10001215, Amount: 1, Rate: 3000, Hero: true},
}

// SpringDialRow is one activity_turntable_gift.lua row. A row with LuckyStar or
// ExtraSpin grants no gift row; GiftID is then zero.
type SpringDialRow struct {
	Index     int64
	GiftID    int64
	Rate      int64
	LuckyStar bool
	ExtraSpin bool
}

// SpringDialRows is activity_turntable_gift.lua in row order.
var SpringDialRows = []SpringDialRow{
	{Index: 1, GiftID: 90007001, Rate: 1500},
	{Index: 2, Rate: 1000, LuckyStar: true},
	{Index: 3, GiftID: 90007003, Rate: 1500},
	{Index: 4, GiftID: 90007004, Rate: 1500},
	{Index: 5, Rate: 1000, LuckyStar: true},
	{Index: 6, GiftID: 90007006, Rate: 500},
	{Index: 7, Rate: 1000, ExtraSpin: true},
	{Index: 8, GiftID: 90007008, Rate: 500},
	{Index: 9, Rate: 1000, LuckyStar: true},
	{Index: 10, GiftID: 90007010, Rate: 500},
}

// SpringDialGiftIDs lists every gift row the wheel can grant. Row 7 pays its
// reward_times=1 as an extra spin and grants no gift.
func SpringDialGiftIDs() []int64 {
	out := make([]int64, 0, len(SpringDialRows))
	for _, row := range SpringDialRows {
		if row.GiftID > 0 {
			out = append(out, row.GiftID)
		}
	}
	return out
}

// VIPBoxHero is one activity_en_christmas_hero.lua row of a drawable box.
type VIPBoxHero struct {
	HeroID int64
	Rare   bool
}

// VIPBoxFirstPool is the VIP9 chest (award_id 2): activity_en_christmas_hero.lua
// type 2, six rarity-1 girls and the two rarity-2 rare girls.
var VIPBoxFirstPool = []VIPBoxHero{
	{HeroID: 10001092}, {HeroID: 10001100}, {HeroID: 10001045},
	{HeroID: 10001087}, {HeroID: 10001064}, {HeroID: 10001084},
	{HeroID: 10001152, Rare: true}, {HeroID: 10001156, Rare: true},
}

// VIPBoxSecondPool is the VIP5 chest (award_id 1): activity_en_christmas_hero.lua
// type 1, eight girls.
var VIPBoxSecondPool = []VIPBoxHero{
	{HeroID: 10001071}, {HeroID: 10001035}, {HeroID: 10001059},
	{HeroID: 10001045}, {HeroID: 10001052}, {HeroID: 10001061},
	{HeroID: 10001077}, {HeroID: 10001067},
}

// PetGrowUpBag is one activity_petgrowup.lua row: its sequential tier, crystal
// price and the three gift choices the client offers.
type PetGrowUpBag struct {
	ID      int64
	Price   int64
	GiftIDs []int64
}

// PetGrowUpBags is activity_petgrowup.lua in row order.
var PetGrowUpBags = []PetGrowUpBag{
	{ID: 1, Price: 1000, GiftIDs: []int64{90001870, 90001871, 90001872}},
	{ID: 2, Price: 2000, GiftIDs: []int64{90001873, 90001874, 90001875}},
	{ID: 3, Price: 4000, GiftIDs: []int64{90001876, 90001877, 90001878}},
	{ID: 4, Price: 6000, GiftIDs: []int64{90001879, 90001880, 90001881}},
	{ID: 5, Price: 8000, GiftIDs: []int64{90001882, 90001883, 90001884}},
}

// PetGrowUpGiftIDs lists every gift row the five bags can grant.
func PetGrowUpGiftIDs() []int64 {
	out := make([]int64, 0, len(PetGrowUpBags)*3)
	for _, bag := range PetGrowUpBags {
		out = append(out, bag.GiftIDs...)
	}
	return out
}

// AliceBox2Row is one activity_alice_box2.lua row: the daily point cost, the
// per-day redemption limit and the gift it pays.
type AliceBox2Row struct {
	ID     int64
	Cost   int64
	Limit  int64
	GiftID int64
}

// AliceBox2Rows is activity_alice_box2.lua in row order.
var AliceBox2Rows = []AliceBox2Row{
	{ID: 1, Cost: 250, Limit: 10, GiftID: 99091001},
	{ID: 2, Cost: 500, Limit: 4, GiftID: 99091002},
	{ID: 3, Cost: 1000, Limit: 4, GiftID: 99091003},
}

// AliceBox2GiftIDs lists the three gift rows the boxes pay.
func AliceBox2GiftIDs() []int64 {
	out := make([]int64, 0, len(AliceBox2Rows))
	for _, row := range AliceBox2Rows {
		out = append(out, row.GiftID)
	}
	return out
}
