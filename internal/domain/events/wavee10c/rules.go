package wavee10c

import (
	"errors"
	"fmt"
)

var (
	// ErrInvalid is a request or table the rules cannot express.
	ErrInvalid = errors.New("wave e10c: invalid request")
	// ErrRefused is one permanent rule refusal.
	ErrRefused = errors.New("wave e10c: refused")
)

// WeightedIndex picks one zero-based row from rates given a uniform value.
func WeightedIndex(rates []int64, value uint64) (int, error) {
	total := int64(0)
	for _, rate := range rates {
		if rate <= 0 {
			return 0, fmt.Errorf("%w: non-positive weight", ErrInvalid)
		}
		total += rate
	}
	if total <= 0 {
		return 0, fmt.Errorf("%w: empty weight table", ErrInvalid)
	}
	roll := int64(value % uint64(total))
	for index, rate := range rates {
		if roll < rate {
			return index, nil
		}
		roll -= rate
	}
	return len(rates) - 1, nil
}

// PickHero rolls one chest's weighted hero pool with a uniform value.
func PickHero(pool []BoxHero, value uint64) (BoxHero, error) {
	if len(pool) == 0 {
		return BoxHero{}, fmt.Errorf("%w: empty chest", ErrInvalid)
	}
	rates := make([]int64, len(pool))
	for index, hero := range pool {
		if hero.HeroID <= 0 {
			return BoxHero{}, fmt.Errorf("%w: chest row %d", ErrInvalid, hero.HeroID)
		}
		rates[index] = hero.Rate
	}
	index, err := WeightedIndex(rates, value)
	if err != nil {
		return BoxHero{}, err
	}
	return pool[index], nil
}

// MagicCard is the 0..5 bonus number the VIP chests show.
func MagicCard(value uint64) int64 {
	return int64(value % uint64(MagicCardSides))
}

// BonusScrolls is rule 3: the bonus scroll count is 2*(the card number), and
// zero when the card shows zero.
func BonusScrolls(card int64) int64 {
	if card <= 0 {
		return 0
	}
	return 2 * card
}

// ScrollItem is the hero's 契約書 item id.
func ScrollItem(heroID int64) int64 {
	return heroID + ScrollItemOffset
}

// AliceBoxRowOf returns one activity_alice_box.lua tier.
func AliceBoxRowOf(id int64) (AliceBoxRow, bool) {
	for _, row := range AliceBoxRows {
		if row.ID == id {
			return row, true
		}
	}
	return AliceBoxRow{}, false
}

// AliceBoxPoints is today's point balance: one point per recharged diamond in
// the game day, less the cost of every redemption taken today
// (ACTIVITY_ALICE_BOX_RULE).
func AliceBoxPoints(rechargedDiamonds int64, redemptionsByTier map[int64]int64) int64 {
	if rechargedDiamonds < 0 {
		rechargedDiamonds = 0
	}
	points := rechargedDiamonds
	for _, row := range AliceBoxRows {
		consumed := redemptionsByTier[row.ID]
		if consumed > 0 {
			points -= row.Cost * consumed
		}
	}
	if points < 0 {
		return 0
	}
	return points
}

// AliceBoxDetails is the MID 229 object Activity1137.lua reads:
// details.base_info.charge_count (:39) and is_awarded[1..3] (:51,72).
func AliceBoxDetails(points int64, redemptionsByTier map[int64]int64) map[string]any {
	awarded := make([]int64, AliceBoxTierCount)
	for index, row := range AliceBoxRows {
		awarded[index] = redemptionsByTier[row.ID]
	}
	return map[string]any{"base_info": map[string]any{"charge_count": points, "is_awarded": awarded}}
}

// AliceBoxClaimAllowed gates one fresh redemption on its daily limit and the
// remaining points.
func AliceBoxClaimAllowed(row AliceBoxRow, claimedToday, points int64) error {
	if claimedToday >= row.Limit {
		return fmt.Errorf("%w: the daily limit of tier %d is reached", ErrRefused, row.ID)
	}
	if points < row.Cost {
		return fmt.Errorf("%w: tier %d needs %d points, has %d", ErrRefused, row.ID, row.Cost, points)
	}
	return nil
}
