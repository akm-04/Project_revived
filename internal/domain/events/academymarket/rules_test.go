package academymarket

import (
	"errors"
	"testing"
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
