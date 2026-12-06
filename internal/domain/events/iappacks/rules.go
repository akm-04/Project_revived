// Package iappacks applies Wave E4's IAP purchase-pack activities
// (I11A_EVENTS_WAVE_E4_V1 section 1.2) as pure rules: 1115/1176/1191 single
// holiday packs, 1150/1172/1204 month-end row packs and 1233 the selectable
// month gift. The client buys through its store SDK with the activity's own
// charge id, so the MID 229 details object is the only server read these
// activities answer.
package iappacks

import "sort"

const PolicyID = "I11A_EVENTS_WAVE_E4_V1"

// Client activity ids (activity.lua rows 2398, 3679, 3994, 3133, 3595, 4267,
// 4876).
const (
	TimeLimit1115ActivityID  int64 = 1115
	TimeLimit1176ActivityID  int64 = 1176
	TimeLimit1191ActivityID  int64 = 1191
	MonthLimit1150ActivityID int64 = 1150
	MonthLimit1172ActivityID int64 = 1172
	MonthLimit1204ActivityID int64 = 1204
	Select1233ActivityID     int64 = 1233
	// GoogleAd1163ActivityID is the two Google-ad gift bags (Activity1163.lua).
	GoogleAd1163ActivityID int64 = 1163
)

// Kinds are the three window shapes of the family.
const (
	KindSingle = "iap_single" // details.is_can_buy (1115/1176/1191)
	KindRows   = "iap_rows"   // details.base_info.award_ids + buy_times
	KindSelect = "iap_select" // details.buy_id (1233)
	KindCount  = "iap_count"  // details.buy_count (1163)
)

// Pack is one charge id of an activity. Diamond is the gift's crystal scalar,
// the amount the paid-recharge ledger records; the gift expansion no longer
// grants it as a second currency line. VIPExp is the charge row's vip_exp when
// it differs from that diamond (1163's gift bags carry 120/300 vip_exp over
// zero diamonds); zero means the diamond is the VIP progress.
type Pack struct {
	ChargeID int64
	GiftID   int64
	Diamond  int64
	VIPExp   int64
	BuyLimit int64
}

// Rule is one activity's compiled pack table.
type Rule struct {
	ActivityID int64
	Kind       string
	Packs      []Pack
}

var rules = []Rule{
	{ActivityID: TimeLimit1115ActivityID, Kind: KindSingle, Packs: []Pack{{80003001, 90001676, 500, 0, 1}}},
	{ActivityID: TimeLimit1176ActivityID, Kind: KindSingle, Packs: []Pack{{80003002, 99001008, 400, 0, 1}}},
	{ActivityID: TimeLimit1191ActivityID, Kind: KindSingle, Packs: []Pack{{80003003, 99991038, 500, 0, 1}}},
	{ActivityID: MonthLimit1150ActivityID, Kind: KindRows, Packs: []Pack{
		{80005001, 90009601, 50, 0, 1}, {80005002, 90009602, 150, 0, 1},
		{80005003, 90009603, 500, 0, 1}, {80005004, 90009604, 100, 0, 10},
	}},
	{ActivityID: MonthLimit1172ActivityID, Kind: KindRows, Packs: []Pack{
		{80007032, 90003022, 800, 0, 1}, {80007033, 90003023, 200, 0, 20},
	}},
	{ActivityID: MonthLimit1204ActivityID, Kind: KindRows, Packs: []Pack{
		{80007041, 90095001, 200, 0, 1}, {80007042, 90095002, 400, 0, 1}, {80007043, 90095003, 500, 0, 1},
	}},
	{ActivityID: Select1233ActivityID, Kind: KindSelect, Packs: []Pack{
		{81006001, 91199400, 0, 0, 1}, {81006002, 91199401, 0, 0, 1},
	}},
	// 1163's charge ids and gifts come from misc.lua
	// activity_google_ad_charge_id 80007016|80007017 and charge_list.lua rows
	// 80007016/90009801 and 80007017/90009802 with vip_exp 120/300. The gift
	// rows carry no crystal, so the product diamond stays 0, the pack grants
	// its items only, and the charge row's vip_exp is the VIP progress.
	{ActivityID: GoogleAd1163ActivityID, Kind: KindCount, Packs: []Pack{
		{80007016, 90009801, 0, 120, 1}, {80007017, 90009802, 0, 300, 1},
	}},
}

// Rules returns every Wave E4 IAP pack activity in client order.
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

// RuleOfCharge returns the activity that owns one charge id. A charge id
// belongs to exactly one Wave E4 activity.
func RuleOfCharge(chargeID int64) (Rule, Pack, bool) {
	for _, rule := range rules {
		if pack, found := rule.Pack(chargeID); found {
			return rule, pack, true
		}
	}
	return Rule{}, Pack{}, false
}

// Pack returns one pack by charge id.
func (r Rule) Pack(chargeID int64) (Pack, bool) {
	for _, pack := range r.Packs {
		if pack.ChargeID == chargeID {
			return pack, true
		}
	}
	return Pack{}, false
}

// GiftIDs lists every gift one activity can grant, deduplicated and sorted so
// the catalogue gate is deterministic.
func (r Rule) GiftIDs() []int64 {
	seen := make(map[int64]struct{}, len(r.Packs))
	for _, pack := range r.Packs {
		seen[pack.GiftID] = struct{}{}
	}
	out := make([]int64, 0, len(seen))
	for giftID := range seen {
		out = append(out, giftID)
	}
	sort.Slice(out, func(left, right int) bool { return out[left] < out[right] })
	return out
}

// Details renders the stock MID 229/234 details object. counts holds the
// player's purchases per charge id inside the occurrence window.
func (r Rule) Details(counts map[int64]int64) map[string]any {
	switch r.Kind {
	case KindSingle:
		return map[string]any{"is_can_buy": flag(counts[r.Packs[0].ChargeID] <= 0)}
	case KindRows:
		awardIDs := make([]int64, len(r.Packs))
		buyTimes := make([]int64, len(r.Packs))
		for index, pack := range r.Packs {
			awardIDs[index] = pack.ChargeID
			buyTimes[index] = counts[pack.ChargeID]
		}
		return map[string]any{"base_info": map[string]any{"award_ids": awardIDs, "buy_times": buyTimes}}
	case KindSelect:
		for _, pack := range r.Packs {
			if counts[pack.ChargeID] > 0 {
				return map[string]any{"buy_id": pack.ChargeID}
			}
		}
		return map[string]any{"buy_id": int64(0)}
	case KindCount:
		buyCount := make([]int64, len(r.Packs))
		for index, pack := range r.Packs {
			buyCount[index] = counts[pack.ChargeID]
		}
		return map[string]any{"buy_count": buyCount}
	}
	return map[string]any{}
}

// Buyable reports whether one pack still has a purchase left in the
// occurrence. The ledger count wins; a zero-diamond pack leaves no ledger row,
// so a purchase inside the window is passed in as that pack's floor count.
func (r Rule) Buyable(counts map[int64]int64, chargeID int64) bool {
	pack, found := r.Pack(chargeID)
	if !found {
		return false
	}
	if r.Kind == KindSelect {
		for _, candidate := range r.Packs {
			if counts[candidate.ChargeID] > 0 {
				return false
			}
		}
	}
	return counts[chargeID] < pack.BuyLimit
}

func flag(value bool) int64 {
	if value {
		return 1
	}
	return 0
}
