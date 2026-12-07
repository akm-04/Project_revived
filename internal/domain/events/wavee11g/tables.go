// Package wavee11g holds the pure rules of the Wave E11G packet activities:
// 1036 New Year Red Envelope (activity_redpackets.lua) and 1051 Sakura Lucky
// Packet (activity_luckypacket.lua). It reads no clock, SQL, transaction or
// wire type.
package wavee11g

import "strconv"

const (
	// ActivityRedEnvelopeID is event 1036 (enums.lua
	// xyd.RedEnvelope.ENVELOPE_ID).
	ActivityRedEnvelopeID int64 = 1036
	// ActivitySakuraPacketID is event 1051 (the lucky_packet window family).
	ActivitySakuraPacketID int64 = 1051

	// PolicyID is the contract identity the receipts and grants record.
	PolicyID = "I11A_EVENTS_V1"

	// RewardResourceCrystal is the client "crystal" scalar the grab pays.
	// TOPUP_TOKEN_CURRENCY_V1 reserves asset -8 (spirit stone) for top-up
	// tokens, so gameplay never grants it.
	RewardResourceCrystal = "crystal"

	// TierCount is the number of activity_redpackets.lua rows and therefore
	// the length of the self_info and last_packets arrays the windows index.
	TierCount = 5
	// MaxSend is misc.lua activity_redpacket_max_num: one send carries at most
	// ten envelopes.
	MaxSend int64 = 10
	// ExpireSeconds is misc.lua redpackets_get_time/luckypackets_get_time:
	// a packet can be grabbed for two hours.
	ExpireSeconds int64 = 7200
	// ListLimit is misc.lua redpackets_dis_message/luckypackets_dis_message:
	// the list shows fifty messages.
	ListLimit = 50
	// RankLimit bounds the 1795 board one query returns.
	RankLimit = 50
	// MaxGrabsPerPacket bounds the grabs one packet can hold (the widest row
	// is fifteen slots per envelope times ten envelopes).
	MaxGrabsPerPacket = 200
	// DailyGrabLimit is misc.lua redpackets_get_limit for event 1036 only.
	DailyGrabLimit int64 = 20
	// StickerItemID is misc.lua activity_sticker_item: the sticker item the
	// 1036 send and grab rewards grant.
	StickerItemID int64 = 50001678
	// StickerGrabRate is misc.lua activity_redpacket_sticker_rate out of
	// StickerRateScale: one grab rolls one sticker drop.
	StickerGrabRate int64 = 2000
	// StickerRateScale is the client table rate base.
	StickerRateScale int64 = 10000
	// StickerGrabDailyLimit is misc.lua activity_redpacket_sticker_limit: the
	// separate daily cap on stickers a grab may grant.
	StickerGrabDailyLimit int64 = 5
	// StickerPeriod records one grab-granted sticker row (tier is that day's
	// grant ordinal) so the separate daily cap is one bounded count.
	StickerPeriod = "sticker"
	// ContentRunes bounds one packet message. The windows cut at 23/20 runes;
	// the server accepts a little more so a client quirk never loses a send.
	ContentRunes = 64

	// PacketIDShift packs a send ordinal under its sender id in the
	// occurrence-wide packet id the client echoes back to the grab request.
	// shortcut: the ordinal sits in the low 20 bits; one sender with more than
	// 1048575 sends in one occurrence would need a stored global id.
	PacketIDShift = 20
	// MaxPacketOrdinal is the largest ordinal the shift can carry.
	MaxPacketOrdinal int64 = 1<<PacketIDShift - 1

	// PacketPeriod stores one claim row per sent packet: tier is the sender's
	// occurrence-wide send ordinal and choice is the table tier.
	PacketPeriod = "packet"
	// GrabPeriod stores one claim row per grab: tier is the packet id and
	// choice is the table tier.
	GrabPeriod = "grab"
)

// Tier is one activity_redpackets.lua / activity_luckypacket.lua row.
type Tier struct {
	ID int64
	// Amount is the diamond recharge the window shows for the tier.
	Amount int64
	// SlotsPerPacket is pac_amount: the number of grabs one envelope allows.
	SlotsPerPacket int64
	// MoneyPerPacket is pac_money: the crystal pool one envelope pays out.
	MoneyPerPacket int64
	// MinPerGrab is pac_min: the smallest share one grab may pay.
	MinPerGrab int64
	// RewardSticker is reward_sticker: the sticker item count one sent
	// envelope of this tier grants.
	RewardSticker int64
}

// Tiers is both stock tables in row order; the two files carry the same
// five rows.
var Tiers = []Tier{
	{ID: 1, Amount: 300, SlotsPerPacket: 5, MoneyPerPacket: 60, MinPerGrab: 5, RewardSticker: 3},
	{ID: 2, Amount: 600, SlotsPerPacket: 10, MoneyPerPacket: 200, MinPerGrab: 5, RewardSticker: 6},
	{ID: 3, Amount: 1200, SlotsPerPacket: 10, MoneyPerPacket: 500, MinPerGrab: 5, RewardSticker: 12},
	{ID: 4, Amount: 3000, SlotsPerPacket: 15, MoneyPerPacket: 800, MinPerGrab: 10, RewardSticker: 30},
	{ID: 5, Amount: 6000, SlotsPerPacket: 10, MoneyPerPacket: 1500, MinPerGrab: 10, RewardSticker: 60},
}

// TierOf returns one table row by its one-based client id.
func TierOf(id int64) (Tier, bool) {
	for _, tier := range Tiers {
		if tier.ID == id {
			return tier, true
		}
	}
	return Tier{}, false
}

// Standing is one row of the 1795 board: a player's total giveaway crystal
// and its one-based place.
type Standing struct {
	PlayerID int64
	Score    int64
	Rank     int64
}

// StockKind is the event fact kind holding one player's sendable packets of
// one tier. The recharge-to-packet grant rule is not exposed by the client;
// the source that appends the positive facts is UNKNOWN, so tests seed them.
func StockKind(activityID, tier int64) string {
	if activityID == ActivityRedEnvelopeID {
		return "events.wavee11g.red_packet_stock." + strconv.FormatInt(tier, 10)
	}
	return "events.wavee11g.sakura_packet_stock." + strconv.FormatInt(tier, 10)
}
