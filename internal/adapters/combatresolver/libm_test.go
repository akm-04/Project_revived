package combatresolver

import (
	"math"
	"testing"
)

// Values the C library gives (glibc 2.39, the same routines as Android arm64);
// Go's math.Pow is an ulp off on the collision-weaken cases.
func TestLibmMatchesTheClientCLibrary(t *testing.T) {
	for _, c := range []struct{ x, y, want float64 }{
		{0.7, 4, 0.24009999999999995},
		{0.8, 4, 0.40960000000000008},
		{0.8, 17, 0.022517998136852502},
		{0.9, 12, 0.2824295364810001},
		{10, 8, 1e8},
		{-2, 3, -8},
		{1.5, 0, 1},
	} {
		if got := libmPow(c.x, c.y); math.Float64bits(got) != math.Float64bits(c.want) {
			t.Errorf("pow(%v, %v) = %.17g want %.17g", c.x, c.y, got, c.want)
		}
	}
	for _, c := range []struct{ x, want float64 }{
		{1.4831412982060184, 0.394162337245543},
		{1e8, 18.420680743952367},
		{1.03, 0.029558802241544429},
	} {
		if got := libmLog(c.x); math.Float64bits(got) != math.Float64bits(c.want) {
			t.Errorf("log(%v) = %.17g want %.17g", c.x, got, c.want)
		}
	}
}
