package stockruntime

import (
	"math"
	"testing"

	d "gxb.local/backend/v2/internal/domain/events/wavee13a"
)

func TestWaveE13ADamage(t *testing.T) {
	if got, ok := waveE13ADamage(float64(1234)); !ok || got != 1234 {
		t.Fatalf("in-range damage = %d %v", got, ok)
	}
	if got, ok := waveE13ADamage(float64(d.DamageCap)); !ok || got != d.DamageCap {
		t.Fatalf("cap damage = %d %v", got, ok)
	}
	if got, ok := waveE13ADamage(float64(d.DamageCap) * 3); !ok || got != d.DamageCap {
		t.Fatalf("over-cap damage = %d %v, want the cap", got, ok)
	}
	if got, ok := waveE13ADamage(float64(-1)); ok || got != 0 {
		t.Fatalf("negative damage = %d %v, want malformed", got, ok)
	}
	if _, ok := waveE13ADamage(math.NaN()); ok {
		t.Fatal("NaN damage accepted")
	}
	if _, ok := waveE13ADamage("x"); ok {
		t.Fatal("non-numeric damage accepted")
	}
}

func TestWaveE13ARentPair(t *testing.T) {
	cases := []struct {
		name   string
		params map[string]any
		want   bool
	}{
		{"absent", map[string]any{}, true},
		{"pair", map[string]any{"rent_player_id": float64(7), "rent_formation": "110001001"}, true},
		{"player only", map[string]any{"rent_player_id": float64(7)}, false},
		{"formation only", map[string]any{"rent_formation": "110001001"}, false},
		{"empty formation", map[string]any{"rent_player_id": float64(7), "rent_formation": ""}, false},
		{"non-numeric formation", map[string]any{"rent_player_id": float64(7), "rent_formation": "a|b"}, false},
	}
	for _, test := range cases {
		if got := waveE13ARentPair(test.params); got != test.want {
			t.Fatalf("%s: waveE13ARentPair = %v, want %v", test.name, got, test.want)
		}
	}
}
