package anniversarygacha

import (
	"errors"
	"testing"
)

func fixedDraw(pattern ...uint64) Draw {
	index := 0
	return func(_ string, _ uint64) uint64 {
		value := pattern[index%len(pattern)]
		index++
		return value
	}
}

func TestPoolsKeepTheClientCensus(t *testing.T) {
	if err := ValidatePools(); err != nil {
		t.Fatal(err)
	}
	normal, guarantee := int64(0), int64(0)
	for _, drop := range NormalPool {
		normal += drop.Rate
	}
	for _, drop := range GuaranteePool {
		guarantee += drop.Rate
	}
	if normal != 10000 {
		t.Fatalf("normal pool weight = %d, want 10000", normal)
	}
	if guarantee != 9000 {
		t.Fatalf("guarantee pool weight = %d, want 9000", guarantee)
	}
	if len(NormalPool)+len(GuaranteePool) != CollectionRows {
		t.Fatalf("pool rows = %d, want %d", len(NormalPool)+len(GuaranteePool), CollectionRows)
	}
	heroes := 0
	for _, drop := range NormalPool {
		if drop.Hero {
			heroes++
		}
	}
	if heroes != 6 {
		t.Fatalf("hero rows = %d, want 6", heroes)
	}
}

func TestRecordInfoWrapsEverySixtyPulls(t *testing.T) {
	cases := []struct{ draws, claimed, cur, record int64 }{
		{0, 0, 0, 0},
		{1, 0, 1, 0},
		{59, 0, 59, 0},
		{60, 0, 0, 1},
		{61, 0, 1, 1},
		{120, 1, 0, 1},
		{120, 2, 0, 0},
		{-3, -1, 0, 0},
	}
	for _, tc := range cases {
		cur, record := RecordInfo(tc.draws, tc.claimed)
		if cur != tc.cur || record != tc.record {
			t.Fatalf("RecordInfo(%d,%d) = (%d,%d), want (%d,%d)", tc.draws, tc.claimed, cur, record, tc.cur, tc.record)
		}
	}
}

func TestCoinsSumTheThreeSourcesAndSpend(t *testing.T) {
	cases := []struct {
		login, medalDays, charge, draws, want int64
	}{
		{0, 0, 0, 0, 0},
		{3, 0, 0, 0, 3},
		{0, 1, 0, 0, 1},
		{0, 2, 0, 0, 2},
		{0, 0, 5, 0, 5},
		{7, 3, 4, 9, 5},
		{1, 0, 0, 5, 0},
		{-1, -1, -1, -1, 0},
	}
	for _, tc := range cases {
		if got := Coins(tc.login, tc.medalDays, tc.charge, tc.draws); got != tc.want {
			t.Fatalf("Coins(%d,%d,%d,%d) = %d, want %d", tc.login, tc.medalDays, tc.charge, tc.draws, got, tc.want)
		}
	}
}

func TestDrawCountUsesTheClientSelectorAndShowsTheRemainder(t *testing.T) {
	if count, err := DrawCount(1, 3); err != nil || count != 1 {
		t.Fatalf("DrawCount(1,3) = %d,%v", count, err)
	}
	if count, err := DrawCount(2, 3); err != nil || count != 3 {
		t.Fatalf("DrawCount(2,3) = %d,%v, want 3", count, err)
	}
	if count, err := DrawCount(2, 12); err != nil || count != 10 {
		t.Fatalf("DrawCount(2,12) = %d,%v, want 10", count, err)
	}
	if _, err := DrawCount(1, 0); !errors.Is(err, ErrRefused) {
		t.Fatalf("DrawCount(1,0) err = %v", err)
	}
	if _, err := DrawCount(0, 5); !errors.Is(err, ErrInvalid) {
		t.Fatalf("DrawCount(0,5) err = %v", err)
	}
}

func TestPullIsDeterministicAndAdvancesThePity(t *testing.T) {
	first, err := Pull(NewState(), 10, fixedDraw(12345))
	if err != nil {
		t.Fatal(err)
	}
	second, err := Pull(NewState(), 10, fixedDraw(12345))
	if err != nil {
		t.Fatal(err)
	}
	if len(first.Awards) != 10 || len(second.Awards) != 10 {
		t.Fatalf("awards = %d/%d", len(first.Awards), len(second.Awards))
	}
	for index := range first.Awards {
		if first.Awards[index] != second.Awards[index] {
			t.Fatalf("draw %d diverged: %#v != %#v", index, first.Awards[index], second.Awards[index])
		}
	}
	if first.State.Draws != 10 {
		t.Fatalf("draws = %d, want 10", first.State.Draws)
	}
	cur, record := RecordInfo(first.State.Draws, first.State.Claimed)
	if cur != 10 || record != 0 {
		t.Fatalf("record = %d/%d", cur, record)
	}
}

func TestPullRejectsAnImpossibleCount(t *testing.T) {
	if _, err := Pull(NewState(), 0, fixedDraw(1)); !errors.Is(err, ErrInvalid) {
		t.Fatalf("zero count err = %v", err)
	}
	if _, err := Pull(NewState(), 11, fixedDraw(1)); !errors.Is(err, ErrInvalid) {
		t.Fatalf("eleven count err = %v", err)
	}
	if _, err := Pull(NewState(), 1, nil); !errors.Is(err, ErrInvalid) {
		t.Fatalf("nil draw err = %v", err)
	}
}

func TestClaimNeedsSixtyPullsAndRollsTheRarePool(t *testing.T) {
	state := State{}
	if _, err := Claim(state, fixedDraw(1)); !errors.Is(err, ErrRefused) {
		t.Fatalf("early claim err = %v", err)
	}
	pulled, err := Pull(state, 10, fixedDraw(1))
	if err != nil {
		t.Fatal(err)
	}
	state = pulled.State
	for state.Draws < 60 {
		pulled, err := Pull(state, 10, fixedDraw(1))
		if err != nil {
			t.Fatal(err)
		}
		state = pulled.State
	}
	claimed, err := Claim(state, fixedDraw(0))
	if err != nil {
		t.Fatal(err)
	}
	if claimed.State.Claimed != 1 {
		t.Fatalf("claimed = %d, want 1", claimed.State.Claimed)
	}
	if len(claimed.Awards) != 1 || claimed.Awards[0].ItemID != 50001570 {
		t.Fatalf("guarantee award = %#v, want the first rare row", claimed.Awards)
	}
	if _, err := Claim(claimed.State, fixedDraw(0)); !errors.Is(err, ErrRefused) {
		t.Fatalf("second claim err = %v", err)
	}
}

func TestGuaranteePoolPicksAllThreeRows(t *testing.T) {
	seen := map[int64]bool{}
	for roll := uint64(0); roll < 9000; roll += 500 {
		drop, err := pick(GuaranteePool, roll)
		if err != nil {
			t.Fatal(err)
		}
		seen[drop.ItemID] = true
	}
	if len(seen) != 3 {
		t.Fatalf("guarantee pool reached %d rows", len(seen))
	}
}

func TestDetailsKeepTheClientTypes(t *testing.T) {
	object := Details{ServerTime: 1700000000, Times: 4, CurNum: 2, Record: 1}.Object()
	if object["server_time"] != int64(1700000000) || object["times"] != int64(4) {
		t.Fatalf("details = %#v", object)
	}
	record, ok := object["record_info"].(map[string]any)
	if !ok || record["cur_num"] != int64(2) || record["record"] != int64(1) {
		t.Fatalf("record_info = %#v", object["record_info"])
	}
}
