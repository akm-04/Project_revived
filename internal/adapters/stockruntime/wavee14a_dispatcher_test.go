package stockruntime

import (
	"math"
	"slices"
	"testing"

	d "gxb.local/backend/v2/internal/domain/events/wavee14a"
)

func TestWaveE14ADamage(t *testing.T) {
	if got, ok := waveE14ADamage(float64(1234.75)); !ok || got != 1234 {
		t.Fatalf("in-range damage = %d %v", got, ok)
	}
	if got, ok := waveE14ADamage(float64(d.DamageCap) * 3); !ok || got != d.DamageCap {
		t.Fatalf("over-cap damage = %d %v, want the cap", got, ok)
	}
	if got, ok := waveE14ADamage(float64(-1)); ok || got != 0 {
		t.Fatalf("negative damage = %d %v, want malformed", got, ok)
	}
	if _, ok := waveE14ADamage(math.NaN()); ok {
		t.Fatal("NaN damage accepted")
	}
	if _, ok := waveE14ADamage("x"); ok {
		t.Fatal("non-numeric damage accepted")
	}
}

func TestWaveE14ARentParamsAcceptsBothPetFamilies(t *testing.T) {
	cases := []struct {
		name   string
		params map[string]any
		want   bool
	}{
		{"absent", map[string]any{}, true},
		{"map fight pet family", map[string]any{"rent_pet_player": float64(7), "rent_pet": "110001001"}, true},
		{"boss fight pet family", map[string]any{"rent_pet_player_id": float64(7), "rent_pet_id": "110001001"}, true},
		{"player only", map[string]any{"rent_pet_player": float64(7)}, false},
		{"pet only", map[string]any{"rent_pet": "110001001"}, false},
		{"non-numeric pet", map[string]any{"rent_pet_player": float64(7), "rent_pet": "a"}, false},
		{"hero pair", map[string]any{"rent_player_id": float64(7), "rent_formation": "110001001"}, true},
		{"hero pair incomplete", map[string]any{"rent_player_id": float64(7)}, false},
		{"hero alternate pair", map[string]any{"rent_hero_player": float64(7), "rent_hero_id": "110001001"}, true},
	}
	for _, test := range cases {
		if got := waveE14ARentParams(test.params); got != test.want {
			t.Fatalf("%s: waveE14ARentParams = %v, want %v", test.name, got, test.want)
		}
	}
}

func TestWaveE14ARequestShapes(t *testing.T) {
	start, ok := waveE14AMapStart(map[string]any{
		"campaign_id": float64(119901), "formation": "1|2", "pet_id": float64(3),
	})
	if !ok || start.CampaignID != 119901 || len(start.Formation) != 2 || start.PetID != 3 {
		t.Fatalf("map start = %#v %v", start, ok)
	}
	result, ok := waveE14AMapResult(map[string]any{
		"campaign_id": float64(119901), "star": float64(2), "partner_ids": []any{float64(1), float64(2)},
	})
	if !ok || result.Star != 2 || len(result.Formation) != 2 {
		t.Fatalf("map result = %#v %v", result, ok)
	}
	if _, ok := waveE14AMapResult(map[string]any{"campaign_id": float64(1), "star": float64(1), "formation": "1|2"}); ok {
		t.Fatal("map result accepted a start-fight formation string")
	}
	boss, ok := waveE14ABossResult(map[string]any{
		"star": float64(1), "damage": float64(500.5), "formation": "1|2|3",
	})
	if !ok || boss.Star != 1 || boss.Damage != 500 || len(boss.Formation) != 3 {
		t.Fatalf("boss result = %#v %v", boss, ok)
	}
	times, ok := waveE14ATimes(map[string]any{"times": float64(10)})
	if !ok || times != 10 {
		t.Fatalf("times = %d %v", times, ok)
	}
	sub, ok := waveE14ASubPool(map[string]any{"sub_id": float64(2)})
	if !ok || sub != 2 {
		t.Fatalf("sub pool = %d %v", sub, ok)
	}
}

func TestWaveE14AMIDsAreNotInactive(t *testing.T) {
	for _, mid := range WaveE14AMIDs {
		if slices.Contains(InactiveModeMIDs, mid) {
			t.Fatalf("MID %d has a live owner and must not answer through the inactive dispatcher", mid)
		}
	}
	if slices.Contains(WaveE14AMIDs, uint16(2895)) {
		t.Fatal("2895 is dead client code and must stay unserved")
	}
}
