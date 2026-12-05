// Package flipgift owns events 1121 Consume Gift and 1122 Charge Gift: the two
// 30-flip cat ladders, the four consume-gift summon modes, the two charge-gift
// modes and the pinned dropbox rows copied from the stock client tables. It
// reads no clock, transaction or wire type.
package flipgift

const (
	// ConsumeGiftActivityID is event 1121 (activity.lua).
	ConsumeGiftActivityID int64 = 1121
	// ConsumeSummonType is summon.lua row 29.
	ConsumeSummonType int64 = 29
	// ConsumeOnceCost is misc.activity_consume_gift_once (200 crystal).
	ConsumeOnceCost int64 = 200
	// ConsumeFiveCost is misc.activity_consume_gift_five (950 crystal).
	ConsumeFiveCost int64 = 950
	// ConsumeTicketItemID is misc.activity_consume_gift_ticket (50005077).
	ConsumeTicketItemID int64 = 50005077

	// ChargeGiftActivityID is event 1122 (activity.lua).
	ChargeGiftActivityID int64 = 1122
	// ChargeSummonType is summon.lua row 30.
	ChargeSummonType int64 = 30
	// ChargeDiamondPerFlip is misc.activity_charge_gift_once: 100 charged
	// diamonds buy one flip.
	ChargeDiamondPerFlip int64 = 100

	// PityThreshold is misc.activity_charge_gift_times: one cat reward per 30
	// flips.
	PityThreshold int64 = 30

	// PolicyID is the contract identity both summon receipts record.
	PolicyID = "EVENT_FLIPGIFT_I11A"
)

// Drop is one row of a stock dropbox table (dropbox.lua): the granted item, its
// amount and its weight in ten-thousandths.
type Drop struct {
	ItemID int64
	Amount int64
	Rate   int64
	Hero   bool
}

// normalDropboxes are summon rows 29 (610002) and 30 (620002).
var normalDropboxes = map[int64][]Drop{
	ConsumeGiftActivityID: {
		{ItemID: 60001286, Amount: 10, Rate: 300},
		{ItemID: 40001155, Amount: 10, Rate: 700},
		{ItemID: 40001155, Amount: 5, Rate: 1000},
		{ItemID: 50001005, Amount: 2, Rate: 4000},
		{ItemID: 50001375, Amount: 1, Rate: 4000},
	},
	ChargeGiftActivityID: {
		{ItemID: 40001210, Amount: 10, Rate: 663},
		{ItemID: 40001210, Amount: 5, Rate: 4063},
		{ItemID: 50001418, Amount: 1, Rate: 962},
		{ItemID: 50001173, Amount: 1, Rate: 250},
		{ItemID: 50001181, Amount: 1, Rate: 4062},
	},
}

// rareDropboxes are the 30-flip cat rewards: 610001 and 620001. The charge
// gift's rare row is the hero acquisition item 10001210, so it grants the hero
// entity, never the scroll.
var rareDropboxes = map[int64]Drop{
	ConsumeGiftActivityID: {ItemID: 60001286, Amount: 50, Rate: 10000},
	ChargeGiftActivityID:  {ItemID: 10001210, Amount: 1, Rate: 10000, Hero: true},
}
