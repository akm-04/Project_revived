// Package wavee8i1b holds the pure rules of Wave E8I1B's five IAP-pack and VIP
// commerce activities: 1174 Katy's Tour Souvenirs, 1181 Lily's Pledge and Oath,
// 1234 Chenshou's Travel Training, 1159 the 200-server VIP binding recall and
// 1195 the VIP welfare gift. Every activity projects its MID 229 details from
// the shared claim ledger, the commerce purchase ledger, the campaign clear
// facts and the privilege snapshot, and keeps no state table of its own, so the
// wave needs no migration. It reads no clock, transaction or wire type.
package wavee8i1b

import (
	"errors"
	"time"
)

const (
	// VipRecallActivityID is event 1159 (activity.lua:1159).
	VipRecallActivityID int64 = 1159
	// KatySouvenirActivityID is event 1174 (activity.lua:1174).
	KatySouvenirActivityID int64 = 1174
	// LilySouvenirActivityID is event 1181 (activity.lua:1181).
	LilySouvenirActivityID int64 = 1181
	// VipFreeGiftActivityID is event 1195 (activity.lua:1195).
	VipFreeGiftActivityID int64 = 1195
	// ChenshouTravelActivityID is event 1234 (activity.lua:1234).
	ChenshouTravelActivityID int64 = 1234

	// SouvenirDaySeconds is the 24-hour day the buyer window counts in
	// (Activity1174.lua:20-21, Activity1181.lua:22-23).
	SouvenirDaySeconds int64 = 86400
)

// ErrRefused is one permanent claim or purchase refusal.
var ErrRefused = errors.New("wave e8i1b refused")

func flag(value bool) int64 {
	if value {
		return 1
	}
	return 0
}

// Souvenir is one paid souvenir calendar (1174 or 1181): its purchase charge
// id, the purchase gift, the number of days the pack is on sale and the daily
// login gifts (activity_dongyun_souvenir*_login rows).
type Souvenir struct {
	ActivityID     int64
	ChargeID       int64
	PurchaseGiftID int64
	BuyWindowDays  int64
	LoginGifts     []int64
}

var souvenirs = []Souvenir{
	{ActivityID: KatySouvenirActivityID, ChargeID: 80008801, PurchaseGiftID: 99001000,
		BuyWindowDays: 3, LoginGifts: []int64{99001001, 99001002, 99001003, 99001004, 99001005, 99001006, 99001007}},
	{ActivityID: LilySouvenirActivityID, ChargeID: 80008802, PurchaseGiftID: 99001009,
		BuyWindowDays: 7, LoginGifts: []int64{
			99001010, 99001011, 99001012, 99001013, 99001014, 99001015, 99001016, 99001017, 99001018, 99001019,
			99001020, 99001021, 99001022, 99001023, 99001024, 99001025, 99001026, 99001027, 99001028, 99001029,
		}},
}

// Souvenirs returns copies of the two calendars.
func Souvenirs() []Souvenir {
	out := make([]Souvenir, 0, len(souvenirs))
	for _, souvenir := range souvenirs {
		souvenir.LoginGifts = append([]int64(nil), souvenir.LoginGifts...)
		out = append(out, souvenir)
	}
	return out
}

// SouvenirOf returns one calendar by client activity id.
func SouvenirOf(activityID int64) (Souvenir, bool) {
	for _, souvenir := range souvenirs {
		if souvenir.ActivityID == activityID {
			souvenir.LoginGifts = append([]int64(nil), souvenir.LoginGifts...)
			return souvenir, true
		}
	}
	return Souvenir{}, false
}

// SouvenirOfCharge returns the calendar one purchase charge id buys.
func SouvenirOfCharge(chargeID int64) (Souvenir, bool) {
	for _, souvenir := range souvenirs {
		if souvenir.ChargeID == chargeID {
			souvenir.LoginGifts = append([]int64(nil), souvenir.LoginGifts...)
			return souvenir, true
		}
	}
	return Souvenir{}, false
}

// SouvenirDayCount is the calendar day index the client compares each row
// against: the first 24-hour day is day one and the count stops at the last
// row. Before the start it is zero.
func SouvenirDayCount(startsAt, at time.Time, days int64) int64 {
	if startsAt.IsZero() || at.IsZero() || at.Before(startsAt) {
		return 0
	}
	elapsed := at.Sub(startsAt) / (time.Duration(SouvenirDaySeconds) * time.Second)
	count := int64(elapsed) + 1
	if count > days {
		count = days
	}
	return count
}

// SouvenirDetails is the MID 229 object Activity1174.lua and Activity1181.lua
// read: the purchase flag (:37,:150), the per-day claim flags and day_count
// (:139-146).
func SouvenirDetails(s Souvenir, purchased bool, dayCount int64, awarded map[int64]bool) map[string]any {
	flags := make([]int64, len(s.LoginGifts))
	for index := range s.LoginGifts {
		flags[index] = flag(awarded[int64(index)+1])
	}
	return map[string]any{"is_buy": flag(purchased), "is_awarded": flags, "day_count": dayCount}
}

// SouvenirClaimAllowed applies the client's row gate: the pack is bought, the
// day has arrived and the row is unclaimed.
func SouvenirClaimAllowed(s Souvenir, day int64, purchased bool, dayCount int64, awarded bool) error {
	if day < 1 || day > int64(len(s.LoginGifts)) {
		return ErrRefused
	}
	if !purchased {
		return ErrRefused
	}
	if day > dayCount {
		return ErrRefused
	}
	if awarded {
		return ErrRefused
	}
	return nil
}

// SouvenirPurchaseAllowed applies the sale window: one purchase, while running
// and inside the first BuyWindowDays days of the occurrence.
func SouvenirPurchaseAllowed(s Souvenir, startsAt, at time.Time, running, purchased bool) error {
	if !running || purchased || at.Before(startsAt) {
		return ErrRefused
	}
	if !at.Before(startsAt.Add(time.Duration(s.BuyWindowDays) * time.Duration(SouvenirDaySeconds) * time.Second)) {
		return ErrRefused
	}
	return nil
}

// TravelRow is one activity_chenshou_travel.lua row: the campaign chapter that
// must be cleared and its gift.
type TravelRow struct {
	ID         int64
	CampaignID int64
	GiftID     int64
}

var travelRows = []TravelRow{
	{ID: 1, CampaignID: 100018, GiftID: 930101},
	{ID: 2, CampaignID: 200021, GiftID: 930102},
	{ID: 3, CampaignID: 300016, GiftID: 930103},
	{ID: 4, CampaignID: 400019, GiftID: 930104},
	{ID: 5, CampaignID: 500020, GiftID: 930105},
	{ID: 6, CampaignID: 600020, GiftID: 930106},
	{ID: 7, CampaignID: 700020, GiftID: 930107},
	{ID: 8, CampaignID: 800020, GiftID: 930108},
	{ID: 9, CampaignID: 900020, GiftID: 930109},
	{ID: 10, CampaignID: 1000020, GiftID: 930110},
	{ID: 11, CampaignID: 1100020, GiftID: 930111},
	{ID: 12, CampaignID: 1200020, GiftID: 930112},
	{ID: 13, CampaignID: 1300016, GiftID: 930113},
	{ID: 14, CampaignID: 1400018, GiftID: 930114},
	{ID: 15, CampaignID: 1500019, GiftID: 930115},
	{ID: 16, CampaignID: 1600016, GiftID: 930116},
	{ID: 17, CampaignID: 100024, GiftID: 930201},
	{ID: 18, CampaignID: 200028, GiftID: 930202},
	{ID: 19, CampaignID: 300022, GiftID: 930203},
	{ID: 20, CampaignID: 400026, GiftID: 930204},
	{ID: 21, CampaignID: 500027, GiftID: 930205},
	{ID: 22, CampaignID: 600028, GiftID: 930206},
	{ID: 23, CampaignID: 700027, GiftID: 930207},
	{ID: 24, CampaignID: 800027, GiftID: 930208},
	{ID: 25, CampaignID: 900027, GiftID: 930209},
	{ID: 26, CampaignID: 1000027, GiftID: 930210},
	{ID: 27, CampaignID: 1100027, GiftID: 930211},
	{ID: 28, CampaignID: 1200028, GiftID: 930212},
	{ID: 29, CampaignID: 1300022, GiftID: 930213},
	{ID: 30, CampaignID: 1400024, GiftID: 930214},
	{ID: 31, CampaignID: 1500026, GiftID: 930215},
	{ID: 32, CampaignID: 1600022, GiftID: 930216},
}

// TravelBonusRow is one activity_chenshou_travel_bonus.lua row: the server
// purchase count it needs and its gift.
type TravelBonusRow struct {
	ID       int64
	Required int64
	GiftID   int64
}

var travelBonusRows = []TravelBonusRow{
	{ID: 1, Required: 5, GiftID: 930301},
	{ID: 2, Required: 10, GiftID: 930302},
	{ID: 3, Required: 15, GiftID: 930303},
	{ID: 4, Required: 20, GiftID: 930304},
	{ID: 5, Required: 25, GiftID: 930305},
	{ID: 6, Required: 30, GiftID: 930306},
}

// TravelPurchaseChargeID is the pack 1234 sells (charge_list.lua:257).
const TravelPurchaseChargeID int64 = 80008803

// TravelPurchaseGiftID is the pack's gift (charge_list.lua:246).
const TravelPurchaseGiftID int64 = 99030301

// TravelPurchaseAwardKey names the occurrence-scoped claim-ledger marker the
// 1234 pack writes on purchase. Its prefix cannot collide with a reward claim
// period, so the marker never reads as an awarded row.
const TravelPurchaseAwardKey = "pack_buy:80008803"

// TravelRowOfGift returns the chapter row one gift id belongs to.
func TravelRowOfGift(giftID int64) (TravelRow, bool) {
	for _, row := range travelRows {
		if row.GiftID == giftID {
			return row, true
		}
	}
	return TravelRow{}, false
}

// OwnsCharge reports a charge id the wave resolves on the commerce tap.
func OwnsCharge(chargeID int64) bool {
	for _, souvenir := range souvenirs {
		if souvenir.ChargeID == chargeID {
			return true
		}
	}
	if chargeID == TravelPurchaseChargeID {
		return true
	}
	_, found := RecallRowOfCharge(chargeID)
	return found
}

// TravelRows returns copies of the 32 chapter rows.
func TravelRows() []TravelRow { return append([]TravelRow(nil), travelRows...) }

// TravelRowOf returns one chapter row by its 1-based client id.
func TravelRowOf(id int64) (TravelRow, bool) {
	for _, row := range travelRows {
		if row.ID == id {
			return row, true
		}
	}
	return TravelRow{}, false
}

// TravelBonusRows returns copies of the six server rows.
func TravelBonusRows() []TravelBonusRow { return append([]TravelBonusRow(nil), travelBonusRows...) }

// TravelBonusRowOf returns one server row by its 1-based client id.
func TravelBonusRowOf(id int64) (TravelBonusRow, bool) {
	for _, row := range travelBonusRows {
		if row.ID == id {
			return row, true
		}
	}
	return TravelBonusRow{}, false
}

// TravelDetails is the MID 229 object Activity1234.lua reads: the purchase flag
// (:45), the chapter claim/clear flags (:52-53,:55-56), the server claim flags
// (:293,:306) and the server purchase count (:56,:307). self_achieved and
// self_awarded are keyed by gift id, whole_awarded by the 1-based bonus row id;
// both are projected into the client's dense row-order vectors.
func TravelDetails(purchased bool, achieved, selfAwarded, wholeAwarded map[int64]bool, wholeChargeCount int64) map[string]any {
	selfAchieved := make([]int64, len(travelRows))
	selfFlags := make([]int64, len(travelRows))
	for index, row := range travelRows {
		selfAchieved[index] = flag(achieved[row.GiftID])
		selfFlags[index] = flag(selfAwarded[row.GiftID])
	}
	wholeFlags := make([]int64, len(travelBonusRows))
	for index, row := range travelBonusRows {
		wholeFlags[index] = flag(wholeAwarded[row.ID])
	}
	return map[string]any{
		"is_buy":             flag(purchased),
		"self_achieved":      selfAchieved,
		"self_awarded":       selfFlags,
		"whole_awarded":      wholeFlags,
		"whole_charge_count": wholeChargeCount,
	}
}

// TravelPersonalClaimAllowed applies Activity1234.lua:120-133: the pack is
// bought, the chapter was cleared and the row is unclaimed.
func TravelPersonalClaimAllowed(row TravelRow, purchased, achieved, awarded bool) error {
	if !purchased || !achieved || awarded {
		return ErrRefused
	}
	return nil
}

// TravelWholeClaimAllowed applies Activity1234AllAwardWindow.lua:107-115: the
// server purchase count reached the row and the row is unclaimed.
func TravelWholeClaimAllowed(row TravelBonusRow, wholeChargeCount int64, awarded bool) error {
	if wholeChargeCount < row.Required || awarded {
		return ErrRefused
	}
	return nil
}

// RecallRow is one vip.lua recall level: the free binding gift
// (recall_gift), the paid pack charge id (recall_charge_gift) and its gift
// (charge_list.lua), and the diamonds the purchase carries.
type RecallRow struct {
	Level      int64
	FreeGiftID int64
	ChargeID   int64
	PaidGiftID int64
	Diamond    int64
}

var recallRows = []RecallRow{
	{Level: 1, FreeGiftID: 90001840, ChargeID: 80007001, PaidGiftID: 90001855, Diamond: 120},
	{Level: 2, FreeGiftID: 90001841, ChargeID: 80007002, PaidGiftID: 90001856, Diamond: 600},
	{Level: 3, FreeGiftID: 90001842, ChargeID: 80007003, PaidGiftID: 90001857, Diamond: 600},
	{Level: 4, FreeGiftID: 90001843, ChargeID: 80007004, PaidGiftID: 90001858, Diamond: 1200},
	{Level: 5, FreeGiftID: 90001844, ChargeID: 80007005, PaidGiftID: 90001859, Diamond: 3000},
	{Level: 6, FreeGiftID: 90001845, ChargeID: 80007006, PaidGiftID: 90001860, Diamond: 3000},
	{Level: 7, FreeGiftID: 90001846, ChargeID: 80007007, PaidGiftID: 90001861, Diamond: 3000},
	{Level: 8, FreeGiftID: 90001847, ChargeID: 80007008, PaidGiftID: 90001862, Diamond: 3000},
	{Level: 9, FreeGiftID: 90001848, ChargeID: 80007009, PaidGiftID: 90001863, Diamond: 6000},
	{Level: 10, FreeGiftID: 90001849, ChargeID: 80007010, PaidGiftID: 90001864, Diamond: 6000},
	{Level: 11, FreeGiftID: 90001850, ChargeID: 80007011, PaidGiftID: 90001865, Diamond: 6000},
	{Level: 12, FreeGiftID: 90001851, ChargeID: 80007012, PaidGiftID: 90001866, Diamond: 6000},
	{Level: 13, FreeGiftID: 90001852, ChargeID: 80007013, PaidGiftID: 90001867, Diamond: 6000},
	{Level: 14, FreeGiftID: 90001853, ChargeID: 80007014, PaidGiftID: 90001868, Diamond: 6000},
	{Level: 15, FreeGiftID: 90001854, ChargeID: 80007015, PaidGiftID: 90001869, Diamond: 6000},
}

// RecallRowOfLevel returns one recall row by VIP level.
func RecallRowOfLevel(level int64) (RecallRow, bool) {
	if level < 1 || level > int64(len(recallRows)) {
		return RecallRow{}, false
	}
	return recallRows[level-1], true
}

// RecallRowOfCharge returns the recall row one paid charge id buys.
func RecallRowOfCharge(chargeID int64) (RecallRow, bool) {
	for _, row := range recallRows {
		if row.ChargeID == chargeID {
			return row, true
		}
	}
	return RecallRow{}, false
}

// RecallChargeIDs lists the fifteen paid recall pack charge ids.
func RecallChargeIDs() []int64 {
	out := make([]int64, 0, len(recallRows))
	for _, row := range recallRows {
		out = append(out, row.ChargeID)
	}
	return out
}

// VipRecallDetails is the MID 229 object Activity1159.lua reads: base_info
// (:16,:31) and max_vip_info (:17,:34-53).
func VipRecallDetails(level int64, isVipAward, isChargeAward bool, region int64, playerName string) map[string]any {
	baseInfo := map[string]any{
		"is_vip_award":    flag(isVipAward),
		"is_charge_award": flag(isChargeAward),
		"bind_vip":        level,
	}
	// max_vip_info is the other-server account the player binds. A logical
	// server has no cross-server directory, so the honest projection is no
	// foreign charge; the client then derives the level from the player's own
	// server charge (Activity1159.lua:31-32).
	maxVipInfo := map[string]any{
		"charge":      int64(0),
		"player_info": map[string]any{"region": region, "player_name": playerName},
	}
	return map[string]any{"base_info": baseInfo, "max_vip_info": maxVipInfo}
}

// VipRecallBaseInfo is the claim reply's refreshed base_info. Activity1159.lua
// assigns reply.base_info to its model and updates the gift container (:96-99).
func VipRecallBaseInfo(level int64, isVipAward, isChargeAward bool) map[string]any {
	return map[string]any{
		"is_vip_award":    flag(isVipAward),
		"is_charge_award": flag(isChargeAward),
		"bind_vip":        level,
	}
}

// VipRecallFreeClaimAllowed refuses a repeat binding and a level with no gift.
func VipRecallFreeClaimAllowed(level int64, claimed bool) error {
	if claimed {
		return ErrRefused
	}
	if _, found := RecallRowOfLevel(level); !found {
		return ErrRefused
	}
	return nil
}

// VipRecallPurchaseAllowed applies the paid pack gate: the binding was claimed,
// the pack is not bought yet, and the paid pack is the bound level's own row.
func VipRecallPurchaseAllowed(row RecallRow, level int64, running, bound, purchased bool) error {
	if !running || !bound || purchased {
		return ErrRefused
	}
	if row.Level != level {
		return ErrRefused
	}
	return nil
}

// VipFreeGiftRow is one vip_free_gift.lua row: the VIP level it needs and its
// gift.
type VipFreeGiftRow struct {
	ID     int64
	Vip    int64
	GiftID int64
}

var vipFreeGiftRows = []VipFreeGiftRow{
	{ID: 1, Vip: 1, GiftID: 99002163},
	{ID: 2, Vip: 4, GiftID: 99002164},
	{ID: 3, Vip: 7, GiftID: 99002165},
	{ID: 4, Vip: 9, GiftID: 99002166},
	{ID: 5, Vip: 10, GiftID: 99002167},
	{ID: 6, Vip: 11, GiftID: 99002168},
	{ID: 7, Vip: 12, GiftID: 99002169},
	{ID: 8, Vip: 13, GiftID: 99002170},
	{ID: 9, Vip: 14, GiftID: 99002171},
	{ID: 10, Vip: 15, GiftID: 99002172},
}

// VipFreeGiftRows returns copies of the ten welfare rows.
func VipFreeGiftRows() []VipFreeGiftRow { return append([]VipFreeGiftRow(nil), vipFreeGiftRows...) }

// VipFreeGiftRowOf returns one row by its 1-based client id.
func VipFreeGiftRowOf(id int64) (VipFreeGiftRow, bool) {
	if id < 1 || id > int64(len(vipFreeGiftRows)) {
		return VipFreeGiftRow{}, false
	}
	return vipFreeGiftRows[id-1], true
}

// VipFreeGiftDetails is the MID 229 object Activity1195.lua reads: the per-row
// claim flags (:74-77,107).
func VipFreeGiftDetails(awarded map[int64]bool) map[string]any {
	flags := make([]int64, len(vipFreeGiftRows))
	for index, row := range vipFreeGiftRows {
		flags[index] = flag(awarded[row.ID])
	}
	return map[string]any{"is_awarded": flags}
}

// UnexpandableVipFreeGift reports the welfare row whose gift the deterministic
// grant path refuses: row 4 (VIP 9, gift 99002166) carries five skin fragments,
// and skin_fragment has no settled backend scalar owner yet, so it is kept out
// of the deploy catalogue and refused before a claim reads it.
//
// shortcut: row 4 stays unclaimable until skin_fragment is a settled scalar;
// then drop this predicate and the gift returns to GiftIDs and 1195.json.
func UnexpandableVipFreeGift(giftID int64) bool { return giftID == 99002166 }

// VipFreeGiftClaimAllowed applies Activity1195.lua:101-107: the player reaches
// the row's VIP level and the row is unclaimed.
func VipFreeGiftClaimAllowed(row VipFreeGiftRow, vipLevel int64, awarded bool) error {
	if vipLevel < row.Vip || awarded {
		return ErrRefused
	}
	return nil
}

// GiftIDs lists every gift one activity can grant, for the pinned catalogue
// gate. It is empty for an unknown activity.
func GiftIDs(activityID int64) []int64 {
	switch activityID {
	case KatySouvenirActivityID, LilySouvenirActivityID:
		souvenir, found := SouvenirOf(activityID)
		if !found {
			return nil
		}
		out := append([]int64{souvenir.PurchaseGiftID}, souvenir.LoginGifts...)
		return out
	case ChenshouTravelActivityID:
		out := make([]int64, 0, len(travelRows)+len(travelBonusRows)+1)
		out = append(out, TravelPurchaseGiftID)
		for _, row := range travelRows {
			out = append(out, row.GiftID)
		}
		for _, row := range travelBonusRows {
			out = append(out, row.GiftID)
		}
		return out
	case VipRecallActivityID:
		out := make([]int64, 0, len(recallRows))
		for _, row := range recallRows {
			out = append(out, row.FreeGiftID)
		}
		return out
	case VipFreeGiftActivityID:
		out := make([]int64, 0, len(vipFreeGiftRows))
		for _, row := range vipFreeGiftRows {
			if UnexpandableVipFreeGift(row.GiftID) {
				continue
			}
			out = append(out, row.GiftID)
		}
		return out
	default:
		return nil
	}
}
