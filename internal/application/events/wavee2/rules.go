// Package wavee2 applies Wave E2's recharge and spend reward activities
// (I11A_EVENTS_WAVE_E2_V1): 1022/1208/1035 recharge thresholds and
// 1023/1131/1209/1224/1074 spend thresholds. Every activity projects its
// progress from an existing read (commerceprivilege charge ledger or the i5
// spend ledger) and reserves one player_event_claims row per tier; none keeps a
// state table of its own, so adding them needs no migration.
package wavee2

import (
	"strconv"
	"strings"
)

const (
	// Client activity ids: activity.lua rows 466 (1022), 4351 (1208),
	// 487 (1023), 2734 (1131), 4372 (1209), 4687 (1224), 1537 (1074),
	// 739 (1035).
	Recharge1022ActivityID  int64 = 1022
	Recharge1208ActivityID  int64 = 1208
	Spend1023ActivityID     int64 = 1023
	Spend1131ActivityID     int64 = 1131
	Spend1209ActivityID     int64 = 1209
	SpendItem1224ActivityID int64 = 1224
	Spend1074ActivityID     int64 = 1074
	CumulativeActivityID    int64 = 1035

	// TargetItemID is misc.lua:9376-9377 item_consume_activity_item, the item
	// activity_consume_item.lua counts for 1224.
	TargetItemID int64 = 50001317
	// CumulativeThreshold is the 980-diamond literal Activities.lua:3.
	CumulativeThreshold int64 = 980
	// CumulativeGiftID is activity.lua:739's 1035 gift.
	CumulativeGiftID int64 = 90001067

	KindCharge         = "charge"
	KindSpend          = "spend"
	KindLifetimeCharge = "lifetime_charge"

	// ResourceDiamonds is the i5 spend ledger key of diamond spend. The ledger
	// writes scalar:crystal (i5store.store.go:305,320); the contract's prose
	// "diamond" names the currency, not the stored key.
	ResourceDiamonds = "scalar:crystal"
)

// Tier is one stock row: its 1-based client row id, threshold and gift.
type Tier struct {
	ID        int64
	Threshold int64
	GiftID    int64
}

// Rule is one activity's compiled shape.
type Rule struct {
	ActivityID int64
	Kind       string
	Resource   string
	Tiers      []Tier
}

// Rules are the seven tiered tables plus 1035's single lifetime gift, read
// from the pinned 1.631 client tables.
var rules = []Rule{
	{ActivityID: Recharge1022ActivityID, Kind: KindCharge, Resource: ResourceDiamonds, Tiers: []Tier{
		{1, 6980, 90001027}, {2, 12280, 90001028}, {3, 17980, 90001029}, {4, 21900, 90001030}, {5, 27900, 90001031},
	}},
	{ActivityID: Recharge1208ActivityID, Kind: KindCharge, Resource: ResourceDiamonds, Tiers: []Tier{
		{1, 500, 98791014}, {2, 1000, 98791015}, {3, 2000, 98791016}, {4, 5000, 98791017}, {5, 7000, 98791018},
		{6, 12000, 98791019}, {7, 17000, 98791020}, {8, 20000, 98791021}, {9, 25000, 98791022}, {10, 33000, 98791023},
	}},
	{ActivityID: Spend1023ActivityID, Kind: KindSpend, Resource: ResourceDiamonds, Tiers: []Tier{
		{1, 2000, 90001033}, {2, 5000, 90001034}, {3, 11000, 90001035}, {4, 18000, 90001036}, {5, 24000, 90001037},
	}},
	{ActivityID: Spend1131ActivityID, Kind: KindSpend, Resource: ResourceDiamonds, Tiers: []Tier{
		{1, 500, 98791024}, {2, 1000, 98791025}, {3, 2000, 98791026}, {4, 5000, 98791027}, {5, 10000, 98791028},
		{6, 15000, 98791029}, {7, 20000, 98791030}, {8, 28000, 98791031}, {9, 36000, 98791032}, {10, 44000, 98791033},
	}},
	{ActivityID: Spend1209ActivityID, Kind: KindSpend, Resource: ResourceDiamonds, Tiers: []Tier{
		{1, 500, 98791024}, {2, 1000, 98791025}, {3, 2000, 98791026}, {4, 5000, 98791027}, {5, 10000, 98791028},
		{6, 15000, 98791029}, {7, 20000, 98791030}, {8, 28000, 98791031}, {9, 36000, 98791032}, {10, 44000, 98791033},
	}},
	{ActivityID: SpendItem1224ActivityID, Kind: KindSpend, Resource: "item:" + strconv.FormatInt(TargetItemID, 10), Tiers: []Tier{
		{1, 10, 91203126}, {2, 50, 91203127}, {3, 70, 91203128}, {4, 100, 91203129},
		{5, 120, 91203130}, {6, 200, 91203131}, {7, 350, 91203132},
	}},
	{ActivityID: Spend1074ActivityID, Kind: KindSpend, Resource: ResourceDiamonds, Tiers: []Tier{
		{1, 500, 90001451}, {2, 3000, 90001452}, {3, 5000, 90001453}, {4, 10000, 90001454},
		{5, 18000, 90001455}, {6, 26000, 90001456}, {7, 30000, 99990126},
	}},
	{ActivityID: CumulativeActivityID, Kind: KindLifetimeCharge, Resource: ResourceDiamonds, Tiers: []Tier{
		{1, CumulativeThreshold, CumulativeGiftID},
	}},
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

// TierOf returns one tier by its 1-based row id.
func (r Rule) TierOf(tierID int64) (Tier, bool) {
	if tierID < 1 || tierID > int64(len(r.Tiers)) {
		return Tier{}, false
	}
	return r.Tiers[tierID-1], true
}

// GiftIDs lists every gift one activity can grant.
func (r Rule) GiftIDs() []int64 {
	ids := make([]int64, 0, len(r.Tiers))
	for _, tier := range r.Tiers {
		ids = append(ids, tier.GiftID)
	}
	return ids
}

// Details renders the stock MID 229/234 details object. Charge and spend
// activities read the progress count and the pipe-delimited claim vector the
// windows index; 1035 reads the cumulative charge instead.
func (r Rule) Details(progress int64, claimedTiers []int64) map[string]any {
	claimed := make(map[int64]struct{}, len(claimedTiers))
	for _, tierID := range claimedTiers {
		claimed[tierID] = struct{}{}
	}
	if r.Kind == KindLifetimeCharge {
		_, awarded := claimed[1]
		return map[string]any{
			"charge":     progress,
			"is_awarded": flag(awarded),
			"award_id":   int64(1),
		}
	}
	key := "consume_count"
	if r.Kind == KindCharge {
		key = "charge_count"
	}
	return map[string]any{
		key:          progress,
		"is_awards":  awardsVector(r.Tiers, claimed),
		"is_awarded": flag(len(claimed) > 0),
	}
}

// awardsVector is the "0|1|..." string the windows index 1-based by award_id.
func awardsVector(tiers []Tier, claimed map[int64]struct{}) string {
	parts := make([]string, len(tiers))
	for index, tier := range tiers {
		parts[index] = "0"
		if _, found := claimed[tier.ID]; found {
			parts[index] = "1"
		}
	}
	return strings.Join(parts, "|")
}

func flag(value bool) int64 {
	if value {
		return 1
	}
	return 0
}
