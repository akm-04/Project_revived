package eventpetgift

import (
	"errors"
	"fmt"
	"testing"
)

func testCatalog() Catalog {
	group := func(id int64, entries ...Drop) DropGroup { return DropGroup{GroupID: id, Entries: entries} }
	rows := make([]Row, 0, Rows)
	for id := int64(1); id <= Rows; id++ {
		row := Row{ID: id, GiftID: 90000000 + id, DiscountPrice: 100, VIPReq: 0, Limit: 1, Items: []Item{{ItemID: 50001001, ItemNum: 1}}}
		switch id {
		case 1:
			row.DropGroupID = GroupPetEssence
		case 2:
			row.DropGroupID = GroupPetGear
		case 4:
			row.Items = nil
			row.Mana = 100
		}
		rows = append(rows, row)
	}
	return Catalog{SchemaVersion: 1, ContractID: ContractID, ActivityID: ActivityID, DefaultDays: DefaultDays, Rows: rows,
		DropGroups: []DropGroup{
			group(GroupPetEssence, Drop{ItemID: 90001001, ItemNum: 10, Rate: 5000}, Drop{ItemID: 90001002, ItemNum: 10, Rate: 5000}),
			group(GroupPetGear, Drop{ItemID: 80001057, ItemNum: 1, Rate: 10000}),
		}}
}

func TestCatalogValidates(t *testing.T) {
	if err := testCatalog().Validate(); err != nil {
		t.Fatal(err)
	}
	cases := map[string]func(*Catalog){
		"row count":       func(c *Catalog) { c.Rows = c.Rows[:Rows-1] },
		"row order":       func(c *Catalog) { c.Rows[1].ID = 9 },
		"unlimited":       func(c *Catalog) { c.Rows[0].Limit = -2 },
		"zero limit":      func(c *Catalog) { c.Rows[0].Limit = 0 },
		"price":           func(c *Catalog) { c.Rows[0].DiscountPrice = 0 },
		"no reward":       func(c *Catalog) { c.Rows[3].Mana = 0 },
		"rate sum":        func(c *Catalog) { c.DropGroups[0].Entries[0].Rate = RateTotal },
		"missing group":   func(c *Catalog) { c.DropGroups = c.DropGroups[1:] },
		"unexpected drop": func(c *Catalog) { c.Rows[2].DropGroupID = GroupPetGear },
	}
	for name, mutate := range cases {
		catalog := testCatalog()
		mutate(&catalog)
		if err := catalog.Validate(); !errors.Is(err, ErrUnavailable) {
			t.Fatalf("%s: err = %v", name, err)
		}
	}
}

func TestDrawIsDeterministicAndCoversTheGroup(t *testing.T) {
	group, _ := testCatalog().GroupOf(GroupPetEssence)
	first, err := Draw(group, "operation-1", 1)
	if err != nil {
		t.Fatal(err)
	}
	again, _ := Draw(group, "operation-1", 1)
	if first != again {
		t.Fatalf("draw not deterministic: %#v vs %#v", first, again)
	}
	seen := make(map[int64]int, len(group.Entries))
	for index := 0; index < 2000; index++ {
		drop, err := Draw(group, fmt.Sprintf("operation-%d", index), 1)
		if err != nil {
			t.Fatal(err)
		}
		seen[drop.ItemID]++
	}
	if len(seen) != len(group.Entries) {
		t.Fatalf("draw never selected every entry: %v", seen)
	}
	for _, count := range seen {
		if count < 800 || count > 1200 {
			t.Fatalf("draw distribution far from weight: %v", seen)
		}
	}
	if _, err := Draw(group, "", 1); err == nil {
		t.Fatal("empty operation id accepted")
	}
	if _, err := Draw(group, "operation-1", 0); err == nil {
		t.Fatal("zero ordinal accepted")
	}
}
