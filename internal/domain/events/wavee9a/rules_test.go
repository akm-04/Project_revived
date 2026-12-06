package wavee9a

import (
	"errors"
	"reflect"
	"testing"
)

func TestRulesMatchTheClientTables(t *testing.T) {
	newYear, found := RuleOf(NewYearActivityID)
	if !found || newYear.Kind != KindNewYear || len(newYear.Rows) != 4 {
		t.Fatalf("1028 rule = %#v", newYear)
	}
	if got := newYear.GiftIDs(); !reflect.DeepEqual(got, []int64{90001060, 90001061, 90001061, 90001062}) {
		t.Fatalf("1028 gifts = %v", got)
	}
	if row := newYear.Rows[1]; row.BuyLimit != 10 || row.LimitType != LimitPerson || row.DiscountPrice != 588 {
		t.Fatalf("1028 row 2 = %#v", row)
	}

	skin, found := RuleOf(SkinActivityID)
	if !found || len(skin.Rows) != 1 || skin.Rows[0].GiftID != 90005009 || skin.Rows[0].DiscountPrice != 5888 {
		t.Fatalf("1031 rule = %#v", skin)
	}

	spring, found := RuleOf(SpringFestivalActivityID)
	if !found || len(spring.Rows) != 9 {
		t.Fatalf("1039 rows = %d", len(spring.Rows))
	}
	if row := spring.Rows[3]; row.VIPReq != 9 || row.DiscountPrice != 4888 || row.BuyLimit != -1 {
		t.Fatalf("1039 row 4 = %#v", row)
	}

	sakura, found := RuleOf(SakuraSellActivityID)
	if !found || len(sakura.Rows) != 12 {
		t.Fatalf("1046 rows = %d", len(sakura.Rows))
	}
	if row := sakura.Rows[11]; row.GiftID != 91990065 || row.DiscountPrice != 2100 || row.BuyLimit != 5 {
		t.Fatalf("1046 row 12 = %#v", row)
	}
}

func objectDetails(t *testing.T, value any) map[string]any {
	t.Helper()
	details, ok := value.(map[string]any)
	if !ok {
		t.Fatalf("details = %#v, want an object", value)
	}
	return details
}

func TestNewYearDetailsIndexRowsFromOne(t *testing.T) {
	built, err := Details(NewYearActivityID, []int64{1, 2, 0, 0}, []int64{0, 0, 7, 0}, false)
	if err != nil {
		t.Fatal(err)
	}
	details := objectDetails(t, built)
	if !reflect.DeepEqual(details["buy_nums"], []int64{1, 2, 0, 0}) {
		t.Fatalf("buy_nums = %#v", details["buy_nums"])
	}
	if !reflect.DeepEqual(details["server_nums"], []int64{0, 0, 7, 0}) {
		t.Fatalf("server_nums = %#v", details["server_nums"])
	}
	if _, err := Details(NewYearActivityID, []int64{1}, []int64{0, 0, 0, 0}, false); !errors.Is(err, ErrInvalid) {
		t.Fatalf("short buy_nums error = %v", err)
	}
}

func TestSkinDetailsTracksTheOneRow(t *testing.T) {
	details, err := Details(SkinActivityID, []int64{0}, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	rows, ok := details.([]any)
	if !ok || len(rows) != 1 {
		t.Fatalf("1031 details = %#v", details)
	}
	entry, ok := rows[0].(map[string]any)
	if !ok || entry["id"] != int64(1) || entry["can_buy"] != int64(1) {
		t.Fatalf("1031 details = %#v", details)
	}
	details, err = Details(SkinActivityID, []int64{1}, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	rows = details.([]any)
	entry = rows[0].(map[string]any)
	if entry["can_buy"] != int64(0) {
		t.Fatalf("1031 bought details = %#v", details)
	}
}

func TestShopDetailsUseBuyNums(t *testing.T) {
	builtSpring, err := Details(SpringFestivalActivityID, make([]int64, 9), nil, false)
	if err != nil {
		t.Fatal(err)
	}
	spring := objectDetails(t, builtSpring)
	if got := spring["buy_nums"].([]int64); len(got) != 9 || got[0] != 0 {
		t.Fatalf("1039 details = %#v", spring)
	}
	builtSakura, err := Details(SakuraSellActivityID, make([]int64, 12), nil, false)
	if err != nil {
		t.Fatal(err)
	}
	sakura := objectDetails(t, builtSakura)
	if got := sakura["buy_nums"].([]int64); len(got) != 12 {
		t.Fatalf("1046 details = %#v", sakura)
	}
}

func TestNewYearPurchaseGates(t *testing.T) {
	purchase, err := CheckPurchase(NewYearActivityID, 1, 25, 0, []int64{0, 0, 0, 0}, []int64{0, 0, 0, 0})
	if err != nil || !purchase.Periodic || purchase.Ordinal != 1 {
		t.Fatalf("row 1 first buy = %#v err = %v", purchase, err)
	}
	if _, err := CheckPurchase(NewYearActivityID, 1, 24, 0, []int64{0, 0, 0, 0}, []int64{0, 0, 0, 0}); !errors.Is(err, ErrRefused) {
		t.Fatalf("level gate error = %v", err)
	}
	if _, err := CheckPurchase(NewYearActivityID, 1, 25, 0, []int64{1, 0, 0, 0}, []int64{0, 0, 0, 0}); !errors.Is(err, ErrRefused) {
		t.Fatalf("person limit error = %v", err)
	}
	purchase, err = CheckPurchase(NewYearActivityID, 2, 25, 0, []int64{0, 9, 0, 0}, []int64{0, 0, 0, 0})
	if err != nil || purchase.Ordinal != 10 {
		t.Fatalf("row 2 tenth buy = %#v err = %v", purchase, err)
	}
	purchase, err = CheckPurchase(NewYearActivityID, 3, 25, 0, []int64{0, 0, 4, 0}, []int64{0, 0, 0, 0})
	if err != nil || purchase.Ordinal != 5 {
		t.Fatalf("unlimited row = %#v err = %v", purchase, err)
	}
}

func TestNewYearTeamRowCountsTheServer(t *testing.T) {
	rule, found := RuleOf(NewYearActivityID)
	if !found {
		t.Fatal("1028 rule missing")
	}
	team := Row{ID: 1, GiftID: 90001060, BuyLimit: 3, LimitType: LimitTeam}
	buyNums := []int64{0, 0, 0, 0}
	if purchase, err := checkRow(rule, team, 25, 0, buyNums, []int64{2, 0, 0, 0}); err != nil || purchase.Owned || purchase.Periodic {
		t.Fatalf("team under limit = %#v err = %v", purchase, err)
	}
	if _, err := checkRow(rule, team, 25, 0, buyNums, []int64{3, 0, 0, 0}); !errors.Is(err, ErrRefused) {
		t.Fatalf("team over limit error = %v", err)
	}
	if purchase, err := checkRow(rule, team, 25, 0, []int64{1, 0, 0, 0}, []int64{1, 0, 0, 0}); err != nil || !purchase.Owned {
		t.Fatalf("team owned = %#v err = %v", purchase, err)
	}
}

func TestSpringFestivalVipGates(t *testing.T) {
	rule, found := RuleOf(SpringFestivalActivityID)
	if !found {
		t.Fatal("1039 rule missing")
	}
	if _, err := CheckPurchase(SpringFestivalActivityID, 4, 1, 8, make([]int64, len(rule.Rows)), nil); !errors.Is(err, ErrRefused) {
		t.Fatalf("vip gate error = %v", err)
	}
	purchase, err := CheckPurchase(SpringFestivalActivityID, 4, 1, 9, make([]int64, len(rule.Rows)), nil)
	if err != nil || !purchase.Periodic || purchase.Ordinal != 1 {
		t.Fatalf("vip row = %#v err = %v", purchase, err)
	}
	if _, err := CheckPurchase(SpringFestivalActivityID, 5, 1, 0, make([]int64, len(rule.Rows)), nil); !errors.Is(err, ErrRefused) {
		t.Fatalf("vip 1 gate error = %v", err)
	}
}

func TestSakuraSellLimits(t *testing.T) {
	rule, found := RuleOf(SakuraSellActivityID)
	if !found {
		t.Fatal("1046 rule missing")
	}
	if _, err := CheckPurchase(SakuraSellActivityID, 1, 1, 0, []int64{1, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0}, nil); !errors.Is(err, ErrRefused) {
		t.Fatalf("1046 row 1 limit error = %v", err)
	}
	purchase, err := CheckPurchase(SakuraSellActivityID, 6, 1, 0, []int64{0, 0, 0, 0, 0, 19, 0, 0, 0, 0, 0, 0}, nil)
	if err != nil || purchase.Ordinal != 20 {
		t.Fatalf("1046 row 6 twentieth buy = %#v err = %v", purchase, err)
	}
	if len(rule.GiftIDs()) != 12 {
		t.Fatalf("1046 gifts = %v", rule.GiftIDs())
	}
}

func TestSummonGiftsStayUnsupported(t *testing.T) {
	if !UnsupportedGift(90001061) || !UnsupportedGift(90001062) {
		t.Fatal("1028's summon gifts must stay unsupported")
	}
	if UnsupportedGift(90001060) || UnsupportedGift(90005009) {
		t.Fatal("a deterministic gift must not be refused")
	}
}

func TestCountsByAwardMapOntoRowOrder(t *testing.T) {
	counts := CountsByAward(SpringFestivalActivityID, map[int64]int64{1: 1, 2: 2, 99: 7})
	if counts[0] != 1 || counts[1] != 2 {
		t.Fatalf("counts = %v", counts)
	}
	for index := 2; index < len(counts); index++ {
		if counts[index] != 0 {
			t.Fatalf("row %d count = %d", index+1, counts[index])
		}
	}
}
