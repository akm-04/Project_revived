// Package wavee11b holds the pure rules of the Wave E11B gift activities:
// 1142 Valentine's gift (valentine_present_item) and 1153 New White Day gift
// (valentine2_present_item). It reads no clock, SQL, transaction or wire type.
package wavee11b

const (
	// Activity1142ID is event 1142 (xyd.Activities.Valentine,
	// Activity1142.lua).
	Activity1142ID int64 = 1142
	// Activity1153ID is event 1153 (xyd.Activities.Valentine2,
	// Activity1153.lua).
	Activity1153ID int64 = 1153

	// PolicyID is the in-force contract identity the receipts and credits record.
	PolicyID = "I11A_EVENTS_V1"

	// GivePeriod and ReceivePeriod are the shared claim-ledger periods. Every
	// gift writes one give row for the sender and one receive row for the
	// receiver; the rank counts those rows.
	GivePeriod    = "give"
	ReceivePeriod = "receive"

	// MaxMessageRunes is the stock EditBox limit
	// (ValentineGiveGiftAlertWindow.lua:193 setMaxLength(50)).
	MaxMessageRunes = 50
	// RankLimit bounds each of the two rank reads. The client renders a
	// scrolling list; the original board depth is UNKNOWN, so this is a
	// bounded page rather than an unbounded scan.
	RankLimit = 100
)

// Gift is one activity's givable table rows. ItemIDs is the client's
// valentine_present_item / valentine2_present_item list: gift_index is the
// 1-based position the client sends.
type Gift struct {
	ActivityID    int64
	ItemIDs       []int64
	ReceiverItems []int64
}

// Gifts is misc.lua valentine_present_item ("50001519,120001082|50001520,120001083")
// and valentine2_present_item ("50001560"). ReceiverItems documents the second
// column of the Valentine pairs; the 1153 receiver item is the same sticker
// pack because that row has no pair. The channel that delivers ReceiverItems
// is UNKNOWN (no client surface proves an immediate inventory grant), so the
// server records the receive credit and does not mint the item.
var Gifts = []Gift{
	{ActivityID: Activity1142ID, ItemIDs: []int64{50001519, 50001520}, ReceiverItems: []int64{120001082, 120001083}},
	{ActivityID: Activity1153ID, ItemIDs: []int64{50001560}, ReceiverItems: []int64{50001560}},
}

// GiftOf returns one activity's table row.
func GiftOf(activityID int64) (Gift, bool) {
	for _, gift := range Gifts {
		if gift.ActivityID == activityID {
			return gift, true
		}
	}
	return Gift{}, false
}

// GiftItem returns the sender item id of one 1-based gift_index.
func GiftItem(activityID, giftIndex int64) (int64, bool) {
	gift, found := GiftOf(activityID)
	if !found || giftIndex < 1 || giftIndex > int64(len(gift.ItemIDs)) {
		return 0, false
	}
	return gift.ItemIDs[giftIndex-1], true
}

// ReceiverItem returns the receiver mail attachment item id of one 1-based gift_index.
func ReceiverItem(activityID, giftIndex int64) (int64, bool) {
	gift, found := GiftOf(activityID)
	if !found || giftIndex < 1 || giftIndex > int64(len(gift.ReceiverItems)) {
		return 0, false
	}
	return gift.ReceiverItems[giftIndex-1], true
}

// GiftItemIDs lists every givable and receiver item, the rows the pinned
// catalogue check must resolve.
func GiftItemIDs(activityID int64) []int64 {
	gift, found := GiftOf(activityID)
	if !found {
		return nil
	}
	out := make([]int64, 0, len(gift.ItemIDs)+len(gift.ReceiverItems))
	out = append(out, gift.ItemIDs...)
	for _, rid := range gift.ReceiverItems {
		dup := false
		for _, existing := range out {
			if existing == rid {
				dup = true
				break
			}
		}
		if !dup {
			out = append(out, rid)
		}
	}
	return out
}

// Standing is one player's gift count on a board.
type Standing struct {
	PlayerID int64
	Count    int64
}
