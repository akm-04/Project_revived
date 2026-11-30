package combatresolver

import (
	"bytes"
	"crypto/sha256"
	"math"
	"strings"
	"testing"

	lua "github.com/yuin/gopher-lua"

	"gxb.local/backend/v2/internal/content/combatcorpus"
	"gxb.local/backend/v2/internal/domain/combat"
)

func mrgMachine(t *testing.T, policy string, root [32]byte) (*machine, *combat.ClientStream) {
	t.Helper()
	corpus, err := combatcorpus.Load()
	if err != nil {
		t.Fatal(err)
	}
	snapshot := templateSnapshot(t, []combat.Actor{TemplateHero(t, 10001001, 3, 20, 2)}, []combat.Actor{TemplateHero(t, 10001002, 3, 20, 2)})
	snapshot.EntropyPolicy = policy
	m, err := newMachine(corpus, snapshot, root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { m.state.Close() })
	return m, combat.NewClientStream(root)
}

func probeNumber(t *testing.T, m *machine, expression string) float64 {
	t.Helper()
	if err := m.run("probe_value = "+expression, "mrg probe"); err != nil {
		t.Fatalf("%s: %v", expression, err)
	}
	value, ok := m.state.GetGlobal("probe_value").(lua.LNumber)
	if !ok {
		t.Fatalf("%s returned %s", expression, m.state.GetGlobal("probe_value").Type())
	}
	return float64(value)
}

func TestMRGSnapshotBindsClientStream(t *testing.T) {
	root := sha256.Sum256([]byte("mrg-resolver-adapter-root"))
	m, expected := mrgMachine(t, combat.ClientEntropyPolicyVersion, root)
	if m.clientStream == nil || m.stream != nil {
		t.Fatalf("MRG snapshot bound legacy=%v client=%v", m.stream != nil, m.clientStream != nil)
	}
	wantFirst := expected.Float()
	if got := probeNumber(t, m, "math.random()"); math.Float64bits(got) != math.Float64bits(wantFirst) {
		t.Fatalf("random() = %.17g, want %.17g", got, wantFirst)
	}
	if got := probeNumber(t, m, "math.random(10)"); int64(got) != mustRandom(t, expected, 10) {
		t.Fatalf("random(10) = %v", got)
	}
	if got := probeNumber(t, m, "math.random(-5, 5)"); int64(got) != mustRange(t, expected, -5, 5) {
		t.Fatalf("random(-5,5) = %v", got)
	}
	if got := probeNumber(t, m, "math.random(\"6\")"); int64(got) != mustRandom(t, expected, 6) {
		t.Fatalf("random(6 string) = %v", got)
	}
	if err := m.run("math.randomseed(7) math.randomseed('9')", "reseed probe"); err != nil {
		t.Fatalf("reseed: %v", err)
	}
	if err := expected.Reseed(7); err != nil {
		t.Fatal(err)
	}
	if err := expected.Reseed(9); err != nil {
		t.Fatal(err)
	}
	if got := probeNumber(t, m, "math.random()"); math.Float64bits(got) != math.Float64bits(expected.Float()) {
		t.Fatalf("a reseed moved the stream: %.17g want %.17g", got, expected.Float())
	}
	if m.clientStream.Draws != expected.Draws || m.clientStream.Reseeds != expected.Reseeds {
		t.Fatalf("counters %d/%d, want %d/%d", m.clientStream.Draws, m.clientStream.Reseeds, expected.Draws, expected.Reseeds)
	}
}

func TestMRGAdapterRefusalsConsumeNothing(t *testing.T) {
	root := sha256.Sum256([]byte("mrg-resolver-refusal-root"))
	m, expected := mrgMachine(t, combat.ClientEntropyPolicyVersion, root)
	if got := probeNumber(t, m, "math.random()"); math.Float64bits(got) != math.Float64bits(expected.Float()) {
		t.Fatal("first draw")
	}
	for _, expression := range []string{
		"math.random(0)",
		"math.random(-1)",
		"math.random(2147483649)",
		"math.random(1.5)",
		"math.random(0/0)",
		"math.random(1/0)",
		"math.random(1, 0)",
		"math.random(0, 2147483648)",
		"math.random(1, 2, 3)",
		"math.randomseed(1.5)",
		"math.randomseed(0/0)",
		"math.randomseed(9007199254740992)",
	} {
		err := m.run(expression, "refusal probe")
		if err == nil || !strings.Contains(err.Error(), "COMBAT_STREAM_ARGUMENT") {
			t.Fatalf("%s: %v", expression, err)
		}
		if m.clientStream.Draws != expected.Draws || m.clientStream.Reseeds != expected.Reseeds {
			t.Fatalf("%s consumed a draw or reseed", expression)
		}
	}
	if got := probeNumber(t, m, "math.random()"); math.Float64bits(got) != math.Float64bits(expected.Float()) {
		t.Fatal("a refused call moved the stream")
	}
	if got := probeNumber(t, m, "math.random(1, 2147483648)"); int64(got) != mustRange(t, expected, 1, 2147483648) {
		t.Fatalf("maximum width = %v", got)
	}
}

func TestLegacySnapshotKeepsLegacyStream(t *testing.T) {
	root := sha256.Sum256([]byte("legacy-resolver-adapter-root"))
	m, _ := mrgMachine(t, combat.EntropyPolicyVersion, root)
	if m.stream == nil || m.clientStream != nil {
		t.Fatalf("legacy snapshot bound legacy=%v client=%v", m.stream != nil, m.clientStream != nil)
	}
	err := m.run("math.random(0)", "legacy refusal probe")
	if err == nil || strings.Contains(err.Error(), "COMBAT_STREAM_ARGUMENT") || !strings.Contains(err.Error(), "random argument") {
		t.Fatalf("legacy refusal changed: %v", err)
	}
}

func TestMRGSnapshotResolvesKAT(t *testing.T) {
	corpus, err := combatcorpus.Load()
	if err != nil {
		t.Fatal(err)
	}
	snapshot := templateSnapshot(t, []combat.Actor{TemplateHero(t, 10001001, 3, 20, 2)}, []combat.Actor{TemplateHero(t, 10001002, 3, 20, 2)})
	snapshot.EntropyPolicy = combat.ClientEntropyPolicyVersion
	root := sha256.Sum256([]byte("mrg-resolve-root"))
	first, err := Resolve(corpus, snapshot, root)
	if err != nil {
		t.Fatal(err)
	}
	second, err := Resolve(corpus, snapshot, root)
	if err != nil || !bytes.Equal(first.Report, second.Report) || first.EntropyDraws != second.EntropyDraws {
		t.Fatalf("MRG resolution is not deterministic: %v", err)
	}
	if first.EntropyDraws == 0 || first.Outcome.Frames <= 0 {
		t.Fatalf("MRG battle did not draw: %+v", first.Outcome)
	}
	legacy := snapshot
	legacy.EntropyPolicy = combat.EntropyPolicyVersion
	oldFirst, err := Resolve(corpus, legacy, root)
	if err != nil {
		t.Fatalf("legacy resolution failed: %v", err)
	}
	oldSecond, err := Resolve(corpus, legacy, root)
	if err != nil || !bytes.Equal(oldFirst.Report, oldSecond.Report) || oldFirst.EntropyDraws != oldSecond.EntropyDraws {
		t.Fatalf("legacy resolution changed: %v", err)
	}
}

func mustRandom(t *testing.T, stream *combat.ClientStream, high float64) int64 {
	t.Helper()
	value, err := stream.Random(high)
	if err != nil {
		t.Fatal(err)
	}
	return value
}

func mustRange(t *testing.T, stream *combat.ClientStream, low, high float64) int64 {
	t.Helper()
	value, err := stream.Range(low, high)
	if err != nil {
		t.Fatal(err)
	}
	return value
}
