package wavee12a

import (
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"
)

var (
	// ErrInvalid is a request or table the rules cannot express.
	ErrInvalid = errors.New("wave e12a: invalid request")
	// ErrRefused is one permanent rule refusal.
	ErrRefused = errors.New("wave e12a: refused")
)

// Details is the MID 229/234 object TwoYearsGiveAlertWindow.lua:47 reads:
// details.base_info.give_num is "you have gifted X of 5".
func Details(state State) map[string]any {
	return map[string]any{
		"base_info": map[string]any{"give_num": state.Normalize().GiveNum},
	}
}

// ValidateRequest checks the MID 2407 body
// (TwoYearsGiveAlertWindow.lua:134-141): the item is one of the three table
// rows, the count is positive, and the note fits the 50-rune EditBox.
func ValidateRequest(itemID, itemNum int64, message string) error {
	if !PresentItem(itemID) {
		return fmt.Errorf("%w: item %d", ErrInvalid, itemID)
	}
	if itemNum < 1 || itemNum > GiveLimit {
		return fmt.Errorf("%w: item count %d", ErrInvalid, itemNum)
	}
	if !utf8.ValidString(message) || strings.ContainsRune(message, 0) ||
		utf8.RuneCountInString(message) > MaxMessageRunes {
		return fmt.Errorf("%w: gift message is not %d valid UTF-8 runes", ErrInvalid, MaxMessageRunes)
	}
	return nil
}

// ValidateTarget refuses a self gift. Existence and the same-logical-server
// rule are DB reads the caller performs inside its transaction.
func ValidateTarget(sender, target int64) error {
	if target <= 0 {
		return fmt.Errorf("%w: gift target", ErrInvalid)
	}
	if target == sender {
		return fmt.Errorf("%w: a player cannot gift themselves", ErrRefused)
	}
	return nil
}

// CheckGiveLimit enforces the sender's occurrence total, the value the window
// shows as "您已贈送:X/5" and refuses before sending (TXT15, TXT16).
func CheckGiveLimit(given, itemNum int64) error {
	if given < 0 {
		given = 0
	}
	if given+itemNum > GiveLimit {
		return fmt.Errorf("%w: %d of %d gifts already sent", ErrRefused, given, GiveLimit)
	}
	return nil
}

// CheckReceiveLimit enforces the recipient's occurrence total, the value MID
// 2408 returns and the window shows as "對方已接收:X/5" (TXT34, TXT35).
func CheckReceiveLimit(received, itemNum int64) error {
	if received < 0 {
		received = 0
	}
	if received+itemNum > GiveLimit {
		return fmt.Errorf("%w: the recipient already received %d of %d", ErrRefused, received, GiveLimit)
	}
	return nil
}
