package wavee10d

import (
	"errors"
	"testing"
)

func TestContractTables(t *testing.T) {
	if len(ContractRows) != 50 {
		t.Fatalf("contract rows = %d, want 50", len(ContractRows))
	}
	total := int64(0)
	rarities := map[int64]int{}
	for index, row := range ContractRows {
		if row.ID != int64(index+1) {
			t.Fatalf("row %d has id %d", index+1, row.ID)
		}
		if row.ItemID <= 0 || row.Num <= 0 || row.Rate <= 0 || row.VIPLimit != 0 {
			t.Fatalf("row %d = %+v", row.ID, row)
		}
		if row.Rarity < 1 || row.Rarity > 4 {
			t.Fatalf("row %d rarity = %d", row.ID, row.Rarity)
		}
		total += row.Rate
		rarities[row.Rarity]++
	}
	if total != 10000 {
		t.Fatalf("rates sum to %d, want 10000", total)
	}
	if rarities[1] != 1 || rarities[2] != 4 || rarities[3] != 20 || rarities[4] != 25 {
		t.Fatalf("rarity counts = %v", rarities)
	}
	if ContractRows[0].ItemID != 10001271 {
		t.Fatalf("the Up row is %+v", ContractRows[0])
	}
}

func TestContractSummonDraws(t *testing.T) {
	for id, want := range map[int64]int64{ContractSummonSingle: 1, ContractSummonTen: 10} {
		draws, err := ContractSummonDraws(id)
		if err != nil || draws != want {
			t.Fatalf("summon id %d = %d/%v, want %d", id, draws, err, want)
		}
	}
	if _, err := ContractSummonDraws(3); !errors.Is(err, ErrInvalid) {
		t.Fatalf("summon id 3 error = %v", err)
	}
}

// TestContractSingleStaysOutsidePity proves a single pull never reads or
// advances the counters: ACTIVITY_CONTRACT_TEXT_7 says it does not count.
func TestContractSingleStaysOutsidePity(t *testing.T) {
	row, err := ContractSingle(0)
	if err != nil {
		t.Fatal(err)
	}
	if row.Rarity != 1 {
		t.Fatalf("value 0 picked rarity %d, want the Up row", row.Rarity)
	}
	pity := ContractPity{UpCount: 49, RareCount: 29}
	if normalised := ContractNormalized(pity); normalised != pity {
		t.Fatalf("normalised pity = %+v", normalised)
	}
}

// TestContractTenDrawGirlGuarantee proves the tenth draw of a bundle is at
// least a 3-star girl when the first nine are items.
func TestContractTenDrawGirlGuarantee(t *testing.T) {
	rows, pity, err := ContractTenDraw(ContractPity{}, repeatValue(9999))
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != int(ContractTenDraws) {
		t.Fatalf("rows = %d", len(rows))
	}
	for index := 0; index < 9; index++ {
		if rows[index].Rarity != 4 {
			t.Fatalf("draw %d rarity = %d, want an item", index+1, rows[index].Rarity)
		}
	}
	if rows[9].Rarity > 3 {
		t.Fatalf("tenth draw rarity = %d, want a girl", rows[9].Rarity)
	}
	if pity.UpCount != 10 || pity.RareCount != 10 {
		t.Fatalf("pity after the bundle = %+v, want 10/10", pity)
	}
}

// TestContractRareGuarantee proves the draw that reaches the rare safety is
// forced to rarity <= 2 and clears the rare counter.
func TestContractRareGuarantee(t *testing.T) {
	rows, pity, err := ContractTenDraw(ContractPity{UpCount: 11, RareCount: 29}, repeatValue(9999))
	if err != nil {
		t.Fatal(err)
	}
	if rows[0].Rarity > 2 {
		t.Fatalf("first draw rarity = %d, want a Grand reward", rows[0].Rarity)
	}
	if rows[0].Rarity == 1 {
		t.Fatalf("first draw rarity = 1, want rarity 2 for a rare safety")
	}
	if pity.RareCount != 9 {
		t.Fatalf("rare counter = %d, want 9 after the reset and nine draws", pity.RareCount)
	}
	if pity.UpCount != 12+9 {
		t.Fatalf("up counter = %d, want 21", pity.UpCount)
	}
}

// TestContractUpGuarantee proves the draw that reaches the up safety is the
// Top reward and clears the up counter.
func TestContractUpGuarantee(t *testing.T) {
	rows, pity, err := ContractTenDraw(ContractPity{UpCount: 49, RareCount: 6}, repeatValue(9999))
	if err != nil {
		t.Fatal(err)
	}
	if rows[0].Rarity != 1 || rows[0].ItemID != 10001271 {
		t.Fatalf("forced draw = %+v, want the Up reward", rows[0])
	}
	if pity.UpCount != 9 {
		t.Fatalf("up counter = %d, want 9 after the reset and nine draws", pity.UpCount)
	}
	if pity.RareCount != 9 {
		t.Fatalf("rare counter = %d, want 9", pity.RareCount)
	}
}

func repeatValue(value uint64) [ContractTenDraws]uint64 {
	var values [ContractTenDraws]uint64
	for index := range values {
		values[index] = value
	}
	return values
}

func TestContractAdvanceAndNormalize(t *testing.T) {
	if got := ContractAdvance(ContractPity{UpCount: 12, RareCount: 12}, ContractRow{Rarity: 1}); got != (ContractPity{UpCount: 0, RareCount: 0}) {
		t.Fatalf("Up advance = %+v", got)
	}
	if got := ContractAdvance(ContractPity{UpCount: 12, RareCount: 12}, ContractRow{Rarity: 2}); got != (ContractPity{UpCount: 13, RareCount: 0}) {
		t.Fatalf("Grand advance = %+v", got)
	}
	if got := ContractAdvance(ContractPity{UpCount: 12, RareCount: 12}, ContractRow{Rarity: 4}); got != (ContractPity{UpCount: 13, RareCount: 13}) {
		t.Fatalf("item advance = %+v", got)
	}
	if got := ContractNormalized(ContractPity{UpCount: -3, RareCount: 500}); got != (ContractPity{UpCount: 0, RareCount: ContractRareSafe - 1}) {
		t.Fatalf("normalised = %+v", got)
	}
	details := ContractDetails(7, 13)
	if details["buy_times"] != int64(7) || details["up_count"] != int64(13) {
		t.Fatalf("contract details = %#v", details)
	}
	if got := ContractDetails(0, ContractUpSafe)["up_count"]; got != ContractUpSafe-1 {
		t.Fatalf("clamped up_count = %#v", got)
	}
}
