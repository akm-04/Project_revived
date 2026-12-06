package wavee11b

import (
	"errors"
	"fmt"
	"unicode/utf8"
)

var (
	// ErrInvalid is a request or table the rules cannot express.
	ErrInvalid = errors.New("wave e11b: invalid request")
	// ErrRefused is one permanent rule refusal.
	ErrRefused = errors.New("wave e11b: refused")
)

// ValidateGiftRequest checks the client fields both gift windows send
// (ValentineGiveGiftAlertWindow.lua:79-85): gift_index must name a table row
// and msg must fit the 50-character EditBox.
func ValidateGiftRequest(activityID, giftIndex int64, message string) error {
	if _, found := GiftItem(activityID, giftIndex); !found {
		return fmt.Errorf("%w: gift index %d", ErrInvalid, giftIndex)
	}
	if !utf8.ValidString(message) || utf8.RuneCountInString(message) > MaxMessageRunes {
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
