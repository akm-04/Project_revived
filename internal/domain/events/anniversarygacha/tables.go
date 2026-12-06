// Package anniversarygacha owns event 1187 Anniversary Gacha 2: the two
// capsule drop pools copied from stock dropbox.lua groups 9999076 and 9999077,
// the 60-pull guarantee and the coin sources the client rule text names
// (Activity1187.lua, ANNIVERSARY_GACHA2_RULE_TEXT). It reads no clock, SQL,
// transaction or wire type.
package anniversarygacha

// ActivityID is event 1187 (activity.lua row 1187: 扭蛋2, GaCha2).
const ActivityID int64 = 1187

const (
	// PityThreshold is misc.gacha2_max_gift_time: one guarantee per 60 pulls.
	PityThreshold int64 = 60
	// GuaranteeGiftID is misc.gacha2_max_gift (99991036): the gift whose only
	// content is one roll of dropbox 9999077 (gift.lua row 99991036).
	GuaranteeGiftID int64 = 99991036
	// NormalDropbox and GuaranteeDropbox are dropbox.lua group ids.
	NormalDropbox    int64 = 9999076
	GuaranteeDropbox int64 = 9999077
	// CollectionRows is activity_anniversary_gacha2.lua's row census.
	CollectionRows = 24

	// LoginCoinsPerDay is rule 3: the first login of a game day grants 1 coin.
	LoginCoinsPerDay int64 = 1
	// MedalPerCoin is rule 3: 150 daily quest active medals grant 1 coin.
	MedalPerCoin int64 = 150
	// DiamondsPerCoin is rule 4: every 300 charged diamonds grant 1 coin.
	DiamondsPerCoin int64 = 300

	// PolicyID is the contract identity the draw and claim receipts record.
	PolicyID = "I11A_EVENT_ANNIVERSARY_GACHA2_POLICY_V1"
)

// Drop is one dropbox.lua row: the granted item, its amount and its weight.
type Drop struct {
	ItemID int64
	Amount int64
	Rate   int64
	Hero   bool
}

// NormalPool is dropbox 9999076 扭蛋2普通库 (21 rows, weights total 10000).
var NormalPool = []Drop{
	{ItemID: 50001571, Amount: 1, Rate: 300},
	{ItemID: 50001572, Amount: 1, Rate: 750},
	{ItemID: 50001573, Amount: 1, Rate: 750},
	{ItemID: 10001145, Amount: 1, Rate: 400, Hero: true},
	{ItemID: 10001163, Amount: 1, Rate: 400, Hero: true},
	{ItemID: 10001154, Amount: 1, Rate: 400, Hero: true},
	{ItemID: 40001206, Amount: 5, Rate: 300},
	{ItemID: 50001011, Amount: 1, Rate: 300},
	{ItemID: 50001006, Amount: 1, Rate: 300},
	{ItemID: 50001004, Amount: 1, Rate: 500},
	{ItemID: 50001574, Amount: 1, Rate: 500},
	{ItemID: 20001092, Amount: 1, Rate: 500},
	{ItemID: 10001131, Amount: 1, Rate: 500, Hero: true},
	{ItemID: 10001104, Amount: 1, Rate: 500, Hero: true},
	{ItemID: 10001068, Amount: 1, Rate: 500, Hero: true},
	{ItemID: 50001013, Amount: 30, Rate: 900},
	{ItemID: 50001010, Amount: 1, Rate: 500},
	{ItemID: 50001014, Amount: 1, Rate: 500},
	{ItemID: 50001476, Amount: 1, Rate: 200},
	{ItemID: 50001475, Amount: 2, Rate: 500},
	{ItemID: 50001090, Amount: 5, Rate: 500},
}

// GuaranteePool is dropbox 9999077 扭蛋2高级库 (3 rows, weights total 9000).
// The three rows are exactly the rarity-3 rows of activity_anniversary_gacha2.
var GuaranteePool = []Drop{
	{ItemID: 50001570, Amount: 1, Rate: 3000},
	{ItemID: 10001206, Amount: 1, Rate: 4000, Hero: true},
	{ItemID: 50005146, Amount: 1, Rate: 2000},
}
