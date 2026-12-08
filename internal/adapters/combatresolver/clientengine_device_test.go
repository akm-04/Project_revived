package combatresolver

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"gxb.local/backend/v2/internal/content/combatcorpus"
	"gxb.local/backend/v2/internal/domain/combat"
)

// T0071: the device facade runs a wire job through the default engine, built
// from a fake cc.FileUtils over the release tree and the pinned corpus, and its
// result must match the server resolver on the same snapshot, seed and input.

type deviceHarnessResult struct {
	Capability bool `json:"capability"`
	// CapabilityTableLoads counts the corpus tables the capability probe loaded.
	// T0080: the probe runs on the UI thread for the first stock request, so it
	// must not decode tables there; the first job warms them instead.
	CapabilityTableLoads int `json:"capability_table_loads"`
	// V6: the login probe cost and the number of files it hashed there (always
	// zero; each file is verified on its first read instead).
	ProbeMS    int64 `json:"probe_ms"`
	ProbeFiles int   `json:"probe_files"`
	// CjsonUsed is the Opt A decode-path probe (stockMode "cjson").
	CjsonUsed bool `json:"cjson_used"`
	// Warm is the V6 frame-sliced corpus warm: call count, completion and the
	// fewest tables any one slice decoded.
	Warm struct {
		Calls         int  `json:"calls"`
		Done          bool `json:"done"`
		MinTableLoads int  `json:"min_table_loads"`
	} `json:"warm"`
	Thrown string        `json:"thrown"`
	Result *clientResult `json:"result"`
}

func deviceRoot(t *testing.T) string {
	t.Helper()
	root := materializeEngine(t)
	device, err := os.ReadFile(filepath.Join("..", "..", "..", "client", "ota", "src", "app", "gxb", "battle_device.lua"))
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(root, "app", "gxb", "battle_device.lua"), device)
	return root
}

func cloneTree(t *testing.T, source string) string {
	t.Helper()
	target := t.TempDir()
	err := filepath.WalkDir(source, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		relative, err := filepath.Rel(source, path)
		if err != nil {
			return err
		}
		destination := filepath.Join(target, relative)
		if entry.IsDir() {
			return os.MkdirAll(destination, 0o755)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(destination, data, 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
	return target
}

func runDeviceHarness(t *testing.T, luajit, engineRoot, planPath, stockMode string) deviceHarnessResult {
	t.Helper()
	outputPath := filepath.Join(t.TempDir(), "out.json")
	args := []string{
		filepath.Join(mustAbs(t, "testdata"), "clientengine_device_harness.lua"),
		engineRoot, planPath, outputPath, stockMode,
	}
	command := exec.Command(luajit, args...)
	command.Env = []string{}
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("device harness (%s): %v\n%s", stockMode, err, output)
	}

	var result deviceHarnessResult
	if err := json.Unmarshal(readFile(t, outputPath), &result); err != nil {
		t.Fatalf("device harness output (%s): %v", stockMode, err)
	}
	return result
}

func TestClientDeviceFacadeLuaJIT(t *testing.T) {
	luajit := luajitBinary(t)
	corpus, err := combatcorpus.Load()
	if err != nil {
		t.Fatal(err)
	}
	hero := func(id int64) combat.Actor { return TemplateHero(t, id, 3, 20, 2) }
	snapshot := templateSnapshot(t, []combat.Actor{hero(10001001), hero(10001040)}, []combat.Actor{hero(10001002)})
	snapshot.EntropyPolicy = combat.ClientEntropyPolicyVersion
	root := sha256.Sum256([]byte("t0071-device-facade"))
	server, err := Resolve(corpus, snapshot, root)
	if err != nil {
		t.Fatal(err)
	}
	planPath := filepath.Join(t.TempDir(), "plan.lua")
	writePlan(t, planPath, corpus.ID(), []enginePlanJob{{
		name:  "device facade job",
		input: jobInput(t, snapshot),
		seed:  combat.ClientSeed(root),
	}})

	base := deviceRoot(t)

	t.Run("plaintext source tree", func(t *testing.T) {
		output := runDeviceHarness(t, luajit, base, planPath, "source")
		if output.Thrown != "" {
			t.Fatalf("runner.run threw: %s", output.Thrown)
		}
		if !output.Capability {
			t.Fatal("capability false on a complete plaintext tree")
		}
		if output.CapabilityTableLoads != 0 {
			t.Fatalf("capability probe decoded %d corpus tables on the request path", output.CapabilityTableLoads)
		}
		// V6: the login probe indexes the manifest hashes only; the 55 MB SHA-256
		// verification happens lazily on each file's first read.
		if output.ProbeFiles != 0 {
			t.Fatalf("the capability probe hashed %d files on the login path", output.ProbeFiles)
		}
		if output.ProbeMS > 1000 {
			t.Fatalf("the login capability probe took %d ms", output.ProbeMS)
		}
		t.Logf("corpus probe: %d files in %d ms", output.ProbeFiles, output.ProbeMS)
		if !output.Warm.Done {
			t.Fatalf("warmStep never finished the corpus in %d calls", output.Warm.Calls)
		}
		if output.Warm.Calls < 2 {
			t.Fatalf("warmStep decoded the whole corpus in %d call(s), not frame-sliced", output.Warm.Calls)
		}
		if output.Warm.MinTableLoads < 1 {
			t.Fatalf("a warm slice decoded no table: %+v", output.Warm)
		}
		if output.Result == nil {
			t.Fatal("no result")
		}
		compareClientResult(t, "device facade job", server, *output.Result)
	})

	t.Run("corrupted vector file", func(t *testing.T) {
		root := cloneTree(t, base)
		vectors := readFile(t, filepath.Join(root, "app", "gxb", "battle", "selftest_vectors.json"))
		changed := strings.Replace(string(vectors), `"sum_first": 2148904099814184`, `"sum_first": 2148904099814185`, 1)
		if changed == string(vectors) {
			t.Fatal("first committed vector not found")
		}
		writeFile(t, filepath.Join(root, "app", "gxb", "battle", "selftest_vectors.json"), []byte(changed))
		output := runDeviceHarness(t, luajit, root, planPath, "source")
		if output.Capability {
			t.Fatal("capability true with a corrupted vector file")
		}
		if output.Result == nil || output.Result.Result != "DECLINED" || output.Result.DeclineReason != "SELF_TEST" {
			t.Fatalf("corrupted vectors result = %+v", output.Result)
		}
	})

	t.Run("missing manifest", func(t *testing.T) {
		root := cloneTree(t, base)
		if err := os.Remove(filepath.Join(root, "app", "gxb", "battle", "manifest.lua")); err != nil {
			t.Fatal(err)
		}
		output := runDeviceHarness(t, luajit, root, planPath, "source")
		if output.Capability {
			t.Fatal("capability true without a manifest")
		}
		if output.Result == nil || output.Result.Result != "DECLINED" || output.Result.DeclineReason != "LOAD_ERROR" {
			t.Fatalf("missing manifest result = %+v", output.Result)
		}
	})

	t.Run("invalid manifest", func(t *testing.T) {
		root := cloneTree(t, base)
		writeFile(t, filepath.Join(root, "app", "gxb", "battle", "manifest.lua"), []byte("return { engine_abi = \"GXB_CLIENT_ENGINE_V1\" }\n"))
		output := runDeviceHarness(t, luajit, root, planPath, "source")
		if output.Capability {
			t.Fatal("capability true with a manifest that has no corpus")
		}
		if output.Result == nil || output.Result.Result != "DECLINED" || output.Result.DeclineReason != "LOAD_ERROR" {
			t.Fatalf("invalid manifest result = %+v", output.Result)
		}
	})

	t.Run("compiled corpus modules", func(t *testing.T) {
		output := runDeviceHarness(t, luajit, base, planPath, "compiled")
		if output.Capability {
			t.Fatal("capability true when the corpus modules are LuaJIT bytecode")
		}
		if output.Result == nil || output.Result.Result != "DECLINED" || output.Result.DeclineReason != "LOAD_ERROR" {
			t.Fatalf("compiled corpus result = %+v", output.Result)
		}
	})

	t.Run("missing corpus module", func(t *testing.T) {
		root := cloneTree(t, base)
		if err := os.Remove(filepath.Join(root, "app", "gxb", "battle_corpus", "modules", "framework", "functions.lua")); err != nil {
			t.Fatal(err)
		}
		output := runDeviceHarness(t, luajit, root, planPath, "source")
		if output.Capability {
			t.Fatal("capability true without a corpus module")
		}
		if output.Result == nil || output.Result.Result != "DECLINED" || output.Result.DeclineReason != "LOAD_ERROR" {
			t.Fatalf("missing corpus module result = %+v", output.Result)
		}
	})

	t.Run("missing corpus table", func(t *testing.T) {
		root := cloneTree(t, base)
		if err := os.Remove(filepath.Join(root, "app", "gxb", "battle_corpus", "tables", "attr.json")); err != nil {
			t.Fatal(err)
		}
		output := runDeviceHarness(t, luajit, root, planPath, "source")
		if output.Capability {
			t.Fatal("capability true without a corpus table")
		}
		if output.Result == nil || output.Result.Result != "DECLINED" || output.Result.DeclineReason != "LOAD_ERROR" {
			t.Fatalf("missing corpus table result = %+v", output.Result)
		}
	})

	t.Run("corrupted corpus table fails on its first read", func(t *testing.T) {
		root := cloneTree(t, base)
		tablePath := filepath.Join(root, "app", "gxb", "battle_corpus", "tables", "attr.json")
		content := readFile(t, tablePath)
		tampered := bytes.Clone(content)
		// Flip one letter, not the JSON punctuation: the JSON still parses and
		// the table's own shape check has to catch it (the corpus SHA-256 check
		// was removed in e0025356).
		for index := range tampered {
			if tampered[index] >= 'a' && tampered[index] <= 'y' {
				tampered[index] = tampered[index] + 1
				break
			}
		}
		if bytes.Equal(tampered, content) {
			t.Fatal("no byte to flip in attr.json")
		}
		writeFile(t, tablePath, tampered)
		output := runDeviceHarness(t, luajit, root, planPath, "source")
		// V6: the login probe never hashes the corpus, so capability stays on;
		// the tampered byte is caught when the table is first read and the job
		// declines LOAD_ERROR before it can run.
		if !output.Capability {
			t.Fatal("capability false: the login probe still hashes the corpus")
		}
		if output.ProbeFiles != 0 {
			t.Fatalf("the capability probe hashed %d files on the login path", output.ProbeFiles)
		}
		if output.Result == nil || output.Result.Result != "DECLINED" || output.Result.DeclineReason != "LOAD_ERROR" {
			t.Fatalf("tampered corpus table result = %+v", output.Result)
		}
		if !strings.Contains(output.Result.Detail, "table attr") {
			t.Fatalf("tampered corpus detail = %q", output.Result.Detail)
		}
	})

	t.Run("host cjson decode path", func(t *testing.T) {
		output := runDeviceHarness(t, luajit, base, planPath, "cjson")
		if output.Thrown != "" {
			t.Fatalf("cjson harness threw: %s", output.Thrown)
		}
		if !output.CjsonUsed {
			t.Fatal("the device did not decode the corpus table through cjson")
		}
	})
}
