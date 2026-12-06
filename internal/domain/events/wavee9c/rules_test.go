package wavee9c

import (
	"errors"
	"testing"
)

type fixedUniform uint64

func (value fixedUniform) Uniform(n uint64) uint64 {
	if n == 0 {
		return 0
	}
	return uint64(value) % n
}

func TestFusionTables(t *testing.T) {
	if got := len(FusionRows()); got != 16 {
		t.Fatalf("fusion rows = %d, want 16", got)
	}
	if got := FusionIDsWire(); got != "1|2|3|4|5|6|7|8|9|10|11|12|13|14|15|16" {
		t.Fatalf("fusion_ids = %q", got)
	}
	if got := len(RewardRows()); got != 6 {
		t.Fatalf("reward rows = %d, want 6", got)
	}
	for _, row := range FusionRows() {
		if len(row.MaterialIDs) != len(row.MaterialNums) {
			t.Fatalf("fusion %d material arity", row.ID)
		}
		if row.ElementNum <= 0 {
			t.Fatalf("fusion %d element_num = %d", row.ID, row.ElementNum)
		}
	}
}

func TestElementLevelBoundaries(t *testing.T) {
	cases := []struct {
		elements int64
		level    int64
	}{
		{0, 0}, {49, 0}, {50, 1}, {79, 1}, {80, 2}, {129, 2}, {130, 3},
		{149, 3}, {150, 4}, {279, 4}, {280, 5}, {309, 5}, {310, 6}, {9999, 6},
	}
	for _, testCase := range cases {
		if got := ElementLevel(testCase.elements); got != testCase.level {
			t.Fatalf("ElementLevel(%d) = %d, want %d", testCase.elements, got, testCase.level)
		}
	}
}

func TestFusionProgressOf(t *testing.T) {
	records := []Record{
		{Tier: 1, Period: FusionPeriod(1)},
		{Tier: 5, Period: FusionPeriod(2)},
		{Tier: 1, Period: RewardPeriod(1)},
		{Tier: 2, Period: RewardPeriod(2)},
		{Tier: 1, Period: "draw:1"},
	}
	progress := FusionProgressOf(records)
	if progress.Fusions != 2 || progress.ElementNum != 13 || progress.AwardCount != 2 {
		t.Fatalf("progress = %+v", progress)
	}
	if got := progress.Level(); got != 0 {
		t.Fatalf("level = %d, want 0", got)
	}
}

func TestCheckFusionAward(t *testing.T) {
	// Level 0 cannot claim any award yet.
	if err := CheckFusionAward(1, FusionProgress{}); !errors.Is(err, ErrRefused) {
		t.Fatalf("level 0 award 1 = %v", err)
	}
	// Level 1 opens award 1 only, and the award must be the next one.
	progress := FusionProgress{ElementNum: 50}
	if err := CheckFusionAward(1, progress); err != nil {
		t.Fatalf("award 1 at level 1: %v", err)
	}
	if err := CheckFusionAward(2, progress); !errors.Is(err, ErrRefused) {
		t.Fatalf("award 2 at level 1 = %v", err)
	}
	if err := CheckFusionAward(1, FusionProgress{ElementNum: 50, AwardCount: 1}); !errors.Is(err, ErrRefused) {
		t.Fatalf("repeated award 1 = %v", err)
	}
	// Past level 6 every extra award costs FusionMaxStep more elements.
	postMax := FusionProgress{ElementNum: 410, AwardCount: 6}
	if err := CheckFusionAward(7, postMax); err != nil {
		t.Fatalf("award 7 at 410 elements: %v", err)
	}
	if err := CheckFusionAward(7, FusionProgress{ElementNum: 409, AwardCount: 6}); !errors.Is(err, ErrRefused) {
		t.Fatalf("award 7 at 409 elements = %v", err)
	}
	if err := CheckFusionAward(8, FusionProgress{ElementNum: 509, AwardCount: 7}); !errors.Is(err, ErrRefused) {
		t.Fatalf("award 8 at 509 elements = %v", err)
	}
	if err := CheckFusionAward(8, FusionProgress{ElementNum: 510, AwardCount: 7}); err != nil {
		t.Fatalf("award 8 at 510 elements: %v", err)
	}
}

func TestRewardGiftID(t *testing.T) {
	cases := map[int64]int64{1: 90001552, 5: 90001556, 6: 90001557, 7: 90001557, 99: 90001557}
	for awardID, want := range cases {
		got, ok := RewardGiftID(awardID)
		if !ok || got != want {
			t.Fatalf("RewardGiftID(%d) = %d/%v, want %d", awardID, got, ok, want)
		}
	}
	if _, ok := RewardGiftID(0); ok {
		t.Fatal("award 0 has a gift")
	}
}

func TestDrawRowStaysInsideTheTable(t *testing.T) {
	total := PoolTotalRate()
	if total <= 0 {
		t.Fatalf("total rate = %d", total)
	}
	for pick := uint64(0); pick < uint64(total); pick += 7 {
		row, ok := DrawRow(fixedUniform(pick))
		if !ok || row.ID < 1 || row.ID > int64(len(PoolRows())) {
			t.Fatalf("draw(%d) = %+v/%v", pick, row, ok)
		}
	}
	if _, ok := DrawRow(nil); ok {
		t.Fatal("nil stream selected a row")
	}
	first, _ := DrawRow(fixedUniform(0))
	if !first.Rarest || first.GiftID != 89001001 {
		t.Fatalf("first weighted row = %+v", first)
	}
}

func TestDrawCountsAndPoints(t *testing.T) {
	for awardID, want := range map[int64]int64{1: 1, 2: 11, 3: 1} {
		got, ok := DrawCount(awardID)
		if !ok || got != want {
			t.Fatalf("DrawCount(%d) = %d/%v, want %d", awardID, got, ok, want)
		}
	}
	if _, ok := DrawCount(4); ok {
		t.Fatal("award 4 has a draw count")
	}
	if got := DrawPoints(11); got != 110 {
		t.Fatalf("DrawPoints(11) = %d", got)
	}
}

func TestPoolLedger(t *testing.T) {
	free := "day:42"
	records := []Record{
		{Tier: 1, Period: free},
		{Tier: 1, Period: DrawPeriod(1)},
		{Tier: 2, Period: DrawPeriod(1)},
		{Tier: 3, Period: DrawPeriod(1)},
		{Tier: 4, Period: ExchangePeriod(1)},
		{Tier: 1, Period: ExchangePeriod(1)},
	}
	ledger := PoolLedgerOf(records)
	if ledger.FreeDraws != 1 || ledger.PaidDraws != 1 || ledger.ElevenDraws != 1 || ledger.TicketDraws != 1 {
		t.Fatalf("ledger = %+v", ledger)
	}
	if got := ledger.Bought[3]; got != 1 {
		t.Fatalf("row 4 bought = %d", got)
	}
	if got := ledger.Bought[0]; got != 1 {
		t.Fatalf("rare row bought = %d", got)
	}
	// (1 free + 1 paid + 1 ticket) * 10 + 11 * 10 = 140; spent 549 + 3.
	if got := ledger.EarnedPoints(); got != 140 {
		t.Fatalf("earned = %d", got)
	}
	if got := ledger.SpentPoints(); got != 552 {
		t.Fatalf("spent = %d", got)
	}
	if got := ledger.Balance(); got != 0 {
		t.Fatalf("balance = %d", got)
	}
	if FreeAvailable(records, free) {
		t.Fatal("free draw is marked available after use")
	}
	if !FreeAvailable(records, "day:43") {
		t.Fatal("next game day has no free draw")
	}
}

func TestFreeDrawsAcrossGameDayRollover(t *testing.T) {
	dayOne := "day:42"
	dayTwo := "day:43"
	records := []Record{{Tier: 1, Period: dayOne}}
	if !IsDrawClaim(dayOne) || !IsDrawClaim(dayTwo) || !IsDrawClaim(DrawPeriod(1)) {
		t.Fatal("a draw claim was not recognized")
	}
	if IsDrawClaim(ExchangePeriod(1)) {
		t.Fatal("an exchange claim was recognized as a draw")
	}
	ledger := PoolLedgerOf(records)
	if ledger.FreeDraws != 1 || ledger.EarnedPoints() != 10 {
		t.Fatalf("day 1 ledger = %+v points=%d", ledger, ledger.EarnedPoints())
	}
	if !FreeAvailable(records, dayTwo) {
		t.Fatal("day 2 has no free draw after day 1 used one")
	}
	if FreeAvailable(records, dayOne) {
		t.Fatal("day 1 free draw is marked available after use")
	}
	records = append(records, Record{Tier: 1, Period: dayTwo})
	ledger = PoolLedgerOf(records)
	if ledger.FreeDraws != 2 || ledger.EarnedPoints() != 20 {
		t.Fatalf("rollover ledger = %+v points=%d", ledger, ledger.EarnedPoints())
	}
}

func TestRewardDropIDs(t *testing.T) {
	levelSix := RewardDropIDs(6)
	want := []int64{50005149, 50001885, 50001047, 50001181, 90001027}
	if len(levelSix) != len(want) {
		t.Fatalf("row 6 drops = %v", levelSix)
	}
	for index, itemID := range want {
		if levelSix[index] != itemID {
			t.Fatalf("row 6 drop %d = %d, want %d", index, levelSix[index], itemID)
		}
	}
	for awardID := int64(1); awardID <= 5; awardID++ {
		if drops := RewardDropIDs(awardID); len(drops) != 0 {
			t.Fatalf("row %d drops = %v", awardID, drops)
		}
	}
	if drops := RewardDropIDs(7); len(drops) != len(want) {
		t.Fatalf("post-max drops = %v", drops)
	}
	levelSix[0] = 0
	if RewardDropIDs(6)[0] != want[0] {
		t.Fatal("RewardDropIDs returned the table slice")
	}
}

func TestCheckExchange(t *testing.T) {
	rare, _ := ExchangeRowOf(1)
	if err := CheckExchange(rare, 0, 549, 0); err != nil {
		t.Fatalf("rare exchange: %v", err)
	}
	if err := CheckExchange(rare, 0, 549, 1); !errors.Is(err, ErrRefused) {
		t.Fatalf("rare exchange after a win = %v", err)
	}
	limited, _ := ExchangeRowOf(4)
	if err := CheckExchange(limited, 80, 1000, 0); !errors.Is(err, ErrRefused) {
		t.Fatalf("row 4 at its limit = %v", err)
	}
	if err := CheckExchange(limited, 0, 2, 0); !errors.Is(err, ErrRefused) {
		t.Fatalf("row 4 without points = %v", err)
	}
}

func TestBaseInfoShape(t *testing.T) {
	info := BaseInfo(1, 999, []int64{3}, 2)
	limits, ok := info["buy_limit"].([]int64)
	if !ok || len(limits) != ExchangeRowCount() {
		t.Fatalf("buy_limit = %#v", info["buy_limit"])
	}
	if limits[0] != 3 || limits[1] != 0 {
		t.Fatalf("buy_limit copy = %#v", limits)
	}
	if info["free_times"] != int64(1) || info["point"] != int64(999) || info["special_times"] != int64(2) {
		t.Fatalf("base_info = %#v", info)
	}
}
