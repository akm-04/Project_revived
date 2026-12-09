package workplace

import "testing"

func spPurchaseCatalog() Catalog {
	costs := []int64{50, 50, 100, 100, 100, 100, 200, 200, 200, 400, 400, 400, 400, 1000}
	for len(costs) < 330 {
		costs = append(costs, 1000)
	}
	catalog := Catalog{SPPurchase: SPPurchase{Amount: 10, Limit: 50, Costs: costs}}
	for level := int64(0); level < 16; level++ {
		catalog.VIP = append(catalog.VIP, Rate{Numerator: 1, Denominator: 1, TreasureNumSP: level + 1})
	}
	return catalog
}

func TestSPBuyCostSelectsTheDayOrdinal(t *testing.T) {
	catalog := spPurchaseCatalog()
	for _, tc := range []struct {
		ordinal int64
		cost    int64
	}{
		{1, 50},
		{2, 50},
		{3, 100},
		{14, 1000},
		{15, 1000},
		{331, 1000},
		{9007199254740991, 1000},
	} {
		cost, err := catalog.SPBuyCost(tc.ordinal)
		if err != nil || cost != tc.cost {
			t.Fatalf("ordinal %d cost %d %v, want %d", tc.ordinal, cost, err, tc.cost)
		}
	}
	for _, ordinal := range []int64{0, -1} {
		if _, err := catalog.SPBuyCost(ordinal); err != ErrInvalid {
			t.Fatalf("ordinal %d accepted: %v", ordinal, err)
		}
	}
}

func TestSPBuyLimitFollowsVIPLevel(t *testing.T) {
	catalog := spPurchaseCatalog()
	for level := int64(0); level < 16; level++ {
		limit, err := catalog.SPBuyLimit(level)
		if err != nil || limit != level+1 {
			t.Fatalf("VIP %d limit %d %v, want %d", level, limit, err, level+1)
		}
	}
	for _, level := range []int64{-1, 16} {
		if _, err := catalog.SPBuyLimit(level); err != ErrInvalid {
			t.Fatalf("VIP %d accepted: %v", level, err)
		}
	}
}
