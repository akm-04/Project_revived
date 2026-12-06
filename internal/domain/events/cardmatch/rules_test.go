package cardmatch

import (
	"errors"
	"testing"
)

func fixedDraw(values ...uint64) Draw {
	index := 0
	return func(_ string, _ uint64) uint64 {
		value := values[index%len(values)]
		index++
		return value
	}
}

func TestTablesKeepTheClientCensus(t *testing.T) {
	if err := ValidateTables(); err != nil {
		t.Fatal(err)
	}
	if len(Cards) != 16 || len(Shop) != ShopRows || len(FlipCosts) != BoardSlots {
		t.Fatalf("census cards=%d shop=%d costs=%d", len(Cards), len(Shop), len(FlipCosts))
	}
	special, _ := CardOf(SpecialCardID)
	if special.ItemID != -1 || special.Amount != 0 {
		t.Fatalf("special card = %#v", special)
	}
}

func TestBoardDrawsSixTwoOneDistinctTypes(t *testing.T) {
	board, err := Board(fixedDraw(0))
	if err != nil {
		t.Fatal(err)
	}
	if len(board) != CardKinds {
		t.Fatalf("board = %#v", board)
	}
	seen := map[int64]bool{}
	sets := map[int64]int{}
	for _, id := range board {
		if seen[id] {
			t.Fatalf("duplicate card %d in %#v", id, board)
		}
		seen[id] = true
		card, found := CardOf(id)
		if !found {
			t.Fatalf("unknown card %d", id)
		}
		sets[card.Set]++
	}
	if sets[1] != 6 || sets[2] != 2 || sets[3] != 1 {
		t.Fatalf("set counts = %#v", sets)
	}
}

func TestBoardIsDeterministicForOneOperation(t *testing.T) {
	first, err := Board(fixedDraw(7, 11, 13))
	if err != nil {
		t.Fatal(err)
	}
	second, err := Board(fixedDraw(7, 11, 13))
	if err != nil {
		t.Fatal(err)
	}
	for index := range first {
		if first[index] != second[index] {
			t.Fatalf("board diverged: %#v != %#v", first, second)
		}
	}
	if _, err := Board(nil); !errors.Is(err, ErrInvalid) {
		t.Fatalf("nil draw err = %v", err)
	}
}

func TestFlipCostFollowsTheRevealedCount(t *testing.T) {
	state := NewState()
	draw := fixedDraw(0)
	costs := []int64{}
	for pos := int64(1); pos <= BoardSlots; pos++ {
		result, err := Flip(state, pos, draw)
		if err != nil {
			t.Fatal(err)
		}
		costs = append(costs, result.Cost)
		state = result.State
	}
	want := []int64{0, 0, 0, 200, 0, 300, 0, 350, 0, 400, 0, 450, 0, 460, 0, 480, 0, 500}
	for index := range want {
		if costs[index] != want[index] {
			t.Fatalf("cost[%d] = %d, want %d (all %#v)", index, costs[index], want[index], costs)
		}
	}
}

func TestFirstFlipCreatesTheBoard(t *testing.T) {
	result, err := Flip(NewState(), 1, fixedDraw(0))
	if err != nil {
		t.Fatal(err)
	}
	if len(result.State.Cards) != CardKinds {
		t.Fatalf("board = %#v", result.State.Cards)
	}
	if result.State.Record[0] != result.GetCard || result.State.Revealed() != 1 {
		t.Fatalf("record = %#v get %d", result.State.Record, result.GetCard)
	}
	if result.GetCard != result.State.Cards[0] {
		t.Fatalf("slot 1 shows %d, cards[0] = %d", result.GetCard, result.State.Cards[0])
	}
}

func TestMatchOnThePairedSlotGrantsTheRowItemOnce(t *testing.T) {
	state := NewState()
	state.Cards = []int64{3, 4, 5, 6, 7, 8, 9, 10, 11}
	state.Record[0] = 3
	result, err := Flip(state, 2, fixedDraw(0))
	if err != nil {
		t.Fatal(err)
	}
	if !result.Matched {
		t.Fatal("slot 2 should match slot 1")
	}
	if len(result.Awards) != 1 || result.Awards[0].ItemID != 50001007 || result.Awards[0].Amount != 1 {
		t.Fatalf("awards = %#v", result.Awards)
	}
}

func TestSpecialPairPaysOneScoreAndNoItem(t *testing.T) {
	state := NewState()
	state.Cards = []int64{3, 4, 5, 6, 7, 8, SpecialCardID, 10, 11}
	state.Record[12] = SpecialCardID
	result, err := Flip(state, 14, fixedDraw(0))
	if err != nil {
		t.Fatal(err)
	}
	if !result.Matched || len(result.Awards) != 0 {
		t.Fatalf("special match = %#v", result)
	}
	if result.State.Scores != SpecialScorePerMatch {
		t.Fatalf("scores = %d, want %d", result.State.Scores, SpecialScorePerMatch)
	}
}

func TestFlipRefusesARevealedOrOffBoardSlot(t *testing.T) {
	state := NewState()
	state.Cards = []int64{3, 4, 5, 6, 7, 8, 9, 10, 11}
	state.Record[0] = 3
	if _, err := Flip(state, 1, fixedDraw(0)); !errors.Is(err, ErrRefused) {
		t.Fatalf("revealed slot err = %v", err)
	}
	if _, err := Flip(state, 19, fixedDraw(0)); !errors.Is(err, ErrInvalid) {
		t.Fatalf("slot 19 err = %v", err)
	}
	if _, err := Flip(state, 0, fixedDraw(0)); !errors.Is(err, ErrInvalid) {
		t.Fatalf("slot 0 err = %v", err)
	}
}

func TestResetIsFreeOnlyWithNoOpenCard(t *testing.T) {
	next, cost, err := Reset(NewState(), fixedDraw(0))
	if err != nil {
		t.Fatal(err)
	}
	if cost != 0 || len(next.Cards) != CardKinds || next.Revealed() != 0 {
		t.Fatalf("fresh reset = cost %d cards %d", cost, len(next.Cards))
	}
	state := NewState()
	state.Cards = []int64{3, 4, 5, 6, 7, 8, 9, 10, 11}
	state.Record[0] = 3
	next, cost, err = Reset(state, fixedDraw(0))
	if err != nil {
		t.Fatal(err)
	}
	if cost != ResetCost || next.Revealed() != 0 {
		t.Fatalf("spent reset = cost %d revealed %d", cost, next.Revealed())
	}
}

func TestBuyPricesInScoresAndHonoursEachLimit(t *testing.T) {
	state := NewState()
	state.Scores = 4
	bought, err := Buy(state, 1)
	if err != nil {
		t.Fatal(err)
	}
	if bought.State.Scores != 2 || bought.State.Exchange[0] != 1 {
		t.Fatalf("after buy = %#v", bought.State)
	}
	if len(bought.Awards) != 1 || bought.Awards[0].ItemID != 50001796 {
		t.Fatalf("awards = %#v", bought.Awards)
	}
	if _, err := Buy(bought.State, 1); !errors.Is(err, ErrRefused) {
		t.Fatalf("sold out err = %v", err)
	}
	short, err := Buy(state, 4)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Buy(short.State, 4); err != nil {
		t.Fatalf("second row-4 buy: %v", err)
	}
	if _, err := Buy(state, 0); !errors.Is(err, ErrInvalid) {
		t.Fatalf("row 0 err = %v", err)
	}
	empty := NewState()
	if _, err := Buy(empty, 4); !errors.Is(err, ErrRefused) {
		t.Fatalf("no score err = %v", err)
	}
}

func TestDetailsKeepTheClientTypes(t *testing.T) {
	state := NewState()
	state.Cards = []int64{1, 2, 3, 4, 5, 6, 7, 8, 9}
	state.Scores = 2
	state.Exchange[0] = 1
	object := state.Object()
	if len(object["cards"].([]int64)) != CardKinds || len(object["record"].([]int64)) != BoardSlots {
		t.Fatalf("details = %#v", object)
	}
	if len(object["exchange_times"].([]int64)) != ShopRows || len(object["nums"].([]int64)) != 3 {
		t.Fatalf("details = %#v", object)
	}
	if object["scores"] != int64(2) {
		t.Fatalf("scores = %#v", object["scores"])
	}
}
