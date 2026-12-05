package secretshop

import (
	"errors"
	"testing"
)

func TestSecretShopGenerateIsDeterministic(t *testing.T) {
	first, err := Generate(11, 100001, 0)
	if err != nil {
		t.Fatal(err)
	}
	second, err := Generate(11, 100001, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(first) != Slots || len(second) != Slots {
		t.Fatalf("slots = %d/%d, want %d", len(first), len(second), Slots)
	}
	for index := range first {
		if first[index] != second[index] {
			t.Fatalf("slot %d differs between runs", index+1)
		}
	}
	other, err := Generate(11, 100002, 0)
	if err != nil {
		t.Fatal(err)
	}
	if first[0] == other[0] && first[1] == other[1] && first[2] == other[2] {
		t.Fatal("another player drew the same shop")
	}
	normal := make(map[int64]struct{}, len(normalPool))
	for _, item := range normalPool {
		normal[item.ItemID] = struct{}{}
	}
	locked := make(map[int64]struct{}, len(lockedPool))
	for _, item := range lockedPool {
		locked[item.ItemID] = struct{}{}
	}
	for index, slot := range first {
		if index < NormalSlots {
			if _, ok := normal[slot.ItemID]; !ok {
				t.Fatalf("slot %d is not a normal pool row", index+1)
			}
		} else if _, ok := locked[slot.ItemID]; !ok {
			t.Fatalf("slot %d is not a locked pool row", index+1)
		}
		if slot.Discount < 0 || slot.Discount > 10 || slot.IsBuy != 0 {
			t.Fatalf("slot %d = %+v", index+1, slot)
		}
	}
}

func TestSecretShopBuyPricing(t *testing.T) {
	state, err := InitialState(11, 100001)
	if err != nil {
		t.Fatal(err)
	}
	slot := state.ItemInfo[0]
	item, found := poolItem(1, slot.ItemID)
	if !found {
		t.Fatal("first slot row missing")
	}
	cost := Cost(item.Price, slot.Discount)
	if cost != (item.Price*slot.Discount+9)/10 {
		t.Fatalf("cost = %d", cost)
	}
	if _, err := Buy(state, 1, slot.ItemID, cost+1, 0); !errors.Is(err, ErrInvalid) {
		t.Fatalf("wrong cost = %v", err)
	}
	purchase, err := Buy(state, 1, slot.ItemID, cost, 0)
	if err != nil {
		t.Fatal(err)
	}
	if purchase.CrystalCost != cost || purchase.TicketCost != 0 || purchase.AwardNum != item.Num || purchase.State.BuyCount != 1 {
		t.Fatalf("purchase = %+v", purchase)
	}
	if _, err := Buy(purchase.State, 1, slot.ItemID, cost, 0); !errors.Is(err, ErrRefused) {
		t.Fatalf("second buy = %v", err)
	}
	ticket, err := Buy(state, 1, slot.ItemID, cost, 1)
	if err != nil || ticket.TicketCost != 1 || ticket.CrystalCost != 0 {
		t.Fatalf("ticket buy = %+v %v", ticket, err)
	}
	if _, err := Buy(state, 1, slot.ItemID, cost, 2); !errors.Is(err, ErrInvalid) {
		t.Fatalf("use_item = %v", err)
	}
}

func TestSecretShopLockedSlotRequiresPair(t *testing.T) {
	state, err := InitialState(11, 100001)
	if err != nil {
		t.Fatal(err)
	}
	locked := state.ItemInfo[NormalSlots]
	item, found := poolItem(NormalSlots+1, locked.ItemID)
	if !found {
		t.Fatal("first locked row missing")
	}
	if _, err := Buy(state, NormalSlots+1, locked.ItemID, Cost(item.Price, locked.Discount), 0); !errors.Is(err, ErrRefused) {
		t.Fatalf("locked buy before pair = %v", err)
	}
	normal := state.ItemInfo[0]
	normalItem, _ := poolItem(1, normal.ItemID)
	opened, err := Buy(state, 1, normal.ItemID, Cost(normalItem.Price, normal.Discount), 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Buy(opened.State, NormalSlots+1, locked.ItemID, Cost(item.Price, locked.Discount), 0); err != nil {
		t.Fatalf("locked buy after pair = %v", err)
	}
}

func TestSecretShopRefreshCostCurve(t *testing.T) {
	cases := map[int64]int64{0: 100, 1: 100, 2: 150, 3: 150, 4: 200, 18: 500, 329: 500, 330: 0, 500: 0}
	for refreshTimes, want := range cases {
		got, err := RefreshCost(refreshTimes)
		if err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Fatalf("RefreshCost(%d) = %d, want %d", refreshTimes, got, want)
		}
	}
	if _, err := RefreshCost(-1); !errors.Is(err, ErrInvalid) {
		t.Fatalf("negative = %v", err)
	}
	state, err := InitialState(11, 100001)
	if err != nil {
		t.Fatal(err)
	}
	next, cost, err := Refresh(state, 11, 100001)
	if err != nil || cost != 100 || next.RefreshTimes != 1 || len(next.ItemInfo) != Slots {
		t.Fatalf("refresh = %+v %d %v", next, cost, err)
	}
}

func TestSecretShopMissions(t *testing.T) {
	want := []int64{5, 10, 15, 20, 35, 55}
	gifts := []int64{90002109, 90002110, 90002111, 90002112, 90002113, 90002114}
	missions := Missions()
	if len(missions) != len(want) {
		t.Fatalf("missions = %d", len(missions))
	}
	for index, mission := range missions {
		if mission.ID != int64(10001+index) || mission.Threshold != want[index] || mission.GiftID != gifts[index] {
			t.Fatalf("mission %d = %+v", index, mission)
		}
		if got, found := Mission(mission.ID); !found || got != mission {
			t.Fatalf("Mission(%d) = %+v %v", mission.ID, got, found)
		}
	}
}
