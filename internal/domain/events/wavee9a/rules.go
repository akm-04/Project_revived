// Package wavee9a holds the pure rules of Wave E9A's four crystal shop events:
// 1028 New Year Gift Packs (activity_newyear), 1031 Skin Sale (activity_skin),
// 1039 Spring Festival Packs (activity_springfestival) and 1046 Sakura Sale
// (activity_sakura_sell). It serves the MID 229 details each window indexes and
// the row gates of its MID 231 purchase; it reads no clock, transaction or wire
// type.
//
// Client reads this package answers:
//   - Activity1028.lua:76-110 details.buy_nums[1..4]/details.server_nums[1..4]
//     (limit_type 1 PERSON, 2 TEAM, 3 NONE; enums.lua:1991-1993); :164-247 the
//     row gate; :262-294 the MID 231 request carries the row id as award_id.
//   - Activity1031.lua:139-159 the details array entries id/can_buy; :182-186
//     the MID 231 request carries details[1].id.
//   - Activity1039.lua:168-183 details.buy_nums[1..9]; :262-302 the MID 231
//     request carries the row id as award_id.
//   - Activity1046.lua:168-183 details.buy_nums[1..12]; :262-302 the MID 231
//     request carries the row id as award_id.
package wavee9a

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// Client activity ids (activity.lua rows 1754, 1757, 1765, 1772).
const (
	NewYearActivityID        int64 = 1028
	SkinActivityID           int64 = 1031
	SpringFestivalActivityID int64 = 1039
	SakuraSellActivityID     int64 = 1046
)

// PolicyID is the receipt policy identity of the four windows.
const PolicyID = "EVENTS_WAVE_E9A_V1"

// BuyPeriodPrefix names the ordinal period of a repeatable row purchase. The
// shared claim ledger keys one row per purchase, so a row bought several times
// keeps one row per ordinal.
const BuyPeriodPrefix = "buy:"

// Limit types are the client's xyd.NewYear values (enums.lua:1991-1993).
const (
	LimitPerson int64 = 1
	LimitTeam   int64 = 2
	LimitNone   int64 = 3
)

// Row is one client table row. LimitType and LevelLimit are 1028's columns;
// VIPReq is 1039/1046's vip column. BuyLimit below zero is the client's
// unlimited sale (-1) and zero is 1028's NONE row.
type Row struct {
	ID            int64
	GiftID        int64
	Price         int64
	DiscountPrice int64
	Discount      int64
	BuyLimit      int64
	LimitType     int64
	LevelLimit    int64
	VIPReq        int64
}

// Kind is the details shape of one window.
type Kind string

const (
	KindNewYear Kind = "newyear"
	KindSkin    Kind = "skin"
	KindShop    Kind = "shop"
)

// Rule is one activity's compiled row table.
type Rule struct {
	ActivityID int64
	Kind       Kind
	Rows       []Row
}

// newYearRows is data/tables/activity_newyear.lua in row order. Row 1 is the
// one PERSON row with buy_limit 1; row 2 is PERSON with buy_limit 10; rows 3
// and 4 are NONE (unlimited). No shipped row is TEAM.
var newYearRows = []Row{
	{ID: 1, GiftID: 90001060, Price: 1888, DiscountPrice: 188, Discount: 1, BuyLimit: 1, LimitType: LimitPerson, LevelLimit: 25},
	{ID: 2, GiftID: 90001061, Price: 1888, DiscountPrice: 588, Discount: 3, BuyLimit: 10, LimitType: LimitPerson, LevelLimit: 25},
	{ID: 3, GiftID: 90001061, Price: 1888, DiscountPrice: 988, Discount: 5, BuyLimit: 0, LimitType: LimitNone, LevelLimit: 25},
	{ID: 4, GiftID: 90001062, Price: 588, DiscountPrice: 188, Discount: 3, BuyLimit: 0, LimitType: LimitNone, LevelLimit: 25},
}

// skinRows is data/tables/activity_skin.lua: one discounted skin pack.
var skinRows = []Row{
	{ID: 1, GiftID: 90005009, Price: 9888, DiscountPrice: 5888, BuyLimit: 1, LimitType: LimitNone},
}

// springFestivalRows is data/tables/activity_springfestival.lua in row order.
// buy_limit -1 is the client's unlimited sale; vip is the row's purchase gate.
var springFestivalRows = []Row{
	{ID: 1, GiftID: 90001068, Price: 1888, DiscountPrice: 188, Discount: 1, BuyLimit: 1, LimitType: LimitPerson},
	{ID: 2, GiftID: 90001069, Price: 1888, DiscountPrice: 588, Discount: 3, BuyLimit: -1, LimitType: LimitPerson},
	{ID: 3, GiftID: 90001070, Price: 888, DiscountPrice: 388, Discount: 4, BuyLimit: -1, LimitType: LimitPerson},
	{ID: 4, GiftID: 90001076, Price: 8888, DiscountPrice: 4888, Discount: 6, BuyLimit: -1, LimitType: LimitPerson, VIPReq: 9},
	{ID: 5, GiftID: 90001071, Price: 988, DiscountPrice: 188, Discount: 2, BuyLimit: 3, LimitType: LimitPerson, VIPReq: 1},
	{ID: 6, GiftID: 90001074, Price: 1488, DiscountPrice: 288, Discount: 2, BuyLimit: 3, LimitType: LimitPerson, VIPReq: 2},
	{ID: 7, GiftID: 90001073, Price: 1488, DiscountPrice: 288, Discount: 2, BuyLimit: 3, LimitType: LimitPerson, VIPReq: 3},
	{ID: 8, GiftID: 90001072, Price: 1488, DiscountPrice: 388, Discount: 3, BuyLimit: 3, LimitType: LimitPerson, VIPReq: 4},
	{ID: 9, GiftID: 90001075, Price: 3288, DiscountPrice: 988, Discount: 3, BuyLimit: 3, LimitType: LimitPerson, VIPReq: 5},
}

// sakuraSellRows is data/tables/activity_sakura_sell.lua in row order.
var sakuraSellRows = []Row{
	{ID: 1, GiftID: 91990120, Price: 45000, DiscountPrice: 9000, Discount: 2, BuyLimit: 1, LimitType: LimitPerson},
	{ID: 2, GiftID: 91990121, Price: 40000, DiscountPrice: 8000, Discount: 2, BuyLimit: 1, LimitType: LimitPerson},
	{ID: 3, GiftID: 91990122, Price: 2000, DiscountPrice: 1000, Discount: 5, BuyLimit: 5, LimitType: LimitPerson},
	{ID: 4, GiftID: 91990123, Price: 4000, DiscountPrice: 2000, Discount: 5, BuyLimit: 10, LimitType: LimitPerson},
	{ID: 5, GiftID: 91990124, Price: 12000, DiscountPrice: 6000, Discount: 5, BuyLimit: 3, LimitType: LimitPerson, VIPReq: 1},
	{ID: 6, GiftID: 91990125, Price: 6000, DiscountPrice: 3000, Discount: 5, BuyLimit: 20, LimitType: LimitPerson},
	{ID: 7, GiftID: 91990126, Price: 4000, DiscountPrice: 2000, Discount: 5, BuyLimit: 5, LimitType: LimitPerson},
	{ID: 8, GiftID: 91990165, Price: 4000, DiscountPrice: 2000, Discount: 5, BuyLimit: 5, LimitType: LimitPerson},
	{ID: 9, GiftID: 91990062, Price: 1000, DiscountPrice: 500, Discount: 5, BuyLimit: 5, LimitType: LimitPerson},
	{ID: 10, GiftID: 91990063, Price: 1400, DiscountPrice: 700, Discount: 5, BuyLimit: 5, LimitType: LimitPerson},
	{ID: 11, GiftID: 91990064, Price: 1800, DiscountPrice: 900, Discount: 5, BuyLimit: 5, LimitType: LimitPerson},
	{ID: 12, GiftID: 91990065, Price: 4200, DiscountPrice: 2100, Discount: 5, BuyLimit: 5, LimitType: LimitPerson},
}

var rules = []Rule{
	{ActivityID: NewYearActivityID, Kind: KindNewYear, Rows: newYearRows},
	{ActivityID: SkinActivityID, Kind: KindSkin, Rows: skinRows},
	{ActivityID: SpringFestivalActivityID, Kind: KindShop, Rows: springFestivalRows},
	{ActivityID: SakuraSellActivityID, Kind: KindShop, Rows: sakuraSellRows},
}

var (
	// ErrInvalid is a facts set or row the rules cannot express.
	ErrInvalid = errors.New("wave e9a invalid")
	// ErrRefused is a purchase the activity's own rules reject.
	ErrRefused = errors.New("wave e9a refused")
	// ErrUnsupportedGift is a summon-driven gift row whose gacha outcome this
	// surface cannot reproduce deterministically (UNKNOWN, see GiftIDs below).
	ErrUnsupportedGift = errors.New("wave e9a unsupported summon gift")
)

// unsupportedGiftIDs are 1028's two gift rows that open a summon instead of
// expanding deterministically: gift.lua maps 90001061/90001062 to summon_id 8
// and 9, and summon.lua rows 8/9 schedule special and super dropboxes by
// rate_step. The drop outcome is UNKNOWN until the summon gacha is served, so
// these rows are skipped by the catalogue gate and refused when claimed.
var unsupportedGiftIDs = map[int64]struct{}{
	90001061: {},
	90001062: {},
}

// UnsupportedGift reports a gift id whose grant this surface does not model.
func UnsupportedGift(giftID int64) bool {
	_, unsupported := unsupportedGiftIDs[giftID]
	return unsupported
}

// Rules returns every Wave E9A automatic-shop activity in client order.
func Rules() []Rule {
	return append([]Rule(nil), rules...)
}

// RuleOf returns one activity's rule.
func RuleOf(activityID int64) (Rule, bool) {
	for _, rule := range rules {
		if rule.ActivityID == activityID {
			return rule, true
		}
	}
	return Rule{}, false
}

// RowOf returns one row by its 1-based client id.
func (r Rule) RowOf(rowID int64) (Row, bool) {
	for _, row := range r.Rows {
		if row.ID == rowID {
			return row, true
		}
	}
	return Row{}, false
}

// GiftIDs lists every gift one activity can grant in row order.
func (r Rule) GiftIDs() []int64 {
	ids := make([]int64, 0, len(r.Rows))
	for _, row := range r.Rows {
		ids = append(ids, row.GiftID)
	}
	return ids
}

// GiftIDs lists the activity's gifts.
func GiftIDs(activityID int64) []int64 {
	rule, found := RuleOf(activityID)
	if !found {
		return nil
	}
	return rule.GiftIDs()
}

// Record is the claim-ledger view one purchase row contributes.
type Record struct {
	Tier   int64
	Period string
}

// PurchasePeriod is the period of the ordinal-th (1-based) purchase of one
// row, so every repeat buy stays a distinct ledger row.
func PurchasePeriod(ordinal int64) string {
	return BuyPeriodPrefix + strconv.FormatInt(ordinal, 10)
}

// Counts returns the purchases per row id (index 0 is row 1) inside the
// occurrence. A permanent TEAM or skin claim is not an ordinal purchase.
func Counts(activityID int64, records []Record) []int64 {
	rule, found := RuleOf(activityID)
	if !found {
		return nil
	}
	counts := make([]int64, len(rule.Rows))
	for _, record := range records {
		if record.Tier < 1 || record.Tier > int64(len(rule.Rows)) || !strings.HasPrefix(record.Period, BuyPeriodPrefix) {
			continue
		}
		counts[record.Tier-1]++
	}
	return counts
}

// Details is the MID 229 object of one window. buyNums is indexed by row id;
// serverNums is 1028's server-wide TEAM count; bought marks 1031's one row.
func Details(activityID int64, buyNums, serverNums []int64, bought bool) (any, error) {
	rule, found := RuleOf(activityID)
	if !found {
		return nil, fmt.Errorf("%w: activity %d", ErrInvalid, activityID)
	}
	if len(buyNums) != len(rule.Rows) {
		return nil, fmt.Errorf("%w: %d buy counts for %d rows", ErrInvalid, len(buyNums), len(rule.Rows))
	}
	switch rule.Kind {
	case KindNewYear:
		if len(serverNums) != len(rule.Rows) {
			return nil, fmt.Errorf("%w: %d server counts for %d rows", ErrInvalid, len(serverNums), len(rule.Rows))
		}
		return map[string]any{
			"buy_nums":    append([]int64(nil), buyNums...),
			"server_nums": append([]int64(nil), serverNums...),
		}, nil
	case KindSkin:
		canBuy := int64(1)
		if bought {
			canBuy = 0
		}
		return []any{map[string]any{"id": rule.Rows[0].ID, "can_buy": canBuy}}, nil
	case KindShop:
		return map[string]any{"buy_nums": append([]int64(nil), buyNums...)}, nil
	default:
		return nil, fmt.Errorf("%w: activity %d kind %q", ErrInvalid, activityID, rule.Kind)
	}
}

// Purchase is the fresh-purchase gate of one row: the row, whether this player
// already holds it (a TEAM row or the one skin row), and the 1-based purchase
// ordinal of a repeatable row (zero for a permanent claim).
type Purchase struct {
	Row      Row
	Owned    bool
	Ordinal  int64
	Periodic bool
}

// CheckPurchase applies one window's level, VIP, per-player and server-wide
// limits. serverNums is 1028's TEAM count and is only read for a TEAM row.
func CheckPurchase(activityID, rowID, playerLevel, vipLevel int64, buyNums, serverNums []int64) (Purchase, error) {
	rule, found := RuleOf(activityID)
	if !found {
		return Purchase{}, fmt.Errorf("%w: activity %d", ErrInvalid, activityID)
	}
	row, found := rule.RowOf(rowID)
	if !found {
		return Purchase{}, fmt.Errorf("%w: row %d of %d", ErrInvalid, rowID, activityID)
	}
	if len(buyNums) != len(rule.Rows) {
		return Purchase{}, fmt.Errorf("%w: %d buy counts", ErrInvalid, len(buyNums))
	}
	return checkRow(rule, row, playerLevel, vipLevel, buyNums, serverNums)
}

// checkRow applies one row's gates; it is split out so a TEAM row the shipped
// 1028 table does not use stays testable.
func checkRow(rule Rule, row Row, playerLevel, vipLevel int64, buyNums, serverNums []int64) (Purchase, error) {
	index := row.ID - 1
	if row.LevelLimit > 0 && playerLevel < row.LevelLimit {
		return Purchase{}, fmt.Errorf("%w: row %d needs level %d", ErrRefused, row.ID, row.LevelLimit)
	}
	if row.VIPReq > 0 && vipLevel < row.VIPReq {
		return Purchase{}, fmt.Errorf("%w: row %d needs vip %d", ErrRefused, row.ID, row.VIPReq)
	}
	bought := buyNums[index]
	switch rule.Kind {
	case KindSkin:
		if bought > 0 {
			return Purchase{Row: row, Owned: true}, nil
		}
		return Purchase{Row: row, Periodic: true, Ordinal: 1}, nil
	case KindNewYear:
		switch row.LimitType {
		case LimitPerson:
			if row.BuyLimit > 0 && bought >= row.BuyLimit {
				return Purchase{}, fmt.Errorf("%w: row %d reached its limit %d", ErrRefused, row.ID, row.BuyLimit)
			}
			return Purchase{Row: row, Periodic: true, Ordinal: bought + 1}, nil
		case LimitTeam:
			if bought > 0 {
				return Purchase{Row: row, Owned: true}, nil
			}
			if len(serverNums) != len(rule.Rows) {
				return Purchase{}, fmt.Errorf("%w: %d server counts", ErrInvalid, len(serverNums))
			}
			if row.BuyLimit > 0 && serverNums[index] >= row.BuyLimit {
				return Purchase{}, fmt.Errorf("%w: row %d reached its server limit %d", ErrRefused, row.ID, row.BuyLimit)
			}
			return Purchase{Row: row, Periodic: false}, nil
		default:
			return Purchase{Row: row, Periodic: true, Ordinal: bought + 1}, nil
		}
	case KindShop:
		if row.BuyLimit >= 0 && bought >= row.BuyLimit {
			return Purchase{}, fmt.Errorf("%w: row %d reached its limit %d", ErrRefused, row.ID, row.BuyLimit)
		}
		return Purchase{Row: row, Periodic: true, Ordinal: bought + 1}, nil
	default:
		return Purchase{}, fmt.Errorf("%w: activity %d kind %q", ErrInvalid, rule.ActivityID, rule.Kind)
	}
}

// Cost is the crystal price of one row.
func (r Row) Cost() int64 { return r.DiscountPrice }
