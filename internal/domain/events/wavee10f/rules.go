// Package wavee10f holds the pure rules of Wave E10F's two stock activities:
// 1196 Combat Power Ranking and 1155 New Server Push Pack. Every table below is
// transcribed from the stock client's own data files
// (activity_attr_range_reward.lua, activity_new_server_push.lua) and the
// windows that read them; no rule here reads a clock, transaction or wire type.
package wavee10f

import (
	"strconv"
	"strings"
)

const (
	// CombatPowerRankingActivityID is event 1196, activity.lua row 1196
	// (戰力提升活動) and enums.lua's activity 1196 window.
	CombatPowerRankingActivityID int64 = 1196
	// NewServerPushActivityID is event 1155, activity.lua row 1155
	// (新服推送禮包) and xyd.Activities.NewServerPush (enums.lua:1822).
	NewServerPushActivityID int64 = 1155

	// PolicyID is the contract identity of the wave.
	PolicyID = "I11A_EVENTS_WAVE_E10F_V1"

	// CombatPowerRankLimit is the stock window's max_num = 50
	// (Activity1196.lua:63; CommonRankWindow.lua:5).
	CombatPowerRankLimit int64 = 50
	// CombatPowerSettlementMaxRank is the highest rank
	// activity_attr_range_reward.lua rewards: its last row reaches 10000
	// (activity_attr_range_reward.lua:52-57).
	CombatPowerSettlementMaxRank int64 = 10000

	// NewServerPushWindowSeconds is the stock 259200-second window after
	// details.lev_time (MainSceneTopWindow.lua:755,766,959,3334).
	NewServerPushWindowSeconds int64 = 259200
	// NewServerPushBuyPeriodPrefix marks one occurrence-scoped pack purchase.
	NewServerPushBuyPeriodPrefix = "pack_buy:"
	// NewServerPushBuyTimesSeparator is xyd.splitToNumber's separator
	// (ActivityNewServerPushWindow.lua:119-120).
	NewServerPushBuyTimesSeparator = "|"
)

// AttrRangeReward is one activity_attr_range_reward.lua row: the highest rank
// the row reaches, its crystal and the contract item it grants.
type AttrRangeReward struct {
	Range   int64
	Crystal int64
	ItemID  int64
	ItemNum int64
}

// AttrRangeRewards is activity_attr_range_reward.lua in file order, ascending
// by range (rows 1-7).
var attrRangeRewards = []AttrRangeReward{
	{Range: 1, Crystal: 500, ItemID: 40001040, ItemNum: 180},
	{Range: 2, Crystal: 450, ItemID: 40001040, ItemNum: 100},
	{Range: 3, Crystal: 400, ItemID: 40001040, ItemNum: 80},
	{Range: 10, Crystal: 300, ItemID: 40001040, ItemNum: 50},
	{Range: 20, Crystal: 200, ItemID: 40001040, ItemNum: 40},
	{Range: 100, Crystal: 100, ItemID: 40001040, ItemNum: 30},
	{Range: 10000, Crystal: 50, ItemID: 40001040, ItemNum: 20},
}

// AttrRangeRewards returns a copy of the reward table.
func AttrRangeRewards() []AttrRangeReward { return append([]AttrRangeReward(nil), attrRangeRewards...) }

// AttrRangeRewardOf returns the row whose range reaches rank. A rank above the
// last row's CombatPowerSettlementMaxRank has no reward; a rank below 1 is
// invalid.
func AttrRangeRewardOf(rank int64) (AttrRangeReward, bool) {
	if rank < 1 {
		return AttrRangeReward{}, false
	}
	for _, row := range attrRangeRewards {
		if rank <= row.Range {
			return row, true
		}
	}
	return AttrRangeReward{}, false
}

// NewServerPushPack is one activity_new_server_push.lua row. Packs keep the
// client table's row order because buy_times is positional
// (ActivityNewServerPushWindow.lua:119-120,144-150).
type NewServerPushPack struct {
	ChargeID int64
	GiftID   int64
	Diamond  int64
	BuyLimit int64
}

var newServerPushPacks = []NewServerPushPack{
	{ChargeID: 80006006, GiftID: 90009706, Diamond: 60, BuyLimit: 3},
	{ChargeID: 80006001, GiftID: 90009701, Diamond: 300, BuyLimit: 1},
	{ChargeID: 80006002, GiftID: 90009702, Diamond: 300, BuyLimit: 5},
	{ChargeID: 80006003, GiftID: 90009703, Diamond: 600, BuyLimit: 3},
	{ChargeID: 80006004, GiftID: 90009704, Diamond: 1200, BuyLimit: 2},
	{ChargeID: 80006005, GiftID: 90009705, Diamond: 6000, BuyLimit: 1},
}

// NewServerPushPacks returns a copy of the pack table in client row order.
func NewServerPushPacks() []NewServerPushPack {
	return append([]NewServerPushPack(nil), newServerPushPacks...)
}

// NewServerPushPackOfCharge returns the pack that owns one charge id.
func NewServerPushPackOfCharge(chargeID int64) (NewServerPushPack, bool) {
	for _, pack := range newServerPushPacks {
		if pack.ChargeID == chargeID {
			return pack, true
		}
	}
	return NewServerPushPack{}, false
}

// NewServerPushBuyPeriod is the occurrence-scoped claim period of one pack.
func NewServerPushBuyPeriod(chargeID int64) string {
	return NewServerPushBuyPeriodPrefix + strconv.FormatInt(chargeID, 10)
}

// NewServerPushBuyReceipt is the claim receipt of one pack purchase.
func NewServerPushBuyReceipt(occurrenceID int64, playerID int64, chargeID, ordinal int64) string {
	return "event:" + strconv.FormatInt(occurrenceID, 10) + ":" + strconv.FormatInt(playerID, 10) +
		":pack:" + strconv.FormatInt(chargeID, 10) + ":" + strconv.FormatInt(ordinal, 10)
}

// NewServerPushBuyTimes renders details.buy_times in client row order. A pack
// with no purchase is 0, so the string always has one position per row.
func NewServerPushBuyTimes(counts map[int64]int64) string {
	values := make([]string, len(newServerPushPacks))
	for index, pack := range newServerPushPacks {
		values[index] = strconv.FormatInt(counts[pack.ChargeID], 10)
	}
	return strings.Join(values, NewServerPushBuyTimesSeparator)
}

// NewServerPushDetails is the stock MID 229/234 object
// (ActivityNewServerPushWindow.lua:119, MainSceneTopWindow.lua:3334).
func NewServerPushDetails(levTime int64, counts map[int64]int64) map[string]any {
	return map[string]any{"lev_time": levTime, "buy_times": NewServerPushBuyTimes(counts)}
}
