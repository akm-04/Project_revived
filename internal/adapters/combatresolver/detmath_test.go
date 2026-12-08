package combatresolver

import (
	"bytes"
	"fmt"
	"math"
	"math/big"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	lua "github.com/yuin/gopher-lua"
)

// The server resolver must run the phone engine's exact detmath source
// (CLIENT_BATTLE_DETERMINISTIC_MATH_V1 rule 1: one source file).
func TestDetmathEmbedMatchesClientSource(t *testing.T) {
	clientPath := filepath.Join("..", "..", "..", "client", "ota", "src", "app", "gxb", "battle", "detmath.lua")
	client, err := os.ReadFile(clientPath)
	if err != nil {
		t.Fatalf("client detmath source: %v", err)
	}
	if !bytes.Equal([]byte(detmathSource), client) {
		t.Fatalf("embedded %s differs from %s", "internal/adapters/combatresolver/detmath.lua", clientPath)
	}
}

// Go's math.Pow and math.Log are not correctly rounded (math.Pow is up to
// seven ulp off inside the battle ranges), so the accuracy bound is measured
// against a 160-bit reference. This keeps the test a check of detmath's own
// error rather than of the oracle's.
const referencePrecision = 160

var referenceLogarithmTwo, _ = new(big.Float).SetPrec(referencePrecision).SetString("0.693147180559945309417232121458176568075500134360255254120680009493393621969694715605863326996418687542001481020570685733685520")

func referenceFloat() *big.Float {
	return new(big.Float).SetPrec(referencePrecision)
}

func referenceFloor(value *big.Float) *big.Int {
	integer, _ := value.Int(nil)
	integerFloat := referenceFloat().SetInt(integer)
	if integerFloat.Cmp(value) > 0 {
		integer.Sub(integer, big.NewInt(1))
	}
	return integer
}

func referenceNaturalLog(value float64) *big.Float {
	x := referenceFloat().SetFloat64(value)
	mantissa := referenceFloat()
	exponent := x.MantExp(mantissa)
	threshold := referenceFloat().SetFloat64(math.Sqrt(0.5))
	if mantissa.Cmp(threshold) < 0 {
		mantissa.Mul(mantissa, referenceFloat().SetInt64(2))
		exponent--
	}
	one := referenceFloat().SetInt64(1)
	s := referenceFloat().Quo(referenceFloat().Sub(mantissa, one), referenceFloat().Add(mantissa, one))
	square := referenceFloat().Mul(s, s)
	polynomial := referenceFloat().SetInt64(1)
	polynomial.Quo(polynomial, referenceFloat().SetInt64(95))
	for divisor := 93; divisor >= 1; divisor -= 2 {
		polynomial.Mul(polynomial, square)
		term := referenceFloat().Quo(one, referenceFloat().SetInt64(int64(divisor)))
		polynomial.Add(polynomial, term)
	}
	mantissaLogarithm := referenceFloat().Mul(s, polynomial)
	mantissaLogarithm.Mul(mantissaLogarithm, referenceFloat().SetInt64(2))
	exponentLogarithm := referenceFloat().Mul(referenceFloat().SetInt64(int64(exponent)), referenceLogarithmTwo)
	return referenceFloat().Add(mantissaLogarithm, exponentLogarithm)
}

func referenceExponential(argument *big.Float) *big.Float {
	scaled := referenceFloat().Quo(argument, referenceLogarithmTwo)
	shifted := referenceFloat().Add(scaled, referenceFloat().SetFloat64(0.5))
	integer := referenceFloor(shifted)
	fraction := referenceFloat().Sub(argument, referenceFloat().Mul(referenceFloat().SetInt(integer), referenceLogarithmTwo))
	term := referenceFloat().SetInt64(1)
	sum := referenceFloat().SetInt64(1)
	for index := 1; index <= 40; index++ {
		term.Mul(term, fraction)
		term.Quo(term, referenceFloat().SetInt64(int64(index)))
		sum.Add(sum, term)
	}
	return referenceFloat().SetMantExp(sum, int(integer.Int64()))
}

func referencePower(base, exponent float64) float64 {
	logarithm := referenceNaturalLog(base)
	product := referenceFloat().Mul(logarithm, referenceFloat().SetFloat64(exponent))
	result, _ := referenceExponential(product).Float64()
	return result
}

// repeatedSquaringPower is the contract's definition of an integer exponent
// (CLIENT_BATTLE_DETERMINISTIC_MATH_V1 rule 3): both sides run this exact
// sequence, so the test asserts its bits rather than a correctly rounded pow.
func repeatedSquaringPower(base float64, exponent int64) float64 {
	if exponent < 0 {
		return 1.0 / repeatedSquaringPositive(base, -exponent)
	}
	return repeatedSquaringPositive(base, exponent)
}

func repeatedSquaringPositive(base float64, exponent int64) float64 {
	result := 1.0
	factor := base
	remaining := exponent
	for remaining > 0 {
		if remaining%2 == 1 {
			result = result * factor
		}
		remaining = remaining / 2
		if remaining > 0 {
			factor = factor * factor
		}
	}
	return result
}

func isIntegerPower(exponent float64) bool {
	return exponent == math.Trunc(exponent) && math.Abs(exponent) <= 64
}

type detmathVectorSet struct {
	pow   [][2]float64
	log   []float64
	atan2 [][2]float64
}

func detmathVectors() detmathVectorSet {
	bases := []float64{0.01, 0.1, 0.25, 0.3, 0.5, 0.7, 0.8, 0.9, 0.99, 1.0, 1.01, 1.03, 1.1, 1.5, 1.7, 2.0, 2.5, 3, 10, 100, 1234.5, 1e6}
	exponents := []float64{-10, -9.5, -7.25, -3, -2.5, -1, -0.75, -0.5, -0.25, 0.1, 0.25, 1.0 / 3.0, 0.5, 0.66, 0.75, 1, 1.5, 2, 2.5, 3, 4, 5, 7.5, 10, 8, 17, 30, 64}
	set := detmathVectorSet{}
	for _, base := range bases {
		for _, exponent := range exponents {
			set.pow = append(set.pow, [2]float64{base, exponent})
		}
	}
	for exponent := -33; exponent <= 33; exponent++ {
		set.pow = append(set.pow, [2]float64{0.83, float64(exponent) / 10.0})
		set.pow = append(set.pow, [2]float64{1.21, float64(exponent) / 7.0})
	}
	set.log = []float64{1e-6, 1e-5, 1e-4, 0.001, 0.01, 0.1, 0.3, 0.5, 0.7, 0.8, 0.9, 0.99, 1, 1.000001, 1.01, 1.03, 1.1, 1.4831412982060184, 2, 10, 100, 1e6, 1e8, 1e9}
	for exponent := -30; exponent <= 30; exponent++ {
		set.log = append(set.log, math.Pow(10, float64(exponent)/4.0))
	}
	set.atan2 = [][2]float64{
		{0.5, 0.5}, {1, 1}, {1, -1}, {-1, 1}, {-1, -1}, {2, 1}, {1, 2}, {1e6, 1}, {1, 1e6},
		{123.4, -56.7}, {-123.4, 56.7}, {1000, 0.001}, {0.001, 1000}, {3, 4}, {-3, -4},
	}
	for index := 1; index <= 50; index++ {
		first := math.Sin(float64(index)) * math.Pow(10, float64(index%7)-3)
		second := math.Cos(float64(index)) * math.Pow(10, float64(index%5)-2)
		set.atan2 = append(set.atan2, [2]float64{first, second})
	}
	return set
}

func detmathState(t *testing.T) *lua.LState {
	t.Helper()
	state := lua.NewState()
	t.Cleanup(state.Close)
	if err := installLibm(state); err != nil {
		t.Fatalf("installLibm: %v", err)
	}
	return state
}

func detmathCall(t *testing.T, state *lua.LState, name string, arguments ...float64) float64 {
	t.Helper()
	mathTable := state.GetGlobal("math").(*lua.LTable)
	function, isFunction := state.GetField(mathTable, name).(*lua.LFunction)
	if !isFunction {
		t.Fatalf("math.%s is not a function", name)
	}
	parameters := make([]lua.LValue, len(arguments))
	for index, argument := range arguments {
		parameters[index] = lua.LNumber(argument)
	}
	if err := state.CallByParam(lua.P{Fn: function, NRet: 1, Protect: true}, parameters...); err != nil {
		t.Fatalf("math.%s: %v", name, err)
	}
	result := state.Get(-1)
	state.Pop(1)
	number, isNumber := result.(lua.LNumber)
	if !isNumber {
		t.Fatalf("math.%s returned %s", name, result.Type())
	}
	return float64(number)
}

func ulpDistance(got, want float64) uint64 {
	if math.IsNaN(got) || math.IsNaN(want) {
		if math.IsNaN(got) && math.IsNaN(want) {
			return 0
		}
		return math.MaxUint64
	}
	if got == want {
		return 0
	}
	gotBits := math.Float64bits(got)
	wantBits := math.Float64bits(want)
	if gotBits>>63 != wantBits>>63 {
		return math.MaxUint64
	}
	if gotBits > wantBits {
		return gotBits - wantBits
	}
	return wantBits - gotBits
}

func TestDetmathAccuracy(t *testing.T) {
	state := detmathState(t)
	vectors := detmathVectors()
	const allowed = uint64(4)
	worst := map[string]uint64{}
	worstLabel := map[string]string{}
	check := func(name string, got, want float64, label string) {
		distance := ulpDistance(got, want)
		if distance > worst[name] {
			worst[name] = distance
			worstLabel[name] = label
		}
		if distance > allowed {
			t.Errorf("%s(%s) = %.17g want %.17g (%d ulp)", name, label, got, want, distance)
		}
	}
	for _, vector := range vectors.pow {
		got := detmathCall(t, state, "pow", vector[0], vector[1])
		label := fmt.Sprintf("%v, %v", vector[0], vector[1])
		if isIntegerPower(vector[1]) {
			want := repeatedSquaringPower(vector[0], int64(vector[1]))
			if math.Float64bits(got) != math.Float64bits(want) {
				t.Errorf("pow(%s) = %.17g, repeated squaring gives %.17g", label, got, want)
			}
			continue
		}
		check("pow", got, referencePower(vector[0], vector[1]), label)
	}
	for _, value := range vectors.log {
		got := detmathCall(t, state, "log", value)
		reference, _ := referenceNaturalLog(value).Float64()
		check("log", got, reference, fmt.Sprintf("%v", value))
	}
	for _, vector := range vectors.atan2 {
		got := detmathCall(t, state, "atan2", vector[0], vector[1])
		check("atan2", got, math.Atan2(vector[0], vector[1]), fmt.Sprintf("%v, %v", vector[0], vector[1]))
	}
	for _, name := range []string{"pow", "log", "atan2"} {
		t.Logf("%s worst error: %d ulp at %s", name, worst[name], worstLabel[name])
	}
}

// The phone engine environment must carry the shared implementations, not the
// platform math library (CLIENT_BATTLE_DETERMINISTIC_MATH_V1 rule 1).
func TestPhoneEnvironmentInstallsDetmath(t *testing.T) {
	state := lua.NewState()
	t.Cleanup(state.Close)
	clientRoot := mustAbs(t, filepath.Join("..", "..", "..", "client", "ota", "src"))
	if err := state.DoString(fmt.Sprintf("package.path = %q .. \"/?.lua;\" .. package.path", clientRoot)); err != nil {
		t.Fatal(err)
	}
	if err := state.DoString(`environment_module = require("app.gxb.battle.env")`); err != nil {
		t.Fatal(err)
	}
	if err := state.DoString(`environment = environment_module.create({ os_time = 0 })`); err != nil {
		t.Fatal(err)
	}
	environment, isTable := state.GetGlobal("environment").(*lua.LTable)
	if !isTable {
		t.Fatal("environment is not a table")
	}
	mathTable, isTable := state.GetField(environment, "math").(*lua.LTable)
	if !isTable {
		t.Fatal("environment.math is not a table")
	}
	call := func(name string, arguments ...float64) float64 {
		t.Helper()
		function, isFunction := state.GetField(mathTable, name).(*lua.LFunction)
		if !isFunction {
			t.Fatalf("environment.math.%s is not a function", name)
		}
		parameters := make([]lua.LValue, len(arguments))
		for index, argument := range arguments {
			parameters[index] = lua.LNumber(argument)
		}
		if err := state.CallByParam(lua.P{Fn: function, NRet: 1, Protect: true}, parameters...); err != nil {
			t.Fatalf("environment.math.%s: %v", name, err)
		}
		result := state.Get(-1)
		state.Pop(1)
		return float64(result.(lua.LNumber))
	}
	phoneState := detmathState(t)
	if got, want := call("pow", 10000, 8.5), detmathCall(t, phoneState, "pow", 10000, 8.5); math.Float64bits(got) != math.Float64bits(want) {
		t.Errorf("environment math.pow(10000, 8.5) = %.17g, detmath %.17g", got, want)
	}
	if got, want := call("log", 1.4831412982060184), detmathCall(t, phoneState, "log", 1.4831412982060184); math.Float64bits(got) != math.Float64bits(want) {
		t.Errorf("environment math.log = %.17g, detmath %.17g", got, want)
	}
	if got, want := call("atan2", 123.4, -56.7), detmathCall(t, phoneState, "atan2", 123.4, -56.7); math.Float64bits(got) != math.Float64bits(want) {
		t.Errorf("environment math.atan2 = %.17g, detmath %.17g", got, want)
	}
	if math.Float64bits(call("pow", 10000, 8.5)) == math.Float64bits(math.Pow(10000, 8.5)) {
		t.Errorf("environment math.pow still matches the platform library")
	}
}

func TestDetmathExactCases(t *testing.T) {
	state := detmathState(t)
	for _, base := range []float64{0, 0.1, 0.5, 0.9, 1, 1.5, 2, 1e6} {
		if got := detmathCall(t, state, "pow", base, 0); math.Float64bits(got) != math.Float64bits(1) {
			t.Errorf("pow(%v, 0) = %v, want 1", base, got)
		}
		if got := detmathCall(t, state, "pow", base, 1); math.Float64bits(got) != math.Float64bits(base) {
			t.Errorf("pow(%v, 1) = %v, want %v", base, got, base)
		}
	}
	for _, exponent := range []float64{-4, 0.5, 3, 17, 1e6} {
		if got := detmathCall(t, state, "pow", 1, exponent); math.Float64bits(got) != math.Float64bits(1) {
			t.Errorf("pow(1, %v) = %v, want 1", exponent, got)
		}
	}
	if got := detmathCall(t, state, "log", 1); math.Float64bits(got) != 0 {
		t.Errorf("log(1) = %v, want 0", got)
	}
	for _, base := range []float64{0, 0.25, 0.5, 2, 10, 1e6} {
		got := detmathCall(t, state, "pow", base, 0.5)
		if math.Float64bits(got) != math.Float64bits(math.Sqrt(base)) {
			t.Errorf("pow(%v, 0.5) = %v, want sqrt %v", base, got, math.Sqrt(base))
		}
	}
	negative := detmathCall(t, state, "pow", -2, 3)
	if math.Float64bits(negative) != math.Float64bits(-8) {
		t.Errorf("pow(-2, 3) = %v, want -8", negative)
	}
	if got := detmathCall(t, state, "pow", -2, 0.5); !math.IsNaN(got) {
		t.Errorf("pow(-2, 0.5) = %v, want NaN", got)
	}
	if got := detmathCall(t, state, "pow", 10, 8); math.Float64bits(got) != math.Float64bits(1e8) {
		t.Errorf("pow(10, 8) = %v, want 1e8", got)
	}
}

func writeDetmathPlan(t *testing.T, vectors detmathVectorSet) string {
	t.Helper()
	builder := &strings.Builder{}
	builder.WriteString("return {\n")
	builder.WriteString("\tpow = {\n")
	for _, vector := range vectors.pow {
		fmt.Fprintf(builder, "\t\t{%.17g, %.17g},\n", vector[0], vector[1])
	}
	builder.WriteString("\t},\n\tlog = {\n")
	for _, value := range vectors.log {
		fmt.Fprintf(builder, "\t\t%.17g,\n", value)
	}
	builder.WriteString("\t},\n\tatan2 = {\n")
	for _, vector := range vectors.atan2 {
		fmt.Fprintf(builder, "\t\t{%.17g, %.17g},\n", vector[0], vector[1])
	}
	builder.WriteString("\t},\n}\n")
	path := filepath.Join(t.TempDir(), "plan.lua")
	if err := os.WriteFile(path, []byte(builder.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// The phone runs LuaJIT; the server runs gopher-lua. The same source must
// return the same bits on both (CLIENT_BATTLE_DETERMINISTIC_MATH_V1 rule 2).
func TestDetmathLuaJITMatchesGopherLua(t *testing.T) {
	luajit := luajitBinary(t)
	vectors := detmathVectors()
	planPath := writeDetmathPlan(t, vectors)
	script := filepath.Join(mustAbs(t, "testdata"), "detmath_oracle.lua")
	modulePath := mustAbs(t, filepath.Join("detmath.lua"))
	command := exec.Command(luajit, "-joff", script, modulePath, planPath)
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("LuaJIT oracle: %v\n%s", err, output)
	}
	lines := strings.Split(strings.TrimSpace(string(output)), "\n")
	if len(lines) == 0 || lines[0] == "" {
		t.Fatal("LuaJIT oracle produced no results")
	}
	state := detmathState(t)
	nextLine := 0
	compare := func(name string, arguments ...float64) {
		if nextLine >= len(lines) {
			t.Fatalf("%s: LuaJIT oracle ended early", name)
		}
		fields := strings.Split(lines[nextLine], "\t")
		nextLine++
		if len(fields) != 2 || fields[0] != name {
			t.Fatalf("oracle line %q, want %s", lines[nextLine-1], name)
		}
		value, parseErr := strconv.ParseFloat(fields[1], 64)
		if parseErr != nil {
			t.Fatalf("oracle value %q: %v", fields[1], parseErr)
		}
		want := detmathCall(t, state, name, arguments...)
		if math.Float64bits(value) != math.Float64bits(want) {
			t.Errorf("%s(%v): LuaJIT %.17g, gopher-lua %.17g", name, arguments, value, want)
		}
	}
	for _, vector := range vectors.pow {
		compare("pow", vector[0], vector[1])
	}
	for _, value := range vectors.log {
		compare("log", value)
	}
	for _, vector := range vectors.atan2 {
		compare("atan2", vector[0], vector[1])
	}
	if nextLine != len(lines) {
		t.Fatalf("oracle produced %d extra lines", len(lines)-nextLine)
	}
}
