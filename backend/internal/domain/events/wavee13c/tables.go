// Package wavee13c holds the pure rules of the Wave E13C lotteries:
// activity 1116 Happy Lottery (MIDs 2208-2211) and activity 1148 Consume
// Lottery (MIDs 2224-2228). It reads no clock, SQL, transaction or wire type.
package wavee13c

// Activity ids are the client activity.lua rows.
const (
	// ActivityHappyID is event 1116 Happy Lottery (Activity1116.lua).
	ActivityHappyID int64 = 1116
	// ActivityConsumeID is event 1148 Consume Lottery (Activity1148.lua).
	ActivityConsumeID int64 = 1148

	// PolicyID is the contract identity the receipts and mail record.
	PolicyID = "I11A_EVENTS_V1"

	// StatePeriod is the one mutable per-player row (extras, points, buy counts).
	StatePeriod = "state"

	// RoundSeconds is one round per day; the window countdown reads
	// award_time + IntervalSeconds (Activity1116.lua:459-462).
	RoundSeconds int64 = 86400
	// IntervalSeconds is misc.lua activity_lottery_interval ("100").
	IntervalSeconds int64 = 100

	// HappyTicketItem is misc.lua activity_lottery_item ("50001491").
	HappyTicketItem int64 = 50001491
	// ConsumeTicketItem is misc.lua activity_lottery_consume_item ("50001539").
	ConsumeTicketItem int64 = 50001539
	// HappyChargePerExtra is misc.lua activity_lottery_charge ("100"): every
	// 100 charged diamonds grants one selection in that round.
	HappyChargePerExtra int64 = 100
	// ConsumePrice is misc.lua activity_lottery_consume_price ("188").
	ConsumePrice int64 = 188
	// ConsumePointPerBuy is misc.lua activity_lottery_consume_pt ("10").
	ConsumePointPerBuy int64 = 10

	// HappyLuckyGift is misc.lua activity_lottery_lucky_gift ("90001696").
	HappyLuckyGift int64 = 90001696
	// ConsumeLuckyGift is misc.lua activity_lottery_consume_lucky_gift ("99991000").
	ConsumeLuckyGift int64 = 99991000

	// MaxShopCount is the client EditBox cap (LotteryBuyConsumeWindow.lua:203).
	MaxShopCount int64 = 999
	// MaxPickPage bounds every occurrence-wide pick read; it is the shared
	// claim-page ceiling.
	MaxPickPage = 1000
)

// Round is one row of data/tables/activity_lottery.lua or
// activity_lottery_consume.lua.
type Round struct {
	Day       int64
	GiftID    int64
	TicketNum int64
	LuckyNum  int64
}

// HappyRounds is activity_lottery.lua (7 rows).
var HappyRounds = []Round{
	{Day: 1, GiftID: 90001697, TicketNum: 350, LuckyNum: 35},
	{Day: 2, GiftID: 90001698, TicketNum: 250, LuckyNum: 25},
	{Day: 3, GiftID: 90001699, TicketNum: 250, LuckyNum: 25},
	{Day: 4, GiftID: 90001700, TicketNum: 250, LuckyNum: 25},
	{Day: 5, GiftID: 90001701, TicketNum: 300, LuckyNum: 30},
	{Day: 6, GiftID: 90001702, TicketNum: 100, LuckyNum: 10},
	{Day: 7, GiftID: 90001703, TicketNum: 100, LuckyNum: 10},
}

// ConsumeRounds is activity_lottery_consume.lua (44 rows cycling 99991002-05).
var ConsumeRounds = func() []Round {
	rows := make([]Round, 0, 44)
	gifts := []int64{99991002, 99991003, 99991004, 99991005}
	for index := int64(1); index <= 44; index++ {
		rows = append(rows, Round{Day: index, GiftID: gifts[(index-1)%4], TicketNum: 1000, LuckyNum: 12})
	}
	return rows
}()

// ShopRow is one row of activity_lottery_consume_shop.lua. Hero marks the
// row whose goods id is a hero acquisition item (10001222 Caroline, item type
// -1), which grants the character entity instead of a stack item.
type ShopRow struct {
	ID       int64
	ItemID   int64
	Num      int64
	Pt       int64
	BuyLimit int64
	VIPLimit int64
	Hero     bool
}

// ConsumeShop is activity_lottery_consume_shop.lua.
var ConsumeShop = []ShopRow{
	{ID: 1, ItemID: 10001222, Num: 1, Pt: 480, BuyLimit: -1, VIPLimit: 0, Hero: true},
	{ID: 2, ItemID: 50005193, Num: 1, Pt: 520, BuyLimit: 1, VIPLimit: 0},
	{ID: 3, ItemID: 90001009, Num: 10, Pt: 170, BuyLimit: 20, VIPLimit: 0},
	{ID: 4, ItemID: 50035018, Num: 1, Pt: 880, BuyLimit: 3, VIPLimit: 0},
	{ID: 5, ItemID: 50001375, Num: 1, Pt: 25, BuyLimit: 5, VIPLimit: 0},
	{ID: 6, ItemID: 50001016, Num: 5, Pt: 25, BuyLimit: 10, VIPLimit: 0},
	{ID: 7, ItemID: 50001174, Num: 1, Pt: 12, BuyLimit: -1, VIPLimit: 0},
	{ID: 8, ItemID: 50001407, Num: 1, Pt: 18, BuyLimit: -1, VIPLimit: 0},
	{ID: 9, ItemID: 50001178, Num: 1, Pt: 18, BuyLimit: 5, VIPLimit: 0},
}

// RoundFor returns the table row of one round day.
func RoundFor(activityID, day int64) (Round, bool) {
	rows := roundsOf(activityID)
	if len(rows) == 0 || day < 1 {
		return Round{}, false
	}
	return rows[(day-1)%int64(len(rows))], true
}

// RoundsOf lists the activity's round table.
func RoundsOf(activityID int64) []Round {
	return roundsOf(activityID)
}

func roundsOf(activityID int64) []Round {
	switch activityID {
	case ActivityHappyID:
		return HappyRounds
	case ActivityConsumeID:
		return ConsumeRounds
	default:
		return nil
	}
}

// TicketItem is the activity's ticket stack id.
func TicketItem(activityID int64) int64 {
	if activityID == ActivityHappyID {
		return HappyTicketItem
	}
	return ConsumeTicketItem
}

// LuckyGift is the activity's consolation prize for a lucky number.
func LuckyGift(activityID int64) int64 {
	if activityID == ActivityHappyID {
		return HappyLuckyGift
	}
	return ConsumeLuckyGift
}

// RoundDays is how many daily rounds one occurrence of the activity serves.
func RoundDays(activityID int64, occurrenceDays int64) int64 {
	total := int64(len(roundsOf(activityID)))
	if occurrenceDays > 0 && occurrenceDays < total {
		return occurrenceDays
	}
	return total
}
