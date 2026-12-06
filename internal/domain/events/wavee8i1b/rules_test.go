package wavee8i1b

import (
	"errors"
	"testing"
	"time"
)

func TestSouvenirCalendar(t *testing.T) {
	katy, found := SouvenirOf(KatySouvenirActivityID)
	if !found || katy.ChargeID != 80008801 || katy.BuyWindowDays != 3 || len(katy.LoginGifts) != 7 {
		t.Fatalf("katy = %+v", katy)
	}
	lily, found := SouvenirOfCharge(80008802)
	if !found || lily.ActivityID != LilySouvenirActivityID || len(lily.LoginGifts) != 20 {
		t.Fatalf("lily = %+v", lily)
	}
	startsAt := time.Date(2026, 1, 1, 5, 0, 0, 0, time.UTC)
	cases := []struct {
		elapsed time.Duration
		want    int64
	}{
		{-time.Second, 0},
		{0, 1},
		{24*time.Hour - time.Second, 1},
		{24 * time.Hour, 2},
		{7 * 24 * time.Hour, 7},
		{30 * 24 * time.Hour, 7},
	}
	for _, testCase := range cases {
		if got := SouvenirDayCount(startsAt, startsAt.Add(testCase.elapsed), 7); got != testCase.want {
			t.Fatalf("day count after %v = %d, want %d", testCase.elapsed, got, testCase.want)
		}
	}
}

func TestSouvenirDetailsAndGates(t *testing.T) {
	katy, _ := SouvenirOf(KatySouvenirActivityID)
	details := SouvenirDetails(katy, true, 3, map[int64]bool{2: true})
	if details["is_buy"] != int64(1) || details["day_count"] != int64(3) {
		t.Fatalf("details = %+v", details)
	}
	want := []int64{0, 1, 0, 0, 0, 0, 0}
	got, _ := details["is_awarded"].([]int64)
	for index := range want {
		if got[index] != want[index] {
			t.Fatalf("is_awarded = %v, want %v", got, want)
		}
	}
	if err := SouvenirClaimAllowed(katy, 3, true, 3, false); err != nil {
		t.Fatalf("day three: %v", err)
	}
	if err := SouvenirClaimAllowed(katy, 4, true, 3, false); !errors.Is(err, ErrRefused) {
		t.Fatalf("unreached day = %v", err)
	}
	if err := SouvenirClaimAllowed(katy, 1, false, 3, false); !errors.Is(err, ErrRefused) {
		t.Fatalf("unbought = %v", err)
	}
	if err := SouvenirClaimAllowed(katy, 1, true, 3, true); !errors.Is(err, ErrRefused) {
		t.Fatalf("claimed again = %v", err)
	}
	startsAt := time.Date(2026, 1, 1, 5, 0, 0, 0, time.UTC)
	if err := SouvenirPurchaseAllowed(katy, startsAt, startsAt.Add(2*24*time.Hour), true, false); err != nil {
		t.Fatalf("inside buy window: %v", err)
	}
	if err := SouvenirPurchaseAllowed(katy, startsAt, startsAt.Add(3*24*time.Hour), true, false); !errors.Is(err, ErrRefused) {
		t.Fatalf("after buy window = %v", err)
	}
	if err := SouvenirPurchaseAllowed(katy, startsAt, startsAt, true, true); !errors.Is(err, ErrRefused) {
		t.Fatalf("second purchase = %v", err)
	}
}

func TestTravelDetailsKeysByGiftAndWholeRow(t *testing.T) {
	row, found := TravelRowOf(1)
	if !found {
		t.Fatal("row 1 missing")
	}
	bonus, found := TravelBonusRowOf(1)
	if !found {
		t.Fatal("bonus row 1 missing")
	}
	details := TravelDetails(true,
		map[int64]bool{row.GiftID: true},
		map[int64]bool{row.GiftID: true},
		map[int64]bool{bonus.ID: true},
		5)
	selfAchieved, _ := details["self_achieved"].([]int64)
	selfAwarded, _ := details["self_awarded"].([]int64)
	wholeAwarded, _ := details["whole_awarded"].([]int64)
	if len(selfAchieved) != 32 || len(selfAwarded) != 32 || len(wholeAwarded) != 6 {
		t.Fatalf("vector lengths = %d/%d/%d", len(selfAchieved), len(selfAwarded), len(wholeAwarded))
	}
	if selfAchieved[0] != 1 || selfAwarded[0] != 1 || selfAchieved[1] != 0 || selfAwarded[1] != 0 {
		t.Fatalf("self vectors = %v / %v", selfAchieved, selfAwarded)
	}
	if wholeAwarded[0] != 1 || wholeAwarded[1] != 0 {
		t.Fatalf("whole vector = %v", wholeAwarded)
	}
	if details["is_buy"] != int64(1) || details["whole_charge_count"] != int64(5) {
		t.Fatalf("details = %+v", details)
	}
}

func TestTravelGates(t *testing.T) {
	row := TravelRow{ID: 1, CampaignID: 100018, GiftID: 930101}
	if err := TravelPersonalClaimAllowed(row, true, true, false); err != nil {
		t.Fatalf("personal claim: %v", err)
	}
	if err := TravelPersonalClaimAllowed(row, false, true, false); !errors.Is(err, ErrRefused) {
		t.Fatalf("unbought = %v", err)
	}
	if err := TravelPersonalClaimAllowed(row, true, false, false); !errors.Is(err, ErrRefused) {
		t.Fatalf("uncleared = %v", err)
	}
	if err := TravelPersonalClaimAllowed(row, true, true, true); !errors.Is(err, ErrRefused) {
		t.Fatalf("claimed = %v", err)
	}
	bonus := TravelBonusRow{ID: 1, Required: 5, GiftID: 930301}
	if err := TravelWholeClaimAllowed(bonus, 5, false); err != nil {
		t.Fatalf("whole claim: %v", err)
	}
	if err := TravelWholeClaimAllowed(bonus, 4, false); !errors.Is(err, ErrRefused) {
		t.Fatalf("short count = %v", err)
	}
	if err := TravelWholeClaimAllowed(bonus, 5, true); !errors.Is(err, ErrRefused) {
		t.Fatalf("claimed again = %v", err)
	}
}

func TestRecallRowsAndFreeCatalogue(t *testing.T) {
	row, found := RecallRowOfCharge(80007001)
	if !found || row.Level != 1 || row.FreeGiftID != 90001840 || row.PaidGiftID != 90001855 || row.Diamond != 120 {
		t.Fatalf("row = %+v", row)
	}
	last, found := RecallRowOfLevel(15)
	if !found || last.ChargeID != 80007015 || last.PaidGiftID != 90001869 {
		t.Fatalf("last = %+v", last)
	}
	free := GiftIDs(VipRecallActivityID)
	if len(free) != 15 {
		t.Fatalf("free gift ids = %d", len(free))
	}
	for _, giftID := range free {
		if giftID < 90001840 || giftID > 90001854 {
			t.Fatalf("catalogue leaked a paid gift: %d", giftID)
		}
	}
	if err := VipRecallFreeClaimAllowed(1, false); err != nil {
		t.Fatalf("free claim: %v", err)
	}
	if err := VipRecallFreeClaimAllowed(1, true); !errors.Is(err, ErrRefused) {
		t.Fatalf("claimed again = %v", err)
	}
	if err := VipRecallFreeClaimAllowed(0, false); !errors.Is(err, ErrRefused) {
		t.Fatalf("vip zero = %v", err)
	}
	paid, _ := RecallRowOfLevel(1)
	if err := VipRecallPurchaseAllowed(paid, 1, true, true, false); err != nil {
		t.Fatalf("paid purchase: %v", err)
	}
	if err := VipRecallPurchaseAllowed(paid, 2, true, true, false); !errors.Is(err, ErrRefused) {
		t.Fatalf("wrong bound level = %v", err)
	}
	if err := VipRecallPurchaseAllowed(paid, 1, true, false, false); !errors.Is(err, ErrRefused) {
		t.Fatalf("unbound = %v", err)
	}
	if err := VipRecallPurchaseAllowed(paid, 1, true, true, true); !errors.Is(err, ErrRefused) {
		t.Fatalf("already bought = %v", err)
	}
}

func TestVipRecallDetailsAndReply(t *testing.T) {
	details := VipRecallDetails(4, false, false, 7, "Player")
	base, _ := details["base_info"].(map[string]any)
	if base["is_vip_award"] != int64(0) || base["is_charge_award"] != int64(0) || base["bind_vip"] != int64(4) {
		t.Fatalf("base_info = %+v", base)
	}
	vip, _ := details["max_vip_info"].(map[string]any)
	if vip["charge"] != int64(0) {
		t.Fatalf("max_vip_info = %+v", vip)
	}
	info, _ := vip["player_info"].(map[string]any)
	if info["region"] != int64(7) || info["player_name"] != "Player" {
		t.Fatalf("player_info = %+v", info)
	}
	reply := VipRecallBaseInfo(4, true, false)
	if reply["is_vip_award"] != int64(1) || reply["bind_vip"] != int64(4) {
		t.Fatalf("reply base_info = %+v", reply)
	}
}

func TestVipFreeGiftDetailsAndGate(t *testing.T) {
	row, found := VipFreeGiftRowOf(2)
	if !found || row.Vip != 4 || row.GiftID != 99002164 {
		t.Fatalf("row = %+v", row)
	}
	gifts := GiftIDs(VipFreeGiftActivityID)
	if len(gifts) != 9 {
		t.Fatalf("welfare catalogue gifts = %d", len(gifts))
	}
	for _, giftID := range gifts {
		if !UnexpandableVipFreeGift(giftID) {
			continue
		}
		t.Fatalf("welfare catalogue kept the unexpandable gift %d", giftID)
	}
	if !UnexpandableVipFreeGift(99002166) {
		t.Fatal("the VIP 9 welfare gift must stay outside the catalogue")
	}
	details := VipFreeGiftDetails(map[int64]bool{2: true})
	flags, _ := details["is_awarded"].([]int64)
	if len(flags) != 10 || flags[1] != 1 || flags[0] != 0 {
		t.Fatalf("is_awarded = %v", flags)
	}
	if err := VipFreeGiftClaimAllowed(row, 4, false); err != nil {
		t.Fatalf("claim at vip 4: %v", err)
	}
	if err := VipFreeGiftClaimAllowed(row, 3, false); !errors.Is(err, ErrRefused) {
		t.Fatalf("vip 3 = %v", err)
	}
	if err := VipFreeGiftClaimAllowed(row, 4, true); !errors.Is(err, ErrRefused) {
		t.Fatalf("claimed = %v", err)
	}
}
