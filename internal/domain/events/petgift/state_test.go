package petgift

import (
	"errors"
	"testing"

	"gxb.local/backend/v2/internal/foundation/eventpetgift"
)

func catalog() eventpetgift.Catalog {
	rows := make([]eventpetgift.Row, 0, RowCount)
	for id := int64(1); id <= RowCount; id++ {
		limit := int64(2)
		if id == 3 {
			limit = -1
		}
		row := eventpetgift.Row{ID: id, GiftID: 90000000 + id, DiscountPrice: 100, VIPReq: 0, Limit: limit,
			Items: []eventpetgift.Item{{ItemID: 50001001, ItemNum: 1}}}
		switch id {
		case 1:
			row.DropGroupID = eventpetgift.GroupPetEssence
		case 2:
			row.DropGroupID = eventpetgift.GroupPetGear
		}
		rows = append(rows, row)
	}
	return eventpetgift.Catalog{SchemaVersion: 1, ContractID: eventpetgift.ContractID, ActivityID: eventpetgift.ActivityID,
		DefaultDays: eventpetgift.DefaultDays, Rows: rows,
		DropGroups: []eventpetgift.DropGroup{
			{GroupID: eventpetgift.GroupPetEssence, Entries: []eventpetgift.Drop{{ItemID: 90001001, ItemNum: 10, Rate: 10000}}},
			{GroupID: eventpetgift.GroupPetGear, Entries: []eventpetgift.Drop{{ItemID: 80001057, ItemNum: 1, Rate: 10000}}},
		}}
}

func TestStateDetailsAreEighteenZeroCounts(t *testing.T) {
	state := NewState()
	if err := state.Validate(); err != nil {
		t.Fatal(err)
	}
	details := state.Details()
	if len(details) != RowCount {
		t.Fatalf("details = %d cells", len(details))
	}
	for index, cell := range details {
		if cell != 0 {
			t.Fatalf("cell %d = %d", index, cell)
		}
	}
	details[0] = 9
	if state.Purchases(1) != 0 {
		t.Fatal("Details leaked the stored slice")
	}
}

func TestEveryOfferPurchases(t *testing.T) {
	built := catalog()
	state := NewState()
	for rowID := int64(1); rowID <= RowCount; rowID++ {
		row, next, err := Purchase(built, state, rowID, 0, 100)
		if err != nil {
			t.Fatalf("offer %d: %v", rowID, err)
		}
		if row.ID != rowID || next.Purchases(rowID) != 1 {
			t.Fatalf("offer %d: row %d count %d", rowID, row.ID, next.Purchases(rowID))
		}
		state = next
	}
}

func TestVIPAndPurchaseLimits(t *testing.T) {
	built := catalog()
	built.Rows[0].VIPReq = 3
	if _, _, err := Purchase(built, NewState(), 1, 2, 100); !errors.Is(err, ErrRefused) {
		t.Fatalf("vip refusal = %v", err)
	}
	if _, _, err := Purchase(built, NewState(), 1, 3, 99); !errors.Is(err, ErrInsufficientCrystal) {
		t.Fatalf("crystal refusal = %v", err)
	}
	if _, _, err := Purchase(built, NewState(), 1, 3, 100); err != nil {
		t.Fatalf("vip accepted = %v", err)
	}
	state := NewState()
	var err error
	for count := int64(0); count < 2; count++ {
		_, state, err = Purchase(built, state, 2, 0, 100)
		if err != nil {
			t.Fatalf("purchase %d: %v", count, err)
		}
	}
	if _, _, err := Purchase(built, state, 2, 0, 100); !errors.Is(err, ErrRefused) {
		t.Fatalf("finite limit refusal = %v", err)
	}
	for count := int64(0); count < 5; count++ {
		_, state, err = Purchase(built, state, 3, 0, 100)
		if err != nil {
			t.Fatalf("unlimited purchase %d: %v", count, err)
		}
	}
	if state.Purchases(3) != 5 {
		t.Fatalf("unlimited count = %d", state.Purchases(3))
	}
	if _, _, err := Purchase(built, state, 19, 0, 100); !errors.Is(err, ErrRefused) {
		t.Fatalf("unknown row refusal = %v", err)
	}
}

func TestDrawIsOperationBound(t *testing.T) {
	built := catalog()
	row, _, err := Purchase(built, NewState(), 1, 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	first, drew, err := Draw(built, row, "operation-a")
	if err != nil || !drew {
		t.Fatalf("draw = %#v %v %v", first, drew, err)
	}
	again, _, _ := Draw(built, row, "operation-a")
	if first != again {
		t.Fatalf("draw re-rolled: %#v vs %#v", first, again)
	}
	plain := built.Rows[2]
	if _, drew, err := Draw(built, plain, "operation-a"); err != nil || drew {
		t.Fatalf("row without group drew = %v %v", drew, err)
	}
}
