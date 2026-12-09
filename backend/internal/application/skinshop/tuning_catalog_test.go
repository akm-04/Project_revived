package skinshop

import (
	"testing"
	"time"

	d "gxb.local/backend/v2/internal/domain/skinshop"
)

func TestTuningCatalogReplyResolvesEveryRow(t *testing.T) {
	now := time.Date(2026, 12, 7, 10, 30, 0, 0, time.UTC)
	factory := tuningCatalogReply(now, d.FactoryOverlay())
	if len(factory.Rows) != 262 {
		t.Fatalf("rows = %d, want 262", len(factory.Rows))
	}
	visible := 0
	for _, row := range factory.Rows {
		if row.VisibleNow {
			visible++
		}
	}
	if visible != 32 {
		t.Fatalf("factory visible rows = %d, want 32", visible)
	}
	if !factory.Rows[0].Stock || !factory.Rows[31].Stock || factory.Rows[32].Stock {
		t.Fatalf("stock flags = %v %v %v", factory.Rows[0].Stock, factory.Rows[31].Stock, factory.Rows[32].Stock)
	}
	if factory.WindowStart != 0 || factory.WindowEnd != 0 {
		t.Fatalf("factory window = %d..%d", factory.WindowStart, factory.WindowEnd)
	}
	if factory.Rows[0].Base.Crystal != 3888 || factory.Rows[16].Base.Fragment != 30 || factory.Rows[16].Base.Coin != 300 {
		t.Fatalf("base prices = %+v %+v", factory.Rows[0].Base, factory.Rows[16].Base)
	}
}

func TestTuningCatalogReplyModesAndOverrides(t *testing.T) {
	now := time.Date(2026, 12, 7, 10, 30, 0, 0, time.UTC)
	all := d.FactoryOverlay()
	all.Mode = d.ModeAllSkins
	reply := tuningCatalogReply(now, all)
	visible := 0
	for _, row := range reply.Rows {
		if row.VisibleNow {
			visible++
		}
	}
	if visible != 262 {
		t.Fatalf("all_skins visible rows = %d, want 262", visible)
	}

	disabled := d.FactoryOverlay()
	disabled.Disabled = []int64{1}
	reply = tuningCatalogReply(now, disabled)
	if reply.Rows[0].VisibleNow {
		t.Fatal("a disabled row is visible")
	}

	override := d.FactoryOverlay()
	override.GlobalDiscount = 10
	override.Currency = map[int64]int64{1: d.CurrencySkinCoin}
	override.Price = map[int64]int64{1: 1000}
	override.Discount = map[int64]int64{1: 50}
	reply = tuningCatalogReply(now, override)
	effective := reply.Rows[0].Effective
	if effective.Currency != d.CurrencySkinCoin || effective.Price != 500 || effective.Discount != 50 {
		t.Fatalf("row 1 effective = %+v", effective)
	}
	global := reply.Rows[1].Effective
	if global.Currency != d.CurrencyCrystal || global.Price != 4888*90/100 || global.Discount != 10 {
		t.Fatalf("row 2 effective = %+v", global)
	}
}

func TestTuningCatalogReplyCarriesTheAutoRotationWindow(t *testing.T) {
	now := time.Date(2026, 12, 7, 10, 30, 0, 0, time.UTC)
	overlay := d.FactoryOverlay()
	overlay.Mode = d.ModeAutoRotate
	overlay.Pinned = []int64{1}
	overlay.Rotation = d.Rotation{PeriodHours: 24, Seed: 7, Count: 5}
	reply := tuningCatalogReply(now, overlay)
	if reply.WindowStart != now.Truncate(24*time.Hour).Unix() || reply.WindowEnd-reply.WindowStart != 24*60*60 {
		t.Fatalf("window = %d..%d", reply.WindowStart, reply.WindowEnd)
	}
	visible := 0
	for _, row := range reply.Rows {
		if row.VisibleNow {
			visible++
		}
	}
	if visible != 6 {
		t.Fatalf("auto_rotate visible rows = %d, want 6", visible)
	}
}
