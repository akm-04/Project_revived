package campaign

import (
	"testing"

	d "gxb.local/backend/v2/internal/domain/campaign"
	de "gxb.local/backend/v2/internal/domain/events/wavee11e"
)

func TestStickCampaignBox(t *testing.T) {
	for _, test := range []struct {
		kind int64
		box  int64
	}{
		{d.Normal, de.DropCampaignNormalBox},
		{d.Super, de.DropCampaignEliteBox},
	} {
		if box, ok := stickCampaignBox(test.kind); !ok || box != test.box {
			t.Fatalf("node type %d box = %d/%v, want %d", test.kind, box, ok, test.box)
		}
	}
	if _, ok := stickCampaignBox(999); ok {
		t.Fatal("an unknown node type must not roll a stick drop")
	}
}
