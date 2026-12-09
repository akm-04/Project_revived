package wavee11e

import "testing"

func TestStickDropRateCoversTheSixBoxes(t *testing.T) {
	for _, test := range []struct {
		box  int64
		rate int64
	}{
		{DropCampaignNormalBox, 2500}, {DropCampaignEliteBox, 5000}, {DropVendingDiamondBox, 2000},
		{DropVendingSXBox, 3000}, {DropVendingTicketBox, 3000}, {DropGachaBox, 12000},
	} {
		if rate, ok := StickDropRate(test.box); !ok || rate != test.rate {
			t.Fatalf("box %d rate = %d/%v, want %d", test.box, rate, ok, test.rate)
		}
	}
	if _, ok := StickDropRate(9800004); ok {
		t.Fatal("9800004 belongs to another activity")
	}
}

func TestStickDropHits(t *testing.T) {
	if StickDropHits(0, 0) {
		t.Fatal("a zero rate never drops")
	}
	if !StickDropHits(StickDropScale, 0) || !StickDropHits(12000, 9999) {
		t.Fatal("10000 and above always drop")
	}
	if !StickDropHits(2500, 2499) || StickDropHits(2500, 2500) {
		t.Fatal("2500 must split at 2500")
	}
}
