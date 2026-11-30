package clientengine

import (
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
	"testing"

	lua "github.com/yuin/gopher-lua"

	"gxb.local/backend/v2/internal/domain/combat"
)

// VectorsJSON is the committed known-answer set (CLIENT_BATTLE_ROUTE_V3 ruling 13).
//
//go:embed testdata/mrg32k3a_vectors.json
var VectorsJSON []byte

// CheckLua is the shared harness gopher-lua and LuaJIT both execute.
//
//go:embed testdata/mrg32k3a_check.lua
var CheckLua string

type mrgStep struct {
	Step   int    `json:"step"`
	First  uint32 `json:"first"`
	Second uint32 `json:"second"`
	U      string `json:"u"`
}

type mrgMillion struct {
	Steps     int    `json:"steps"`
	SumFirst  uint64 `json:"sum_first"`
	SumSecond uint64 `json:"sum_second"`
	First     uint32 `json:"first"`
	Second    uint32 `json:"second"`
	U         string `json:"u"`
}

type mrgRun struct {
	Name        string     `json:"name"`
	SeedWords   [6]uint32  `json:"seed_words"`
	Checkpoints []mrgStep  `json:"checkpoints"`
	Million     mrgMillion `json:"million"`
}

type mrgSeeding struct {
	Name      string    `json:"name"`
	RootHex   string    `json:"root_hex"`
	SeedWords [6]uint32 `json:"seed_words"`
	First     mrgStep   `json:"first"`
}

type mrgArgument struct {
	Kind  string          `json:"kind"`
	Value json.RawMessage `json:"value"`
}

type mrgExpect struct {
	U       string `json:"u"`
	Value   *int64 `json:"value"`
	Error   string `json:"error"`
	Draws   uint64 `json:"draws"`
	Reseeds uint64 `json:"reseeds"`
}

type mrgOperation struct {
	Op     string        `json:"op"`
	Args   []mrgArgument `json:"args"`
	Expect mrgExpect     `json:"expect"`
}

type mrgCase struct {
	Name       string         `json:"name"`
	SeedWords  [6]uint32      `json:"seed_words"`
	Operations []mrgOperation `json:"operations"`
	Final      struct {
		Draws   uint64 `json:"draws"`
		Reseeds uint64 `json:"reseeds"`
	} `json:"final"`
}

type mrgVectors struct {
	Policy    string          `json:"policy"`
	Domain    string          `json:"domain"`
	Constants json.RawMessage `json:"constants"`
	Seeding   []mrgSeeding    `json:"seeding"`
	Runs      []mrgRun        `json:"runs"`
	Cases     []mrgCase       `json:"cases"`
}

func loadVectors(t *testing.T) mrgVectors {
	t.Helper()
	var vectors mrgVectors
	if err := json.Unmarshal(VectorsJSON, &vectors); err != nil {
		t.Fatalf("vectors: %v", err)
	}
	if vectors.Policy != combat.ClientEntropyPolicyVersion || vectors.Domain != combat.ClientStreamDomain {
		t.Fatalf("vector policy %q domain %q", vectors.Policy, vectors.Domain)
	}
	if len(vectors.Seeding) == 0 || len(vectors.Runs) < 4 || len(vectors.Cases) == 0 {
		t.Fatalf("vector set is incomplete: %d seeding, %d runs, %d cases", len(vectors.Seeding), len(vectors.Runs), len(vectors.Cases))
	}
	return vectors
}

func assertBits(t *testing.T, got float64, encoded, context string) {
	t.Helper()
	want, err := strconv.ParseFloat(encoded, 64)
	if err != nil {
		t.Fatalf("%s: expected value %q: %v", context, encoded, err)
	}
	if math.Float64bits(got) != math.Float64bits(want) {
		t.Fatalf("%s: got %.17g (%016x), want %s (%016x)", context, got, math.Float64bits(got), encoded, math.Float64bits(want))
	}
}

func (argument mrgArgument) number(t *testing.T) float64 {
	t.Helper()
	switch argument.Kind {
	case "number":
		value, err := strconv.ParseFloat(string(argument.Value), 64)
		if err != nil {
			t.Fatalf("number argument %s: %v", argument.Value, err)
		}
		return value
	case "string":
		var text string
		if err := json.Unmarshal(argument.Value, &text); err != nil {
			t.Fatalf("string argument: %v", err)
		}
		trimmed := strings.Trim(text, " \t\n")
		if integer, err := strconv.ParseInt(trimmed, 0, 64); err == nil {
			return float64(integer)
		}
		value, err := strconv.ParseFloat(trimmed, 64)
		if err != nil {
			t.Fatalf("numeric string %q: %v", text, err)
		}
		return value
	case "nan":
		return math.NaN()
	case "infinity":
		var sign int
		if err := json.Unmarshal(argument.Value, &sign); err != nil || (sign != 1 && sign != -1) {
			t.Fatalf("infinity argument %s", argument.Value)
		}
		return math.Inf(sign)
	default:
		t.Fatalf("unknown argument kind %q", argument.Kind)
		return 0
	}
}

func TestClientStreamVectorsMatchGoEngine(t *testing.T) {
	vectors := loadVectors(t)
	for _, seeding := range vectors.Seeding {
		rootBytes, err := hex.DecodeString(seeding.RootHex)
		if err != nil || len(rootBytes) != 32 {
			t.Fatalf("%s: root %q: %v", seeding.Name, seeding.RootHex, err)
		}
		var root [32]byte
		copy(root[:], rootBytes)
		if words := combat.ClientSeed(root); words != seeding.SeedWords {
			t.Fatalf("%s: seed words %v, want %v", seeding.Name, words, seeding.SeedWords)
		}
		first, second := combat.NewClientStream(root).Step()
		if first != seeding.First.First || second != seeding.First.Second {
			t.Fatalf("%s: first draw %d/%d, want %d/%d", seeding.Name, first, second, seeding.First.First, seeding.First.Second)
		}
		assertBits(t, combat.ClientUniform(first, second), seeding.First.U, seeding.Name)
	}
	for _, run := range vectors.Runs {
		checkRunVectors(t, run)
	}
	for _, testCase := range vectors.Cases {
		runCaseVectors(t, testCase)
	}
}

func checkRunVectors(t *testing.T, run mrgRun) {
	t.Helper()
	stream := combat.NewClientStreamFromSeed(run.SeedWords)
	byStep := make(map[int]mrgStep, len(run.Checkpoints))
	for _, checkpoint := range run.Checkpoints {
		byStep[checkpoint.Step] = checkpoint
	}
	var sumFirst, sumSecond uint64
	var lastFirst, lastSecond uint32
	for step := 1; step <= run.Million.Steps; step++ {
		first, second := stream.Step()
		sumFirst += uint64(first)
		sumSecond += uint64(second)
		lastFirst, lastSecond = first, second
		if checkpoint, ok := byStep[step]; ok {
			if first != checkpoint.First || second != checkpoint.Second {
				t.Fatalf("%s step %d: draw %d/%d, want %d/%d", run.Name, step, first, second, checkpoint.First, checkpoint.Second)
			}
			assertBits(t, combat.ClientUniform(first, second), checkpoint.U, fmt.Sprintf("%s step %d", run.Name, step))
		}
	}
	if sumFirst != run.Million.SumFirst || sumSecond != run.Million.SumSecond {
		t.Fatalf("%s: sums %d/%d, want %d/%d", run.Name, sumFirst, sumSecond, run.Million.SumFirst, run.Million.SumSecond)
	}
	if lastFirst != run.Million.First || lastSecond != run.Million.Second {
		t.Fatalf("%s: last draw %d/%d, want %d/%d", run.Name, lastFirst, lastSecond, run.Million.First, run.Million.Second)
	}
	assertBits(t, combat.ClientUniform(lastFirst, lastSecond), run.Million.U, run.Name+" million")
	if stream.Draws != uint64(run.Million.Steps) {
		t.Fatalf("%s: draws %d", run.Name, stream.Draws)
	}
}

func runCaseVectors(t *testing.T, testCase mrgCase) {
	t.Helper()
	stream := combat.NewClientStreamFromSeed(testCase.SeedWords)
	for index, operation := range testCase.Operations {
		context := fmt.Sprintf("%s operation %d %s", testCase.Name, index+1, operation.Op)
		values := make([]float64, len(operation.Args))
		for argumentIndex, argument := range operation.Args {
			values[argumentIndex] = argument.number(t)
		}
		if operation.Op == "random" && len(values) > 2 {
			if operation.Expect.Error == "" {
				t.Fatalf("%s: %d arguments accept no engine call", context, len(values))
			}
			if stream.Draws != operation.Expect.Draws || stream.Reseeds != operation.Expect.Reseeds {
				t.Fatalf("%s: counters %d/%d, want %d/%d", context, stream.Draws, stream.Reseeds, operation.Expect.Draws, operation.Expect.Reseeds)
			}
			continue
		}
		var err error
		var value int64
		switch operation.Op {
		case "random":
			switch len(values) {
			case 0:
				assertBits(t, stream.Float(), operation.Expect.U, context)
			case 1:
				value, err = stream.Random(values[0])
			case 2:
				value, err = stream.Range(values[0], values[1])
			}
			if err == nil && operation.Expect.Value != nil && value != *operation.Expect.Value {
				t.Fatalf("%s: value %d, want %d", context, value, *operation.Expect.Value)
			}
		case "randomseed":
			err = stream.Reseed(values[0])
		default:
			t.Fatalf("%s: unknown operation", context)
		}
		if operation.Expect.Error != "" {
			if err == nil || !strings.Contains(err.Error(), operation.Expect.Error) {
				t.Fatalf("%s: error %v, want %s", context, err, operation.Expect.Error)
			}
		} else if err != nil {
			t.Fatalf("%s: %v", context, err)
		}
		if stream.Draws != operation.Expect.Draws || stream.Reseeds != operation.Expect.Reseeds {
			t.Fatalf("%s: counters %d/%d, want %d/%d", context, stream.Draws, stream.Reseeds, operation.Expect.Draws, operation.Expect.Reseeds)
		}
	}
	if stream.Draws != testCase.Final.Draws || stream.Reseeds != testCase.Final.Reseeds {
		t.Fatalf("%s: final counters %d/%d, want %d/%d", testCase.Name, stream.Draws, stream.Reseeds, testCase.Final.Draws, testCase.Final.Reseeds)
	}
}

func TestClientStreamLuaModuleMatchesVectors(t *testing.T) {
	state := lua.NewState()
	defer state.Close()
	for _, library := range []struct {
		name string
		open lua.LGFunction
	}{{lua.BaseLibName, lua.OpenBase}, {lua.TabLibName, lua.OpenTable}, {lua.StringLibName, lua.OpenString}, {lua.MathLibName, lua.OpenMath}} {
		state.Push(state.NewFunction(library.open))
		state.Push(lua.LString(library.name))
		state.Call(1, 0)
	}
	before := globalNames(state)
	module := loadLuaValue(t, state, StreamLua, "stream_mrg32k3a.lua")
	after := globalNames(state)
	for name := range after {
		if !before[name] {
			t.Fatalf("stream_mrg32k3a.lua defined global %q", name)
		}
	}
	for name := range before {
		if !after[name] {
			t.Fatalf("stream_mrg32k3a.lua removed global %q", name)
		}
	}
	state.SetGlobal("mrg32k3a", module)
	state.SetGlobal("json_text", lua.LString(string(VectorsJSON)))
	checked := loadLuaValue(t, state, CheckLua, "mrg32k3a_check.lua")
	table, ok := checked.(*lua.LTable)
	if !ok {
		t.Fatalf("harness returned %s", checked.Type())
	}
	failures, ok := table.RawGetString("failures").(*lua.LTable)
	if !ok {
		t.Fatal("harness returned no failures table")
	}
	if failures.Len() > 0 {
		lines := make([]string, 0, failures.Len())
		failures.ForEach(func(_, value lua.LValue) { lines = append(lines, value.String()) })
		t.Fatalf("Lua module diverged from the vectors:\n%s", strings.Join(lines, "\n"))
	}
	checks, ok := table.RawGetString("checks").(lua.LNumber)
	if !ok || int(checks) < 300 {
		t.Fatalf("harness ran %v checks, want at least 300", table.RawGetString("checks"))
	}
}

func loadLuaValue(t *testing.T, state *lua.LState, source, name string) lua.LValue {
	t.Helper()
	function, err := state.Load(strings.NewReader(source), name)
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	state.Push(function)
	if err = state.PCall(0, 1, nil); err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	value := state.Get(-1)
	state.Pop(1)
	return value
}

func globalNames(state *lua.LState) map[string]bool {
	names := map[string]bool{}
	state.G.Global.ForEach(func(key, _ lua.LValue) {
		if name, ok := key.(lua.LString); ok {
			names[string(name)] = true
		}
	})
	return names
}
