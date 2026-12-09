package wavee11g

import (
	"errors"
	"fmt"
	"time"
	"unicode"
	"unicode/utf8"
)

var (
	// ErrInvalid is a request or table the rules cannot express.
	ErrInvalid = errors.New("wave e11g: invalid request")
	// ErrRefused is one permanent rule refusal.
	ErrRefused = errors.New("wave e11g: refused")
)

// PacketID names one sent packet occurrence-wide: the sender's player id in
// the high bits and the sender's send ordinal in the low PacketIDShift bits.
// The client treats the id as opaque and echoes it to the grab request.
func PacketID(playerID, ordinal int64) int64 {
	if playerID <= 0 || ordinal < 1 || ordinal > MaxPacketOrdinal {
		return 0
	}
	id := playerID<<PacketIDShift | ordinal
	if id <= 0 {
		return 0
	}
	return id
}

// SplitPacketID reads the sender and ordinal back out of a packet id.
func SplitPacketID(packetID int64) (playerID, ordinal int64, ok bool) {
	if packetID <= 0 {
		return 0, 0, false
	}
	playerID = packetID >> PacketIDShift
	ordinal = packetID & MaxPacketOrdinal
	if playerID <= 0 || ordinal < 1 {
		return 0, 0, false
	}
	return playerID, ordinal, true
}

// ValidateSend checks one send request against the table and the send cap.
// Stock is checked by the caller because it lives in the ledger.
func ValidateSend(activityID, tierID, number int64) (Tier, error) {
	if activityID != ActivityRedEnvelopeID && activityID != ActivitySakuraPacketID {
		return Tier{}, fmt.Errorf("%w: activity %d", ErrInvalid, activityID)
	}
	tier, known := TierOf(tierID)
	if !known {
		return Tier{}, fmt.Errorf("%w: tier %d", ErrInvalid, tierID)
	}
	if number < 1 || number > MaxSend {
		return Tier{}, fmt.Errorf("%w: send number %d", ErrInvalid, number)
	}
	if activityID == ActivitySakuraPacketID && number != 1 {
		return Tier{}, fmt.Errorf("%w: a sakura packet sends one envelope", ErrInvalid)
	}
	return tier, nil
}

// ValidateContent checks one packet message.
func ValidateContent(content string) error {
	if !utf8.ValidString(content) {
		return fmt.Errorf("%w: packet content is not UTF-8", ErrInvalid)
	}
	count := utf8.RuneCountInString(content)
	if count < 1 || count > ContentRunes {
		return fmt.Errorf("%w: packet content length %d", ErrInvalid, count)
	}
	for _, character := range content {
		if unicode.IsControl(character) {
			return fmt.Errorf("%w: packet content has a control character", ErrInvalid)
		}
	}
	return nil
}

// PacketSlots is pac_amount times the number of envelopes one send carries.
func PacketSlots(tier Tier, number int64) int64 {
	return tier.SlotsPerPacket * number
}

// PacketMoney is pac_money times the number of envelopes one send carries.
func PacketMoney(tier Tier, number int64) int64 {
	return tier.MoneyPerPacket * number
}

// GrabShare is the deterministic crystal one grab ordinal pays from the pool.
// The base share is pool divided by the slot count; the first remainder
// ordinals take one extra crystal each, so the packet always pays exactly its
// pool and every share stays at or above pac_min.
func GrabShare(pool, slots, ordinal int64) (int64, bool) {
	if slots <= 0 || pool < slots || ordinal < 1 || ordinal > slots {
		return 0, false
	}
	share := pool / slots
	if ordinal <= pool%slots {
		share++
	}
	return share, true
}

// PacketFinished reports whether the packet has used every slot or outlived
// its two-hour grab window. The window is open through the exact boundary, as
// the client checks age > 7200 (RedEnvelopeWindow.lua:141, LuckyPacketWindow.lua:129).
func PacketFinished(sentAt, now time.Time, grabbed int64, slots int64) bool {
	if slots <= 0 || grabbed >= slots {
		return true
	}
	return now.Sub(sentAt) > time.Duration(ExpireSeconds)*time.Second
}

// PacketExpired reports whether the grab window has closed.
func PacketExpired(sentAt, now time.Time) bool {
	return now.Sub(sentAt) > time.Duration(ExpireSeconds)*time.Second
}

// StickerRoll reports whether one grab's entropy draws the configured sticker
// reward (misc.lua activity_redpacket_sticker_rate / StickerRateScale).
func StickerRoll(value uint64) bool {
	return int64(value%uint64(StickerRateScale)) < StickerGrabRate
}

// RedPacketSelfState is the 1036 self_info entry: the packets left to send.
func RedPacketSelfState(stock int64) int64 {
	if stock < 0 {
		return 0
	}
	return stock
}

// SakuraSelfState is the 1051 self_info entry: NO_SEND 0, CAN_SEND 1,
// HAVE_SEND 2 (LuckyPacketWindow.lua:221-238).
func SakuraSelfState(stock int64, sent bool) int64 {
	if sent {
		return 2
	}
	if stock > 0 {
		return 1
	}
	return 0
}

// RemainingGrabs is the 1036 grab_times field: the daily grabs still allowed.
// The window never reads it; misc.lua redpackets_get_limit is the only source
// that names the daily cap, so the meaning is otherwise UNKNOWN.
func RemainingGrabs(grabbedToday int64) int64 {
	remaining := DailyGrabLimit - grabbedToday
	if remaining < 0 {
		return 0
	}
	return remaining
}
