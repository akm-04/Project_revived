package stockruntime

import (
	"math"
	"slices"
	"testing"

	"gxb.local/backend/v2/internal/protocol/mids"
)

func TestWaveE14DMIDsAreKnownHTTPMIDs(t *testing.T) {
	seen := map[uint16]bool{}
	for _, mid := range WaveE14DMIDs {
		descriptor, known := mids.Lookup(mid)
		if !known || descriptor.Transport != mids.HTTP || seen[mid] {
			t.Fatalf("MID %d known=%v transport=%v duplicate=%v", mid, known, descriptor.Transport, seen[mid])
		}
		seen[mid] = true
	}
	if slices.Contains(InactiveModeMIDs, fifthAnniInfoMID) {
		t.Fatal("3040 has a live owner and must not answer through the inactive dispatcher")
	}
}

func TestWaveE14DPipe(t *testing.T) {
	if got, ok := waveE14DPipe("1|2|3"); !ok || len(got) != 3 || got[2] != 3 {
		t.Fatalf("pipe = %v %v", got, ok)
	}
	if _, ok := waveE14DPipe(""); ok {
		t.Fatal("empty pipe accepted")
	}
	if _, ok := waveE14DPipe("1||3"); ok {
		t.Fatal("empty element accepted")
	}
	if _, ok := waveE14DPipe(float64(1)); ok {
		t.Fatal("non-string pipe accepted")
	}
}

func TestWaveE14DLock(t *testing.T) {
	params := map[string]any{"pool_1": "1", "pool_2": "4|5", "pool_3": "12|13|14"}
	request, ok := waveE14DLock(params)
	if !ok || len(request.Pools) != 3 || len(request.Pools[2]) != 3 {
		t.Fatalf("lock = %+v %v", request, ok)
	}
	if _, ok := waveE14DLock(map[string]any{"pool_1": "1", "pool_2": "4"}); ok {
		t.Fatal("missing pool accepted")
	}
}

func TestWaveE14DSend(t *testing.T) {
	params := map[string]any{"to_player": float64(7), "ids": "1|3", "nums": "2|1", "show_point": float64(99)}
	request, ok := waveE14DSend(params)
	if !ok || request.ToPlayer != 7 || len(request.IDs) != 2 || request.Nums[0] != 2 || request.ShowPoint != 99 {
		t.Fatalf("send = %+v %v", request, ok)
	}
	if _, ok := waveE14DSend(map[string]any{"to_player": float64(7), "ids": "1|3", "nums": "2", "show_point": float64(1)}); ok {
		t.Fatal("mismatched ids and nums accepted")
	}
	if _, ok := waveE14DSend(map[string]any{"to_player": float64(7), "ids": "1", "nums": "2", "show_point": float64(1), "extra": 1}); ok {
		t.Fatal("unknown parameter accepted")
	}
}

func TestWaveE14DFight(t *testing.T) {
	start, ok := waveE14DFight(map[string]any{"formation": "100001001"}, false)
	if !ok || len(start.Formation) != 1 {
		t.Fatalf("start = %+v %v", start, ok)
	}
	result, ok := waveE14DFight(map[string]any{"formation": "100001001", "damage": float64(500)}, true)
	if !ok || result.Damage != 500 {
		t.Fatalf("result = %+v %v", result, ok)
	}
	if _, ok := waveE14DFight(map[string]any{"formation": "100001001"}, true); ok {
		t.Fatal("result without damage accepted")
	}
	if _, ok := waveE14DFight(map[string]any{"formation": "100001001", "rent_pet_id": 5}, false); ok {
		t.Fatal("lone rent id accepted")
	}
	if _, ok := waveE14DFight(map[string]any{"formation": "100001001", "rent_pet_id": "1001", "rent_pet_player_id": float64(7)}, false); !ok {
		t.Fatal("complete rent pair refused")
	}
}

func TestWaveE14DDamage(t *testing.T) {
	if got, ok := waveE14DDamage(float64(1234)); !ok || got != 1234 {
		t.Fatalf("damage = %d %v", got, ok)
	}
	if got, ok := waveE14DDamage(float64(1e12)); !ok || got != 10000000 {
		t.Fatalf("cap = %d %v", got, ok)
	}
	if _, ok := waveE14DDamage(float64(-1)); ok {
		t.Fatal("negative damage accepted")
	}
	if _, ok := waveE14DDamage(math.NaN()); ok {
		t.Fatal("NaN damage accepted")
	}
}
