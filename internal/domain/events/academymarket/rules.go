// Package academymarket owns event 1185's pure Academy Supermarket rules: the
// 23 stock slots, personal and all-server caps, the shopping cart, the four
// basket discount tiers and the 100-crystal coupon. It reads no clock,
// transaction or content; the compiled event_wave_e5_catalog.json tables are
// copied in tables.go and the content test keeps them byte-identical.
package academymarket

import (
	"errors"
	"fmt"
	"sort"
	"strconv"

	"gxb.local/backend/v2/internal/foundation/eventwavee5"
)

const (
	// ActivityID is the client activity id (activity.lua row 1185).
	ActivityID int64 = 1185
	// PolicyID is the contract identity the claim receipt records.
	PolicyID = "EVENT_ACADEMYMARKET_I11A"
	// Slots is the number of activity_market_item slots.
	Slots = 23
	// CouponItemID is activity_market_item_id, the coupon 50001754.
	CouponItemID int64 = 50001754
	// CouponDiscount is activity_market_discount_num: 100 crystal per coupon.
	CouponDiscount int64 = 100
	// CouponRequirement is the gross basket a coupon may be used on
	// (activity_market_discount_requirement).
	CouponRequirement int64 = 5000
	// CouponMax is activity_market_item_num: the most coupons in one bill.
	CouponMax int64 = 5
	// HeroItemID is slot 2's hero 10001035 (Sonya); the bill grants the hero.
	HeroItemID int64 = 10001035
)

var (
	// ErrInvalid is a request the compiled tables cannot express.
	ErrInvalid = errors.New("academymarket: invalid request")
	// ErrRefused is a permanent rule refusal (limit, empty cart).
	ErrRefused = errors.New("academymarket: refused")
	// ErrUnavailable is missing or malformed content.
	ErrUnavailable = errors.New("academymarket: unavailable")
)

// Cart is one player's slot quantities in one occurrence.
type Cart map[int64]int64

// Line is one granted cart line.
type Line struct {
	ItemID int64
	Num    int64
	Hero   bool
}

// Quote is one bill's arithmetic.
type Quote struct {
	Gross           int64
	TierDiscount    int64
	CouponReduction int64
	Net             int64
	Lines           []Line
}

// Items returns the 23 slots in table order.
func Items() []eventwavee5.MarketItem {
	return append([]eventwavee5.MarketItem(nil), itemRows...)
}

// Item returns one slot row.
func Item(slotID int64) (eventwavee5.MarketItem, bool) {
	for _, item := range itemRows {
		if item.ID == slotID {
			return item, true
		}
	}
	return eventwavee5.MarketItem{}, false
}

// AddToCart applies one MID 2763 increment and enforces both caps. selfBuy and
// allBuy are the slot's counters before this cart line.
func AddToCart(cart Cart, slotID, num, selfBuy, allBuy int64) (Cart, error) {
	item, found := Item(slotID)
	if !found || num <= 0 {
		return nil, fmt.Errorf("%w: slot %d", ErrInvalid, slotID)
	}
	next := copyCart(cart)
	present := next[slotID]
	if present < 0 {
		present = 0
	}
	if err := checkLimit(item.PersonalLimit, selfBuy, present+num); err != nil {
		return nil, err
	}
	if err := checkLimit(item.AllserverLimit, allBuy, present+num); err != nil {
		return nil, err
	}
	next[slotID] = present + num
	return next, nil
}

// RemoveFromCart applies one MID 2766 decrement.
func RemoveFromCart(cart Cart, slotID, num int64) (Cart, error) {
	if slotID <= 0 || num <= 0 {
		return nil, fmt.Errorf("%w: slot %d", ErrInvalid, slotID)
	}
	present, found := cart[slotID]
	if !found || present <= 0 {
		return nil, fmt.Errorf("%w: slot %d is not in the cart", ErrRefused, slotID)
	}
	if num > present {
		num = present
	}
	next := copyCart(cart)
	if present == num {
		delete(next, slotID)
	} else {
		next[slotID] = present - num
	}
	return next, nil
}

// ClearCart empties the cart (MID 2764).
func ClearCart() Cart { return Cart{} }

// QuoteBill validates every cap and coupon rule and returns the net crystal
// cost and the lines to grant. couponNum zero is a bill without a coupon.
func QuoteBill(cart Cart, selfBuys, allBuys map[int64]int64, couponNum int64) (Quote, error) {
	if len(cart) == 0 {
		return Quote{}, fmt.Errorf("%w: the cart is empty", ErrRefused)
	}
	if couponNum < 0 || couponNum > CouponMax {
		return Quote{}, fmt.Errorf("%w: coupon num %d", ErrInvalid, couponNum)
	}
	slots := make([]int64, 0, len(cart))
	for slotID, quantity := range cart {
		if quantity <= 0 {
			return Quote{}, fmt.Errorf("%w: slot %d quantity", ErrInvalid, slotID)
		}
		if _, found := Item(slotID); !found {
			return Quote{}, fmt.Errorf("%w: slot %d", ErrInvalid, slotID)
		}
		slots = append(slots, slotID)
	}
	sort.Slice(slots, func(left, right int) bool { return slots[left] < slots[right] })
	quote := Quote{Lines: make([]Line, 0, len(slots))}
	for _, slotID := range slots {
		item, _ := Item(slotID)
		quantity := cart[slotID]
		if err := checkLimit(item.PersonalLimit, selfBuys[slotID], quantity); err != nil {
			return Quote{}, err
		}
		if err := checkLimit(item.AllserverLimit, allBuys[slotID], quantity); err != nil {
			return Quote{}, err
		}
		quote.Gross += item.Price * quantity
		quote.Lines = append(quote.Lines, Line{ItemID: item.ItemID, Num: item.Num * quantity, Hero: item.ItemID == HeroItemID})
	}
	quote.TierDiscount = TierDiscount(quote.Gross)
	if couponNum > 0 {
		if quote.Gross < CouponRequirement {
			return Quote{}, fmt.Errorf("%w: coupons need a %d basket", ErrRefused, CouponRequirement)
		}
		quote.CouponReduction = couponNum * CouponDiscount
	}
	quote.Net = quote.Gross - quote.TierDiscount - quote.CouponReduction
	if quote.Net < 0 {
		return Quote{}, fmt.Errorf("%w: the bill is below zero", ErrInvalid)
	}
	return quote, nil
}

// TierDiscount is the highest basket tier the gross reaches, matching the
// client's last-match loop (MarketPayBillWindow.lua:327-331).
func TierDiscount(gross int64) int64 {
	discount := int64(0)
	for _, tier := range discountRows {
		if gross >= tier.Limit {
			discount = tier.Num
		}
	}
	return discount
}

// ItemStates is the MID 229/2762 item_states object, indexed by slot id. The
// client reads both arrays with the 1-based slot id (Activity1185.lua:27-28,
// MarketShoppingCartWindow.lua:264-265).
func ItemStates(selfBuys, allBuys map[int64]int64) map[string]any {
	return map[string]any{
		"all_buy_times":  slotVector(allBuys),
		"self_buy_times": slotVector(selfBuys),
	}
}

// CartInfo is the cart_info object: string slot ids to quantities.
func CartInfo(cart Cart) map[string]int64 {
	out := make(map[string]int64, len(cart))
	for slotID, quantity := range cart {
		out[strconv.FormatInt(slotID, 10)] = quantity
	}
	return out
}

// Reply is the shared cart reply: cart_info plus item_states, which the cart
// and bill windows both index after every cart MID.
func Reply(cart Cart, selfBuys, allBuys map[int64]int64) map[string]any {
	return map[string]any{"cart_info": CartInfo(cart), "item_states": ItemStates(selfBuys, allBuys)}
}

// Copy returns a defensive copy of a cart.
func Copy(cart Cart) Cart { return copyCart(cart) }

func copyCart(cart Cart) Cart {
	out := make(Cart, len(cart)+1)
	for slotID, quantity := range cart {
		out[slotID] = quantity
	}
	return out
}

func checkLimit(limit, current, added int64) error {
	if limit < 0 {
		return nil
	}
	if current < 0 {
		current = 0
	}
	if current+added > limit {
		return fmt.Errorf("%w: limit %d", ErrRefused, limit)
	}
	return nil
}

func slotVector(values map[int64]int64) []int64 {
	out := make([]int64, Slots)
	for slotID, value := range values {
		if slotID >= 1 && slotID <= Slots {
			out[slotID-1] = value
		}
	}
	return out
}
