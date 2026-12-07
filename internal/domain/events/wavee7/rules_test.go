package wavee7

import (
	"errors"
	"testing"
	"time"
)

func TestLevelChargeRowsMatchTable(t *testing.T) {
	rows := LevelChargeRows()
	if len(rows) != 5 {
		t.Fatalf("rows = %d, want 5", len(rows))
	}
	for index, row := range rows {
		if row.ID != int64(index+1) || row.Level != int64(index+1)*10 ||
			row.GiftID != 90001763+int64(index) || row.ChargeID != 80004001+int64(index) ||
			row.DiscountChargeID != 80004006+int64(index) {
			t.Fatalf("row %d = %+v", index, row)
		}
	}
	if row, found := LevelChargeRowOfCharge(80004010); !found || row.ID != 5 {
		t.Fatalf("discount charge row = %+v found=%v", row, found)
	}
	if _, found := LevelChargeRowOfCharge(80004999); found {
		t.Fatal("unknown charge owns a row")
	}
}

func TestLevelChargeDetailsOpenTimeFollowsLevel(t *testing.T) {
	start := time.Unix(1_800_000_000, 0).UTC()
	details := LevelChargeDetails(20, map[int64]bool{2: true}, start)
	infos, ok := details["award_infos"].(map[string]any)
	if !ok || len(infos) != 5 {
		t.Fatalf("award_infos = %#v", details["award_infos"])
	}
	row := func(id string) map[string]any { return infos[id].(map[string]any) }
	if row("1")["open_time"] != start.Unix() || row("2")["open_time"] != start.Unix() {
		t.Fatalf("unlocked rows = %#v", infos)
	}
	if row("3")["open_time"] != int64(0) {
		t.Fatalf("locked row 3 = %#v", row("3"))
	}
	if row("2")["is_awarded"] != int64(1) || row("1")["is_awarded"] != int64(0) {
		t.Fatalf("award flags = %#v", infos)
	}
}

func TestCultivateRowsMatchTable(t *testing.T) {
	rows := CultivateRows()
	if len(rows) != 13 || int64(len(rows)) != CultivateRowCount {
		t.Fatalf("rows = %d", len(rows))
	}
	wantDays := []int64{1, 2, 2, 3, 3, 4, 4, 5, 5, 6, 6, 7, 7}
	wantTypes := []int64{1, 1, 1, 1, 1, 1, 1, 1, 1, 2, 2, 2, 2}
	wantGifts := []int64{90001826, 90001827, 90001828, 90001829, 90001830, 90001831, 90001832, 90001833, 90001834, 90001835, 90001836, 90001837, 90001838}
	for index, row := range rows {
		if row.ID != int64(index+1) || row.Day != wantDays[index] || row.Type != wantTypes[index] || row.GiftID != wantGifts[index] {
			t.Fatalf("row %d = %+v", index, row)
		}
	}
	if len(CultivateChargeIDs()) != 9 {
		t.Fatalf("charge ids = %v", CultivateChargeIDs())
	}
	if row, found := CultivateRowOfCharge(90003909); !found || row.ID != 9 {
		t.Fatalf("charge row = %+v found=%v", row, found)
	}
	if row, found := CultivateRowOf(10); !found || row.Condition != 1300 || row.Day != 6 {
		t.Fatalf("row 10 = %+v found=%v", row, found)
	}
}

func TestCultivateDetailsShape(t *testing.T) {
	awards := make([]bool, CultivateRowCount)
	awards[0] = true
	awards[9] = true
	details, err := CultivateDetails(6, 10001117, awards, 1500, 0)
	if err != nil {
		t.Fatal(err)
	}
	flags, ok := details["awards"].([]int64)
	if !ok || len(flags) != 13 || flags[0] != 1 || flags[1] != 0 || flags[9] != 1 {
		t.Fatalf("awards = %#v", details["awards"])
	}
	if details["day"] != int64(6) || details["hero"] != int64(10001117) || details["consume6"] != int64(1500) {
		t.Fatalf("details = %#v", details)
	}
	if _, err := CultivateDetails(0, 0, awards, 0, 0); !errors.Is(err, ErrInvalid) {
		t.Fatalf("day 0 err = %v", err)
	}
	if _, err := CultivateDetails(1, 0, awards[:12], 0, 0); !errors.Is(err, ErrInvalid) {
		t.Fatalf("short awards err = %v", err)
	}
}

func TestCultivateClaimAllowedGates(t *testing.T) {
	awards := make([]bool, CultivateRowCount)
	first, _ := CultivateRowOf(10)
	second, _ := CultivateRowOf(11)
	if err := CultivateClaimAllowed(first, awards, 6, 0, 2000); !errors.Is(err, ErrRefused) {
		t.Fatalf("no hero err = %v", err)
	}
	if err := CultivateClaimAllowed(first, awards, 5, 1, 2000); !errors.Is(err, ErrRefused) {
		t.Fatalf("early day err = %v", err)
	}
	if err := CultivateClaimAllowed(first, awards, 6, 1, 1299); !errors.Is(err, ErrRefused) {
		t.Fatalf("short spend err = %v", err)
	}
	if err := CultivateClaimAllowed(second, awards, 6, 1, 5000); !errors.Is(err, ErrRefused) {
		t.Fatalf("second half before first err = %v", err)
	}
	if err := CultivateClaimAllowed(first, awards, 6, 1, 1300); err != nil {
		t.Fatalf("first half err = %v", err)
	}
	awards[9] = true
	if err := CultivateClaimAllowed(second, awards, 6, 1, 1700); err != nil {
		t.Fatalf("second half err = %v", err)
	}
	if err := CultivateClaimAllowed(first, awards, 6, 1, 5000); !errors.Is(err, ErrRefused) {
		t.Fatalf("repeat err = %v", err)
	}
	typeOne, _ := CultivateRowOf(1)
	if err := CultivateClaimAllowed(typeOne, awards, 6, 1, 5000); !errors.Is(err, ErrRefused) {
		t.Fatalf("type1 err = %v", err)
	}
}

func TestFundRowsAndRebates(t *testing.T) {
	tiers := FundTiers()
	if len(tiers) != 3 || int64(len(tiers)) != FundTierCount {
		t.Fatalf("tiers = %d", len(tiers))
	}
	wantDiamonds := []int64{500, 1000, 2000}
	for index, tier := range tiers {
		if tier.ID != int64(index+1) || tier.ChargeID != 80007018+int64(index) || tier.Diamond != wantDiamonds[index] {
			t.Fatalf("tier %d = %+v", index, tier)
		}
		if len(FundRebates(tier.ID)) != 9 {
			t.Fatalf("tier %d rebates = %d", tier.ID, len(FundRebates(tier.ID)))
		}
	}
	tierTwo := FundRebates(2)
	if tierTwo[8].Level != 71 || tierTwo[8].Diamonds != 900 || tierTwo[0].Level != 10 || tierTwo[0].Diamonds != 150 {
		t.Fatalf("tier 2 rebates = %+v", tierTwo)
	}
	if rebate, found := RebateOf(3, 56); !found || rebate.Diamonds != 700 {
		t.Fatalf("rebate = %+v found=%v", rebate, found)
	}
	if _, found := RebateOf(1, 11); found {
		t.Fatal("rebate 11 exists")
	}
}

func TestFundRebateAtUsesClientPosition(t *testing.T) {
	if rebate, found := FundRebateAt(2, 1); !found || rebate.Level != 10 || rebate.Diamonds != 150 {
		t.Fatalf("position 1 = %+v found=%v", rebate, found)
	}
	if rebate, found := FundRebateAt(2, 9); !found || rebate.Level != 71 || rebate.Diamonds != 900 {
		t.Fatalf("position 9 = %+v found=%v", rebate, found)
	}
	for _, position := range []int64{-1, 0, 10} {
		if _, found := FundRebateAt(2, position); found {
			t.Fatalf("position %d accepted", position)
		}
	}
}

func TestCultivatePairOfMatchesClientDayPairs(t *testing.T) {
	second, _ := CultivateRowOf(3)
	if pair, found := CultivatePairOf(second); !found || pair.ID != 2 {
		t.Fatalf("row 3 pair = %+v found=%v", pair, found)
	}
	dayThreeSecond, _ := CultivateRowOf(5)
	if pair, found := CultivatePairOf(dayThreeSecond); !found || pair.ID != 4 {
		t.Fatalf("row 5 pair = %+v found=%v", pair, found)
	}
	first, _ := CultivateRowOf(1)
	if _, found := CultivatePairOf(first); found {
		t.Fatal("row 1 has a pair")
	}
}

func TestFundRowIDRoundTrip(t *testing.T) {
	rowID := FundRowID(2, 56)
	if rowID != 256 {
		t.Fatalf("row id = %d", rowID)
	}
	tierID, level, ok := FundRowParts(rowID)
	if !ok || tierID != 2 || level != 56 {
		t.Fatalf("parts = %d %d %v", tierID, level, ok)
	}
	if _, _, ok := FundRowParts(999); ok {
		t.Fatal("unknown row id accepted")
	}
}

func TestFundDetailsShapeAndClaimGates(t *testing.T) {
	claimed := map[int64][]bool{}
	for _, tier := range FundTiers() {
		claimed[tier.ID] = make([]bool, RebateCount)
	}
	claimed[2][0] = true
	details, err := FundDetails([]bool{true, false, false}, claimed)
	if err != nil {
		t.Fatal(err)
	}
	buy, ok := details["is_buy"].([]int64)
	if !ok || len(buy) != 3 || buy[0] != 1 || buy[1] != 0 {
		t.Fatalf("is_buy = %#v", details["is_buy"])
	}
	flags, ok := details["is_awards_2"].([]int64)
	if !ok || len(flags) != 9 || flags[0] != 1 || flags[1] != 0 {
		t.Fatalf("is_awards_2 = %#v", details["is_awards_2"])
	}
	tier := FundTiers()[0]
	rebate, _ := RebateOf(1, 10)
	if err := FundClaimAllowed(tier, rebate, false, false, 10); !errors.Is(err, ErrRefused) {
		t.Fatalf("unbought err = %v", err)
	}
	if err := FundClaimAllowed(tier, rebate, true, false, 9); !errors.Is(err, ErrRefused) {
		t.Fatalf("low level err = %v", err)
	}
	if err := FundClaimAllowed(tier, rebate, true, true, 10); !errors.Is(err, ErrRefused) {
		t.Fatalf("claimed err = %v", err)
	}
	if err := FundClaimAllowed(tier, rebate, true, false, 10); err != nil {
		t.Fatalf("valid err = %v", err)
	}
}

func TestChargeOwnerIsDisjoint(t *testing.T) {
	owners := map[int64]int{}
	for _, id := range LevelChargeChargeIDs() {
		activityID, found := ChargeOwner(id)
		if !found || activityID != LevelChargeActivityID {
			t.Fatalf("level charge %d = %d %v", id, activityID, found)
		}
		owners[id]++
	}
	for _, id := range CultivateChargeIDs() {
		activityID, found := ChargeOwner(id)
		if !found || activityID != CultivateActivityID {
			t.Fatalf("cultivate charge %d = %d %v", id, activityID, found)
		}
		owners[id]++
	}
	for _, id := range FundChargeIDs() {
		activityID, found := ChargeOwner(id)
		if !found || activityID != FundNewActivityID {
			t.Fatalf("fund charge %d = %d %v", id, activityID, found)
		}
		owners[id]++
	}
	for id, count := range owners {
		if count != 1 {
			t.Fatalf("charge %d owned %d times", id, count)
		}
	}
	if _, found := ChargeOwner(1); found {
		t.Fatal("charge 1 owned")
	}
}
