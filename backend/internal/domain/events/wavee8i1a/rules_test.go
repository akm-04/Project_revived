package wavee8i1a

import (
	"errors"
	"reflect"
	"testing"
)

func TestRowsMatchTheStockTables(t *testing.T) {
	rows := ServerChargeRows()
	if len(rows) != 16 {
		t.Fatalf("activity_servercharge rows = %d", len(rows))
	}
	if row, ok := ServerChargeRowOf(1); !ok || row.Players != 10 || row.GiftID != 90001038 || row.VIP != 0 {
		t.Fatalf("server charge row 1 = %+v", row)
	}
	if row, ok := ServerChargeRowOf(8); !ok || row.Players != 500 || row.GiftID != 90001045 {
		t.Fatalf("server charge row 8 = %+v", row)
	}
	if row, ok := ServerChargeRowOf(16); !ok || row.Players != 500 || row.GiftID != 90001053 || row.VIP != 3 {
		t.Fatalf("server charge row 16 = %+v", row)
	}
	if _, ok := ServerChargeRowOf(17); ok {
		t.Fatal("server charge row 17 exists")
	}
	gifts := GiftIDs(ServerChargeActivityID)
	if len(gifts) != 16 || gifts[0] != 90001038 || gifts[15] != 90001053 {
		t.Fatalf("1024 gifts = %v", gifts)
	}
	if got := GiftIDs(HeroSellingActivityID); got != nil {
		t.Fatalf("1040 claims through MID 1051, gifts = %v", got)
	}
	if got := GiftIDs(SkinChargeActivityID); !reflect.DeepEqual(got, []int64{90005008}) {
		t.Fatalf("1108 gifts = %v", got)
	}
	if got := GiftIDs(SkinDiscountActivityID); !reflect.DeepEqual(got, []int64{90005019}) {
		t.Fatalf("1130 gifts = %v", got)
	}
	if got := GiftIDs(MoegirlsGiftActivityID); !reflect.DeepEqual(got, []int64{90001626, 90001627, 90001628}) {
		t.Fatalf("1133 gifts = %v", got)
	}
	if row, ok := MoegirlsGiftOf(2); !ok || row.GiftID != 90001627 {
		t.Fatalf("moegirls row 2 = %+v", row)
	}
	if _, ok := MoegirlsGiftOf(4); ok {
		t.Fatal("moegirls row 4 exists")
	}
}

func TestServerDiscountLadder(t *testing.T) {
	for _, test := range []struct {
		charge int64
		points int64
	}{
		{0, 10000}, {19999, 10000}, {20000, 9000}, {49999, 9000},
		{50000, 8000}, {74999, 8000}, {75000, 7000}, {200000, 7000},
	} {
		if got := ServerDiscountPoints(test.charge); got != test.points {
			t.Fatalf("ServerDiscountPoints(%d) = %d, want %d", test.charge, got, test.points)
		}
	}
	if fraction(ServerDiscountPoints(20000)) != 0.9 {
		t.Fatalf("0.9 fraction = %v", fraction(ServerDiscountPoints(20000)))
	}
}

func TestNeedChargeCountRoundsUp(t *testing.T) {
	for _, test := range []struct {
		points int64
		need   int64
	}{
		{10000, 3888}, {9000, 3500}, {8000, 3111}, {7000, 2722},
	} {
		if got := NeedChargeCount(test.points); got != test.need {
			t.Fatalf("NeedChargeCount(%d) = %d, want %d", test.points, got, test.need)
		}
	}
}

func TestDetailsShapes(t *testing.T) {
	details, err := Details(ServerChargeActivityID, Facts{PlayerCount: 30, PlayerCharged: true, Claimed: []int64{1, 9}})
	if err != nil {
		t.Fatal(err)
	}
	if len(details) != 3 || details["player_num"] != int64(30) || details["is_charged"] != int64(1) {
		t.Fatalf("1024 details = %#v", details)
	}
	if got := details["is_awards"]; got != "1|0|0|0|0|0|0|0|1|0|0|0|0|0|0|0" {
		t.Fatalf("1024 is_awards = %v", got)
	}

	details, err = Details(HeroSellingActivityID, Facts{DayCount: 2, ChargeCount: 1980, AwardCount: 1, DayAwarded: []bool{true}})
	if err != nil {
		t.Fatal(err)
	}
	if len(details) != 5 || details["day_count"] != int64(2) || details["charge_count"] != int64(1980) || details["award_count"] != int64(1) {
		t.Fatalf("1040 details = %#v", details)
	}
	if got := details["is_awards"]; got != "1|0|0|0|0|0|0" {
		t.Fatalf("1040 is_awards = %v", got)
	}
	if got, ok := details["ids"].([]int64); !ok || len(got) != 0 {
		t.Fatalf("1040 ids = %#v", details["ids"])
	}

	details, err = Details(SkinChargeActivityID, Facts{LifetimeCharge: 3688, Claimed: []int64{ClaimRowID}})
	if err != nil {
		t.Fatal(err)
	}
	if len(details) != 2 || details["charge"] != int64(3688) || details["is_awarded"] != int64(1) {
		t.Fatalf("1108 details = %#v", details)
	}

	details, err = Details(SkinDiscountActivityID, Facts{LifetimeCharge: 3500, ServerDiscountPoints: 9000})
	if err != nil {
		t.Fatal(err)
	}
	if len(details) != 3 || details["charge"] != int64(3500) || details["is_awarded"] != int64(0) {
		t.Fatalf("1130 details = %#v", details)
	}
	if got, ok := details["discounts"].([]float64); !ok || len(got) != 2 || got[0] != 1 || got[1] != 0.9 {
		t.Fatalf("1130 discounts = %#v", details["discounts"])
	}

	details, err = Details(MoegirlsGiftActivityID, Facts{Claimed: []int64{1, 3}})
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := details["is_awarded"].([]int64); !ok || !reflect.DeepEqual(got, []int64{1, 0, 1}) {
		t.Fatalf("1133 is_awarded = %#v", details["is_awarded"])
	}

	details, err = Details(GoddessBlessingActivityID, Facts{ChargeCount: 1234})
	if err != nil {
		t.Fatal(err)
	}
	base, ok := details["base_info"].(map[string]any)
	if !ok || base["charge_count"] != int64(1234) || base["return_count"] != int64(1234) || base["rebate_rate"] != int64(10000) {
		t.Fatalf("1143 base_info = %#v", details["base_info"])
	}
	if _, err := Details(9999, Facts{}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("unknown activity error = %v", err)
	}
}

func TestEligibility(t *testing.T) {
	if err := Eligible(ServerChargeActivityID, 1, Facts{PlayerCharged: true, PlayerCount: 10}); err != nil {
		t.Fatalf("1024 row 1 open = %v", err)
	}
	if err := Eligible(ServerChargeActivityID, 1, Facts{PlayerCharged: false, PlayerCount: 10}); !errors.Is(err, ErrRefused) {
		t.Fatalf("1024 without charge = %v", err)
	}
	if err := Eligible(ServerChargeActivityID, 2, Facts{PlayerCharged: true, PlayerCount: 10}); !errors.Is(err, ErrRefused) {
		t.Fatalf("1024 below the player count = %v", err)
	}
	if err := Eligible(ServerChargeActivityID, 9, Facts{PlayerCharged: true, PlayerCount: 10, VIPLevel: 2}); !errors.Is(err, ErrRefused) {
		t.Fatalf("1024 VIP row below VIP 3 = %v", err)
	}
	if err := Eligible(ServerChargeActivityID, 9, Facts{PlayerCharged: true, PlayerCount: 10, VIPLevel: 3}); err != nil {
		t.Fatalf("1024 VIP row at VIP 3 = %v", err)
	}
	if err := Eligible(ServerChargeActivityID, 17, Facts{PlayerCharged: true, PlayerCount: 500}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("1024 row 17 = %v", err)
	}
	if err := Eligible(SkinChargeActivityID, ClaimRowID, Facts{LifetimeCharge: 3687}); !errors.Is(err, ErrRefused) {
		t.Fatalf("1108 below the price = %v", err)
	}
	if err := Eligible(SkinChargeActivityID, 2, Facts{LifetimeCharge: 100000}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("1108 award 2 = %v", err)
	}
	if err := Eligible(SkinDiscountActivityID, ClaimRowID, Facts{LifetimeCharge: 3499, ServerDiscountPoints: 9000}); !errors.Is(err, ErrRefused) {
		t.Fatalf("1130 below the discounted price = %v", err)
	}
	if err := Eligible(SkinDiscountActivityID, ClaimRowID, Facts{LifetimeCharge: 3500, ServerDiscountPoints: 9000}); err != nil {
		t.Fatalf("1130 at the discounted price = %v", err)
	}
	if err := Eligible(MoegirlsGiftActivityID, 3, Facts{}); err != nil {
		t.Fatalf("1133 gift 3 = %v", err)
	}
	if err := Eligible(HeroSellingActivityID, 1, Facts{}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("1040 has no MID 231 claim: %v", err)
	}
}
