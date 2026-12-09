package combatresolver

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"gxb.local/backend/v2/internal/content/combatcorpus"
	"gxb.local/backend/v2/internal/domain/combat"
)

// T0082: the shipped client engine compiles every module from text on every
// job. The phase harness wraps the host side of the exact device path (the
// same release tree, app.gxb.battle_device and runner the phone runs) so the
// split can be read before and after the compiled-chunk cache.

type phaseJob struct {
	Name        string  `json:"name"`
	Result      string  `json:"result"`
	Decline     string  `json:"decline_reason"`
	EngineMS    float64 `json:"engine_ms"`
	JIT         string  `json:"jit"`
	Star        int     `json:"star"`
	Frames      int     `json:"frames"`
	StartMS     float64 `json:"start_ms"`
	StepMS      float64 `json:"step_ms"`
	ReportMS    float64 `json:"report_ms"`
	ReportCheck string  `json:"report_checksum"`
	EnvCreateMS float64 `json:"env_create_ms"`
	DeepCopyMS  float64 `json:"deep_copy_ms"`
	ReadMS      float64 `json:"source_read_ms"`
	Reads       int     `json:"source_reads"`
	CompileMS   float64 `json:"compile_ms"`
	Compiles    int     `json:"compiles"`
	LoadMS      float64 `json:"bytecode_load_ms"`
	Loads       int     `json:"bytecode_loads"`
	TableMS     float64 `json:"table_decode_ms"`
	TableCalls  int     `json:"table_calls"`
}

type phaseModule struct {
	Name     string  `json:"name"`
	Compiles int     `json:"compiles"`
	MS       float64 `json:"ms"`
}

type phaseStats struct {
	CacheCompiled int     `json:"cache_compiled"`
	CacheLoaded   int     `json:"cache_loaded"`
	CompileMS     float64 `json:"compile_ms"`
	Compiles      int     `json:"compiles"`
	LoadMS        float64 `json:"bytecode_load_ms"`
	Loads         int     `json:"bytecode_loads"`
	ReadMS        float64 `json:"source_read_ms"`
	Reads         int     `json:"source_reads"`
	EnvCreateMS   float64 `json:"env_create_ms"`
	DeepCopyMS    float64 `json:"deep_copy_ms"`
	TableMS       float64 `json:"table_decode_ms"`
	TableCalls    int     `json:"table_calls"`
	WarmTableMS   float64 `json:"warm_table_ms"`
	WarmFailure   string  `json:"warm_failure"`
}

type phaseCache struct {
	FirstCompiles         int  `json:"first_compiles"`
	ReuseCompiles         int  `json:"reuse_compiles"`
	ReuseBytecodeLoads    int  `json:"reuse_bytecode_loads"`
	ChangedCorpusCompiles int  `json:"changed_corpus_compiles"`
	ChangedABICompiles    int  `json:"changed_abi_compiles"`
	FirstValue            int  `json:"first_value"`
	ReuseValue            int  `json:"reuse_value"`
	ChangedCorpusValue    int  `json:"changed_corpus_value"`
	EnvironmentIsolated   bool `json:"environment_isolated"`
}

// phaseBoundary is the 10 s clock jump the harness inserts between job
// preparation and the first slice: a run-only engine_ms cannot contain it.
type phaseBoundary struct {
	EngineMS float64 `json:"engine_ms"`
	StartMS  float64 `json:"start_ms"`
	StepMS   float64 `json:"step_ms"`
}

type phaseHook struct {
	OnFirstMS  float64 `json:"on_first_ms"`
	OffMS      float64 `json:"off_ms"`
	OnSecondMS float64 `json:"on_second_ms"`
}

type phaseOutput struct {
	Jobs     []phaseJob    `json:"jobs"`
	Modules  []phaseModule `json:"modules"`
	Stats    phaseStats    `json:"stats"`
	Cache    phaseCache    `json:"cache"`
	Hook     phaseHook     `json:"hook"`
	Boundary phaseBoundary `json:"boundary"`
	JIT      bool          `json:"jit"`
}

func taskSnapshot(t *testing.T, corpus *combatcorpus.Corpus) combat.Snapshot {
	t.Helper()
	hero := func(id int64) combat.Actor { return TemplateHero(t, id, 3, 20, 2) }
	snapshot := templateSnapshot(t, []combat.Actor{hero(10001001)}, []combat.Actor{hero(10001002)})
	snapshot.Battle.CampaignType = 57
	parameters, err := combat.CanonicalJSON(map[string]any{
		"mode": 1, "buffs_a": []int64{40010688, 40010689, 40010690, 40010707},
		"buffs_b": []int64{40010688, 40010689, 40010690, 40010707},
	})
	if err != nil {
		t.Fatal(err)
	}
	snapshot.Battle.Context = &combat.BattleContext{Transform: "TOP_FLOOR_TASK_V1", Parameters: parameters}
	snapshot.EntropyPolicy = combat.ClientEntropyPolicyVersion
	return snapshot
}

func topFloorRecordedSnapshot(t *testing.T) combat.Snapshot {
	t.Helper()
	raw := readFile(t, filepath.Join("testdata", "i9_10_topfloor_manchong_mirror.json"))
	snapshot, err := combat.DecodeSnapshot(raw, fmt.Sprintf("%x", sha256.Sum256(raw)))
	if err != nil {
		t.Fatal(err)
	}
	snapshot.EntropyPolicy = combat.ClientEntropyPolicyVersion
	return snapshot
}

func runPhaseHarness(t *testing.T, luajit, engineRoot, planPath, mode string) phaseOutput {
	t.Helper()
	outputPath := filepath.Join(t.TempDir(), "out.json")
	args := []string{}
	if mode == "jit-off" {
		args = append(args, "-joff")
	}
	args = append(args, filepath.Join(mustAbs(t, "testdata"), "clientengine_phases.lua"), engineRoot, planPath, outputPath)
	command := exec.Command(luajit, args...)
	command.Env = []string{}
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("phase harness (%s): %v\n%s", mode, err, output)
	}
	var result phaseOutput
	if err := json.Unmarshal(readFile(t, outputPath), &result); err != nil {
		t.Fatalf("phase harness output (%s): %v", mode, err)
	}
	return result
}

func TestClientEnginePhaseTimingLuaJIT(t *testing.T) {
	luajit := luajitBinary(t)
	corpus, err := combatcorpus.Load()
	if err != nil {
		t.Fatal(err)
	}
	engineRoot := deviceRoot(t)
	topFloor := topFloorRecordedSnapshot(t)
	task := taskSnapshot(t, corpus)
	topRoot := sha256.Sum256([]byte("t0082-top-floor"))
	taskRoot := sha256.Sum256([]byte("t0082-top-floor-task"))
	topSeed := combat.ClientSeed(topRoot)
	taskSeed := combat.ClientSeed(taskRoot)
	for label, fixture := range map[string]struct {
		snapshot combat.Snapshot
		root     [32]byte
	}{"TOP_FLOOR": {topFloor, topRoot}, "TOP_FLOOR_TASK": {task, taskRoot}} {
		started := time.Now()
		server, err := Resolve(corpus, fixture.snapshot, fixture.root)
		if err != nil {
			t.Fatalf("%s server reference: %v", label, err)
		}
		t.Logf("server %-18s %6.0f ms (star %d frames %d draws %d reseeds %d)", label,
			float64(time.Since(started).Milliseconds()), server.Outcome.Star, server.Outcome.Frames, server.EntropyDraws, server.EntropyReseeds)
	}
	jobs := []enginePlanJob{
		{name: "TOP_FLOOR cold", input: jobInput(t, topFloor), seed: topSeed},
		{name: "TOP_FLOOR warm", input: jobInput(t, topFloor), seed: topSeed},
		{name: "TOP_FLOOR_TASK cold", input: jobInput(t, task), seed: taskSeed},
		{name: "TOP_FLOOR_TASK warm", input: jobInput(t, task), seed: taskSeed},
	}
	planPath := filepath.Join(t.TempDir(), "plan.lua")
	writePlan(t, planPath, corpus.ID(), jobs)
	for _, mode := range []string{"jit-on", "jit-off"} {
		t.Run(mode, func(t *testing.T) {
			output := runPhaseHarness(t, luajit, engineRoot, planPath, mode)
			for _, job := range output.Jobs {
				t.Logf("%-18s %-8s star %d frames %5d engine %7.0f ms = start %7.0f + step %7.0f (report %6.0f) env %5.1f copy %6.1f read %6.1f/%2d compile %7.1f/%2d bytecode %5.1f/%2d table %5.1f/%2d",
					job.Name, job.Result, job.Star, job.Frames, job.EngineMS, job.StartMS, job.StepMS, job.ReportMS,
					job.EnvCreateMS, job.DeepCopyMS, job.ReadMS, job.Reads, job.CompileMS, job.Compiles,
					job.LoadMS, job.Loads, job.TableMS, job.TableCalls)
			}
			for index := 0; index < len(output.Modules); index++ {
				for other := index + 1; other < len(output.Modules); other++ {
					if output.Modules[other].MS > output.Modules[index].MS {
						output.Modules[index], output.Modules[other] = output.Modules[other], output.Modules[index]
					}
				}
			}
			limit := min(10, len(output.Modules))
			for _, module := range output.Modules[:limit] {
				t.Logf("module %-60s %6.1f ms (%d)", module.Name, module.MS, module.Compiles)
			}
			t.Logf("instruction hook: on %6.0f ms, off %6.0f ms, on again %6.0f ms", output.Hook.OnFirstMS, output.Hook.OffMS, output.Hook.OnSecondMS)
			t.Logf("stats %+v", output.Stats)
			if output.Stats.WarmFailure != "" {
				t.Fatalf("table warm-up failed: %s", output.Stats.WarmFailure)
			}
			// T51 A-260: engine_ms is the battle run alone (the prepared input
			// bound and the VM warm). The harness jumps its clock 10 s after
			// preparation, so an interval that starts before the run reports at
			// least that jump.
			if output.Boundary.EngineMS <= 0 || output.Boundary.EngineMS >= 5000 || output.Boundary.EngineMS > output.Boundary.StepMS {
				t.Fatalf("engine_ms %.0f covers the 10 s preparation gap (start %.1f ms, step %.1f ms)", output.Boundary.EngineMS, output.Boundary.StartMS, output.Boundary.StepMS)
			}
			// T51 A-261: the runner labels the state its slices actually ran
			// under, which is interpreted in both host modes.
			for _, job := range output.Jobs {
				if job.JIT != "off" {
					t.Fatalf("%s labelled execution state %q under host jit %s; every slice runs interpreted", job.Name, job.JIT, mode)
				}
			}
			if output.Jobs[0].ReportCheck != output.Jobs[1].ReportCheck {
				t.Fatal("the warm job's report differs from the cold job's")
			}
			if output.Jobs[2].ReportCheck != output.Jobs[3].ReportCheck {
				t.Fatal("the warm task job's report differs from the cold job's")
			}
			if output.Jobs[0].Compiles == 0 {
				t.Fatal("the first job compiled no module")
			}
			for _, warm := range output.Jobs[1:] {
				if warm.Compiles != 0 || warm.Loads == 0 || warm.Reads != 0 {
					t.Fatalf("a warm job did not reuse the compiled-chunk cache: %+v", warm)
				}
			}
			cache := output.Cache
			if cache.FirstCompiles != 1 || cache.ReuseCompiles != 0 || cache.ReuseBytecodeLoads == 0 {
				t.Fatalf("cache reuse: %+v", cache)
			}
			if cache.ChangedCorpusCompiles != 1 || cache.ChangedABICompiles != 1 {
				t.Fatalf("a corpus or ABI change did not invalidate the cache: %+v", cache)
			}
			if cache.FirstValue != 1 || cache.ReuseValue != 1 || cache.ChangedCorpusValue != 1 || !cache.EnvironmentIsolated {
				t.Fatalf("a cached module leaked a job global: %+v", cache)
			}
		})
	}
}
