package solarwheel

import (
	"errors"
	"reflect"
	"testing"
	"time"

	"gxb.local/backend/v2/internal/foundation/eventsolarwheel"
)

// testCatalog is the same shape the generated event 1100 catalogue validates;
// the rules never read the real names, so the test rows are synthetic.
func testCatalog() eventsolarwheel.Catalog {
	slots := make([]eventsolarwheel.Slot, eventsolarwheel.WheelSlots)
	for index := range slots {
		slots[index] = eventsolarwheel.Slot{ID: int64(index + 1), ItemID: int64(60000000 + index), Name: "slot", ItemNum: 1}
	}
	slots[eventsolarwheel.RareSlot-1] = eventsolarwheel.Slot{ID: eventsolarwheel.RareSlot, ItemID: eventsolarwheel.EssenceItemID, Name: "essence", ItemNum: 1, IsRare: true}
	normal := make([]eventsolarwheel.Outcome, 13)
	for index := range normal {
		rate := int64(800)
		if index == len(normal)-1 {
			rate = 400
		}
		normal[index] = eventsolarwheel.Outcome{ID: int64(70000001 + index), ItemID: int64(60000000 + index), ItemNum: 1, Rate: rate}
	}
	shop := make([]eventsolarwheel.ShopRow, eventsolarwheel.ShopRows)
	costs := []int64{2, 2, 3, 1, 1, 1, 3, 2}
	limits := []int64{1, 1, 1, 50, 5, 10, 20, 20}
	for index := range shop {
		shop[index] = eventsolarwheel.ShopRow{ID: int64(index + 1), ItemID: int64(61000000 + index), ItemNum: int64(index + 1), Cost: costs[index], Times: limits[index]}
	}
	return eventsolarwheel.Catalog{
		SchemaVersion: 1,
		ContractID:    eventsolarwheel.ContractID,
		PolicyID:      eventsolarwheel.PolicyID,
		PolicyVersion: eventsolarwheel.PolicyVersion,
		ActivityID:    eventsolarwheel.ActivityID,
		DefaultDays:   eventsolarwheel.DefaultDays,
		TicketItemID:  eventsolarwheel.TicketItemID,
		EssenceItemID: eventsolarwheel.EssenceItemID,
		Slots:         slots,
		NormalPool:    normal,
		RarePool:      []eventsolarwheel.Outcome{{ID: 70009001, ItemID: eventsolarwheel.EssenceItemID, ItemNum: 1, Rate: eventsolarwheel.RateScale}},
		Shop:          shop,
		Summon: eventsolarwheel.Summon{
			Costs: []int64{0, 200, 950, 0}, Counts: []int64{1, 1, 5, 1},
			NormalDropbox: eventsolarwheel.NormalDropbox, RareDropbox: eventsolarwheel.RareDropbox,
			RateStep: eventsolarwheel.RateStep, SummonSpecial: eventsolarwheel.SummonSpecial, IsReset: true,
		},
	}
}

func noRare(_ string, _ uint64) uint64 { return uint64(eventsolarwheel.RateScale - 1) }

func TestSummonModesAndLuckProgression(t *testing.T) {
	catalog := testCatalog()
	if err := catalog.Validate(); err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 1, 5, 21, 0, 0, 0, time.UTC) // 05:00 GMT+8
	state := NewState()

	free, err := Summon(catalog, state, 1, at, noRare)
	if err != nil {
		t.Fatal(err)
	}
	if len(free.Awards) != 1 || free.Cost != (Cost{}) || free.State.NormalLuck != 150 || free.State.Score != 1 || free.State.LastFreeDay != "2026-01-06" {
		t.Fatalf("free summon = %+v", free)
	}
	if _, err := Summon(catalog, free.State, 1, at, noRare); !errors.Is(err, ErrRefused) {
		t.Fatalf("second free summon error = %v", err)
	}

	single, err := Summon(catalog, free.State, 2, at, noRare)
	if err != nil {
		t.Fatal(err)
	}
	if len(single.Awards) != 1 || single.Cost.Crystal != 200 || single.State.NormalLuck != 300 || single.State.Score != 2 {
		t.Fatalf("crystal single = %+v", single)
	}

	five, err := Summon(catalog, single.State, 3, at, noRare)
	if err != nil {
		t.Fatal(err)
	}
	if len(five.Awards) != 5 || five.Cost.Crystal != 950 || five.State.NormalLuck != 1050 || five.State.Score != 7 {
		t.Fatalf("crystal five = %+v", five)
	}

	ticket, err := Summon(catalog, five.State, 4, at, noRare)
	if err != nil {
		t.Fatal(err)
	}
	if len(ticket.Awards) != 1 || ticket.Cost.Ticket != 1 || ticket.State.NormalLuck != 1200 || ticket.State.Score != 8 {
		t.Fatalf("ticket single = %+v", ticket)
	}
}

func TestRareGuaranteeResetsLuck(t *testing.T) {
	catalog := testCatalog()
	state := NewState()
	state.NormalLuck = eventsolarwheel.RateScale - eventsolarwheel.RateStep
	result, err := Summon(catalog, state, 2, time.Date(2026, 1, 5, 21, 0, 0, 0, time.UTC), noRare)
	if err != nil {
		t.Fatal(err)
	}
	if result.State.NormalLuck != 0 || result.State.SuperCount != 1 {
		t.Fatalf("guarantee state = %+v", result.State)
	}
	if result.Awards[0].ItemID != eventsolarwheel.EssenceItemID {
		t.Fatalf("guarantee award = %+v", result.Awards[0])
	}
}

func TestFreeDrawIsLazyPerGameDay(t *testing.T) {
	first := time.Date(2026, 1, 5, 21, 0, 0, 0, time.UTC)
	state := NewState()
	if got := FreeSummonTimes(state, first); got != 1 {
		t.Fatalf("first day free = %d", got)
	}
	state.LastFreeDay = GameDay(first)
	if got := FreeSummonTimes(state, first.Add(12*time.Hour)); got != 0 {
		t.Fatalf("same day free = %d", got)
	}
	if got := FreeSummonTimes(state, first.Add(24*time.Hour)); got != 1 {
		t.Fatalf("next day free = %d", got)
	}
}

func TestShopLimitsVipAndCost(t *testing.T) {
	catalog := testCatalog()
	state := NewState()
	result, err := ShopExchange(catalog, state, 1, 0, 10)
	if err != nil {
		t.Fatal(err)
	}
	if result.Cost != 2 || result.LuckyStar != 8 || result.State.ExchangeCounts[0] != 1 {
		t.Fatalf("shop result = %+v", result)
	}
	if _, err := ShopExchange(catalog, result.State, 1, 0, 10); !errors.Is(err, ErrRefused) {
		t.Fatalf("limit error = %v", err)
	}
	if _, err := ShopExchange(catalog, state, 2, 0, 1); !errors.Is(err, ErrInsufficient) {
		t.Fatalf("insufficient error = %v", err)
	}
	vipCatalog := testCatalog()
	vipCatalog.Shop[2].VIP = 5
	if _, err := ShopExchange(vipCatalog, state, 3, 4, 10); !errors.Is(err, ErrRefused) {
		t.Fatalf("vip error = %v", err)
	}
	if _, err := ShopExchange(catalog, state, 99, 0, 10); !errors.Is(err, ErrInvalid) {
		t.Fatalf("row error = %v", err)
	}
}

func TestExchangeTimesAlwaysEightCells(t *testing.T) {
	if got, want := ExchangeTimes(NewState()), "0|0|0|0|0|0|0|0"; got != want {
		t.Fatalf("exchange times = %q, want %q", got, want)
	}
	state := NewState()
	state.ExchangeCounts[2] = 4
	if got, want := ExchangeTimes(state), "0|0|4|0|0|0|0|0"; got != want {
		t.Fatalf("exchange times = %q, want %q", got, want)
	}
}

func TestReplayIsExact(t *testing.T) {
	catalog := testCatalog()
	state := NewState()
	draw := func(label string, ordinal uint64) uint64 { return ordinal*7919 + uint64(len(label)) }
	at := time.Date(2026, 1, 5, 21, 0, 0, 0, time.UTC)
	first, err := Summon(catalog, state, 3, at, draw)
	if err != nil {
		t.Fatal(err)
	}
	second, err := Summon(catalog, state, 3, at, draw)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(first.Awards, second.Awards) || !reflect.DeepEqual(first.State, second.State) {
		t.Fatalf("replay differs: %+v %+v", first, second)
	}
}
