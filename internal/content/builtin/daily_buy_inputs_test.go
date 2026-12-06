package builtin

import (
	"encoding/json"
	"testing"
)

func TestDailyBuyInputsCurrentCounts(t *testing.T) {
	raw, err := GeneratedFile("daily_buy_input_catalog.json")
	if err != nil {
		t.Fatal(err)
	}
	var daily DailyBuyInputCatalog
	if err := json.Unmarshal(raw, &daily); err != nil {
		t.Fatal(err)
	}
	if err := daily.QualifyDailyBuyInputs(); err != nil {
		t.Fatal(err)
	}
	counts := daily.SourceRowCounts
	if counts.GiftRowsReferenced != 2721 || counts.DropboxesReferenced != 192 {
		t.Fatalf("daily buy inputs count drift %+v: update this pin only with a new event wave", counts)
	}
}

func TestDailyBuyInputsAcceptsOlderRevisionCounts(t *testing.T) {
	raw, err := GeneratedFile("daily_buy_input_catalog.json")
	if err != nil {
		t.Fatal(err)
	}
	var daily DailyBuyInputCatalog
	if err := json.Unmarshal(raw, &daily); err != nil {
		t.Fatal(err)
	}
	daily.Gifts = daily.Gifts[:len(daily.Gifts)-90]
	daily.SourceRowCounts.GiftRowsReferenced = len(daily.Gifts)
	if err := daily.QualifyDailyBuyInputs(); err != nil {
		t.Fatalf("a pinned older revision with fewer gift rows must still qualify: %v", err)
	}
	daily.SourceRowCounts.GiftRowsReferenced++
	if err := daily.QualifyDailyBuyInputs(); err == nil {
		t.Fatal("a gift table that disagrees with its declared count must not qualify")
	}
}
