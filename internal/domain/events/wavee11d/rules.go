package wavee11d

import (
	"errors"
	"fmt"
)

var (
	// ErrInvalid is a request or table the rules cannot express.
	ErrInvalid = errors.New("wave e11d: invalid request")
	// ErrRefused is one permanent rule refusal.
	ErrRefused = errors.New("wave e11d: refused")
)

const (
	// StatePeriod is the one mutable per-player state row of each activity.
	StatePeriod = "state"
	// DecodeBingoPeriod is the claim period of one bingo reward.
	DecodeBingoPeriod = "bingo"
	// ScratchCoinPeriod is the claim period of one paid lucky-coin purchase.
	ScratchCoinPeriod = "coin"
	// ScratchFreeCoinPeriod is the claim period of the daily free lucky coin;
	// its tier is the game day.
	ScratchFreeCoinPeriod = "freecoin"
	// ScratchAutoPeriod is the claim period of the auto-scratch switch.
	ScratchAutoPeriod = "auto"

	decodePendantCell = 1
	decodeFullCell    = 36
)

// DecodeState is the mutable 1171 board: the point balance, the decoder draws
// already spent and which of the 36 numbers the player has decoded. Earned
// energy is derived from the completed activity_decode_mission rows, so the
// state stores only the spent side and a draw can never be counted twice.
type DecodeState struct {
	Score       int64   `json:"score"`
	SpentEnergy int64   `json:"spent_energy"`
	Numbers     []int64 `json:"numbers"`
}

// NewDecodeState is an untouched 1171 board.
func NewDecodeState() DecodeState {
	return DecodeState{Numbers: make([]int64, DecodeCells)}
}

// Normalize copies the state and repairs a short or absent board.
func (s DecodeState) Normalize() DecodeState {
	numbers := make([]int64, DecodeCells)
	copy(numbers, s.Numbers)
	s.Numbers = numbers
	if s.Score < 0 {
		s.Score = 0
	}
	if s.SpentEnergy < 0 {
		s.SpentEnergy = 0
	}
	return s
}

// DecodeNumberMap overlays the pendant-derived special cells on the stored
// board. Cells 1 and 36 are never picked or rolled; they unlock on their
// distinct-pendant thresholds.
func DecodeNumberMap(state DecodeState, pendantKinds int64) []int64 {
	numbers := make([]int64, DecodeCells)
	copy(numbers, state.Numbers)
	if pendantKinds >= DecodePendantNeed {
		numbers[decodePendantCell-1] = 1
	}
	if pendantKinds >= DecodePendantNeedFull {
		numbers[decodeFullCell-1] = 1
	}
	return numbers
}

// DecodeDetails is the MID 234 object Activity1171.lua reads. owned is the
// player's distinct pendant ids, awarded the bingo reward flags and counts the
// live mission producers. energy is the earned energy minus spent_energy.
func DecodeDetails(state DecodeState, owned []int64, awarded []int64, counts DecodeMissionCounts) map[string]any {
	return map[string]any{
		"num_map":       intList(DecodeNumberMap(state, int64(len(owned)))),
		"score":         state.Score,
		"energy":        DecodeAvailableEnergy(counts, state.SpentEnergy),
		"is_awarded":    intList(flagList(awarded, DecodeRewardRows)),
		"collect_items": stringList(owned),
		"mission_list":  DecodeMissionList(counts),
	}
}

// DecodePick spends DecodePickCost points on an undecoded number 2..35.
func DecodePick(state DecodeState, number int64) (DecodeState, error) {
	next := state.Normalize()
	if number < 2 || number > DecodeCells-1 {
		return next, fmt.Errorf("%w: number %d", ErrInvalid, number)
	}
	if next.Numbers[number-1] != 0 {
		return next, fmt.Errorf("%w: number %d is already decoded", ErrRefused, number)
	}
	if next.Score < DecodePickCost {
		return next, fmt.Errorf("%w: %d points are not enough", ErrRefused, next.Score)
	}
	next.Score -= DecodePickCost
	next.Numbers[number-1] = 1
	return next, nil
}

// DecodeRandom spends one earned decoder and returns the drawn number. The
// caller computes available from the live mission counts inside the same
// transaction, so a draw is refused before it can spend energy not yet earned.
func DecodeRandom(state DecodeState, available int64, value uint64) (DecodeState, int64, error) {
	next := state.Normalize()
	if available < 1 {
		return next, 0, fmt.Errorf("%w: no decoder energy", ErrRefused)
	}
	next.SpentEnergy++
	number := int64(2 + value%uint64(DecodeCells-2))
	if next.Numbers[number-1] != 0 {
		next.Score++
	} else {
		next.Numbers[number-1] = 1
	}
	return next, number, nil
}

// DecodeBuyScore buys one point.
func DecodeBuyScore(state DecodeState) DecodeState {
	next := state.Normalize()
	next.Score++
	return next
}

// DecodeRewardOf returns one activity_decode_reward.lua row.
func DecodeRewardOf(id int64) (DecodeReward, bool) {
	for _, reward := range DecodeRewards {
		if reward.ID == id {
			return reward, true
		}
	}
	return DecodeReward{}, false
}

// DecodeRewardReady reports whether every number of the row is decoded.
func DecodeRewardReady(row DecodeReward, numbers []int64) bool {
	for _, required := range row.Required {
		if required < 1 || required > int64(len(numbers)) || numbers[required-1] == 0 {
			return false
		}
	}
	return true
}

// ScratchState is the mutable 1055 board. Cards are in display order, Revealed
// is card_pos (position or zero) and Steps is scratch_status (the scratch step
// of each original-position card or zero). Cards and their original order are
// the same because the stock client ignores the SHUFFLE reply and keeps the
// arrangement MID 234 served.
type ScratchState struct {
	Washed       bool    `json:"washed"`
	Serial       int64   `json:"serial"`
	GroupID      int64   `json:"group_id"`
	Cards        []int64 `json:"cards"`
	Revealed     []int64 `json:"revealed"`
	Steps        []int64 `json:"steps"`
	ScratchTimes int64   `json:"scratch_times"`
	MoreNum      int64   `json:"more_num"`
	AutoSwitch   int64   `json:"auto_switch"`
}

// NewScratchState is the first, unwashed card group of a player. Only groups
// whose activity_scratch.lua level_limit the player meets are eligible.
func NewScratchState(seed uint64, playerLevel int64) ScratchState {
	group := pickScratchGroup(seed, playerLevel)
	return ScratchState{
		Serial: 1, GroupID: group.ID, Cards: append([]int64(nil), group.Cards[:]...),
		Revealed: make([]int64, ScratchPositions), Steps: make([]int64, ScratchPositions),
	}
}

// Normalize copies the state and repairs a short or absent board.
func (s ScratchState) Normalize() ScratchState {
	next := s
	next.Cards = fit(s.Cards, ScratchPositions)
	next.Revealed = fit(s.Revealed, ScratchPositions)
	next.Steps = fit(s.Steps, ScratchPositions)
	if next.Serial <= 0 {
		next.Serial = 1
	}
	if next.GroupID <= 0 {
		group := pickScratchGroup(uint64(next.Serial), 0)
		next.GroupID = group.ID
		if len(next.Cards) == 0 {
			next.Cards = append([]int64(nil), group.Cards[:]...)
		}
	}
	if next.ScratchTimes < 0 || next.ScratchTimes > ScratchPositions {
		next.ScratchTimes = ScratchPositions
	}
	if next.MoreNum < 0 {
		next.MoreNum = 0
	}
	if next.AutoSwitch != 1 {
		next.AutoSwitch = 0
	}
	return next
}

func fit(values []int64, size int) []int64 {
	out := make([]int64, size)
	copy(out, values)
	return out
}

// ScratchGroupOf returns one activity_scratch.lua row.
func ScratchGroupOf(id int64) (ScratchGroup, bool) {
	for _, group := range ScratchGroups {
		if group.ID == id {
			return group, true
		}
	}
	return ScratchGroup{}, false
}

// ScratchCardOf returns one activity_scratch_card.lua row.
func ScratchCardOf(id int64) (ScratchCard, bool) {
	for _, card := range ScratchCards {
		if card.ID == id {
			return card, true
		}
	}
	return ScratchCard{}, false
}

// LuckyCoinOptionOf returns one activity_scratch_luckycoin.lua row.
func LuckyCoinOptionOf(id int64) (LuckyCoinOption, bool) {
	for _, option := range LuckyCoinOptions {
		if option.ID == id {
			return option, true
		}
	}
	return LuckyCoinOption{}, false
}

// pickScratchGroup picks an eligible card group by its table weight. A group
// whose level_limit is above the player's authoritative level is never rolled.
func pickScratchGroup(seed uint64, playerLevel int64) ScratchGroup {
	eligible := make([]ScratchGroup, 0, len(ScratchGroups))
	for _, group := range ScratchGroups {
		if group.LevelLimit <= playerLevel {
			eligible = append(eligible, group)
		}
	}
	if len(eligible) == 0 {
		return ScratchGroups[0]
	}
	weights := make([]int64, len(eligible))
	for index, group := range eligible {
		weights[index] = group.Weight
	}
	index, err := WeightedIndex(weights, seed)
	if err != nil {
		return eligible[0]
	}
	return eligible[index]
}

// ScratchChangeGroup opens the next card group. It never touches the previous
// group's scratch claims because their period carries its serial.
func ScratchChangeGroup(state ScratchState, seed uint64, playerLevel int64) ScratchState {
	next := state.Normalize()
	group := pickScratchGroup(seed, playerLevel)
	next.Serial++
	next.GroupID = group.ID
	next.Cards = append([]int64(nil), group.Cards[:]...)
	next.Revealed = make([]int64, ScratchPositions)
	next.Steps = make([]int64, ScratchPositions)
	next.ScratchTimes = 0
	next.MoreNum = 0
	next.Washed = true
	return next
}

// ScratchWashed marks the first shuffle.
func ScratchWashed(state ScratchState) ScratchState {
	next := state.Normalize()
	next.Washed = true
	return next
}

// ScratchCost is the lucky-coin price of the next scratch of the current group.
func ScratchCost(times int64) (int64, error) {
	if times < 0 || times >= ScratchPositions {
		return 0, fmt.Errorf("%w: scratch %d", ErrInvalid, times)
	}
	return ScratchCosts[times], nil
}

// ScratchReveal reveals one card and returns the card, the reward multiplier
// the scratch pays and the pending multiplier after it.
func ScratchReveal(state ScratchState, position int64) (ScratchState, ScratchCard, int64, error) {
	next := state.Normalize()
	if !next.Washed {
		return next, ScratchCard{}, 0, fmt.Errorf("%w: the cards are not dealt", ErrRefused)
	}
	if position < 1 || position > ScratchPositions {
		return next, ScratchCard{}, 0, fmt.Errorf("%w: position %d", ErrInvalid, position)
	}
	if next.Revealed[position-1] != 0 {
		return next, ScratchCard{}, 0, fmt.Errorf("%w: position %d is already scratched", ErrRefused, position)
	}
	if next.ScratchTimes >= ScratchPositions {
		return next, ScratchCard{}, 0, fmt.Errorf("%w: the card group is complete", ErrRefused)
	}
	card, found := ScratchCardOf(next.Cards[position-1])
	if !found {
		return next, ScratchCard{}, 0, fmt.Errorf("%w: card %d", ErrInvalid, next.Cards[position-1])
	}
	payout := int64(0)
	if card.More > 1 {
		next.MoreNum = card.More
	} else {
		payout = next.MoreNum
		if payout < 1 {
			payout = 1
		}
		next.MoreNum = 0
	}
	next.ScratchTimes++
	next.Revealed[position-1] = position
	next.Steps[position-1] = next.ScratchTimes
	return next, card, payout, nil
}

// ScratchDetails is the MID 234 object Activity1055.lua reads.
func ScratchDetails(state ScratchState, freeCoin bool) map[string]any {
	next := state.Normalize()
	hasFreeCoin := int64(0)
	if freeCoin {
		hasFreeCoin = 1
	}
	return map[string]any{
		"is_wash":          boolFlag(next.Washed),
		"free_times":       int64(0),
		"auto_switch":      next.AutoSwitch,
		"rand_card_group":  intList(next.Cards),
		"card_group":       intList(next.Cards),
		"card_pos":         intList(next.Revealed),
		"scratch_status":   intList(next.Steps),
		"scratch_times":    next.ScratchTimes,
		"more_num":         next.MoreNum,
		"is_has_free_coin": hasFreeCoin,
	}
}

// ScratchClaimPeriod is the claim-ledger period of one card group.
func ScratchClaimPeriod(serial int64) string {
	return fmt.Sprintf("%s%d", ScratchClaimPeriodPrefix, serial)
}

// ScratchGiftIDs lists every card gift the catalogue gate must expand.
func ScratchGiftIDs() []int64 {
	seen := make(map[int64]struct{}, len(ScratchCards))
	out := make([]int64, 0, len(ScratchCards))
	for _, card := range ScratchCards {
		if card.GiftID <= 0 {
			continue
		}
		if _, duplicate := seen[card.GiftID]; duplicate {
			continue
		}
		seen[card.GiftID] = struct{}{}
		out = append(out, card.GiftID)
	}
	return out
}

// WeightedIndex picks one zero-based row from rates given a uniform value.
func WeightedIndex(rates []int64, value uint64) (int, error) {
	total := int64(0)
	for _, rate := range rates {
		if rate < 0 {
			return 0, fmt.Errorf("%w: negative weight", ErrInvalid)
		}
		total += rate
	}
	if total <= 0 {
		return 0, fmt.Errorf("%w: empty weight table", ErrInvalid)
	}
	roll := int64(value % uint64(total))
	for index, rate := range rates {
		if rate == 0 {
			continue
		}
		if roll < rate {
			return index, nil
		}
		roll -= rate
	}
	return len(rates) - 1, nil
}

func intList(values []int64) []any {
	out := make([]any, len(values))
	for index, value := range values {
		out[index] = value
	}
	return out
}

func stringList(values []int64) []any {
	out := make([]any, len(values))
	for index, value := range values {
		out[index] = fmt.Sprintf("%d", value)
	}
	return out
}

func flagList(values []int64, size int) []int64 {
	flags := make([]int64, size)
	copy(flags, values)
	for index := range flags {
		if flags[index] > 0 {
			flags[index] = 1
		}
	}
	return flags
}

func boolFlag(value bool) int64 {
	if value {
		return 1
	}
	return 0
}
