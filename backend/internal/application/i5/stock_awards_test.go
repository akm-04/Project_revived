package i5

import (
	"reflect"
	"testing"
)

// TestStockRepresentableBulkAwardsNamesCurrency reproduces bug #150: campaign
// story mission 90007 rewards only mana and crystal, and the numeric-only
// filter returned an empty awards list that crashed AlertAwardWindow.
func TestStockRepresentableBulkAwardsNamesCurrency(t *testing.T) {
	got := StockRepresentableBulkAwards([]Award{
		{ResourceKey: "mana", ItemNum: 70000},
		{ResourceKey: "crystal", ItemNum: 10},
		{ResourceKey: "mana", ItemNum: 15000},
	})
	want := []map[string]any{
		{"table_id": int64(-1), "item_num": int64(70000), "mana": int64(70000), "is_partner": false, "to_stone": false},
		{"table_id": int64(-1), "item_num": int64(10), "crystal": int64(10), "is_partner": false, "to_stone": false},
		{"table_id": int64(-1), "item_num": int64(15000), "mana": int64(15000), "is_partner": false, "to_stone": false},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("currency awards=%#v want %#v", got, want)
	}
}

func TestStockRepresentableBulkAwardsKeepsItemsAndDropsUnnamedEffects(t *testing.T) {
	got := StockRepresentableBulkAwards([]Award{
		{TableID: 9001, ItemNum: 3},
		{ItemNum: 10},
		{ResourceKey: "mana", ItemNum: 0},
	})
	want := []map[string]any{{"table_id": int64(9001), "item_num": int64(3), "is_partner": false, "to_stone": false}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("awards=%#v want %#v", got, want)
	}
}
