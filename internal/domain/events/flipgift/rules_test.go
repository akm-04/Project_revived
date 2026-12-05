package flipgift

import (
	"errors"
	"testing"

	"gxb.local/backend/v2/internal/domain/events"
)

func TestRecordInfoWrapsAndClamps(t *testing.T) {
	cases := []struct {
		flipCount, catClaimed, curNum, record int64
	}{
		{0, 0, 0, 0},
		{29, 0, 29, 0},
		{30, 0, 0, 1},
		{95, 3, 5, 0},
		{95, 1, 5, 2},
		{-4, -2, 0, 0},
	}
	for _, test := range cases {
		curNum, record := RecordInfo(test.flipCount, test.catClaimed)
		if curNum != test.curNum || record != test.record {
			t.Fatalf("RecordInfo(%d, %d) = %d, %d, want %d, %d",
				test.flipCount, test.catClaimed, curNum, record, test.curNum, test.record)
		}
	}
}

func TestAvailableTimes(t *testing.T) {
	cases := []struct {
		recharged, flips, want int64
	}{
		{0, 0, 0},
		{99, 0, 0},
		{100, 0, 1},
		{350, 2, 1},
		{350, 5, 0},
		{-100, 0, 0},
	}
	for _, test := range cases {
		if got := AvailableTimes(test.recharged, test.flips); got != test.want {
			t.Fatalf("AvailableTimes(%d, %d) = %d, want %d", test.recharged, test.flips, got, test.want)
		}
	}
}

func TestFreeSummonTimes(t *testing.T) {
	if got := FreeSummonTimes(State{LastFreeDay: 900}, 900); got != 0 {
		t.Fatalf("same day = %d", got)
	}
	if got := FreeSummonTimes(State{LastFreeDay: 899}, 900); got != 1 {
		t.Fatalf("new day = %d", got)
	}
}

func TestDropboxTablesMatchClient(t *testing.T) {
	wantConsume := []Drop{
		{ItemID: 60001286, Amount: 10, Rate: 300},
		{ItemID: 40001155, Amount: 10, Rate: 700},
		{ItemID: 40001155, Amount: 5, Rate: 1000},
		{ItemID: 50001005, Amount: 2, Rate: 4000},
		{ItemID: 50001375, Amount: 1, Rate: 4000},
	}
	wantCharge := []Drop{
		{ItemID: 40001210, Amount: 10, Rate: 663},
		{ItemID: 40001210, Amount: 5, Rate: 4063},
		{ItemID: 50001418, Amount: 1, Rate: 962},
		{ItemID: 50001173, Amount: 1, Rate: 250},
		{ItemID: 50001181, Amount: 1, Rate: 4062},
	}
	if !sameDrops(normalDropboxes[ConsumeGiftActivityID], wantConsume) {
		t.Fatalf("consume normal = %+v", normalDropboxes[ConsumeGiftActivityID])
	}
	if !sameDrops(normalDropboxes[ChargeGiftActivityID], wantCharge) {
		t.Fatalf("charge normal = %+v", normalDropboxes[ChargeGiftActivityID])
	}
	if drop := rareDropboxes[ConsumeGiftActivityID]; drop != (Drop{ItemID: 60001286, Amount: 50, Rate: 10000}) {
		t.Fatalf("consume rare = %+v", drop)
	}
	if drop := rareDropboxes[ChargeGiftActivityID]; drop != (Drop{ItemID: 10001210, Amount: 1, Rate: 10000, Hero: true}) {
		t.Fatalf("charge rare = %+v", drop)
	}
	for activityID, pool := range normalDropboxes {
		total := int64(0)
		for _, drop := range pool {
			total += drop.Rate
		}
		if total != 10000 {
			t.Fatalf("dropbox %d weight = %d", activityID, total)
		}
	}
}

func sameDrops(got, want []Drop) bool {
	if len(got) != len(want) {
		return false
	}
	for index := range got {
		if got[index] != want[index] {
			return false
		}
	}
	return true
}

func TestPickUsesCumulativeWeights(t *testing.T) {
	pool := []Drop{{Rate: 300}, {Rate: 700}}
	if drop := pick(pool, 1000, 0); drop.Rate != 300 {
		t.Fatalf("roll 0 = %+v", drop)
	}
	if drop := pick(pool, 1000, 299); drop.Rate != 300 {
		t.Fatalf("roll 299 = %+v", drop)
	}
	if drop := pick(pool, 1000, 300); drop.Rate != 700 {
		t.Fatalf("roll 300 = %+v", drop)
	}
}

func testDraw(_ string, ordinal uint64) uint64 {
	return (ordinal+1)*2111 + 17
}

func TestDrawNormalUsesOperationDraw(t *testing.T) {
	first, err := drawNormal(ConsumeGiftActivityID, 5, testDraw)
	if err != nil {
		t.Fatal(err)
	}
	second, err := drawNormal(ConsumeGiftActivityID, 5, testDraw)
	if err != nil {
		t.Fatal(err)
	}
	if len(first) != 5 || len(second) != 5 {
		t.Fatalf("awards = %d/%d", len(first), len(second))
	}
	for index := range first {
		if first[index] != second[index] {
			t.Fatalf("award %d = %+v/%+v", index, first[index], second[index])
		}
	}
	if first[0] == first[1] && first[1] == first[2] && first[2] == first[3] && first[3] == first[4] {
		t.Fatalf("five identical awards %+v", first)
	}
	for _, line := range first {
		if line.Kind != events.RewardKindItem || line.ItemID != 60001286 && line.ItemID != 40001155 && line.ItemID != 50001005 && line.ItemID != 50001375 {
			t.Fatalf("award outside dropbox: %+v", line)
		}
	}
	if _, err := drawNormal(ConsumeGiftActivityID, 1, nil); !errors.Is(err, ErrInvalid) {
		t.Fatalf("nil draw = %v", err)
	}
}

func TestConsumeGiftModes(t *testing.T) {
	free, err := ConsumeGift(NewState(), 900, 1, testDraw)
	if err != nil {
		t.Fatal(err)
	}
	if free.State.FlipCount != 1 || free.State.LastFreeDay != 900 || free.Cost != (Cost{}) || len(free.Awards) != 1 {
		t.Fatalf("free = %+v", free)
	}
	if _, err := ConsumeGift(free.State, 900, 1, testDraw); !errors.Is(err, ErrRefused) {
		t.Fatalf("second free = %v", err)
	}
	once, err := ConsumeGift(NewState(), 900, 2, testDraw)
	if err != nil || once.Cost != (Cost{Crystal: ConsumeOnceCost}) || len(once.Awards) != 1 {
		t.Fatalf("once = %+v %v", once, err)
	}
	five, err := ConsumeGift(NewState(), 900, 3, testDraw)
	if err != nil || five.Cost != (Cost{Crystal: ConsumeFiveCost}) || len(five.Awards) != 5 || five.State.FlipCount != 5 {
		t.Fatalf("five = %+v %v", five, err)
	}
	ticket, err := ConsumeGift(NewState(), 900, 4, testDraw)
	if err != nil || ticket.Cost != (Cost{Ticket: 1}) || len(ticket.Awards) != 1 {
		t.Fatalf("ticket = %+v %v", ticket, err)
	}
	if _, err := ConsumeGift(NewState(), 900, 5, testDraw); !errors.Is(err, ErrInvalid) {
		t.Fatalf("bad index = %v", err)
	}
}

func TestChargeGiftModes(t *testing.T) {
	single, err := ChargeGift(NewState(), 100, 1, testDraw)
	if err != nil || single.State.FlipCount != 1 || len(single.Awards) != 1 || single.Cost != (Cost{}) {
		t.Fatalf("single = %+v %v", single, err)
	}
	five, err := ChargeGift(NewState(), 500, 2, testDraw)
	if err != nil || five.State.FlipCount != 5 || len(five.Awards) != 5 {
		t.Fatalf("five = %+v %v", five, err)
	}
	if _, err := ChargeGift(NewState(), 100, 2, testDraw); !errors.Is(err, ErrRefused) {
		t.Fatalf("unearned five = %v", err)
	}
	if _, err := ChargeGift(NewState(), 500, 3, testDraw); !errors.Is(err, ErrInvalid) {
		t.Fatalf("bad index = %v", err)
	}
}

func TestCatClaimGrantsRare(t *testing.T) {
	state, awards, err := CatClaim(ConsumeGiftActivityID, State{FlipCount: 30})
	if err != nil {
		t.Fatal(err)
	}
	if state.CatClaimed != 1 || len(awards) != 1 || awards[0] != (events.RewardLine{Kind: events.RewardKindItem, ItemID: 60001286, Amount: 50}) {
		t.Fatalf("claim = %+v %+v", state, awards)
	}
	if _, _, err := CatClaim(ConsumeGiftActivityID, state); !errors.Is(err, ErrRefused) {
		t.Fatalf("second claim = %v", err)
	}
	_, hero, err := CatClaim(ChargeGiftActivityID, State{FlipCount: 30})
	if err != nil {
		t.Fatal(err)
	}
	if len(hero) != 1 || hero[0] != (events.RewardLine{Kind: events.RewardKindHero, ItemID: 10001210, Amount: 1}) {
		t.Fatalf("hero claim = %+v", hero)
	}
}
