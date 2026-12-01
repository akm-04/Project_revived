package combatresolver

import (
	"encoding/json"
	"os/exec"
	"path/filepath"
	"testing"
)

// T0072 A248: the runner owns its timeout count hook and JIT switch only for
// the length of each protected coroutine.resume slice. Unrelated host code
// between slices must never receive GXB_BATTLE_TIMEOUT, and the exact host
// hook and JIT state must be back after every slice, on JIT on and off.
type hookScopeResult struct {
	Started                 bool   `json:"started"`
	HookBefore              bool   `json:"hook_before"`
	HookRestoredAfterStart  bool   `json:"hook_restored_after_start"`
	JITSameAfterStart       bool   `json:"jit_same_after_start"`
	HostCodeOK              bool   `json:"host_code_ok"`
	HostFailure             string `json:"host_failure"`
	HookAfterHostCode       bool   `json:"hook_after_host_code"`
	JITSameAfterHostCode    bool   `json:"jit_same_after_host_code"`
	Stepped                 bool   `json:"stepped"`
	DeclineReason           string `json:"decline_reason"`
	HookRestoredAfterFinish bool   `json:"hook_restored_after_finish"`
	JITSameAfterFinish      bool   `json:"jit_same_after_finish"`
	Mode                    string `json:"mode"`
}

func runHookScopeHarness(t *testing.T, luajit, runner, environment, outputPath, mode, hostHook string) hookScopeResult {
	t.Helper()
	args := []string{}
	if mode == "jit-off" {
		args = append(args, "-joff")
	}
	args = append(args, filepath.Join(mustAbs(t, "testdata"), "clientengine_hook_scope.lua"), runner, environment, outputPath, mode, hostHook)
	command := exec.Command(luajit, args...)
	command.Env = []string{}
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("hook scope harness (%s, %s): %v\n%s", mode, hostHook, err, output)
	}
	var result hookScopeResult
	if err := json.Unmarshal(readFile(t, outputPath), &result); err != nil {
		t.Fatalf("hook scope output (%s, %s): %v", mode, hostHook, err)
	}
	return result
}

func TestClientEngineHookScopeLuaJIT(t *testing.T) {
	luajit := luajitBinary(t)
	runner := filepath.Join("..", "..", "..", "client", "ota", "src", "app", "gxb", "battle", "runner.lua")
	environment := filepath.Join("..", "..", "..", "client", "ota", "src", "app", "gxb", "battle", "env.lua")
	for _, mode := range []string{"jit-on", "jit-off"} {
		for _, hostHook := range []string{"no-host-hook", "host-hook"} {
			t.Run(mode+"/"+hostHook, func(t *testing.T) {
				outputPath := filepath.Join(t.TempDir(), "out.json")
				result := runHookScopeHarness(t, luajit, runner, environment, outputPath, mode, hostHook)
				if !result.Started {
					t.Fatal("the synthetic driver did not suspend")
				}
				if result.HookBefore != (hostHook == "host-hook") {
					t.Fatalf("host hook before the job = %v on %s", result.HookBefore, hostHook)
				}
				if !result.HookRestoredAfterStart {
					t.Fatal("the host hook is not restored at the job's first yield")
				}
				if !result.JITSameAfterStart {
					t.Fatal("the host JIT state changed at the job's first yield")
				}
				if !result.HostCodeOK {
					t.Fatalf("unrelated host code between slices failed: %s", result.HostFailure)
				}
				if !result.HookAfterHostCode {
					t.Fatal("unrelated host code ran with the battle hook installed")
				}
				if !result.JITSameAfterHostCode {
					t.Fatal("unrelated host code ran with the job's JIT switch")
				}
				if result.Stepped {
					t.Fatal("the job's own next slice did not stop on the wall-time budget")
				}
				if result.DeclineReason != "TIMEOUT" {
					t.Fatalf("the job's own slice decline = %q, want TIMEOUT", result.DeclineReason)
				}
				if !result.HookRestoredAfterFinish {
					t.Fatal("the host hook is not restored after the job completes")
				}
				if !result.JITSameAfterFinish {
					t.Fatal("the host JIT state changed after the job completes")
				}
				if result.Mode != mode {
					t.Fatalf("harness mode = %q", result.Mode)
				}
			})
		}
	}
}
