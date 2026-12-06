package wavee10h

import (
	"errors"
	"strings"
	"testing"
)

func TestFireworkTablesAndHelpers(t *testing.T) {
	if row, found := FireworkTypeOf(2); !found || row.ItemID != 50001166 || row.SendTickets != 100 || row.ShotTickets != 10 {
		t.Fatalf("type 2 = %#v", row)
	}
	if row, found := FireworkTypeByItem(50001167); !found || row.ID != 3 {
		t.Fatalf("item type = %#v", row)
	}
	if _, found := FireworkTypeOf(4); found {
		t.Fatal("type 4 must not exist")
	}
	if row, found := FireworkShopRowOf(18); !found || row.GiftID != 777006 || row.Tickets != 60 || row.BuyLimit != 40 {
		t.Fatalf("shop row 18 = %#v", row)
	}
	if row, found := FireworkShopRowOf(9); !found || row.GiftID != 90001496 || row.BuyLimit != 80 {
		t.Fatalf("shop row 9 = %#v", row)
	}
	if _, found := FireworkShopRowOf(19); found {
		t.Fatal("shop row 19 must not exist")
	}
	if len(FireworkShopGiftIDs()) != 18 || len(FireworkFeverGiftIDs()) != 5 || len(YuanxiaoGiftIDs()) != 2 {
		t.Fatalf("gift ids = %v / %v", FireworkShopGiftIDs(), YuanxiaoGiftIDs())
	}
	if row, found := YuanxiaoAwardOf(2); !found || row.GiftID != 90001594 {
		t.Fatalf("yuanxiao award = %#v", row)
	}
}

func TestFireworkSharedFireIDPacksPlayerAndSendOrdinal(t *testing.T) {
	if got := FireworkSharedFireID(1, 2); got == FireworkSharedFireID(2, 2) || got == FireworkSharedFireID(1, 1) {
		t.Fatalf("packed id %d is not distinct", got)
	}
	if got := FireworkSharedFireID(1, 2); got != 1<<FireworkFireIDShift|2 {
		t.Fatalf("packed id = %d", got)
	}
	if got := FireworkSharedFireID(1000, FireworkFiresLimit); got >= 1<<53 {
		t.Fatalf("packed id %d loses float precision", got)
	}
}

func TestFireworkHeatTicketsAndLevel(t *testing.T) {
	units := map[int64]int64{1: 2, 2: 3, 3: 1}
	if got := FireworkFever(units); got != 2*1+3*2+1*7 {
		t.Fatalf("fever = %d", got)
	}
	if got := FireworkSendTickets(units); got != 2*20+3*100+1*600 {
		t.Fatalf("send tickets = %d", got)
	}
	successes := map[int64]int64{1: 1, 2: 2, 3: 1}
	if got := FireworkPhotoTickets(successes); got != 1*2+2*10+1*60 {
		t.Fatalf("photo tickets = %d", got)
	}
	// Two row-10 redemptions cost 132 tickets.
	purchases := map[int64]int64{10: 2}
	if got := FireworkTicketSpent(purchases); got != 132 {
		t.Fatalf("spent = %d", got)
	}
	if got := FireworkTicketBalance(units, successes, purchases); got != (40+300+600)+(2+20+60)-132 {
		t.Fatalf("balance = %d", got)
	}
	if got := FireworkTicketBalance(nil, nil, map[int64]int64{10: 1}); got != 0 {
		t.Fatalf("negative balance = %d, want 0", got)
	}
	cases := map[int64]int64{0: 1, 999: 1, 1000: 2, 2499: 2, 2500: 3, 4499: 3, 4500: 4, 6999: 4, 7000: 5, 9999: 5, 10000: 6, 50000: 6}
	for fever, want := range cases {
		if got := FireworkLevel(fever); got != want {
			t.Fatalf("level(%d) = %d, want %d", fever, got, want)
		}
	}
}

func TestFireworkPhotoChancesAndExchangeString(t *testing.T) {
	if got := FireworkRemainingPhotos(0, 0); got != 5 {
		t.Fatalf("free photos = %d, want 5", got)
	}
	if got := FireworkRemainingPhotos(2, 0); got != 7 {
		t.Fatalf("extra photos = %d, want 7", got)
	}
	if got := FireworkRemainingPhotos(100, 0); got != 10 {
		t.Fatalf("capped photos = %d, want 10", got)
	}
	if got := FireworkRemainingPhotos(0, 5); got != 0 {
		t.Fatalf("used photos = %d, want 0", got)
	}
	if got := FireworkPhotoTimes(0, 0); got != 5 {
		t.Fatalf("photo_times = %d, want 5", got)
	}
	if got := FireworkPhotoTimes(0, 5); got != 10 {
		t.Fatalf("used photo_times = %d, want 10", got)
	}
	text := FireworkExchangeTimes(map[int64]int64{1: 2, 18: 4})
	if parts := strings.Split(text, "|"); len(parts) != 18 {
		t.Fatalf("exchange times = %q (%d parts)", text, len(parts))
	}
	if text[:2] != "2|" || text[len(text)-2:] != "|4" {
		t.Fatalf("exchange times = %q", text)
	}
}

func TestPhotoSucceededUsesTheBloomWindow(t *testing.T) {
	first, _ := FireworkTypeOf(1)
	if PhotoSucceeded(first, []float64{0.1, 0.2}) {
		t.Fatal("pre-bloom time must fail")
	}
	if !PhotoSucceeded(first, []float64{0.1, 0.9}) {
		t.Fatal("middle stage must succeed")
	}
	if PhotoSucceeded(first, []float64{1.1}) {
		t.Fatal("end stage is exclusive")
	}
	third, _ := FireworkTypeOf(3)
	if !PhotoSucceeded(third, []float64{2.0, 3.29}) {
		t.Fatal("grand firework bloom must succeed")
	}
}

func TestYuanxiaoRules(t *testing.T) {
	if got := YuanxiaoTimes(0); got != 10 {
		t.Fatalf("times = %d", got)
	}
	if got := YuanxiaoTimes(4); got != 6 {
		t.Fatalf("times after 4 = %d", got)
	}
	if got := YuanxiaoTimes(12); got != 0 {
		t.Fatalf("times after 12 = %d", got)
	}
	if got := YuanxiaoPots([YuanxiaoPotCount]int64{}); got != "0|0|0|0|0|0" {
		t.Fatalf("empty pots = %q", got)
	}
	if got := YuanxiaoPots([YuanxiaoPotCount]int64{1700000000, 0, 0, 0, 0, 1700000123}); got != "1700000000|0|0|0|0|1700000123" {
		t.Fatalf("pots = %q", got)
	}
	if !YuanxiaoCookReady(1000, 1600) || YuanxiaoCookReady(1000, 1599) || YuanxiaoCookReady(0, 5000) {
		t.Fatal("cook readiness")
	}
	if err := YuanxiaoPotIndex(0); !errors.Is(err, ErrInvalid) {
		t.Fatalf("pot 0 err = %v", err)
	}
	if err := YuanxiaoPotIndex(7); !errors.Is(err, ErrInvalid) {
		t.Fatalf("pot 7 err = %v", err)
	}
	if err := YuanxiaoPotIndex(6); err != nil {
		t.Fatalf("pot 6 err = %v", err)
	}
}

func TestShopAndSendGates(t *testing.T) {
	row, _ := FireworkShopRowOf(1)
	if err := FireworkShopPurchaseAllowed(row, 0, 66); err != nil {
		t.Fatalf("allowed = %v", err)
	}
	if err := FireworkShopPurchaseAllowed(row, 0, 65); !errors.Is(err, ErrRefused) {
		t.Fatalf("short tickets = %v", err)
	}
	if err := FireworkShopPurchaseAllowed(row, 10, 100000); !errors.Is(err, ErrRefused) {
		t.Fatalf("limit = %v", err)
	}
	unlimited, _ := FireworkShopRowOf(10)
	if err := FireworkShopPurchaseAllowed(unlimited, 9999, 100000); err != nil {
		t.Fatalf("unlimited = %v", err)
	}
	if _, err := FireworkSendAllowed(1, 0); !errors.Is(err, ErrInvalid) {
		t.Fatalf("send 0 = %v", err)
	}
	if _, err := FireworkSendAllowed(1, 1000); !errors.Is(err, ErrInvalid) {
		t.Fatalf("send 1000 = %v", err)
	}
	if row, err := FireworkSendAllowed(3, 999); err != nil || row.ItemID != 50001167 {
		t.Fatalf("send 999 = %#v, %v", row, err)
	}
}
