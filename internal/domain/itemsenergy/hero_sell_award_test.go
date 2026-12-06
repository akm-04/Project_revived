package itemsenergy

import (
	"errors"
	"testing"
)

func heroSellFixture() HeroSellAwardCatalog {
	return HeroSellAwardCatalog{
		Revision: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		Gifts: map[int64]HeroSellAward{
			9001: {GiftID: 9001, Owners: []int64{5001}, Items: []int64{1001, 5002}, ItemNums: []int64{1, 5}},
		},
	}
}

func TestHeroSellAwardResolveAndValidateGift(t *testing.T) {
	catalog := heroSellFixture()
	award, err := catalog.Resolve(9001)
	if err != nil || award.GiftID != 9001 || len(award.Owners) != 1 || award.Owners[0] != 5001 {
		t.Fatalf("resolve = %+v %v", award, err)
	}
	if _, err := catalog.Resolve(9002); !errors.Is(err, ErrRefused) {
		t.Fatalf("unknown gift = %v", err)
	}
	gift := Gift{ID: 9001, Items: []int64{1001, 5002}, ItemNums: []int64{1, 5}}
	if err := catalog.ValidateGift(gift); err != nil {
		t.Fatal(err)
	}
	gift.ItemNums = []int64{1, 4}
	if err := catalog.ValidateGift(gift); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("drifted gift = %v", err)
	}
}

func TestHeroSellAwardTuningGate(t *testing.T) {
	catalog := heroSellFixture()
	tuned, err := catalog.Tune(Tuning{HeroSellGifts: map[string]HeroSellGiftTuning{
		"9001": {MinVIP: 4, MinLevel: 10},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if err := tuned.Eligible(9001, 3, 50); !errors.Is(err, ErrRefused) {
		t.Fatalf("low VIP = %v", err)
	}
	if err := tuned.Eligible(9001, 4, 9); !errors.Is(err, ErrRefused) {
		t.Fatalf("low level = %v", err)
	}
	if err := tuned.Eligible(9001, 4, 10); err != nil {
		t.Fatalf("eligible = %v", err)
	}
	off, err := catalog.Tune(Tuning{HeroSellGifts: map[string]HeroSellGiftTuning{"9001": {Off: true}}})
	if err != nil || !errors.Is(off.Eligible(9001, 99, 99), ErrRefused) {
		t.Fatalf("off = %v %v", off, err)
	}
	for _, invalid := range []Tuning{
		{HeroSellGifts: map[string]HeroSellGiftTuning{"9002": {Off: true}}},
		{HeroSellGifts: map[string]HeroSellGiftTuning{"9001": {MinVIP: -1}}},
		{HeroSellGifts: map[string]HeroSellGiftTuning{"not-a-number": {Off: true}}},
	} {
		if _, err := catalog.Tune(invalid); err == nil {
			t.Fatalf("invalid overlay accepted: %+v", invalid)
		}
	}
}
