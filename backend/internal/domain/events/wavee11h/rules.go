package wavee11h

import (
	"errors"
	"fmt"

	"gxb.local/backend/v2/internal/domain/events"
)

var (
	// ErrInvalid is a request or table the rules cannot express.
	ErrInvalid = errors.New("wave e11h: invalid request")
	// ErrRefused is one permanent rule refusal.
	ErrRefused = errors.New("wave e11h: refused")
)

// Progress is the pity counter: draws since the last rarity-3 drop or the last
// super-chest claim. A super claim resets the streak to zero (rule 4 of
// SAKURA_WISHES_RULE_TXT and the chest's "20 purchases" gate). Claim tiers are
// the draw ordinal, so the maximum tier of either reset source is the position
// after which the current streak began.
func Progress(draws, lastRareTier, lastSuperTier int64) int64 {
	if draws < 0 {
		draws = 0
	}
	reset := lastRareTier
	if lastSuperTier > reset {
		reset = lastSuperTier
	}
	progress := draws - reset
	if progress < 0 {
		return 0
	}
	return progress
}

// Details is the MID 229/234 object the main window reads: details.extra is
// the pity counter it renders as extra/chest_us_max_num
// (SakuraWishesMainWindow.lua:115, 299-311).
func Details(progress int64) map[string]any {
	return map[string]any{"extra": progress}
}

// Pick chooses one drop from drops weighted by rate, skipping rows the
// player's VIP level cannot receive (activity_chest_us.lua vip_limit). It is
// deterministic for one value, so an exact operation replay rolls the same row.
func Pick(drops []Drop, vip int64, value uint64) (Drop, error) {
	total := int64(0)
	for _, drop := range drops {
		if drop.Rate <= 0 || drop.VIPLimit > vip {
			continue
		}
		total += drop.Rate
	}
	if total <= 0 {
		return Drop{}, fmt.Errorf("%w: no eligible drop for vip %d", ErrRefused, vip)
	}
	roll := int64(value % uint64(total))
	for _, drop := range drops {
		if drop.Rate <= 0 || drop.VIPLimit > vip {
			continue
		}
		if roll < drop.Rate {
			return drop, nil
		}
		roll -= drop.Rate
	}
	return Drop{}, fmt.Errorf("%w: drop walk fell through", ErrInvalid)
}

// Draw rolls count draws, each with its own value source offset.
func Draw(drops []Drop, vip, count int64, draw func(uint64) uint64) ([]Drop, error) {
	if count < 1 || count > 10 {
		return nil, fmt.Errorf("%w: draw count %d", ErrInvalid, count)
	}
	if draw == nil {
		return nil, fmt.Errorf("%w: no draw source", ErrInvalid)
	}
	out := make([]Drop, 0, count)
	for offset := int64(0); offset < count; offset++ {
		drop, err := Pick(drops, vip, draw(uint64(offset)))
		if err != nil {
			return nil, err
		}
		out = append(out, drop)
	}
	return out, nil
}

// SuperDrop picks one rarity-3 row for the shining chest: "1 item from the
// Rate up girls or SX girls" (SAKURA_WISHES_RULE_TXT rule 3).
func SuperDrop(drops []Drop, vip int64, value uint64) (Drop, error) {
	pool := make([]Drop, 0, len(drops))
	for _, drop := range drops {
		if drop.Rarity >= 3 {
			pool = append(pool, drop)
		}
	}
	if len(pool) == 0 {
		return Drop{}, fmt.Errorf("%w: no rarity-3 drop", ErrInvalid)
	}
	return Pick(pool, vip, value)
}

// SuperAllowed gates the shining chest on the pity counter and the VIP level
// the table's rarity-3 rows require.
func SuperAllowed(table Table, vip, progress int64) error {
	if progress < table.PityThreshold {
		return fmt.Errorf("%w: the chest needs %d draws without a rare, has %d", ErrRefused, table.PityThreshold, progress)
	}
	if required := table.SuperVIP(); vip < required {
		return fmt.Errorf("%w: the chest needs vip %d, has %d", ErrRefused, required, vip)
	}
	return nil
}

// Line is the grant line of one drop. A partner row grants the character
// entity (item.lua type -1), every other row its item stack.
func (drop Drop) Line() events.RewardLine {
	if drop.Hero {
		return events.RewardLine{Kind: events.RewardKindHero, ItemID: drop.ItemID, Amount: 1}
	}
	return events.RewardLine{Kind: events.RewardKindItem, ItemID: drop.ItemID, Amount: drop.Amount}
}
