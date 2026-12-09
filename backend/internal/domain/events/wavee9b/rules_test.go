package wavee9b

import (
	"errors"
	"testing"
	"time"
)

func TestShopTableMatchesClient(t *testing.T) {
	rows := ShopRows()
	if len(rows) != ShopRowCount {
		t.Fatalf("rows = %d, want %d", len(rows), ShopRowCount)
	}
	first, found := ShopRowOf(1)
	if !found || first.ItemID != 10001271 || first.DollCost != 350 || !first.Hero || first.BuyLimit != 1 {
		t.Fatalf("row 1 = %+v, %v", first, found)
	}
	sixteen, _ := ShopRowOf(16)
	if sixteen.ItemID != 50001343 || sixteen.ItemNum != 100 || sixteen.BuyLimit != -1 {
		t.Fatalf("row 16 = %+v", sixteen)
	}
	if _, found := ShopRowOf(23); found {
		t.Fatal("row 23 must not exist")
	}
}

func TestShopCountsAndBuyLimit(t *testing.T) {
	records := []Record{
		{Tier: 11, Period: BuyPeriod(3, "a"), Choice: 1},
		{Tier: 11, Period: BuyPeriod(2, "b"), Choice: 1},
		{Tier: 1, Period: BuyPeriod(1, "c"), Choice: 1},
		{Tier: 99, Period: BuyPeriod(1, "d"), Choice: 1},
		{Tier: 11, Period: "buy:junk", Choice: 1},
	}
	counts := ShopCounts(records)
	if counts[10] != 5 || counts[0] != 1 {
		t.Fatalf("counts = %v", counts)
	}
	row, _ := ShopRowOf(11)
	if err := ValidateBuy(row, 1, 5); !errors.Is(err, ErrRefused) {
		t.Fatalf("limit error = %v", err)
	}
	if err := ValidateBuy(row, 0, 0); !errors.Is(err, ErrRefused) {
		t.Fatalf("zero quantity error = %v", err)
	}
	if err := ValidateBuy(row, 2, 3); err != nil {
		t.Fatalf("legal quantity refused: %v", err)
	}
	unlimited, _ := ShopRowOf(13)
	if err := ValidateBuy(unlimited, MaxPurchase, 1000000); err != nil {
		t.Fatalf("unlimited row refused: %v", err)
	}
	details := DollDetails(counts)
	vector, ok := details["is_awarded"].([]int64)
	if !ok || len(vector) != ShopRowCount || vector[10] != 5 {
		t.Fatalf("details = %#v", details)
	}
}

func TestMultiskinPriceAndSpend(t *testing.T) {
	row, _ := SellRowOf(1)
	if got := Price(row, DiscountChoiceNone); got != 2888 {
		t.Fatalf("full price = %d", got)
	}
	if got := Price(row, DiscountChoiceNormal); got != 2022 {
		t.Fatalf("7%% price = %d", got)
	}
	if got := Price(row, DiscountChoiceSuper); got != 1444 {
		t.Fatalf("5%% price = %d", got)
	}
	if choice, ok := DiscountChoice(NormalDiscountItemID); !ok || choice != DiscountChoiceNormal {
		t.Fatalf("normal choice = %d %v", choice, ok)
	}
	if _, ok := DiscountChoice(12345); ok {
		t.Fatal("unknown coupon accepted")
	}
	if DiscountItem(DiscountChoiceNormal) != NormalDiscountItemID {
		t.Fatal("normal coupon id")
	}
	records := []Record{
		{Tier: 1, Choice: DiscountChoiceNormal},
		{Tier: 5, Choice: DiscountChoiceNone},
	}
	spent, err := SpentPoints(records)
	if err != nil || spent != 2022+1688 {
		t.Fatalf("spent = %d, %v", spent, err)
	}
	without, err := SpentPointsExcept(records, 1)
	if err != nil || without != 1688 {
		t.Fatalf("spent except = %d, %v", without, err)
	}
	if got := PointBalance(5000, spent); got != 5000-(2022+1688) {
		t.Fatalf("balance = %d", got)
	}
	if got := PointBalance(10, 20); got != 0 {
		t.Fatalf("floor balance = %d", got)
	}
}

func TestMysteryCountdown(t *testing.T) {
	created := time.Unix(1000, 0).UTC()
	if MysteryClaimable(created, created.Add(86399*time.Second)) {
		t.Fatal("claimable one second early")
	}
	if !MysteryClaimable(created, created.Add(86400*time.Second)) {
		t.Fatal("not claimable at the boundary")
	}
	details := MysteryDetails(created, false)
	if details["create_time"] != int64(1000) || details["is_award"] != int64(0) || details["is_awarded"] != int64(0) {
		t.Fatalf("details = %#v", details)
	}
}

func TestChargeSkinDetails(t *testing.T) {
	details := ChargeSkinDetails(12000, false)
	if details["charge"] != int64(12000) || details["is_awarded"] != int64(0) {
		t.Fatalf("details = %#v", details)
	}
	if ChargeSkinThreshold != 11888 || ChargeSkinGiftID != 99091005 {
		t.Fatal("client threshold or gift drifted")
	}
}

func TestValidateExchange(t *testing.T) {
	if got, err := ValidateExchange(10001092, 10001100, 4); err != nil || got != 2 {
		t.Fatalf("4 stones = %d, %v", got, err)
	}
	for _, test := range []struct {
		source, target, stones int64
	}{
		{10001092, 10001092, 2},
		{10001092, 10001100, 3},
		{10001092, 10001100, 0},
		{99999999, 10001100, 2},
	} {
		if _, err := ValidateExchange(test.source, test.target, test.stones); err == nil {
			t.Fatalf("exchange %+v accepted", test)
		}
	}
	if !IsExchangeHero(10001067) || IsExchangeHero(10001001) {
		t.Fatal("exchange hero list drifted")
	}
}

func TestValidateExchangeSource(t *testing.T) {
	if err := ValidateExchangeSource(true, MinExchangeStar); err != nil {
		t.Fatalf("five-star owned source refused: %v", err)
	}
	if err := ValidateExchangeSource(true, MinExchangeStar-1); err == nil {
		t.Fatal("four-star source accepted")
	}
	if err := ValidateExchangeSource(false, MinExchangeStar); err == nil {
		t.Fatal("unowned source accepted")
	}
}
