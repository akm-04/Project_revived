package academymarket

import (
	"errors"
	"math"
	"testing"

	"gxb.local/backend/v2/internal/foundation/eventwavee5"
)

func TestAcademyMarketCartLimits(t *testing.T) {
	item, found := Item(13)
	if !found || item.PersonalLimit != 30 || item.AllserverLimit != 1000 {
		t.Fatalf("slot 13 = %+v", item)
	}
	cart, err := AddToCart(Cart{}, 13, 2, 0, 0)
	if err != nil || cart[13] != 2 {
		t.Fatalf("add = %+v %v", cart, err)
	}
	if _, err := AddToCart(cart, 13, 29, 0, 0); !errors.Is(err, ErrRefused) {
		t.Fatalf("personal limit = %v", err)
	}
	if _, err := AddToCart(cart, 13, 1, 27, 0); err != nil {
		t.Fatalf("at personal limit = %v", err)
	}
	if _, err := AddToCart(Cart{}, 13, 2, 0, 999); !errors.Is(err, ErrRefused) {
		t.Fatalf("server limit = %v", err)
	}
	limited, _ := Item(1)
	if limited.PersonalLimit != 1 {
		t.Fatalf("slot 1 personal limit = %d", limited.PersonalLimit)
	}
	if _, err := AddToCart(Cart{}, 1, 2, 0, 0); !errors.Is(err, ErrRefused) {
		t.Fatalf("slot 1 limit = %v", err)
	}
	if _, err := AddToCart(Cart{}, 24, 1, 0, 0); !errors.Is(err, ErrInvalid) {
		t.Fatalf("unknown slot = %v", err)
	}
}

func TestAcademyMarketRemoveAndClear(t *testing.T) {
	cart := Cart{13: 3, 15: 1}
	next, err := RemoveFromCart(cart, 13, 2)
	if err != nil || next[13] != 1 || next[15] != 1 {
		t.Fatalf("remove = %+v %v", next, err)
	}
	empty, err := RemoveFromCart(next, 13, 5)
	if err != nil || len(empty) != 1 {
		t.Fatalf("remove all = %+v %v", empty, err)
	}
	if _, err := RemoveFromCart(empty, 13, 1); !errors.Is(err, ErrRefused) {
		t.Fatalf("remove absent = %v", err)
	}
	if len(ClearCart()) != 0 {
		t.Fatal("clear did not empty the cart")
	}
}

func TestAcademyMarketQuote(t *testing.T) {
	cases := map[int64]int64{900: 0, 1000: 100, 4999: 100, 5000: 800, 9999: 800, 10000: 2500, 20000: 3000}
	for gross, want := range cases {
		if got := TierDiscount(gross); got != want {
			t.Fatalf("TierDiscount(%d) = %d, want %d", gross, got, want)
		}
	}
	quote, err := QuoteBill(Cart{13: 1}, map[int64]int64{}, map[int64]int64{}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if quote.Gross != 700 || quote.Net != 700 || len(quote.Lines) != 1 || quote.Lines[0].Hero {
		t.Fatalf("quote = %+v", quote)
	}
}

func TestAcademyMarketCouponRules(t *testing.T) {
	if _, err := QuoteBill(Cart{}, nil, nil, 0); !errors.Is(err, ErrRefused) {
		t.Fatalf("empty cart = %v", err)
	}
	if _, err := QuoteBill(Cart{13: 1}, nil, nil, CouponMax+1); !errors.Is(err, ErrInvalid) {
		t.Fatalf("too many coupons = %v", err)
	}
	if _, err := QuoteBill(Cart{13: 1}, nil, nil, 1); !errors.Is(err, ErrRefused) {
		t.Fatalf("coupon under requirement = %v", err)
	}
	cart := Cart{19: 1}
	quote, err := QuoteBill(cart, nil, nil, 5)
	if err != nil {
		t.Fatal(err)
	}
	item, _ := Item(19)
	if quote.Gross != item.Price || quote.TierDiscount != 2500 || quote.CouponReduction != 500 {
		t.Fatalf("quote = %+v", quote)
	}
	if quote.Net != item.Price-2500-500 {
		t.Fatalf("net = %d", quote.Net)
	}
	if quote.Net < 0 {
		t.Fatal("negative net")
	}
}

// TestAcademyMarketQuoteRefusesOverflow proves an extreme price or quantity
// cannot wrap int64 into an undercharged bill.
func TestAcademyMarketQuoteRefusesOverflow(t *testing.T) {
	items := []eventwavee5.MarketItem{
		{ID: 1, ItemID: 50000001, Name: "Price Wrap", Num: 1, Price: math.MaxInt64, PersonalLimit: -1, AllserverLimit: -1},
		{ID: 2, ItemID: 50000002, Name: "Count Wrap", Num: math.MaxInt64, Price: 1, PersonalLimit: -1, AllserverLimit: -1},
		{ID: 3, ItemID: 50000003, Name: "Half A", Num: 1, Price: math.MaxInt64/2 + 1, PersonalLimit: -1, AllserverLimit: -1},
		{ID: 4, ItemID: 50000004, Name: "Half B", Num: 1, Price: math.MaxInt64/2 + 1, PersonalLimit: -1, AllserverLimit: -1},
	}
	cases := []struct {
		name string
		cart Cart
	}{
		{"price times quantity", Cart{1: 2}},
		{"item count times quantity", Cart{2: 2}},
		{"basket total", Cart{3: 1, 4: 1}},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			quote, err := QuoteBillWith(items, testCase.cart, map[int64]int64{}, map[int64]int64{}, 0)
			if !errors.Is(err, ErrRefused) {
				t.Fatalf("quote = %+v err = %v", quote, err)
			}
		})
	}
}

func TestAcademyMarketHeroLineIsHero(t *testing.T) {
	for _, slotID := range []int64{2, 4, 6, 8} {
		item, found := Item(slotID)
		if !found || !item.Hero {
			t.Fatalf("slot %d = %+v", slotID, item)
		}
		quote, err := QuoteBill(Cart{slotID: 1}, nil, nil, 0)
		if err != nil {
			t.Fatalf("slot %d quote err: %v", slotID, err)
		}
		if len(quote.Lines) != 1 || !quote.Lines[0].Hero || quote.Lines[0].ItemID != item.ItemID {
			t.Fatalf("slot %d hero line = %+v", slotID, quote.Lines)
		}
	}
}

func TestAcademyMarketCustomThreeSlotCatalogue(t *testing.T) {
	items := []eventwavee5.MarketItem{
		{ID: 1, ItemID: 50000001, Name: "Pack", Num: 5, Price: 1200, PersonalLimit: 2, AllserverLimit: 4},
		{ID: 2, ItemID: 10001035, Name: "Sonya", Num: 1, Price: 500, PersonalLimit: 1, AllserverLimit: -1, Hero: true},
		{ID: 3, ItemID: 40001023, Name: "Fanny", Num: 10, Price: 300, PersonalLimit: -1, AllserverLimit: -1},
	}
	states := ItemStatesWith(items, map[int64]int64{2: 1}, map[int64]int64{2: 3, 3: 1})
	self, ok := states["self_buy_times"].([]int64)
	if !ok || len(self) != 3 || self[0] != 0 || self[1] != 1 || self[2] != 0 {
		t.Fatalf("self_buy_times = %#v", states["self_buy_times"])
	}
	all, ok := states["all_buy_times"].([]int64)
	if !ok || len(all) != 3 || all[0] != 0 || all[1] != 3 || all[2] != 1 {
		t.Fatalf("all_buy_times = %#v", states["all_buy_times"])
	}
	cart, err := AddToCartWith(items, Cart{}, 1, 2, 0, 0)
	if err != nil || cart[1] != 2 {
		t.Fatalf("add = %+v %v", cart, err)
	}
	if _, err := AddToCartWith(items, Cart{}, 1, 3, 0, 0); !errors.Is(err, ErrRefused) {
		t.Fatalf("personal limit = %v", err)
	}
	if _, err := AddToCartWith(items, Cart{}, 4, 1, 0, 0); !errors.Is(err, ErrInvalid) {
		t.Fatalf("unknown slot = %v", err)
	}
	quote, err := QuoteBillWith(items, Cart{1: 2, 2: 1}, map[int64]int64{}, map[int64]int64{}, 0)
	if err != nil {
		t.Fatalf("quote: %v", err)
	}
	if quote.Gross != 2900 || quote.TierDiscount != 100 || quote.Net != 2800 {
		t.Fatalf("quote = %+v", quote)
	}
	if len(quote.Lines) != 2 || quote.Lines[0].ItemID != 50000001 || quote.Lines[0].Num != 10 || quote.Lines[0].Hero {
		t.Fatalf("line 1 = %+v", quote.Lines)
	}
	if quote.Lines[1].ItemID != 10001035 || quote.Lines[1].Num != 1 || !quote.Lines[1].Hero {
		t.Fatalf("line 2 = %+v", quote.Lines)
	}
	reply := ReplyWith(items, Cart{3: 1}, map[int64]int64{}, map[int64]int64{})
	cartInfo, ok := reply["cart_info"].(map[string]int64)
	if !ok || cartInfo["3"] != 1 {
		t.Fatalf("cart_info = %#v", reply["cart_info"])
	}
	replyStates, ok := reply["item_states"].(map[string]any)
	if !ok {
		t.Fatalf("item_states = %#v", reply["item_states"])
	}
	if _, ok := replyStates["self_buy_times"].([]int64); !ok {
		t.Fatalf("reply item_states = %#v", replyStates)
	}
}
