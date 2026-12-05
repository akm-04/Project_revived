// Package monthcard holds event 1173's pure monthly-card gift rules
// (I11A_EVENTS_WAVE_E4_V1 section 1.1): the three-day GMT+8 gift window, its
// created_time and the MID 229 details object. It reads no clock, transaction
// or wire type.
package monthcard

import (
	"errors"
	"strconv"
	"time"

	"gxb.local/backend/v2/internal/domain/modes"
)

// ErrInvalid is a state or argument the rules cannot express.
var ErrInvalid = errors.New("month card invalid")

// ActivityID is the client activity id (activity.lua:3616).
const ActivityID int64 = 1173

// PolicyID is the contract identity the claim receipt records.
const PolicyID = "EVENT_MONTHCARD_I11A"

// GiftID is misc.lua activity_monthcard_gift_id (90002000).
const GiftID int64 = 90002000

// WindowDays is the 259200-second gift window Activity1173.lua adds to
// created_time (Activity1173.lua:57).
const WindowDays int64 = 3

// WindowIndex numbers the three-game-day gift window containing at.
func WindowIndex(at time.Time) int64 {
	day := modes.Day(at)
	index := day / WindowDays
	if day%WindowDays < 0 {
		index--
	}
	return index
}

// WindowPeriod is the claim-ledger period of the window containing at.
func WindowPeriod(at time.Time) string {
	return "win:" + strconv.FormatInt(WindowIndex(at), 10)
}

// WindowStart is the instant the window containing at began.
func WindowStart(at time.Time) time.Time {
	return modes.DayBegins(WindowIndex(at) * WindowDays)
}

// Details is the object Activity1173.lua indexes: the window start the client
// counts 259200 seconds from, and whether this window's gift was claimed.
func Details(at time.Time, awarded bool) map[string]any {
	flag := int64(0)
	if awarded {
		flag = 1
	}
	return map[string]any{"created_time": WindowStart(at).Unix(), "is_awarded": flag}
}
