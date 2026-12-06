package wavee8f

import (
	"errors"
	"reflect"
	"testing"
)

func TestTableRowIsTheClientSkinWarmUpRow(t *testing.T) {
	row := tableRow
	if row.Price != 4288 || row.Recharge != 300 || row.ExDiscount != 600 {
		t.Fatalf("row = %#v", row)
	}
	if !reflect.DeepEqual(row.HeatPoints, []int64{500, 1000, 1500, 2000}) {
		t.Fatalf("heat points = %v", row.HeatPoints)
	}
	if !reflect.DeepEqual(row.DiscountPoints, []int64{9000, 8000, 7000, 6000}) {
		t.Fatalf("discount points = %v", row.DiscountPoints)
	}
	if row.HeatPointIncrease != 3 {
		t.Fatalf("heat increase = %d", row.HeatPointIncrease)
	}
	if gift, ok := GiftID(PreorderActivityID); !ok || gift != 90094001 {
		t.Fatalf("1189 gift = %d %v", gift, ok)
	}
	if gift, ok := GiftID(SaleActivityID); !ok || gift != 90094002 {
		t.Fatalf("1190 gift = %d %v", gift, ok)
	}
	if _, ok := GiftID(1191); ok {
		t.Fatal("1191 must not resolve a skin warm-up gift")
	}
}

func TestTotalHeatMultipliesTheServerChargeByTheTableIncrease(t *testing.T) {
	for _, test := range []struct {
		charge int64
		want   int64
	}{{-5, 0}, {0, 0}, {300, 900}, {500, 1500}, {2000, 6000}} {
		if got := TotalHeat(test.charge); got != test.want {
			t.Fatalf("TotalHeat(%d) = %d, want %d", test.charge, got, test.want)
		}
	}
}

func TestDiscountFollowsTheClientFloorOfRatioTimesFour(t *testing.T) {
	for _, test := range []struct {
		heat int64
		want int64
	}{{-1, 10000}, {0, 10000}, {499, 10000}, {500, 9000}, {999, 9000}, {1000, 8000}, {1499, 8000}, {1500, 7000}, {1999, 7000}, {2000, 6000}, {99999, 6000}} {
		if got := DiscountBasisPoints(test.heat); got != test.want {
			t.Fatalf("DiscountBasisPoints(%d) = %d, want %d", test.heat, got, test.want)
		}
	}
	if got := ServerDiscount(1500); got != 0.7 {
		t.Fatalf("ServerDiscount(1500) = %v", got)
	}
	if got := ServerDiscount(0); got != 1 {
		t.Fatalf("ServerDiscount(0) = %v", got)
	}
}

func TestSalePriceUsesTheClientFloorMinusTheBookingDiscount(t *testing.T) {
	if got := FinalPrice(1500, false); got != 3001 {
		t.Fatalf("FinalPrice without booking = %d, want floor(4288*0.7)", got)
	}
	if got := FinalPrice(1500, true); got != 2401 {
		t.Fatalf("FinalPrice with booking = %d, want 3001-600", got)
	}
	if got := FinalPrice(0, true); got != 3688 {
		t.Fatalf("FinalPrice at no discount = %d, want 4288-600", got)
	}
}

func TestPreorderDetailsProjectHeatAndBaseInfo(t *testing.T) {
	details, err := Details(PreorderActivityID, Facts{TotalHeat: 1500, PlayerCharge: 500})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]any{
		"total_heat": int64(1500),
		"base_info": map[string]any{
			"is_award":     int64(0),
			"is_order":     int64(1),
			"total_charge": int64(500),
		},
	}
	if !reflect.DeepEqual(details, want) {
		t.Fatalf("1189 details = %#v, want %#v", details, want)
	}
	claimed, err := Details(PreorderActivityID, Facts{TotalHeat: 1500, PlayerCharge: 500, Claimed: true})
	if err != nil {
		t.Fatal(err)
	}
	if base := claimed["base_info"].(map[string]any); base["is_award"] != int64(1) || base["is_order"] != int64(1) {
		t.Fatalf("1189 claimed base_info = %#v", base)
	}
	if len(claimed) != 2 {
		t.Fatalf("1189 details carries %d keys: %#v", len(claimed), claimed)
	}
}

func TestSaleDetailsProjectDiscountAndCharge(t *testing.T) {
	details, err := Details(SaleActivityID, Facts{TotalHeat: 1500, PlayerCharge: 5000, PreorderCharge: 500})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]any{
		"server_discount":   0.7,
		"preorder_discount": int64(600),
		"base_info": map[string]any{
			"is_award": int64(0),
			"charge":   int64(5000),
		},
	}
	if !reflect.DeepEqual(details, want) {
		t.Fatalf("1190 details = %#v, want %#v", details, want)
	}
	unbooked, err := Details(SaleActivityID, Facts{TotalHeat: 1500, PlayerCharge: 0})
	if err != nil {
		t.Fatal(err)
	}
	if unbooked["preorder_discount"] != int64(0) || unbooked["server_discount"] != 0.7 {
		t.Fatalf("1190 unbooked details = %#v", unbooked)
	}
	if _, err := Details(1188, Facts{}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("unknown activity error = %v", err)
	}
}

func TestPreorderEligibilityNeedsTheBookingChargeAndNoClaim(t *testing.T) {
	if err := Eligible(PreorderActivityID, Facts{PlayerCharge: 299}); !errors.Is(err, ErrRefused) {
		t.Fatalf("299 charged error = %v", err)
	}
	if err := Eligible(PreorderActivityID, Facts{PlayerCharge: 300}); err != nil {
		t.Fatalf("300 charged error = %v", err)
	}
	if err := Eligible(PreorderActivityID, Facts{PlayerCharge: 300, Claimed: true}); !errors.Is(err, ErrRefused) {
		t.Fatalf("claimed error = %v", err)
	}
}

func TestSaleEligibilityNeedsTheDiscountedPriceAndNoClaim(t *testing.T) {
	facts := Facts{TotalHeat: 1500, PlayerCharge: 2400, PreorderCharge: 500}
	if err := Eligible(SaleActivityID, facts); !errors.Is(err, ErrRefused) {
		t.Fatalf("2400 charged error = %v", err)
	}
	facts.PlayerCharge = 2401
	if err := Eligible(SaleActivityID, facts); err != nil {
		t.Fatalf("2401 charged error = %v", err)
	}
	facts.Claimed = true
	if err := Eligible(SaleActivityID, facts); !errors.Is(err, ErrRefused) {
		t.Fatalf("claimed sale error = %v", err)
	}
	if _, err := BaseInfo(1188, Facts{}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("unknown activity base_info error = %v", err)
	}
}
