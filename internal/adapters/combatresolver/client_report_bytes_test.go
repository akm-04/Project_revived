package combatresolver

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os/exec"
	"path/filepath"
	"testing"

	"gxb.local/backend/v2/internal/content/combatcorpus"
	"gxb.local/backend/v2/internal/domain/combat"
)

// T0078: the phase-timing harness compares the phone's report hash with the
// server reference, so the device's canonical report bytes must be the
// server's canonical bytes. A structural comparison (json.Unmarshal then
// Marshal) hides the divergence, which is exactly how "160.7" versus
// "160.69999999999999" passed every earlier test on the host.

func runDeviceHarnessJIT(t *testing.T, luajit, engineRoot, planPath, stockMode string, jitOff bool) deviceHarnessResult {
	t.Helper()
	outputPath := filepath.Join(t.TempDir(), "out.json")
	args := []string{}
	if jitOff {
		args = append(args, "-joff")
	}
	args = append(args, filepath.Join(mustAbs(t, "testdata"), "clientengine_device_harness.lua"), engineRoot, planPath, outputPath, stockMode)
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

func firstReportByteDifference(server, client []byte) int {
	limit := min(len(server), len(client))
	for index := 0; index < limit; index++ {
		if server[index] != client[index] {
			return index
		}
	}
	if len(server) != len(client) {
		return limit
	}
	return -1
}

func reportByteExcerpt(value []byte, at, width int) string {
	start := max(at-width, 0)
	end := min(at+width, len(value))
	return string(value[start:end])
}

func TestClientReportBytesMatchServerLuaJIT(t *testing.T) {
	luajit := luajitBinary(t)
	corpus, err := combatcorpus.Load()
	if err != nil {
		t.Fatal(err)
	}
	hero := func(id int64) combat.Actor { return TemplateHero(t, id, 3, 20, 2) }
	basic := templateSnapshot(t, []combat.Actor{hero(10001001), hero(10001040)}, []combat.Actor{hero(10001002)})
	basic.EntropyPolicy = combat.ClientEntropyPolicyVersion
	raw := readFile(t, filepath.Join("testdata", "i9_10_topfloor_manchong_mirror.json"))
	topFloor, err := combat.DecodeSnapshot(raw, fmt.Sprintf("%x", sha256.Sum256(raw)))
	if err != nil {
		t.Fatal(err)
	}
	topFloor.EntropyPolicy = combat.ClientEntropyPolicyVersion
	fixtures := []engineFixture{
		{name: "template fight", snapshot: basic, root: sha256.Sum256([]byte("t0078-template"))},
		{name: "TOP_FLOOR recorded battle", snapshot: topFloor, root: sha256.Sum256([]byte("t0078-top-floor"))},
	}
	servers := make([]Result, len(fixtures))
	for index, fixture := range fixtures {
		servers[index], err = Resolve(corpus, fixture.snapshot, fixture.root)
		if err != nil {
			t.Fatalf("%s: server resolver: %v", fixture.name, err)
		}
	}
	engineRoot := deviceRoot(t)
	for _, mode := range []struct {
		name   string
		jitOff bool
	}{{name: "jit-on"}, {name: "jit-off", jitOff: true}} {
		t.Run(mode.name, func(t *testing.T) {
			for index, fixture := range fixtures {
				planPath := filepath.Join(t.TempDir(), "plan.lua")
				writePlan(t, planPath, corpus.ID(), []enginePlanJob{{
					name: fixture.name, input: jobInput(t, fixture.snapshot), seed: combat.ClientSeed(fixture.root),
				}})
				output := runDeviceHarnessJIT(t, luajit, engineRoot, planPath, "source", mode.jitOff)
				if output.Thrown != "" {
					t.Fatalf("%s: runner.run threw: %s", fixture.name, output.Thrown)
				}
				if output.Result == nil || output.Result.Result != "UPLOADED" {
					t.Fatalf("%s: result %+v", fixture.name, output.Result)
				}
				server, client := servers[index], []byte(output.Result.Report)
				offset := firstReportByteDifference(server.Report, client)
				if offset >= 0 {
					t.Fatalf("%s: report bytes differ first at %d\n  server %q\n  client %q",
						fixture.name, offset,
						reportByteExcerpt(server.Report, offset, 40), reportByteExcerpt(client, offset, 40))
				}
				serverHash := sha256.Sum256(server.Report)
				clientHash := sha256.Sum256(client)
				if hex.EncodeToString(serverHash[:]) != hex.EncodeToString(clientHash[:]) {
					t.Fatalf("%s: equal bytes hashed differently", fixture.name)
				}
			}
		})
	}
}
