package wavee13c

import (
	"testing"
	"time"

	"gxb.local/backend/v2/internal/domain/events"
)

func TestHappyAndConsumeTablesMatchTheClientRows(t *testing.T) {
	if len(HappyRounds) != 7 {
		t.Fatalf("happy rounds = %d, want 7", len(HappyRounds))
	}
	if HappyRounds[0] != (Round{Day: 1, GiftID: 90001697, TicketNum: 350, LuckyNum: 35}) {
		t.Fatalf("happy round 1 = %+v", HappyRounds[0])
	}
	if HappyRounds[6] != (Round{Day: 7, GiftID: 90001703, TicketNum: 100, LuckyNum: 10}) {
		t.Fatalf("happy round 7 = %+v", HappyRounds[6])
	}
	if len(ConsumeRounds) != 44 {
		t.Fatalf("consume rounds = %d, want 44", len(ConsumeRounds))
	}
	for index, row := range ConsumeRounds {
		if row.TicketNum != 1000 || row.LuckyNum != 12 {
			t.Fatalf("consume round %d = %+v", index+1, row)
		}
	}
	last, found := RoundFor(ActivityConsumeID, 44)
	if !found || last.GiftID != 99991005 {
		t.Fatalf("consume round 44 = %+v found=%v", last, found)
	}
	cycled, found := RoundFor(ActivityConsumeID, 45)
	if !found || cycled.GiftID != 99991002 {
		t.Fatalf("consume round 45 = %+v found=%v", cycled, found)
	}
}

func TestDayAndAwardTimeFollowTheDailyBoundary(t *testing.T) {
	start := time.Date(2026, 12, 7, 5, 0, 0, 0, time.UTC)
	cases := []struct {
		at   time.Time
		want int64
	}{
		{start.Add(-time.Second), 0},
		{start, 1},
		{start.Add(23 * time.Hour), 1},
		{start.Add(24 * time.Hour), 2},
		{start.Add(6*24*time.Hour + time.Hour), 7},
	}
	for _, testCase := range cases {
		if got := Day(start, testCase.at); got != testCase.want {
			t.Fatalf("Day(%s) = %d, want %d", testCase.at, got, testCase.want)
		}
	}
	if got := AwardTime(start, 1); got+IntervalSeconds != start.Add(24*time.Hour).Unix() {
		t.Fatalf("AwardTime(1)+IntervalSeconds = %d, want %d", got+IntervalSeconds, start.Add(24*time.Hour).Unix())
	}
	if got := IntervalSeconds; got != 100 {
		t.Fatalf("interval = %d, want misc activity_lottery_interval 100", got)
	}
}

func TestWinningNumbersAreStableDistinctAndBounded(t *testing.T) {
	first := WinningNumbers(ActivityHappyID, 77, 3, 350, 35)
	second := WinningNumbers(ActivityHappyID, 77, 3, 350, 35)
	if len(first) != 35 {
		t.Fatalf("draw length = %d, want 35", len(first))
	}
	seen := map[int64]struct{}{}
	for index, number := range first {
		if number != second[index] {
			t.Fatalf("draw is not deterministic at %d: %d != %d", index, number, second[index])
		}
		if number < 1 || number > 350 {
			t.Fatalf("draw %d outside 1..350", number)
		}
		if _, duplicate := seen[number]; duplicate {
			t.Fatalf("draw repeats %d", number)
		}
		seen[number] = struct{}{}
	}
	if MajorNumber(first) != first[0] || len(LuckyNumbers(first)) != 34 {
		t.Fatalf("major/lucky split is wrong")
	}
	other := WinningNumbers(ActivityHappyID, 78, 3, 350, 35)
	if other[0] == first[0] {
		t.Fatalf("different occurrences drew the same major number")
	}
}

func TestAutoNumbersSkipTakenNumbers(t *testing.T) {
	taken := []int64{1, 2, 3, 350}
	got := AutoNumbers(ActivityHappyID, 77, 9001, 2, 350, 5, taken)
	seen := map[int64]struct{}{}
	for _, number := range got {
		if number >= 1 && number <= 4 || number == 350 {
			t.Fatalf("auto number %d is already taken", number)
		}
		if _, duplicate := seen[number]; duplicate {
			t.Fatalf("auto numbers repeat %d", number)
		}
		seen[number] = struct{}{}
	}
	again := AutoNumbers(ActivityHappyID, 77, 9001, 2, 350, 5, taken)
	for index := range got {
		if got[index] != again[index] {
			t.Fatalf("auto numbers are not deterministic")
		}
	}
	if len(AutoNumbers(ActivityHappyID, 77, 9001, 2, 5, 4, []int64{1, 2, 3, 4})) != 1 {
		t.Fatalf("auto numbers must clamp to the free pool")
	}
}

func TestStateNormalizesAndResetsPerDay(t *testing.T) {
	state := NewState()
	state.ExtraTimes, state.ChargedUsed, state.Point = 3, 2, 40
	state.BuyTimes[0] = 2
	advanced := state.OnDay(4)
	if advanced.ExtraTimes != 0 || advanced.ChargedUsed != 0 {
		t.Fatalf("day change did not reset the round buckets: %+v", advanced)
	}
	if advanced.Point != 40 || advanced.BuyTimes[0] != 2 {
		t.Fatalf("day change dropped occurrence-wide counters: %+v", advanced)
	}
	broken := State{Day: 1, ExtraTimes: -1, ChargedUsed: -2, Point: -3, BuyTimes: []int64{-1, 4}}
	repaired := broken.Normalize()
	if repaired.ExtraTimes != 0 || repaired.ChargedUsed != 0 || repaired.Point != 0 || repaired.BuyTimes[0] != 0 ||
		repaired.BuyTimes[1] != 4 || len(repaired.BuyTimes) != len(ConsumeShop) {
		t.Fatalf("Normalize = %+v", repaired)
	}
}

func TestRewardLinesFollowTheClientGiftRows(t *testing.T) {
	lucky, found := RewardLines(HappyLuckyGift)
	if !found || len(lucky) != 1 || lucky[0].Kind != events.RewardKindCurrency ||
		lucky[0].ResourceKey != "crystal" || lucky[0].Amount != 50 {
		t.Fatalf("happy lucky gift = %+v", lucky)
	}
	major, found := RewardLines(90001703)
	if !found || major[0].ItemID != 50001896 || major[0].Amount != 200 {
		t.Fatalf("happy round 7 gift = %+v", major)
	}
	consumeLucky, found := RewardLines(ConsumeLuckyGift)
	if !found || consumeLucky[0].Amount != 8888 {
		t.Fatalf("consume lucky gift = %+v", consumeLucky)
	}
	if _, found := RewardLines(1); found {
		t.Fatalf("unknown gift id resolved")
	}
}

func TestDetailsCarryTheClientBaseAndTotalInfo(t *testing.T) {
	out := Details(3, []int64{5}, []int64{5, 9}, 12, 2, 40, []int64{0, 1}, 1700000000, map[string]any{"major_num": 5})
	base, _ := out["base_info"].(map[string]any)
	total, _ := out["total_info"].(map[string]any)
	if base["day_count"] != int64(3) || base["can_select_times"] != int64(12) || base["extra_times"] != int64(2) ||
		base["point"] != int64(40) || base["award_time"] != int64(1700000000) {
		t.Fatalf("base_info = %+v", base)
	}
	if len(base["buy_times"].([]int64)) != 2 {
		t.Fatalf("buy_times = %+v", base["buy_times"])
	}
	if len(total["total_selected_nums"].([]int64)) != 2 || total["old_award_info"] == nil {
		t.Fatalf("total_info = %+v", total)
	}
	oldAward := total["old_award_info"].(map[string]any)
	placeholder, _ := oldAward["major_award_info"].(map[string]any)
	if placeholder == nil || placeholder["player_id"] != int64(0) || placeholder["player_name"] != "" {
		t.Fatalf("no-winner award placeholder = %+v", oldAward)
	}
	empty := Details(1, nil, nil, 3, 0, 0, nil, 1, nil)
	base = empty["base_info"].(map[string]any)
	if base["selected_nums"] == nil || base["buy_times"] == nil {
		t.Fatalf("empty details must not encode null lists: %+v", base)
	}
}
