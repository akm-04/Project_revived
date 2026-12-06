package operatorapi

import (
	"context"
	"net/url"
	"testing"

	eventscontent "gxb.local/backend/v2/internal/content/events"
)

// TestEventsAssetStatusReadServesTheGeneratedFile proves the G40 read through
// the same function the composition root binds: no activity returns the whole
// catalogue, an id returns its row, and an absent id answers UNKNOWN.
func TestEventsAssetStatusReadServesTheGeneratedFile(t *testing.T) {
	read := EventsAssetStatus()
	reply, err := read(context.Background(), url.Values{})
	if err != nil {
		t.Fatal(err)
	}
	page, ok := reply.(eventscontent.AssetStatusPage)
	if !ok {
		t.Fatalf("whole catalogue reply = %T", reply)
	}
	if len(page.Activities) != 234 || page.Source != "x43 event_asset_gaps EVENT_ASSET_SUMMARY.csv" {
		t.Fatalf("page = %+v", page.Source)
	}

	reply, err = read(context.Background(), url.Values{"activity_id": []string{"1002"}})
	if err != nil {
		t.Fatal(err)
	}
	entry, ok := reply.(eventscontent.AssetStatusEntry)
	if !ok || entry.ActivityID != 1002 || entry.Verdict != "GAPS" {
		t.Fatalf("activity 1002 reply = %#v", reply)
	}

	reply, err = read(context.Background(), url.Values{"activity_id": []string{"999999"}})
	if err != nil {
		t.Fatal(err)
	}
	unknown, ok := reply.(eventscontent.AssetStatusEntry)
	if !ok || unknown.Verdict != "UNKNOWN" {
		t.Fatalf("absent activity reply = %#v", reply)
	}

	if _, err := read(context.Background(), url.Values{"activity_id": []string{"0"}}); err == nil {
		t.Fatal("activity_id 0 must be refused")
	}
}
