package wavee10b

import (
	"errors"
	"reflect"
	"testing"
)

func TestSakuraBoardTranscription(t *testing.T) {
	cells := SakuraCells()
	if len(cells) != int(SakuraBoardSize) {
		t.Fatalf("board cells = %d", len(cells))
	}
	for index, cell := range cells {
		if cell.Index != int64(index+1) || cell.Weight <= 0 {
			t.Fatalf("cell %d = %+v", index+1, cell)
		}
	}
	if gift, ok := SakuraCellGift(2); !ok || gift != 90007015 {
		t.Fatalf("cell 2 gift = %d %v", gift, ok)
	}
	if _, ok := SakuraCellGift(SakuraUnknownCellIndex); ok {
		t.Fatal("cell 17 must stay unserved: gift.lua 90007022 carries a corrupt summon_id")
	}
	if _, ok := SakuraCellGift(1); ok {
		t.Fatal("extra-time cell 1 must not grant a gift")
	}
	if got := len(SakuraGiftIDs()); got != 21 {
		t.Fatalf("servable board gift ids = %d, want 21", got)
	}
	if lap, ok := SakuraLapGift(7); !ok || lap != 99990002 {
		t.Fatalf("lap 7 gift = %d %v", lap, ok)
	}
	if _, ok := SakuraLapGift(8); ok {
		t.Fatal("lap 8 must have no gift")
	}
}

func TestSakuraProgressReconstructsStoredRolls(t *testing.T) {
	rolls := []SakuraRoll{
		{Tier: 8, Period: SakuraRollPeriod(1)},
		{Tier: 19, Period: SakuraRollPeriod(2)},
		{Tier: 3, Period: SakuraRollPeriod(3)},
	}
	progress, err := SakuraProgressOf(2, rolls)
	if err != nil {
		t.Fatal(err)
	}
	if progress.TotalSteps != 28 || progress.CurrentIndex != 3 || progress.Rounds != 1 {
		t.Fatalf("progress = %+v", progress)
	}
	// Two granted rolls plus the extra-time cell 19, minus three rolls used.
	if progress.Times != 0 {
		t.Fatalf("times = %d, want 0", progress.Times)
	}
}

func TestSakuraRollsOfRejectsDuplicateOrdinals(t *testing.T) {
	_, err := SakuraRollsOf([]Record{
		{Tier: 2, Period: SakuraRollPeriod(1)},
		{Tier: 3, Period: SakuraRollPeriod(1)},
	})
	if !errors.Is(err, ErrInvalid) {
		t.Fatalf("duplicate ordinal err = %v", err)
	}
}

func TestSakuraOffsetIsNeverZero(t *testing.T) {
	offset, err := SakuraOffset(5, 5)
	if err != nil || offset != SakuraBoardSize {
		t.Fatalf("same-cell offset = %d %v", offset, err)
	}
	offset, err = SakuraOffset(26, 1)
	if err != nil || offset != 1 {
		t.Fatalf("wrap offset = %d %v", offset, err)
	}
}

func TestSakuraDrawIsWeightedAndDeterministic(t *testing.T) {
	seed := [32]byte{0, 0, 0, 0, 0, 0, 0, 0, 1}
	first, err := SakuraDraw(seed, SakuraCells())
	if err != nil {
		t.Fatal(err)
	}
	second, err := SakuraDraw(seed, SakuraCells())
	if err != nil {
		t.Fatal(err)
	}
	if first != second || first < 1 || first > SakuraBoardSize {
		t.Fatalf("draw = %d then %d", first, second)
	}
	if _, err := SakuraDraw([32]byte{}, []SakuraCell{{Index: 1}}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("zero-weight draw err = %v", err)
	}
}

func TestJuniorDateSteps(t *testing.T) {
	steps := JuniorDateGiftIDs()
	if len(steps) != 6 || steps[0] != 90001394 || steps[5] != 90001399 {
		t.Fatalf("date gifts = %v", steps)
	}
	if got := JuniorDateNextStep(nil); got != 1 {
		t.Fatalf("fresh step = %d", got)
	}
	if got := JuniorDateNextStep([]int64{1, 2}); got != 3 {
		t.Fatalf("next step = %d", got)
	}
	if got := JuniorDateNextStep([]int64{1, 2, 3, 4, 5, 6}); got != 0 {
		t.Fatalf("complete step = %d", got)
	}
	if details := JuniorDateDetails([]int64{1, 2, 3}); details["step"].(int64) != 4 {
		t.Fatalf("details = %#v", details)
	}
}

func TestNewServerLoginDetailsAndOrder(t *testing.T) {
	if got := NewServerLoginGiftIDs(); len(got) != 7 || got[0] != 90002071 || got[6] != 90002077 {
		t.Fatalf("login gifts = %v", got)
	}
	details, err := NewServerLoginDetails(2, []int64{1})
	if err != nil {
		t.Fatal(err)
	}
	if details["login_day"].(int64) != 2 || details["award_id"].(int64) != 1 {
		t.Fatalf("details = %#v", details)
	}
	if err := NewServerLoginNextDay(2, []int64{1}, 2); err != nil {
		t.Fatalf("next day: %v", err)
	}
	if err := NewServerLoginNextDay(2, []int64{1}, 3); !errors.Is(err, ErrRefused) {
		t.Fatalf("uncounted day err = %v", err)
	}
	if err := NewServerLoginNextDay(3, []int64{1}, 3); !errors.Is(err, ErrRefused) {
		t.Fatalf("out-of-order day err = %v", err)
	}
	if day, ok, err := NewServerLoginUnclaimedDay(2, []int64{1}); err != nil || !ok || day != 2 {
		t.Fatalf("unclaimed day = %d, %v, %v", day, ok, err)
	}
	if day, ok, err := NewServerLoginUnclaimedDay(2, []int64{1, 2}); err != nil || ok || day != 0 {
		t.Fatalf("complete unclaimed day = %d, %v, %v", day, ok, err)
	}
	if day, ok, err := NewServerLoginUnclaimedDay(0, nil); err != nil || ok || day != 0 {
		t.Fatalf("empty unclaimed day = %d, %v, %v", day, ok, err)
	}
	if _, err := NewServerLoginDetails(1, []int64{2}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("claim beyond login err = %v", err)
	}
}

func TestNewFirstChargeDetails(t *testing.T) {
	fresh := NewFirstChargeDetails(false, false)
	if fresh["is_awarded"].(int64) != 0 || fresh["can_award"].(int64) != 0 {
		t.Fatalf("fresh = %#v", fresh)
	}
	charged := NewFirstChargeDetails(false, true)
	if charged["can_award"].(int64) != 1 {
		t.Fatalf("charged = %#v", charged)
	}
	awarded := NewFirstChargeDetails(true, true)
	if awarded["is_awarded"].(int64) != 1 {
		t.Fatalf("awarded = %#v", awarded)
	}
}

func TestWufuCountsAndClaims(t *testing.T) {
	rows := WufuMissionRows()
	if len(rows) != 5 || rows[1].Type != 2 || rows[1].Num != 2 || rows[3].Num != 2020 {
		t.Fatalf("wufu rows = %+v", rows)
	}
	counts := WufuCounts(5, 2, 88, 2020)
	if !reflect.DeepEqual(counts, []int64{5, 2, 88, 2020, 5}) {
		t.Fatalf("counts = %v", counts)
	}
	if completed := WufuCompleted(counts); completed != 5 {
		t.Fatalf("completed = %d", completed)
	}
	details, err := WufuDetails(counts, []int64{1}, 3)
	if err != nil {
		t.Fatal(err)
	}
	flags := details["is_award"].([]int64)
	if len(flags) != 6 || flags[0] != 1 || flags[5] != 0 || details["state"].(int64) != 5 {
		t.Fatalf("details = %#v", details)
	}
	if details["special_fu"].(int64) != 3 {
		t.Fatalf("special fu = %#v", details["special_fu"])
	}
	if err := WufuClaim(counts, nil, 1); err != nil {
		t.Fatalf("mission 1: %v", err)
	}
	if err := WufuClaim(counts, nil, WufuFinalTier); err != nil {
		t.Fatalf("final: %v", err)
	}
	if err := WufuClaim(WufuCounts(1, 1, 87, 2019), nil, 3); !errors.Is(err, ErrRefused) {
		t.Fatalf("incomplete mission err = %v", err)
	}
	if err := WufuClaim(WufuCounts(1, 0, 88, 2020), nil, WufuFinalTier); !errors.Is(err, ErrRefused) {
		t.Fatalf("incomplete final err = %v", err)
	}
	if err := WufuClaim(counts, []int64{1}, 1); !errors.Is(err, ErrRefused) {
		t.Fatalf("duplicate claim err = %v", err)
	}
}

func TestDisplayDetailsIsEmpty(t *testing.T) {
	if got := DisplayDetails(); len(got) != 0 {
		t.Fatalf("display details = %#v", got)
	}
}
