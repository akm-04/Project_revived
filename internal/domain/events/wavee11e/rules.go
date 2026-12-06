package wavee11e

import (
	"errors"
	"fmt"
)

var (
	// ErrInvalid is a request or table the rules cannot express.
	ErrInvalid = errors.New("wave e11e: invalid request")
	// ErrRefused is one permanent rule refusal.
	ErrRefused = errors.New("wave e11e: refused")
)

// IsHero reports the 10xxxxxx hero ids: the content catalogue resolves them as
// hero acquisitions and every other id as a stack item or scalar.
func IsHero(itemID int64) bool { return itemID >= 10000000 && itemID < 20000000 }

// StarFloorOf returns one activity_star_exploration.lua row by floor.
func StarFloorOf(floor int64) (StarFloor, bool) {
	for _, row := range StarFloors {
		if row.Floor == floor {
			return row, true
		}
	}
	return StarFloor{}, false
}

// StarItemOf returns one activity_star_exploration_item.lua row by id.
func StarItemOf(id int64) (StarItem, bool) {
	for _, row := range StarItems {
		if row.ID == id {
			return row, true
		}
	}
	return StarItem{}, false
}

// StarShopOf returns one activity_star_exploration_shop.lua row by id.
func StarShopOf(id int64) (StarShop, bool) {
	for _, row := range StarShops {
		if row.ID == id {
			return row, true
		}
	}
	return StarShop{}, false
}

// StarOutcome is one cell roll. Exactly one of Exit, Special and Normal is set;
// a cell that matches none of them is empty.
type StarOutcome struct {
	Exit    bool
	Special int
	Normal  bool
}

// StarRoll rolls one cell against the floor row. The stock columns are
// independent weights out of 10000: exit_rate, the special_rate columns, then
// normal_rate; a value past every column is an empty cell. UNKNOWN: the client
// never shows the roll, so this order is the reading of the four columns.
func StarRoll(floor StarFloor, value uint64) StarOutcome {
	roll := int64(value % uint64(StarTreasureRateBase))
	if roll < floor.ExitRate {
		return StarOutcome{Exit: true}
	}
	roll -= floor.ExitRate
	for index, special := range floor.Specials {
		if roll < special.Rate {
			return StarOutcome{Special: index + 1}
		}
		roll -= special.Rate
	}
	if roll < floor.NormalRate {
		return StarOutcome{Normal: true}
	}
	return StarOutcome{}
}

// StarLocation maps a 1-based cell location to its row and column (1-based).
func StarLocation(location int64) (row, column int64, err error) {
	if location < 1 || location > StarTreasureCells {
		return 0, 0, fmt.Errorf("%w: location %d", ErrInvalid, location)
	}
	return (location-1)/StarTreasureColumns + 1, (location-1)%StarTreasureColumns + 1, nil
}

// StarArea lists the cells one tool type explores, starting at location.
// Type 1 is the shop's Magnifier (one cell); type 2 is the five-cell cross the
// shop description of the second row names (StarTreasureShopWindow.lua:22-31).
// UNKNOWN: types 3 and 4 (50001157, 50001158) are not sold by the shop and no
// stock table says which cells they reveal, so they are refused, not guessed.
func StarArea(itemType, location int64) ([]int64, error) {
	row, column, err := StarLocation(location)
	if err != nil {
		return nil, err
	}
	switch itemType {
	case 1:
		return []int64{location}, nil
	case 2:
		return starCellsWithin([][2]int64{{0, 0}, {-1, 0}, {1, 0}, {0, -1}, {0, 1}}, row, column), nil
	default:
		return nil, fmt.Errorf("%w: tool type %d", ErrRefused, itemType)
	}
}

func starCellsWithin(offsets [][2]int64, row, column int64) []int64 {
	cells := make([]int64, 0, len(offsets))
	for _, offset := range offsets {
		targetRow, targetColumn := row+offset[0], column+offset[1]
		if targetRow < 1 || targetRow > StarTreasureRows || targetColumn < 1 || targetColumn > StarTreasureColumns {
			continue
		}
		cells = append(cells, (targetRow-1)*StarTreasureColumns+targetColumn)
	}
	return cells
}

// StarNormalPool and StarSuperPool return the summon dropbox of a floor.
// summon.lua rows 17/18/19 name floor bands 1-3, 4-6 and 7-9.
func StarNormalPool(floor int64) []StarDrop {
	switch {
	case floor <= 3:
		return StarNormalDrops1
	case floor <= 6:
		return StarNormalDrops2
	case floor <= 9:
		return StarNormalDrops3
	default:
		return nil
	}
}

// StarSuperPool is the super dropbox of the same summon row.
func StarSuperPool(floor int64) []StarDrop {
	switch {
	case floor <= 3:
		return StarSuperDrops1
	case floor <= 6:
		return StarSuperDrops2
	case floor <= 9:
		return StarSuperDrops3
	default:
		return nil
	}
}

// StarDrawDrop picks one weighted row of a dropbox.
func StarDrawDrop(pool []StarDrop, value uint64) (StarDrop, error) {
	total := int64(0)
	for _, drop := range pool {
		if drop.Rate < 0 {
			return StarDrop{}, fmt.Errorf("%w: negative drop rate", ErrInvalid)
		}
		total += drop.Rate
	}
	if total <= 0 {
		return StarDrop{}, fmt.Errorf("%w: empty dropbox", ErrInvalid)
	}
	roll := int64(value % uint64(total))
	for _, drop := range pool {
		if roll < drop.Rate {
			return drop, nil
		}
		roll -= drop.Rate
	}
	return pool[len(pool)-1], nil
}

// StarSuperChance is the super summon chance out of 10000 for a pity counter.
// summon.lua rate_bottom is 0 and rate_step is 76.
// UNKNOWN: the exact reset condition is not shown by the client; the counter
// resets when the super pool wins.
func StarSuperChance(pity int64) int64 {
	if pity <= 0 {
		return 0
	}
	chance := pity * StarTreasureSummonStep
	if chance > StarTreasureRateBase {
		return StarTreasureRateBase
	}
	return chance
}

// StarNextFloor advances one floor and keeps the historical maximum.
func StarNextFloor(current, maximum int64) (int64, int64, error) {
	if current < 1 || current >= StarTreasureMaxFloor || maximum < current || maximum > StarTreasureMaxFloor {
		return 0, 0, fmt.Errorf("%w: floor %d of %d", ErrRefused, current, StarTreasureMaxFloor)
	}
	next := current + 1
	if next > maximum {
		maximum = next
	}
	return next, maximum, nil
}

// StickStatus is the board status of one cell: 0 open, 1 blessed, 2 banned.
type StickStatus map[int64]int

// StickNormal lists the open cell ids in ascending order.
func StickNormal(statuses StickStatus) []int64 {
	out := make([]int64, 0, len(Stickers))
	for _, sticker := range Stickers {
		if statuses[sticker.ID] == StickStatusOpen {
			out = append(out, sticker.ID)
		}
	}
	return out
}

// StickChoose picks count distinct open cells, weighted by the sticker rate, in
// deterministic stream order. UNKNOWN: the client only shows the returned
// sticker_idx, so the rate column is the reading of which cell the server rolls.
func StickChoose(open []int64, values []uint64, count int) ([]int64, error) {
	if count < 1 || int64(count) > StickMaxSticks || count > len(open) {
		return nil, fmt.Errorf("%w: pick %d of %d", ErrRefused, count, len(open))
	}
	if len(values) < count {
		return nil, fmt.Errorf("%w: not enough entropy", ErrInvalid)
	}
	remaining := append([]int64(nil), open...)
	picked := make([]int64, 0, count)
	for index := 0; index < count; index++ {
		total := int64(0)
		for _, id := range remaining {
			sticker, _ := StickAward(id)
			total += sticker.Weight
		}
		if total <= 0 {
			return nil, fmt.Errorf("%w: empty weight", ErrInvalid)
		}
		roll := int64(values[index] % uint64(total))
		chosen := 0
		for position, id := range remaining {
			sticker, _ := StickAward(id)
			chosen = position
			if roll < sticker.Weight {
				break
			}
			roll -= sticker.Weight
		}
		picked = append(picked, remaining[chosen])
		remaining = append(remaining[:chosen], remaining[chosen+1:]...)
	}
	return picked, nil
}

// StickAward returns one sticker row by id.
func StickAward(id int64) (Sticker, bool) {
	for _, sticker := range Stickers {
		if sticker.ID == id {
			return sticker, true
		}
	}
	return Sticker{}, false
}

// StickShopOf returns one activity_sticker_shop.lua row by id.
func StickShopOf(id int64) (StickerShop, bool) {
	for _, row := range StickerShops {
		if row.ID == id {
			return row, true
		}
	}
	return StickerShop{}, false
}

// StickFu applies times sticks to the fu counter and returns the new counter
// and the ban talismans earned (one per activity_sticker_ban_count sticks).
func StickFu(fu, times int64) (int64, int64) {
	if times < 0 {
		return fu, 0
	}
	total := fu + times
	return total % StickBanCount, total / StickBanCount
}

// StickPoints sums the point value of the picked stickers.
func StickPoints(ids []int64) int64 {
	total := int64(0)
	for _, id := range ids {
		if sticker, found := StickAward(id); found {
			total += sticker.Point
		}
	}
	return total
}

// StickPurchaseAllowed gates one shop row on its buy limit and the balance.
func StickPurchaseAllowed(row StickerShop, bought, balance int64) error {
	if balance < row.Point {
		return fmt.Errorf("%w: %d points for row %d", ErrRefused, row.Point, row.ID)
	}
	if row.BuyLimit >= 0 && bought >= row.BuyLimit {
		return fmt.Errorf("%w: row %d reached its limit of %d", ErrRefused, row.ID, row.BuyLimit)
	}
	return nil
}

// StickResetCharged applies one reset to the free counter: true while a free
// reset remains, false when the crystal cost applies.
func StickResetCharged(freeTimes int64) (int64, bool) {
	if freeTimes > 0 {
		return freeTimes - 1, false
	}
	return 0, true
}
