package wavee10h

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
)

var (
	// ErrInvalid is a request or table the rules cannot express.
	ErrInvalid = errors.New("wave e10h: invalid request")
	// ErrRefused is one permanent rule refusal.
	ErrRefused = errors.New("wave e10h: refused")
)

// FireworkFever is the heat added by the units sent per firework type.
func FireworkFever(unitsByType map[int64]int64) int64 {
	total := int64(0)
	for _, firework := range FireworkTypes {
		total += unitsByType[firework.ID] * firework.Fever
	}
	return total
}

// FireworkLevel is the highest activity_firework_fever.lua row whose
// total_req the heat reaches; row 1 is the floor.
func FireworkLevel(fever int64) int64 {
	level := int64(1)
	for _, row := range FireworkFeverLevels {
		if fever >= row.TotalRequirement {
			level = row.ID
		}
	}
	return level
}

// FireworkSharedFireID names one launch occurrence-wide: the player that sent
// the unit and the tier of its send claim row. The client treats the id as
// opaque and echoes it to the photo request.
// shortcut: the send ordinal sits in the low 20 bits; an occurrence with more
// than 1048575 sends by one player would need a stored global id.
func FireworkSharedFireID(playerID, tier int64) int64 {
	return playerID<<FireworkFireIDShift | tier
}

// FireworkRemainingPhotos applies FIREWORK_RULE_TEXT rule 2: five free photos
// a day plus one for every firework sent today, never above the client's ten.
func FireworkRemainingPhotos(sentToday, attemptsToday int64) int64 {
	remaining := FireworkFreePhotos + sentToday - attemptsToday
	if remaining < 0 {
		return 0
	}
	if remaining > FireworkPhotoTotal {
		return FireworkPhotoTotal
	}
	return remaining
}

// FireworkPhotoTimes is the details.photo_times the window subtracts from its
// totalShot: ten minus the chances left.
func FireworkPhotoTimes(sentToday, attemptsToday int64) int64 {
	return FireworkPhotoTotal - FireworkRemainingPhotos(sentToday, attemptsToday)
}

// FireworkSendTickets is the Firework Ticket earned by sending the units.
func FireworkSendTickets(unitsByType map[int64]int64) int64 {
	total := int64(0)
	for _, firework := range FireworkTypes {
		total += unitsByType[firework.ID] * firework.SendTickets
	}
	return total
}

// FireworkPhotoTickets is the Firework Ticket earned by successful photos.
func FireworkPhotoTickets(successByType map[int64]int64) int64 {
	total := int64(0)
	for _, firework := range FireworkTypes {
		total += successByType[firework.ID] * firework.ShotTickets
	}
	return total
}

// FireworkTicketSpent is the Firework Ticket spent on shop rows.
func FireworkTicketSpent(purchasesByRow map[int64]int64) int64 {
	total := int64(0)
	for _, row := range FireworkShopRows {
		total += purchasesByRow[row.ID] * row.Tickets
	}
	return total
}

// FireworkTicketBalance is the details.exchange_ticket the shop window spends.
func FireworkTicketBalance(unitsByType, successByType, purchasesByRow map[int64]int64) int64 {
	balance := FireworkSendTickets(unitsByType) + FireworkPhotoTickets(successByType) - FireworkTicketSpent(purchasesByRow)
	if balance < 0 {
		return 0
	}
	return balance
}

// FireworkExchangeTimes builds the pipe string the shop window splits and
// indexes by shop row id (FireworkShopWindow.lua:33,60-66).
func FireworkExchangeTimes(purchasesByRow map[int64]int64) string {
	values := make([]string, len(FireworkShopRows))
	for index, row := range FireworkShopRows {
		values[index] = strconv.FormatInt(purchasesByRow[row.ID], 10)
	}
	return strings.Join(values, "|")
}

// PhotoSucceeded reports whether any recorded effect time falls in the type's
// bloom window [middle_stage, end_stage). The client records tenths of a second
// since the effect started (FireworkMainWindow.lua:652-699, 719). The original
// server's exact tolerance is UNKNOWN; this uses the shipped stage columns.
func PhotoSucceeded(firework FireworkType, times []float64) bool {
	for _, recorded := range times {
		if math.IsNaN(recorded) || math.IsInf(recorded, 0) {
			continue
		}
		if recorded >= firework.MiddleStage && recorded < firework.EndStage {
			return true
		}
	}
	return false
}

// YuanxiaoTimes is the raw yuanxiao still available today.
func YuanxiaoTimes(startedToday int64) int64 {
	remaining := YuanxiaoDailyTimes - startedToday
	if remaining < 0 {
		return 0
	}
	return remaining
}

// YuanxiaoPots builds the six-value pipe string Activity1089.lua splits: zero
// is an empty pot, any other value is the cook start in Unix seconds.
func YuanxiaoPots(starts [YuanxiaoPotCount]int64) string {
	values := make([]string, len(starts))
	for index, start := range starts {
		values[index] = strconv.FormatInt(start, 10)
	}
	return strings.Join(values, "|")
}

// YuanxiaoCookReady reports whether a pot's ten minutes have elapsed.
func YuanxiaoCookReady(start, now int64) bool {
	if start <= 0 {
		return false
	}
	return now >= start+YuanxiaoCookSeconds
}

// FireworkShopPurchaseAllowed gates one redemption on its limit and the
// remaining ticket balance.
func FireworkShopPurchaseAllowed(row FireworkShopRow, purchased, tickets int64) error {
	if row.BuyLimit >= 0 && purchased >= row.BuyLimit {
		return fmt.Errorf("%w: shop row %d reached its limit", ErrRefused, row.ID)
	}
	if tickets < row.Tickets {
		return fmt.Errorf("%w: shop row %d needs %d tickets, has %d", ErrRefused, row.ID, row.Tickets, tickets)
	}
	return nil
}

// YuanxiaoPotIndex validates the client's one-based pot index.
func YuanxiaoPotIndex(index int64) error {
	if index < 1 || index > YuanxiaoPotCount {
		return fmt.Errorf("%w: pot index %d", ErrInvalid, index)
	}
	return nil
}

// FireworkSendAllowed validates one send request against the stock stack cap.
func FireworkSendAllowed(fireworkID, amount int64) (FireworkType, error) {
	firework, known := FireworkTypeOf(fireworkID)
	if !known {
		return FireworkType{}, fmt.Errorf("%w: firework type %d", ErrInvalid, fireworkID)
	}
	if amount < 1 || amount > FireworkMaxSend {
		return FireworkType{}, fmt.Errorf("%w: firework amount %d", ErrInvalid, amount)
	}
	return firework, nil
}
