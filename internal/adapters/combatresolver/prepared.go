package combatresolver

import (
	"encoding/json"

	lua "github.com/yuin/gopher-lua"

	"gxb.local/backend/v2/internal/content/combatcorpus"
	"gxb.local/backend/v2/internal/domain/combat"
)

// PreparedRunner reuses one warmed VM for sequential harness references. The
// corpus tables and the prepared modules are attempt-independent (prepare), so
// one instance serves a whole bench run; every job still rebinds the input,
// the frozen instant and the seed exactly as bind does for an attempt. The
// stock client runs many battles in one VM, so the driver is re-runnable by
// design; the harness's MATCH check is the guard that a rebound job is clean.
type PreparedRunner struct {
	machine *machine
}

// NewPreparedRunner warms a VM for one corpus. The preparation cost (the 22 MB
// table decode) is paid once per run, outside any measured job.
func NewPreparedRunner(corpus *combatcorpus.Corpus) (*PreparedRunner, error) {
	if corpus == nil {
		return nil, deterministic("prepared runner needs a corpus")
	}
	m, err := prepare(corpus)
	if err != nil {
		return nil, err
	}
	return &PreparedRunner{machine: m}, nil
}

// Resolve runs one prepared job and returns the engine result. The wall time of
// the engine is the caller's measurement; nothing here touches an attempt.
func (r *PreparedRunner) Resolve(prepared json.RawMessage, seed [6]uint32) (Result, error) {
	if r == nil || r.machine == nil {
		return Result{}, deterministic("prepared runner is closed")
	}
	return r.machine.bindPrepared(prepared, seed)
}

// Close drops the VM and everything it loaded.
func (r *PreparedRunner) Close() {
	if r == nil || r.machine == nil {
		return
	}
	r.machine.state.Close()
	r.machine = nil
}

// ResolvePrepared runs one fight from the exact canonical prepared input a
// client battle job carries and the MRG32K3A_CLIENT_V1 seed frozen beside it
// (CLIENT_BATTLE_ROUTE_V3 ruling 7). Resolve stays the only attempt path; this
// entry point is the harness's single-shot reference runner.
func ResolvePrepared(corpus *combatcorpus.Corpus, prepared json.RawMessage, seed [6]uint32) (Result, error) {
	runner, err := NewPreparedRunner(corpus)
	if err != nil {
		return Result{}, err
	}
	defer runner.Close()
	return runner.Resolve(prepared, seed)
}

// bindPrepared replaces the machine's input, instant and stream with one job's
// and runs the driver. It is bind for a prepared input: no snapshot, no root.
func (m *machine) bindPrepared(prepared json.RawMessage, seed [6]uint32) (Result, error) {
	if len(prepared) == 0 {
		return Result{}, deterministic("prepared input is empty")
	}
	value, err := fromJSON(m.state, prepared)
	if err != nil {
		return Result{}, deterministic("prepared input decode: %v", err)
	}
	input, ok := value.(*lua.LTable)
	if !ok {
		return Result{}, deterministic("prepared input is not an object")
	}
	osTime, ok := preparedOSTime(input.RawGetString("os_time"))
	if !ok {
		return Result{}, deterministic("prepared input os_time")
	}
	target := m.state.GetGlobal("combat_input").(*lua.LTable)
	m.state.SetMetatable(target, lua.LNil)
	input.ForEach(func(key, value lua.LValue) { target.RawSet(key, value) })
	m.clientStream = combat.NewClientStreamFromSeed(seed)
	m.stream = nil
	m.osTime = osTime
	return m.resolve()
}

// preparedOSTime reads the frozen decision instant the prepared input pins;
// the same instant the server path freezes, never the wall clock.
func preparedOSTime(value lua.LValue) (int64, bool) {
	number, ok := value.(lua.LNumber)
	if !ok {
		return 0, false
	}
	exact := int64(number)
	if float64(exact) != float64(number) {
		return 0, false
	}
	return exact, true
}
