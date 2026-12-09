// Package wavee12a holds the pure rules of Wave E12A activity 1117, the Two
// Years senior's gift (MID 2407 ANNI_GIVE_GIFTS). It reads no clock, SQL,
// transaction or wire type.
package wavee12a

const (
	// Activity1117ID is event 1117 (activity.lua row 1117, Activity1117.lua).
	Activity1117ID int64 = 1117

	// PolicyID is the in-force contract identity the receipts and mail record.
	PolicyID = "I11A_EVENTS_V1"

	// StatePeriod is the one mutable per-player give counter of the activity.
	StatePeriod = "state"
	// ReceivePeriod holds one claim row per received gift unit, so the sender's
	// per-recipient cap and MID 2408 read an exact count.
	ReceivePeriod = "receive"

	// GiveLimit is misc.lua anni2_present_limit_num ("5"), the per-sender total
	// and the per-recipient received cap the client enforces
	// (TwoYearsGiveAlertWindow.lua:10,104-116).
	GiveLimit int64 = 5

	// MaxMessageRunes is the stock EditBox limit
	// (TwoYearsGiveAlertWindow.lua:228 setMaxLength(50)).
	MaxMessageRunes = 50
)

// PresentItems is misc.lua anni2_present_item ("60001139|60001137|60001140"),
// the three items the gift window can send.
var PresentItems = []int64{60001139, 60001137, 60001140}

// PresentItem reports whether itemID is one of the giftable items.
func PresentItem(itemID int64) bool {
	for _, present := range PresentItems {
		if present == itemID {
			return true
		}
	}
	return false
}

// PresentItemIDs lists every giftable item, the rows the pinned catalogue check
// must resolve.
func PresentItemIDs() []int64 {
	return append([]int64(nil), PresentItems...)
}

// State is the mutable per-player gift counter stored in one claim row.
type State struct {
	GiveNum int64 `json:"give_num"`
}

// NewState is an untouched activity state.
func NewState() State {
	return State{}
}

// Normalize repairs an out-of-range stored counter.
func (s State) Normalize() State {
	if s.GiveNum < 0 {
		s.GiveNum = 0
	}
	if s.GiveNum > GiveLimit {
		s.GiveNum = GiveLimit
	}
	return s
}
