package activity

import (
	"testing"

	domainactivity "gxb.local/backend/v2/internal/domain/activity"
)

func TestRowLiftsCampaignInfo(t *testing.T) {
	campaignInfo := map[string]any{"campaign_list": map[string]any{"1001": map[string]any{"star": int64(3)}}}
	row := Row(domainactivity.Projection{TableID: 1199, IsOpen: 1, Details: map[string]any{"campaign_info": campaignInfo}})
	if row["campaign_info"] == nil {
		t.Fatalf("campaign_info not lifted: %#v", row)
	}
	if row["details"] == nil {
		t.Fatalf("details dropped: %#v", row)
	}
	other := Row(domainactivity.Projection{TableID: 1199, IsOpen: 1, Details: map[string]any{}})
	if _, present := other["campaign_info"]; present {
		t.Fatalf("campaign_info invented: %#v", other)
	}
}
