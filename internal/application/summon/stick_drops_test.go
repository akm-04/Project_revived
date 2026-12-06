package summon

import (
	"testing"

	de "gxb.local/backend/v2/internal/domain/events/wavee11e"
	d "gxb.local/backend/v2/internal/domain/summon"
)

func TestStickSummonBox(t *testing.T) {
	for _, test := range []struct {
		family string
		box    int64
	}{
		{d.Small, de.DropVendingDiamondBox},
		{d.MediumPaid, de.DropVendingDiamondBox},
		{d.MediumFree, de.DropVendingDiamondBox},
		{d.SX, de.DropVendingSXBox},
		{d.Ticket, de.DropVendingTicketBox},
	} {
		if box, ok := stickSummonBox(test.family); !ok || box != test.box {
			t.Fatalf("family %s box = %d/%v, want %d", test.family, box, ok, test.box)
		}
	}
	if _, ok := stickSummonBox(d.Magic); ok {
		t.Fatal("the Magic family settles its own gacha box")
	}
}
