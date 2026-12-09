package skinshop

import (
	"testing"
	"time"
)

func TestCatalogCompilesStockAndEverySkin(t *testing.T) {
	catalog := DefaultCatalog()
	if catalog.Len() != 262 {
		t.Fatalf("catalog rows = %d, want 262", catalog.Len())
	}
	first, ok := catalog.Row(1)
	if !ok || first.ItemID != 50001096 || first.Crystal != 3888 || first.ModelID != 40001047 || first.HeroID != 10001047 {
		t.Fatalf("row 1 = %+v", first)
	}
	added, ok := catalog.Row(33)
	if !ok || added.ItemID != 50000000 || added.ModelID != 40001144 || added.HeroID != 10001144 || added.Fragment != 25 || added.Coin != 250 {
		t.Fatalf("row 33 = %+v", added)
	}
	last, ok := catalog.Row(262)
	if !ok || last.ItemID != 50005248 {
		t.Fatalf("row 262 = %+v", last)
	}
}

func TestResolveModes(t *testing.T) {
	catalog := DefaultCatalog()
	now := time.Date(2026, 12, 7, 10, 30, 0, 0, time.UTC)
	stock := Resolve(now, FactoryOverlay(), catalog)
	if stock.Mode != ModeStockOnly || len(stock.VisibleIDs) != 32 || stock.VisibleIDs[31] != 32 {
		t.Fatalf("stock view = %+v", stock)
	}
	all := FactoryOverlay()
	all.Mode = ModeAllSkins
	if got := len(Resolve(now, all, catalog).VisibleIDs); got != 262 {
		t.Fatalf("all_skins visible = %d", got)
	}
	manual := FactoryOverlay()
	manual.Mode = ModeManual
	manual.Pinned = []int64{2, 5}
	manual.Disabled = []int64{5}
	if err := manual.Validate(catalog); err == nil {
		t.Fatal("pinned and disabled overlap accepted")
	}
	manual.Disabled = nil
	view := Resolve(now, manual, catalog)
	if len(view.VisibleIDs) != 2 || view.VisibleIDs[0] != 2 || view.VisibleIDs[1] != 5 {
		t.Fatalf("manual visible = %v", view.VisibleIDs)
	}
}

func TestAutoRotationIsDeterministicAndWindowBounded(t *testing.T) {
	catalog := DefaultCatalog()
	overlay := FactoryOverlay()
	overlay.Mode = ModeAutoRotate
	overlay.Pinned = []int64{1}
	overlay.Disabled = []int64{33}
	overlay.Rotation = Rotation{PeriodHours: 24, Seed: 7, Count: 5}
	if err := overlay.Validate(catalog); err != nil {
		t.Fatalf("validate: %v", err)
	}
	early := time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC)
	late := time.Date(2026, 12, 7, 23, 59, 59, 0, time.UTC)
	next := time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)
	first := Resolve(early, overlay, catalog)
	same := Resolve(late, overlay, catalog)
	shifted := Resolve(next, overlay, catalog)
	if len(first.VisibleIDs) != 6 {
		t.Fatalf("auto visible = %v", first.VisibleIDs)
	}
	if !first.WindowStart.Equal(early) || !first.WindowEnd.Equal(next) {
		t.Fatalf("window = %s..%s", first.WindowStart, first.WindowEnd)
	}
	if compareIDs(first.VisibleIDs, same.VisibleIDs) != 0 {
		t.Fatalf("same window differs: %v vs %v", first.VisibleIDs, same.VisibleIDs)
	}
	for _, id := range first.VisibleIDs {
		if id == 33 {
			t.Fatal("disabled row is visible")
		}
	}
	found := false
	for _, id := range first.VisibleIDs {
		if id == 1 {
			found = true
		}
	}
	if !found {
		t.Fatal("pinned row is not visible")
	}
	if compareIDs(first.VisibleIDs, shifted.VisibleIDs) == 0 {
		t.Fatalf("rotation did not shift at the window boundary: %v", first.VisibleIDs)
	}
}

func compareIDs(left, right []int64) int {
	if len(left) != len(right) {
		return -1
	}
	for index := range left {
		if left[index] != right[index] {
			return -1
		}
	}
	return 0
}

func TestValidateRejectsInvalidDocuments(t *testing.T) {
	catalog := DefaultCatalog()
	cases := []Overlay{
		{Revision: 1, Mode: "nope"},
		{Revision: 1, Mode: ModeStockOnly, GlobalDiscount: 91},
		{Revision: 1, Mode: ModeStockOnly, Disabled: []int64{999}},
		{Revision: 1, Mode: ModeStockOnly, Discount: map[int64]int64{1: 91}},
		{Revision: 1, Mode: ModeStockOnly, Price: map[int64]int64{1: 0}},
		{Revision: 1, Mode: ModeStockOnly, Currency: map[int64]int64{1: 99}},
		{Revision: 1, Mode: ModeStockOnly, Currency: map[int64]int64{1: CurrencySkinFragment}, Price: map[int64]int64{1: 100}},
		{Revision: 1, Mode: ModeStockOnly, Currency: map[int64]int64{1: CurrencySkinCoin}},
		{Revision: 1, Mode: ModeAutoRotate, Rotation: Rotation{PeriodHours: 0, Count: 1}},
		{Revision: 1, Mode: ModeAutoRotate, Rotation: Rotation{PeriodHours: 24, Count: 0}},
		{Revision: 1, Mode: ModeStockOnly, Pinned: []int64{1}, Disabled: []int64{1}},
	}
	for index, overlay := range cases {
		if err := overlay.Validate(catalog); err == nil {
			t.Fatalf("case %d accepted: %+v", index, overlay)
		}
	}
	good := FactoryOverlay()
	good.Currency = map[int64]int64{1: CurrencySkinCoin, 2: CurrencyCrystal}
	good.Price = map[int64]int64{1: 1000}
	good.Discount = map[int64]int64{1: 50}
	if err := good.Validate(catalog); err != nil {
		t.Fatalf("valid overlay refused: %v", err)
	}
}

func TestEffectivePriceAppliesCurrencyPriceAndDiscount(t *testing.T) {
	catalog := DefaultCatalog()
	row, _ := catalog.Row(1)
	overlay := FactoryOverlay()
	overlay.GlobalDiscount = 10
	price, err := EffectivePrice(row, overlay, CurrencyCrystal)
	if err != nil || price != 3888*90/100 {
		t.Fatalf("global discount price = %d err=%v", price, err)
	}
	overlay.Price = map[int64]int64{1: 1000}
	overlay.Discount = map[int64]int64{1: 50}
	price, err = EffectivePrice(row, overlay, CurrencyCrystal)
	if err != nil || price != 500 {
		t.Fatalf("row override price = %d err=%v", price, err)
	}
	overlay.Currency = map[int64]int64{1: CurrencySkinCoin}
	overlay.GlobalDiscount = 0
	overlay.Price = nil
	overlay.Discount = nil
	if _, err = EffectivePrice(row, overlay, CurrencySkinCoin); !errorsIs(err, ErrRefused) {
		t.Fatalf("skin_coin without a price override err = %v", err)
	}
	overlay.Price = map[int64]int64{1: 250}
	if price, err = EffectivePrice(row, overlay, CurrencySkinCoin); err != nil || price != 250 {
		t.Fatalf("skin_coin override price = %d err=%v", price, err)
	}
	if _, err = EffectivePrice(row, overlay, CurrencyCrystal); !errorsIs(err, ErrRefused) {
		t.Fatalf("crystal while country override is skin_coin err = %v", err)
	}
}

func errorsIs(err, target error) bool { return err == target }
