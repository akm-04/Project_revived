// Package wavee9b holds the pure rules of Wave E9B's five commerce and
// shop activities: 1135 Find Gambler Doll, 1139 Multi-Skin Discount, 1212
// Mystery Gift, 1230 Charge Skin Rerun and 1087 EN SX Hero Exchange. Every
// table below is transcribed from the stock client's own data files; no rule
// here reads a clock, transaction or wire type.
package wavee9b

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

const (
	// ZhangheDollActivityID is event 1135 (activity.lua:856).
	ZhangheDollActivityID int64 = 1135
	// MultiskinActivityID is event 1139 (activity.lua:937).
	MultiskinActivityID int64 = 1139
	// MysteryGiftActivityID is event 1212 (activity.lua:4430).
	MysteryGiftActivityID int64 = 1212
	// ChargeSkinActivityID is event 1230 (activity.lua:4729).
	ChargeSkinActivityID int64 = 1230
	// HeroExchangeActivityID is event 1087 (activity.lua:355).
	HeroExchangeActivityID int64 = 1087
)

const (
	// PolicyID is the contract identity of the wave.
	PolicyID = "I11A_EVENTS_WAVE_E9B_V1"

	// DollItemID is the doll token the 1135 exchange spends
	// (ZhangheDollExchangeWindow.lua:10, ZhangheDollDetailWindow.lua:7).
	DollItemID int64 = 50001482
	// MaxPurchase bounds one 1135 purchase at the doll token's own stack cap
	// (item.lua 50001482 stack 999).
	MaxPurchase int64 = 999

	// NormalDiscountItemID is the 7% skin coupon (activity_multiskin_discount.lua
	// row 50001500, discount 7).
	NormalDiscountItemID int64 = 50001500
	// SuperDiscountItemID is the 5% skin coupon (row 50001501, discount 5).
	SuperDiscountItemID int64 = 50001501

	// MysteryGiftID is the stock gift the 1212 mystery chest grants
	// (gift.lua 91207025 "神秘寶箱").
	MysteryGiftID int64 = 91207025
	// MysteryCountdown is misc.lua tomorrow_countdown (86400); the client reads
	// details.create_time + this value before enabling the claim
	// (Activity1212.lua:61,103).
	MysteryCountdown int64 = 86400

	// ChargeSkinGiftID is activity_skin_charge2.lua row 1's gift
	// (activity.lua:4729 gift 99091005).
	ChargeSkinGiftID int64 = 99091005
	// ChargeSkinThreshold is activity_skin_charge2.lua:price(1) = 11888.
	ChargeSkinThreshold int64 = 11888

	// ExchangeRate is misc.lua activity_en_hero_exchange_rate (2): two source
	// contract stones buy one target contract stone
	// (ActivityExchangeHeroWindow.lua:270-272).
	ExchangeRate int64 = 2
)

var (
	// ErrInvalid is a request, state or table the rules cannot express.
	ErrInvalid = errors.New("wave e9b invalid")
	// ErrRefused is one permanent rule refusal.
	ErrRefused = errors.New("wave e9b refused")
)

// Record is the claim-ledger view one stored row contributes.
type Record struct {
	Tier   int64
	Period string
	Choice int
}

func flag(value bool) int64 {
	if value {
		return 1
	}
	return 0
}

// --- 1135 Find Gambler Doll ------------------------------------------------

// ShopRowCount is the number of activity_zhanghe_doll_shop.lua rows.
const ShopRowCount = 22

// PeriodPrefix marks one 1135 purchase row.
const PeriodPrefix = "buy:"

// ShopRow is one activity_zhanghe_doll_shop.lua row.
type ShopRow struct {
	ID       int64
	ItemID   int64
	ItemNum  int64
	BuyLimit int64 // negative is unlimited
	DollCost int64
	// Hero marks an item.type == -1 row the grant must resolve as a hero
	// entity, not a stack item (ActivityZhangheDollShopTable.lua /
	// ZhangheDollDetailWindow.lua:71-75).
	Hero bool
}

var shopRows = []ShopRow{
	{ID: 1, ItemID: 10001271, ItemNum: 1, BuyLimit: 1, DollCost: 350, Hero: true},
	{ID: 2, ItemID: 10001244, ItemNum: 1, BuyLimit: 1, DollCost: 340, Hero: true},
	{ID: 3, ItemID: 50002154, ItemNum: 1, BuyLimit: 1, DollCost: 380},
	{ID: 4, ItemID: 10001062, ItemNum: 1, BuyLimit: 1, DollCost: 290, Hero: true},
	{ID: 5, ItemID: 50002039, ItemNum: 1, BuyLimit: 1, DollCost: 320},
	{ID: 6, ItemID: 10001208, ItemNum: 1, BuyLimit: 1, DollCost: 287, Hero: true},
	{ID: 7, ItemID: 50002159, ItemNum: 1, BuyLimit: 1, DollCost: 325},
	{ID: 8, ItemID: 20001492, ItemNum: 1, BuyLimit: 1, DollCost: 160},
	{ID: 9, ItemID: 20001493, ItemNum: 1, BuyLimit: 1, DollCost: 315},
	{ID: 10, ItemID: 20001495, ItemNum: 1, BuyLimit: 1, DollCost: 120},
	{ID: 11, ItemID: 50001375, ItemNum: 1, BuyLimit: 5, DollCost: 10},
	{ID: 12, ItemID: 50001047, ItemNum: 1, BuyLimit: 2, DollCost: 130},
	{ID: 13, ItemID: 50001005, ItemNum: 1, BuyLimit: -1, DollCost: 5},
	{ID: 14, ItemID: 50001175, ItemNum: 1, BuyLimit: 10, DollCost: 25},
	{ID: 15, ItemID: 50001174, ItemNum: 1, BuyLimit: 10, DollCost: 20},
	{ID: 16, ItemID: 50001343, ItemNum: 100, BuyLimit: -1, DollCost: 10},
	{ID: 17, ItemID: 50001344, ItemNum: 100, BuyLimit: -1, DollCost: 10},
	{ID: 18, ItemID: 50001345, ItemNum: 100, BuyLimit: -1, DollCost: 10},
	{ID: 19, ItemID: 50001346, ItemNum: 1, BuyLimit: -1, DollCost: 70},
	{ID: 20, ItemID: 50001089, ItemNum: 3, BuyLimit: -1, DollCost: 20},
	{ID: 21, ItemID: 50001538, ItemNum: 1, BuyLimit: -1, DollCost: 5},
	{ID: 22, ItemID: 50001090, ItemNum: 1, BuyLimit: -1, DollCost: 5},
}

// ShopRows returns a copy of the 1135 shop rows.
func ShopRows() []ShopRow { return append([]ShopRow(nil), shopRows...) }

// ShopRowOf returns the row with the client award id, never a different row.
func ShopRowOf(id int64) (ShopRow, bool) {
	if id < 1 || id > int64(len(shopRows)) {
		return ShopRow{}, false
	}
	return shopRows[id-1], true
}

// BuyPeriod is the claim-ledger period of one purchase. The quantity is
// encoded because one purchase may buy several units while the ledger row
// keeps one debit/grant pair; the token keeps two purchases of the same row
// distinct without an ordinal that a truncated claim page could reuse.
func BuyPeriod(quantity int64, token string) string {
	return PeriodPrefix + strconv.FormatInt(quantity, 10) + ":" + token
}

func parseBuyPeriod(period string) (int64, bool) {
	if !strings.HasPrefix(period, PeriodPrefix) {
		return 0, false
	}
	quantityText, token, found := strings.Cut(strings.TrimPrefix(period, PeriodPrefix), ":")
	if !found || token == "" {
		return 0, false
	}
	quantity, err := strconv.ParseInt(quantityText, 10, 64)
	if err != nil || quantity <= 0 {
		return 0, false
	}
	return quantity, true
}

// ShopCounts returns the units bought per shop row (index 0 is row 1).
func ShopCounts(records []Record) []int64 {
	counts := make([]int64, ShopRowCount)
	for _, record := range records {
		if record.Tier < 1 || record.Tier > ShopRowCount {
			continue
		}
		quantity, ok := parseBuyPeriod(record.Period)
		if !ok {
			continue
		}
		counts[record.Tier-1] += quantity
	}
	return counts
}

// ValidateBuy applies the row's buy limit to one purchase.
func ValidateBuy(row ShopRow, quantity, bought int64) error {
	if _, found := ShopRowOf(row.ID); !found {
		return fmt.Errorf("%w: unknown shop row %d", ErrInvalid, row.ID)
	}
	if quantity <= 0 || quantity > MaxPurchase {
		return fmt.Errorf("%w: quantity %d is out of bounds", ErrRefused, quantity)
	}
	if bought < 0 {
		return fmt.Errorf("%w: negative bought count", ErrInvalid)
	}
	if row.BuyLimit >= 0 && bought+quantity > row.BuyLimit {
		return fmt.Errorf("%w: row %d reached its limit %d", ErrRefused, row.ID, row.BuyLimit)
	}
	return nil
}

// DollDetails is the MID 229 object the 1135 windows read: is_awarded indexed
// by the shop row's 1-based list position (ZhangheDollExchangeWindow.lua:197).
func DollDetails(counts []int64) map[string]any {
	out := make([]int64, ShopRowCount)
	copy(out, counts)
	return map[string]any{"is_awarded": out}
}

// --- 1139 Multi-Skin Discount ---------------------------------------------

const (
	// DiscountChoiceNone claims without a coupon.
	DiscountChoiceNone = 1
	// DiscountChoiceNormal claims with the 7% coupon.
	DiscountChoiceNormal = 2
	// DiscountChoiceSuper claims with the 5% coupon.
	DiscountChoiceSuper = 3
)

// SellRow is one activity_multiskin_sell.lua row.
type SellRow struct {
	ID       int64
	GiftID   int64
	SkinItem int64
	Price    int64
}

var sellRows = []SellRow{
	{ID: 1, GiftID: 90065001, SkinItem: 50005134, Price: 2888},
	{ID: 2, GiftID: 90065002, SkinItem: 50005074, Price: 2288},
	{ID: 3, GiftID: 90065003, SkinItem: 50001471, Price: 2288},
	{ID: 4, GiftID: 90065004, SkinItem: 50001432, Price: 2288},
	{ID: 5, GiftID: 90065005, SkinItem: 50001477, Price: 1688},
	{ID: 6, GiftID: 90065006, SkinItem: 50005129, Price: 1688},
	{ID: 7, GiftID: 90065007, SkinItem: 50001437, Price: 1688},
	{ID: 8, GiftID: 90065008, SkinItem: 50001379, Price: 1288},
	{ID: 9, GiftID: 90065009, SkinItem: 50001409, Price: 1288},
	{ID: 10, GiftID: 90065010, SkinItem: 50001426, Price: 1288},
}

// SellRows returns a copy of the ten skin offers.
func SellRows() []SellRow { return append([]SellRow(nil), sellRows...) }

// SellRowOf returns one offer by its client sell id.
func SellRowOf(id int64) (SellRow, bool) {
	for _, row := range sellRows {
		if row.ID == id {
			return row, true
		}
	}
	return SellRow{}, false
}

// GiftIDs lists every gift the 1139 window can grant.
func GiftIDs() []int64 {
	out := make([]int64, 0, len(sellRows))
	for _, row := range sellRows {
		out = append(out, row.GiftID)
	}
	return out
}

// DiscountChoice maps the client's sub_award_id (the coupon item id, absent
// when no coupon is selected) to the fixed claim choice.
func DiscountChoice(discountID int64) (int, bool) {
	switch discountID {
	case 0:
		return DiscountChoiceNone, true
	case NormalDiscountItemID:
		return DiscountChoiceNormal, true
	case SuperDiscountItemID:
		return DiscountChoiceSuper, true
	default:
		return 0, false
	}
}

// DiscountItem is the coupon a choice consumes, zero when none.
func DiscountItem(choice int) int64 {
	switch choice {
	case DiscountChoiceNormal:
		return NormalDiscountItemID
	case DiscountChoiceSuper:
		return SuperDiscountItemID
	default:
		return 0
	}
}

// DiscountPercent is the coupon's tenths: the client computes
// ceil(price * discount / 10) (MultiskinBuyWindow.lua:150-152).
func DiscountPercent(choice int) int64 {
	switch choice {
	case DiscountChoiceNormal:
		return 7
	case DiscountChoiceSuper:
		return 5
	default:
		return 10
	}
}

// Price is the point cost of one offer under the selected coupon.
func Price(row SellRow, choice int) int64 {
	percent := DiscountPercent(choice)
	return (row.Price*percent + 9) / 10
}

// SpentPointsExcept sums the recomputed price of every claim row except one.
// The current row is excluded because the caller reads the ledger after its
// own reservation; the stored choice is enough to recompute the price.
func SpentPointsExcept(records []Record, excluded int64) (int64, error) {
	var spent int64
	for _, record := range records {
		if record.Tier == excluded {
			continue
		}
		row, found := SellRowOf(record.Tier)
		if !found {
			continue
		}
		if _, valid := DiscountChoice(discountIDOfChoice(record.Choice)); !valid {
			return 0, fmt.Errorf("%w: stored discount choice %d", ErrInvalid, record.Choice)
		}
		spent += Price(row, record.Choice)
	}
	return spent, nil
}

// SpentPoints sums the recomputed price of every stored 1139 claim row.
func SpentPoints(records []Record) (int64, error) {
	return SpentPointsExcept(records, 0)
}

// discountIDOfChoice reverses the fixed choice for validation.
func discountIDOfChoice(choice int) int64 {
	switch choice {
	case DiscountChoiceNormal:
		return NormalDiscountItemID
	case DiscountChoiceSuper:
		return SuperDiscountItemID
	case DiscountChoiceNone:
		return 0
	default:
		return -1
	}
}

// PointBalance is charged diamonds minus spent points, floored at zero.
func PointBalance(earned, spent int64) int64 {
	balance := earned - spent
	if balance < 0 {
		return 0
	}
	return balance
}

// MultiskinBaseInfo is the claim reply's base_info. The client assigns it to
// details.base_info (Activity1139.lua:306-307), so it is the inner object, not
// the whole details object.
func MultiskinBaseInfo(point int64) map[string]any {
	return map[string]any{"point": point}
}

// MultiskinDetails is the MID 229 object Activity1139.lua reads:
// details.base_info.point (Activity1139.lua:208,333).
func MultiskinDetails(point int64) map[string]any {
	return map[string]any{"base_info": MultiskinBaseInfo(point)}
}

// --- 1212 Mystery Gift -----------------------------------------------------

// MysteryDetails is the MID 229 object Activity1212.lua and the welfare list
// read: create_time drives the 24-hour countdown, is_award drives the red mark
// (Activities.lua:1113-1116) and is_awarded drives the vanish check
// (Activities.lua:1192).
func MysteryDetails(createdAt time.Time, awarded bool) map[string]any {
	return map[string]any{"create_time": createdAt.Unix(), "is_award": flag(awarded), "is_awarded": flag(awarded)}
}

// MysteryClaimable reports whether the countdown has elapsed.
func MysteryClaimable(createdAt, at time.Time) bool {
	return !at.Before(createdAt.Add(time.Duration(MysteryCountdown) * time.Second))
}

// --- 1230 Charge Skin Rerun ------------------------------------------------

// ChargeSkinDetails is the MID 229 object Activity1230.lua reads:
// details.charge and details.is_awarded (Activity1230.lua:191,293).
func ChargeSkinDetails(charge int64, awarded bool) map[string]any {
	return map[string]any{"charge": charge, "is_awarded": flag(awarded)}
}

// --- 1087 EN SX Hero Exchange ---------------------------------------------

// exchangeHeroIDs is misc.lua activity_en_hero_exchange in table order.
var exchangeHeroIDs = []int64{
	10001092, 10001100, 10001045, 10001087, 10001113,
	10001109, 10001162, 10001167, 10001071, 10001035,
	10001059, 10001052, 10001077, 10001061, 10001067,
}

// ExchangeHeroes returns a copy of the fifteen exchangeable heroes.
func ExchangeHeroes() []int64 { return append([]int64(nil), exchangeHeroIDs...) }

// IsExchangeHero reports whether id is one of the fifteen exchange heroes.
func IsExchangeHero(id int64) bool {
	for _, heroID := range exchangeHeroIDs {
		if heroID == id {
			return true
		}
	}
	return false
}

// MaxExchangeStones bounds one 1087 exchange so the rate division and the
// stack arithmetic stay well inside int64.
const MaxExchangeStones int64 = 999999

// MinExchangeStar is the source hero's star gate the window enforces before it
// enables the button (ActivityExchangeHeroWindow.lua:280).
const MinExchangeStar int64 = 5

// ValidateExchangeSource refuses a source hero the player does not own or owns
// below the client's five-star minimum (ActivityExchangeHeroWindow.lua:264-294,
// Activity1087.lua:139).
func ValidateExchangeSource(owned bool, star int64) error {
	if !owned {
		return fmt.Errorf("%w: the source hero is not owned", ErrRefused)
	}
	if star < MinExchangeStar {
		return fmt.Errorf("%w: the source hero is below %d stars", ErrRefused, MinExchangeStar)
	}
	return nil
}

// ValidateExchange applies the client's two-hero and rate rule and returns the
// number of target stones granted. The source hero's ownership and star gate is
// ValidateExchangeSource; the stone balance enforces payment server-side.
func ValidateExchange(sourceHero, targetHero, sourceStones int64) (int64, error) {
	if !IsExchangeHero(sourceHero) || !IsExchangeHero(targetHero) {
		return 0, fmt.Errorf("%w: a hero is not exchangeable", ErrRefused)
	}
	if sourceHero == targetHero {
		return 0, fmt.Errorf("%w: source and target are the same hero", ErrRefused)
	}
	if sourceStones <= 0 || sourceStones > MaxExchangeStones {
		return 0, fmt.Errorf("%w: stone count %d is out of bounds", ErrRefused, sourceStones)
	}
	if sourceStones%ExchangeRate != 0 {
		return 0, fmt.Errorf("%w: stone count %d is not a multiple of %d", ErrRefused, sourceStones, ExchangeRate)
	}
	return sourceStones / ExchangeRate, nil
}

// ExchangeDetails is the MID 229 object of 1087: the window reads no details
// field, it only needs the activity listed and open (Activity1087.lua:18-24).
func ExchangeDetails() map[string]any { return map[string]any{} }
