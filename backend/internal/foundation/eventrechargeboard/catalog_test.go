package eventrechargeboard

import (
	"encoding/json"
	"errors"
	"testing"
)

// fixtureCatalog builds a catalog that satisfies the pinned source census. The
// reward lines are deliberately simple; line-shape rules get their own cases.
func fixtureCatalog() Catalog {
	c := Catalog{SchemaVersion: SchemaVersion, ContractID: ContractID}
	for _, activity := range expected {
		built := Activity{ActivityID: activity.id, DefaultDays: activity.days}
		for _, row := range activity.rows {
			choices := make([]Choice, 0, row.arity)
			for position := 0; position < row.arity; position++ {
				choices = append(choices, Choice{
					GiftID: 90000000 + row.id*100 + int64(position),
					Lines:  []RewardLine{{Kind: KindItem, ItemID: 50001013, Amount: 1}},
				})
			}
			built.Rows = append(built.Rows, Row{ID: row.id, Day: row.day, Threshold: row.threshold, Choices: choices})
		}
		c.Activities = append(c.Activities, built)
	}
	return c
}

func cloneCatalog(t *testing.T, c Catalog) Catalog {
	t.Helper()
	raw, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	var out Catalog
	if err = json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestCatalogValidateAndLookup(t *testing.T) {
	c := fixtureCatalog()
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	board, ok := c.Board(PetDayActivityID)
	if !ok || board.DefaultDays != PetDayDefaultDays {
		t.Fatal(ok, board)
	}
	sparse, ok := board.RowOf(8)
	if !ok || sparse.Day != 3 || sparse.Threshold != 300 || len(sparse.Choices) != 10 {
		t.Fatal(ok, sparse)
	}
	if _, ok := board.RowOf(7); ok {
		t.Fatal("row 7 must stay absent")
	}
	if _, ok := c.Board(1102); ok {
		t.Fatal("existing 1102 board does not belong to this catalogue")
	}
}

func TestCatalogRejectsMalformedShapes(t *testing.T) {
	cases := []struct {
		name string
		edit func(*Catalog)
	}{
		{"schema", func(c *Catalog) { c.SchemaVersion = 2 }},
		{"contract", func(c *Catalog) { c.ContractID = "other" }},
		{"activity order", func(c *Catalog) { c.Activities[0], c.Activities[1] = c.Activities[1], c.Activities[0] }},
		{"activity days", func(c *Catalog) { c.Activities[0].DefaultDays = 4 }},
		{"row id", func(c *Catalog) { c.Activities[0].Rows[1].ID = 3 }},
		{"row day", func(c *Catalog) { c.Activities[0].Rows[2].Day = 2 }},
		{"threshold", func(c *Catalog) { c.Activities[1].Rows[0].Threshold = 101 }},
		{"arity", func(c *Catalog) { c.Activities[2].Rows[0].Choices = c.Activities[2].Rows[0].Choices[:9] }},
		{"empty choices", func(c *Catalog) { c.Activities[0].Rows[0].Choices = nil }},
		{"gift id", func(c *Catalog) { c.Activities[0].Rows[0].Choices[0].GiftID = 0 }},
		{"no lines", func(c *Catalog) { c.Activities[0].Rows[0].Choices[0].Lines = nil }},
		{"kind", func(c *Catalog) { c.Activities[0].Rows[0].Choices[0].Lines[0].Kind = "random" }},
		{"amount", func(c *Catalog) { c.Activities[0].Rows[0].Choices[0].Lines[0].Amount = 0 }},
		{"item resource", func(c *Catalog) { c.Activities[0].Rows[0].Choices[0].Lines[0].ResourceKey = ResourceMana }},
		{"hero amount", func(c *Catalog) {
			line := &c.Activities[0].Rows[0].Choices[0].Lines[0]
			line.Kind, line.ItemID, line.Amount = KindHero, 10001007, 2
		}},
		{"currency item", func(c *Catalog) {
			line := &c.Activities[0].Rows[0].Choices[0].Lines[0]
			line.Kind, line.ResourceKey = KindCurrency, ResourceMana
		}},
		{"currency key", func(c *Catalog) {
			line := &c.Activities[0].Rows[0].Choices[0].Lines[0]
			line.Kind, line.ItemID, line.ResourceKey = KindCurrency, 0, "energy"
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := cloneCatalog(t, fixtureCatalog())
			tc.edit(&c)
			if err := c.Validate(); !errors.Is(err, ErrUnavailable) && err != nil {
				t.Fatalf("unexpected error type: %v", err)
			} else if err == nil {
				t.Fatal("malformed catalogue accepted")
			}
		})
	}
}

func TestCatalogAcceptsManaAndCrystalCurrencyLines(t *testing.T) {
	c := fixtureCatalog()
	c.Activities[1].Rows[0].Choices[0].Lines = []RewardLine{
		{Kind: KindItem, ItemID: 50001046, Amount: 3},
		{Kind: KindCurrency, ResourceKey: ResourceMana, Amount: 20000},
		{Kind: KindCurrency, ResourceKey: ResourceCrystal, Amount: 7},
	}
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
}
