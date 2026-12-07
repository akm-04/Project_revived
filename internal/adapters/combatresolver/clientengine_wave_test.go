package combatresolver

import (
	"crypto/sha256"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gxb.local/backend/v2/internal/content/combatcorpus"
	"gxb.local/backend/v2/internal/domain/combat"
	"gxb.local/backend/v2/internal/testsupport/latency"
)

// V6 release qualification: a real 8-job LVBU_TOURNAMENT_TEMPLATE_V1 wave goes
// through the materialized OTA engine under the real LuaJIT, every report is
// byte-identical to the server resolver, the deferred wave GC keeps the heap
// under its cap and returns it at finishWave, and the wave finishes inside the
// release budget.
func TestClientEngineWaveQualificationLuaJIT(t *testing.T) {
	luajit := luajitBinary(t)
	corpus, err := combatcorpus.Load()
	if err != nil {
		t.Fatal(err)
	}
	corpusRoot := exportCorpus(t, corpus)
	engineRoot := materializeEngine(t)
	fixtures := engineFixtures(t, corpus)
	var lvbu engineFixture
	for _, fixture := range fixtures {
		if strings.Contains(fixture.name, "LVBU") {
			lvbu = fixture
			break
		}
	}
	if lvbu.name == "" {
		t.Fatal("no LVBU fixture")
	}

	const jobsInWave = 8
	jobs := make([]enginePlanJob, 0, jobsInWave)
	servers := make([]Result, 0, jobsInWave)
	input := jobInput(t, lvbu.snapshot)
	for index := 0; index < jobsInWave; index++ {
		root := sha256.Sum256([]byte(fmt.Sprintf("t0081-wave-%d", index)))
		server, err := Resolve(corpus, lvbu.snapshot, root)
		if err != nil {
			t.Fatalf("server resolve %d: %v", index, err)
		}
		servers = append(servers, server)
		jobs = append(jobs, enginePlanJob{
			name:  fmt.Sprintf("wave job %d", index),
			input: input,
			seed:  combat.ClientSeed(root),
		})
	}
	planPath := filepath.Join(t.TempDir(), "wave_plan.lua")
	writePlan(t, planPath, corpus.ID(), jobs)

	started := time.Now()
	harness := runClientEngineHarness(t, luajit, engineRoot, corpusRoot, planPath, filepath.Join(t.TempDir(), "wave.json"), "jit-on")
	wall := time.Since(started)
	if len(harness.Results) != jobsInWave {
		t.Fatalf("wave results = %d, want %d", len(harness.Results), jobsInWave)
	}
	var peakHeap uint64
	var engineMS uint64
	for index, server := range servers {
		compareClientResult(t, fmt.Sprintf("wave job %d", index), server, harness.Results[index])
		if harness.Results[index].HeapKB > peakHeap {
			peakHeap = harness.Results[index].HeapKB
		}
		engineMS += harness.Results[index].EngineMS
	}
	const heapCapKB = 460 * 1024
	if peakHeap > heapCapKB {
		t.Fatalf("wave peak heap %d KB is over the %d KB cap", peakHeap, heapCapKB)
	}
	sentinel := harness.Sentinel
	if sentinel.WaveMemoryKBAfter > sentinel.WaveMemoryKBBefore {
		t.Fatalf("finishWave grew the heap: %d -> %d KB", sentinel.WaveMemoryKBBefore, sentinel.WaveMemoryKBAfter)
	}
	const waveBudget = 150 * time.Second
	if !latency.Within(t, latency.Dedicated, wall, waveBudget) {
		t.Fatalf("8-job wave took %s, over the %s budget", wall, waveBudget)
	}
	t.Logf("8-job wave: wall %s, engine total %d ms, peak heap %d KB, finishWave %d -> %d KB",
		wall.Round(time.Millisecond), engineMS, peakHeap, sentinel.WaveMemoryKBBefore, sentinel.WaveMemoryKBAfter)
}
