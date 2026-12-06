package cardmatch

import (
	"errors"
	"fmt"

	"gxb.local/backend/v2/internal/domain/events"
)

var (
	// ErrInvalid is a request or table the rules cannot express.
	ErrInvalid = errors.New("cardmatch: invalid request")
	// ErrRefused is a permanent rule refusal (revealed slot, spent limit, short score).
	ErrRefused = errors.New("cardmatch: refused")
)

// State is one player's board in one occurrence of event 1161. Cards holds the
// nine distinct card ids of the current board in pair order (slots 2i-1 and
// 2i show Cards[i]) and is empty before the first flip. Record holds the card
// id revealed in each of the 18 slots, or 0.
type State struct {
	Cards    []int64
	Record   [BoardSlots]int64
	Scores   int64
	Exchange []int64
}

// NewState is the empty progress of a player who has not played.
func NewState() State {
	return State{Exchange: make([]int64, ShopRows)}
}

// Normalize fills the fixed-width slices a stored row may omit.
func (s State) Normalize() State {
	if len(s.Exchange) != ShopRows {
		exchange := make([]int64, ShopRows)
		copy(exchange, s.Exchange)
		s.Exchange = exchange
	}
	return s
}

// Revealed counts the board slots flipped in this turn.
func (s State) Revealed() int64 {
	count := int64(0)
	for _, card := range s.Record {
		if card > 0 {
			count++
		}
	}
	return count
}

// Object is the MID 229/234 details object (Activity1161.lua:87-122, :216-238,
// :388-400). nums is the per-pool board census the client stores but does not
// read (Activity1161.lua:395).
func (s State) Object() map[string]any {
	cards := s.Cards
	if cards == nil {
		cards = []int64{}
	}
	record := make([]int64, BoardSlots)
	copy(record, s.Record[:])
	nums := make([]int64, len(PoolCounts))
	copy(nums, PoolCounts[:])
	exchange := s.Exchange
	if len(exchange) != ShopRows {
		exchange = make([]int64, ShopRows)
		copy(exchange, s.Exchange)
	}
	return map[string]any{
		"cards":          cards,
		"record":         record,
		"scores":         s.Scores,
		"nums":           nums,
		"exchange_times": exchange,
	}
}

// Draw supplies retry-stable operation entropy.
type Draw func(label string, ordinal uint64) uint64

// Board builds one legal board: PoolCounts distinct card types per set, then
// a shuffled pair order.
func Board(draw Draw) ([]int64, error) {
	if draw == nil {
		return nil, fmt.Errorf("%w: no draw source", ErrInvalid)
	}
	picked := make([]int64, 0, CardKinds)
	ordinal := uint64(0)
	for set := int64(1); set <= 3; set++ {
		rows := make([]Card, 0, len(Cards))
		for _, card := range Cards {
			if card.Set == set {
				rows = append(rows, card)
			}
		}
		want := int(PoolCounts[set-1])
		if len(rows) < want {
			return nil, fmt.Errorf("%w: pool %d has %d rows", ErrInvalid, set, len(rows))
		}
		for index := 0; index < want; index++ {
			chosen, chosenIndex, err := pickWeighted(rows, draw("cardmatch-pool", ordinal))
			if err != nil {
				return nil, err
			}
			ordinal++
			picked = append(picked, chosen.ID)
			rows = append(rows[:chosenIndex], rows[chosenIndex+1:]...)
		}
	}
	for index := len(picked) - 1; index > 0; index-- {
		swap := int(draw("cardmatch-shuffle", uint64(index)) % uint64(index+1))
		picked[index], picked[swap] = picked[swap], picked[index]
	}
	return picked, nil
}

func pickWeighted(rows []Card, value uint64) (Card, int, error) {
	total := int64(0)
	for _, row := range rows {
		total += row.Rate
	}
	if total <= 0 {
		return Card{}, 0, fmt.Errorf("%w: empty pool", ErrInvalid)
	}
	roll := int64(value % uint64(total))
	for index, row := range rows {
		if roll < row.Rate {
			return row, index, nil
		}
		roll -= row.Rate
	}
	return rows[len(rows)-1], len(rows) - 1, nil
}

// FlipResult is one MID 2581 flip's terminal effects.
type FlipResult struct {
	State   State
	Cost    int64
	GetCard int64
	Matched bool
	Awards  []events.RewardLine
}

// Flip reveals one slot. A board is created lazily on the first flip because
// MID 229 must not write state (Activity1161.lua:216 always flips before any
// MID 2580 call). A completed pair grants the card's item, or one special
// score for the special card.
func Flip(state State, pos int64, draw Draw) (FlipResult, error) {
	if pos < 1 || pos > BoardSlots {
		return FlipResult{}, fmt.Errorf("%w: slot %d", ErrInvalid, pos)
	}
	state = state.Normalize()
	if state.Record[pos-1] != 0 {
		return FlipResult{}, fmt.Errorf("%w: slot %d is already open", ErrRefused, pos)
	}
	if len(state.Cards) != CardKinds {
		board, err := Board(draw)
		if err != nil {
			return FlipResult{}, err
		}
		state.Cards = board
	}
	cost := FlipCosts[state.Revealed()]
	card := state.Cards[(pos-1)/2]
	if _, found := CardOf(card); !found {
		return FlipResult{}, fmt.Errorf("%w: card %d", ErrInvalid, card)
	}
	state.Record[pos-1] = card
	result := FlipResult{State: state, Cost: cost, GetCard: card}
	matched := false
	for index, other := range state.Record {
		if int64(index) != pos-1 && other == card {
			matched = true
			break
		}
	}
	if !matched {
		return result, nil
	}
	result.Matched = true
	row, _ := CardOf(card)
	if row.ItemID <= 0 {
		result.State.Scores += SpecialScorePerMatch
		return result, nil
	}
	result.Awards = []events.RewardLine{{Kind: events.RewardKindItem, ItemID: row.ItemID, Amount: row.Amount}}
	return result, nil
}

// Reset starts a new turn: a fresh board and an empty record, keeping the
// score and exchange history. A turn with no revealed card is free; any other
// turn costs ResetCost diamonds (Activity1161.lua:275-300).
func Reset(state State, draw Draw) (State, int64, error) {
	state = state.Normalize()
	cost := int64(0)
	if state.Revealed() > 0 {
		cost = ResetCost
	}
	board, err := Board(draw)
	if err != nil {
		return State{}, 0, err
	}
	state.Cards = board
	state.Record = [BoardSlots]int64{}
	return state, cost, nil
}

// ShopResult is one MID 231 shop exchange's terminal effects.
type ShopResult struct {
	State  State
	Awards []events.RewardLine
}

// Buy exchanges one shop row for its special-card score price.
func Buy(state State, awardID int64) (ShopResult, error) {
	state = state.Normalize()
	row, found := ShopRowOf(awardID)
	if !found {
		return ShopResult{}, fmt.Errorf("%w: shop row %d", ErrInvalid, awardID)
	}
	if state.Exchange[awardID-1] >= row.Limit {
		return ShopResult{}, fmt.Errorf("%w: shop row %d is sold out", ErrRefused, awardID)
	}
	if state.Scores < row.Price {
		return ShopResult{}, fmt.Errorf("%w: shop row %d needs %d scores", ErrRefused, awardID, row.Price)
	}
	state.Scores -= row.Price
	state.Exchange[awardID-1]++
	return ShopResult{State: state, Awards: []events.RewardLine{{Kind: events.RewardKindItem, ItemID: row.ItemID, Amount: row.Amount}}}, nil
}
