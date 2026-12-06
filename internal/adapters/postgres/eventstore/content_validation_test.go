package eventstore

import (
	"testing"

	"gxb.local/backend/v2/internal/domain/events"
	itemsenergy "gxb.local/backend/v2/internal/domain/itemsenergy"
)

type fixedStream struct{ value uint64 }

func (stream fixedStream) Uniform(limit uint64) uint64 { return stream.value % limit }

func rollingGiftCatalog() itemsenergy.Catalog {
	return itemsenergy.Catalog{
		Items: map[int64]itemsenergy.Item{
			50001013:  {ID: 50001013, Type: 3, Stack: 99},
			40001001:  {ID: 40001001, Type: 3, Stack: 99},
			10001260:  {ID: 10001260, Type: -1},
			250000161: {ID: 250000161, Type: 24, Stack: 999999},
		},
		Gifts: map[int64]itemsenergy.Gift{
			90001063: {ID: 90001063, Items: []int64{50001013}, ItemNums: []int64{10}, Mana: 3000},
			90001064: {ID: 90001064, Drops: []int64{190013}, Mana: 8000},
		},
		Dropboxes: map[int64]itemsenergy.Dropbox{
			190013: {ID: 190013, Rolls: []itemsenergy.DropRoll{{ID: 1, ItemID: 40001001, ItemNum: 2, Rate: 10, RollType: 1}}},
			190014: {ID: 190014, Rolls: []itemsenergy.DropRoll{{ID: 1, ItemID: 10001260, ItemNum: 1, Rate: 10, RollType: 1}}},
			190015: {ID: 190015, Rolls: []itemsenergy.DropRoll{{ID: 1, ItemID: 250000161, ItemNum: 1, Rate: 10, RollType: 1}}},
		},
	}
}

func TestExpandGiftRollingDrawsDrops(t *testing.T) {
	catalog := rollingGiftCatalog()
	lines, found, err := expandGiftRolling(catalog.Gifts[90001064], catalog, fixedStream{})
	if err != nil || !found {
		t.Fatalf("found=%v err=%v", found, err)
	}
	want := []events.RewardLine{
		{Kind: events.RewardKindCurrency, ResourceKey: "mana", Amount: 8000},
		{Kind: events.RewardKindItem, ItemID: 40001001, Amount: 2},
	}
	if len(lines) != len(want) {
		t.Fatalf("lines = %+v", lines)
	}
	for index := range want {
		if lines[index] != want[index] {
			t.Fatalf("line %d = %+v, want %+v", index, lines[index], want[index])
		}
	}
	heroGift := itemsenergy.Gift{ID: 90001065, Drops: []int64{190014}}
	heroLines, found, err := expandGiftRolling(heroGift, catalog, fixedStream{})
	if err != nil || !found || len(heroLines) != 1 || heroLines[0].Kind != events.RewardKindHero || heroLines[0].ItemID != 10001260 {
		t.Fatalf("hero drop = %+v found=%v err=%v", heroLines, found, err)
	}
	// A generated horcrux instance has no event-claim owner: the gift stays
	// refused whole instead of silently dropping the drawn row or granting a stack.
	horcruxGift := itemsenergy.Gift{ID: 90001066, Drops: []int64{190015}}
	if _, found, err := expandGiftRolling(horcruxGift, catalog, fixedStream{}); err != nil || found {
		t.Fatalf("a horcrux drop must stay refused: found=%v err=%v", found, err)
	}
	fixedHorcruxGift := itemsenergy.Gift{ID: 90001067, Items: []int64{250000161}, ItemNums: []int64{1}}
	if _, found, err := expandGiftRolling(fixedHorcruxGift, catalog, fixedStream{}); err != nil || found {
		t.Fatalf("a fixed horcrux row must stay refused: found=%v err=%v", found, err)
	}
	if _, found, err := expandGift(fixedHorcruxGift, catalog); err != nil || found {
		t.Fatalf("a fixed horcrux row without stream must stay refused: found=%v err=%v", found, err)
	}
	if _, found, err := expandGift(catalog.Gifts[90001064], catalog); err != nil || found {
		t.Fatalf("a random drop row must stay refused without a stream: found=%v err=%v", found, err)
	}
	fixed, found, err := expandGift(catalog.Gifts[90001063], catalog)
	if err != nil || !found || len(fixed) != 2 || fixed[0].ItemID != 50001013 || fixed[0].Amount != 10 {
		t.Fatalf("fixed gift = %+v found=%v err=%v", fixed, found, err)
	}
}
