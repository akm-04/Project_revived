// Package wavee8i1a continuation: the rule functions of the six windows. See
// tables.go for the client reads this package answers.
package wavee8i1a

import (
	"errors"
	"fmt"
	"strings"
)

var (
	// ErrInvalid is a facts set, row or activity id the rules cannot express.
	ErrInvalid = errors.New("wavee8i1a invalid")
	// ErrRefused is a claim the activity's own rules reject.
	ErrRefused = errors.New("wavee8i1a refused")
)

// Facts are the counters one read produced. Every counter is an existing owner
// read: the commerceprivilege charge ledger, the shared claim ledger, the i5
// spend ledger or the privilege root. No window keeps state of its own.
type Facts struct {
	// PlayerCount is 1024's distinct charged players on the logical server.
	PlayerCount int64
	// PlayerCharged is 1024's is_charged: the player has a paid row in the
	// window.
	PlayerCharged bool
	// VIPLevel is the player's current VIP (SelfPlayer.lua:186 player.vip).
	VIPLevel int64
	// DayCount is 1040's 1-based event day, clamped to the seven table rows.
	DayCount int64
	// ChargeCount is 1040's charge in the current game day and 1143's charge
	// over the whole occurrence.
	ChargeCount int64
	// AwardCount is 1040's number of packs spent in the occurrence.
	AwardCount int64
	// DayAwarded marks the 1040 days that took at least one award.
	DayAwarded []bool
	// LifetimeCharge is the player's canonical lifetime qualifying charge,
	// the player.charge 1108 and 1130 compare against their price.
	LifetimeCharge int64
	// ServerDiscountPoints is 1130's server discount in basis points from the
	// latest prior 1129 occurrence, 10000 when none ran.
	ServerDiscountPoints int64
	// Claimed is the permanent claim rows of the activity.
	Claimed []int64
}

// Details is the MID 229 object of one window.
func Details(activityID int64, facts Facts) (map[string]any, error) {
	switch activityID {
	case ServerChargeActivityID:
		// Activity1024.lua:47 reads details.player_num, :66/:93 splits
		// details.is_awards by "|" and :97 gates on details.is_charged.
		return map[string]any{
			"player_num": facts.PlayerCount,
			"is_awards":  awardsVector(int64(len(serverChargeRows)), facts.Claimed),
			"is_charged": flag(facts.PlayerCharged),
		}, nil
	case HeroSellingActivityID:
		// Activity1040.lua:199 reads details.day_count, :116 charge_count,
		// :235 award_count and :225 the is_awards vector; :116 also assigns
		// details.ids.
		return map[string]any{
			"day_count":    facts.DayCount,
			"charge_count": facts.ChargeCount,
			"award_count":  facts.AwardCount,
			"is_awards":    dayAwardsVector(facts.DayAwarded),
			"ids":          []int64{},
		}, nil
	case SkinChargeActivityID:
		// Activity1108.lua:157 reads details.charge and :205 is_awarded.
		return map[string]any{
			"charge":     facts.LifetimeCharge,
			"is_awarded": flag(hasClaim(facts.Claimed, ClaimRowID)),
		}, nil
	case SkinDiscountActivityID:
		// Activity1130.lua:158 reads details.charge, :170-171 discounts[1]
		// (personal) and discounts[2] (server) and :210 is_awarded.
		return map[string]any{
			"charge":     facts.LifetimeCharge,
			"discounts":  []float64{fraction(noDiscountBasisPoints), fraction(facts.ServerDiscountPoints)},
			"is_awarded": flag(hasClaim(facts.Claimed, ClaimRowID)),
		}, nil
	case MoegirlsGiftActivityID:
		// Activity1133.lua:61 loops #details.is_awarded and :116 indexes it per
		// row, so the field is a JSON array of one cell per gift.
		return map[string]any{"is_awarded": moegirlsAwards(facts.Claimed)}, nil
	case GoddessBlessingActivityID:
		// Activity1143.lua:31-36 reads details.base_info.charge_count,
		// return_count and rebate_rate.
		return map[string]any{"base_info": GoddessBaseInfo(facts.ChargeCount)}, nil
	default:
		return nil, fmt.Errorf("%w: activity %d", ErrInvalid, activityID)
	}
}

// BaseInfo is the refreshed block a claim reply carries. Only 1143's window
// renders base_info; 1024, 1108, 1130 and 1133 update their details from the
// local state they already hold, so they return none.
func BaseInfo(activityID int64, facts Facts) (map[string]any, bool) {
	if activityID != GoddessBlessingActivityID {
		return nil, false
	}
	return GoddessBaseInfo(facts.ChargeCount), true
}

// GoddessRebate is the diamond rebate 1143 pays on the charge made during the
// event. The rate is capped at 100%, so the rebate never exceeds the charge.
func GoddessRebate(charge int64) int64 {
	if charge <= 0 {
		return 0
	}
	rebate := charge * GoddessRebateRate / noDiscountBasisPoints
	if rebate > charge {
		return charge
	}
	return rebate
}

// GoddessBaseInfo is 1143's whole details object: the charge made during the
// event and the rebate it earns at GoddessRebateRate.
func GoddessBaseInfo(charge int64) map[string]any {
	return map[string]any{
		"charge_count": charge,
		"return_count": GoddessRebate(charge),
		"rebate_rate":  GoddessRebateRate,
	}
}

// Eligible is the fresh-claim gate of one MID 231 window. The shared claim
// ledger owns "already claimed", so this gate only proves the row and its
// conditions.
func Eligible(activityID, awardID int64, facts Facts) error {
	switch activityID {
	case ServerChargeActivityID:
		row, found := ServerChargeRowOf(awardID)
		if !found {
			return fmt.Errorf("%w: server charge row %d", ErrInvalid, awardID)
		}
		if !facts.PlayerCharged {
			return fmt.Errorf("%w: the player has not recharged in the window", ErrRefused)
		}
		if facts.PlayerCount < row.Players {
			return fmt.Errorf("%w: row %d needs %d charged players, has %d", ErrRefused, row.ID, row.Players, facts.PlayerCount)
		}
		if facts.VIPLevel < row.VIP {
			return fmt.Errorf("%w: row %d needs VIP %d, has %d", ErrRefused, row.ID, row.VIP, facts.VIPLevel)
		}
		return nil
	case SkinChargeActivityID:
		if awardID != ClaimRowID {
			return fmt.Errorf("%w: award %d", ErrInvalid, awardID)
		}
		if facts.LifetimeCharge < SkinChargePrice {
			return fmt.Errorf("%w: the skin needs %d charged diamonds", ErrRefused, SkinChargePrice)
		}
		return nil
	case SkinDiscountActivityID:
		if awardID != ClaimRowID {
			return fmt.Errorf("%w: award %d", ErrInvalid, awardID)
		}
		if need := NeedChargeCount(facts.ServerDiscountPoints); facts.LifetimeCharge < need {
			return fmt.Errorf("%w: the skin needs %d charged diamonds", ErrRefused, need)
		}
		return nil
	case MoegirlsGiftActivityID:
		if _, found := MoegirlsGiftOf(awardID); !found {
			return fmt.Errorf("%w: gift %d", ErrInvalid, awardID)
		}
		return nil
	default:
		return fmt.Errorf("%w: activity %d has no claim", ErrInvalid, activityID)
	}
}

// ServerDiscountPoints is the discount ladder 1129 reaches with the server's
// charge: the highest tier whose server_charge the total met, 10000 (no
// discount) below the first.
func ServerDiscountPoints(serverCharge int64) int64 {
	points := noDiscountBasisPoints
	for _, tier := range discountTiers {
		if serverCharge < tier.ServerCharge {
			break
		}
		points = tier.BasisPoints
	}
	return points
}

// NeedChargeCount is the diamonds 1130 needs: the client's
// ceil(personal * server * price) at Activity1130.lua:181, computed in integers.
func NeedChargeCount(serverDiscountPoints int64) int64 {
	if serverDiscountPoints <= 0 {
		serverDiscountPoints = noDiscountBasisPoints
	}
	product := SkinDiscountPrice * noDiscountBasisPoints * serverDiscountPoints
	divisor := noDiscountBasisPoints * noDiscountBasisPoints
	return (product + divisor - 1) / divisor
}

// fraction is one basis-point value as the client's Lua number.
func fraction(points int64) float64 {
	return float64(points) / float64(noDiscountBasisPoints)
}

// awardsVector is 1024's "0|1|..." string, indexed 1-based by award id.
func awardsVector(count int64, claimed []int64) string {
	if count <= 0 {
		return ""
	}
	parts := make([]string, count)
	for id := int64(1); id <= count; id++ {
		parts[id-1] = "0"
		if hasClaim(claimed, id) {
			parts[id-1] = "1"
		}
	}
	return strings.Join(parts, "|")
}

// dayAwardsVector is 1040's per-day vector: one cell per activity_herosell.lua
// row, set when that game day took at least one award.
func dayAwardsVector(awarded []bool) string {
	parts := make([]string, HeroSellingDays)
	for index := range parts {
		parts[index] = "0"
		if index < len(awarded) && awarded[index] {
			parts[index] = "1"
		}
	}
	return strings.Join(parts, "|")
}

// moegirlsAwards is 1133's JSON array of one 0/1 cell per gift row.
func moegirlsAwards(claimed []int64) []int64 {
	cells := make([]int64, len(moegirlsGifts))
	for index := range cells {
		if hasClaim(claimed, int64(index+1)) {
			cells[index] = 1
		}
	}
	return cells
}

func hasClaim(claimed []int64, tier int64) bool {
	for _, value := range claimed {
		if value == tier {
			return true
		}
	}
	return false
}

func flag(value bool) int64 {
	if value {
		return 1
	}
	return 0
}
