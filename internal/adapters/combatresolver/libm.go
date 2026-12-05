package combatresolver

import (
	"math"

	lua "github.com/yuin/gopher-lua"
)

// The client runs battles under LuaJIT, whose math.pow and math.log are the C
// library's: ARM optimized-routines on Android arm64 (the same code as glibc's
// FMA variants). Go's math.Pow and math.Log differ in the last bit often
// enough to change canonical report bytes, so this is a port of those routines
// (FMA path). Every product is wrapped in float64() so Go never fuses it.

func installLibm(state *lua.LState) {
	mathTable := state.GetGlobal("math").(*lua.LTable)
	state.SetField(mathTable, "pow", state.NewFunction(func(l *lua.LState) int {
		l.Push(lua.LNumber(libmPow(float64(l.CheckNumber(1)), float64(l.CheckNumber(2)))))
		return 1
	}))
	state.SetField(mathTable, "log", state.NewFunction(func(l *lua.LState) int {
		value := libmLog(float64(l.CheckNumber(1)))
		if l.GetTop() >= 2 {
			value /= libmLog(float64(l.CheckNumber(2)))
		}
		l.Push(lua.LNumber(value))
		return 1
	}))
}

func bitsFloat(bits uint64) float64 { return math.Float64frombits(bits) }

const (
	powLogTableBits = 7
	expTableBits    = 7
	logTableBits    = 7
)

func libmLog(x float64) float64 {
	const offset = 0x3fe6000000000000
	ix := math.Float64bits(x)
	low, high := math.Float64bits(1.0-0x1p-4), math.Float64bits(1.0+0x1.09p-4)
	if ix-low < high-low {
		return logNearOne(x)
	}
	if top := uint32(ix >> 48); top-0x0010 >= 0x7ff0-0x0010 {
		// shortcut: zero, negative, subnormal, Inf and NaN take Go's math.Log; the client never logs those.
		return math.Log(x)
	}
	a := func(i int) float64 { return bitsFloat(logHeadBits[2+i]) }
	tmp := ix - offset
	i := (tmp >> (52 - logTableBits)) % (1 << logTableBits)
	k := int64(tmp) >> 52
	iz := ix - (tmp & (0xfff << 52))
	invc, logc := bitsFloat(logTabBits[i][0]), bitsFloat(logTabBits[i][1])
	r := math.FMA(bitsFloat(iz), invc, -1.0)
	kd := float64(k)
	w := float64(kd*bitsFloat(logHeadBits[0])) + logc
	hi := w + r
	lo := w - hi + r + float64(kd*bitsFloat(logHeadBits[1]))
	r2 := float64(r * r)
	inner := a(3) + float64(r*a(4))
	middle := a(1) + float64(r*a(2)) + float64(r2*inner)
	return lo + float64(r2*a(0)) + float64(float64(r*r2)*middle) + hi
}

func logNearOne(x float64) float64 {
	if x == 1 {
		return 0
	}
	b := func(i int) float64 { return bitsFloat(logHeadBits[7+i]) }
	r := x - 1.0
	r2 := float64(r * r)
	r3 := float64(r * r2)
	third := b(7) + float64(r*b(8)) + float64(r2*b(9)) + float64(r3*b(10))
	second := b(4) + float64(r*b(5)) + float64(r2*b(6)) + float64(r3*third)
	y := float64(r3 * (b(1) + float64(r*b(2)) + float64(r2*b(3)) + float64(r3*second)))
	w := float64(r * 0x1p27)
	rhi := r + w - w
	rlo := r - rhi
	w = float64(float64(rhi*rhi) * b(0))
	hi := r + w
	lo := r - hi + w
	lo += float64(float64(b(0)*rlo) * (rhi + r))
	y += lo
	y += hi
	return y
}

func libmPow(x, y float64) float64 {
	ix := math.Float64bits(x)
	topx, topy := uint32(ix>>52), uint32(math.Float64bits(y)>>52)
	if topx-0x001 >= 0x7ff-0x001 || (topy&0x7ff)-0x3be >= 0x43e-0x3be {
		if x < 0 && y == math.Trunc(y) && !math.IsInf(y, 0) && !math.IsInf(x, 0) {
			if math.Mod(y, 2) != 0 {
				return -libmPow(-x, y)
			}
			return libmPow(-x, y)
		}
		// shortcut: other special inputs (zero, subnormal, Inf, NaN, |y| < 2^-65 or >= 2^63) take Go's
		// math.Pow; battle formulas never reach them.
		return math.Pow(x, y)
	}
	hi, lo := powLog(ix)
	ehi := float64(y * hi)
	elo := float64(y*lo) + math.FMA(y, hi, -ehi)
	return powExp(ehi, elo)
}

func powLog(ix uint64) (float64, float64) {
	const offset = 0x3fe6955500000000
	a := func(i int) float64 { return bitsFloat(powLogBits.poly[i]) }
	tmp := ix - offset
	i := (tmp >> (52 - powLogTableBits)) % (1 << powLogTableBits)
	k := int64(tmp) >> 52
	iz := ix - (tmp & (0xfff << 52))
	entry := powLogBits.tab[i]
	invc, logc, logctail := bitsFloat(entry[0]), bitsFloat(entry[2]), bitsFloat(entry[3])
	kd := float64(k)
	r := math.FMA(bitsFloat(iz), invc, -1.0)
	t1 := float64(kd*bitsFloat(powLogBits.ln2hi)) + logc
	t2 := t1 + r
	lo1 := float64(kd*bitsFloat(powLogBits.ln2lo)) + logctail
	lo2 := t1 - t2 + r
	ar := float64(a(0) * r)
	ar2 := float64(r * ar)
	ar3 := float64(r * ar2)
	hi := t2 + ar2
	lo3 := math.FMA(ar, r, -ar2)
	lo4 := t2 - hi + ar2
	inner := a(5) + float64(r*a(6))
	middle := a(3) + float64(r*a(4)) + float64(ar2*inner)
	p := float64(ar3 * (a(1) + float64(r*a(2)) + float64(ar2*middle)))
	lo := lo1 + lo2 + lo3 + lo4 + p
	y := hi + lo
	return y, hi - y + lo
}

func powExp(x, xtail float64) float64 {
	const n = 1 << expTableBits
	c := func(i int) float64 { return bitsFloat(expHeadBits[4+i]) }
	abstop := uint32(math.Float64bits(x)>>52) & 0x7ff
	if abstop-0x3c9 >= 0x408-0x3c9 {
		if abstop-0x3c9 >= 0x80000000 {
			return 1.0
		}
		if abstop >= 0x409 {
			if x < 0 {
				return 0
			}
			return math.Inf(1)
		}
		abstop = 0
	}
	z := float64(bitsFloat(expHeadBits[0]) * x)
	// arm64 builds use the round-to-int intrinsics (TOINT_INTRINSICS).
	kd := math.Round(z)
	ki := uint64(int64(kd))
	r := x + float64(kd*bitsFloat(expHeadBits[2])) + float64(kd*bitsFloat(expHeadBits[3]))
	r += xtail
	idx := 2 * (ki % n)
	top := ki << (52 - expTableBits)
	tail := bitsFloat(expTabBits[idx])
	sbits := expTabBits[idx+1] + top
	r2 := float64(r * r)
	tmp := tail + r + float64(r2*(c(0)+float64(r*c(1)))) + float64(float64(r2*r2)*(c(2)+float64(r*c(3))))
	if abstop == 0 {
		return powExpSpecial(tmp, sbits, ki)
	}
	scale := bitsFloat(sbits)
	return scale + float64(scale*tmp)
}

func powExpSpecial(tmp float64, sbits, ki uint64) float64 {
	if ki&0x80000000 == 0 {
		scale := bitsFloat(sbits - 1009<<52)
		return float64(0x1p1009 * (scale + float64(scale*tmp)))
	}
	scale := bitsFloat(sbits + 1022<<52)
	y := scale + float64(scale*tmp)
	if math.Abs(y) < 1.0 {
		one := 1.0
		if y < 0 {
			one = -1.0
		}
		lo := scale - y + float64(scale*tmp)
		hi := one + y
		lo = one - hi + y + lo
		y = (hi + lo) - one
		if y == 0 {
			y = 0
		}
	}
	return float64(0x1p-1022 * y)
}
