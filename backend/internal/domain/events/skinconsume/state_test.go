package skinconsume

import (
	"errors"
	"reflect"
	"testing"

	"gxb.local/backend/v2/internal/foundation/eventskinconsume"
)

func testCatalog() eventskinconsume.Catalog {
	return eventskinconsume.Catalog{
		SchemaVersion: 1, ContractID: eventskinconsume.ContractID,
		ActivityID: eventskinconsume.ActivityID, DefaultDays: eventskinconsume.DefaultDays,
		Rows: []eventskinconsume.Row{
			{ID: 1, Name: "Red Rose", Consume: 9388, Exclude: []int64{2}, GiftID: 99990011, Items: []eventskinconsume.Item{{ItemID: 50005195, ItemNum: 1}}},
			{ID: 2, Name: "Bundle", Consume: 15820, Exclude: []int64{1, 3}, GiftID: 99990012, Items: []eventskinconsume.Item{{ItemID: 50005195, ItemNum: 1}}},
			{ID: 3, Name: "Smirk Dance", Consume: 10388, Exclude: []int64{2}, GiftID: 99990013, Items: []eventskinconsume.Item{{ItemID: 50005248, ItemNum: 1}}},
		},
	}
}

func bought(ids ...int64) State {
	state := NewState()
	for _, id := range ids {
		state.Flags[id-1] = 1
	}
	return state
}

func TestStateValidatesThreeBinaryFlags(t *testing.T) {
	if err := NewState().Validate(); err != nil {
		t.Fatal(err)
	}
	for name, state := range map[string]State{
		"short":     {Flags: []int64{0, 1}},
		"long":      {Flags: []int64{0, 1, 0, 1}},
		"nonbinary": {Flags: []int64{0, 2, 0}},
	} {
		if err := state.Validate(); !errors.Is(err, ErrInvalid) {
			t.Fatalf("%s state = %v, want ErrInvalid", name, err)
		}
	}
	copied := bought(1).Details()
	copied[0] = 0
	if !bought(1).Bought(1) {
		t.Fatal("Details aliased the stored flags")
	}
}

func TestPurchaseTransitionsEveryRow(t *testing.T) {
	catalog := testCatalog()
	for _, id := range []int64{1, 2, 3} {
		row, next, err := Purchase(catalog, NewState(), id, 0, rowPrice(catalog, id))
		if err != nil || row.ID != id || !next.Bought(id) {
			t.Fatalf("purchase %d = %+v %+v %v", id, row, next, err)
		}
	}
	if _, _, err := Purchase(catalog, NewState(), 0, 99, 1<<40); !errors.Is(err, ErrRefused) {
		t.Fatalf("award 0 = %v", err)
	}
	if _, _, err := Purchase(catalog, NewState(), 4, 99, 1<<40); !errors.Is(err, ErrRefused) {
		t.Fatalf("award 4 = %v", err)
	}
}

func rowPrice(catalog eventskinconsume.Catalog, id int64) int64 {
	row, _ := catalog.RowOf(id)
	return row.Consume
}

func TestPurchaseRefusesExcludedDirections(t *testing.T) {
	catalog := testCatalog()
	for _, testCase := range []struct {
		name string
		have []int64
		want int64
	}{
		{"cp after left", []int64{1}, 2},
		{"cp after right", []int64{3}, 2},
		{"left after cp", []int64{2}, 1},
		{"right after cp", []int64{2}, 3},
	} {
		if _, _, err := Purchase(catalog, bought(testCase.have...), testCase.want, 99, 1<<40); !errors.Is(err, ErrRefused) {
			t.Fatalf("%s = %v, want ErrRefused", testCase.name, err)
		}
	}
	// Both single sides are allowed in either order; only the bundle blocks.
	if _, next, err := Purchase(catalog, bought(1), 3, 99, 1<<40); err != nil || !next.Bought(3) {
		t.Fatalf("right after left = %+v %v", next, err)
	}
	if _, _, err := Purchase(catalog, bought(1, 3), 2, 99, 1<<40); !errors.Is(err, ErrRefused) {
		t.Fatalf("cp after both sides = %v", err)
	}
}

func TestPurchaseRefusesAlreadyBoughtVipAndPrice(t *testing.T) {
	catalog := testCatalog()
	if _, _, err := Purchase(catalog, bought(1), 1, 99, 1<<40); !errors.Is(err, ErrRefused) {
		t.Fatalf("already bought = %v", err)
	}
	vipCatalog := testCatalog()
	vipCatalog.Rows[0].VIPLimit = 5
	if _, _, err := Purchase(vipCatalog, NewState(), 1, 4, 1<<40); !errors.Is(err, ErrRefused) {
		t.Fatalf("vip 4 below 5 = %v", err)
	}
	if _, _, err := Purchase(vipCatalog, NewState(), 1, 5, 1<<40); err != nil {
		t.Fatalf("vip 5 = %v", err)
	}
	if _, _, err := Purchase(catalog, NewState(), 1, 99, 9387); !errors.Is(err, ErrInsufficientCrystal) {
		t.Fatalf("crystal 9387 = %v", err)
	}
	if _, _, err := Purchase(catalog, NewState(), 1, 99, 9388); err != nil {
		t.Fatalf("crystal equal to price = %v", err)
	}
	if _, _, err := Purchase(catalog, NewState(), 1, 99, 0); !errors.Is(err, ErrInsufficientCrystal) {
		t.Fatalf("crystal 0 = %v", err)
	}
}

func TestPurchaseRejectsInvalidCatalogueAndState(t *testing.T) {
	catalog := testCatalog()
	catalog.Rows[1].Exclude = []int64{2}
	if _, _, err := Purchase(catalog, NewState(), 1, 99, 1<<40); !errors.Is(err, ErrInvalid) {
		t.Fatalf("self exclude = %v", err)
	}
	catalog = testCatalog()
	catalog.Rows[2].Items = nil
	if _, _, err := Purchase(catalog, NewState(), 3, 99, 1<<40); !errors.Is(err, ErrInvalid) {
		t.Fatalf("no gift line = %v", err)
	}
	if _, _, err := Purchase(testCatalog(), State{Flags: []int64{0, 0}}, 1, 99, 1<<40); !errors.Is(err, ErrInvalid) {
		t.Fatalf("short state = %v", err)
	}
}

func TestPurchaseDoesNotMutateTheInputState(t *testing.T) {
	before := NewState()
	_, next, err := Purchase(testCatalog(), before, 2, 99, 1<<40)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(before.Details(), []int64{0, 0, 0}) || !reflect.DeepEqual(next.Details(), []int64{0, 1, 0}) {
		t.Fatalf("state changed: before %v next %v", before.Details(), next.Details())
	}
}
