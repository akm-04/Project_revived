package moonwheel

import (
	"errors"
	"reflect"
	"testing"
	"time"

	"gxb.local/backend/v2/internal/foundation/eventmoonwheel"
)

// testCatalog is the same shape the generated event 1090 catalogue validates;
// the rules never read the real names, so the test rows are synthetic.
func testCatalog() eventmoonwheel.Catalog {
	slots := make([]eventmoonwheel.Slot, eventmoonwheel.WheelSlots)
	for index := range slots {
		slots[index] = eventmoonwheel.Slot{ID: int64(index + 1), ItemID: int64(60000000 + index), Name: "slot", ItemNum: 1}
	}
	slots[eventmoonwheel.RareSlot-1] = eventmoonwheel.Slot{ID: eventmoonwheel.RareSlot, ItemID: eventmoonwheel.EssenceItemID, Name: "essence", ItemNum: 1, IsRare: true}
	normal := make([]eventmoonwheel.Outcome, 13)
	for index := range normal {
		rate := int64(800)
		if index == len(normal)-1 {
			rate = 400
		}
		normal[index] = eventmoonwheel.Outcome{ID: int64(70000001 + index), ItemID: int64(60000000 + index), ItemNum: 1, Rate: rate}
	}
	shop := make([]eventmoonwheel.ShopRow, eventmoonwheel.ShopRows)
	costs := []int64{2, 2, 1, 3, 3, 1, 2, 2, 1}
	limits := []int64{1, 1, 1, 1, 1, 10, 1, 1, 5}
	for index := range shop {
		shop[index] = eventmoonwheel.ShopRow{ID: int64(index + 1), ItemID: int64(61000000 + index), ItemNum: int64(index + 1), Cost: costs[index], Times: limits[index]}
	}
	return eventmoonwheel.Catalog{
		SchemaVersion: 1,
		ContractID:    eventmoonwheel.ContractID,
		PolicyID:      eventmoonwheel.PolicyID,
		PolicyVersion: eventmoonwheel.PolicyVersion,
		ActivityID:    eventmoonwheel.ActivityID,
		DefaultDays:   eventmoonwheel.DefaultDays,
		EssenceItemID: eventmoonwheel.EssenceItemID,
		Slots:         slots,
		NormalPool:    normal,
		RarePool:      []eventmoonwheel.Outcome{{ID: 70009001, ItemID: eventmoonwheel.EssenceItemID, ItemNum: 1, Rate: eventmoonwheel.RateScale}},
		Shop:          shop,
		Summon: eventmoonwheel.Summon{
			Costs: []int64{0, 0, 0}, Counts: []int64{1, 1, 5},
			NormalDropbox: eventmoonwheel.NormalDropbox, RareDropbox: eventmoonwheel.RareDropbox,
			RateStep: eventmoonwheel.RateStep, IsReset: true,
		},
	}
}

func noRare(_ string, _ uint64) uint64 { return uint64(eventmoonwheel.RateScale - 1) }

func startOfTest() time.Time { return time.Date(2026, 1, 5, 21, 0, 0, 0, time.UTC) } // 05:00 GMT+8

func TestFreeSummonTimesDailyAndRecharge(t *testing.T) {
	start := startOfTest()
	if got := FreeSummonTimes(start, start, 5, 0, 0); got != 1 {
		t.Fatalf("first day = %d", got)
	}
	if got := FreeSummonTimes(start, start.Add(24*time.Hour), 5, 0, 0); got != 2 {
		t.Fatalf("second day = %d", got)
	}
	if got := FreeSummonTimes(start, start.Add(7*24*time.Hour), 5, 0, 0); got != 5 {
		t.Fatalf("clamped = %d", got)
	}
	if got := FreeSummonTimes(start, start, 0, 0, 0); got != 1 {
		t.Fatalf("default duration = %d", got)
	}
	if got := FreeSummonTimes(start, start, 5, 250, 1); got != 2 {
		t.Fatalf("recharge = %d", got)
	}
	if got := FreeSummonTimes(start, start, 5, 0, 9); got != 0 {
		t.Fatalf("never negative = %d", got)
	}
}

func TestSummonModesAndLuckProgression(t *testing.T) {
	catalog := testCatalog()
	if err := catalog.Validate(); err != nil {
		t.Fatal(err)
	}
	start := startOfTest()
	state := NewState()

	single, err := Summon(catalog, state, 2, start, start, 5, 0, noRare)
	if err != nil {
		t.Fatal(err)
	}
	if len(single.Awards) != 1 || single.State.NormalLuck != eventmoonwheel.RateStep || single.State.SummonTimes != 1 || single.State.SuperCount != 0 {
		t.Fatalf("single = %+v", single)
	}

	five, err := Summon(catalog, single.State, 3, start, start, 5, 500, noRare)
	if err != nil {
		t.Fatal(err)
	}
	if len(five.Awards) != 5 || five.State.NormalLuck != 6*eventmoonwheel.RateStep || five.State.SummonTimes != 6 {
		t.Fatalf("five = %+v", five)
	}

	if _, err := Summon(catalog, state, 1, start, start, 5, 0, noRare); !errors.Is(err, ErrInvalid) {
		t.Fatalf("index 1 error = %v", err)
	}
	if _, err := Summon(catalog, state, 4, start, start, 5, 0, noRare); !errors.Is(err, ErrInvalid) {
		t.Fatalf("index 4 error = %v", err)
	}
}

func TestSummonRefusesWhenAllowanceBelowPullCount(t *testing.T) {
	catalog := testCatalog()
	if _, err := Summon(catalog, NewState(), 3, startOfTest(), startOfTest(), 5, 0, noRare); !errors.Is(err, ErrRefused) {
		t.Fatalf("five on one free pull error = %v", err)
	}
	if _, err := Summon(catalog, NewState(), 2, startOfTest(), startOfTest(), 5, 0, noRare); err != nil {
		t.Fatalf("single on one free pull error = %v", err)
	}
}

func TestRareResetsLuckAndCountsSuper(t *testing.T) {
	catalog := testCatalog()
	state := NewState()
	state.NormalLuck = eventmoonwheel.RateScale
	result, err := Summon(catalog, state, 2, startOfTest(), startOfTest(), 5, 100, noRare)
	if err != nil {
		t.Fatal(err)
	}
	if result.State.NormalLuck != 0 || result.State.SuperCount != 1 {
		t.Fatalf("rare state = %+v", result.State)
	}
	if result.Awards[0].ItemID != eventmoonwheel.EssenceItemID {
		t.Fatalf("rare award = %+v", result.Awards[0])
	}
}

func TestShopLimitsVipAndCost(t *testing.T) {
	catalog := testCatalog()
	state := NewState()
	result, err := Exchange(catalog, state, 1, 0, 10)
	if err != nil {
		t.Fatal(err)
	}
	if result.Cost != 2 || result.LuckyStar != 8 || result.State.ExchangeCounts[0] != 1 {
		t.Fatalf("shop result = %+v", result)
	}
	if _, err := Exchange(catalog, result.State, 1, 0, 10); !errors.Is(err, ErrRefused) {
		t.Fatalf("limit error = %v", err)
	}
	if _, err := Exchange(catalog, state, 2, 0, 1); !errors.Is(err, ErrInsufficient) {
		t.Fatalf("insufficient error = %v", err)
	}
	vipCatalog := testCatalog()
	vipCatalog.Shop[8].VIP = 15
	if _, err := Exchange(vipCatalog, state, 9, 14, 10); !errors.Is(err, ErrRefused) {
		t.Fatalf("vip error = %v", err)
	}
	if _, err := Exchange(catalog, state, 99, 0, 10); !errors.Is(err, ErrInvalid) {
		t.Fatalf("row error = %v", err)
	}
}

func TestExchangeTimesAlwaysNineCells(t *testing.T) {
	if got, want := ExchangeTimes(NewState()), "0|0|0|0|0|0|0|0|0"; got != want {
		t.Fatalf("exchange times = %q, want %q", got, want)
	}
	state := NewState()
	state.ExchangeCounts[2] = 4
	if got, want := ExchangeTimes(state), "0|0|4|0|0|0|0|0|0"; got != want {
		t.Fatalf("exchange times = %q, want %q", got, want)
	}
}

func TestReplayIsExact(t *testing.T) {
	catalog := testCatalog()
	state := NewState()
	draw := func(label string, ordinal uint64) uint64 { return ordinal*7919 + uint64(len(label)) }
	start := startOfTest()
	first, err := Summon(catalog, state, 3, start, start, 5, 500, draw)
	if err != nil {
		t.Fatal(err)
	}
	second, err := Summon(catalog, state, 3, start, start, 5, 500, draw)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(first.Awards, second.Awards) || !reflect.DeepEqual(first.State, second.State) {
		t.Fatalf("replay differs: %+v %+v", first, second)
	}
}
